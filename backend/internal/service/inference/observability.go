package inference

import (
	"context"
	"io"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/pkg/jobevents"
)

// KthenaEvent contains the event fields displayed in the deployment timeline.
type KthenaEvent struct {
	ID                 string                 `json:"id"`
	Type               string                 `json:"type"`
	Reason             string                 `json:"reason"`
	Message            string                 `json:"message"`
	ReportingComponent string                 `json:"reportingComponent,omitempty"`
	LastTimestamp      time.Time              `json:"lastTimestamp"`
	InvolvedObject     corev1.ObjectReference `json:"involvedObject"`
}

// Events reads events for the deployment and its currently associated Pods.
func (s *Service) Events(ctx context.Context, serving *unstructured.Unstructured) ([]KthenaEvent, error) {
	pods, err := kthena.DeploymentPods(ctx, s.kubeClient, serving)
	if err != nil {
		return nil, bizerr.Internal.K8sServiceError.Wrap(err, "list deployment Pods failed")
	}
	uids := []types.UID{serving.GetUID()}
	if groups := s.observeServingGroups(ctx, true); groups != nil {
		for i := range groups.Items {
			group := &groups.Items[i]
			if kthena.OwnsPodGroup(serving, group) {
				uids = append(uids, group.UID)
			}
		}
	}
	for i := range pods {
		uids = append(uids, pods[i].UID)
	}
	result := make([]KthenaEvent, 0)
	for _, uid := range uids {
		events, err := jobevents.ListForUID(ctx, s.kubeClient, serving.GetNamespace(), uid)
		if err != nil {
			return nil, bizerr.Internal.K8sServiceError.Wrap(err, "list deployment events failed")
		}
		for i := range events {
			event := &events[i]
			at := event.LastTimestamp.Time
			if event.Series != nil {
				at = event.Series.LastObservedTime.Time
			}
			if at.IsZero() {
				at = event.EventTime.Time
			}
			if at.IsZero() {
				at = event.CreationTimestamp.Time
			}
			result = append(result, KthenaEvent{
				ID: string(event.UID), Type: event.Type, Reason: event.Reason, Message: event.Message, LastTimestamp: at,
				ReportingComponent: nonEmpty(event.ReportingController, event.Source.Component),
				InvolvedObject:     corev1.ObjectReference{Kind: event.InvolvedObject.Kind, Name: event.InvolvedObject.Name},
			})
		}
	}
	return result, nil
}

func (s *Service) ownedPod(
	ctx context.Context, serving *unstructured.Unstructured, name string, uid types.UID,
) (*corev1.Pod, error) {
	pod, err := s.kubeClient.CoreV1().Pods(serving.GetNamespace()).Get(ctx, name, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		return nil, bizerr.NotFound.K8sResourceNotFound.New("deployment Pod no longer exists")
	case err != nil:
		return nil, bizerr.Internal.K8sServiceError.Wrap(err, "read deployment Pod failed")
	case uid == "" || pod.UID != uid || !kthena.OwnsPod(serving, pod):
		return nil, bizerr.NotFound.K8sResourceNotFound.New("deployment Pod no longer exists")
	}
	return pod, nil
}

// OpenPodLog validates the authorized Pod incarnation again before returning log bytes.
func (s *Service) OpenPodLog(
	ctx context.Context, serving *unstructured.Unstructured, name string, uid types.UID, options *corev1.PodLogOptions,
) (io.ReadCloser, error) {
	pod, err := s.ownedPod(ctx, serving, name, uid)
	if err != nil {
		return nil, err
	}
	hasContainer := func(c corev1.Container) bool { return c.Name == options.Container }
	if !slices.ContainsFunc(pod.Spec.Containers, hasContainer) && !slices.ContainsFunc(pod.Spec.InitContainers, hasContainer) {
		return nil, bizerr.NotFound.K8sResourceNotFound.New("container does not belong to the deployment Pod")
	}
	logs, err := s.kubeClient.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, options).Stream(ctx)
	if err != nil {
		if apierrors.IsBadRequest(err) {
			return nil, bizerr.Conflict.ResourceStatusError.New("container logs are unavailable yet; check the Pod status")
		}
		if apierrors.IsNotFound(err) {
			return nil, bizerr.NotFound.K8sResourceNotFound.New("deployment Pod logs no longer exist")
		}
		return nil, bizerr.Internal.K8sServiceError.Wrap(err, "open deployment Pod logs failed")
	}
	// Kubernetes addresses logs by Pod name. Verify that it still resolves to the requested UID.
	if _, err := s.ownedPod(ctx, serving, name, uid); err != nil {
		_ = logs.Close()
		return nil, err
	}
	return logs, nil
}

// KthenaPodMetrics projects the existing Prometheus profile to the deployment monitoring view.
type KthenaPodMetrics struct {
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	CPUCores  *float32  `json:"cpuCores,omitempty"`
	MemoryMiB *float32  `json:"memoryMiB,omitempty"`
	GPUUtil   *float32  `json:"gpuUtilization,omitempty"`
	GPUMemMiB *float32  `json:"gpuMemoryMiB,omitempty"`
}

// PodMetrics queries the last 15 minutes of the selected Pod's current incarnation.
func (s *Service) PodMetrics(
	ctx context.Context, serving *unstructured.Unstructured, name string, uid types.UID,
) (*KthenaPodMetrics, error) {
	pod, err := s.ownedPod(ctx, serving, name, uid)
	if err != nil {
		return nil, err
	}
	if s.metrics == nil {
		return nil, bizerr.Internal.ServiceError.New("resource monitoring is unavailable")
	}
	now := time.Now()
	from := now.Add(-15 * time.Minute)
	if pod.CreationTimestamp.After(from) {
		from = pod.CreationTimestamp.Time
	}
	profile, err := s.metrics.QueryProfileDataContext(ctx, pod.Namespace, []string{pod.Name}, from, now)
	if err != nil {
		return nil, bizerr.Internal.ThirdPartyApiError.Wrap(err, "read deployment Pod metrics failed")
	}
	if _, err := s.ownedPod(ctx, serving, name, uid); err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, nil
	}
	return &KthenaPodMetrics{From: from, To: now, CPUCores: profile.CPUUsageAvg, MemoryMiB: profile.CPUMemAvg,
		GPUUtil: profile.GPUUtilAvg, GPUMemMiB: profile.GPUMemAvg}, nil
}
