package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	// 需要引入 controller-runtime client
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config" // 需要引入 config 获取 namespace
	"github.com/raids-lab/crater/pkg/utils"
)

//nolint:gochecknoinits // init is used to register handler routes
func init() {
	Registers = append(Registers, NewGpuAnalysisMgr)
}

type GpuAnalysisMgr struct {
	name          string
	client        client.Client // [新增] 添加 controller-runtime client 以便操作 CRD
	service       *service.GpuAnalysisService
	configService *service.ConfigService
	noticeService *service.NoticeService
}

func NewGpuAnalysisMgr(conf *RegisterConfig) Manager {
	return &GpuAnalysisMgr{
		name:          "gpu-analysis",
		client:        conf.Client,
		service:       conf.GpuAnalysisService,
		configService: conf.ConfigService,
		noticeService: conf.NoticeService,
	}
}

func (mgr *GpuAnalysisMgr) GetName() string                      { return mgr.name }
func (mgr *GpuAnalysisMgr) RegisterPublic(_ *gin.RouterGroup)    {}
func (mgr *GpuAnalysisMgr) RegisterProtected(_ *gin.RouterGroup) {}

func (mgr *GpuAnalysisMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("", mgr.ListAnalyses)
	g.PUT("/:id/review", mgr.UpdateReviewStatus)

	// [新增] 确认并停止作业的接口
	g.POST("/:id/confirm-stop", mgr.ConfirmAndStopJob)

	g.POST("/trigger/pod", mgr.TriggerPodAnalysis)
	g.POST("/trigger/job", mgr.TriggerJobAnalysis)
	g.POST("/trigger/all-jobs", mgr.TriggerAllJobsAnalysis)
}

type TriggerAnalysisReq struct {
	Namespace string `json:"namespace" binding:"required"`
	PodName   string `json:"podName" binding:"required"`
}

// TriggerPodAnalysis godoc
// @Summary		手动触发对单个 Pod 的 GPU 分析
// @Description	用于测试和演示。提供 Pod 的 namespace 和 name 来启动一次完整的两阶段分析。
// @Tags			GpuAnalysis
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			data	body		TriggerAnalysisReq		true	"Pod 信息"
// @Success		200		{object}	resputil.Response[model.GpuAnalysis] "分析成功，返回创建的分析记录"
// @Failure		400		{object}	resputil.Response[any] "请求参数错误"
// @Failure		500		{object}	resputil.Response[any] "分析过程中发生错误"
// @Router			/v1/admin/gpu-analysis/trigger [post]
func (mgr *GpuAnalysisMgr) TriggerPodAnalysis(c *gin.Context) {
	if !mgr.configService.IsGpuAnalysisEnabled(c.Request.Context()) {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("GPU Analysis feature is currently disabled."))
		return
	}

	var req TriggerAnalysisReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	analysisResult, err := mgr.service.AnalyzePodByName(c.Request.Context(), req.Namespace, req.PodName)
	if err != nil {
		klog.Errorf("Manual analysis trigger failed for pod %s: %v", req.PodName, err)
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}
	resputil.Success(c, analysisResult)
}

// GpuAnalysisWithJobInfo 是 ListAnalyses 接口的返回结构体
// 它在 GpuAnalysis 的基础上增加了 Job 的相关信息
type GpuAnalysisWithJobInfo struct {
	model.GpuAnalysis
	Name            string
	JobType         model.JobType
	Resources       datatypes.JSONType[v1.ResourceList]
	Nodes           datatypes.JSONType[[]string]
	Status          batch.JobPhase `json:"status"`
	LockedTimestamp time.Time      `json:"lockedTimestamp"`
	UserNickname    string         `json:"UserNickname"`
}

