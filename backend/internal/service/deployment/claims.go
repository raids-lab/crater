package deployment

import (
	"context"
	"errors"
	"strings"
	"time"

	apps "k8s.io/api/apps/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/pkg/hostclaim"
)

const networkRequest = "crater.raids.io/network-request"

func ledger(s workload.Store) hostclaim.Store {
	return hostclaim.Store{Reader: s.Reader, Writer: s.Writer, Namespace: s.Namespace}
}

func reserveNetwork(ctx context.Context, s workload.Store, old, d *apps.Deployment) (*hostclaim.Ticket, error) {
	plan, err := desired(d)
	if err != nil {
		return nil, err
	}
	if err := checkRetired(ctx, s.Reader, old, d, plan); err != nil {
		return nil, err
	}
	if err := checkNodePorts(ctx, s.Reader, d, plan); err != nil {
		return nil, err
	}
	wanted, own, err := ingressClaims(d, plan)
	if err != nil {
		return nil, err
	}
	return ledger(s).Reserve(ctx, wanted, own)
}

func ingressClaims(d *apps.Deployment, plan children) (
	wanted map[string]hostclaim.Claim, own func(string, *net.Ingress) bool, err error,
) {
	wanted = make(map[string]hostclaim.Claim)
	ingresses := make(map[string]*net.Ingress)
	for _, obj := range plan.objects {
		ing, ok := obj.(*net.Ingress)
		if !ok {
			continue
		}
		host := ing.Spec.Rules[0].Host
		if ingresses[host] != nil {
			return nil, nil, invalid("Ingress hosts must be unique")
		}
		ingresses[host] = ing
		wanted[host] = hostclaim.Claim{DeploymentKey: workload.DeploymentKey(d),
			PortName: ing.Annotations["crater.raids.io/port-name"], OwnerUID: string(d.UID)}
	}
	own = func(host string, live *net.Ingress) bool {
		want := ingresses[host]
		return ownChild(d, live, want.Name, string(want.UID))
	}
	return wanted, own, nil
}

func syncIngressClaims(ctx context.Context, s workload.Store, d *apps.Deployment, plan children, apply bool) error {
	wanted, own, err := ingressClaims(d, plan)
	if err == nil && len(wanted) != 0 {
		if apply {
			if err := checkParent(ctx, s.Reader, d); err != nil {
				return err
			}
		}
		err = ledger(s).Ensure(ctx, wanted, own, apply)
	}
	if b, ok := bizerr.FromError(err); ok {
		return childProblem(b.Message)
	}
	if errors.Is(err, hostclaim.ErrMissing) {
		return childProblem(hostclaim.ErrMissing.Error())
	}
	return err
}

// SavedError distinguishes a post-commit failure from a rejected submission.
type SavedError struct{ Cause error }

func (e *SavedError) Error() string { return e.Cause.Error() }
func (e *SavedError) Unwrap() error { return e.Cause }

func savedError(err error) error {
	code := bizerr.Internal.ServiceError
	reason := "Check service events"
	if b, ok := bizerr.FromError(err); ok {
		code, reason = b.Code, b.Message
	} else if p, ok := err.(childProblem); ok {
		reason = p.Error()
	}
	return &SavedError{Cause: code.Wrap(err, "Service saved, but network synchronization is incomplete. "+reason)}
}

func (m *Manager) save(ctx context.Context, t *submission, syncNetwork bool) error {
	d := t.next
	if t.op != Create && t.op != Update {
		return m.submit(ctx, t, m.write)
	}
	if err := guardNetwork(d); err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, hostclaim.WriteLimit)
	defer cancel()
	ticket, err := reserveNetwork(bounded, m.Store, t.old, d)
	if err != nil {
		return err
	}
	attempted := false
	if ticket != nil {
		d.Annotations[networkRequest] = ticket.RequestID()
	}
	err = m.submit(bounded, t, func(ctx context.Context, d *apps.Deployment, create bool) error {
		attempted = true
		return m.write(ctx, d, create)
	})
	recovery, stop := context.WithTimeout(context.WithoutCancel(ctx), hostclaim.WriteLimit)
	defer stop()
	if err != nil {
		if err := m.recoverSubmission(recovery, d, ticket, attempted, err); err != nil {
			return err
		}
	}
	if err := ticket.Finish(recovery, true, string(d.UID)); err != nil {
		return savedError(err)
	}
	if syncNetwork {
		if _, err := SyncChildren(recovery, m.Store, d, true); err != nil {
			return savedError(err)
		}
		if t.old != nil {
			if err := SweepHostClaims(recovery, m.Store, d.Name, time.Now()); err != nil {
				return savedError(err)
			}
		}
	}
	return nil
}

