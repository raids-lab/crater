package handler

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"k8s.io/utils/ptr"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	tensorboardservice "github.com/raids-lab/crater/internal/service/tensorboard"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/cronjob"
)

const agentPolicyAll = "all"

var agentCleanupRules = []string{
	cleaner.CLEAN_LOW_GPU_USAGE_JOB, cleaner.CLEAN_LONG_TIME_RUNNING_JOB,
	cleaner.CLEAN_WAITING_JUPYTER_JOB, cleaner.CLEAN_WAITING_CUSTOM_JOB,
}

type agentPlatformPolicyQuery struct {
	Topic   string `form:"topic,default=all" binding:"oneof=all cleanup tensorboard limits"`
	JobName string `form:"jobName" binding:"max=253"`
}

func (mgr *AgentMgr) agentPlatformPolicies(c *gin.Context, claims *service.AgentContextClaims, opts agentPlatformPolicyQuery) (any, error) {
	now := time.Now()
	ctx := c.Request.Context()
	result := gin.H{"observedAt": now, "source": "running Crater backend", "topic": opts.Topic}
	if opts.JobName != "" && !agentResourceName(opts.JobName) {
		return nil, bizerr.BadRequest.ParameterError.New("invalid job name")
	}
	switch opts.Topic {
	case agentPolicyAll, "cleanup":
		rules, configs, status := mgr.readAgentCleanupRules(ctx)
		result["cleanup"] = gin.H{"status": status, "source": "Crater cron configuration and scheduler",
			"rules": rules, "effects": agentJobCleanupEffects}
		if opts.JobName != "" {
			evidence, err := mgr.diagnostics.GetJobCleanupEvidence(ctx, claims, opts.JobName, now, agentCleanupRules)
			if err != nil {
				return nil, err
			}
			result["job"] = evidence
			result["jobRuleChecks"] = checkAgentCleanupRules(evidence, configs, now)
			if gpu := mgr.readAgentGPUCleanup(ctx, claims, evidence, configs, now); gpu != nil {
				result["jobGPUCleanupEvidence"] = gpu
			}
		}
	}
	if opts.Topic == agentPolicyAll || opts.Topic == "tensorboard" {
		result["tensorboard"] = gin.H{"status": agentReadUnavailable}
		if mgr.tensorboards != nil {
			policy := tensorboardservice.LifecyclePolicy()
			policy["status"] = service.AgentEvidenceAvailable
			policy["idleCondition"] = "launcher times out after no qualifying panel activity"
			policy["effects"] = "An expired panel stops serving. Panel cleanup leaves the read-only source logs in their original storage."
			result["tensorboard"] = policy
		}
	}
	if opts.Topic == agentPolicyAll || opts.Topic == "limits" {
		result["limits"] = mgr.agentPlatformLimits(ctx, claims)
	}
	if detail, ok := result[opts.Topic].(gin.H); ok && detail["status"] == agentReadUnavailable && result["job"] == nil {
		result["status"] = agentReadUnavailable
	}
	return result, nil
}

func (mgr *AgentMgr) readAgentGPUCleanup(
	ctx context.Context, claims *service.AgentContextClaims, job *service.AgentJobCleanupEvidence,
	configs []*model.CronJobConfig, at time.Time,
) gin.H {
	if job.Status != string(batch.Running) || job.Lock.Active {
		return nil
	}
	for _, row := range configs {
		if row.Name == cleaner.CLEAN_LOW_GPU_USAGE_JOB && !row.IsSuspended() {
			parameters := agentCleanupParameters(row)
			if minutes, ok := parameters["deletionLookbackMinutes"].(int); ok {
				threshold := parameters["thresholdPercent"].(int)
				return gin.H{"source": "Prometheus DCGM, maximum-utilization cleanup predicate",
					"deletionWindow": mgr.diagnostics.GetJobGPUCleanupEvidence(ctx, claims, mgr.agentMonitor, job.Name, minutes, threshold, at)}
			}
		}
	}
	return nil
}

