package deployment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/service/workloadlock"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

const (
	Create           = "create"
	Update           = "update"
	Scale            = "scale"
	Restart          = "restart"
	Pause            = "pause"
	Resume           = "resume"
	Rollback         = "rollback"
	revisionKey      = "deployment.kubernetes.io/revision"
	restartKey       = "crater.raids.io/restarted-at"
	submissionKey    = "crater.raids.io/submission-id"
	networkKey       = "crater.raids.io/network"
	historyLimit     = 10
	progressDeadline = 600
	instanceLength   = 12
	maxAttempts      = 3
)

type Input struct {
	Name            string    `json:"name,omitempty"`
	ResourceVersion string    `json:"resourceVersion,omitempty"`
	Replicas        *int32    `json:"replicas,omitempty"`
	Template        *Template `json:"template,omitempty"`
	Strategy        *Strategy `json:"strategy,omitempty"`
	Network         *Network  `json:"network,omitempty"`
}
type Change struct {
	Input
	Op       string
	Revision int64
}

type Capabilities struct {
	Enabled       bool   `json:"enabled"`
	BillingActive bool   `json:"billingActive"`
	BillingExempt bool   `json:"billingExempt"`
	CanCreate     bool   `json:"canCreate"`
	NodePortMin   int32  `json:"nodePortMin"`
	NodePortMax   int32  `json:"nodePortMax"`
	Reason        string `json:"reason"`
}
type Manager struct {
	workload.Store
	REST        rest.Interface
	Billing     func(context.Context) (bool, error)
	Quota       func(context.Context, uint, uint, string) (*service.ResolvedQueueQuota, error)
	Member      func(context.Context, uint, uint) error
	EnsureQueue func(context.Context, util.JWTMessage) error
}

func (m *Manager) Capabilities(ctx context.Context) (Capabilities, error) {
	active, err := m.Billing(ctx)
	if err != nil {
		return Capabilities{}, bizerr.Internal.DatabaseError.Wrap(err, "Could not verify billing status")
	}
	exempt := config.GetConfig().CustomDeployment.AllowWhenBillingActive
	c := Capabilities{Enabled: true, BillingActive: active, BillingExempt: exempt, CanCreate: !active || exempt}
	c.NodePortMin, c.NodePortMax = nodePortRange()
	if !c.CanCreate {
		c.Reason = "Online services cannot start while billing is active"
	}
	return c, nil
}

func managed(d *apps.Deployment, t util.JWTMessage, admin bool) bool {
	labels := d.Labels
	return labels[workload.ManagedBy] == workload.Managed && labels[workload.Instance] != "" &&
		(admin || (workload.ID(labels[workload.User]) == t.UserID && workload.ID(labels[workload.Account]) == t.AccountID))
}

func (m *Manager) Get(ctx context.Context, t util.JWTMessage, name string, admin bool) (*apps.Deployment, error) {
	d := &apps.Deployment{}
	err := m.Reader.Get(ctx, client.ObjectKey{Namespace: m.Namespace, Name: name}, d)
	if apierrors.IsNotFound(err) || (err == nil && !managed(d, t, admin)) {
		return nil, bizerr.NotFound.K8sResourceNotFound.New("Online service not found")
	}
	return d, err
}

func (m *Manager) Delete(ctx context.Context, t util.JWTMessage, name, rv string, admin bool) error {
	d, err := m.Get(ctx, t, name, admin)
	if err != nil {
		return err
	}
	if err := guardNetwork(d); err != nil {
		return err
	}
	if rv != "" && rv != d.ResourceVersion {
		return conflict("The service changed. Refresh and retry")
	}
	// Fence a concurrent transition into adoption even for unversioned deletes.
	opts := client.Preconditions{UID: &d.UID, ResourceVersion: &d.ResourceVersion}
	return m.Writer.Delete(ctx, d, opts)
}

