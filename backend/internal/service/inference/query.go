package inference

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"

	"github.com/google/uuid"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

func (mgr *Service) listKthenaServices(
	ctx context.Context,
	labels client.MatchingLabels,
) ([]KthenaServiceResp, error) {
	items, err := kthena.ListDeployments(ctx, mgr.client, mgr.namespace, labels)
	if kthena.APIAbsent(err) {
		return []KthenaServiceResp{}, nil
	}
	if err != nil {
		return nil, err
	}
	runtimePods, err := kthena.ListPods(ctx, mgr.kubeClient, mgr.namespace, items)
	if err != nil {
		return nil, err
	}

	routing, err := kthena.ListRouting(ctx, mgr.client, mgr.namespace, items, labels)
	if err != nil {
		return nil, err
	}

	services := make([]KthenaServiceResp, 0, len(items))
	for i := range items {
		resp, err := inferenceServiceSummary(&items[i])
		if err != nil {
			resp = invalidInferenceSummary(&items[i])
		} else {
			for _, pod := range runtimePods[items[i].GetName()] {
				resp.RuntimePods = append(resp.RuntimePods, kthenaRuntimePodFromPod(pod))
			}
			resp.Access = buildKthenaAccess(&items[i], routing[items[i].GetName()])
			applyServingObservation(resp)
			// The listing only needs the summary and the derived deployment state.
		}
		services = append(services, *resp)
	}
	return services, nil
}

func (mgr *Service) Detail(ctx context.Context, obj *unstructured.Unstructured) (*KthenaServiceResp, error) {
	response, specErr := inferenceServiceSummary(obj)
	if specErr != nil {
		response = invalidInferenceSummary(obj)
	}
	pods, err := kthena.DeploymentPods(ctx, mgr.kubeClient, obj)
	if err != nil {
		return nil, err
	}
	response.Pods = make([]KthenaPod, 0, len(pods))
	for i := range pods {
		pod := projectServingPod(&pods[i])
		response.RuntimePods = append(response.RuntimePods, pod.KthenaRuntimePod)
		response.Pods = append(response.Pods, pod)
	}
	if specErr != nil {
		return response, nil
	}
	response.Configuration = &KthenaConfiguration{Engine: response.Engine}
	for i := range response.Roles {
		role := &response.Roles[i]
		response.Configuration.Roles = append(response.Configuration.Roles, KthenaRoleConfiguration{
			Name: role.Name, Image: role.Entry.Image, Instances: role.Instances,
			NodesPerInstance: role.NodesPerInstance, TensorParallel: role.TensorParallel,
		})
	}
	resources, err := kthena.ReadRouting(ctx, mgr.client, obj)
	if err != nil {
		return nil, err
	}
	response.Access = buildKthenaAccess(obj, resources)
	applyServingObservation(response)
	if response.Phase == kthenaPhaseSuspended || (response.Phase == "Failed" && len(response.Pods) == 0) {
		mgr.addServingHistory(ctx, obj, response)
	}
	return response, nil
}

func (mgr *Service) addServingHistory(ctx context.Context, obj *unstructured.Unstructured, response *KthenaServiceResp) {
	if mgr.billing == nil {
		return
	}
	userID, accountID, ok := servingUsagePrincipal(obj)
	if response.ID == "" || !ok {
		return
	}
	history, err := mgr.billing.ServingBilling(ctx, response.ID, userID, accountID)
	if err != nil {
		klog.ErrorS(err, "read deployment runtime history", "deploymentID", response.ID)
		response.HistoryUnavailable = true
		return
	}
	if history.MeteredPods > 0 {
		response.History = &history
	}
}

func servingUsagePrincipal(obj *unstructured.Unstructured) (userID, accountID uint, ok bool) {
	labels := obj.GetLabels()
	user, userErr := strconv.ParseUint(labels[kthena.UserIDLabel], 10, strconv.IntSize)
	account, accountErr := strconv.ParseUint(labels[kthena.AccountIDLabel], 10, strconv.IntSize)
	return uint(user), uint(account), userErr == nil && accountErr == nil && user > 0 && account > 0
}

func invalidInferenceSummary(obj *unstructured.Unstructured) *KthenaServiceResp {
	owner, userInfo := kthenaServiceOwner(obj)
	return &KthenaServiceResp{
		Name: kthena.DisplayName(obj), ID: obj.GetLabels()[kthena.PodDeploymentLabel],
		Namespace: obj.GetNamespace(), Owner: owner, UserInfo: userInfo, Phase: "Invalid",
		CreationTimestamp: obj.GetCreationTimestamp().Time, TotalResources: corev1.ResourceList{},
		Diagnostics: []KthenaDiagnostic{{
			Level: "error", Reason: "InvalidSpecification", Message: "Deployment configuration is invalid; inspect its resources",
		}},
	}
}

