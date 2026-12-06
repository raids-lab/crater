package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	podresource "k8s.io/component-helpers/resource"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/jobevents"
	"github.com/raids-lab/crater/pkg/utils"
	"github.com/raids-lab/crater/pkg/vcjob/admission"
)

const (
	agentOOMKilled                     = "OOMKilled"
	agentCompletedReason               = "Completed"
	agentDiagnosticMaximumEvents       = 20
	agentDiagnosticMaximumPods         = 20
	agentDiagnosticMaximumEventMessage = 1_024
	agentDiagnosticMaximumEvidence     = 512
	agentExitCodeCommandNotExecutable  = 126
	agentExitCodeCommandNotFound       = 127
	agentExitCodeSIGKILL               = 137
)

// AgentJobDiagnosticService provides bounded, read-only diagnostic facts for
// an authorized Volcano job. It deliberately keeps authorization and cluster
// access in the backend instead of exposing either to the Agent runtime.
type AgentJobDiagnosticService struct {
	db         *gorm.DB
	kubeClient kubernetes.Interface
}

type AgentJobDiagnosticSnapshot struct {
	ObservedAt   time.Time                    `json:"observedAt"`
	Job          AgentDiagnosticJob           `json:"job"`
	Events       []AgentDiagnosticEvent       `json:"events"`
	Terminations []AgentDiagnosticTermination `json:"terminations,omitempty"`
	Metrics      map[string]float32           `json:"metrics,omitempty"`
	Findings     []AgentDiagnosticFinding     `json:"findings"`
	Scheduling   *AgentSchedulingDiagnosis    `json:"scheduling,omitempty"`
	Warnings     []string                     `json:"warnings,omitempty"`
}

type AgentDiagnosticJob struct {
	Name        string            `json:"name"`
	JobName     string            `json:"jobName"`
	Username    string            `json:"username,omitempty"`
	Nickname    string            `json:"nickname,omitempty"`
	JobType     string            `json:"jobType"`
	Status      string            `json:"status"`
	Resources   map[string]string `json:"resources"`
	CreatedAt   time.Time         `json:"createdAt"`
	StartedAt   time.Time         `json:"startedAt,omitempty"`
	CompletedAt time.Time         `json:"completedAt,omitempty"`
}

type AgentDiagnosticEvent struct {
	Reason     string    `json:"reason"`
	Type       string    `json:"type"`
	Message    string    `json:"-"`
	Count      int32     `json:"count"`
	ObjectKind string    `json:"objectKind"`
	ObservedAt time.Time `json:"observedAt,omitempty"`
}

type AgentDiagnosticTermination struct {
	Reason     string    `json:"reason"`
	ExitCode   int32     `json:"exitCode"`
	Signal     int32     `json:"signal,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitempty"`
	FinishedAt time.Time `json:"finishedAt,omitempty"`
}

type AgentDiagnosticFinding struct {
	Code       string   `json:"code"`
	Confidence string   `json:"confidence"`
	Evidence   []string `json:"evidence"`
}

type AgentSchedulingDiagnosis struct {
	Source     string                         `json:"source"`
	TotalNodes int                            `json:"totalNodes"`
	Tasks      []AgentSchedulingTaskDiagnosis `json:"tasks"`
}

type AgentSchedulingTaskDiagnosis struct {
	Name                 string            `json:"name"`
	Replicas             int32             `json:"replicas"`
	Requests             map[string]string `json:"requests"`
	CompatibleNodes      int               `json:"compatibleNodes"`
	ResourceMatchedNodes int               `json:"resourceMatchedNodes"`
	ResourceShortages    map[string]int    `json:"resourceShortages,omitempty"`
}

func NewAgentJobDiagnosticService(
	db *gorm.DB,
	kubeClient kubernetes.Interface,
) *AgentJobDiagnosticService {
	return &AgentJobDiagnosticService{db: db, kubeClient: kubeClient}
}

func (s *AgentJobDiagnosticService) GetSnapshot(
	ctx context.Context,
	userID, accountID uint,
	identity AgentIdentity,
	jobName string,
) (*AgentJobDiagnosticSnapshot, error) {
	if strings.TrimSpace(jobName) == "" {
		return nil, bizerr.BadRequest.MissingParameter.New("job name is required")
	}

	job, err := s.getAuthorizedJob(ctx, userID, accountID, identity, jobName)
	if err != nil {
		return nil, err
	}
	return s.snapshotForJob(ctx, job, func() (*agentNodeResources, error) {
		return loadAgentNodeResources(ctx, s.kubeClient, "")
	}), nil
}

