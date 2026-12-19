package handler

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/raids-lab/crater/internal/service/inference"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/constants"
	"github.com/raids-lab/crater/pkg/cronjob"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	Registers = append(Registers, NewSystemConfigMgr)
}

type SystemConfigMgr struct {
	name           string
	service        *service.ConfigService
	billingService *service.BillingService
	cronjobManager *cronjob.CronJobManager
	kubeClient     kubernetes.Interface
	client         client.Client
}

func NewSystemConfigMgr(conf *RegisterConfig) Manager {
	return &SystemConfigMgr{
		name:           "system-config",
		service:        conf.ConfigService,
		billingService: conf.BillingService,
		cronjobManager: conf.CronJobManager,
		kubeClient:     conf.KubeClient,
		client:         conf.Client,
	}
}

func (mgr *SystemConfigMgr) GetName() string                   { return mgr.name }
func (mgr *SystemConfigMgr) RegisterPublic(_ *gin.RouterGroup) {}
func (mgr *SystemConfigMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("/user-fields", mgr.GetUserFields)
	g.GET("/billing", mgr.GetBillingStatus)
	g.GET("/model-download-limit", mgr.GetModelDownloadLimitConfig)
}

func (mgr *SystemConfigMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("/user-fields", mgr.GetUserFields)
	// 路由组: /v1/admin/system-config
	g.GET("/agent-execution", mgr.GetAgentExecutionPolicy)
	g.PUT("/agent-execution", mgr.UpdateAgentExecutionPolicy)
	g.GET("/llm", mgr.GetLLMConfig)
	g.PUT("/llm", mgr.UpdateLLMConfig)
	// 新增：重置 LLM 配置
	g.DELETE("/llm", mgr.ResetLLMConfig)

	g.GET("/gpu-analysis", mgr.GetGpuAnalysisStatus)
	g.GET("/kthena-inference", mgr.GetKthenaInferenceStatus)
	g.PUT("/gpu-analysis", mgr.SetGpuAnalysisStatus)
	g.PUT("/kthena-inference", mgr.SetKthenaInferenceStatus)
	g.GET("/scheduler-extender", mgr.GetSchedulerExtenderConfig)
	g.PUT("/scheduler-extender", mgr.UpdateSchedulerExtenderConfig)
	g.GET("/model-download-limit", mgr.GetAdminModelDownloadLimitConfig)
	g.PUT("/model-download-limit", mgr.UpdateModelDownloadLimitConfig)
	g.GET("/large-file-upload-limits", mgr.GetAdminLargeFileUploadLimits)
	g.PUT("/large-file-upload-limits", mgr.UpdateAdminLargeFileUploadLimits)
	g.GET("/pod-bandwidth", mgr.GetAdminPodBandwidthConfig)
	g.PUT("/pod-bandwidth", mgr.UpdateAdminPodBandwidthConfig)
	g.GET("/user-approval", mgr.GetUserApprovalConfig)
	g.PUT("/user-approval", mgr.UpdateUserApprovalConfig)

	mgr.registerBillingAdminRoutes(g)
}

func (mgr *SystemConfigMgr) registerBillingAdminRoutes(g *gin.RouterGroup) {
	g.GET("/billing", mgr.GetBillingStatus)
	g.PUT("/billing", mgr.SetBillingStatus)
	g.POST("/billing/reconcile", mgr.TriggerBillingBaseLoop)
	g.POST("/billing/reset-all", mgr.ResetAllBillingBalances)
	g.POST("/billing/extra-balance-all", mgr.GrantAllUsersExtraBalance)
}

// --- DTOs ---

type LLMConfigResp struct {
	BaseURL   string `json:"baseUrl"`
	APIKey    string `json:"apiKey"`
	ModelName string `json:"modelName"`
}

type UpdateLLMConfigReq struct {
	BaseURL   string `json:"baseUrl"   binding:"required"`
	APIKey    string `json:"apiKey"`
	ModelName string `json:"modelName" binding:"required"`
	Validate  bool   `json:"validate"` // 是否立即校验连接
}