func newService(ns string, t util.JWTMessage, in *Input) (*apps.Deployment, error) {
	if len(validation.IsDNS1123Label(in.Name)) != 0 || in.Name == "capabilities" {
		return nil, invalid("Choose a unique DNS label for the service name")
	}
	if in.Template == nil {
		return nil, invalid("A service template is required")
	}
	id := strings.ReplaceAll(uuid.NewString(), "-", "")[:instanceLength]
	labels := map[string]string{workload.ManagedBy: workload.Managed, workload.User: fmt.Sprint(t.UserID),
		workload.Account: fmt.Sprint(t.AccountID), workload.Queue: vcqueue.ResolveJobQueueName(t), workload.Name: in.Name,
		workload.Instance: id}
	return &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: in.Name, Namespace: ns, Labels: labels, Annotations: map[string]string{}},
		Spec: apps.DeploymentSpec{Replicas: ptr.To(int32(1)), Selector: &metav1.LabelSelector{MatchLabels: maps.Clone(labels)},
			RevisionHistoryLimit: ptr.To(int32(historyLimit)), ProgressDeadlineSeconds: ptr.To(int32(progressDeadline))}}, nil
}

func setOptions(d *apps.Deployment, in *Input) error {
	if in.Replicas != nil {
		if *in.Replicas < 0 {
			return invalid("Replicas cannot be negative")
		}
		d.Spec.Replicas = ptr.To(*in.Replicas)
	}
	if in.Strategy != nil || d.Spec.Strategy.Type == "" && in.Template != nil {
		s, err := strategy(ptr.Deref(in.Strategy, Strategy{}))
		if err != nil {
			return err
		}
		d.Spec.Strategy = s
	}
	if in.Network != nil {
		if err := guardNetwork(d); err != nil {
			return err
		}
		previous, err := readNetwork(d)
		if err != nil {
			// A replacement can repair malformed JSON. Never infer a held
			// reserved host from an annotation that could not be parsed.
			previous = Network{}
		}
		if in.Network.pdbOmitted {
			in.Network.PDB = previous.PDB
		}
		if err := in.Network.normalize(previous.hosts(d)); err != nil {
			return err
		}
		if err := trimBindings(d, in.Network); err != nil {
			return err
		}
		data, err := json.Marshal(in.Network)
		if err != nil {
			return err
		}
		d.Annotations[networkKey] = string(data)
	}
	return nil
}

func (c *Change) validate() error {
	if c.Op == Update {
		if c.Template == nil && c.Strategy == nil && c.Network == nil && c.Replicas == nil {
			return invalid("Specify a service change")
		}
		if c.Network != nil && strings.TrimSpace(c.ResourceVersion) == "" {
			return invalid("Network updates require resourceVersion")
		}
	}
	if c.Network != nil && c.Network.Ports == nil {
		return invalid("Specify network.ports, using [] to remove all ports")
	}
	return nil
}

func (m *Manager) Apply(ctx context.Context, t util.JWTMessage, c *Change) (*apps.Deployment, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	var out *apps.Deployment
	err := workloadlock.With(ctx, t.AccountID, t.UserID, func() error {
		var initial *apps.Deployment
		for attempt := 0; attempt < maxAttempts; attempt++ {
			var old *apps.Deployment
			var err error
			if c.Op != Create {
				old, err = m.Get(ctx, t, c.Name, false)
				if err != nil {
					return err
				}
				if initial == nil {
					initial = old
				}
				if initial.UID != old.UID || c.ResourceVersion != "" && old.ResourceVersion != c.ResourceVersion {
					return conflict("The service changed. Refresh and retry")
				}
			}
			out, err = m.apply(ctx, t, c, old)
			if !apierrors.IsConflict(err) || c.Op == Create || c.Op == Update || c.ResourceVersion != "" {
				return err
			}
		}
		return conflict("The service changed. Refresh and retry")
	})
	return out, err
}

func safetyExit(c *Change) bool {
	return c.Op == Pause || c.Op == Scale && ptr.Deref(c.Replicas, -1) == 0
}
func isGrowth(op string, old, d *apps.Deployment, rollout bool) bool {
	if old == nil {
		return replicas(d) > 0
	}
	return rollout || replicas(d) > replicas(old) || op == Resume
}

