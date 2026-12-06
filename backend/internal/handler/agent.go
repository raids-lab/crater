package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"k8s.io/klog/v2"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	tensorboardservice "github.com/raids-lab/crater/internal/service/tensorboard"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
	"github.com/raids-lab/crater/pkg/cronjob"
	"github.com/raids-lab/crater/pkg/extender"
	"github.com/raids-lab/crater/pkg/monitor"
)

const (
	agentChatBodyLimit         = 2 << 20
	agentTitleMessageLimit     = 8 << 10
	agentUpstreamErrorLimit    = 8 << 10
	agentStreamBufferSize      = 32 << 10
	agentRuntimeRequestTimeout = 5 * time.Minute
	llmRequestTimeout          = 5 * time.Minute
	agentIdentityHeader        = "X-Crater-Agent-Identity"
	agentInternalTokenHeader   = "X-Crater-Agent-Internal-Token" // #nosec G101 -- header name only.
)

//nolint:gochecknoinits // Managers register through the repository's standard init mechanism.
func init() {
	Registers = append(Registers, NewAgentMgr)
}

type AgentMgr struct {
	name              string
	service           *service.AgentConfigService
	executionPolicy   *service.ConfigService
	conversations     *service.AgentConversationService
	runtimeURL        string
	internalToken     string
	contextSigningKey string
	available         bool
	llmRateMu         sync.Mutex
	llmRateByUser     map[uint]*agentLLMRateState
	diagnostics       *service.AgentJobDiagnosticService
	platformRead      *service.AgentPlatformReadService
	agentMonitor      monitor.PrometheusInterface
	agentKubeClient   kubernetes.Interface
	agentKubeConfig   *rest.Config
	admissionReader   ctrlclient.Reader
	queueDB           *gorm.DB
	queueWarnings     *extender.QueueWarnings
	queueQuota        *service.QueueQuotaService
	billing           *service.BillingService
	userBans          *service.UserBanService
	statistics        *service.StatisticsService
	tensorboards      *tensorboardservice.TensorboardService
	cronJobs          *cronjob.CronJobManager
}

func NewAgentMgr(conf *RegisterConfig) Manager {
	runtimeURL := strings.TrimSpace(os.Getenv("CRATER_AGENT_URL"))
	internalToken := strings.TrimSpace(os.Getenv(service.AgentInternalTokenEnv))
	contextSigningKey := strings.TrimSpace(os.Getenv(service.AgentContextSigningKeyEnv))
	_, runtimeErr := buildAgentRuntimeURL(runtimeURL, "/healthz")
	var tensorboards *tensorboardservice.TensorboardService
	if conf.Client != nil && conf.ServiceManager != nil {
		tensorboards = tensorboardservice.NewTensorboardService(conf.Client, conf.ServiceManager)
	}
	db := query.GetDB()
	return &AgentMgr{
		name:              "agent",
		service:           conf.AgentConfigService,
		executionPolicy:   conf.ConfigService,
		conversations:     conf.AgentConversationService,
		runtimeURL:        runtimeURL,
		internalToken:     internalToken,
		contextSigningKey: contextSigningKey,
		available: runtimeErr == nil && len(internalToken) >= 32 && len(contextSigningKey) >= 32 &&
			internalToken != contextSigningKey,
		llmRateByUser:   make(map[uint]*agentLLMRateState),
		diagnostics:     service.NewAgentJobDiagnosticService(db, conf.KubeClient),
		platformRead:    service.NewAgentPlatformReadService(db, conf.KubeClient),
		agentMonitor:    conf.PrometheusClient,
		agentKubeClient: conf.KubeClient,
		agentKubeConfig: conf.KubeConfig,
		admissionReader: conf.Client,
		queueDB:         db,
		queueWarnings:   conf.QueueWarnings,
		queueQuota:      conf.QueueQuotaService,
		billing:         conf.BillingService,
		userBans:        conf.UserBanService,
		statistics:      conf.StatisticsService,
		tensorboards:    tensorboards,
		cronJobs:        conf.CronJobManager,
	}
}

func (mgr *AgentMgr) GetName() string { return mgr.name }