func (s *AgentJobDiagnosticService) snapshotForJob(
	ctx context.Context, job *model.Job, resources func() (*agentNodeResources, error),
) *AgentJobDiagnosticSnapshot {
	snapshot := &AgentJobDiagnosticSnapshot{
		ObservedAt: time.Now(),
		Job: AgentDiagnosticJob{
			Name:        job.Name,
			JobName:     job.JobName,
			JobType:     string(job.JobType),
			Status:      string(job.Status),
			Resources:   utils.ToStringMap(job.Resources.Data()),
			CreatedAt:   job.CreationTimestamp,
			StartedAt:   job.RunningTimestamp,
			CompletedAt: job.CompletedTimestamp,
			Username:    job.User.Name,
			Nickname:    job.User.Nickname,
		},
	}
	if job.Events != nil {
		snapshot.Events = mergeAgentDiagnosticEvents(nil, normalizeAgentDiagnosticEvents(job.Events.Data()))
	}
	if job.TerminatedStates != nil {
		snapshot.Terminations = normalizeAgentDiagnosticTerminations(job.TerminatedStates.Data())
	}
	snapshot.Metrics = normalizeAgentDiagnosticMetrics(job)

	volcanoJob := job.Attributes.Data()
	if volcanoJob == nil || s.kubeClient == nil {
		snapshot.Warnings = append(snapshot.Warnings, "live Kubernetes diagnostic data is unavailable")
	} else {
		liveEvents, warnings := s.collectLiveEvents(ctx, volcanoJob)
		snapshot.Events = mergeAgentDiagnosticEvents(snapshot.Events, liveEvents)
		snapshot.Warnings = append(snapshot.Warnings, warnings...)
		if isAgentSchedulingPhase(job.Status) {
			scheduling, schedulingErr := s.collectSchedulingDiagnosis(volcanoJob, resources)
			snapshot.Scheduling = scheduling
			if schedulingErr != nil {
				snapshot.Warnings = append(snapshot.Warnings, "live node or pod scheduling data is unavailable")
			}
		}
	}
	snapshot.Findings = buildAgentDiagnosticFindings(snapshot)
	for i := range snapshot.Events {
		snapshot.Events[i].Reason = agentPublicEventReason(snapshot.Events[i].Reason)
	}
	return snapshot
}

type AgentJobDiagnosticResult struct {
	JobName string                      `json:"jobName"`
	Status  string                      `json:"status"`
	Data    *AgentJobDiagnosticSnapshot `json:"data,omitempty"`
	Error   string                      `json:"error,omitempty"`
}

const agentDiagnosticItemError = "error"

type AgentJobDiagnosticBatch struct {
	Status    string                     `json:"status"`
	Requested int                        `json:"requested"`
	Succeeded int                        `json:"succeeded"`
	Failed    int                        `json:"failed"`
	Results   []AgentJobDiagnosticResult `json:"results"`
}

func (s *AgentJobDiagnosticService) GetSnapshots(
	ctx context.Context, userID, accountID uint, identity AgentIdentity, names []string,
) (*AgentJobDiagnosticBatch, error) {
	if len(names) == 0 || len(names) > 10 {
		return nil, bizerr.BadRequest.ParameterError.New("between 1 and 10 job names are required")
	}
	result := &AgentJobDiagnosticBatch{Status: "success", Results: make([]AgentJobDiagnosticResult, 0, len(names))}
	var resources *agentNodeResources
	var resourceErr error
	loaded := false
	loadResources := func() (*agentNodeResources, error) {
		if !loaded {
			resources, resourceErr = loadAgentNodeResources(ctx, s.kubeClient, "")
			loaded = true
		}
		return resources, resourceErr
	}
	seen := make(map[string]bool)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		item := AgentJobDiagnosticResult{JobName: name, Status: "success"}
		job, err := s.getAuthorizedJob(ctx, userID, accountID, identity, name)
		if err != nil {
			item.Status = agentDiagnosticItemError
			item.Error = "job diagnostic data is unavailable or access is denied"
			result.Failed++
		} else {
			item.Data = s.snapshotForJob(ctx, job, loadResources)
			result.Succeeded++
		}
		result.Results = append(result.Results, item)
	}
	result.Requested = len(result.Results)
	if result.Failed > 0 {
		result.Status = "partial-error"
	}
	return result, nil
}