type GpuAnalysisStatusResp struct {
	Enabled bool `json:"enabled"`
}

type SetGpuAnalysisStatusReq struct {
	Enable bool `json:"enable"`
}

type SetKthenaInferenceStatusReq struct {
	MaxRuntimeMinutes *int64 `json:"maxRuntimeMinutes,omitempty" binding:"omitempty,min=0"`
	Enabled           *bool  `json:"enabled,omitempty"`
}

type SchedulerExtenderConfigResp struct {
	SchedulerExtenderEnabled   bool  `json:"schedulerExtenderEnabled"`
	QueueQuotaEnabled          bool  `json:"queueQuotaEnabled"`
	JobWaitingToleranceSeconds int64 `json:"jobWaitingToleranceSeconds"`
}

type UpdateSchedulerExtenderConfigReq struct {
	SchedulerExtenderEnabled   *bool  `json:"schedulerExtenderEnabled"   binding:"required"`
	QueueQuotaEnabled          *bool  `json:"queueQuotaEnabled"          binding:"required"`
	JobWaitingToleranceSeconds *int64 `json:"jobWaitingToleranceSeconds" binding:"required,gt=0"`
}

type ModelDownloadLimitConfigResp struct {
	Enabled                bool  `json:"enabled"`
	MaxConcurrent          int64 `json:"maxConcurrent"`
	WindowHours            int64 `json:"windowHours"`
	MaxSuccessfulDownloads int64 `json:"maxSuccessfulDownloads"`
	Exempt                 bool  `json:"exempt"`
}

type AdminModelDownloadLimitConfigResp struct {
	Enabled                bool   `json:"enabled"`
	MaxConcurrent          int64  `json:"maxConcurrent"`
	WindowHours            int64  `json:"windowHours"`
	MaxSuccessfulDownloads int64  `json:"maxSuccessfulDownloads"`
	WhitelistUserIDs       []uint `json:"whitelistUserIds"`
}

type UpdateModelDownloadLimitConfigReq struct {
	Enabled                *bool  `json:"enabled"                binding:"required"`
	MaxConcurrent          *int64 `json:"maxConcurrent"          binding:"required,gt=0"`
	WindowHours            *int64 `json:"windowHours"            binding:"required,gt=0"`
	MaxSuccessfulDownloads *int64 `json:"maxSuccessfulDownloads" binding:"required,gt=0"`
	WhitelistUserIDs       []uint `json:"whitelistUserIds"`
}

type PodBandwidthConfigResp struct {
	Enabled                bool   `json:"enabled"`
	ModelDownloadBandwidth string `json:"modelDownloadBandwidth"`
	JobIngressBandwidth    string `json:"jobIngressBandwidth"`
	JobEgressBandwidth     string `json:"jobEgressBandwidth"`
	CapabilityAvailable    bool   `json:"capabilityAvailable"`
	CapabilityMessage      string `json:"capabilityMessage"`
}

type UpdatePodBandwidthConfigReq struct {
	Enabled                *bool  `json:"enabled"                binding:"required"`
	ModelDownloadBandwidth string `json:"modelDownloadBandwidth" binding:"required"`
	JobIngressBandwidth    string `json:"jobIngressBandwidth"    binding:"required"`
	JobEgressBandwidth     string `json:"jobEgressBandwidth"     binding:"required"`
}

type BillingStatusResp struct {
	FeatureEnabled                    bool    `json:"featureEnabled"`
	Active                            bool    `json:"active"`
	RunningSettlementEnabled          bool    `json:"runningSettlementEnabled"`
	RunningSettlementIntervalMinutes  int     `json:"runningSettlementIntervalMinutes"`
	JobFreeMinutes                    int     `json:"jobFreeMinutes"`
	DefaultIssueAmount                float64 `json:"defaultIssueAmount"`
	DefaultIssuePeriodMinutes         int     `json:"defaultIssuePeriodMinutes"`
	AccountIssueAmountOverrideEnabled bool    `json:"accountIssueAmountOverrideEnabled"`
	AccountIssuePeriodOverrideEnabled bool    `json:"accountIssuePeriodOverrideEnabled"`
	BaseLoopCronStatus                string  `json:"baseLoopCronStatus"`
	BaseLoopCronEnabled               bool    `json:"baseLoopCronEnabled"`
}