func (mgr *AgentMgr) RegisterPublic(g *gin.RouterGroup) {
	g.POST("/llm/chat/completions", mgr.ProxyLLMChatCompletion)
	g.POST("/runs/:id/complete", mgr.CompleteAgentRun)
	g.GET("/jobs/:name/diagnostic", mgr.GetAgentJobDiagnostic)
	g.GET("/job-diagnostics", mgr.GetAgentJobDiagnostics)
	g.GET("/jobs/:name/scheduling-diagnosis", mgr.GetAgentJobSchedulingDiagnosis)
	g.GET("/jobs", mgr.ListAgentJobs)
	g.GET("/nodes", mgr.ListAgentNodes)
	g.GET("/nodes/:name/capacity", mgr.GetAgentNodeCapacity)
	g.GET("/capacity", mgr.GetAgentClusterCapacity)
	mgr.registerCoreTools(g)
	mgr.registerJobReadTools(g)
	mgr.registerAssetTools(g)
	mgr.registerAccountTools(g)
	mgr.registerStorageFileTools(g)
	mgr.registerApprovalTools(g)
	mgr.registerTensorboardTools(g)
}

func (mgr *AgentMgr) RegisterProtected(g *gin.RouterGroup) {
	mgr.registerAgentConfigRoutes(g)
	mgr.registerAgentConversationRoutes(g)
}

func (mgr *AgentMgr) registerAgentConfigRoutes(g *gin.RouterGroup) {
	g.GET("/availability", mgr.UserGetAgentAvailability)
	g.POST("/capabilities", mgr.UserGetAgentCapabilities)
	g.GET("/llm-config", mgr.UserGetPersonalLLMConfig)
	g.PUT("/llm-config", mgr.UserUpdatePersonalLLMConfig)
	g.DELETE("/llm-config", mgr.UserDeletePersonalLLMConfig)
	g.POST("/llm-config/test", mgr.UserTestPersonalLLMConfig)
}

func (mgr *AgentMgr) registerAgentConversationRoutes(g *gin.RouterGroup) {
	g.POST("/chat", mgr.UserChat)
	g.POST("/title", mgr.UserGenerateTitle)
	mgr.registerConversationRoutes(g)
}

func (mgr *AgentMgr) registerConversationRoutes(g *gin.RouterGroup) {
	g.GET("/conversations", mgr.UserListAgentConversations)
	g.GET("/conversations/:id/messages", mgr.UserGetAgentConversationMessages)
	g.POST("/conversations/:id/cancel", mgr.UserCancelAgentConversationRun)
	g.POST("/conversations/:id/tool-output", mgr.UserSaveAgentToolOutput)
	g.PUT("/conversations/:id", mgr.UserRenameAgentConversation)
	g.DELETE("/conversations/:id", mgr.UserDeleteAgentConversation)
}

// UserGetAgentAvailability reports whether the optional Agent runtime is configured.
func (mgr *AgentMgr) UserGetAgentAvailability(c *gin.Context) {
	resputil.Success(c, gin.H{"enabled": mgr.available})
}

func (mgr *AgentMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("/subjects", mgr.AdminListAgentSubjects)
	g.GET("/conversations", mgr.AdminListAgentConversations)
	g.GET("/conversations/:id/messages", mgr.AdminGetAgentConversationMessages)
}

func resolveAgentIdentity(c *gin.Context) (service.AgentIdentity, error) {
	rawIdentity := strings.TrimSpace(c.GetHeader(agentIdentityHeader))
	if rawIdentity == "" {
		rawIdentity = string(service.AgentIdentityUser)
	}
	identity, err := service.ParseAgentIdentity(rawIdentity)
	if err != nil {
		return "", err
	}
	if identity == service.AgentIdentityAdmin && util.GetToken(c).RolePlatform != model.RoleAdmin {
		return "", bizerr.Forbidden.PermissionDenied.New("administrator Agent identity is not permitted")
	}
	return identity, nil
}

type personalLLMConfigResp struct {
	BaseURL            string                  `json:"baseUrl"`
	ModelName          string                  `json:"modelName"`
	APIKey             string                  `json:"apiKey"`
	PersonalConfigured bool                    `json:"personalConfigured"`
	PlatformConfigured bool                    `json:"platformConfigured"`
	EffectiveSource    service.LLMConfigSource `json:"effectiveSource"`
}

