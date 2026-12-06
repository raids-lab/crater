package service

import (
	"context"
	"regexp"
	"time"

	v1 "k8s.io/api/core/v1"
	podresource "k8s.io/component-helpers/resource"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/internal/bizerr"
)

var agentImageReference = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,511}(@sha256:[a-fA-F0-9]{64})?$")

// GetJobAdmissionConfig supplies the existing job specification to the read-only admission check.
func (s *AgentJobDiagnosticService) GetJobAdmissionConfig(
	ctx context.Context, claims *AgentContextClaims, name string,
) (*batch.Job, error) {
	job, err := s.getAuthorizedJob(ctx, claims.UserID, claims.AccountID, claims.IdentityScope, name)
	if err != nil {
		return nil, err
	}
	if job.AccountID != claims.AccountID {
		return nil, bizerr.Forbidden.PermissionDenied.New("the job must belong to the current active account")
	}
	return job.Attributes.Data(), nil
}

// AgentImageReference allows registry image references and excludes URL userinfo.
func AgentImageReference(value string) string {
	if !agentImageReference.MatchString(value) {
		return ""
	}
	return value
}

type agentJobContainer struct {
	Name             string            `json:"name"`
	Image            string            `json:"image,omitempty"`
	Ready            *bool             `json:"ready,omitempty"`
	Restarts         int32             `json:"restarts,omitempty"`
	Reason           string            `json:"reason,omitempty"`
	PreviousReason   string            `json:"previousReason,omitempty"`
	PreviousExitCode *int32            `json:"previousExitCode,omitempty"`
	State            string            `json:"state,omitempty"`
	ExitCode         *int32            `json:"exitCode,omitempty"`
	Requests         map[string]string `json:"requests,omitempty"`
}

type agentJobTask struct {
	Name       string              `json:"name"`
	Replicas   int32               `json:"replicas"`
	Requests   map[string]string   `json:"requests"`
	Containers []agentJobContainer `json:"containers"`
}

type agentJobDetail struct {
	JobName             string            `json:"jobName"`
	Name                string            `json:"name"`
	Status              string            `json:"status"`
	JobType             string            `json:"jobType"`
	Queue               string            `json:"queue,omitempty"`
	Requests            map[string]string `json:"requests"`
	CreatedAt           time.Time         `json:"createdAt"`
	Lock                AgentJobLock      `json:"lock"`
	ConfigurationStatus string            `json:"configurationStatus"`
	Tasks               []agentJobTask    `json:"tasks,omitempty"`
	Truncated           bool              `json:"truncated"`
}

func (s *AgentJobDiagnosticService) GetJobDetail(ctx context.Context, claims *AgentContextClaims, name string) (any, error) {
	job, err := s.getAuthorizedJob(ctx, claims.UserID, claims.AccountID, claims.IdentityScope, name)
	if err != nil {
		return nil, err
	}
	result := agentJobDetail{JobName: job.JobName, Name: job.Name, Status: string(job.Status), JobType: string(job.JobType),
		Queue: job.Queue, Requests: agentResourceStrings(job.Resources.Data()), CreatedAt: job.CreationTimestamp,
		Lock: agentJobLock(job, time.Now()), ConfigurationStatus: agentEvidenceUnavailable}
	if spec := job.Attributes.Data(); spec != nil {
		result.ConfigurationStatus = AgentEvidenceAvailable
		result.Truncated = len(spec.Spec.Tasks) > agentWorkloadPodLimit
		for i := range min(len(spec.Spec.Tasks), agentWorkloadPodLimit) {
			task := &spec.Spec.Tasks[i]
			requests := podresource.PodRequests(&v1.Pod{Spec: task.Template.Spec}, podresource.PodResourcesOptions{})
			containers, truncated := projectAgentContainers(task.Template.Spec.Containers, nil)
			result.Truncated = result.Truncated || truncated
			result.Tasks = append(result.Tasks, agentJobTask{
				Name: task.Name, Replicas: task.Replicas, Requests: agentResourceStrings(requests), Containers: containers,
			})
		}
	}
	return result, nil
}

