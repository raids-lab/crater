package inference

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
)

// KthenaMetricSummary reports only samples present in Prometheus.
type KthenaMetricSummary struct {
	Average *float32 `json:"average,omitempty"`
	Peak    *float32 `json:"peak,omitempty"`
}

// KthenaPodStatistics describes resource usage over one completed Pod's recorded lifetime.
type KthenaPodStatistics struct {
	PodName   string               `json:"podName"`
	From      time.Time            `json:"from"`
	To        time.Time            `json:"to"`
	CPUCores  *KthenaMetricSummary `json:"cpuCores,omitempty"`
	MemoryMiB *KthenaMetricSummary `json:"memoryMiB,omitempty"`
	GPUUtil   *KthenaMetricSummary `json:"gpuUtilization,omitempty"`
	GPUMemMiB *KthenaMetricSummary `json:"gpuMemoryMiB,omitempty"`
}

// PodStatistics uses durable Pod ownership records after Kubernetes removes the Pod.
func (s *Service) PodStatistics(ctx context.Context, obj *unstructured.Unstructured, uid string) (*KthenaPodStatistics, error) {
	userID, accountID, ok := servingUsagePrincipal(obj)
	id := obj.GetLabels()[kthena.PodDeploymentLabel]
	if !ok || id == "" || s.billing == nil {
		return nil, bizerr.NotFound.DataBaseNotFound.New("completed deployment Pod not found")
	}
	run, err := s.billing.ServingPodUsage(ctx, id, userID, accountID, obj.GetNamespace(), uid)
	if err != nil {
		return nil, bizerr.Internal.ServiceError.Wrap(err, "read deployment Pod history failed")
	}
	if run == nil {
		return nil, bizerr.NotFound.DataBaseNotFound.New("completed deployment Pod not found")
	}
	if s.metrics == nil {
		return nil, bizerr.Internal.ServiceError.New("resource monitoring is unavailable")
	}
	name, profile, err := s.metrics.QueryPodProfileByUID(ctx, obj.GetNamespace(), run.UID, run.StartedAt, run.EndedAt)
	if err != nil {
		return nil, bizerr.Internal.ThirdPartyApiError.Wrap(err, "read deployment Pod statistics failed")
	}
	if profile == nil {
		return nil, nil
	}
	summary := func(avg, peak *float32) *KthenaMetricSummary {
		if avg == nil && peak == nil {
			return nil
		}
		return &KthenaMetricSummary{Average: avg, Peak: peak}
	}
	result := &KthenaPodStatistics{
		PodName: name, From: run.StartedAt, To: run.EndedAt,
		CPUCores:  summary(profile.CPUUsageAvg, profile.CPUUsageMax),
		MemoryMiB: summary(profile.CPUMemAvg, profile.CPUMemMax),
		GPUUtil:   summary(profile.GPUUtilAvg, profile.GPUUtilMax),
		GPUMemMiB: summary(profile.GPUMemAvg, profile.GPUMemMax),
	}
	if result.CPUCores == nil && result.MemoryMiB == nil && result.GPUUtil == nil && result.GPUMemMiB == nil {
		return nil, nil
	}
	return result, nil
}
