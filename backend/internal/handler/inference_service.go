package handler

import (
	"fmt"
	"strconv"

	"github.com/raids-lab/crater/internal/service/inference"

	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"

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
	services := g.Group("inference-services")
	services.POST("", mgr.UserCreateKthenaService)
	services.GET("", mgr.UserListKthenaServices)
	services.GET(":id", mgr.UserGetKthenaService)
	services.GET(":id/events", mgr.UserKthenaEvents)
	services.GET(":id/statistics", mgr.UserKthenaStatistics)
	services.GET(":id/pods/:pod/metrics", mgr.UserKthenaPodMetrics)
	services.GET(":id/pods/:pod/containers/:container/log", mgr.UserKthenaPodLog)
	services.GET(":id/pods/:pod/containers/:container/log/stream", mgr.UserKthenaPodLogStream)
	services.POST(":id/openai/v1/chat/completions", mgr.UserProxyKthenaService)
	services.POST(":id/stop", mgr.UserStopKthenaService)
	services.DELETE(":id", mgr.UserDeleteKthenaService)
}

func (mgr *KthenaMgr) RegisterAdmin(g *gin.RouterGroup) {
	services := g.Group("inference-services")
	services.GET("", mgr.AdminListKthenaServices)
	services.GET(":id", mgr.AdminGetKthenaService)
	services.GET(":id/events", mgr.AdminKthenaEvents)
	services.GET(":id/statistics", mgr.AdminKthenaStatistics)
	services.GET(":id/pods/:pod/metrics", mgr.AdminKthenaPodMetrics)
	services.GET(":id/pods/:pod/containers/:container/log", mgr.AdminKthenaPodLog)
	services.GET(":id/pods/:pod/containers/:container/log/stream", mgr.AdminKthenaPodLogStream)
	services.POST(":id/stop", mgr.AdminStopKthenaService)
	services.PUT(":id/sharing", mgr.AdminSetKthenaSharing)
	services.DELETE(":id", mgr.AdminDeleteKthenaService)
}

// UserCreateKthenaService godoc
//
//	@Summary		Create inference service
//	@Description	Create a Kthena ModelServing with an owned ModelServer and ModelRoute.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body		SingleNodeServingRequest	true	"Create inference service request"
//	@Success		200		{object}	resputil.Response[inference.ServingCreation]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		403		{object}	resputil.Response[any]	"Deployment creation grant required"
//	@Failure		409		{object}	resputil.Response[any]	"Creation disabled, prerequisites unavailable, or name already in use"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services [post]
func (mgr *KthenaMgr) UserCreateKthenaService(c *gin.Context) {
	var input SingleNodeServingRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "invalid request"))
		return
	}
	token := util.GetToken(c)
	created, err := mgr.deployments.Create(c.Request.Context(), inference.SingleNodeInput(input), token)
	if err != nil {
		resputil.HandleError(c, kthenaCreationError(input.Name, err))
		return
	}
	resputil.Success(c, created)
}

// UserListKthenaServices godoc
//
//	@Summary		List my inference services
//	@Description	List Kthena inference services owned by the current user and account.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]inference.KthenaServiceResp]
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services [get]
func (mgr *KthenaMgr) UserListKthenaServices(c *gin.Context) {
	token := util.GetToken(c)
	services, err := mgr.deployments.List(c.Request.Context(), &token)
	if err != nil {
		klog.Errorf("list inference services failed: %v", err)
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "list inference services failed"))
		return
	}
	resputil.Success(c, services)
}

// AdminListKthenaServices godoc
//
//	@Summary		List all inference services
//	@Description	List all Kthena inference services managed by Crater.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]inference.KthenaServiceResp]
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/admin/kthena/inference-services [get]
func (mgr *KthenaMgr) AdminListKthenaServices(c *gin.Context) {
	services, err := mgr.deployments.List(c.Request.Context(), nil)
	if err != nil {
		klog.Errorf("admin list inference services failed: %v", err)
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "list inference services failed"))
		return
	}
	resputil.Success(c, services)
}