type SetBillingStatusReq struct {
	FeatureEnabled                    *bool                       `json:"featureEnabled"`
	Active                            *bool                       `json:"active"`
	RunningSettlementEnabled          *bool                       `json:"runningSettlementEnabled"`
	RunningSettlementIntervalMinutes  *int                        `json:"runningSettlementIntervalMinutes"`
	JobFreeMinutes                    *int                        `json:"jobFreeMinutes"`
	DefaultIssueAmount                *service.BillingAmountInput `json:"defaultIssueAmount"`
	DefaultIssuePeriodMinutes         *int                        `json:"defaultIssuePeriodMinutes"`
	AccountIssueAmountOverrideEnabled *bool                       `json:"accountIssueAmountOverrideEnabled"`
	AccountIssuePeriodOverrideEnabled *bool                       `json:"accountIssuePeriodOverrideEnabled"`
}

type ResetAllBillingBalancesResp struct {
	AccountsAffected     int       `json:"accountsAffected"`
	UserAccountsAffected int       `json:"userAccountsAffected"`
	IssuedAt             time.Time `json:"issuedAt"`
}

type GrantAllUsersExtraBalanceReq struct {
	Delta  service.BillingAmountInput `json:"delta"  binding:"required"`
	Reason string                     `json:"reason"`
}

type GrantAllUsersExtraBalanceResp struct {
	UsersAffected int       `json:"usersAffected"`
	Delta         float64   `json:"delta"`
	Reason        string    `json:"reason"`
	IssuedAt      time.Time `json:"issuedAt"`
}

// --- Handlers ---

// GetLLMConfig godoc
// @Summary		获取 LLM 配置信息
// @Description	获取当前系统配置的 LLM BaseURL, ModelName。出于安全考虑，API Key 可能会被脱敏显示。
// @Tags			SystemConfig
// @Produce		json
// @Security		Bearer
// @Success		200		{object}	resputil.Response[LLMConfigResp] "配置信息"
// @Failure		500		{object}	resputil.Response[any] "服务器错误"
// @Router			/v1/admin/system-config/llm [get]
func (mgr *SystemConfigMgr) GetLLMConfig(c *gin.Context) {
	// service 返回的是解密后的明文配置（方便内部使用）
	cfg, err := mgr.service.GetLLMConfig(c.Request.Context())
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}

	// 响应给前端时，将 Key 替换为固定掩码
	// 只要 Key 不为空，就显示 "********"
	displayKey := ""
	if cfg.APIKey != "" {
		displayKey = service.MaskedAPIKeyPlaceholder // 使用常量 "********"
	}

	resputil.Success(c, LLMConfigResp{
		BaseURL:   cfg.BaseURL,
		APIKey:    displayKey, // 前端拿到的是 "********"
		ModelName: cfg.ModelName,
	})
}

