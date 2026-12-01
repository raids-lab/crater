package handler

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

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

type KthenaMgr struct {
	name          string
	client        client.Client
	apiReader     client.Reader
	db            *query.Query
	kubeClient    kubernetes.Interface
	configService *service.ConfigService
	admissionBans *service.UserBanService
	withAdmission func(context.Context, uint, uint, func() error) error
	billing       *service.BillingService
	quota         *service.QueueQuotaService
	namespace     string
}

func NewKthenaMgr(conf *RegisterConfig) Manager {
	return &KthenaMgr{
		name:          "kthena",
		client:        conf.Client,
		apiReader:     conf.APIReader,
		db:            query.Q,
		kubeClient:    conf.KubeClient,
		configService: conf.ConfigService, admissionBans: conf.UserBanService, billing: conf.BillingService, quota: conf.QueueQuotaService,
		withAdmission: service.WithWorkloadAdmission,
		namespace:     config.GetConfig().Namespaces.Job,
	}
}

func (mgr *KthenaMgr) GetName() string { return mgr.name }

func (mgr *KthenaMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *KthenaMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("status", mgr.UserKthenaStatus)
	services := g.Group("inference-services")
	services.POST("", mgr.requireKthenaInferenceEnabled, mgr.UserCreateKthenaService)
	services.GET("", mgr.UserListKthenaServices)
	services.GET(":name", mgr.UserGetKthenaService)
	services.POST(":name/openai/v1/chat/completions", mgr.UserProxyKthenaService)
	services.POST(":name/stop", mgr.UserStopKthenaService)
	services.DELETE(":name", mgr.UserDeleteKthenaService)
}

func (mgr *KthenaMgr) RegisterAdmin(g *gin.RouterGroup) {
	services := g.Group("inference-services")
	services.GET("", mgr.AdminListKthenaServices)
	services.GET(":name", mgr.AdminGetKthenaService)
	services.DELETE(":name", mgr.AdminDeleteKthenaService)
}

func (mgr *KthenaMgr) requireKthenaInferenceEnabled(c *gin.Context) {
	if mgr.configService == nil || !mgr.configService.IsKthenaInferenceEnabled(c.Request.Context()) {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("Kthena inference feature is disabled"))
		c.Abort()
		return
	}
	c.Next()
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
//	@Success		200		{object}	resputil.Response[ServingCreation]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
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
	req, err := mgr.singleNodeServingSpec(c.Request.Context(), input, token)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	if err := checkServingAPIs(c.Request.Context(), mgr.client, mgr.kubeClient, mgr.namespace); err != nil {
		resputil.HandleError(c, err)
		return
	}
	obj, err := mgr.createNativeKthenaService(c.Request.Context(), req, token)
	if err != nil {
		resputil.HandleError(c, kthenaCreationError(req.Name, err))
		return
	}

	// The write succeeded even if status observation is temporarily unavailable.
	resputil.Success(c, ServingCreation{Name: obj.GetName()})
}

// UserListKthenaServices godoc
//
//	@Summary		List my inference services
//	@Description	List Kthena inference services owned by the current user and account.
//	@Tags			kthena
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]KthenaServiceResp]
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services [get]
func (mgr *KthenaMgr) UserListKthenaServices(c *gin.Context) {
	token := util.GetToken(c)
	services, err := mgr.listKthenaServices(c.Request.Context(), servingOwnerLabels(token))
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
//	@Success		200	{object}	resputil.Response[[]KthenaServiceResp]
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/admin/kthena/inference-services [get]
func (mgr *KthenaMgr) AdminListKthenaServices(c *gin.Context) {
	services, err := mgr.listKthenaServices(
		c.Request.Context(),
		client.MatchingLabels{inferenceServiceLabelManagedBy: inferenceServiceManagedByValue},
	)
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
//	@Param			name	path		string	true	"Inference service name"
//	@Success		200		{object}	resputil.Response[KthenaServiceResp]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services/{name} [get]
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
//	@Param			name	path		string	true	"Inference service name"
//	@Success		200		{object}	resputil.Response[KthenaServiceResp]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/admin/kthena/inference-services/{name} [get]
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
//	@Param			name	path		string	true	"Inference service name"
//	@Success		200		{object}	resputil.Response[string]
//	@Failure		404		{object}	resputil.Response[any]	"Deployment not found"
//	@Failure		409		{object}	resputil.Response[any]	"Deployment changed or cannot be stopped"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services/{name}/stop [post]
func (mgr *KthenaMgr) UserStopKthenaService(c *gin.Context) {
	obj, ok := mgr.loadKthenaService(c, false)
	if !ok {
		return
	}
	if err := mgr.stopNativeKthenaService(c.Request.Context(), obj); err != nil {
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
//	@Param			name	path		string	true	"Inference service name"
//	@Success		200		{object}	resputil.Response[string]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/kthena/inference-services/{name} [delete]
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
//	@Param			name	path		string	true	"Inference service name"
//	@Success		200		{object}	resputil.Response[string]
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/admin/kthena/inference-services/{name} [delete]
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
