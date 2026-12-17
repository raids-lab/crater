package deployment

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/resputil"
	svc "github.com/raids-lab/crater/internal/service/deployment"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/service/workloadlock"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

//nolint:gochecknoinits // Register the Gin manager when the handler package is loaded.
func init() { handler.Registers = append(handler.Registers, New) }

type Handler struct{ manager *svc.Manager }

func New(c *handler.RegisterConfig) handler.Manager {
	store := workload.Store{Reader: c.APIReader, Writer: c.Client, Namespace: config.GetConfig().Namespaces.Job}
	m := &svc.Manager{
		Store:   store,
		Member:  workloadlock.Member,
		Billing: c.BillingService.IsBillingActiveStrict,
		Quota:   c.QueueQuotaService.ResolveQueueQuota,
		EnsureQueue: func(ctx context.Context, token util.JWTMessage) error {
			if err := vcqueue.EnsureAccountQueueExists(ctx, c.Client, token, token.AccountID); err != nil {
				return bizerr.Internal.VolcanoServiceError.Wrap(err, "Could not ensure account queue")
			}
			if err := vcqueue.EnsureUserQueueExists(ctx, c.Client, token, token.AccountID, token.UserID); err != nil {
				return bizerr.Internal.VolcanoServiceError.Wrap(err, "Could not ensure user queue")
			}
			return nil
		},
	}
	if c.KubeClient != nil {
		m.REST = c.KubeClient.AppsV1().RESTClient()
	}
	return &Handler{manager: m}
}
func (*Handler) GetName() string                   { return "deployments" }
func (*Handler) RegisterPublic(_ *gin.RouterGroup) {}
func (h *Handler) RegisterProtected(g *gin.RouterGroup) {
	g.GET("/capabilities", h.UserCapabilities)
	g.POST("", h.UserCreate)
	g.GET("", h.UserList)
	g.GET("/:name", h.UserDetail)
	g.PUT("/:name", h.UserUpdate)
	g.DELETE("/:name", h.UserDelete)
	g.PUT("/:name/scale", h.UserScale)
	g.POST("/:name/restart", h.UserRestart)
	g.PUT("/:name/pause", h.UserPause)
	g.GET("/:name/revisions", h.UserRevisions)
	g.POST("/:name/rollback", h.UserRollback)
}

func (h *Handler) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("", h.AdminList)
	g.GET("/:name", h.AdminDetail)
	g.DELETE("/:name", h.AdminDelete)
}

type Version struct {
	ResourceVersion string `json:"resourceVersion,omitempty"`
}
type ScaleRequest struct {
	Version
	Replicas *int32 `json:"replicas"`
}
type PauseRequest struct {
	Version
	Paused *bool `json:"paused"`
}
type RollbackRequest struct {
	Version
	Revision int64 `json:"revision"`
}

func respond(c *gin.Context, data any, err error) {
	if err == nil {
		resputil.Success(c, data)
		return
	}
	if _, ok := bizerr.FromError(err); !ok {
		switch {
		case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
			err = bizerr.BadRequest.ParameterError.Wrap(err, "Check the service configuration")
		case apierrors.IsAlreadyExists(err):
			err = bizerr.Conflict.ResourceAlreadyExists.Wrap(err, "This service name is already taken")
		case apierrors.IsConflict(err):
			err = bizerr.Conflict.ResourceStatusError.Wrap(err, "The service changed. Refresh and retry")
		case apierrors.IsNotFound(err):
			err = bizerr.NotFound.K8sResourceNotFound.Wrap(err, "Service resource not found")
		default:
			err = bizerr.Internal.ServiceError.Wrap(err, "Could not complete the service operation. Refresh and check service events")
		}
	}
	resputil.HandleError(c, err)
}

func bind(c *gin.Context, dst any) bool {
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil || !errors.Is(dec.Decode(new(any)), io.EOF) {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Provide one JSON object using only supported service fields"))
		return false
	}
	return true
}