func (s *AgentJobDiagnosticService) GetSchedulingDiagnosis(
	ctx context.Context,
	userID, accountID uint,
	identity AgentIdentity,
	jobName string,
) (*AgentSchedulingDiagnosis, error) {
	job, err := s.getAuthorizedJob(ctx, userID, accountID, identity, jobName)
	if err != nil {
		return nil, err
	}
	if !isAgentSchedulingPhase(job.Status) {
		return nil, bizerr.Conflict.ResourceStatusError.New("job is not waiting for scheduling")
	}
	volcanoJob := job.Attributes.Data()
	if volcanoJob == nil || s.kubeClient == nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.New("job scheduling data is temporarily unavailable; retry later")
	}
	diagnosis, err := s.collectSchedulingDiagnosis(volcanoJob, func() (*agentNodeResources, error) {
		return loadAgentNodeResources(ctx, s.kubeClient, "")
	})
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "job scheduling data is temporarily unavailable; retry later")
	}
	return diagnosis, nil
}

func (s *AgentJobDiagnosticService) getAuthorizedJob(
	ctx context.Context,
	userID, accountID uint,
	identity AgentIdentity,
	jobName string,
) (*model.Job, error) {
	query, err := s.agentDiagnosticJobQuery(ctx, userID, accountID, identity)
	if err != nil {
		return nil, err
	}
	var job model.Job
	err = query.Preload("User").Preload("Account").Where("job_name = ?", jobName).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.NotFound.DataBaseNotFound.New("job not found")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to load job diagnostics")
	}
	return &job, nil
}

func (s *AgentJobDiagnosticService) agentDiagnosticJobQuery(
	ctx context.Context, userID, accountID uint, identity AgentIdentity,
) (*gorm.DB, error) {
	query := s.db.WithContext(ctx).Model(&model.Job{})
	if identity == AgentIdentityUser {
		if userID == 0 || accountID == 0 {
			return nil, bizerr.Forbidden.PermissionDenied.New("active user and account are required")
		}
		query = query.Where("user_id = ? AND account_id = ?", userID, accountID)
	} else if identity != AgentIdentityAdmin {
		return nil, bizerr.Forbidden.PermissionDenied.New("Agent identity cannot access job diagnostics")
	}
	return query, nil
}

func (s *AgentJobDiagnosticService) collectLiveEvents(
	ctx context.Context,
	job *batch.Job,
) (events []AgentDiagnosticEvent, warnings []string) {
	evidence := jobevents.Collect(ctx, s.kubeClient, job, agentDiagnosticMaximumPods)
	events = normalizeAgentDiagnosticEvents(append(evidence.JobEvents, evidence.PodEvents...))
	if evidence.Truncated {
		warnings = append(warnings, "live pod events are limited to the first 20 job pods")
	}
	if len(evidence.Errors) > 0 {
		warnings = append(warnings, "some live job or pod events are unavailable")
	}
	return events, warnings
}

func (s *AgentJobDiagnosticService) collectSchedulingDiagnosis(
	job *batch.Job,
	loadResources func() (*agentNodeResources, error),
) (diagnosis *AgentSchedulingDiagnosis, err error) {
	resources, err := loadResources()
	if err != nil {
		return nil, err
	}

	diagnosis = &AgentSchedulingDiagnosis{
		Source:     "Kubernetes allocatable resources minus active Pod requests",
		TotalNodes: len(resources.nodes),
		Tasks:      make([]AgentSchedulingTaskDiagnosis, 0, len(job.Spec.Tasks)),
	}
	for index := range job.Spec.Tasks {
		task := &job.Spec.Tasks[index]
		if task.Replicas <= 0 {
			continue
		}
		requests := podresource.PodRequests(&v1.Pod{Spec: task.Template.Spec}, podresource.PodResourcesOptions{})
		result := AgentSchedulingTaskDiagnosis{
			Name:              task.Name,
			Replicas:          task.Replicas,
			Requests:          utils.ToStringMap(requests),
			ResourceShortages: make(map[string]int),
		}
		for nodeIndex := range resources.nodes {
			node := &resources.nodes[nodeIndex]
			if !admission.NodeMatchesPodSchedulingConstraints(node, &task.Template.Spec) {
				continue
			}
			result.CompatibleNodes++
			available := utils.SubtractResource(node.Status.Allocatable, resources.requested[node.Name])
			if utils.ResourceListCovers(available, requests) {
				result.ResourceMatchedNodes++
				continue
			}
			for resourceName, requested := range requests {
				availableQuantity := available[resourceName]
				if availableQuantity.Cmp(requested) < 0 {
					result.ResourceShortages[string(resourceName)]++
				}
			}
		}
		if len(result.ResourceShortages) == 0 {
			result.ResourceShortages = nil
		}
		diagnosis.Tasks = append(diagnosis.Tasks, result)
	}
	return diagnosis, nil
}