// UpdateLLMConfig godoc
// @Summary		更新 LLM 配置
// @Description	更新 LLM 的连接信息。如果 validate 为 true，会尝试连接 /check 接口，失败则不保存。
// @Tags			SystemConfig
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			data	body		UpdateLLMConfigReq		true	"配置信息"
// @Success		200		{object}	resputil.Response[string] "更新成功"
// @Failure		400		{object}	resputil.Response[any] "参数错误或校验失败"
// @Router			/v1/admin/system-config/llm [put]
func (mgr *SystemConfigMgr) UpdateLLMConfig(c *gin.Context) {
	var req UpdateLLMConfigReq
	if err := c.ShouldBindJSON(&req); err != nil {
		recordLLMConfigOperation(c, constants.OpTypeUpdateLLMConfig, llmConfigScopePlatform, false, false)
		resputil.BadRequestError(c, err.Error())
		return
	}

	serviceCfg := &service.LLMConfig{
		BaseURL:   req.BaseURL,
		APIKey:    req.APIKey, // 这里可能是 "********" 也可能是 "sk-newkey..."
		ModelName: req.ModelName,
	}

	// Service 内部会判断：如果 Key == "********" 则不更新 DB 中的 Key
	err := mgr.service.UpdateLLMConfig(c.Request.Context(), serviceCfg, req.Validate)
	recordLLMConfigOperation(c, constants.OpTypeUpdateLLMConfig, llmConfigScopePlatform,
		hasSubmittedLLMKey(req.APIKey, service.MaskedAPIKeyPlaceholder), err == nil)
	if err != nil {
		if strings.Contains(err.Error(), "validation failed") {
			resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("LLM connection check failed. Please verify your settings."))
			return
		}
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}

	resputil.Success(c, "LLM configuration updated successfully")
}

// ResetLLMConfig godoc
// @Summary		重置 LLM 配置
// @Description	清空 LLM 配置（BaseURL, Key, Model）并强制关闭 GPU 分析功能
// @Tags			SystemConfig
// @Produce		json
// @Security		Bearer
// @Success		200		{object}	resputil.Response[string] "重置成功"
// @Failure		500		{object}	resputil.Response[any] "服务器错误"
// @Router			/v1/admin/system-config/llm [delete]
func (mgr *SystemConfigMgr) ResetLLMConfig(c *gin.Context) {
	err := mgr.service.ResetLLMConfig(c.Request.Context())
	recordLLMConfigOperation(c, constants.OpTypeResetLLMConfig, llmConfigScopePlatform, false, err == nil)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}
	resputil.Success(c, "LLM configuration reset successfully")
}

// GetGpuAnalysisStatus godoc
// @Summary		获取 GPU 分析功能开关状态
// @Description	查询当前系统是否开启了自动 GPU 资源滥用检测
// @Tags			SystemConfig
// @Produce		json
// @Security		Bearer
// @Success		200		{object}	resputil.Response[GpuAnalysisStatusResp] "开关状态"
// @Router			/v1/admin/system-config/gpu-analysis [get]
func (mgr *SystemConfigMgr) GetGpuAnalysisStatus(c *gin.Context) {
	enabled := mgr.service.IsGpuAnalysisEnabled(c.Request.Context())
	resputil.Success(c, GpuAnalysisStatusResp{Enabled: enabled})
}

// SetGpuAnalysisStatus godoc
// @Summary		设置 GPU 分析功能开关
// @Description	开启或关闭 GPU 检测。注意：尝试开启时，系统会强制检查 LLM 连接，如果连接不通，将无法开启。
// @Tags			SystemConfig
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			data	body		SetGpuAnalysisStatusReq		true	"开关设置"
// @Success		200		{object}	resputil.Response[string] "设置成功"
// @Failure		400		{object}	resputil.Response[any] "LLM连接检查失败，无法开启"
// @Router			/v1/admin/system-config/gpu-analysis [put]
func (mgr *SystemConfigMgr) SetGpuAnalysisStatus(c *gin.Context) {
	var req SetGpuAnalysisStatusReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	err := mgr.service.SetGpuAnalysisEnabled(c, req.Enable)
	if err != nil {
		// 返回特定错误码供前端翻译
		resputil.Success(c, "ERR_LLM_CONNECTION_FAILED")
		return
	}

	action := "disabled"
	if req.Enable {
		action = "enabled"
	}
	resputil.Success(c, "GPU analysis "+action)
}

// GetKthenaInferenceStatus godoc
// @Summary		获取模型部署功能开关状态
// @Description	查询全局新建开关以及适用于新部署的最长运行时长。
// @Tags			SystemConfig
// @Produce		json
// @Security		Bearer
// @Success		200	{object}	resputil.Response[service.KthenaInferencePolicy]	"开关状态"
// @Router			/v1/admin/system-config/kthena-inference [get]
func (mgr *SystemConfigMgr) GetKthenaInferenceStatus(c *gin.Context) {
	policy, err := mgr.service.GetKthenaInferencePolicy(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, "read model deployment policy failed"))
		return
	}
	resputil.Success(c, policy)
}

