package cleaner

import (
	corev1 "k8s.io/api/core/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/pkg/monitor"
)

// GPUWindowEvidence summarizes a policy window without executing cleanup.
type GPUWindowEvidence struct {
	Match            string `json:"match"`
	CompleteCoverage bool   `json:"completeCoverage"`
	RequestedGPUs    int64  `json:"requestedGPUs"`
	CoveredGPUs      int64  `json:"coveredGPUs"`
	MatchingPods     int    `json:"matchingPods"`
}

// ObserveJobGPUWindow uses the cleaner's current-Pod and per-device checks.
// One verified low device meets the window condition even if others are unknown.
func ObserveJobGPUWindow(job *batch.Job, pods []corev1.Pod, window monitor.GPUUsageWindow, limited bool) GPUWindowEvidence {
	result := GPUWindowEvidence{Match: "insufficient"}
	incomplete := limited
	for i := range pods {
		pod := &pods[i]
		owner := volcanoJobOwner(pod)
		if owner == nil || owner.UID != job.UID || owner.Name != job.Name || pod.Namespace != job.Namespace {
			continue
		}
		requested := requestedNvidiaGPUs(pod)
		samples := window[pod.Name]
		if requested == 0 && len(samples) == 0 {
			continue
		}
		low, covered := podGPUUsage(pod, samples)
		result.RequestedGPUs += requested
		result.CoveredGPUs += covered
		if low {
			result.MatchingPods++
		}
		incomplete = incomplete || requested == 0 || covered < requested
	}
	result.CompleteCoverage = !incomplete && result.RequestedGPUs > 0
	if result.MatchingPods > 0 {
		result.Match = "matched"
	} else if result.CompleteCoverage {
		result.Match = "not_matched"
	}
	return result
}
