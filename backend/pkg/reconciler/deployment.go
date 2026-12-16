package reconciler

import (
	"context"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	policy "k8s.io/api/policy/v1"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/service/deployment"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/service/workloadlock"
)

type DeploymentReconciler struct {
	Store    workload.Store
	Recorder record.EventRecorder
}

func (r *DeploymentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&apps.Deployment{}).
		Owns(&apps.ReplicaSet{}).
		Owns(&v1.Service{}).
		Owns(&net.Ingress{}).
		Owns(&policy.PodDisruptionBudget{}).
		Complete(r)
}

// Never write the parent. Even annotation-only writes can advance its generation.
func (r *DeploymentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Namespace != r.Store.Namespace {
		return ctrl.Result{}, nil
	}
	d := &apps.Deployment{}
	if err := r.Store.Reader.Get(ctx, req.NamespacedName, d); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if d.Labels[workload.ManagedBy] != workload.Managed || d.Labels[workload.Instance] == "" || d.DeletionTimestamp != nil {
		return ctrl.Result{}, nil
	}
	uid := d.UID
	err := workloadlock.With(ctx, workload.ID(d.Labels[workload.Account]), workload.ID(d.Labels[workload.User]), func() error {
		current := &apps.Deployment{}
		if err := r.Store.Reader.Get(ctx, req.NamespacedName, current); err != nil {
			return client.IgnoreNotFound(err)
		}
		if current.UID != uid || current.DeletionTimestamp != nil {
			return nil
		}
		if _, err := deployment.SyncChildren(ctx, r.Store, current, true); err != nil {
			return err
		}
		return deployment.SyncUses(ctx, r.Store.Reader, current)
	})
	if err != nil {
		r.Recorder.Eventf(d, v1.EventTypeWarning, "ReconciliationFailed", "Could not reconcile service resources: %v", err)
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: time.Minute}, nil
}
