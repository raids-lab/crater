package deployment

import (
	"context"
	"errors"
	"strings"
	"time"

	apps "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/service/workloadlock"
	"github.com/raids-lab/crater/pkg/utils"
)

type Reservations struct{ Store workload.Store }

const checkInterval = 10 * time.Second

func (w *Reservations) Start(ctx context.Context) error {
	timer := time.NewTicker(checkInterval)
	defer timer.Stop()
	for {
		if err := SweepHostClaims(ctx, w.Store, "", time.Now()); err != nil {
			klog.Warningf("Service host claim recovery: %v", err)
		}
		if err := w.Sweep(ctx, time.Now()); err != nil {
			klog.Warningf("Workload reservation recovery: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
	}
}

func (w *Reservations) Sweep(ctx context.Context, now time.Time) error {
	items, err := w.Store.List(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for key := range items {
		item := items[key]
		err := workloadlock.With(ctx, item.AccountID, item.UserID, func() error {
			current, err := w.Store.List(ctx)
			if err != nil {
				return err
			}
			entry, ok := current[key]
			if !ok || entry.AccountID != item.AccountID || entry.UserID != item.UserID {
				return nil
			}
			if now.Before(entry.CooldownUntil) {
				return nil
			}
			done, err := w.settled(ctx, &entry, now)
			if err != nil {
				return err
			}
			if done {
				return w.Store.Change(ctx, key, func(*workload.Reservation) *workload.Reservation { return nil })
			}
			if strings.HasPrefix(key, "deployment/") && entry.State == workload.Pending && entry.LeaseUntil.Sub(now) < 2*checkInterval {
				entry.LeaseUntil = now.Add(workload.Lease)
				return w.Store.Put(ctx, &entry)
			}
			return nil
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (w *Reservations) settled(ctx context.Context, e *workload.Reservation, now time.Time) (bool, error) {
	parts := strings.Split(e.Key, "/")
	key := client.ObjectKey{Namespace: parts[1], Name: parts[2]}
	if key.Namespace != w.Store.Namespace {
		return false, bizerr.Internal.ServiceError.New("unexpected reservation namespace")
	}
	if parts[0] == "vcjob" {
		return w.jobSettled(ctx, key, parts[3], now.After(e.LeaseUntil))
	}
	d := &apps.Deployment{}
	err := w.Store.Reader.Get(ctx, key, d)
	if apierrors.IsNotFound(err) || err == nil && d.Labels[workload.Instance] != parts[3] {
		return w.absent(ctx, e, now)
	}
	if err != nil {
		return false, err
	}
	if d.Annotations[submissionKey] != e.RequestID {
		e.State = workload.Unknown
		return d.ResourceVersion != e.BaseRV || now.After(e.LeaseUntil), nil
	}
	st, err := observe(ctx, w.Store.Reader, d)
	if err != nil {
		return false, err
	}
	return d.Generation >= e.Generation && !st.rolling(d) && st.converged(d), nil
}

func (w *Reservations) jobSettled(ctx context.Context, key client.ObjectKey, id string, expired bool) (bool, error) {
	var job batch.Job
	if err := w.Store.Reader.Get(ctx, key, &job); err != nil {
		return apierrors.IsNotFound(err), client.IgnoreNotFound(err)
	}
	if string(job.UID) != id || utils.IsJobPhaseTerminal(job.Status.State.Phase) {
		return true, nil
	}
	var groups scheduling.PodGroupList
	if err := w.Store.Reader.List(ctx, &groups, client.InNamespace(key.Namespace)); err != nil {
		return false, err
	}
	for i := range groups.Items {
		g := &groups.Items[i]
		if metav1.IsControlledBy(g, &job) && utils.IsPodGroupAdmitted(g.Status.Phase) {
			return true, nil
		}
	}
	return expired, nil
}
func (w *Reservations) absent(ctx context.Context, e *workload.Reservation, now time.Time) (bool, error) {
	// Never renew a missing object's lease. Retain the entry until its Pods have drained.
	e.State = workload.Unknown
	if now.Before(e.LeaseUntil) {
		return false, nil
	}
	usage, err := w.Store.Services(ctx)
	if err != nil {
		return false, err
	}
	return len(usage[e.Key].Resources) == 0, nil
}