// ListAnalyses godoc
// @Summary		列出所有 GPU 分析记录（包含作业信息）
// @Description	按创建时间降序列出所有 GPU 分析记录，并附带关联作业的类型、资源和节点信息
// @Tags			GpuAnalysis
// @Produce		json
// @Security		Bearer
// @Success		200	{object}	resputil.Response[[]GpuAnalysisWithJobInfo] "成功"
// @Failure		500	{object}	resputil.Response[any] "服务器错误"
// @Router			/v1/admin/gpu-analysis [get]
func (mgr *GpuAnalysisMgr) ListAnalyses(c *gin.Context) {
	var results []GpuAnalysisWithJobInfo
	ga := query.GpuAnalysis
	j := query.Job
	u := query.User

	err := ga.WithContext(c.Request.Context()).
		LeftJoin(j, ga.JobName.EqCol(j.JobName)).
		LeftJoin(u, ga.UserID.EqCol(u.ID)).
		Order(ga.Phase2Score.Desc(), ga.CreatedAt.Desc()).
		Select(ga.ALL, j.Name, j.JobType, j.Resources, j.Nodes, j.Status, j.LockedTimestamp, u.Nickname.As("user_nickname")).
		Scan(&results)

	if err != nil {
		resputil.Error(c, fmt.Sprintf("list gpu analyses failed: %v", err), resputil.NotSpecified)
		return
	}
	resputil.Success(c, results)
}

type UpdateReviewStatusReq struct {
	ReviewStatus model.ReviewStatus `json:"reviewStatus" binding:"required,min=1"`
}

// UpdateReviewStatus godoc
// @Summary		更新管理员对分析记录的审核状态
// @Description	管理员在前端审核后，调用此接口将记录标记为“已确认占卡”或“已忽略”
// @Tags			GpuAnalysis
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			id		path		int						true	"分析记录ID"
// @Param			data	body		UpdateReviewStatusReq	true	"新的审核状态"
// @Success		200		{object}	resputil.Response[string] "更新成功"
// @Failure		400		{object}	resputil.Response[any] "请求参数错误"
// @Failure		500		{object}	resputil.Response[any] "服务器错误"
// @Router			/v1/admin/gpu-analysis/{id}/review [put]
func (mgr *GpuAnalysisMgr) UpdateReviewStatus(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		resputil.BadRequestError(c, "Invalid ID format")
		return
	}
	if id <= 0 {
		resputil.BadRequestError(c, "ID must be a positive integer")
		return
	}

	var req UpdateReviewStatusReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	if req.ReviewStatus != model.ReviewStatusConfirmed && req.ReviewStatus != model.ReviewStatusIgnored {
		resputil.Error(c, "Invalid review status provided. Must be Confirmed(2) or Ignored(3).", http.StatusBadRequest)
		return
	}

	ga := query.GpuAnalysis
	info, err := ga.WithContext(c.Request.Context()).
		Where(ga.ID.Eq(uint(id))).
		Updates(model.GpuAnalysis{ReviewStatus: req.ReviewStatus})

	if err != nil {
		resputil.Error(c, fmt.Sprintf("update review status failed: %v", err), resputil.NotSpecified)
		return
	}
	if info.RowsAffected == 0 {
		resputil.Error(c, fmt.Sprintf("analysis record with id %d not found", id), resputil.NotSpecified)
		return
	}
	resputil.Success(c, "success")
}

type TriggerJobAnalysisReq struct {
	JobName string `json:"jobName" binding:"required"`
}

// TriggerJobAnalysis godoc
// @Summary		手动触发对单个 Job 的 GPU 分析
// @Description	提供 Job 的 name 来启动一次完整的分析。如果该 Job 已有分析记录，则更新；否则创建新记录。
// @Tags			GpuAnalysis
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			data	body		TriggerJobAnalysisReq		true	"Job 信息"
// @Success		200		{object}	resputil.Response[model.GpuAnalysis] "分析成功，返回创建或更新后的分析记录"
// @Failure		400		{object}	resputil.Response[any] "请求参数错误"
// @Failure		500		{object}	resputil.Response[any] "分析过程中发生错误"
// @Router			/v1/admin/gpu-analysis/trigger/job [post]
func (mgr *GpuAnalysisMgr) TriggerJobAnalysis(c *gin.Context) {
	if !mgr.configService.IsGpuAnalysisEnabled(c.Request.Context()) {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("GPU Analysis feature is currently disabled."))
		return
	}

	var req TriggerJobAnalysisReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	analysisResult, err := mgr.service.AnalyzeJobByName(c.Request.Context(), req.JobName)
	if err != nil {
		klog.Errorf("Manual job analysis trigger failed for job %s: %v", req.JobName, err)
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}

	resputil.Success(c, analysisResult)
}

type TriggerAllJobsAnalysisResponse struct {
	QueuedJobs int    `json:"queuedJobs"`
	Message    string `json:"message"`
}