type updatePersonalLLMConfigReq struct {
	BaseURL   string `json:"baseUrl" binding:"required,max=1024"`
	ModelName string `json:"modelName" binding:"required,max=256"`
	APIKey    string `json:"apiKey" binding:"required,max=8192"`
	Validate  bool   `json:"validate"`
}

// UserGetPersonalLLMConfig returns the current user's personal and effective LLM configuration status.
//
//	@Summary		Get personal LLM configuration
//	@Description	Returns the masked personal configuration and whether a platform fallback is available.
//	@Tags			Agent
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[personalLLMConfigResp]
//	@Router			/v1/agent/llm-config [get]
func (mgr *AgentMgr) UserGetPersonalLLMConfig(c *gin.Context) {
	status, err := mgr.service.GetStatus(
		c.Request.Context(), util.GetToken(c).UserID,
	)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resp := personalLLMConfigResp{
		BaseURL:            status.BaseURL,
		ModelName:          status.ModelName,
		PersonalConfigured: status.PersonalConfigured,
		PlatformConfigured: status.PlatformConfigured,
		EffectiveSource:    status.EffectiveSource,
	}
	if status.PersonalConfigured {
		resp.APIKey = service.MaskedAPIKeyPlaceholder
	}
	resputil.Success(c, resp)
}

// UserUpdatePersonalLLMConfig validates and stores the current user's personal LLM configuration.
//
//	@Summary		Update personal LLM configuration
//	@Tags			Agent
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body		updatePersonalLLMConfigReq	true	"Personal LLM configuration"
//	@Success		200		{object}	resputil.Response[string]
//	@Router			/v1/agent/llm-config [put]
func (mgr *AgentMgr) UserUpdatePersonalLLMConfig(c *gin.Context) {
	req, ok := bindPersonalLLMConfig(c)
	if !ok {
		recordLLMConfigOperation(c, constants.OpTypeUpdateLLMConfig, llmConfigScopePersonal, false, false)
		return
	}
	err := mgr.service.SavePersonalConfig(
		c.Request.Context(),
		util.GetToken(c).UserID,
		toServiceLLMConfig(req),
		req.Validate,
	)
	recordLLMConfigOperation(c, constants.OpTypeUpdateLLMConfig, llmConfigScopePersonal,
		hasSubmittedLLMKey(strings.TrimSpace(req.APIKey), service.MaskedAPIKeyPlaceholder), err == nil)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "Personal LLM configuration updated successfully")
}

// UserDeletePersonalLLMConfig removes the current user's personal LLM configuration.
//
//	@Summary		Delete personal LLM configuration
//	@Tags			Agent
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[string]
//	@Router			/v1/agent/llm-config [delete]
func (mgr *AgentMgr) UserDeletePersonalLLMConfig(c *gin.Context) {
	err := mgr.service.DeletePersonalConfig(
		c.Request.Context(), util.GetToken(c).UserID,
	)
	recordLLMConfigOperation(c, constants.OpTypeResetLLMConfig, llmConfigScopePersonal, false, err == nil)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "Personal LLM configuration deleted successfully")
}

// UserTestPersonalLLMConfig validates a personal LLM configuration without storing it.
//
//	@Summary		Test personal LLM configuration
//	@Tags			Agent
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body		updatePersonalLLMConfigReq	true	"Personal LLM configuration"
//	@Success		200		{object}	resputil.Response[string]
//	@Router			/v1/agent/llm-config/test [post]
func (mgr *AgentMgr) UserTestPersonalLLMConfig(c *gin.Context) {
	req, ok := bindPersonalLLMConfig(c)
	if !ok {
		return
	}
	if err := mgr.service.CheckPersonalConfig(
		c.Request.Context(), util.GetToken(c).UserID, toServiceLLMConfig(req),
	); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "Personal LLM connection succeeded")
}

func bindPersonalLLMConfig(c *gin.Context) (*updatePersonalLLMConfigReq, bool) {
	var req updatePersonalLLMConfigReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid personal LLM configuration"))
		return nil, false
	}
	return &req, true
}

func toServiceLLMConfig(req *updatePersonalLLMConfigReq) *service.LLMConfig {
	return &service.LLMConfig{BaseURL: req.BaseURL, ModelName: req.ModelName, APIKey: req.APIKey}
}