func (c *Change) networkOnly() bool {
	return c.Op == Update && c.Network != nil && c.Template == nil && c.Strategy == nil && c.Replicas == nil
}

func (m *Manager) apply(ctx context.Context, t util.JWTMessage, c *Change, old *apps.Deployment) (*apps.Deployment, error) {
	var st state
	var d *apps.Deployment
	var err error
	if old == nil {
		d, err = newService(m.Namespace, t, &c.Input)
	} else {
		d = old.DeepCopy()
		if d.Annotations == nil {
			d.Annotations = map[string]string{}
		}
		if c.networkOnly() {
			if err := m.Member(ctx, t.AccountID, t.UserID); err != nil {
				return nil, err
			}
			if err := setOptions(d, &c.Input); err != nil {
				return nil, err
			}
			return d, m.save(ctx, &submission{token: t, op: c.Op, old: old, next: d}, true)
		}
		if !safetyExit(c) {
			st, err = observe(ctx, m.Reader, old)
		}
	}
	if err != nil {
		return nil, err
	}
	if err := setOptions(d, &c.Input); err != nil {
		return nil, err
	}
	rollout, err := modify(ctx, t, c, old, d, &st)
	if err != nil {
		return nil, err
	}
	growth := isGrowth(c.Op, old, d, rollout)
	if err := m.checkChange(ctx, t, c, old, d, &st, growth); err != nil {
		return nil, err
	}
	return d, m.save(ctx, &submission{token: t, op: c.Op, old: old, next: d, state: &st,
		growth: growth, rollout: rollout}, c.Network != nil)
}

