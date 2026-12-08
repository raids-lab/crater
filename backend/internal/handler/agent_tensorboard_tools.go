package handler

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/payload"
	"github.com/raids-lab/crater/internal/service"
)

func (mgr *AgentMgr) registerTensorboardTools(g *gin.RouterGroup) {
	g.GET("/tensorboards", agentQuery(mgr, mgr.agentListTensorboards))
	g.GET("/tensorboard-sources/:name", agentQuery(mgr, mgr.agentTensorboardSource))
}

func (mgr *AgentMgr) checkAgentTensorboardAccess(claims *service.AgentContextClaims) error {
	if claims.IdentityScope != service.AgentIdentityUser {
		return bizerr.Forbidden.PermissionDenied.New("TensorBoard tools are available in the user portal")
	}
	if mgr.tensorboards == nil {
		return bizerr.ServiceError.ServiceUnavailable.New("TensorBoard tools are unavailable")
	}
	return nil
}

type agentTensorboardQuery struct {
	agentCatalogPage
	ID string `form:"id" binding:"omitempty,len=8,hexadecimal"`
}

type agentTensorboardPanel struct {
	ID            string                          `json:"id"`
	Name          string                          `json:"name"`
	Status        payload.TensorboardStatus       `json:"status"`
	StatusReason  payload.TensorboardStatusReason `json:"statusReason"`
	CreatedAt     string                          `json:"createdAt"`
	Expiration    string                          `json:"expiration,omitempty"`
	StatusMessage string                          `json:"statusMessage,omitempty"`
}

func (mgr *AgentMgr) agentListTensorboards(c *gin.Context, claims *service.AgentContextClaims, opts agentTensorboardQuery) (any, error) {
	if err := mgr.checkAgentTensorboardAccess(claims); err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	users := query.User
	user, err := users.WithContext(ctx).Select(users.Name).Where(users.ID.Eq(claims.UserID)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && user.Name == "" {
		return nil, bizerr.Forbidden.PermissionDenied.New("TensorBoard owner is unavailable")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read TensorBoard owner failed")
	}
	panels, err := mgr.tensorboards.List(ctx, user.Name)
	if err != nil {
		return nil, err
	}
	term := strings.ToLower(strings.TrimSpace(opts.Search))
	items := make([]agentTensorboardPanel, 0, len(panels))
	for i := range panels {
		panel := &panels[i]
		if opts.ID != "" && panel.ID != opts.ID || term != "" && !strings.Contains(strings.ToLower(panel.Name), term) {
			continue
		}
		items = append(items, agentTensorboardPanel{ID: panel.ID, Name: panel.Name, Status: panel.Status,
			StatusReason: panel.StatusReason, CreatedAt: panel.CreatedAt, Expiration: panel.Expiration, StatusMessage: panel.StatusMessage})
	}
	slices.SortFunc(items, func(a, b agentTensorboardPanel) int {
		return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	start := min((opts.Page-1)*opts.PageSize, len(items))
	end := min(start+opts.PageSize, len(items))
	return agentCatalogResult(opts.agentCatalogPage, "owned TensorBoard panels", items[start:end], end < len(items)), nil
}

func (mgr *AgentMgr) agentTensorboardSource(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	if err := mgr.checkAgentTensorboardAccess(claims); err != nil {
		return nil, err
	}
	name := c.Param("name")
	ctx := c.Request.Context()
	if _, err := mgr.diagnostics.GetJobAdmissionConfig(ctx, claims, name); err != nil {
		return nil, err
	}
	source, err := mgr.tensorboards.GetSourceConfig(ctx, claims.UserID, name)
	if err != nil {
		return nil, err
	}
	return gin.H{"jobName": name, "declaredLogDir": source.LogDir, "observedAt": time.Now(),
		"source": "job TensorBoard log directory declaration"}, nil
}