// UserChat starts an Agent turn and streams the response.
//
//	@Summary		Chat with Crater-Agent
//	@Description	Continuation requests require continuationToolCallId and use saved history scoped to the active account.
//	@Tags			Agent
//	@Accept			json
//	@Produce		text/event-stream
//	@Security		Bearer
//	@Param			X-Crater-Agent-Identity	header		string		false	"Agent identity scope" Enums(user,admin)
//	@Param			request				body		agentChatReq	true	"Agent chat request"
//	@Success		200					{string}	string
//	@Router			/v1/agent/chat [post]
func (mgr *AgentMgr) UserChat(c *gin.Context) {
	identity, err := resolveAgentIdentity(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	body, err := readLimitedBody(c.Request.Body, agentChatBodyLimit)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	var req agentChatReq
	if err := json.Unmarshal(body, &req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "invalid Agent chat request"))
		return
	}
	if err := service.ValidateAgentPageContext(req.PageContext, identity); err != nil {
		resputil.HandleError(c, err)
		return
	}
	policy, err := mgr.executionPolicy.GetAgentExecutionPolicy(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	userID := util.GetToken(c).UserID
	prepared, err := mgr.conversations.PrepareRun(
		c.Request.Context(), userID, identity, req.ConversationID, req.ParentMessageID, req.Mode, req.Message,
		service.AgentRunScope{AccountID: util.GetToken(c).AccountID, PageContext: req.PageContext, ToolCallID: req.ContinuationToolCallID},
	)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	effectiveModel, err := mgr.service.ResolveEffectiveConfig(c.Request.Context(), userID)
	if err != nil {
		mgr.failAgentRun(c, userID, identity, prepared.RunID, err)
		resputil.HandleError(c, err)
		return
	}
	prepared.IdentityScope = identity
	prepared.PageContext = req.PageContext
	body, err = json.Marshal(struct {
		*service.PreparedAgentRun
		ExecutionPolicy service.AgentExecutionPolicy `json:"executionPolicy"`
		ToolAccess      agentToolAccess              `json:"toolAccess"`
		ModelMetadata   service.AgentModelMetadata   `json:"modelMetadata"`
	}{prepared, policy, mgr.toolAccess(c, identity), effectiveModel.PublicMetadata()})
	if err != nil {
		mgr.failAgentRun(c, userID, identity, prepared.RunID, err)
		resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, "failed to encode Agent chat request"))
		return
	}
	resp, err := mgr.requestAgentRuntime(c, identity, body, "/chat", effectiveModel.ModelRouteBinding(mgr.contextSigningKey))
	if err != nil {
		mgr.failAgentRun(c, userID, identity, prepared.RunID, err)
		resputil.HandleError(c, err)
		return
	}
	defer resp.Body.Close()
	if err := validateAgentRuntimeResponse(resp); err != nil {
		mgr.failAgentRun(c, userID, identity, prepared.RunID, err)
		resputil.HandleError(c, err)
		return
	}
	copyStreamingResponse(c, resp)
}

func (mgr *AgentMgr) failAgentRun(c *gin.Context, userID uint, identity service.AgentIdentity, runID string, runErr error) {
	if err := mgr.conversations.FailRun(c.Request.Context(), userID, identity, runID, runErr); err != nil {
		klog.ErrorS(err, "Failed to finalize Agent run", "runID", runID, "userID", userID, "identity", identity)
	}
}

type agentChatReq struct {
	ConversationID         string                    `json:"conversationId"`
	ParentMessageID        *string                   `json:"parentMessageId"`
	Mode                   string                    `json:"mode"`
	Message                *service.AgentUIMessage   `json:"message"`
	PageContext            *service.AgentPageContext `json:"pageContext,omitempty"`
	ContinuationToolCallID string                    `json:"continuationToolCallId,omitempty"`
}

type generateAgentTitleReq struct {
	ConversationID string `json:"conversationId"`
	FirstMessage   string `json:"firstMessage"`
}

type generateAgentTitleResp struct {
	Title string `json:"title"`
}