// SetKthenaInferenceStatus godoc
// @Summary		设置模型部署功能开关
// @Description	Update the creation switch, the maximum runtime for future deployments, or both. Existing deployments remain accessible.
// @Tags			SystemConfig
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			data	body		SetKthenaInferenceStatusReq	true	"模型部署策略"
// @Success		200		{object}	resputil.Response[string]	"设置成功"
// @Failure		400		{object}	resputil.Response[any]	"请求参数错误"
// @Router			/v1/admin/system-config/kthena-inference [put]
func (mgr *SystemConfigMgr) SetKthenaInferenceStatus(c *gin.Context) {
	var req SetKthenaInferenceStatusReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid Kthena inference feature config"))
		return
	}
	if req.Enabled == nil && req.MaxRuntimeMinutes == nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("provide a creation switch or a maximum runtime"))
		return
	}
	ctx := c.Request.Context()
	if req.MaxRuntimeMinutes != nil && *req.MaxRuntimeMinutes > service.MaxServingRuntimeMinutes {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("maximum runtime is out of range"))
		return
	}
	if req.Enabled != nil && *req.Enabled {
		if err := inference.CheckAPIs(ctx, mgr.client, mgr.kubeClient, config.GetConfig().Namespaces.Job); err != nil {
			resputil.HandleError(c, err)
			return
		}
	}
	if err := mgr.service.SetKthenaInferencePolicy(ctx, req.Enabled, req.MaxRuntimeMinutes); err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "update Kthena inference feature config failed"))
		return
	}

	if req.Enabled == nil {
		resputil.Success(c, "Maximum model deployment runtime updated")
		return
	}
	if *req.Enabled {
		resputil.Success(c, "Kthena inference feature enabled")
		return
	}
	resputil.Success(c, "Kthena inference feature disabled")
}

// GetSchedulerExtenderConfig godoc
// @Summary		获取调度插件配置
// @Description	获取当前 extender 调度插件开关、队内资源配额开关和普通作业等待忍耐时间
// @Tags			SystemConfig
// @Produce		json
// @Security		Bearer
// @Success		200		{object}	resputil.Response[SchedulerExtenderConfigResp] "配置"
// @Failure		500		{object}	resputil.Response[any] "服务器错误"
// @Router			/v1/admin/system-config/scheduler-extender [get]
func (mgr *SystemConfigMgr) GetSchedulerExtenderConfig(c *gin.Context) {
	cfg, err := mgr.service.GetSchedulerExtenderConfig(c.Request.Context())
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}

	resputil.Success(c, SchedulerExtenderConfigResp{
		SchedulerExtenderEnabled:   cfg.SchedulerExtenderEnabled,
		QueueQuotaEnabled:          cfg.QueueQuotaEnabled,
		JobWaitingToleranceSeconds: cfg.JobWaitingToleranceSeconds,
	})
}

// UpdateSchedulerExtenderConfig godoc
// @Summary		更新调度插件配置
// @Description	更新 extender 调度插件开关、队内资源配额开关和普通作业等待忍耐时间
// @Tags			SystemConfig
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			data	body		UpdateSchedulerExtenderConfigReq	true	"配置"
// @Success		200		{object}	resputil.Response[string] "更新成功"
// @Failure		400		{object}	resputil.Response[any] "参数错误"
// @Failure		500		{object}	resputil.Response[any] "服务器错误"
// @Router			/v1/admin/system-config/scheduler-extender [put]
func (mgr *SystemConfigMgr) UpdateSchedulerExtenderConfig(c *gin.Context) {
	var req UpdateSchedulerExtenderConfigReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	cfg := &service.UpdateSchedulerExtenderConfigReq{
		SchedulerExtenderEnabled:   req.SchedulerExtenderEnabled,
		QueueQuotaEnabled:          req.QueueQuotaEnabled,
		JobWaitingToleranceSeconds: req.JobWaitingToleranceSeconds,
	}
	if err := mgr.service.UpdateSchedulerExtenderConfig(c.Request.Context(), cfg); err != nil {
		if strings.Contains(err.Error(), "must be greater than 0") {
			resputil.BadRequestError(c, err.Error())
			return
		}
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}
	resputil.Success(c, "Scheduler extender configuration updated successfully")
}

