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

	"github.com/raids-lab/crater/internal/bizerr"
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
		stopping, err := r.reconcileRuntime(ctx, obj, pods[obj.GetName()], time.Now())
		if err != nil {
			klog.ErrorS(err, "reconcile model deployment runtime", "deployment", obj.GetName())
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
		if annotations[kthena.RuntimeStartedAnnotation] == "" && desiredServingReplicas(&objects[i]) > 0 &&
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

// Deployments written by older versions may still have replicas waiting in annotations.
func (r *KthenaReconciler) admit(ctx context.Context, obj *unstructured.Unstructured, desired int64) error {
	userID, accountID, valid := servingUsagePrincipal(obj)
	if !valid {
		return bizerr.Conflict.ResourceStatusError.New("queued deployment is missing billing ownership")
	}
	annotations := obj.GetAnnotations()
	token := util.JWTMessage{
		UserID: userID, AccountID: accountID,
		Username: annotations[kthena.UsernameAnnotation], AccountName: annotations[kthena.AccountAnnotation],
	}
	return r.mgr.withAdmission(ctx, userID, accountID, func() error {
		if err := r.mgr.prepareSubmission(ctx, token); err != nil {
			return err
		}
		candidate := obj.DeepCopy()
		if err := unstructured.SetNestedField(candidate.Object, desired, "spec", "replicas"); err != nil {
			return err
		}
		if err := r.mgr.validateServingQuota(ctx, candidate, token); err != nil {
			return err
		}
		delete(annotations, kthena.QueuedReplicasAnnotation)
		candidate.SetAnnotations(annotations)
		return r.mgr.client.Update(ctx, candidate)
	})
}

// reconcileRuntime records the first allocation and keeps any resulting
// deadline on the deployment so replacing a Pod cannot restart its clock.
func (r *KthenaReconciler) reconcileRuntime(
	ctx context.Context, obj *unstructured.Unstructured, pods []*corev1.Pod, now time.Time,
) (bool, error) {
	annotations := obj.GetAnnotations()
	minutes, _ := strconv.ParseInt(annotations[kthena.MaxRuntimeAnnotation], 10, 64)
	if minutes < 0 || minutes > service.MaxServingRuntimeMinutes || annotations[kthena.PausedReplicasAnnotation] != "" {
		return false, nil
	}
	deadline, _ := time.Parse(time.RFC3339Nano, annotations[kthena.RuntimeDeadlineAnnotation])
	if annotations[kthena.RuntimeStartedAnnotation] == "" {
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
		var err error
		deadline, err = r.recordRuntimeStart(ctx, obj, started, time.Duration(minutes)*time.Minute)
		if err != nil {
			return false, err
		}
	}
	if minutes == 0 || deadline.IsZero() || now.Before(deadline) {
		return false, nil
	}
	return true, r.mgr.Stop(ctx, obj, "system", StopExpired)
}

func (r *KthenaReconciler) recordRuntimeStart(
	ctx context.Context, obj *unstructured.Unstructured, started time.Time, limit time.Duration,
) (time.Time, error) {
	var deadline time.Time
	err := r.mgr.updateDeployment(ctx, obj, func(current *unstructured.Unstructured) (bool, error) {
		deadline = time.Time{}
		annotations := current.GetAnnotations()
		if annotations[kthena.PausedReplicasAnnotation] != "" {
			return false, nil
		}
		if annotations[kthena.RuntimeStartedAnnotation] != "" {
			if value := annotations[kthena.RuntimeDeadlineAnnotation]; value != "" {
				var err error
				deadline, err = time.Parse(time.RFC3339Nano, value)
				return false, err
			}
			return false, nil
		}
		annotations[kthena.RuntimeStartedAnnotation] = started.UTC().Format(time.RFC3339Nano)
		if limit > 0 {
			deadline = started.Add(limit)
			annotations[kthena.RuntimeDeadlineAnnotation] = deadline.UTC().Format(time.RFC3339Nano)
		}
		current.SetAnnotations(annotations)
		return true, nil
	})
	return deadline, err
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
