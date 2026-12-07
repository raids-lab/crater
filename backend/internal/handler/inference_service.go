package handler

import (
	"fmt"
	"strconv"

	"github.com/raids-lab/crater/internal/service/inference"

	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	Registers = append(Registers, NewKthenaMgr)
}

type KthenaMgr struct{ deployments *inference.Service }

func NewKthenaMgr(conf *RegisterConfig) Manager {
	return &KthenaMgr{deployments: conf.Deployments}
}
func NewKthenaReconciler(conf *RegisterConfig) *inference.KthenaReconciler {
	return inference.NewReconciler(conf.Deployments)
}
func NewInferenceService(conf *RegisterConfig) *inference.Service {
	return inference.New(&inference.Options{
		Client:        conf.Client,
		APIReader:     conf.APIReader,
		DB:            query.Q,
		KubeClient:    conf.KubeClient,
		Metrics:       conf.PrometheusClient,
		QueueWarnings: conf.QueueWarnings,
		ConfigService: conf.ConfigService, AdmissionBans: conf.UserBanService, Billing: conf.BillingService, Quota: conf.QueueQuotaService,
		WithAdmission: service.WithWorkloadAdmission,
		Namespace:     config.GetConfig().Namespaces.Job})
}
func (mgr *KthenaMgr) GetName() string { return "kthena" }

func (mgr *KthenaMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *KthenaMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("status", mgr.UserKthenaStatus)
	g.GET("shared-services", mgr.UserListSharedKthenaServices)
	deployments := g.Group("inference-services")
	mgr.registerDeployments(deployments, false)
	deployments.POST("", mgr.UserCreateKthenaService)
	deployments.POST(":id/openai/v1/chat/completions", mgr.UserProxyKthenaService)
}

func (mgr *KthenaMgr) RegisterAdmin(g *gin.RouterGroup) {
	deployments := g.Group("inference-services")
	mgr.registerDeployments(deployments, true)
	deployments.PUT(":id/sharing", mgr.AdminSetKthenaSharing)
}

func (mgr *KthenaMgr) registerDeployments(g *gin.RouterGroup, admin bool) {
	g.GET("", func(c *gin.Context) { mgr.listKthenaServices(c, admin) })
	g.GET(":id", mgr.deploymentHandler(admin, mgr.getKthenaService))
	g.GET(":id/events", mgr.deploymentHandler(admin, mgr.kthenaEvents))
	g.GET(":id/statistics", mgr.deploymentHandler(admin, mgr.kthenaStatistics))
	g.GET(":id/pods/:pod/metrics", mgr.deploymentHandler(admin, mgr.kthenaPodMetrics))
	g.GET(":id/pods/:pod/containers/:container/log", mgr.deploymentHandler(admin, mgr.kthenaPodLog))
	g.GET(":id/pods/:pod/containers/:container/log/stream", mgr.deploymentHandler(admin, mgr.kthenaPodLogStream))
	g.POST(":id/stop", mgr.deploymentHandler(admin, func(c *gin.Context, obj *unstructured.Unstructured) {
		mgr.stopKthenaService(c, obj, admin)
	}))
	g.DELETE(":id", mgr.deploymentHandler(admin, mgr.deleteKthenaService))
}

func (mgr *KthenaMgr) deploymentHandler(admin bool, handle func(*gin.Context, *unstructured.Unstructured)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if obj, ok := mgr.loadKthenaService(c, admin); ok {
			handle(c, obj)
		}
	}
}

// UserCreateKthenaService godoc
//
//	@Summary		Create inference service
//	@Description	Create a Kthena ModelServing with an owned ModelServer and ModelRoute.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body		inference.SingleNodeInput	true	"Create inference service request"
//	@Success		200		{object}	resputil.Response[inference.ServingCreation]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		403		{object}	resputil.Response[any]	"Deployment creation grant required"
//	@Failure		409		{object}	resputil.Response[any]	"Creation disabled, prerequisites unavailable, or name already in use"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services [post]
func (mgr *KthenaMgr) UserCreateKthenaService(c *gin.Context) {
	var input inference.SingleNodeInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "invalid request"))
		return
	}
	token := util.GetToken(c)
	created, err := mgr.deployments.Create(c.Request.Context(), input, token)
	if err != nil {
		resputil.HandleError(c, kthenaCreationError(input.Name, err))
		return
	}
	resputil.Success(c, created)
}

// listKthenaServices godoc
//
//	@Summary		List inference deployments
//	@Description	List owned deployments in the active account, or all deployments on the administrator route.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]inference.KthenaServiceResp]
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services [get]
//	@Router			/v1/admin/kthena/inference-services [get]
func (mgr *KthenaMgr) listKthenaServices(c *gin.Context, admin bool) {
	var owner *util.JWTMessage
	if !admin {
		token := util.GetToken(c)
		owner = &token
	}
	services, err := mgr.deployments.List(c.Request.Context(), owner)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "list inference services failed"))
		return
	}
	resputil.Success(c, services)
}

// stopKthenaService godoc
//
//	@Summary		Stop inference service
//	@Description	Stop inference and release its instances while keeping the deployment record.
//	@Tags			kthena
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		string	true	"Deployment UUID"
//	@Success		200		{object}	resputil.Response[string]
//	@Failure		404		{object}	resputil.Response[any]	"Deployment not found"
//	@Failure		409		{object}	resputil.Response[any]	"Deployment changed or cannot be stopped"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services/{id}/stop [post]
//	@Router		/v1/admin/kthena/inference-services/{id}/stop [post]
func (mgr *KthenaMgr) stopKthenaService(c *gin.Context, obj *unstructured.Unstructured, admin bool) {
	reason := inference.StopByOwner
	if admin {
		reason = inference.StopByAdmin
	}
	actor := strconv.FormatUint(uint64(util.GetToken(c).UserID), 10)
	if err := mgr.deployments.Stop(c.Request.Context(), obj, actor, reason); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "inference service stop requested")
}

func kthenaCreationError(name string, err error) error {
	if errors.IsAlreadyExists(err) {
		return bizerr.Conflict.ResourceAlreadyExists.Wrap(err, fmt.Sprintf("inference service %q already exists", name))
	}
	if _, ok := bizerr.FromError(err); ok {
		return err
	}
	return bizerr.Internal.K8sServiceError.Wrap(err, "create inference service failed")
}

// UserKthenaStatus godoc
// @Summary Get serving availability and existing deployment visibility
// @Tags kthena
// @Security Bearer
// @Produce json
// @Success 200 {object} resputil.Response[inference.ServingStatus]
// @Router /v1/kthena/status [get]
func (mgr *KthenaMgr) UserKthenaStatus(c *gin.Context) {
	status, err := mgr.deployments.Status(c.Request.Context(), util.GetToken(c))
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, status)
}

// UserListSharedKthenaServices godoc
//
//	@Summary	List callable deployments in the public resource account
//	@Tags		kthena
//	@Security	Bearer
//	@Success	200	{object}	resputil.Response[[]inference.CallableDeployment]
//	@Router		/v1/kthena/shared-services [get]
func (mgr *KthenaMgr) UserListSharedKthenaServices(c *gin.Context) {
	items, err := mgr.deployments.ListShared(c.Request.Context(), util.GetToken(c))
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "list shared deployments failed"))
		return
	}
	resputil.Success(c, items)
}
