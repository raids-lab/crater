package inference

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"gorm.io/datatypes"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/service"
)

const servingBillingFinalizer = "crater.raids.io/serving-billing"

// Run independently of the serving feature switch: disabling the UI must not
// stop accounting or strand deleting Pods with billing finalizers.
func (r *KthenaReconciler) reconcileBilling(ctx context.Context) error {
	if r.mgr.billing == nil || r.mgr.kubeClient == nil {
		return nil
	}
	pods, err := r.mgr.kubeClient.CoreV1().Pods(r.mgr.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: kthena.ManagedByLabel + "=" + kthena.ManagedByValue,
	})
	if err != nil {
		return err
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if err := r.observeBillingPod(ctx, pod); err != nil {
			klog.Errorf("meter serving pod %s: %v", pod.Name, err)
		}
	}
	return nil
}

func (r *KthenaReconciler) observeBillingPod(ctx context.Context, pod *corev1.Pod) error {
	if pod.DeletionTimestamp == nil {
		base := pod.DeepCopy()
		controllerutil.AddFinalizer(pod, servingBillingFinalizer)
		pod.Spec.SchedulingGates = slices.DeleteFunc(pod.Spec.SchedulingGates, func(gate corev1.PodSchedulingGate) bool {
			return gate.Name == kthena.BillingGate
		})
		if len(base.Finalizers) != len(pod.Finalizers) || len(base.Spec.SchedulingGates) != len(pod.Spec.SchedulingGates) {
			// Atomically protect the Pod before permitting Volcano to schedule it.
			return r.mgr.client.Patch(ctx, pod, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
		}
	}
	usage, err := servingPodUsage(pod, time.Now())
	if err != nil {
		return err
	}
	if usage != nil {
		const observationTimeout = 5 * time.Second
		observation, cancel := context.WithTimeout(ctx, observationTimeout)
		err := r.mgr.billing.ObserveServingUsage(observation, usage)
		cancel()
		if err != nil {
			var pending *service.ServingSettlementError
			if !errors.As(err, &pending) {
				return err
			}
			klog.ErrorS(err, "deployment usage recorded, settlement pending", "podUID", pod.UID)
		}
	}
	if pod.DeletionTimestamp != nil && (usage == nil || usage.EndedAt != nil) &&
		controllerutil.ContainsFinalizer(pod, servingBillingFinalizer) {
		base := pod.DeepCopy()
		controllerutil.RemoveFinalizer(pod, servingBillingFinalizer)
		return r.mgr.client.Patch(ctx, pod, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
	}
	return nil
}

func servingPodUsage(pod *corev1.Pod, now time.Time) (*model.ServingUsage, error) {
	if pod.Spec.NodeName == "" {
		return nil, nil
	}
	userID, err := strconv.ParseUint(pod.Labels[kthena.UserIDLabel], 10, 64)
	if err != nil {
		return nil, err
	}
	accountID, err := strconv.ParseUint(pod.Labels[kthena.AccountIDLabel], 10, 64)
	if err != nil {
		return nil, err
	}
	if pod.UID == "" || pod.Labels[kthena.PodDeploymentLabel] == "" {
		return nil, nil
	}
	resources := kthena.PodRequests(&pod.Spec)
	usage := &model.ServingUsage{PodUID: string(pod.UID), DeploymentID: pod.Labels[kthena.PodDeploymentLabel],
		Namespace: pod.Namespace, ServiceName: pod.Labels["modelserving.volcano.sh/name"], UserID: uint(userID), AccountID: uint(accountID),
		Resources: datatypes.NewJSONType(resources), StartedAt: servingPodStart(pod, now), ObservedUntil: now}
	usage.EndedAt = servingPodEnd(pod, now)
	if usage.EndedAt != nil {
		usage.ObservedUntil = *usage.EndedAt
		if usage.StartedAt.After(usage.ObservedUntil) {
			// A Pod may disappear before a kubelet reports its start time.
			usage.StartedAt = usage.ObservedUntil
		}
	}
	return usage, nil
}

func servingPodEnd(pod *corev1.Pod, now time.Time) *time.Time {
	terminal := pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
	if !terminal && pod.DeletionTimestamp == nil {
		return nil
	}
	last, terminated := latestContainerFinish(pod.Status.ContainerStatuses)
	if terminal || (terminated > 0 && terminated == len(pod.Spec.Containers)) {
		initEnd, _ := latestContainerFinish(pod.Status.InitContainerStatuses)
		if initEnd.After(last) {
			last = initEnd
		}
		if !last.IsZero() {
			return &last
		}
	}
	// A lost node may never deliver terminal status. Only use the deletion deadline after it has passed.
	if pod.DeletionTimestamp != nil && !pod.DeletionTimestamp.After(now) {
		end := pod.DeletionTimestamp.Time
		return &end
	}
	if terminal {
		return &now
	}
	return nil
}

func latestContainerFinish(statuses []corev1.ContainerStatus) (latest time.Time, terminated int) {
	for i := range statuses {
		state := statuses[i].State.Terminated
		if state == nil || state.FinishedAt.IsZero() {
			continue
		}
		terminated++
		if state.FinishedAt.After(latest) {
			latest = state.FinishedAt.Time
		}
	}
	return latest, terminated
}