// TriggerAllJobsAnalysis godoc
// @Summary		触发对所有运行中 Job 的异步 GPU 分析
// @Description	此接口会查找所有符合条件的运行中 Job，并将它们加入后台分析队列。接口会立即返回，分析将在后台异步进行。
// @Tags			GpuAnalysis
// @Produce		json
// @Security		Bearer
// @Success		200		{object}	resputil.Response[TriggerAllJobsAnalysisResponse] "成功，返回入队的 Job 数量"
// @Failure		500		{object}	resputil.Response[any] "服务器错误或队列已满"
// @Router			/v1/admin/gpu-analysis/trigger/all-jobs [post]
func (mgr *GpuAnalysisMgr) TriggerAllJobsAnalysis(c *gin.Context) {
	if !mgr.configService.IsGpuAnalysisEnabled(c.Request.Context()) {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("GPU Analysis feature is currently disabled."))
		return
	}

	count, err := mgr.service.TriggerAllJobsAnalysis(c.Request.Context())
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}

	responseData := TriggerAllJobsAnalysisResponse{
		QueuedJobs: count,
		Message:    fmt.Sprintf("%d jobs have been queued for analysis.", count),
	}

	resputil.Success(c, responseData)
}

// ConfirmAndStopJob godoc
// @Summary		确认占卡并停止作业
// @Description	将分析记录标记为“已确认”，并立即停止（删除）对应的 Volcano Job。可选的 announcement 字段用于同时发布一条平台公告。
// @Tags			GpuAnalysis
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			id		path		int						true	"分析记录ID"
// @Param			data	body		ConfirmAndStopReq		false	"可选的平台公告"
// @Success		200		{object}	resputil.Response[ConfirmAndStopResp] "停止结果、可选通知 ID 和告警信息"
// @Failure		400		{object}	resputil.Response[any] "请求参数错误"
// @Failure		500		{object}	resputil.Response[any] "操作失败"
// @Router			/v1/admin/gpu-analysis/{id}/confirm-stop [post]
func (mgr *GpuAnalysisMgr) ConfirmAndStopJob(c *gin.Context) {
	id, req, ok := bindConfirmAndStop(c)
	if !ok {
		return
	}

	ctx := c.Request.Context()
	ga := query.GpuAnalysis
	analysis, err := ga.WithContext(ctx).Where(ga.ID.Eq(id)).First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("analysis record not found: %v", err), resputil.NotSpecified)
		return
	}

	stopResult, err := mgr.stopJobByName(ctx, analysis.JobName)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}

	resp := buildConfirmAndStopResp(analysis, stopResult)
	// Create the idempotent personal notice before marking the analysis confirmed.
	// If the status update fails, a retry sees the job as already stopped and will
	// not revisit this branch, so delaying the notice until after it can lose it.
	mgr.attachStopNotice(ctx, analysis, stopResult, &resp)
	if err := markAnalysisConfirmed(ctx, id); err != nil {
		resputil.Error(c, fmt.Sprintf("failed to update review status: %v", err), resputil.NotSpecified)
		return
	}
	if req.Announcement != nil {
		allowed, warning := mgr.platformAnnouncementAllowed(ctx, analysis.ID, stopResult)
		if allowed {
			mgr.createRequestedAnnouncement(c, analysis, req.Announcement, &resp)
		} else {
			resp.AnnouncementSkipped = true
			appendWarning(&resp, warning)
		}
	}
	resputil.Success(c, resp)
}

func bindConfirmAndStop(c *gin.Context) (uint, ConfirmAndStopReq, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("invalid analysis id"))
		return 0, ConfirmAndStopReq{}, false
	}
	var req ConfirmAndStopReq
	if bindErr := c.ShouldBindJSON(&req); bindErr != nil && !errors.Is(bindErr, io.EOF) {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(bindErr, "invalid request body"))
		return 0, ConfirmAndStopReq{}, false
	}
	return uint(id), req, true
}

func markAnalysisConfirmed(ctx context.Context, id uint) error {
	ga := query.GpuAnalysis
	_, err := ga.WithContext(ctx).
		Where(ga.ID.Eq(id)).
		Updates(model.GpuAnalysis{ReviewStatus: model.ReviewStatusConfirmed})
	return err
}

