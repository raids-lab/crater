package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

type agentPodJobMatch struct {
	Pod       string            `json:"podName"`
	Status    string            `json:"status"`
	Source    string            `json:"source,omitempty"`
	JobName   string            `json:"jobName,omitempty"`
	Name      string            `json:"name,omitempty"`
	JobStatus string            `json:"jobStatus,omitempty"`
	Requests  map[string]string `json:"jobResourceRequests,omitempty"`
}

// FindJobByPod resolves a Pod in the Crater job namespace using live ownership
// or a retained Pod event from an authorized job.
func (s *AgentJobDiagnosticService) FindJobByPod(
	ctx context.Context, claims *AgentContextClaims, namespace, podName string,
) (agentPodJobMatch, error) {
	result := agentPodJobMatch{Pod: podName, Status: "not_found"}
	scoped, err := s.agentDiagnosticJobQuery(ctx, claims.UserID, claims.AccountID, claims.IdentityScope)
	if err != nil {
		return result, err
	}
	if s.kubeClient == nil || namespace == "" {
		result.Status = agentEvidenceUnavailable
		return result, nil
	}
	pod, err := s.kubeClient.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
	if err == nil {
		return matchLiveAgentPod(scoped, pod)
	}
	if !apierrors.IsNotFound(err) {
		return result, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "Pod lookup is unavailable")
	}

	// Prefixes restrict the indexed job lookup. Only an exact recorded Pod
	// event in this namespace and during the job's lifetime can match.
	var candidates []string
	for i := strings.LastIndexByte(podName, '-'); i > 0; i = strings.LastIndexByte(podName[:i], '-') {
		candidates = append(candidates, podName[:i])
	}
	if len(candidates) == 0 {
		return result, nil
	}
	var jobs []model.Job
	if err := scoped.Select("name", "job_name", "status", "resources", "attributes", "events", "creation_timestamp", "completed_timestamp").
		Where("job_name IN ? AND events IS NOT NULL", candidates).Find(&jobs).Error; err != nil {
		return result, bizerr.Internal.DatabaseError.Wrap(err, "failed to look up retained Pod events")
	}
	for i := range jobs {
		job := &jobs[i]
		if !hasRetainedPodEvent(job, namespace, podName) {
			continue
		}
		if result.JobName != "" {
			return agentPodJobMatch{Pod: podName, Status: "ambiguous"}, nil
		}
		result = matchedAgentJob(podName, "retained_pod_event", job)
	}
	return result, nil
}

func matchLiveAgentPod(scoped *gorm.DB, pod *v1.Pod) (agentPodJobMatch, error) {
	noMatch := agentPodJobMatch{Pod: pod.Name, Status: "not_found"}
	owner := metav1.GetControllerOfNoCopy(pod)
	if owner == nil || owner.Kind != "Job" || owner.APIVersion != batch.SchemeGroupVersion.String() || owner.UID == "" {
		return noMatch, nil
	}
	var job model.Job
	err := scoped.Select("name", "job_name", "status", "resources", "attributes").
		Where("job_name = ?", owner.Name).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return noMatch, nil
	}
	if err != nil {
		return noMatch, bizerr.Internal.DatabaseError.Wrap(err, "failed to look up the Pod's job")
	}
	spec := job.Attributes.Data()
	if spec == nil || !agentPodOwnedBy(pod, spec) {
		return noMatch, nil
	}
	return matchedAgentJob(pod.Name, "live_pod_owner", &job), nil
}

func hasRetainedPodEvent(job *model.Job, namespace, podName string) bool {
	spec := job.Attributes.Data()
	if spec == nil || spec.Namespace != namespace || job.Events == nil || job.CreationTimestamp.IsZero() {
		return false
	}
	events := job.Events.Data()
	for i := range events {
		event := &events[i]
		ref := event.InvolvedObject
		if ref.Kind != "Pod" || ref.Namespace != namespace || ref.Name != podName || ref.UID == "" {
			continue
		}
		observedAt := firstRecordedPodEventTime(event)
		if !observedAt.Before(job.CreationTimestamp) &&
			(job.CompletedTimestamp.IsZero() || !observedAt.After(job.CompletedTimestamp)) {
			return true
		}
	}
	return false
}

func firstRecordedPodEventTime(event *v1.Event) time.Time {
	for _, observed := range [...]time.Time{
		event.FirstTimestamp.Time, event.EventTime.Time, event.CreationTimestamp.Time, event.LastTimestamp.Time,
	} {
		if !observed.IsZero() {
			return observed
		}
	}
	return time.Time{}
}

func matchedAgentJob(podName, source string, job *model.Job) agentPodJobMatch {
	return agentPodJobMatch{
		Pod: podName, Status: "resolved", Source: source, JobName: job.JobName, Name: job.Name,
		JobStatus: string(job.Status), Requests: agentResourceStrings(job.Resources.Data()),
	}
}
