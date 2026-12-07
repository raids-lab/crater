package inference

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"

	"github.com/google/uuid"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

func (s *Service) listObjects(ctx context.Context, labels client.MatchingLabels) ([]unstructured.Unstructured, error) {
	items, err := kthena.ListDeployments(ctx, s.reader(), s.namespace, labels)
	if kthena.APIAbsent(err) {
		return nil, nil
	}
	return items, err
}

func (mgr *Service) listKthenaServices(ctx context.Context, labels client.MatchingLabels) ([]KthenaServiceResp, error) {
	items, err := mgr.listObjects(ctx, labels)
	if err != nil {
		return nil, err
	}
	return mgr.summarizeDeployments(ctx, items, labels)
}

func (mgr *Service) summarizeDeployments(
	ctx context.Context, items []unstructured.Unstructured, labels client.MatchingLabels,
) ([]KthenaServiceResp, error) {
	runtimePods, err := kthena.ListPods(ctx, mgr.kubeClient, mgr.namespace, items)
	if err != nil {
		return nil, err
	}

	routing, err := kthena.ListRouting(ctx, mgr.reader(), mgr.namespace, items, labels)
	if err != nil {
		return nil, err
	}

	groups := mgr.observeServingGroups(ctx, len(items) > 0)
	services := make([]KthenaServiceResp, 0, len(items))
	for i := range items {
		obj := &items[i]
		resp := mgr.observeDeployment(obj, runtimePods[obj.GetName()], routing[obj.GetName()], groups, false)
		services = append(services, *resp)
	}
	return services, nil
}

func (mgr *Service) Detail(ctx context.Context, obj *unstructured.Unstructured) (*KthenaServiceResp, error) {
	pods, err := kthena.DeploymentPods(ctx, mgr.kubeClient, obj)
	if err != nil {
		return nil, err
	}
	resources, err := kthena.ReadRouting(ctx, mgr.reader(), obj)
	if err != nil {
		return nil, err
	}
	references := make([]*corev1.Pod, len(pods))
	for i := range pods {
		references[i] = &pods[i]
	}
	response := mgr.observeDeployment(obj, references, resources, mgr.observeServingGroups(ctx, true), true)
	if response.Phase == kthenaPhaseSuspended || (response.Phase == "Failed" && len(response.Pods) == 0) {
		mgr.addServingHistory(ctx, obj, response)
	}
	return response, nil
}

func (mgr *Service) observeDeployment(
	obj *unstructured.Unstructured, pods []*corev1.Pod, routes []kthena.RoutingResource,
	groups *scheduling.PodGroupList, detail bool,
) *KthenaServiceResp {
	response, err := inferenceServiceSummary(obj)
	if err != nil {
		response = invalidInferenceSummary(obj)
	}
	for _, pod := range pods {
		if node := pod.Spec.NodeName; node != "" && !slices.Contains(response.Nodes, node) {
			response.Nodes = append(response.Nodes, node)
		}
	}
	if detail {
		response.Pods = make([]KthenaPod, 0, len(pods))
		for _, pod := range pods {
			p := projectServingPod(pod)
			response.Pods = append(response.Pods, p)
			response.RuntimePods = append(response.RuntimePods, p.KthenaRuntimePod)
		}
		response.Configuration = &KthenaConfiguration{Engine: response.Engine}
		for i := range response.Roles {
			role := &response.Roles[i]
			response.Configuration.Roles = append(response.Configuration.Roles, KthenaRoleConfiguration{
				Name: role.Name, Image: role.Entry.Image, Instances: role.Instances,
				NodesPerInstance: role.NodesPerInstance, TensorParallel: role.TensorParallel,
			})
		}
	} else {
		for _, pod := range pods {
			response.RuntimePods = append(response.RuntimePods, kthenaRuntimePodFromPod(pod))
		}
	}
	mgr.observeResourcesAndDiagnostics(response, obj, pods, groups)
	if err == nil {
		response.Access = buildKthenaAccess(obj, routes)
		applyServingObservation(response)
	}
	return response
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
	userID, accountID, _ := servingUsagePrincipal(obj)
	return &KthenaServiceResp{
		UserID: userID, AccountID: accountID, Account: obj.GetAnnotations()[kthena.AccountAnnotation],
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
	phase := kthena.Phase(obj)
	if !obj.GetDeletionTimestamp().IsZero() {
		phase = "Deleting"
	} else if phase == kthenaPhaseSuspended {
		observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
		if observed < obj.GetGeneration() {
			phase = kthenaPhaseStopping
		}
	}
	runningReplicas := deployment.Replicas
	deployment.Replicas = desiredServingReplicas(obj)
	owner, userInfo := kthenaServiceOwner(obj)

	annotations := obj.GetAnnotations()
	modelID, _ := strconv.ParseUint(annotations[kthena.ModelIDAnnotation], 10, 64)
	maximum, _ := strconv.ParseInt(annotations[kthena.MaxRuntimeAnnotation], 10, 64)
	userID, accountID, _ := servingUsagePrincipal(obj)
	return &KthenaServiceResp{
		UserID: userID, AccountID: accountID, Account: annotations[kthena.AccountAnnotation],
		ID: obj.GetLabels()[kthena.PodDeploymentLabel], PlatformModelID: uint(modelID), Name: kthena.DisplayName(obj),
		Namespace:         obj.GetNamespace(),
		Owner:             owner,
		UserInfo:          userInfo,
		ServedModel:       deployment.ServedModel,
		Replicas:          runningReplicas,
		DesiredReplicas:   deployment.Replicas,
		Roles:             deployment.Roles,
		Engine:            deployment.Engine,
		TotalResources:    deployment.TotalResources(),
		InstanceResources: deployment.GroupResources(),
		Queue:             obj.GetAnnotations()["scheduling.volcano.sh/queue-name"],
		Phase:             phase,
		Shared:            obj.GetLabels()[kthena.SharedCallLabel] == kthena.SharedCallValue,
		Shareable:         obj.GetLabels()[kthena.AccountIDLabel] == publicAccountLabel,
		MaxRuntimeMinutes: maximum,
		RuntimeStartedAt:  annotations[kthena.RuntimeStartedAnnotation],
		RuntimeDeadline:   annotations[kthena.RuntimeDeadlineAnnotation],
		StopRequestedAt:   annotations[kthena.StoppedAtAnnotation],
		StopActor:         annotations[kthena.StopActorAnnotation],
		StopReason:        StopReason(annotations[kthena.StopReasonAnnotation]),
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
	if token == nil {
		return s.ListForScope(ctx, nil, nil)
	}
	return s.ListForScope(ctx, &token.UserID, &token.AccountID)
}

// ListForScope supports existing workload views with user and account scoping.
func (s *Service) ListForScope(ctx context.Context, userID, accountID *uint) ([]KthenaServiceResp, error) {
	labels := client.MatchingLabels{kthena.ManagedByLabel: kthena.ManagedByValue}
	if userID != nil {
		labels[kthena.UserIDLabel] = strconv.FormatUint(uint64(*userID), 10)
	}
	if accountID != nil {
		labels[kthena.AccountIDLabel] = strconv.FormatUint(uint64(*accountID), 10)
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
	objs, err := s.listObjects(ctx, labels)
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