// UserGenerateTitle creates and persists a title for an Agent conversation.
//
//	@Summary		Generate an Agent conversation title
//	@Tags			Agent
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			X-Crater-Agent-Identity	header		string				false	"Agent identity scope" Enums(user,admin)
//	@Param			request				body		generateAgentTitleReq	true	"Title generation request"
//	@Success		200					{object}	resputil.Response[generateAgentTitleResp]
//	@Router			/v1/agent/title [post]
func (mgr *AgentMgr) UserGenerateTitle(c *gin.Context) {
	identity, err := resolveAgentIdentity(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	body, err := readLimitedBody(c.Request.Body, agentTitleMessageLimit)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	var req generateAgentTitleReq
	if err := json.Unmarshal(body, &req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "invalid title request"))
		return
	}
	req.FirstMessage = strings.TrimSpace(req.FirstMessage)
	if req.FirstMessage == "" {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("firstMessage is required"))
		return
	}
	userID := util.GetToken(c).UserID
	if err := mgr.conversations.EnsureConversationOwned(
		c.Request.Context(), userID, identity, req.ConversationID,
	); err != nil {
		resputil.HandleError(c, err)
		return
	}
	body, err = json.Marshal(req)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, "failed to encode title request"))
		return
	}
	resp, err := mgr.requestAgentRuntime(c, identity, body, "/title", "")
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	defer resp.Body.Close()
	if err := validateAgentRuntimeResponse(resp); err != nil {
		resputil.HandleError(c, err)
		return
	}
	var result generateAgentTitleResp
	if err := json.NewDecoder(io.LimitReader(resp.Body, agentUpstreamErrorLimit)).Decode(&result); err != nil {
		resputil.HandleError(c, bizerr.BadGateway.BadGateway.Wrap(err, "invalid Crater-Agent title response"))
		return
	}
	result.Title = strings.TrimSpace(result.Title)
	if result.Title == "" {
		resputil.HandleError(c, bizerr.BadGateway.BadGateway.New("Crater-Agent returned an empty title"))
		return
	}
	if err := mgr.conversations.UpdateGeneratedTitle(
		c.Request.Context(), userID, identity, req.ConversationID, result.Title,
	); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, result)
}

func (mgr *AgentMgr) requestAgentRuntime(
	c *gin.Context,
	identity service.AgentIdentity,
	body []byte,
	endpoint, modelBinding string,
) (*http.Response, error) {
	token := util.GetToken(c)
	contextToken, err := service.SignAgentModelContext(token.UserID, token.AccountID, identity, mgr.contextSigningKey, modelBinding)
	if err != nil {
		return nil, err
	}
	runtimeURL, err := buildAgentRuntimeURL(mgr.runtimeURL, endpoint)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, runtimeURL, bytes.NewReader(body))
	if err != nil {
		return nil, bizerr.Internal.ServiceError.Wrap(err, "failed to build Crater-Agent request")
	}
	req.Header.Set("Authorization", "Bearer "+mgr.internalToken)
	req.Header.Set("X-Crater-Agent-Context", contextToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: agentRuntimeRequestTimeout}).Do(req)
	if err != nil {
		return nil, bizerr.BadGateway.BadGateway.Wrap(err, "Crater-Agent service is unavailable")
	}
	return resp, nil
}

func validateAgentRuntimeResponse(resp *http.Response) error {
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, agentUpstreamErrorLimit))
		return bizerr.BadGateway.BadGateway.New(sanitizeUpstreamError(message))
	}
	return nil
}