func buildConfirmAndStopResp(analysis *model.GpuAnalysis, result jobStopResult) ConfirmAndStopResp {
	stopped := result.Transitioned
	resp := ConfirmAndStopResp{
		JobName:        analysis.JobName,
		Stopped:        stopped,
		AlreadyStopped: !stopped,
	}
	if result.JobEnded {
		resp.Warning = "job has already ended; its status and completion time were preserved and no new notification was sent"
	} else if !stopped {
		resp.Warning = "job was already stopped; no new notification was sent"
	}
	return resp
}

func (mgr *GpuAnalysisMgr) attachStopNotice(
	ctx context.Context,
	analysis *model.GpuAnalysis,
	stopResult jobStopResult,
	resp *ConfirmAndStopResp,
) {
	if !resp.Stopped {
		return
	}
	noticeIntent, warning := mgr.createStopNotice(ctx, analysis, stopResult.JobRecord)
	if noticeIntent != nil {
		resp.NoticeID = &noticeIntent.ID
	}
	if warning != "" {
		resp.Warning = warning
	}
}

func (mgr *GpuAnalysisMgr) platformAnnouncementAllowed(
	ctx context.Context,
	analysisID uint,
	stopResult jobStopResult,
) (allowed bool, warning string) {
	if stopResult.JobEnded {
		return false, "platform announcement was not published because the job had already ended"
	}
	if stopResult.Transitioned {
		return true, ""
	}
	if mgr.noticeService == nil {
		return false, "platform announcement was not published because this confirmation did not stop the job"
	}
	hasStopNotice, err := mgr.noticeService.HasNoticeBySourceKey(ctx, stopNoticeSourceKey(analysisID))
	if err != nil {
		return false, "platform announcement was not published: " + err.Error()
	}
	if !hasStopNotice {
		return false, "platform announcement was not published because this confirmation did not stop the job"
	}
	return true, ""
}

func stopNoticeSourceKey(analysisID uint) string {
	return fmt.Sprintf("gpu-analysis:%d:confirm-stop", analysisID)
}

func stopAnnouncementSourceKey(analysisID uint) string {
	return fmt.Sprintf("gpu-analysis:%d:confirm-stop:announcement", analysisID)
}

func (mgr *GpuAnalysisMgr) createRequestedAnnouncement(
	c *gin.Context,
	analysis *model.GpuAnalysis,
	announcement *ConfirmAndStopAnnouncement,
	resp *ConfirmAndStopResp,
) {
	if announcement == nil {
		return
	}
	if mgr.noticeService == nil {
		appendWarning(resp, "platform announcement service is unavailable")
		return
	}
	notice, _, err := mgr.noticeService.CreatePlatformAnnouncement(
		c.Request.Context(),
		util.GetToken(c),
		stopAnnouncementSourceKey(analysis.ID),
		&service.UpsertNoticeInput{
			Title:    announcement.Title,
			Content:  announcement.Content,
			Category: announcement.Category,
			Severity: announcement.Severity,
			Audience: string(model.NoticeAudiencePlatform),
		},
	)
	if err != nil {
		appendWarning(resp, "platform announcement was not created: "+err.Error())
		return
	}
	resp.AnnouncementID = &notice.ID
}

// ConfirmAndStopReq is the optional body for confirm-stop.
type ConfirmAndStopReq struct {
	Announcement *ConfirmAndStopAnnouncement `json:"announcement,omitempty"`
}

type ConfirmAndStopAnnouncement struct {
	Title    string `json:"title"`
	Content  string `json:"content"`
	Category string `json:"category"`
	Severity string `json:"severity"`
}

type ConfirmAndStopResp struct {
	JobName             string `json:"jobName"`
	Stopped             bool   `json:"stopped"`
	AlreadyStopped      bool   `json:"alreadyStopped"`
	NoticeID            *uint  `json:"noticeId,omitempty"`
	AnnouncementID      *uint  `json:"announcementId,omitempty"`
	AnnouncementSkipped bool   `json:"announcementSkipped,omitempty"`
	Warning             string `json:"warning,omitempty"`
}

func appendWarning(resp *ConfirmAndStopResp, warning string) {
	if warning == "" {
		return
	}
	if resp.Warning == "" {
		resp.Warning = warning
		return
	}
	resp.Warning += "; " + warning
}

