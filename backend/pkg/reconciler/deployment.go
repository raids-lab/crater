package reconciler

import (
	"context"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	policy "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

// Only completed retirements require a parent annotation patch. Host claims
// and child drift are reconciled without changing the Deployment spec.
func (r *DeploymentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Namespace != r.Store.Namespace {
		return ctrl.Result{}, nil
	}
	d := &apps.Deployment{}
	if err := r.Store.Reader.Get(ctx, req.NamespacedName, d); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, deployment.SweepHostClaims(ctx, r.Store, req.Name, time.Now())
		}
		return ctrl.Result{}, err
	}
	if d.Labels[workload.ManagedBy] != workload.Managed || d.Labels[workload.Instance] == "" || d.DeletionTimestamp != nil {
		return ctrl.Result{}, nil
	}
	err := workloadlock.With(ctx, workload.ID(d.Labels[workload.Account]), workload.ID(d.Labels[workload.User]), func() error {
		return r.reconcileLocked(ctx, req, d)
	})
	if err != nil {
		r.Recorder.Eventf(d, v1.EventTypeWarning, "ReconciliationFailed", "Could not reconcile service resources: %v", err)
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: time.Minute}, nil
}

func (r *DeploymentReconciler) reconcileLocked(ctx context.Context, req ctrl.Request, d *apps.Deployment) error {
	current := &apps.Deployment{}
	if err := r.Store.Reader.Get(ctx, req.NamespacedName, current); err != nil {
		return client.IgnoreNotFound(err)
	}
	if current.UID != d.UID || current.DeletionTimestamp != nil || current.Labels[workload.ManagedBy] != workload.Managed ||
		workload.DeploymentKey(current) != workload.DeploymentKey(d) {
		return nil
	}
	if adopting, err := deployment.Adopting(current); err != nil || adopting {
		return err
	}
	if _, err := deployment.SyncChildren(ctx, r.Store, current, true); err != nil {
		return err
	}
	if err := deployment.SweepHostClaims(ctx, r.Store, current.Name, time.Now()); err != nil {
		return err
	}
	return deployment.SyncUses(ctx, r.Store.Reader, current)
}