func (m *Manager) checkChange(ctx context.Context, t util.JWTMessage, c *Change, old, d *apps.Deployment, st *state, growth bool) error {
	if err := m.checkDormant(ctx, t, old, growth); err != nil {
		return err
	}
	if !growth && c.Strategy != nil && replicas(d) > 0 {
		if err := checkHA(ctx, m.Reader, d); err != nil {
			return err
		}
	}
	if growth {
		if err := m.checkGrowth(ctx, t, d, old, st); err != nil {
			return err
		}
	}
	if old != nil && !growth && c.Network != nil {
		if err := m.Member(ctx, t.AccountID, t.UserID); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) checkDormant(ctx context.Context, t util.JWTMessage, old *apps.Deployment, growth bool) error {
	if old == nil && !growth {
		return m.Member(ctx, t.AccountID, t.UserID)
	}
	return nil
}
func modify(ctx context.Context, t util.JWTMessage, c *Change, old, d *apps.Deployment, st *state) (bool, error) {
	switch c.Op {
	case Pause:
		d.Spec.Paused = true
		return false, nil
	case Resume:
		d.Spec.Paused = false
		return pendingTemplate(d, st), nil
	case Scale:
		if c.Replicas == nil {
			return false, invalid("Specify replicas")
		}
		if replicas(d) == 0 {
			return false, nil
		}
		if d.Spec.Paused {
			return false, conflict("Resume the service before scaling")
		}
	case Restart, Rollback:
		if d.Spec.Paused {
			return false, conflict("Resume the service first")
		}
		if c.Op == Rollback {
			return true, restore(d, st, c.Revision)
		}
		if st.rolling(d) {
			return false, conflict("Wait for the rollout to finish before restarting")
		}
		if d.Spec.Template.Annotations == nil {
			return false, conflict("The service has no template metadata")
		}
		d.Spec.Template.Annotations[restartKey] = time.Now().UTC().Format(time.RFC3339Nano)
		return true, nil
	case Create, Update:
		return editTemplate(ctx, t, c.Template, old, d, st)
	default:
		return false, invalid("Unknown service operation")
	}
	return false, nil
}

func editTemplate(ctx context.Context, t util.JWTMessage, input *Template, old, d *apps.Deployment, st *state) (bool, error) {
	changedReplicas := old != nil && replicas(old) != replicas(d)
	if changedReplicas && d.Spec.Paused {
		return false, conflict("Resume the service before changing replicas")
	}
	if input == nil {
		return false, nil
	}
	template, err := BuildTemplate(input, d.Labels)
	if err != nil {
		return false, err
	}
	if err := authorizeMounts(ctx, t, &template); err != nil {
		return false, err
	}
	if old != nil {
		if stamp := old.Spec.Template.Annotations[restartKey]; stamp != "" {
			template.Annotations[restartKey] = stamp
		}
		if equality.Semantic.DeepDerivative(template, old.Spec.Template) && sameTemplate(input, &old.Spec.Template) {
			return false, nil
		}
		if changedReplicas {
			return false, invalid("Update the template and replica count separately")
		}
		if st.rolling(old) {
			return false, conflict("Wait for the current rollout to finish")
		}
	}
	d.Spec.Template = template
	return true, nil
}

func pendingTemplate(d *apps.Deployment, st *state) bool {
	for _, rs := range st.Sets {
		if ptr.Deref(rs.Spec.Replicas, 1) == 0 && rs.Status.Replicas == 0 {
			continue
		}
		current := cleanTemplate(&rs.Spec.Template)
		if equality.Semantic.DeepEqual(current, &d.Spec.Template) {
			return false
		}
	}
	return true
}

func (m *Manager) checkGrowth(ctx context.Context, t util.JWTMessage, d, old *apps.Deployment, st *state) error {
	if err := m.Member(ctx, t.AccountID, t.UserID); err != nil {
		return err
	}
	caps, err := m.Capabilities(ctx)
	if err != nil {
		return err
	}
	if !caps.CanCreate {
		return conflict(caps.Reason)
	}
	if old != nil && replicas(d) > replicas(old) {
		entries, err := m.List(ctx)
		if err != nil {
			return err
		}
		if err := st.canGrow(old, entries[workload.DeploymentKey(d)].CooldownUntil, time.Now()); err != nil {
			return err
		}
	}
	before := d.Spec.Template.DeepCopy()
	if err := authorizeMounts(ctx, t, &d.Spec.Template); err != nil {
		return err
	}
	if old != nil && replicas(old) != replicas(d) && !equality.Semantic.DeepEqual(before, &d.Spec.Template) {
		return conflict("Mount permissions changed. Update the service template before scaling")
	}
	if m.EnsureQueue != nil {
		if err := m.EnsureQueue(ctx, t); err != nil {
			return err
		}
	}
	return checkHA(ctx, m.Reader, d)
}

type submission struct {
	token           util.JWTMessage
	op              string
	old, next       *apps.Deployment
	state           *state
	growth, rollout bool
}

func (m *Manager) submit(ctx context.Context, sub *submission, write func(context.Context, *apps.Deployment, bool) error) error {
	t, op, old, d := sub.token, sub.op, sub.old, sub.next
	st, growth, rollout := sub.state, sub.growth, sub.rollout
	down := old != nil && replicas(old) > replicas(d)
	if !growth && !down {
		return write(ctx, d, old == nil)
	}
	var registration reclaim.Reservation
	var err error
	if growth {
		registration, err = reclaim.BeginDeployment(ctx, d, d.Labels[workload.Instance], d.ResourceVersion)
		if err != nil {
			return err
		}
		registration.BindSubmission(d)
	}
	item := workload.Reservation{Key: workload.DeploymentKey(d), AccountID: t.AccountID, UserID: t.UserID,
		Queue: d.Labels[workload.Queue], Op: op, Generation: d.Generation + 1, BaseRV: d.ResourceVersion, RequestID: uuid.NewString(),
		State: workload.Pending, LeaseUntil: time.Now().Add(workload.Lease), Resources: peak(old, d, &st.Live, rollout)}
	if down {
		item.State = workload.Cooldown
		item.CooldownUntil = time.Now().Add(workload.CooldownPeriod)
	}
	if growth {
		if err := m.checkLimit(ctx, &item); err != nil {
			registration.Release()
			return err
		}
	}
	if growth {
		bounded, cancel, err := registration.SubmissionContext(ctx)
		if err != nil {
			registration.Release()
			return err
		}
		defer cancel()
		ctx = bounded
	}
	d.Annotations[submissionKey] = item.RequestID
	if err := m.Put(ctx, &item); err != nil {
		registration.Release()
		return err
	}
	err = write(ctx, d, old == nil)
	registration.CompleteSubmission(err)
	if err != nil {
		// Never remove on an ambiguous result. Recovery reads the object under the same lock.
		item.State = workload.Unknown
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), workload.Lease)
		defer cancel()
		if markErr := m.Put(recovery, &item); markErr != nil {
			return errors.Join(err, markErr)
		}
	}
	return err
}