func writeRejected(err error) bool {
	return apierrors.IsAlreadyExists(err) || apierrors.IsConflict(err) || apierrors.IsForbidden(err) ||
		apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) || apierrors.IsNotFound(err) ||
		apierrors.IsUnauthorized(err) || apierrors.IsTooManyRequests(err)
}

func (m *Manager) recoverSubmission(ctx context.Context, d *apps.Deployment, ticket *hostclaim.Ticket, attempted bool, err error) error {
	if ticket == nil {
		return err
	}
	if !attempted || writeRejected(err) {
		return errors.Join(err, ticket.Finish(ctx, false, ""))
	}
	// A lost write response is not a rejection. Leave a bounded pending
	// claim for recovery unless the exact submission can be confirmed.
	var live apps.Deployment
	if readErr := m.Reader.Get(ctx, client.ObjectKeyFromObject(d), &live); readErr != nil ||
		workload.DeploymentKey(&live) != workload.DeploymentKey(d) || live.Annotations[networkRequest] != ticket.RequestID() {
		return err
	}
	*d = live
	return nil
}

// SweepHostClaims handles renames, asynchronous garbage collection and lost
// write responses. A blank name also covers parents deleted during downtime.
func SweepHostClaims(ctx context.Context, s workload.Store, name string, now time.Time) error {
	return ledger(s).Change(ctx, func(entries map[string]hostclaim.Claim) error {
		var list *net.IngressList
		parents, err := sweepParents(ctx, s, name == "" && len(entries) > 0)
		if err != nil {
			return err
		}
		for host, c := range entries {
			parts := strings.Split(c.DeploymentKey, "/")
			if !claimDueForSweep(parts, s.Namespace, name, c, now) {
				continue
			}
			switch parts[0] {
			case "job-ingress":
				// The transient lock is only needed until the Ingress is visible.
				delete(entries, host)
				continue
			case "deployment":
			default:
				continue
			}
			d, err := parents.lookup(ctx, s, parts[2], name != "")
			if err != nil {
				return err
			}
			if retainHostClaim(entries, host, c, d) {
				continue
			}
			if list == nil {
				list = &net.IngressList{}
				if err := s.Reader.List(ctx, list); err != nil {
					return err
				}
			}
			if !hostInUse(list, host) {
				delete(entries, host)
			}
		}
		return nil
	})
}

func claimDueForSweep(parts []string, namespace, name string, c hostclaim.Claim, now time.Time) bool {
	if len(parts) != 4 || parts[1] != namespace || name != "" && parts[2] != name {
		return false
	}
	return c.RequestID == "" || now.Unix() >= c.Expires
}

type claimParents map[string]*apps.Deployment

func sweepParents(ctx context.Context, s workload.Store, snapshot bool) (claimParents, error) {
	parents := make(claimParents)
	// The periodic sweep uses one namespace snapshot, not one GET per host.
	if snapshot {
		var all apps.DeploymentList
		if err := s.Reader.List(ctx, &all, client.InNamespace(s.Namespace),
			client.MatchingLabels{workload.ManagedBy: workload.Managed}); err != nil {
			return nil, err
		}
		for i := range all.Items {
			parents[all.Items[i].Name] = &all.Items[i]
		}
	}
	return parents, nil
}

func (parents claimParents) lookup(ctx context.Context, s workload.Store, name string, fetch bool) (*apps.Deployment, error) {
	d, found := parents[name]
	if !found && fetch {
		d = &apps.Deployment{}
		err := s.Reader.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: name}, d)
		if apierrors.IsNotFound(err) {
			d = nil
		} else if err != nil {
			return nil, err
		}
		parents[name] = d
	}
	return d, nil
}

func retainHostClaim(entries map[string]hostclaim.Claim, host string, c hostclaim.Claim, d *apps.Deployment) bool {
	if d == nil || workload.DeploymentKey(d) != c.DeploymentKey || (c.OwnerUID != "" && string(d.UID) != c.OwnerUID) {
		return false
	}
	if guardNetwork(d) != nil || d.DeletionTimestamp != nil {
		return true
	}
	n, err := readNetwork(d)
	if err != nil {
		return true
	}
	if n.hosts(d)[c.PortName] != host {
		return false
	}
	c.OwnerUID, c.RequestID, c.Expires = string(d.UID), "", 0
	entries[host] = c
	return true
}

func hostInUse(list *net.IngressList, host string) bool {
	for i := range list.Items {
		if hostclaim.Matches(&list.Items[i], host) {
			return true
		}
	}
	return false
}