var agentJobCleanupEffects = map[string]string{
	"compute":         "The cleaner deletes the Volcano workload and Kubernetes releases the resources held by its Pods.",
	"temporaryFiles":  "Container writable layers and Pod-local temporary volumes are not retained after Pod deletion.",
	"persistentFiles": "User and account files remain subject to storage retention and manual deletion.",
	"logs":            "Deleting Pods may remove Kubernetes logs. Training logs in persistent storage follow its retention rules.",
	"jobHistory":      "The reconciler retains the job record and updates its state. Freed alone does not identify the trigger.",
	"lock":            "A future lock expiry protects the job from these automatic cleaners. An approval request alone grants no lock.",
}

func (mgr *AgentMgr) readAgentCleanupRules(ctx context.Context) ([]gin.H, []*model.CronJobConfig, string) {
	if mgr.cronJobs == nil {
		return nil, nil, agentReadUnavailable
	}
	configs, err := mgr.cronJobs.GetCronjobConfigs(ctx, agentCleanupRules, []model.CronJobType{model.CronJobTypeCleanerFunc}, nil, nil)
	if err != nil {
		return nil, nil, agentReadUnavailable
	}
	schedules, known := mgr.cronJobs.ScheduleStates()
	rules := make([]gin.H, 0, len(agentCleanupRules))
	for _, name := range agentCleanupRules {
		rule := gin.H{"id": name, "configStatus": "not_configured", "scheduleStatus": "unknown"}
		if known {
			setAgentRuleSchedule(rule, schedules[name])
		}
		for _, row := range configs {
			if row.Name == name {
				rule["configStatus"], rule["suspended"] = row.Status, row.IsSuspended()
				rule["cronSpec"], rule["schedulerTimezone"] = row.Spec, mgr.cronJobs.Timezone()
				rule["parameters"] = agentCleanupParameters(row)
				break
			}
		}
		rules = append(rules, rule)
	}
	return rules, configs, service.AgentEvidenceAvailable
}

func setAgentRuleSchedule(rule gin.H, state cronjob.ScheduleState) {
	if state.Scheduled {
		rule["scheduleStatus"] = "registered"
		if !state.NextRun.IsZero() {
			rule["nextRun"] = state.NextRun
		}
	} else {
		rule["scheduleStatus"] = "not_registered"
	}
}

func agentCleanupParameters(row *model.CronJobConfig) gin.H {
	switch row.Name {
	case cleaner.CLEAN_LOW_GPU_USAGE_JOB:
		var cfg cleaner.CleanLowGPUUsageRequest
		if json.Unmarshal(row.Config, &cfg) == nil && cfg.TimeRange > 0 && cfg.WaitTime > 0 {
			return gin.H{"monitoringWindowMinutes": cfg.TimeRange, "thresholdPercent": cfg.Util,
				"waitAfterReminderMinutes": cfg.WaitTime, "deletionLookbackMinutes": cfg.TimeRange + cfg.WaitTime,
				"appliesTo": "Volcano jobs with monitored GPU Pods; checks maximum utilization and a sample at the start of the lookback"}
		}
	case cleaner.CLEAN_LONG_TIME_RUNNING_JOB:
		var cfg cleaner.CleanLongTimeRunningJobsRequest
		if json.Unmarshal(row.Config, &cfg) == nil &&
			(cfg.BatchDays == nil || *cfg.BatchDays > 0) && (cfg.InteractiveDays == nil || *cfg.InteractiveDays > 0) {
			return gin.H{"batchDays": ptr.Deref(cfg.BatchDays, 0), "interactiveDays": ptr.Deref(cfg.InteractiveDays, 0),
				"batchDaysDefaulted": cfg.BatchDays == nil, "interactiveDaysDefaulted": cfg.InteractiveDays == nil,
				"reminderLeadHours": cleaner.LongRunningReminderLead.Hours(),
				"appliesTo":         "Running Volcano jobs; Jupyter and Web IDE use the interactive threshold"}
		}
	default:
		var cfg cleaner.CancelWaitingJobsRequest
		if json.Unmarshal(row.Config, &cfg) == nil && cfg.WaitMinitues > 0 {
			return gin.H{"waitMinutes": cfg.WaitMinitues, "jobTypes": []model.JobType{cleaner.WaitingPolicyJobType(row.Name)},
				"jobTypesDefaulted": len(cfg.JobTypes) == 0, "appliesTo": "Pending jobs without scheduling evidence; no reminder"}
		}
	}
	return gin.H{"status": agentReadUnavailable}
}