func inferenceServiceSummary(obj *unstructured.Unstructured) (*KthenaServiceResp, error) {
	deployment, err := kthena.ReadDeployment(obj)
	if err != nil {
		return nil, err
	}
	if queued := queuedServingReplicaCount(obj); queued > 0 {
		deployment.Replicas = queued
	}
	phase := kthena.Phase(obj)
	if !obj.GetDeletionTimestamp().IsZero() {
		phase = "Deleting"
	} else if phase == kthenaPhaseSuspended {
		observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
		if observed < obj.GetGeneration() {
			phase = kthenaPhaseStopping
		}
	}
	owner, userInfo := kthenaServiceOwner(obj)

	modelID, _ := strconv.ParseUint(obj.GetAnnotations()[kthena.ModelIDAnnotation], 10, 64)
	return &KthenaServiceResp{
		ID: obj.GetLabels()[kthena.PodDeploymentLabel], PlatformModelID: uint(modelID), Name: kthena.DisplayName(obj),
		Namespace:         obj.GetNamespace(),
		Owner:             owner,
		UserInfo:          userInfo,
		ServedModel:       deployment.ServedModel,
		Replicas:          deployment.Replicas,
		DesiredReplicas:   desiredServingReplicas(obj),
		Roles:             deployment.Roles,
		Engine:            deployment.Engine,
		TotalResources:    deployment.TotalResources(),
		InstanceResources: deployment.GroupResources(),
		Queue:             obj.GetAnnotations()["scheduling.volcano.sh/queue-name"],
		Phase:             phase,
		CreationTimestamp: obj.GetCreationTimestamp().Time,
	}, nil
}

// kthenaServiceOwner reads the creator identity persisted on the ModelServing
// at creation time. Keeping this data on the Kubernetes object lets a list
// response expose UserInfo without an additional database lookup for each
// deployment.
func kthenaServiceOwner(obj *unstructured.Unstructured) (string, model.UserInfo) {
	if obj == nil {
		return "", model.UserInfo{}
	}
	username := strings.TrimSpace(obj.GetAnnotations()[kthena.UsernameAnnotation])
	return username, model.UserInfo{Username: username}
}

func buildKthenaAccess(
	serving *unstructured.Unstructured,
	resources []kthena.RoutingResource,
) KthenaAccess {
	access := KthenaAccess{
		RouteID:   kthena.RouterModel(serving),
		ModelName: kthena.DisplayName(serving),
		ProxyBaseURL: fmt.Sprintf(
			"/v1/kthena/inference-services/%s/%s/v1",
			serving.GetLabels()[kthena.PodDeploymentLabel],
			kthenaProxyPrefix,
		),
	}
	for _, resource := range resources {
		switch resource.Kind {
		case kthenaKindModelRoute:
			access.RouteName = resource.Name
		case kthenaKindModelServer:
			access.ServerName = resource.Name
		}
	}
	return access
}

func desiredServingReplicas(obj *unstructured.Unstructured) int64 {
	for _, key := range []string{kthena.PausedReplicasAnnotation, kthena.QueuedReplicasAnnotation} {
		if raw := obj.GetAnnotations()[key]; raw != "" {
			n, _ := strconv.ParseInt(raw, 10, 64)
			return n
		}
	}
	n, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	return n
}

func (s *Service) List(ctx context.Context, token *util.JWTMessage) ([]KthenaServiceResp, error) {
	labels := client.MatchingLabels{kthena.ManagedByLabel: kthena.ManagedByValue}
	if token != nil {
		maps.Copy(labels, servingOwnerLabels(*token))
	}
	return s.listKthenaServices(ctx, labels)
}

// Lookup authorizes the immutable deployment identity in the caller's account.
func (s *Service) Lookup(ctx context.Context, id string, token *util.JWTMessage) (*unstructured.Unstructured, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, bizerr.NotFound.K8sResourceNotFound.New("inference service not found")
	}
	labels := client.MatchingLabels{kthena.PodDeploymentLabel: id, kthena.ManagedByLabel: kthena.ManagedByValue}
	if token != nil {
		maps.Copy(labels, servingOwnerLabels(*token))
	}
	reader := s.apiReader
	if reader == nil {
		reader = s.client
	}
	objs, err := kthena.ListDeployments(ctx, reader, s.namespace, labels)
	if err != nil {
		return nil, bizerr.Internal.K8sServiceError.Wrap(err, "get inference service failed")
	}
	if len(objs) != 1 {
		return nil, bizerr.NotFound.K8sResourceNotFound.New("inference service not found")
	}
	return &objs[0], nil
}
func (s *Service) Delete(ctx context.Context, obj *unstructured.Unstructured) error {
	uid := obj.GetUID()
	err := s.client.Delete(ctx, obj, client.Preconditions{UID: &uid}, client.PropagationPolicy(metav1.DeletePropagationBackground))
	if errors.IsNotFound(err) {
		return nil
	}
	return err
}
