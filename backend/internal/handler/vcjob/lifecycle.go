package vcjob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/utils"
	vcjobadmission "github.com/raids-lab/crater/pkg/vcjob/admission"
)

const agentJobClaimKey = "crater-agent-job-claim"

func bindJobSubmission(c *gin.Context, request any) error {
	if c.GetHeader(service.AgentJobSubmissionHeader) == "" {
		return c.ShouldBindJSON(request)
	}
	return c.ShouldBindBodyWithJSON(request)
}

func jobSubmissionName(c *gin.Context, token util.JWTMessage, prefix string) (string, error) {
	header := c.GetHeader(service.AgentJobSubmissionHeader)
	if header == "" {
		return utils.GenerateJobName(prefix, token.Username), nil
	}
	raw, _ := c.Get(gin.BodyBytesKey)
	body, ok := raw.([]byte)
	if !ok {
		return "", bizerr.BadRequest.ParameterError.New("missing confirmed job request")
	}
	digest := sha256.Sum256(body)
	claim, err := service.NewAgentConversationService(query.GetDB()).TakeJobSubmission(
		c.Request.Context(), token.UserID, token.AccountID, prefix, header, hex.EncodeToString(digest[:]),
	)
	if err != nil {
		return "", err
	}
	if _, err := getJob(c.Request.Context(), claim.SourceJob, &token); err != nil {
		return "", bizerr.Forbidden.PermissionDenied.New("source job is no longer accessible")
	}
	c.Set(agentJobClaimKey, claim)
	return claim.JobName, nil
}

// submitJob hands the job straight to volcano. Queue quota and timeout blocking are decided by the
// extender endpoint during volcano's scheduling session, not here.
func (mgr *VolcanojobMgr) submitJob(
	ctx context.Context,
	token util.JWTMessage,
	job *batch.Job,
	sysAdminEnabled bool,
) error {
	pods := make([]*v1.PodSpec, 0, len(job.Spec.Tasks))
	for i := range job.Spec.Tasks {
		pods = append(pods, &job.Spec.Tasks[i].Template.Spec)
	}
	if err := service.ApplyUserJobCapabilities(ctx, token.UserID, sysAdminEnabled, pods...); err != nil {
		return err
	}
	if err := mgr.ensureJobAdmitted(ctx, job); err != nil {
		return err
	}
	if err := mgr.checkRequestedResourceLimit(ctx, token, job); err != nil {
		return err
	}
	claim, _ := ctx.Value(agentJobClaimKey).(*service.AgentJobSubmissionClaim)
	if claim != nil {
		if job.Annotations == nil {
			job.Annotations = make(map[string]string)
		}
		job.Annotations[service.AgentJobRevisionAnnotation] = claim.Revision
	}
	if err := mgr.activateJob(ctx, job); err != nil {
		return err
	}
	if claim != nil {
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if err := service.NewAgentConversationService(query.GetDB()).FinishJobSubmission(persistCtx, claim); err != nil {
			klog.Warningf("record confirmed Agent job submission %q: %v", job.Name, err)
		}
	}
	return nil
}

func (mgr *VolcanojobMgr) activateJob(ctx context.Context, job *batch.Job) error {
	if err := service.ApplyJobPodBandwidth(ctx, mgr.configService, mgr.kubeClient, job); err != nil {
		return err
	}
	return vcjobservice.ActivateJob(ctx, mgr.client, mgr.serviceManager, job)
}

func (mgr *VolcanojobMgr) ensureJobAdmitted(ctx context.Context, job *batch.Job) error {
	admission, err := vcjobadmission.CheckJobAdmission(ctx, mgr.client, job)
	if err != nil {
		return err
	}
	if !admission.Accepted {
		return bizerr.Conflict.JobAdmissionFailed.New(admission.Reason)
	}
	return nil
}

// checkRequestedResourceLimit rejects a job whose own request already exceeds the user's queue quota:
// no amount of waiting would ever let it run, so queuing it would only be misleading.
func (mgr *VolcanojobMgr) checkRequestedResourceLimit(
	ctx context.Context,
	token util.JWTMessage,
	job *batch.Job,
) error {
	if mgr.queueQuotaSvc == nil {
		return nil
	}

	check, err := mgr.queueQuotaSvc.CheckRequestedResourceLimit(
		ctx,
		token.UserID,
		token.AccountID,
		job.Spec.Queue,
		utils.ToStringMap(vcjobservice.CalculateJobResources(job)),
	)
	if err != nil {
		return err
	}
	if check.Enabled && check.Exceeded {
		return bizerr.BadRequest.ParameterError.New(
			"requested resources exceed user queue quota: " +
				formatExceededResourceLimitDetails(check.Details),
		)
	}
	return nil
}

func formatExceededResourceLimitDetails(details []service.ResourceLimitDetail) string {
	parts := make([]string, 0, len(details))
	for _, detail := range details {
		if !detail.Exceeded {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s requested %s exceeds limit %s", detail.Resource, detail.Used, detail.Limit))
	}
	if len(parts) == 0 {
		return "requested resources exceed user queue quota"
	}
	return strings.Join(parts, "; ")
}

// handleJobSubmissionError preserves business codes and classifies other submission errors.
func handleJobSubmissionError(c *gin.Context, err error) {
	if _, ok := bizerr.FromError(err); ok {
		resputil.HandleError(c, err)
		return
	}
	resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, err.Error()))
}