type agentPodRead struct {
	Name       string              `json:"name"`
	Node       string              `json:"node,omitempty"`
	Phase      v1.PodPhase         `json:"phase"`
	Reason     string              `json:"reason,omitempty"`
	Task       string              `json:"task,omitempty"`
	Containers []agentJobContainer `json:"containers"`
	Init       []agentJobContainer `json:"initContainers,omitempty"`
}

func (s *AgentJobDiagnosticService) ListJobPods(
	ctx context.Context, claims *AgentContextClaims, name, pod string, phase v1.PodPhase,
) (any, error) {
	job, err := s.getAuthorizedJob(ctx, claims.UserID, claims.AccountID, claims.IdentityScope, name)
	if err != nil {
		return nil, err
	}
	pods, truncated, err := s.agentJobPodsByPhase(ctx, job, pod, phase)
	if err != nil {
		return nil, err
	}
	items := make([]agentPodRead, 0, len(pods))
	for i := range pods {
		p := &pods[i]
		containers, containerLimit := projectAgentContainers(p.Spec.Containers, p.Status.ContainerStatuses)
		init, initLimit := projectAgentContainers(p.Spec.InitContainers, p.Status.InitContainerStatuses)
		truncated = truncated || containerLimit || initLimit
		items = append(items, agentPodRead{
			Name: p.Name, Node: p.Spec.NodeName, Phase: p.Status.Phase, Containers: containers, Init: init,
			Reason: agentPodStateReason(p.Status.Reason), Task: p.Annotations[batch.TaskSpecKey],
		})
	}
	status := AgentEvidenceAvailable
	if s.kubeClient == nil || job.Attributes.Data() == nil || job.Attributes.Data().UID == "" {
		status = agentEvidenceUnavailable
	}
	return map[string]any{"jobName": name, "items": items, "status": status, "truncated": truncated, "observedAt": time.Now()}, nil
}

func projectAgentContainers(spec []v1.Container, statuses []v1.ContainerStatus) ([]agentJobContainer, bool) {
	items := make([]agentJobContainer, 0, min(len(spec), agentWorkloadPodLimit))
	byName := make(map[string]*v1.ContainerStatus, len(statuses))
	for i := range statuses {
		byName[statuses[i].Name] = &statuses[i]
	}
	for i := range spec[:min(len(spec), agentWorkloadPodLimit)] {
		container := &spec[i]
		item := agentJobContainer{Name: container.Name, Image: AgentImageReference(container.Image),
			Requests: agentResourceStrings(container.Resources.Requests)}
		if status := byName[container.Name]; status != nil {
			item.Ready, item.Restarts = &status.Ready, status.RestartCount
			switch {
			case status.State.Running != nil:
				item.State = "running" //nolint:goconst // Kubernetes container state, independent of Agent run state.
			case status.State.Waiting != nil:
				item.State, item.Reason = "waiting", agentPodStateReason(status.State.Waiting.Reason)
			case status.State.Terminated != nil:
				item.State, item.ExitCode = "terminated", &status.State.Terminated.ExitCode
				item.Reason = agentPodStateReason(status.State.Terminated.Reason)
			}
			if last := status.LastTerminationState.Terminated; last != nil {
				item.PreviousExitCode, item.PreviousReason = &last.ExitCode, agentPodStateReason(last.Reason)
			}
		}
		items = append(items, item)
	}
	return items, len(spec) > agentWorkloadPodLimit
}

// Status messages are untrusted and may contain private application output.
func agentPodStateReason(reason string) string {
	switch reason {
	case agentOOMKilled, "Evicted", agentCompletedReason, "Error", "ContainerCannotRun", "CrashLoopBackOff",
		"ErrImagePull", "ImagePullBackOff", "CreateContainerConfigError", "ContainerCreating", "PodInitializing",
		"DeadlineExceeded", "NodeLost", "Terminated", "Shutdown":
		return reason
	default:
		return ""
	}
}
