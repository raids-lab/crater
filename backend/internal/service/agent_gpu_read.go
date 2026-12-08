package service

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/monitor"
)

type AgentGPUUtilization struct {
	Source           string            `json:"source"`
	ObservedAt       time.Time         `json:"observedAt"`
	WindowSeconds    int               `json:"windowSeconds"`
	Sampling         string            `json:"sampling"`
	Status           string            `json:"status"`
	Truncated        bool              `json:"truncated"`
	UnobservedNodes  []string          `json:"unobservedNodes,omitempty"`
	JobLookupLimited bool              `json:"jobLookupLimited"`
	Items            []AgentGPUReading `json:"items"`
}

type AgentGPUReading struct {
	Node            string            `json:"node"`
	Device          string            `json:"device"`
	Model           string            `json:"model,omitempty"`
	UtilPercent     *float32          `json:"utilPercent,omitempty"`
	UtilSampledAt   *time.Time        `json:"utilSampledAt,omitempty"`
	MemoryUsedMiB   *float32          `json:"memoryUsedMiB,omitempty"`
	MemorySampledAt *time.Time        `json:"memorySampledAt,omitempty"`
	Workload        *agentGPUWorkload `json:"workload,omitempty"`
}

type agentGPUWorkload struct {
	AuthorizedJob string    `json:"authorizedJob"`
	SampledAt     time.Time `json:"sampledAt"`
}

func (s *AgentJobDiagnosticService) GetGPUUtilization(
	ctx context.Context, claims *AgentContextClaims, source monitor.PrometheusInterface,
	nodes []string, device string, window time.Duration,
) (*AgentGPUUtilization, error) {
	now := time.Now()
	result := &AgentGPUUtilization{
		Source: "Prometheus DCGM", ObservedAt: now, WindowSeconds: int(window.Seconds()),
		Sampling: "latest_valid_sample_per_metric_by_node_and_gpu_index",
		Status:   agentEvidenceUnavailable, Items: make([]AgentGPUReading, 0),
	}
	if source == nil {
		return result, nil
	}
	rows, err := source.QueryGPUReadings(ctx, nodes, device, window, now)
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "GPU monitoring query failed")
	}
	observed := make(map[string]bool, len(nodes))
	for _, row := range rows {
		observed[row.Node] = true
	}
	// Never return Pod identities from the metric labels. Resolve and authorize
	// only a bounded set of current Pods before associating a Crater job.
	jobs := make(map[string]string)
	const maxReadings = 48
	result.Truncated = len(rows) > maxReadings
	for i := range rows[:min(len(rows), maxReadings)] {
		row := &rows[i]
		item := AgentGPUReading{Node: row.Node, Device: row.Device, Model: row.Model,
			UtilPercent: row.UtilPercent, UtilSampledAt: row.UtilSampledAt,
			MemoryUsedMiB: row.MemoryUsedMiB, MemorySampledAt: row.MemorySampledAt}
		if row.Namespace != "" && row.Pod != "" && row.AssociationSampledAt != nil {
			key := row.Node + "/" + row.Namespace + "/" + row.Pod + "/" + row.AssociationSampledAt.Format(time.RFC3339Nano)
			job, known := jobs[key]
			if !known && len(jobs) < 12 {
				job = s.authorizeMetricPod(ctx, claims, row)
				jobs[key] = job
			} else if !known {
				result.JobLookupLimited = true
			}
			if job != "" {
				item.Workload = &agentGPUWorkload{AuthorizedJob: job, SampledAt: *row.AssociationSampledAt}
			}
		}
		result.Items = append(result.Items, item)
	}
	for _, node := range nodes {
		if !observed[node] {
			result.UnobservedNodes = append(result.UnobservedNodes, node)
		}
	}
	if len(result.Items) > 0 {
		result.Status = AgentEvidenceAvailable
	}
	return result, nil
}

func (s *AgentJobDiagnosticService) authorizeMetricPod(ctx context.Context, claims *AgentContextClaims, row *monitor.GPUReading) string {
	if s.kubeClient == nil || ctx.Err() != nil {
		return ""
	}
	pod, err := s.kubeClient.CoreV1().Pods(row.Namespace).Get(ctx, row.Pod, metav1.GetOptions{})
	if err != nil || pod.Spec.NodeName != row.Node {
		return ""
	}
	if row.AssociationSampledAt == nil || row.AssociationSampledAt.Before(pod.CreationTimestamp.Time) {
		return ""
	}
	name := pod.Labels[batch.JobNameKey]
	if name == "" {
		return ""
	}
	job, err := s.getAuthorizedJob(ctx, claims.UserID, claims.AccountID, claims.IdentityScope, name)
	if err != nil || job.Attributes.Data() == nil || !agentPodOwnedBy(pod, job.Attributes.Data()) {
		return ""
	}
	return job.JobName
}
