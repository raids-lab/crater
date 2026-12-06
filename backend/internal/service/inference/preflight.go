package inference

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	corev1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/internal/serving"

	"gorm.io/gorm"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

type SingleNodeInput struct {
	Name            string
	PlatformModelID uint
	CPU             int64
	MemoryGiB       int64
	GPUCount        int64
	GPUModel        string
}

type ServingCreation struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ServingStatus struct {
	Enabled            bool     `json:"enabled"`
	HasDeployments     bool     `json:"hasDeployments"`
	SupportedGPUModels []string `json:"supportedGpuModels,omitempty"`
}

func (mgr *Service) singleNodeServingSpec(
	ctx context.Context, input SingleNodeInput, token util.JWTMessage,
) (*serving.DeploymentSpec, error) {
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
	if !serving.SupportedGPU(input.GPUModel) {
		return nil, bizerr.BadRequest.ParameterError.New("this vLLM runtime requires an NVIDIA GPU resource")
	}
	if input.GPUCount > accelerator.AmountSingleMax {
		return nil, bizerr.BadRequest.ParameterError.New("the requested GPUs cannot fit on one node")
	}
	profile := serving.PodProfile{
		Image:    image,
		CPU:      strconv.FormatInt(input.CPU, 10),
		Memory:   strconv.FormatInt(input.MemoryGiB, 10) + "Gi",
		GPU:      strconv.FormatInt(input.GPUCount, 10),
		GPUModel: input.GPUModel,
	}
	if input.GPUModel == "nvidia.com/gpu" {
		profile.Selectors = []corev1.NodeSelectorRequirement{
			{Key: "nvidia.com/gpu.compute.major", Operator: corev1.NodeSelectorOpGt, Values: []string{"6"}},
		}
	}
	role := serving.RoleSpec{
		Name:             "server",
		Execution:        kthena.ExecutionSingle,
		Instances:        1,
		NodesPerInstance: 1,
		TensorParallel:   input.GPUCount,
		PipelineParallel: 1,
		Entry:            profile,
	}
	spec := &serving.DeploymentSpec{Name: input.Name, PlatformModelID: input.PlatformModelID, ModelSource: inferenceModelSourcePlatform,
		BackendType: kthena.EngineVLLM, Layout: kthena.LayoutCombined, Port: kthena.EnginePort,
		Topology: serving.ServingTopology{Replicas: 1, Roles: []serving.RoleSpec{role}},
	}
	if err := spec.Validate(); err != nil {
		return nil, bizerr.BadRequest.ParameterError.Wrap(err, "unsupported inference profile")
	}
	if err := mgr.resolveServingModel(ctx, spec, token); err != nil {
		return nil, err
	}
	return spec, nil
}

func servingOwnerLabels(token util.JWTMessage) client.MatchingLabels {
	return client.MatchingLabels{
		kthena.UserIDLabel:    strconv.FormatUint(uint64(token.UserID), 10),
		kthena.AccountIDLabel: strconv.FormatUint(uint64(token.AccountID), 10),
	}
}

func CheckAPIs(ctx context.Context, resources client.Client, kubeClient kubernetes.Interface, namespace string) error {
	if _, err := servingRuntimeImage(); err != nil {
		return err
	}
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
	router, err := kubeClient.CoreV1().Services(RouterNamespace).Get(ctx, RouterService, metav1.GetOptions{})
	if err != nil {
		return bizerr.Conflict.ResourceStatusError.Wrap(err, "Kthena Router Service is unavailable")
	}
	for _, port := range router.Spec.Ports {
		if port.Name == "http" && port.Port == 80 && (router.Spec.Type == "" || router.Spec.Type == corev1.ServiceTypeClusterIP) &&
			len(router.Spec.ExternalIPs) == 0 {
			return checkIsolation(ctx, kubeClient, namespace)
		}
	}
	return bizerr.Conflict.ResourceStatusError.New("Kthena Router must be an internal ClusterIP Service with HTTP port 80")
}

func (s *Service) Enabled(ctx context.Context) bool {
	return s.configService != nil && s.configService.IsKthenaInferenceEnabled(ctx)
}
func (s *Service) Status(ctx context.Context, token util.JWTMessage) (ServingStatus, error) {
	if s.Enabled(ctx) {
		return ServingStatus{Enabled: true, SupportedGPUModels: serving.SupportedGPUModels()}, nil
	}
	items, err := kthena.ListDeployments(ctx, s.client, s.namespace, servingOwnerLabels(token))
	if err != nil && !kthena.APIAbsent(err) {
		return ServingStatus{}, bizerr.Internal.K8sServiceError.Wrap(err, "list existing deployments failed")
	}
	return ServingStatus{HasDeployments: len(items) > 0}, nil
}
func (s *Service) Create(ctx context.Context, input SingleNodeInput, token util.JWTMessage) (ServingCreation, error) {
	req, err := s.singleNodeServingSpec(ctx, input, token)
	if err != nil {
		return ServingCreation{}, err
	}
	if err := CheckAPIs(ctx, s.client, s.kubeClient, s.namespace); err != nil {
		return ServingCreation{}, err
	}
	obj, err := s.createNativeKthenaService(ctx, req, token)
	if err != nil {
		return ServingCreation{}, err
	}
	return ServingCreation{ID: obj.GetLabels()[kthena.PodDeploymentLabel], Name: kthena.DisplayName(obj)}, nil
}