// GetModelDownloadLimitConfig godoc
//
//	@Summary		获取模型与数据集下载额度
//	@Description	获取当前用户的并发任务上限、滚动窗口成功下载上限和白名单豁免状态
//	@Tags			SystemConfig
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[ModelDownloadLimitConfigResp]
//	@Router			/v1/system-config/model-download-limit [get]
func (mgr *SystemConfigMgr) GetModelDownloadLimitConfig(c *gin.Context) {
	cfg, err := mgr.service.GetModelDownloadLimitConfig(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "get model download limit config failed"))
		return
	}
	resputil.Success(c, ModelDownloadLimitConfigResp{
		Enabled: cfg.Enabled, MaxConcurrent: cfg.MaxConcurrent,
		WindowHours: cfg.WindowHours, MaxSuccessfulDownloads: cfg.MaxSuccessfulDownloads,
		Exempt: slices.Contains(cfg.WhitelistUserIDs, util.GetToken(c).UserID),
	})
}

// GetAdminModelDownloadLimitConfig godoc
//
//	@Summary		管理员获取模型与数据集下载额度
//	@Description	获取下载额度和白名单用户 ID
//	@Tags			SystemConfig
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[AdminModelDownloadLimitConfigResp]
//	@Router			/v1/admin/system-config/model-download-limit [get]
func (mgr *SystemConfigMgr) GetAdminModelDownloadLimitConfig(c *gin.Context) {
	cfg, err := mgr.service.GetModelDownloadLimitConfig(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "get model download limit config failed"))
		return
	}
	resputil.Success(c, AdminModelDownloadLimitConfigResp{
		Enabled: cfg.Enabled, MaxConcurrent: cfg.MaxConcurrent,
		WindowHours: cfg.WindowHours, MaxSuccessfulDownloads: cfg.MaxSuccessfulDownloads,
		WhitelistUserIDs: cfg.WhitelistUserIDs,
	})
}

// UpdateModelDownloadLimitConfig godoc
//
//	@Summary		更新模型与数据集下载额度
//	@Description	配置所有用户的并发任务上限、滚动窗口成功下载上限和豁免白名单
//	@Tags			SystemConfig
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			data	body		UpdateModelDownloadLimitConfigReq	true	"下载额度配置"
//	@Success		200		{object}	resputil.Response[string]
//	@Router			/v1/admin/system-config/model-download-limit [put]
func (mgr *SystemConfigMgr) UpdateModelDownloadLimitConfig(c *gin.Context) {
	var req UpdateModelDownloadLimitConfigReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid model download limit config"))
		return
	}
	if err := mgr.service.UpdateModelDownloadLimitConfig(c.Request.Context(), service.ModelDownloadLimitConfig{
		Enabled: *req.Enabled, MaxConcurrent: *req.MaxConcurrent,
		WindowHours: *req.WindowHours, MaxSuccessfulDownloads: *req.MaxSuccessfulDownloads,
		WhitelistUserIDs: req.WhitelistUserIDs,
	}); err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "update model download limit config failed"))
		return
	}
	resputil.Success(c, "Model download limit configuration updated")
}

