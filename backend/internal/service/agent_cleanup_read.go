package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/monitor"
)

type agentCleanupRecord struct {
	Rule       string    `json:"rule"`
	ExecutedAt time.Time `json:"executedAt"`
}

type agentGPUCleanupMonitor interface {
	QueryGPUUsageWindowForPods(context.Context, string, []string, int, int, time.Time) (monitor.GPUUsageWindow, error)
}

type agentGPUCleanupEvidence struct {
	Status         string                    `json:"status"`
	WindowMinutes  int                       `json:"windowMinutes"`
	ObservedAt     time.Time                 `json:"observedAt"`
	Observation    cleaner.GPUWindowEvidence `json:"observation"`
	PodListLimited bool                      `json:"podListLimited"`
}

// GetJobGPUCleanupEvidence checks the cleaner's sampled window for owned Pods.
func (s *AgentJobDiagnosticService) GetJobGPUCleanupEvidence(
	ctx context.Context, claims *AgentContextClaims, source monitor.PrometheusInterface, name string,
	minutes, threshold int, at time.Time,
) agentGPUCleanupEvidence {
	result := agentGPUCleanupEvidence{
		Status: agentEvidenceUnavailable, WindowMinutes: minutes, ObservedAt: at,
		Observation: cleaner.GPUWindowEvidence{Match: "insufficient"},
	}
	monitoring, usable := source.(agentGPUCleanupMonitor)
	if !usable {
		return result
	}
	job, err := s.getAuthorizedJob(ctx, claims.UserID, claims.AccountID, claims.IdentityScope, name)
	if err != nil {
		return result
	}
	spec := job.Attributes.Data()
	if spec == nil {
		return result
	}
	pods, limited, err := s.agentJobPods(ctx, job, "")
	if err != nil || len(pods) == 0 {
		return result
	}
	names := make([]string, 0, len(pods))
	for i := range pods {
		names = append(names, pods[i].Name)
	}
	window, err := monitoring.QueryGPUUsageWindowForPods(ctx, spec.Namespace, names, minutes, threshold, at)
	if err != nil {
		return result
	}
	// Re-read current Pod identities after querying Prometheus, as the cleaner does.
	current, currentLimited, err := s.agentJobPods(ctx, job, "")
	if err != nil {
		return result
	}
	result.PodListLimited = limited || currentLimited
	result.Observation = cleaner.ObserveJobGPUWindow(spec, current, window, result.PodListLimited)
	if result.Observation.MatchingPods > 0 || result.Observation.CompleteCoverage {
		result.Status = AgentEvidenceAvailable
	}
	return result
}

// AgentJobLock is the effective lock and its expiry at the query time.
type AgentJobLock struct {
	Active bool       `json:"active"`
	Until  *time.Time `json:"until,omitempty"`
}

func agentJobLock(job *model.Job, at time.Time) AgentJobLock {
	lock := AgentJobLock{Active: job.LockedTimestamp.After(at)}
	if !job.LockedTimestamp.IsZero() {
		lock.Until = &job.LockedTimestamp
	}
	return lock
}

// AgentJobCleanupEvidence contains the authorized job state and exact cleaner matches.
type AgentJobCleanupEvidence struct {
	Name             string               `json:"jobName"`
	Status           string               `json:"status"`
	Type             model.JobType        `json:"jobType"`
	Lock             AgentJobLock         `json:"lock"`
	CreatedAt        time.Time            `json:"createdAt"`
	RunningSince     *time.Time           `json:"runningSince,omitempty"`
	RemindersEnabled bool                 `json:"remindersEnabled"`
	RecordStatus     string               `json:"cleanupRecordStatus"`
	Records          []agentCleanupRecord `json:"cleanupRecords,omitempty"`
}

// GetJobCleanupEvidence reads one scoped job and the matching cleanup records.
func (s *AgentJobDiagnosticService) GetJobCleanupEvidence(
	ctx context.Context, claims *AgentContextClaims, name string, at time.Time, rules []string,
) (*AgentJobCleanupEvidence, error) {
	job, err := s.getAuthorizedJob(ctx, claims.UserID, claims.AccountID, claims.IdentityScope, name)
	if err != nil {
		return nil, err
	}
	result := &AgentJobCleanupEvidence{
		Name: job.JobName, Status: string(job.Status), Type: job.JobType, Lock: agentJobLock(job, at),
		CreatedAt: job.CreationTimestamp, RemindersEnabled: job.AlertEnabled,
		RecordStatus: "unavailable",
	}
	if !job.RunningTimestamp.IsZero() {
		result.RunningSince = &job.RunningTimestamp
	}
	if job.CreationTimestamp.IsZero() {
		return result, nil
	}
	// The cleaner records confirmed deletions even if the run partially fails or is canceled.
	// Match the authorized job exactly and return only its policy and execution time.
	deleted, err := json.Marshal(map[string][]string{"deleted": {job.JobName}})
	if err != nil {
		return result, nil
	}
	const maxCleanupRecords = 4
	statuses := []model.CronJobRecordStatus{
		model.CronJobRecordStatusSuccess, model.CronJobRecordStatusPartial, model.CronJobRecordStatusCanceled,
	}
	err = s.db.WithContext(ctx).Model(&model.CronJobRecord{}).
		Select("name AS rule, execute_time AS executed_at").
		Where("name IN ? AND status IN ? AND execute_time >= ? AND job_data @> CAST(? AS jsonb)",
			rules, statuses, job.CreationTimestamp, string(deleted)).
		Order("execute_time DESC").Limit(maxCleanupRecords).Scan(&result.Records).Error
	if err == nil {
		result.RecordStatus = "no_matching_record"
		if len(result.Records) > 0 {
			result.RecordStatus = "recorded"
		}
	}
	return result, nil
}
