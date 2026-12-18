// Package hostclaim serializes exclusive subdomain allocation across Crater writers.
package hostclaim

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	Name       = "crater-service-host-claims"
	managedBy  = "crater.raids.io/managed-by"
	managed    = "custom-service"
	WriteLimit = 30 * time.Second
)

type Store struct {
	Reader    client.Reader // uncached, including the cluster-wide conflict scan
	Writer    client.Writer
	Namespace string
}

type Claim struct {
	DeploymentKey string `json:"deploymentKey"`
	PortName      string `json:"portName"`
	OwnerUID      string `json:"ownerUID,omitempty"`
	RequestID     string `json:"requestID,omitempty"`
	Expires       int64  `json:"expires,omitempty"`
}

// Change re-runs the checks on every CAS attempt, including the first-create race.
func (s Store) Change(ctx context.Context, fn func(map[string]Claim) error) error {
	return retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		key := client.ObjectKey{Namespace: s.Namespace, Name: Name}
		var cm v1.ConfigMap
		err := s.Reader.Get(ctx, key, &cm)
		create := apierrors.IsNotFound(err)
		if create {
			cm.ObjectMeta = metav1.ObjectMeta{Name: Name, Namespace: s.Namespace, Labels: map[string]string{managedBy: managed}}
		} else if err != nil {
			return err
		} else if cm.Labels[managedBy] != managed {
			return errors.New("unexpected host claims owner")
		}
		entries := make(map[string]Claim, len(cm.Data))
		for host, raw := range cm.Data {
			var c Claim
			if json.Unmarshal([]byte(raw), &c) != nil || c.DeploymentKey == "" || c.PortName == "" {
				return errors.New("invalid host claim")
			}
			entries[host] = c
		}
		before := maps.Clone(entries)
		if err := fn(entries); err != nil || maps.Equal(entries, before) {
			return err
		}
		cm.Data = make(map[string]string, len(entries))
		for host, c := range entries {
			raw, err := json.Marshal(c)
			if err != nil {
				return err
			}
			cm.Data[host] = string(raw)
		}
		if create {
			return s.Writer.Create(ctx, &cm)
		}
		return s.Writer.Update(ctx, &cm)
	})
}

func Matches(ing *net.Ingress, host string) bool {
	label, suffix, _ := strings.Cut(host, ".")
	for _, rule := range ing.Spec.Rules {
		h := strings.TrimSuffix(strings.ToLower(rule.Host), ".")
		if h == host || label != "" && h == "*."+suffix {
			return true
		}
	}
	return false
}

type Ticket struct {
	store    Store
	id       string
	previous map[string]Claim
}

func (t *Ticket) RequestID() string { return t.id }

func conflict() error {
	return bizerr.Conflict.IngressHostConflict.New("This Ingress host is already in use")
}

func (prev Claim) conflictsWith(next Claim) bool {
	return prev.DeploymentKey != next.DeploymentKey || prev.PortName != next.PortName ||
		prev.OwnerUID != "" && prev.OwnerUID != next.OwnerUID || prev.RequestID != ""
}

// check runs inside Change so every CAS retry also repeats the cluster scan.
func (s Store) check(ctx context.Context, entries, wanted map[string]Claim, own func(string, *net.Ingress) bool) error {
	for host, next := range wanted {
		if next.DeploymentKey == "" || next.PortName == "" || len(validation.IsDNS1123Subdomain(host)) != 0 {
			return bizerr.BadRequest.ParameterError.New("Invalid Ingress host or port name")
		}
		prev, exists := entries[host]
		if exists && prev.conflictsWith(next) {
			return conflict()
		}
	}
	var list net.IngressList
	if err := s.Reader.List(ctx, &list); err != nil {
		return err
	}
	for i := range list.Items {
		ing := &list.Items[i]
		for host := range wanted {
			if Matches(ing, host) && (own == nil || !own(host, ing)) {
				return conflict()
			}
		}
	}
	return nil
}

var ErrMissing = errors.New("ingress host claim is missing or incomplete")

// Ensure repairs claims for an already persisted parent without opening a
// submission ticket. Read-only callers verify the same invariants.
func (s Store) Ensure(ctx context.Context, wanted map[string]Claim, own func(string, *net.Ingress) bool, apply bool) error {
	if len(wanted) == 0 {
		return nil
	}
	return s.Change(ctx, func(entries map[string]Claim) error {
		if err := s.check(ctx, entries, wanted, own); err != nil {
			return err
		}
		for host, next := range wanted {
			if !apply && entries[host] != next {
				return ErrMissing
			}
			if apply {
				entries[host] = next
			}
		}
		return nil
	})
}

func (s Store) Reserve(ctx context.Context, wanted map[string]Claim, own func(string, *net.Ingress) bool) (*Ticket, error) {
	if len(wanted) == 0 {
		return nil, nil
	}
	t := &Ticket{store: s, id: uuid.NewString()}
	err := s.Change(ctx, func(entries map[string]Claim) error {
		if err := s.check(ctx, entries, wanted, own); err != nil {
			return err
		}
		t.previous = make(map[string]Claim)
		for host, next := range wanted {
			t.previous[host] = entries[host]
			next.RequestID = t.id
			next.Expires = time.Now().Add(3 * WriteLimit).Unix()
			entries[host] = next
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Finish only changes entries still bearing this request's token. Restoring
// previous entries preserves a working route if a multi-host update fails.
func (t *Ticket) Finish(ctx context.Context, commit bool, uid string) error {
	if t == nil {
		return nil
	}
	return t.store.Change(ctx, func(entries map[string]Claim) error {
		for host, old := range t.previous {
			c := entries[host]
			if c.RequestID != t.id {
				if commit {
					return errors.New("host reservation changed before commit")
				}
				continue
			}
			switch {
			case commit:
				c.OwnerUID, c.RequestID, c.Expires = uid, "", 0
				entries[host] = c
			case old.DeploymentKey != "":
				entries[host] = old
			default:
				delete(entries, host)
			}
		}
		return nil
	})
}