// GetAdminPodBandwidthConfig godoc
//
//	@Summary		管理员获取 Pod 带宽限制配置
//	@Description	获取当前配置，并按受支持的 kube-flannel 资源与 installer 契约检查 bandwidth 能力
//	@Tags			SystemConfig
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[PodBandwidthConfigResp]
//	@Router			/v1/admin/system-config/pod-bandwidth [get]
func (mgr *SystemConfigMgr) GetAdminPodBandwidthConfig(c *gin.Context) {
	cfg, err := mgr.service.GetPodBandwidthConfig(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "get pod bandwidth config failed"))
		return
	}
	capabilityErr := service.CheckFlannelBandwidthCNISupport(c.Request.Context(), mgr.kubeClient)
	capabilityMessage := ""
	if capabilityErr != nil {
		var capabilityBizError *bizerr.BizError
		if errors.As(capabilityErr, &capabilityBizError) {
			capabilityMessage = capabilityBizError.Message
		} else {
			capabilityMessage = capabilityErr.Error()
		}
	}
	resputil.Success(c, PodBandwidthConfigResp{
		Enabled:                cfg.Enabled,
		ModelDownloadBandwidth: cfg.ModelDownloadBandwidth,
		JobIngressBandwidth:    cfg.JobIngressBandwidth,
		JobEgressBandwidth:     cfg.JobEgressBandwidth,
		CapabilityAvailable:    capabilityErr == nil, CapabilityMessage: capabilityMessage,
	})
}

// UpdateAdminPodBandwidthConfig godoc
//
//	@Summary		更新 Pod 带宽限制配置
//	@Description	分别配置模型下载、Volcano 作业入站和出站带宽；Normal 与 Backfill 作业均覆盖，对 Pod 实际创建时生效
//	@Tags			SystemConfig
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			data	body		UpdatePodBandwidthConfigReq	true	"Pod 带宽限制配置"
//	@Success		200		{object}	resputil.Response[string]
//	@Router			/v1/admin/system-config/pod-bandwidth [put]
func (mgr *SystemConfigMgr) UpdateAdminPodBandwidthConfig(c *gin.Context) {
	var req UpdatePodBandwidthConfigReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid pod bandwidth config"))
		return
	}
	if *req.Enabled {
		if err := service.CheckFlannelBandwidthCNISupport(c.Request.Context(), mgr.kubeClient); err != nil {
			resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.Wrap(
				err, "cannot enable pod bandwidth limiting because the cluster CNI capability is unavailable",
			))
			return
		}
	}
	if err := mgr.service.UpdatePodBandwidthConfig(c.Request.Context(), service.PodBandwidthConfig{
		Enabled:                *req.Enabled,
		ModelDownloadBandwidth: req.ModelDownloadBandwidth,
		JobIngressBandwidth:    req.JobIngressBandwidth,
		JobEgressBandwidth:     req.JobEgressBandwidth,
	}); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "Pod bandwidth configuration updated")
}

func (mgr *SystemConfigMgr) GetBillingStatus(c *gin.Context) {
	if mgr.billingService == nil {
		resputil.Error(c, "billing service is not initialized", resputil.ServiceError)
		return
	}
	status := mgr.billingService.GetStatus(c.Request.Context())
	if !status.FeatureEnabled {
		resputil.Success(c, BillingStatusResp{
			FeatureEnabled:      false,
			BaseLoopCronStatus:  status.BaseLoopCronStatus,
			BaseLoopCronEnabled: status.BaseLoopCronEnabled,
		})
		return
	}
	resputil.Success(c, BillingStatusResp{
		FeatureEnabled:                    status.FeatureEnabled,
		Active:                            status.Active,
		RunningSettlementEnabled:          status.RunningSettlementEnabled,
		RunningSettlementIntervalMinutes:  status.RunningSettlementIntervalMinutes,
		JobFreeMinutes:                    status.JobFreeMinutes,
		DefaultIssueAmount:                status.DefaultIssueAmount,
		DefaultIssuePeriodMinutes:         status.DefaultIssuePeriodMinutes,
		AccountIssueAmountOverrideEnabled: status.AccountIssueAmountOverrideEnabled,
		AccountIssuePeriodOverrideEnabled: status.AccountIssuePeriodOverrideEnabled,
		BaseLoopCronStatus:                status.BaseLoopCronStatus,
		BaseLoopCronEnabled:               status.BaseLoopCronEnabled,
	})
}

