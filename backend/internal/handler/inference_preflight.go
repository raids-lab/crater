package handler

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

type SingleNodeServingRequest struct {
	Name            string `json:"name" binding:"required"`
	PlatformModelID uint   `json:"platformModelId" binding:"required"`
	CPU             int64  `json:"cpu" binding:"min=1"`
	MemoryGiB       int64  `json:"memoryGiB" binding:"min=1"`
	GPUCount        int64  `json:"gpuCount" binding:"min=1"`
	GPUModel        string `json:"gpuModel" binding:"required"`
}

type ServingCreation struct {
	Name string `json:"name"`
}

type ServingStatus struct {
	Enabled        bool `json:"enabled"`
	HasDeployments bool `json:"hasDeployments"`
}

func (mgr *KthenaMgr) singleNodeServingSpec(
	ctx context.Context, input SingleNodeServingRequest, token util.JWTMessage,
) (*CreateKthenaReq, error) {
	image, err := servingRuntimeImage()
	if err != nil {
		return nil, err
	}
	gpu := mgr.db.Resource
	accelerator, err := gpu.WithContext(ctx).
		Where(gpu.ResourceName.Eq(input.GPUModel), gpu.Type.Eq(string(model.ResourceTypeGPU))).First()
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, bizerr.BadRequest.ParameterError.New("select an available GPU model")
		}
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "look up GPU resource failed")
	}
	if input.GPUCount > accelerator.AmountSingleMax {
		return nil, bizerr.BadRequest.ParameterError.New("the requested GPUs cannot fit on one node")
	}
	spec := &CreateKthenaReq{
		Name: input.Name, PlatformModelID: input.PlatformModelID, ModelSource: inferenceModelSourcePlatform,
		BackendType: kthena.EngineVLLM, Layout: kthena.LayoutCombined, Port: kthenaEnginePort, Replicas: 1,
		Roles: []kthena.RoleSpec{{
			Name: "server", Execution: kthena.ExecutionSingle, Instances: 1, NodesPerInstance: 1,
			TensorParallel: input.GPUCount, PipelineParallel: 1,
			Entry: kthena.PodProfile{
				Image: image, CPU: strconv.FormatInt(input.CPU, 10), Memory: strconv.FormatInt(input.MemoryGiB, 10) + "Gi",
				GPU: strconv.FormatInt(input.GPUCount, 10), GPUModel: input.GPUModel,
			},
		}},
	}
	if err := mgr.resolveServingModel(ctx, spec, token); err != nil {
		return nil, err
	}
	return spec, nil
}

func servingOwnerLabels(token util.JWTMessage) client.MatchingLabels {
	return client.MatchingLabels{
		inferenceServiceLabelUserID:    strconv.FormatUint(uint64(token.UserID), 10),
		inferenceServiceLabelAccountID: strconv.FormatUint(uint64(token.AccountID), 10),
	}
}

func servingAPIAbsent(err error) bool {
	return meta.IsNoMatchError(err) || apierrors.IsNotFound(err)
}

// UserKthenaStatus godoc
// @Summary Get serving availability and existing deployment visibility
// @Tags kthena
// @Security Bearer
// @Produce json
// @Success 200 {object} resputil.Response[ServingStatus]
// @Router /v1/kthena/status [get]
func (mgr *KthenaMgr) UserKthenaStatus(c *gin.Context) {
	ctx := c.Request.Context()
	if mgr.configService != nil && mgr.configService.IsKthenaInferenceEnabled(ctx) {
		resputil.Success(c, ServingStatus{Enabled: true})
		return
	}
	items, err := kthena.ListDeployments(ctx, mgr.client, mgr.namespace, servingOwnerLabels(util.GetToken(c)))
	if err != nil && !servingAPIAbsent(err) {
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "list existing deployments failed"))
		return
	}
	resputil.Success(c, ServingStatus{HasDeployments: len(items) > 0})
}

func checkServingAPIs(ctx context.Context, resources client.Client, kubeClient kubernetes.Interface, namespace string) error {
	if resources == nil || kubeClient == nil {
		return bizerr.Conflict.ResourceStatusError.New("Kthena APIs cannot be checked")
	}
	// Listing exercises namespace RBAC and the served API for each resource,
	// instead of treating one CRD's discovery entry as proof of all three APIs.
	for _, gvk := range []schema.GroupVersionKind{kthena.ServingGVK, kthena.ServerGVK, kthena.RouteGVK} {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err := resources.List(ctx, list, client.InNamespace(namespace), client.Limit(1)); err != nil {
			return bizerr.Conflict.ResourceStatusError.Wrap(err, fmt.Sprintf("%s %s unavailable", gvk.GroupVersion(), gvk.Kind))
		}
	}
	router, err := kubeClient.CoreV1().Services(kthenaNamespace).Get(ctx, kthenaRouterService, metav1.GetOptions{})
	if err != nil {
		return bizerr.Conflict.ResourceStatusError.Wrap(err, "Kthena Router Service is unavailable")
	}
	for _, port := range router.Spec.Ports {
		if port.Name == "http" {
			return nil
		}
	}
	return bizerr.Conflict.ResourceStatusError.New("Kthena Router Service is missing its HTTP port")
}
