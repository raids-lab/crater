package handler

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/ceph"
)

type agentToolAccess struct {
	ActiveAccount     bool `json:"activeAccount"`
	AccountStatistics bool `json:"accountStatistics"`
	Billing           bool `json:"billing"`
	Nodes             bool `json:"nodes"`
	Monitoring        bool `json:"monitoring"`
	PodLookup         bool `json:"podLookup"`
	Storage           bool `json:"storage"`
	FileMetadata      bool `json:"fileMetadata"`
	Tensorboard       bool `json:"tensorboard"`
	PlatformPolicies  bool `json:"platformPolicies"`
}

func (mgr *AgentMgr) toolAccess(c *gin.Context, identity service.AgentIdentity) agentToolAccess {
	token := util.GetToken(c)
	return mgr.resolveToolAccess(c.Request.Context(), &service.AgentContextClaims{
		UserID: token.UserID, AccountID: token.AccountID, IdentityScope: identity,
	})
}

func (mgr *AgentMgr) resolveToolAccess(ctx context.Context, claims *service.AgentContextClaims) agentToolAccess {
	result := agentToolAccess{Nodes: mgr.agentKubeClient != nil, Monitoring: mgr.agentMonitor != nil,
		PodLookup:   mgr.agentKubeClient != nil && mgr.diagnostics != nil,
		Tensorboard: claims.IdentityScope == service.AgentIdentityUser && mgr.tensorboards != nil, PlatformPolicies: true}
	_, member, err := agentActiveAccount(ctx, claims)
	result.ActiveAccount = err == nil
	result.AccountStatistics = result.ActiveAccount && mgr.statistics != nil &&
		(claims.IdentityScope == service.AgentIdentityAdmin || member.Role == model.RoleAdmin)
	result.Billing = mgr.billing != nil && mgr.billing.IsUserFacingEnabled(ctx)
	personalRoot, _ := agentStoragePath(ctx, claims, userStorageScope)
	var accountRoot string
	if result.ActiveAccount && (member.AccessMode == model.AccessModeRO || member.AccessMode == model.AccessModeRW) {
		accountRoot, _ = agentStoragePath(ctx, claims, "account")
	}
	result.Storage = personalRoot != "" || accountRoot != ""
	result.FileMetadata = agentFileMetadataAvailable(ctx, personalRoot, accountRoot)
	return result
}

func agentFileMetadataAvailable(ctx context.Context, personalRoot, accountRoot string) bool {
	prefixes := storagePrefixes()
	if (personalRoot == "" || prefixes.User == "") && (accountRoot == "" || prefixes.Account == "") {
		return false
	}
	const discoveryTimeout = 400 * time.Millisecond
	probe, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	caps, err := ceph.GetStorageServerQuotaCapabilities(probe)
	return err == nil && caps.FileMetadata
}

type agentCapabilityReq struct {
	Locale      string                    `json:"locale" binding:"max=16"`
	PageRoute   string                    `json:"pageRoute,omitempty"`
	PageContext *service.AgentPageContext `json:"pageContext,omitempty"`
}

type agentCapabilityItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Example     string `json:"example"`
}

// UserGetAgentCapabilities resolves feature access for the signed-in identity and current skill.
//
//	@Summary	List current Agent capabilities and examples
//	@Tags		Agent
//	@Accept		json
//	@Produce	json
//	@Security	Bearer
//	@Param		request	body	agentCapabilityReq	true	"Locale and optional active page context"
//	@Success	200	{object}	resputil.Response[[]agentCapabilityItem]
//	@Router		/v1/agent/capabilities [post]
func (mgr *AgentMgr) UserGetAgentCapabilities(c *gin.Context) {
	if !mgr.available {
		resputil.Success(c, []any{})
		return
	}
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
	var input agentCapabilityReq
	if err := json.Unmarshal(body, &input); err != nil || len(input.Locale) > 16 || len(input.PageRoute) > 512 {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("invalid Agent capability request"))
		return
	}
	if err := service.ValidateAgentPageContext(input.PageContext, identity); err != nil {
		resputil.HandleError(c, err)
		return
	}
	payload, err := json.Marshal(struct {
		agentCapabilityReq
		IdentityScope service.AgentIdentity `json:"identityScope"`
		ToolAccess    agentToolAccess       `json:"toolAccess"`
	}{input, identity, mgr.toolAccess(c, identity)})
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, "encode Agent capability request failed"))
		return
	}
	response, err := mgr.requestAgentRuntime(c, identity, payload, "/capabilities", "")
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	defer response.Body.Close()
	if err := validateAgentRuntimeResponse(response); err != nil {
		resputil.HandleError(c, err)
		return
	}
	const maxCapabilityBody = 32 * 1024
	var capabilities []agentCapabilityItem
	err = json.NewDecoder(io.LimitReader(response.Body, maxCapabilityBody)).Decode(&capabilities)
	if err != nil {
		resputil.HandleError(c, bizerr.BadGateway.BadGateway.New("invalid Agent capability response"))
		return
	}
	resputil.Success(c, capabilities)
}