func (mgr *GpuAnalysisMgr) createStopNotice(
	ctx context.Context,
	analysis *model.GpuAnalysis,
	job *model.Job,
) (notice *model.Notice, warning string) {
	if mgr.noticeService == nil {
		return nil, "notification service is unavailable"
	}
	userID := analysis.UserID
	if userID == 0 && job != nil {
		userID = job.UserID
	}
	if userID == 0 {
		return nil, "job owner is unavailable; notification was not created"
	}

	gpuCount, nodeNames, err := jobResourceSummary(ctx, job)
	if err != nil {
		return nil, "GPU resource types could not be read; personal notification was not created: " + err.Error()
	}
	params, err := json.Marshal(map[string]string{
		"jobName": analysis.JobName,
		"gpu":     fmt.Sprint(gpuCount),
		"nodes":   nodeNames,
	})
	if err != nil {
		return nil, "notification template parameters were not encoded"
	}

	createdNotice, _, err := mgr.noticeService.CreateSystem(ctx, &service.SystemNoticeInput{
		Title:          "作业因违规占用 GPU 资源被停止",
		Content:        fmt.Sprintf("经管理员核实，作业 %s 因违规占用 GPU 资源已被停止。涉及 GPU：%d 张；节点：%s。如有异议，请联系平台管理员。", analysis.JobName, gpuCount, nodeNames),
		Severity:       model.NoticeSeverityImportant,
		UserID:         userID,
		SourceKey:      stopNoticeSourceKey(analysis.ID),
		TemplateKey:    "notice.system.gpuStopped",
		TemplateParams: datatypes.JSON(params),
		RelatedType:    model.NoticeRelatedTypeJob,
		RelatedID:      analysis.JobName,
	})
	if err != nil {
		return nil, "personal notification was not created: " + err.Error()
	}
	return createdNotice, ""
}

func jobResourceSummary(ctx context.Context, job *model.Job) (gpuCount int64, nodeNames string, err error) {
	if job == nil {
		return 0, "", nil
	}
	nodes := job.Nodes.Data()
	nodeNames = strings.Join(nodes, ", ")
	jobResources := job.Resources.Data()
	if len(jobResources) == 0 {
		return 0, nodeNames, nil
	}
	// Resolve GPU resources by configured type, not by name: VGPU components must
	// not count as cards, and GPU resource names are configurable. Match statistics
	// by including soft-deleted definitions for historical jobs.
	var gpuResourceNames []string
	err = query.Resource.WithContext(ctx).Unscoped().
		Where(query.Resource.Type.Eq(string(model.ResourceTypeGPU))).
		Pluck(query.Resource.ResourceName, &gpuResourceNames)
	if err != nil {
		return 0, nodeNames, err
	}
	configuredGPUs := make(map[string]struct{}, len(gpuResourceNames))
	for _, name := range gpuResourceNames {
		configuredGPUs[name] = struct{}{}
	}
	for name, quantity := range jobResources {
		if _, ok := configuredGPUs[name.String()]; ok {
			gpuCount += quantity.Value()
		}
	}
	return gpuCount, nodeNames, nil
}

type jobStopResult struct {
	JobRecord    *model.Job
	Transitioned bool
	JobEnded     bool
}

var errJobEndedAfterClaim = bizerr.Internal.K8sServiceError.New("job ended while stopping")