// UserGetKthenaService godoc
//
//	@Summary		Get inference service
//	@Description	Get a Kthena inference service owned by the current user and account.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		string	true	"Deployment UUID"
//	@Success		200		{object}	resputil.Response[inference.KthenaServiceResp]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services/{id} [get]
func (mgr *KthenaMgr) UserGetKthenaService(c *gin.Context) {
	mgr.getKthenaService(c, false)
}

// AdminGetKthenaService godoc
//
//	@Summary		Get inference service as admin
//	@Description	Get any Kthena inference service managed by Crater.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		string	true	"Deployment UUID"
//	@Success		200		{object}	resputil.Response[inference.KthenaServiceResp]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/admin/kthena/inference-services/{id} [get]
func (mgr *KthenaMgr) AdminGetKthenaService(c *gin.Context) {
	mgr.getKthenaService(c, true)
}

// UserStopKthenaService godoc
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
func (mgr *KthenaMgr) UserStopKthenaService(c *gin.Context) {
	mgr.stopKthenaService(c, false, inference.StopByOwner)
}

// AdminStopKthenaService godoc
//
//	@Summary	Stop any inference deployment
//	@Tags		kthena
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Success	200	{object}	resputil.Response[string]
//	@Router		/v1/admin/kthena/inference-services/{id}/stop [post]
func (mgr *KthenaMgr) AdminStopKthenaService(c *gin.Context) {
	mgr.stopKthenaService(c, true, inference.StopByAdmin)
}

func (mgr *KthenaMgr) stopKthenaService(c *gin.Context, admin bool, reason inference.StopReason) {
	obj, ok := mgr.loadKthenaService(c, admin)
	if !ok {
		return
	}
	actor := strconv.FormatUint(uint64(util.GetToken(c).UserID), 10)
	if err := mgr.deployments.Stop(c.Request.Context(), obj, actor, reason); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "inference service stop requested")
}

// UserDeleteKthenaService godoc
//
//	@Summary		Delete inference service
//	@Description	Delete a Kthena inference service owned by the current user and account.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		string	true	"Deployment UUID"
//	@Success		200		{object}	resputil.Response[string]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services/{id} [delete]
func (mgr *KthenaMgr) UserDeleteKthenaService(c *gin.Context) {
	mgr.deleteKthenaService(c, false)
}