func (h *Handler) capabilities(c *gin.Context) {
	data, err := h.manager.Capabilities(c.Request.Context())
	respond(c, data, err)
}
func (h *Handler) list(c *gin.Context, admin bool) {
	data, err := h.manager.Views(c.Request.Context(), util.GetToken(c), admin)
	respond(c, data, err)
}
func (h *Handler) detail(c *gin.Context, admin bool) {
	ctx := c.Request.Context()
	d, err := h.manager.Get(ctx, util.GetToken(c), c.Param("name"), admin)
	if err != nil {
		respond(c, nil, err)
		return
	}
	data, err := h.manager.View(ctx, d, true)
	if err == nil {
		h.manager.LoadEvents(ctx, data)
	}
	respond(c, data, err)
}
func (h *Handler) history(c *gin.Context) {
	data, err := h.manager.Revisions(c.Request.Context(), util.GetToken(c), c.Param("name"))
	respond(c, data, err)
}
func (h *Handler) remove(c *gin.Context, admin bool) {
	err := h.manager.Delete(c.Request.Context(), util.GetToken(c), c.Param("name"), c.Query("resourceVersion"), admin)
	respond(c, "", err)
}
func (h *Handler) apply(c *gin.Context, change *svc.Change) {
	ctx := c.Request.Context()
	d, err := h.manager.Apply(ctx, util.GetToken(c), change)
	var saved *svc.SavedError
	if d != nil && errors.As(err, &saved) {
		if b, ok := bizerr.FromError(err); ok {
			view, viewErr := h.manager.View(ctx, d, true)
			if viewErr != nil {
				view = &svc.View{Input: svc.Input{Name: d.Name, ResourceVersion: d.ResourceVersion}, UID: string(d.UID)}
			}
			view.ReconcileHealth, view.Reason = svc.Degraded, b.Message
			resputil.ErrorWithData(c, b, view)
			return
		}
	}
	if err != nil {
		respond(c, nil, err)
		return
	}
	data, err := h.manager.View(ctx, d, true)
	respond(c, data, err)
}
func (h *Handler) edit(c *gin.Context, create bool) {
	change := svc.Change{Op: svc.Update}
	if !bind(c, &change.Input) {
		return
	}
	if create {
		change.Op = svc.Create
	} else {
		if change.Name != "" && change.Name != c.Param("name") {
			respond(c, nil, bizerr.BadRequest.ParameterError.New("The service name is immutable"))
			return
		}
		change.Name = c.Param("name")
	}
	h.apply(c, &change)
}
func (h *Handler) partial(c *gin.Context, op string) {
	change := svc.Change{Op: op}
	change.Name = c.Param("name")
	switch op {
	case svc.Scale:
		var req ScaleRequest
		if !bind(c, &req) {
			return
		}
		change.ResourceVersion, change.Replicas = req.ResourceVersion, req.Replicas
	case svc.Pause:
		var req PauseRequest
		if !bind(c, &req) {
			return
		}
		if req.Paused == nil {
			respond(c, nil, bizerr.BadRequest.MissingParameter.New("Specify paused"))
			return
		}
		if !*req.Paused {
			change.Op = svc.Resume
		}
		change.ResourceVersion = req.ResourceVersion
	case svc.Restart:
		var req Version
		if c.Request.ContentLength != 0 && !bind(c, &req) {
			return
		}
		change.ResourceVersion = req.ResourceVersion
	case svc.Rollback:
		var req RollbackRequest
		if !bind(c, &req) {
			return
		}
		if req.Revision <= 0 {
			respond(c, nil, bizerr.BadRequest.ParameterError.New("Specify a positive revision"))
			return
		}
		change.ResourceVersion, change.Revision = req.ResourceVersion, req.Revision
	}
	h.apply(c, &change)
}

// UserCapabilities godoc
// @Summary User Capabilities custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Success 200 {object} resputil.Response[svc.Capabilities]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/capabilities [get]
func (h *Handler) UserCapabilities(c *gin.Context) { h.capabilities(c) }

// UserCreate godoc
// @Summary User Create custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Accept json
// @Param request body svc.Input true "Service operation"
// @Success 200 {object} resputil.Response[svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments [post]
func (h *Handler) UserCreate(c *gin.Context) { h.edit(c, true) }

// UserList godoc
// @Summary User List custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Success 200 {object} resputil.Response[[]svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments [get]
func (h *Handler) UserList(c *gin.Context) { h.list(c, false) }

// UserDetail godoc
// @Summary User Detail custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Success 200 {object} resputil.Response[svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/{name} [get]
func (h *Handler) UserDetail(c *gin.Context) { h.detail(c, false) }

// UserUpdate godoc
// @Summary User Update custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Accept json
// @Param request body svc.Input true "Service operation"
// @Success 200 {object} resputil.Response[svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/{name} [put]
func (h *Handler) UserUpdate(c *gin.Context) { h.edit(c, false) }

// UserDelete godoc
// @Summary User Delete custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Param resourceVersion query string false "Expected version"
// @Success 200 {object} resputil.Response[string]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/{name} [delete]
func (h *Handler) UserDelete(c *gin.Context) { h.remove(c, false) }

// UserScale godoc
// @Summary User Scale custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Accept json
// @Param request body ScaleRequest true "Service operation"
// @Success 200 {object} resputil.Response[svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/{name}/scale [put]
func (h *Handler) UserScale(c *gin.Context) { h.partial(c, svc.Scale) }

// UserRestart godoc
// @Summary User Restart custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Accept json
// @Param request body Version false "Service operation"
// @Success 200 {object} resputil.Response[svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/{name}/restart [post]
func (h *Handler) UserRestart(c *gin.Context) { h.partial(c, svc.Restart) }

// UserPause godoc
// @Summary User Pause custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Accept json
// @Param request body PauseRequest true "Service operation"
// @Success 200 {object} resputil.Response[svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/{name}/pause [put]
func (h *Handler) UserPause(c *gin.Context) { h.partial(c, svc.Pause) }

// UserRevisions godoc
// @Summary User Revisions custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Success 200 {object} resputil.Response[[]svc.Revision]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/{name}/revisions [get]
func (h *Handler) UserRevisions(c *gin.Context) { h.history(c) }

// UserRollback godoc
// @Summary User Rollback custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Accept json
// @Param request body RollbackRequest true "Service operation"
// @Success 200 {object} resputil.Response[svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/deployments/{name}/rollback [post]
func (h *Handler) UserRollback(c *gin.Context) { h.partial(c, svc.Rollback) }

// AdminList godoc
// @Summary Admin List custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Success 200 {object} resputil.Response[[]svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/admin/deployments [get]
func (h *Handler) AdminList(c *gin.Context) { h.list(c, true) }

// AdminDetail godoc
// @Summary Admin Detail custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Success 200 {object} resputil.Response[svc.View]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/admin/deployments/{name} [get]
func (h *Handler) AdminDetail(c *gin.Context) { h.detail(c, true) }

// AdminDelete godoc
// @Summary Admin Delete custom deployment
// @Tags Deployments
// @Security Bearer
// @Produce json
// @Param name path string true "Service name"
// @Param resourceVersion query string false "Expected version"
// @Success 200 {object} resputil.Response[string]
// @Failure 400,403,404,409,500 {object} resputil.Response[any]
// @Router /v1/admin/deployments/{name} [delete]
func (h *Handler) AdminDelete(c *gin.Context) { h.remove(c, true) }