func normalizeAgentDiagnosticEvents(events []v1.Event) []AgentDiagnosticEvent {
	result := make([]AgentDiagnosticEvent, 0, len(events))
	for index := range events {
		event := &events[index]
		observedAt := event.EventTime.Time
		if observedAt.IsZero() {
			observedAt = event.LastTimestamp.Time
		}
		if observedAt.IsZero() {
			observedAt = event.FirstTimestamp.Time
		}
		result = append(result, AgentDiagnosticEvent{
			Reason:     event.Reason,
			Type:       event.Type,
			Message:    truncateAgentDiagnosticText(event.Message, agentDiagnosticMaximumEventMessage),
			Count:      event.Count,
			ObjectKind: event.InvolvedObject.Kind,
			ObservedAt: observedAt,
		})
	}
	return result
}

func mergeAgentDiagnosticEvents(
	stored, live []AgentDiagnosticEvent,
) []AgentDiagnosticEvent {
	merged := make(map[string]AgentDiagnosticEvent, len(stored)+len(live))
	for _, event := range append(stored, live...) {
		key := event.Reason + "\x00" + event.Message + "\x00" + event.ObjectKind
		if existing, found := merged[key]; !found || event.ObservedAt.After(existing.ObservedAt) {
			merged[key] = event
		}
	}
	result := make([]AgentDiagnosticEvent, 0, len(merged))
	for _, event := range merged {
		result = append(result, event)
	}
	sort.Slice(result, func(left, right int) bool {
		return result[left].ObservedAt.After(result[right].ObservedAt)
	})
	if len(result) > agentDiagnosticMaximumEvents {
		result = result[:agentDiagnosticMaximumEvents]
	}
	return result
}

func normalizeAgentDiagnosticTerminations(
	states []v1.ContainerStateTerminated,
) []AgentDiagnosticTermination {
	result := make([]AgentDiagnosticTermination, 0, len(states))
	for index := range states {
		state := &states[index]
		result = append(result, AgentDiagnosticTermination{
			Reason:     state.Reason,
			ExitCode:   state.ExitCode,
			Signal:     state.Signal,
			StartedAt:  state.StartedAt.Time,
			FinishedAt: state.FinishedAt.Time,
		})
	}
	return result
}

func normalizeAgentDiagnosticMetrics(job *model.Job) map[string]float32 {
	if job.ProfileData == nil || job.ProfileData.Data() == nil {
		return nil
	}
	profile := job.ProfileData.Data()
	metrics := make(map[string]float32)
	if profile.MemLimit != nil {
		metrics["memoryLimitMiB"] = *profile.MemLimit
	}
	if profile.CPUMemMax != nil {
		metrics["memoryUsageMaxMiB"] = *profile.CPUMemMax
	}
	if profile.GPUUtilMax != nil {
		metrics["gpuUtilizationMax"] = *profile.GPUUtilMax
	}
	if len(metrics) == 0 {
		return nil
	}
	return metrics
}

func buildAgentDiagnosticFindings(snapshot *AgentJobDiagnosticSnapshot) []AgentDiagnosticFinding {
	collector := newAgentDiagnosticFindingCollector()
	collector.addTerminations(snapshot.Terminations)
	collector.addEvents(snapshot.Events)
	collector.addScheduling(snapshot.Scheduling)
	return collector.findings
}

type agentDiagnosticFindingCollector struct {
	findings []AgentDiagnosticFinding
	seen     map[string]struct{}
}