func (mgr *AgentMgr) ProxyLLMChatCompletion(c *gin.Context) {
	if !constantTimeTokenEqual(c.GetHeader(agentInternalTokenHeader), mgr.internalToken) {
		writeOpenAIError(c, http.StatusUnauthorized, "invalid Agent service token", "authentication_error")
		return
	}
	contextToken := bearerToken(c.GetHeader("Authorization"))
	claims, err := service.ParseAgentContext(contextToken, mgr.contextSigningKey)
	if err != nil {
		writeOpenAIError(c, http.StatusUnauthorized, "invalid Agent context", "authentication_error")
		return
	}
	if !mgr.acquireLLMRequest(claims.UserID) {
		writeOpenAIError(c, http.StatusTooManyRequests, "Agent model request limit exceeded", "rate_limit_error")
		return
	}
	defer mgr.releaseLLMRequest(claims.UserID)
	body, err := readLimitedBody(c.Request.Body, agentChatBodyLimit)
	if err != nil {
		writeOpenAIError(c, http.StatusRequestEntityTooLarge, "model request is too large", "invalid_request_error")
		return
	}
	cfg, err := mgr.service.ResolveEffectiveConfig(
		c.Request.Context(), claims.UserID,
	)
	if err != nil {
		writeOpenAIError(c, http.StatusServiceUnavailable, err.Error(), "configuration_error")
		return
	}
	if claims.ModelBinding != "" && !constantTimeTokenEqual(claims.ModelBinding, cfg.ModelRouteBinding(mgr.contextSigningKey)) {
		writeOpenAIError(c, http.StatusConflict, "model configuration changed during this run", "configuration_error")
		return
	}
	body, err = overrideModel(body, cfg.ModelName)
	if err != nil {
		writeOpenAIError(c, http.StatusBadRequest, "invalid model request", "invalid_request_error")
		return
	}
	req, err := http.NewRequestWithContext(
		c.Request.Context(), http.MethodPost, cfg.GetChatCompletionURL(), bytes.NewReader(body),
	)
	if err != nil {
		writeOpenAIError(c, http.StatusInternalServerError, "failed to build model request", "server_error")
		return
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	client := service.NewLLMHTTPClient(cfg.Source, llmRequestTimeout)
	resp, err := client.Do(req)
	if err != nil {
		writeOpenAIError(c, http.StatusBadGateway, "configured model endpoint is unavailable", "upstream_error")
		return
	}
	defer resp.Body.Close()
	copyStreamingResponse(c, resp)
}

func readLimitedBody(body io.ReadCloser, limit int64) ([]byte, error) {
	reader := io.LimitReader(body, limit+1)
	payload, err := io.ReadAll(reader)
	if err != nil {
		return nil, bizerr.BadRequest.InvalidRequest.Wrap(err, "failed to read request body")
	}
	if int64(len(payload)) > limit {
		return nil, bizerr.PayloadTooLarge.PayloadTooLarge.New("request body is too large")
	}
	return payload, nil
}

func buildAgentRuntimeURL(raw, endpoint string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", bizerr.ServiceError.ServiceUnavailable.New("CRATER_AGENT_URL is not configured")
	}
	parsed, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", bizerr.ServiceError.ServiceUnavailable.New("CRATER_AGENT_URL is invalid")
	}
	return parsed.String() + endpoint, nil
}

func overrideModel(body []byte, modelName string) ([]byte, error) {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	payload["model"] = modelName
	return json.Marshal(payload)
}

func copyStreamingResponse(c *gin.Context, resp *http.Response) {
	for _, header := range []string{"Content-Type", "Cache-Control", "X-Vercel-AI-UI-Message-Stream"} {
		if value := resp.Header.Get(header); value != "" {
			c.Header(header, value)
		}
	}
	c.Status(resp.StatusCode)
	buffer := make([]byte, agentStreamBufferSize)
	for {
		count, err := resp.Body.Read(buffer)
		if count > 0 {
			_, _ = c.Writer.Write(buffer[:count])
			c.Writer.Flush()
		}
		if err != nil {
			return
		}
	}
}

func writeOpenAIError(c *gin.Context, status int, message, errorType string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"message": message, "type": errorType}})
}

func bearerToken(header string) string {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) || len(header) <= len(prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

func (mgr *AgentMgr) acquireLLMRequest(userID uint) bool {
	mgr.llmRateMu.Lock()
	defer mgr.llmRateMu.Unlock()

	state := mgr.llmRateByUser[userID]
	if state == nil {
		state = &agentLLMRateState{}
		mgr.llmRateByUser[userID] = state
	}
	return state.acquire(time.Now())
}

func (mgr *AgentMgr) releaseLLMRequest(userID uint) {
	mgr.llmRateMu.Lock()
	defer mgr.llmRateMu.Unlock()
	if state := mgr.llmRateByUser[userID]; state != nil && state.active > 0 {
		state.active--
	}
}

func sanitizeUpstreamError(message []byte) string {
	trimmed := strings.TrimSpace(string(message))
	if trimmed == "" {
		return "Crater-Agent returned an error"
	}
	return "Crater-Agent returned an error: " + trimmed
}