func (mgr *SystemConfigMgr) SetBillingStatus(c *gin.Context) {
	if mgr.billingService == nil {
		resputil.Error(c, "billing service is not initialized", resputil.ServiceError)
		return
	}
	var req SetBillingStatusReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	var defaultIssueAmount *int64
	if req.DefaultIssueAmount != nil {
		v := req.DefaultIssueAmount.MicroPoints()
		defaultIssueAmount = &v
	}
	if err := mgr.billingService.UpdateStatus(c.Request.Context(), service.BillingUpdate{
		FeatureEnabled:                    req.FeatureEnabled,
		Active:                            req.Active,
		RunningSettlementEnabled:          req.RunningSettlementEnabled,
		RunningSettlementIntervalMinutes:  req.RunningSettlementIntervalMinutes,
		JobFreeMinutes:                    req.JobFreeMinutes,
		DefaultIssueAmount:                defaultIssueAmount,
		DefaultIssuePeriodMinutes:         req.DefaultIssuePeriodMinutes,
		AccountIssueAmountOverrideEnabled: req.AccountIssueAmountOverrideEnabled,
		AccountIssuePeriodOverrideEnabled: req.AccountIssuePeriodOverrideEnabled,
	}); err != nil {
		resputil.Error(c, err.Error(), resputil.BusinessLogicError)
		return
	}
	resputil.Success(c, "Billing configuration updated")
}

func (mgr *SystemConfigMgr) TriggerBillingBaseLoop(c *gin.Context) {
	if mgr.billingService == nil {
		resputil.Error(c, "billing service is not initialized", resputil.ServiceError)
		return
	}
	result, err := mgr.billingService.RunBaseLoopOnce(c.Request.Context())
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}
	resputil.Success(c, result)
}

func (mgr *SystemConfigMgr) ResetAllBillingBalances(c *gin.Context) {
	if mgr.billingService == nil {
		resputil.Error(c, "billing service is not initialized", resputil.ServiceError)
		return
	}
	if !mgr.billingService.IsFeatureEnabled(c.Request.Context()) {
		resputil.Error(c, "billing feature is disabled", resputil.BusinessLogicError)
		return
	}
	result, err := mgr.billingService.ResetAllPeriodFreeBalances(c.Request.Context())
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}
	resputil.Success(c, ResetAllBillingBalancesResp{
		AccountsAffected:     result.AccountsAffected,
		UserAccountsAffected: result.UserAccountsAffected,
		IssuedAt:             result.IssuedAt,
	})
}

func (mgr *SystemConfigMgr) GrantAllUsersExtraBalance(c *gin.Context) {
	var req GrantAllUsersExtraBalanceReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	delta := req.Delta.MicroPoints()
	if delta <= 0 {
		resputil.BadRequestError(c, "delta must be > 0")
		return
	}

	issuedAt := time.Now()
	usersAffected := 0
	err := query.GetDB().WithContext(c).Transaction(func(tx *gorm.DB) error {
		txQuery := query.Use(tx)
		u := txQuery.User
		users, err := u.WithContext(c).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(u.DeletedAt.IsNull()).
			Find()
		if err != nil {
			return err
		}

		for i := range users {
			user := users[i]
			after := user.ExtraBalance + delta
			if _, err := u.WithContext(c).
				Where(u.ID.Eq(user.ID), u.DeletedAt.IsNull()).
				Update(u.ExtraBalance, after); err != nil {
				return err
			}
			usersAffected++
		}
		return nil
	})
	if err != nil {
		resputil.Error(c, fmt.Sprintf("grant extra balance to all users failed: %v", err), resputil.NotSpecified)
		return
	}

	klog.Infof(
		"grant extra balance to all users success, usersAffected=%d delta=%d reason=%s",
		usersAffected,
		delta,
		req.Reason,
	)

	resputil.Success(c, GrantAllUsersExtraBalanceResp{
		UsersAffected: usersAffected,
		Delta:         service.ToDisplayPoints(delta),
		Reason:        req.Reason,
		IssuedAt:      issuedAt,
	})
}