func newAgentDiagnosticFindingCollector() *agentDiagnosticFindingCollector {
	return &agentDiagnosticFindingCollector{
		findings: make([]AgentDiagnosticFinding, 0),
		seen:     make(map[string]struct{}),
	}
}

func (collector *agentDiagnosticFindingCollector) add(code, confidence, evidence string) {
	if _, exists := collector.seen[code]; exists {
		return
	}
	collector.seen[code] = struct{}{}
	collector.findings = append(collector.findings, AgentDiagnosticFinding{
		Code:       code,
		Confidence: confidence,
		Evidence:   []string{truncateAgentDiagnosticText(evidence, agentDiagnosticMaximumEvidence)},
	})
}

func (collector *agentDiagnosticFindingCollector) addTerminations(
	terminations []AgentDiagnosticTermination,
) {
	for index := range terminations {
		state := &terminations[index]
		if state.Reason == agentOOMKilled {
			collector.add("oom-killed", "confirmed",
				"container termination reason is OOMKilled. Recorded job resources are requests. "+
					"Container limit and memory peak are unknown from these fields.")
		} else if state.ExitCode == agentExitCodeSIGKILL {
			collector.add("sigkill-exit", "observed", "container exited with code 137; this alone does not establish OOM")
		}
		switch state.ExitCode {
		case agentExitCodeCommandNotExecutable:
			collector.add("command-not-executable", "observed", "container exited with code 126")
		case agentExitCodeCommandNotFound:
			collector.add("command-not-found", "observed", "container exited with code 127")
		}
	}
}

func (collector *agentDiagnosticFindingCollector) addEvents(events []AgentDiagnosticEvent) {
	for index := range events {
		event := &events[index]
		message := strings.ToLower(event.Message)
		reason := strings.ToLower(event.Reason)
		evidence := agentPublicEventReason(event.Reason) + " event"
		if strings.Contains(reason, "failedscheduling") {
			if strings.Contains(message, "insufficient") {
				collector.add("insufficient-resources", "confirmed", evidence)
			}
			if strings.Contains(message, "node selector") || strings.Contains(message, "affinity") {
				collector.add("node-selection-mismatch", "confirmed", evidence)
			}
			if strings.Contains(message, "taint") {
				collector.add("untolerated-taint", "confirmed", evidence)
			}
		}
		switch {
		case strings.Contains(reason, "errimagepull") || strings.Contains(reason, "imagepullbackoff") ||
			strings.Contains(message, "failed to pull image"):
			collector.add("image-pull-failed", "confirmed", evidence)
		case strings.Contains(reason, "failedmount") || strings.Contains(message, "unable to attach or mount volumes"):
			collector.add("volume-mount-failed", "confirmed", evidence)
		case strings.Contains(reason, "evicted"):
			collector.add("pod-evicted", "confirmed", evidence)
		}
	}
}

func (collector *agentDiagnosticFindingCollector) addScheduling(scheduling *AgentSchedulingDiagnosis) {
	if scheduling == nil {
		return
	}
	for index := range scheduling.Tasks {
		task := &scheduling.Tasks[index]
		if task.CompatibleNodes > 0 && task.ResourceMatchedNodes == 0 && len(task.ResourceShortages) > 0 {
			collector.add(
				"estimated-resource-shortage",
				"observed",
				"no compatible node currently has enough requested resources for one task replica",
			)
		}
	}
}

func isAgentSchedulingPhase(phase batch.JobPhase) bool {
	return phase == batch.Pending || phase == batch.JobPhase("Prequeue")
}

func truncateAgentDiagnosticText(value string, maximum int) string {
	value = strings.TrimSpace(value)
	if len([]rune(value)) <= maximum {
		return value
	}
	return string([]rune(value)[:maximum]) + "..."
}

func agentPublicEventReason(reason string) string {
	switch reason {
	case "Scheduled", "FailedScheduling", "Unschedulable", "FailedMount", "FailedAttachVolume",
		"ErrImagePull", "ImagePullBackOff", "Failed", "Evicted", "Killing", "BackOff", "Unhealthy",
		"Pulled", "Pulling", "Started", "Created", agentCompletedReason, "Preempted", "DeadlineExceeded":
		return reason
	default:
		return "Other"
	}
}