func checkAgentCleanupRules(job *service.AgentJobCleanupEvidence, configs []*model.CronJobConfig, now time.Time) map[string]string {
	checks := make(map[string]string, len(configs))
	for _, rule := range configs {
		var status string
		if rule.IsSuspended() {
			status = "suspended"
		} else if job.Lock.Active {
			status = "protected_by_lock"
		} else {
			status = checkAgentCleanupThreshold(job, rule, now)
		}
		checks[rule.Name] = status
	}
	return checks
}

func checkAgentCleanupThreshold(job *service.AgentJobCleanupEvidence, rule *model.CronJobConfig, now time.Time) string {
	params := agentCleanupParameters(rule)
	if params["status"] == agentReadUnavailable {
		return agentReadUnavailable
	}
	switch rule.Name {
	case cleaner.CLEAN_LOW_GPU_USAGE_JOB:
		return "needs_cleaner_window_gpu_samples"
	case cleaner.CLEAN_LONG_TIME_RUNNING_JOB:
		if job.Status != string(batch.Running) || job.RunningSince == nil {
			return "running_age_not_established"
		}
		days := params["batchDays"].(int)
		if job.Type == model.JobTypeJupyter || job.Type == model.JobTypeWebIDE {
			days = params["interactiveDays"].(int)
		}
		if now.Sub(*job.RunningSince).Hours() > 24*float64(days) {
			return "runtime_threshold_met"
		}
		return "below_runtime_threshold"
	default:
		if job.Status != string(batch.Pending) || !slices.Contains(params["jobTypes"].([]model.JobType), job.Type) {
			return "outside_waiting_scope"
		}
		if job.CreatedAt.IsZero() {
			return "wait_age_unknown"
		}
		if now.Sub(job.CreatedAt).Minutes() > float64(params["waitMinutes"].(int)) {
			return "wait_threshold_met_needs_live_scheduling_check"
		}
		return "below_wait_threshold"
	}
}

func (mgr *AgentMgr) agentPlatformLimits(ctx context.Context, claims *service.AgentContextClaims) gin.H {
	result := gin.H{"accountId": claims.AccountID, "billingAdmission": agentReadUnavailable, "download": gin.H{"status": agentReadUnavailable},
		"resourceQuota": "See the authorized account resource quota and queue queries.",
		"storageQuota":  "See the authorized personal or account storage quota query."}
	if mgr.billing != nil {
		result["billingAdmission"] = mgr.billing.IsActive(ctx)
	}
	if mgr.executionPolicy != nil {
		scheduler, err := mgr.executionPolicy.GetSchedulerExtenderConfig(ctx)
		if err == nil {
			result["schedulerExtender"] = gin.H{"source": "SystemConfig",
				"enabled": scheduler.SchedulerExtenderEnabled, "queueQuotaEnabled": scheduler.QueueQuotaEnabled,
				"jobWaitingToleranceSeconds": scheduler.JobWaitingToleranceSeconds}
		}
		cfg, err := mgr.executionPolicy.GetModelDownloadLimitConfig(ctx)
		if err == nil {
			exempt := slices.Contains(cfg.WhitelistUserIDs, claims.UserID)
			result["download"] = gin.H{"source": "SystemConfig and built-in defaults for unset values",
				"enabled": cfg.Enabled, "exempt": exempt, "maxConcurrent": cfg.MaxConcurrent,
				"windowHours": cfg.WindowHours, "maxSuccessfulDownloads": cfg.MaxSuccessfulDownloads}
		}
	}
	return result
}
