package inference

import (
	"context"
	"sort"

	"strconv"
	"time"

	corev1 "k8s.io/api/core/v1"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

// KthenaReconciler repairs routing and admits queued servings. It runs under the
// controller manager's leader election and shuts down with its context.
type KthenaReconciler struct{ mgr *Service }

func NewReconciler(s *Service) *KthenaReconciler   { return &KthenaReconciler{mgr: s} }
func (*KthenaReconciler) NeedLeaderElection() bool { return true }
func (r *KthenaReconciler) Start(ctx context.Context) error {
	const reconcileInterval = 15 * time.Second
	ticker := time.NewTicker(reconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := r.reconcile(ctx); err != nil {
				klog.Errorf("reconcile inference deployments: %v", err)
			}
			if err := r.reconcileBilling(ctx); err != nil {
				klog.Errorf("reconcile serving billing: %v", err)
			}
		}
	}
}
func (r *KthenaReconciler) reconcile(ctx context.Context) error {
	objects,
		err := kthena.ListDeployments(ctx,
		r.mgr.client,
		r.mgr.namespace,
		client.MatchingLabels{kthena.ManagedByLabel: kthena.ManagedByValue})
	if kthena.APIAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	pods := r.pendingRuntimePods(ctx, objects)
	sort.SliceStable(objects, func(i, j int) bool {
		return objects[i].GetCreationTimestamp().Time.Before(objects[j].GetCreationTimestamp().Time)
	})
	for i := range objects {
		obj := &objects[i]
		if obj.GetDeletionTimestamp() != nil || obj.GetAnnotations()[kthena.PausedReplicasAnnotation] != "" {
			continue
		}
		stopping, err := r.enforceRuntimeLimit(ctx, obj, pods[obj.GetName()], time.Now())
		if err != nil {
			klog.ErrorS(err, "enforce model deployment runtime limit", "deployment", obj.GetName())
		}
		if stopping {
			continue
		}
		if err := r.mgr.reconcileKthenaNetworking(ctx, obj); err != nil {
			klog.Warningf("repair inference routing %s: %v", obj.GetName(), err)
			continue
		}
		desired := queuedServingReplicaCount(obj)
		if desired <= 0 {
			continue
		}
		if err := r.admit(ctx, obj, desired); err != nil {
			klog.Warningf("admit queued inference %s: %v", obj.GetName(), err)
		}
	}
	return nil
}
func (r *KthenaReconciler) pendingRuntimePods(
	ctx context.Context, objects []unstructured.Unstructured,
) map[string][]*corev1.Pod {
	var awaitingStart []unstructured.Unstructured
	for i := range objects {
		annotations := objects[i].GetAnnotations()
		if annotations[kthena.MaxRuntimeAnnotation] != "" && annotations[kthena.RuntimeDeadlineAnnotation] == "" &&
			annotations[kthena.PausedReplicasAnnotation] == "" && objects[i].GetDeletionTimestamp().IsZero() {
			awaitingStart = append(awaitingStart, objects[i])
		}
	}
	pods, err := kthena.ListPods(ctx, r.mgr.kubeClient, r.mgr.namespace, awaitingStart)
	if err != nil {
		klog.ErrorS(err, "observe model deployment start times")
	}
	return pods
}

func (r *KthenaReconciler) admit(ctx context.Context, obj *unstructured.Unstructured, desired int64) error {
	user, _ := strconv.ParseUint(obj.GetLabels()[kthena.UserIDLabel], 10, 64)
	account, _ := strconv.ParseUint(obj.GetLabels()[kthena.AccountIDLabel], 10, 64)
	return r.mgr.withAdmission(ctx, uint(user), uint(account), func() error { return r.admitLocked(ctx, obj, desired) })
}
func (r *KthenaReconciler) admitLocked(ctx context.Context, obj *unstructured.Unstructured, desired int64) error {
	labels, annotations := obj.GetLabels(), obj.GetAnnotations()
	userID, err := strconv.ParseUint(labels[kthena.UserIDLabel], 10, 64)
	if err != nil {
		return err
	}
	accountID, err := strconv.ParseUint(labels[kthena.AccountIDLabel], 10, 64)
	if err != nil {
		return err
	}
	token := util.JWTMessage{UserID: uint(userID),
		AccountID:   uint(accountID),
		Username:    annotations[kthena.UsernameAnnotation],
		AccountName: annotations[kthena.AccountAnnotation]}
	if err := service.CheckWorkloadSubmission(ctx, r.mgr.db,
		r.mgr.admissionBans,
		r.mgr.billing,
		r.mgr.quota,
		token.UserID,
		token.AccountID); err != nil {
		return err
	}
	if err := r.mgr.prepareKthenaScheduling(ctx, token); err != nil {
		return err
	}
	candidate := obj.DeepCopy()
	if err := unstructured.SetNestedField(candidate.Object, desired, "spec", "replicas"); err != nil {
		return err
	}
	err = r.mgr.validateServingQuota(ctx, candidate, token)
	if err != nil {
		return err
	}
	delete(annotations, kthena.QueuedReplicasAnnotation)
	candidate.SetAnnotations(annotations)
	return r.mgr.client.Update(ctx, candidate)
}

// enforceRuntimeLimit keeps the first assigned Pod's start and the resulting
// deadline on the deployment, so losing a Pod cannot restart its clock.
func (r *KthenaReconciler) enforceRuntimeLimit(
	ctx context.Context, obj *unstructured.Unstructured, pods []*corev1.Pod, now time.Time,
) (bool, error) {
	annotations := obj.GetAnnotations()
	minutes, _ := strconv.ParseInt(annotations[kthena.MaxRuntimeAnnotation], 10, 64)
	if minutes <= 0 || minutes > service.MaxServingRuntimeMinutes || annotations[kthena.PausedReplicasAnnotation] != "" {
		return false, nil
	}
	deadline, _ := time.Parse(time.RFC3339Nano, annotations[kthena.RuntimeDeadlineAnnotation])
	if deadline.IsZero() {
		var started time.Time
		for _, pod := range pods {
			if pod.Spec.NodeName == "" {
				continue
			}
			at := servingPodStart(pod, now)
			if started.IsZero() || at.Before(started) {
				started = at
			}
		}
		if started.IsZero() {
			return false, nil
		}
		deadline = started.Add(time.Duration(minutes) * time.Minute)
		err := r.mgr.patchDeployment(ctx, obj, func(current *unstructured.Unstructured) (bool, error) {
			latest := current.GetAnnotations()
			if latest[kthena.PausedReplicasAnnotation] != "" {
				return false, nil
			}
			if raw := latest[kthena.RuntimeDeadlineAnnotation]; raw != "" {
				var err error
				deadline, err = time.Parse(time.RFC3339Nano, raw)
				return false, err
			}
			latest[kthena.RuntimeStartedAnnotation] = started.UTC().Format(time.RFC3339Nano)
			latest[kthena.RuntimeDeadlineAnnotation] = deadline.UTC().Format(time.RFC3339Nano)
			current.SetAnnotations(latest)
			return true, nil
		})
		if err != nil {
			return false, err
		}
	}
	if now.Before(deadline) {
		return false, nil
	}
	return true, r.mgr.Stop(ctx, obj, "system", StopExpired)
}

func servingPodStart(pod *corev1.Pod, observedAt time.Time) time.Time {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodScheduled && condition.Status == corev1.ConditionTrue && !condition.LastTransitionTime.IsZero() {
			return condition.LastTransitionTime.Time
		}
	}
	if pod.Status.StartTime != nil {
		return pod.Status.StartTime.Time
	}
	return observedAt
}