// AdminDeleteKthenaService godoc
//
//	@Summary		Delete inference service as admin
//	@Description	Delete any Kthena inference service managed by Crater.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		string	true	"Deployment UUID"
//	@Success		200		{object}	resputil.Response[string]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/admin/kthena/inference-services/{id} [delete]
func (mgr *KthenaMgr) AdminDeleteKthenaService(c *gin.Context) {
	mgr.deleteKthenaService(c, true)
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

// UserKthenaEvents godoc
//
//	@Summary	List events for a model deployment
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Success	200	{object}	resputil.Response[[]inference.KthenaEvent]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/events [get]
func (mgr *KthenaMgr) UserKthenaEvents(c *gin.Context) {
	mgr.kthenaEvents(c, false)
}

// AdminKthenaEvents godoc
//
//	@Summary	List events for a model deployment as admin
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Success	200	{object}	resputil.Response[[]inference.KthenaEvent]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/admin/kthena/inference-services/{id}/events [get]
func (mgr *KthenaMgr) AdminKthenaEvents(c *gin.Context) {
	mgr.kthenaEvents(c, true)
}

// UserKthenaPodMetrics godoc
//
//	@Summary	Read resource monitoring for a deployment Pod
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Success	200	{object}	resputil.Response[inference.KthenaPodMetrics]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/pods/{pod}/metrics [get]
func (mgr *KthenaMgr) UserKthenaPodMetrics(c *gin.Context) {
	mgr.kthenaPodMetrics(c, false)
}

// AdminKthenaPodMetrics godoc
//
//	@Summary	Read resource monitoring for a deployment Pod as admin
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Success	200	{object}	resputil.Response[inference.KthenaPodMetrics]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/admin/kthena/inference-services/{id}/pods/{pod}/metrics [get]
func (mgr *KthenaMgr) AdminKthenaPodMetrics(c *gin.Context) {
	mgr.kthenaPodMetrics(c, true)
}

// UserKthenaPodLog godoc
//
//	@Summary	Read logs for a deployment Pod container
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Param		container	path	string	true	"Container name"
//	@Param		tailLines	query	int	false	"Number of recent lines"
//	@Param		timestamps	query	bool	false	"Include timestamps"
//	@Param		previous	query	bool	false	"Read the previous container incarnation"
//	@Success	200	{object}	resputil.Response[string]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/pods/{pod}/containers/{container}/log [get]
func (mgr *KthenaMgr) UserKthenaPodLog(c *gin.Context) {
	mgr.kthenaPodLog(c, false, false)
}

// AdminKthenaPodLog godoc
//
//	@Summary	Read logs for a deployment Pod container as admin
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Param		container	path	string	true	"Container name"
//	@Param		tailLines	query	int	false	"Number of recent lines"
//	@Param		timestamps	query	bool	false	"Include timestamps"
//	@Param		previous	query	bool	false	"Read the previous container incarnation"
//	@Success	200	{object}	resputil.Response[string]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/admin/kthena/inference-services/{id}/pods/{pod}/containers/{container}/log [get]
func (mgr *KthenaMgr) AdminKthenaPodLog(c *gin.Context) {
	mgr.kthenaPodLog(c, true, false)
}

// UserKthenaPodLogStream godoc
//
//	@Summary	Follow logs for a deployment Pod container
//	@Tags		kthena
//	@Produce	application/octet-stream
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Param		container	path	string	true	"Container name"
//	@Param		tailLines	query	int	false	"Number of recent lines"
//	@Param		timestamps	query	bool	false	"Include timestamps"
//	@Success	200	{string}	string
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/pods/{pod}/containers/{container}/log/stream [get]
func (mgr *KthenaMgr) UserKthenaPodLogStream(c *gin.Context) {
	mgr.kthenaPodLog(c, false, true)
}

// AdminKthenaPodLogStream godoc
//
//	@Summary	Follow logs for a deployment Pod container as admin
//	@Tags		kthena
//	@Produce	application/octet-stream
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Param		container	path	string	true	"Container name"
//	@Param		tailLines	query	int	false	"Number of recent lines"
//	@Param		timestamps	query	bool	false	"Include timestamps"
//	@Success	200	{string}	string
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/admin/kthena/inference-services/{id}/pods/{pod}/containers/{container}/log/stream [get]
func (mgr *KthenaMgr) AdminKthenaPodLogStream(c *gin.Context) {
	mgr.kthenaPodLog(c, true, true)
}

// UserKthenaStatistics godoc
//
//	@Summary	Read historical resource statistics for a completed deployment Pod
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		uid	query	string	true	"Completed Pod UID"
//	@Success	200	{object}	resputil.Response[inference.KthenaPodStatistics]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or completed Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/statistics [get]
func (mgr *KthenaMgr) UserKthenaStatistics(c *gin.Context) {
	mgr.kthenaStatistics(c, false)
}

// AdminKthenaStatistics godoc
//
//	@Summary	Read historical resource statistics for a completed deployment Pod
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		uid	query	string	true	"Completed Pod UID"
//	@Success	200	{object}	resputil.Response[inference.KthenaPodStatistics]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or completed Pod not found"
//	@Router		/v1/admin/kthena/inference-services/{id}/statistics [get]
func (mgr *KthenaMgr) AdminKthenaStatistics(c *gin.Context) {
	mgr.kthenaStatistics(c, true)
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
