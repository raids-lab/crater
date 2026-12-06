package cleaner

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/monitor"
	"github.com/raids-lab/crater/pkg/utils"
)

type gpuPodMatch struct {
	name     string
	uid      types.UID
	ownerUID types.UID
}

type lowGPUCandidate struct {
	job  *model.Job
	pods []gpuPodMatch
}

type lowGPUCandidates struct {
	deletions []lowGPUCandidate
	reminders []*model.Job
	recovered []string
	unknown   []string
	locked    []string
}

type jobGPUObservations struct {
	deletions []gpuPodMatch
	remind    bool
	hasGPU    bool
	uncertain bool
	ownerUID  types.UID
}

func classifyLowGPUUsageJobs(ctx context.Context, clients *Clients, req *CleanLowGPUUsageRequest) (lowGPUCandidates, error) {
	namespace := config.GetConfig().Namespaces.Job
	at := time.Now()
	cleanup, reminder, err := clients.PromClient.QueryGPUUsageWindows(
		ctx, namespace, req.DeletionLookbackMinutes(), req.TimeRange, req.Util, at,
	)
	if err != nil {
		return lowGPUCandidates{}, err
	}
	pods, err := clients.KubeClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return lowGPUCandidates{}, fmt.Errorf("list GPU job pods: %w", err)
	}
	observations := groupGPUObservations(pods.Items, cleanup, reminder)

	j := query.Job
	running, err := j.WithContext(ctx).Where(j.Status.Eq(string(batch.Running))).Find()
	if err != nil {
		return lowGPUCandidates{}, fmt.Errorf("list running jobs: %w", err)
	}
	now := utils.GetLocalTime()
	var candidates lowGPUCandidates
	for _, job := range running {
		observation := observations[job.JobName]
		if !observation.hasGPU {
			continue
		}
		switch {
		case job.LockedTimestamp.After(now):
			candidates.locked = append(candidates.locked, job.JobName)
		case len(observation.deletions) > 0:
			candidates.deletions = append(candidates.deletions, lowGPUCandidate{job: job, pods: observation.deletions})
		case observation.remind:
			candidates.reminders = append(candidates.reminders, job)
		case observation.uncertain:
			candidates.unknown = append(candidates.unknown, job.JobName)
		default:
			candidates.recovered = append(candidates.recovered, job.JobName)
		}
	}
	return candidates, nil
}

// groupGPUObservations preserves the policy's any-GPU semantics across all current Pods of a Volcano Job.
// Resetting reminders requires explicit high utilization for every requested GPU in the reminder window.
func groupGPUObservations(pods []corev1.Pod, cleanup, reminder monitor.GPUUsageWindow) map[string]jobGPUObservations {
	jobs := make(map[string]jobGPUObservations)
	for i := range pods {
		pod := &pods[i]
		owner := volcanoJobOwner(pod)
		if owner == nil {
			continue
		}
		requested := requestedNvidiaGPUs(pod)
		cleanupSamples, reminderSamples := cleanup[pod.Name], reminder[pod.Name]
		if requested == 0 && len(cleanupSamples)+len(reminderSamples) == 0 {
			continue
		}
		observed := jobs[owner.Name]
		observed.hasGPU = true
		observed.uncertain = observed.uncertain || (observed.ownerUID != "" && observed.ownerUID != owner.UID)
		observed.ownerUID = owner.UID
		if pod.Status.Phase != corev1.PodRunning || !pod.DeletionTimestamp.IsZero() || pod.UID == "" {
			observed.uncertain = true
			jobs[owner.Name] = observed
			continue
		}
		lowForCleanup, _ := podGPUUsage(pod, cleanupSamples)
		lowForReminder, known := podGPUUsage(pod, reminderSamples)
		if lowForCleanup {
			observed.deletions = append(observed.deletions, gpuPodMatch{name: pod.Name, uid: pod.UID, ownerUID: owner.UID})
		}
		observed.remind = observed.remind || lowForReminder
		observed.uncertain = observed.uncertain || requested == 0 || known < requested
		jobs[owner.Name] = observed
	}
	return jobs
}

func volcanoJobOwner(pod *corev1.Pod) *metav1.OwnerReference {
	owner := metav1.GetControllerOfNoCopy(pod)
	if owner == nil || owner.Kind != VCJOBKIND || owner.APIVersion != VCJOBAPIVERSION || owner.UID == "" {
		return nil
	}
	return owner
}

func requestedNvidiaGPUs(pod *corev1.Pod) int64 {
	const gpu = corev1.ResourceName("nvidia.com/gpu")
	var count int64
	for i := range pod.Spec.Containers {
		container := &pod.Spec.Containers[i]
		limit := container.Resources.Limits[gpu]
		request := container.Resources.Requests[gpu]
		count += max(limit.Value(), request.Value())
	}
	return count
}

func podGPUUsage(pod *corev1.Pod, samples []monitor.GPUObservation) (hasLow bool, known int64) {
	if pod.CreationTimestamp.IsZero() {
		return false, 0
	}
	devices := make(map[string]bool, len(samples))
	for _, sample := range samples {
		// A series from a previous incarnation of the same Pod name cannot establish continuous usage.
		if sample.Since.Before(pod.CreationTimestamp.Time) {
			continue
		}
		low, seen := devices[sample.Device]
		devices[sample.Device] = sample.Low && (!seen || low)
	}
	for _, low := range devices {
		hasLow = hasLow || low
	}
	return hasLow, int64(len(devices))
}

func (candidate lowGPUCandidate) checkCurrentPod(ctx context.Context, clients *Clients, job *batch.Job) (string, error) {
	for _, match := range candidate.pods {
		if match.ownerUID != job.UID {
			continue
		}
		pod, err := clients.KubeClient.CoreV1().Pods(job.Namespace).Get(ctx, match.name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("verify GPU pod identity: %w", err)
		}
		owner := volcanoJobOwner(pod)
		if pod.UID == match.uid && pod.Status.Phase == corev1.PodRunning && pod.DeletionTimestamp.IsZero() &&
			owner != nil && owner.UID == job.UID {
			return "", nil
		}
	}
	return skipJobChanged, nil
}