func (m *Manager) checkLimit(ctx context.Context, item *workload.Reservation) error {
	limit, err := m.Quota(ctx, item.UserID, item.AccountID, item.Queue)
	if err != nil {
		return err
	}
	if !limit.Enabled {
		return nil
	}
	usage, err := m.Authoritative(ctx)
	if err != nil {
		return err
	}
	used := usage.Total(item.UserID, item.Queue, item.Key)
	item.Resources = workload.Max(item.Resources, usage[item.Key].Resources)
	if service.EvaluateQueueQuota(limit, used, item.Resources).Exceeded {
		return bizerr.Conflict.JobAdmissionFailed.New("The projected peak exceeds your queue quota")
	}
	return nil
}

func (m *Manager) write(ctx context.Context, d *apps.Deployment, create bool) error {
	if m.REST == nil {
		if create {
			return m.Writer.Create(ctx, d)
		}
		return m.Writer.Update(ctx, d)
	}
	req := m.REST.Post()
	if !create {
		req = m.REST.Put().Name(d.Name)
	}
	return req.Namespace(d.Namespace).Resource("deployments").MaxRetries(0).Body(d).Do(ctx).Into(d)
}

type Revision struct {
	Revision int64  `json:"revision"`
	Name     string `json:"name"`
	Image    string `json:"image"`
}

func revisions(st *state) []Revision {
	result := make([]Revision, 0, len(st.Sets))
	for _, rs := range st.Sets {
		n, err := strconv.ParseInt(rs.Annotations[revisionKey], 10, 64)
		if err != nil || n < 1 || len(rs.Spec.Template.Spec.Containers) == 0 {
			continue
		}
		result = append(result, Revision{Revision: n, Name: rs.Name, Image: rs.Spec.Template.Spec.Containers[0].Image})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Revision > result[j].Revision })
	return result
}

func cleanTemplate(template *v1.PodTemplateSpec) *v1.PodTemplateSpec {
	t := template.DeepCopy()
	delete(t.Labels, apps.DefaultDeploymentUniqueLabelKey)
	for k := range t.Annotations {
		if strings.HasPrefix(k, "deployment.kubernetes.io/") {
			delete(t.Annotations, k)
		}
	}
	return t
}

func restore(d *apps.Deployment, st *state, revision int64) error {
	for _, rs := range st.Sets {
		n, err := strconv.ParseInt(rs.Annotations[revisionKey], 10, 64)
		if err != nil || n != revision || revision <= 0 || !metav1.IsControlledBy(rs, d) {
			continue
		}
		target := cleanTemplate(&rs.Spec.Template)
		if target.Labels[workload.Instance] != d.Labels[workload.Instance] {
			return conflict("Revision belongs to another service instance")
		}
		d.Spec.Template = *target
		return nil
	}
	return bizerr.NotFound.K8sResourceNotFound.New("Service revision not found")
}

func (m *Manager) Revisions(ctx context.Context, t util.JWTMessage, name string) ([]Revision, error) {
	d, err := m.Get(ctx, t, name, false)
	if err != nil {
		return nil, err
	}
	st, err := observe(ctx, m.Reader, d)
	return revisions(&st), err
}