// stopJobByName claims the active-to-stopped transition atomically, then
// deletes the Kubernetes Job for the request that won the claim.
func (mgr *GpuAnalysisMgr) stopJobByName(ctx context.Context, jobName string) (jobStopResult, error) {
	var result jobStopResult
	j := query.Job

	// 1. Read the active database record.
	jobRecord, err := j.WithContext(ctx).Where(j.JobName.Eq(jobName)).First()
	if err == nil {
		result.JobRecord = jobRecord
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return result, bizerr.Internal.DatabaseError.Wrap(err, "get job record failed")
	}

	// A terminal job has already ended normally. Confirming the review must not
	// rewrite its state, completion time, or send a "stopped" notification.
	if jobRecord != nil && utils.IsJobPhaseTerminal(jobRecord.Status) {
		result.JobEnded = true
		return result, nil
	}

	// 2. Look up the Kubernetes resource. NotFound means it is already stopped.
	job := &batch.Job{}
	namespace := config.GetConfig().Namespaces.Job
	err = mgr.client.Get(ctx, client.ObjectKey{Name: jobName, Namespace: namespace}, job)
	exists := err == nil
	if err != nil && !k8serrors.IsNotFound(err) {
		return result, bizerr.Internal.K8sServiceError.Wrap(err, "get job from Kubernetes failed")
	}
	if exists && utils.IsJobPhaseTerminal(job.Status.State.Phase) {
		result.JobEnded = true
		return result, nil
	}

	// Compatibility path for a Kubernetes Job without a database record: the
	// delete itself is the only observable transition. This path is best-effort;
	// normal jobs always have a database row and use the atomic claim below.
	if jobRecord == nil {
		if !exists {
			return result, nil
		}
		if err := mgr.client.Delete(ctx, job, &client.DeleteOptions{}); err != nil {
			if !k8serrors.IsNotFound(err) {
				return result, bizerr.Internal.K8sServiceError.Wrap(err, "delete job from Kubernetes failed")
			}
			return result, nil
		}
		result.Transitioned = true
		return result, nil
	}

	// 3. Claim the DB transition inside a transaction, then delete Kubernetes.
	// The conditional update ensures only one concurrent request can win.
	if err := mgr.claimJobTransition(ctx, jobName, job, exists, &result); err != nil {
		if errors.Is(err, errJobEndedAfterClaim) {
			result.JobEnded = true
			return result, nil
		}
		return jobStopResult{}, err
	}
	return result, nil
}

func (mgr *GpuAnalysisMgr) claimJobTransition(
	ctx context.Context,
	jobName string,
	job *batch.Job,
	exists bool,
	result *jobStopResult,
) error {
	return query.Q.TransactionWithContext(ctx, func(tx *query.Query) error {
		terminalStatuses := make([]string, 0, len(utils.TerminalJobPhases())+1)
		for _, phase := range utils.TerminalJobPhases() {
			terminalStatuses = append(terminalStatuses, string(phase))
		}
		terminalStatuses = append(terminalStatuses, string(model.Deleted))
		update, updateErr := tx.Job.WithContext(ctx).
			Where(tx.Job.JobName.Eq(jobName), tx.Job.Status.NotIn(terminalStatuses...)).
			Updates(&model.Job{
				Status:             model.Deleted,
				CompletedTimestamp: time.Now(),
			})
		if updateErr != nil {
			return bizerr.Internal.DatabaseError.Wrap(updateErr, "update stopped job status failed")
		}
		if update.RowsAffected == 0 {
			current, err := tx.Job.WithContext(ctx).Where(tx.Job.JobName.Eq(jobName)).First()
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return bizerr.Internal.DatabaseError.Wrap(err, "reload stopped job state failed")
			}
			if current != nil {
				result.JobRecord = current
				result.JobEnded = utils.IsJobPhaseTerminal(current.Status)
				// DB already recorded the stop, but an older/partial request may
				// still have left the Kubernetes object behind. Clean it up without
				// reporting another transition or sending another notification.
				if current.Status == model.Deleted && exists {
					if err := mgr.client.Delete(ctx, job, &client.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
						return bizerr.Internal.K8sServiceError.Wrap(err, "clean up stopped job from Kubernetes failed")
					}
				}
			}
			return nil
		}
		if err := mgr.deleteClaimedKubernetesJob(ctx, jobName, job, exists); err != nil {
			return err
		}
		result.Transitioned = true
		return nil
	})
}

func (mgr *GpuAnalysisMgr) deleteClaimedKubernetesJob(
	ctx context.Context,
	jobName string,
	job *batch.Job,
	exists bool,
) error {
	if !exists {
		return nil
	}
	// Re-read the Kubernetes phase after claiming the DB row. The job may have
	// naturally completed between the pre-check and the claim; in that case the
	// caller rolls back the claim and preserves the terminal state.
	latest := &batch.Job{}
	if err := mgr.client.Get(ctx, client.ObjectKey{Name: jobName, Namespace: job.Namespace}, latest); err != nil {
		if !k8serrors.IsNotFound(err) {
			return bizerr.Internal.K8sServiceError.Wrap(err, "recheck job from Kubernetes failed")
		}
	} else {
		if utils.IsJobPhaseTerminal(latest.Status.State.Phase) {
			return errJobEndedAfterClaim
		}
		job = latest
	}
	if err := mgr.client.Delete(ctx, job, &client.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return bizerr.Internal.K8sServiceError.Wrap(err, "delete job from Kubernetes failed")
	}
	return nil
}
