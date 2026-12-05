package handler

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/aitaskctl"
	"github.com/raids-lab/crater/pkg/utils"
	"github.com/raids-lab/crater/pkg/vcjob/admission"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

const agentAdmissionUnavailable = "unavailable"

type agentRequestedResources struct {
	Resources []string `form:"resource" binding:"required,min=1,max=16,dive,required,max=324"`
}

func agentParseResources(inputs []string) (v1.ResourceList, error) {
	requests := make(v1.ResourceList, len(inputs))
	for _, input := range inputs {
		name, value, found := strings.Cut(input, "=")
		quantity, err := resource.ParseQuantity(value)
		if !found || len(validation.IsQualifiedName(name)) != 0 ||
			len(value) > 32 || err != nil || quantity.Sign() < 0 {
			return nil, bizerr.BadRequest.ParameterError.New("expected a resource name and a nonnegative Kubernetes quantity")
		}
		key := v1.ResourceName(name)
		if _, exists := requests[key]; exists {
			return nil, bizerr.BadRequest.ParameterError.New("duplicate resource name")
		}
		requests[key] = quantity
	}
	return requests, nil
}

type agentJobCostQuery struct {
	agentRequestedResources
	RuntimeMinutes int `form:"runtimeMinutes" binding:"required,min=1,max=43200"`
}

func (mgr *AgentMgr) agentJobCost(c *gin.Context, _ *service.AgentContextClaims, input agentJobCostQuery) (any, error) {
	requests, err := agentParseResources(input.Resources)
	if err != nil {
		return nil, err
	}
	if mgr.billing == nil {
		return gin.H{"status": "unavailable"}, nil
	}
	result, err := mgr.billing.EstimateJobCost(c.Request.Context(), requests, time.Duration(input.RuntimeMinutes)*time.Minute)
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "estimate job cost failed")
	}
	return gin.H{"estimate": result, "requests": utils.ToStringMap(requests),
		"runtimeMinutes": input.RuntimeMinutes, "currency": "Crater points", "source": "Crater settlement rules"}, nil
}

type agentJobAdmissionQuery struct {
	Resources   []string `form:"resource" binding:"max=16,dive,required,max=324"`
	JobName     string   `form:"jobName" binding:"max=253"`
	Interactive bool     `form:"interactive"`
}

func (mgr *AgentMgr) agentJobAdmission(c *gin.Context, claims *service.AgentContextClaims, input agentJobAdmissionQuery) (any, error) {
	ctx := c.Request.Context()
	account, _, err := agentActiveAccount(ctx, claims)
	if err != nil {
		return nil, err
	}
	requests, job, err := mgr.agentAdmissionInputs(c, claims, input)
	if err != nil {
		return nil, err
	}
	checks := mgr.agentSubmissionChecks(c, claims, input.Interactive)
	values := utils.ToStringMap(requests)
	result := gin.H{"requests": values, "checks": checks, "schedulerDecision": "unknown", "scope": "active account"}
	queue := vcqueue.ResolveJobQueueName(util.JWTMessage{UserID: claims.UserID, AccountID: account.ID, AccountName: account.Name})
	if job != nil {
		if job.Spec.Queue != "" {
			queue = job.Spec.Queue
		}
		result["jobName"] = input.JobName
		checks["configuredTaskFit"] = mgr.agentConfiguredTaskFit(c, job)
	} else {
		checks["configuredTaskFit"] = "configuration_required"
	}
	if mgr.queueQuota != nil {
		perJob, quotaErr := mgr.queueQuota.CheckRequestedResourceLimit(ctx, claims.UserID, account.ID, queue, values)
		if quotaErr != nil {
			return nil, bizerr.Internal.ServiceError.Wrap(quotaErr, "read applicable job quota failed")
		}
		current, quotaErr := mgr.queueQuota.CheckUserResourceLimit(ctx, claims.UserID, account.ID, queue, values)
		if quotaErr != nil {
			return nil, bizerr.Internal.ServiceError.Wrap(quotaErr, "read occupied job quota failed")
		}
		result["perJobQuota"], result["quotaWithCurrentWorkloads"] = perJob, current
	}
	if mgr.platformRead != nil {
		capacity, capacityErr := mgr.platformRead.GetClusterCapacity(ctx)
		if capacityErr == nil {
			result["estimatedClusterHeadroom"] = capacity.EstimatedAvailable
		}
	}
	result["unchecked"] = []string{"job-type-specific fields and admission webhooks", "image and mount usability", "scheduler placement"}
	return result, nil
}

func (mgr *AgentMgr) agentAdmissionInputs(
	c *gin.Context, claims *service.AgentContextClaims, input agentJobAdmissionQuery,
) (v1.ResourceList, *batch.Job, error) {
	if (input.JobName == "") == (len(input.Resources) == 0) {
		return nil, nil, bizerr.BadRequest.ParameterError.New("provide either a job name or its aggregate resource requests")
	}
	if input.JobName == "" {
		requests, err := agentParseResources(input.Resources)
		return requests, nil, err
	}
	job, err := mgr.diagnostics.GetJobAdmissionConfig(c.Request.Context(), claims, input.JobName)
	if err != nil {
		return nil, nil, err
	}
	if job == nil || len(job.Spec.Tasks) == 0 {
		return nil, nil, bizerr.Conflict.JobAdmissionFailed.New("stored job configuration is unavailable")
	}
	return vcjobservice.CalculateJobResources(job), job, nil
}

func (mgr *AgentMgr) agentConfiguredTaskFit(c *gin.Context, job *batch.Job) string {
	if mgr.admissionReader == nil {
		return agentAdmissionUnavailable
	}
	placement, err := admission.CheckJobAdmission(c.Request.Context(), mgr.admissionReader, job)
	if err != nil {
		return agentAdmissionUnavailable
	}
	if !placement.Accepted {
		return "does_not_fit_allocatable_nodes"
	}
	return "fits_allocatable_nodes"
}

func (mgr *AgentMgr) agentSubmissionChecks(c *gin.Context, claims *service.AgentContextClaims, interactive bool) map[string]string {
	ctx := c.Request.Context()
	checks := map[string]string{
		"submissionPermission": agentAdmissionUnavailable,
		"billing":              agentAdmissionUnavailable,
		"jobCount":             agentAdmissionUnavailable,
	}
	if mgr.userBans != nil {
		err := mgr.userBans.RequireCapability(ctx, claims.UserID, service.UserBanCapabilityJobSubmission)
		checks["submissionPermission"] = agentCheckResult(err, "job_submission_not_allowed")
	}
	if mgr.billing != nil {
		err := mgr.billing.OnJobCreateCheck(ctx, claims.UserID, claims.AccountID)
		checks["billing"] = service.BillingAdmissionStatus(err)
	}
	if exceeded, err := aitaskctl.CheckResourcesBeforeCreateJob(ctx, claims.UserID, claims.AccountID); err == nil {
		checks["jobCount"] = "passed"
		if len(exceeded) != 0 {
			checks["jobCount"] = "limit_reached"
		}
	}
	if interactive {
		err := aitaskctl.CheckInteractiveLimitBeforeCreate(ctx, claims.UserID, claims.AccountID)
		checks["interactiveJobCount"] = agentCheckResult(err, "interactive_job_limit_or_unavailable")
	}
	return checks
}

func agentCheckResult(err error, blocked string) string {
	if err == nil {
		return "passed"
	}
	if reason, ok := bizerr.FromError(err); ok && reason.Code == bizerr.Internal.DatabaseError {
		return agentAdmissionUnavailable
	}
	return blocked
}
