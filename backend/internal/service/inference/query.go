package inference

import (
	"context"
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
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/utils"
)

func (s *Service) listObjects(ctx context.Context, labels client.MatchingLabels) ([]unstructured.Unstructured, error) {
	items, err := kthena.ListDeployments(ctx, s.reader(), s.namespace, labels)
	if kthena.APIAbsent(err) {
		return nil, nil
	}
	return items, err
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
		resp := mgr.observeDeployment(obj, runtimePods[obj.GetName()], routing[obj.GetName()], groups[obj.GetUID()], groups != nil, false)
		services = append(services, *resp)
	}
	return services, nil
}

// The detail view and gateway need the same live Pod and route ownership checks.
// The gateway does not need scheduling diagnostics or the billing ledger.
func (s *Service) readRuntime(ctx context.Context, obj *unstructured.Unstructured) ([]*corev1.Pod, kthena.Routing, error) {
	pods, err := kthena.DeploymentPods(ctx, s.kubeClient, obj)
	if err != nil {
		return nil, kthena.Routing{}, bizerr.Internal.K8sServiceError.Wrap(err, "check deployment Pods failed")
	}
	routes, err := kthena.ReadRouting(ctx, s.reader(), obj)
	if err != nil {
		return nil, kthena.Routing{}, bizerr.Internal.K8sServiceError.Wrap(err, "check inference route failed")
	}
	return pods, routes, nil
}

func (mgr *Service) Detail(ctx context.Context, obj *unstructured.Unstructured) (*KthenaServiceResp, error) {
	pods, resources, err := mgr.readRuntime(ctx, obj)
	if err != nil {
		return nil, err
	}
	groups := mgr.observeServingGroups(ctx, true)
	response := mgr.observeDeployment(obj, pods, resources, groups[obj.GetUID()], groups != nil, true)
	mgr.addServingBilling(ctx, response)
	return response, nil
}

func (mgr *Service) observeDeployment(
	obj *unstructured.Unstructured, pods []*corev1.Pod, routes kthena.Routing,
	groups []*scheduling.PodGroup, groupsAvailable, detail bool,
) *KthenaServiceResp {
	response, err := inferenceServiceSummary(obj)
	response.observePods(pods, detail)
	mgr.observeResourcesAndDiagnostics(response, obj, pods, groups, groupsAvailable)
	if err == nil {
		if detail {
			response.Configuration = &KthenaConfiguration{Engine: response.Engine, Roles: response.Roles}
		}
		response.Access = buildKthenaAccess(obj, routes)
		applyServingObservation(response)
	}
	return response
}

func (mgr *Service) addServingBilling(ctx context.Context, response *KthenaServiceResp) {
	if mgr.billing == nil || response.ID == "" || response.UserID == 0 || response.AccountID == 0 {
		return
	}
	historyVisible := response.Phase == kthenaPhaseSuspended || (response.Phase == "Failed" && len(response.Pods) == 0)
	billing, err := mgr.billing.ServingBilling(ctx, response.ID, response.UserID, response.AccountID, historyVisible)
	if err != nil {
		klog.ErrorS(err, "read deployment billing", "deploymentID", response.ID)
		return
	}
	response.Billing = &billing
}

func servingUsagePrincipal(obj *unstructured.Unstructured) (userID, accountID uint, ok bool) {
	labels := obj.GetLabels()
	user, userErr := strconv.ParseUint(labels[kthena.UserIDLabel], 10, strconv.IntSize)
	account, accountErr := strconv.ParseUint(labels[kthena.AccountIDLabel], 10, strconv.IntSize)
	return uint(user), uint(account), userErr == nil && accountErr == nil && user > 0 && account > 0
}

func inferenceServiceSummary(obj *unstructured.Unstructured) (*KthenaServiceResp, error) {
	annotations, labels := obj.GetAnnotations(), obj.GetLabels()
	userID, accountID, _ := servingUsagePrincipal(obj)
	owner := strings.TrimSpace(annotations[kthena.UsernameAnnotation])
	response := &KthenaServiceResp{
		UserID: userID, AccountID: accountID, Account: annotations[kthena.AccountAnnotation],
		ID: labels[kthena.PodDeploymentLabel], Name: kthena.DisplayName(obj), Namespace: obj.GetNamespace(),
		Owner: owner, UserInfo: model.UserInfo{Username: owner}, CreationTimestamp: obj.GetCreationTimestamp().Time,
	}
	deployment, err := kthena.ReadDeployment(obj)
	if err != nil {
		response.Phase, response.TotalResources = kthenaPhaseInvalid, corev1.ResourceList{}
		response.addDiagnostic("error", "InvalidSpecification", "Deployment configuration is invalid; inspect its resources")
		return response, err
	}
	response.Phase = kthena.Phase(obj)
	if !obj.GetDeletionTimestamp().IsZero() {
		response.Phase = "Deleting"
	} else if response.Phase == kthenaPhaseSuspended {
		observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
		if observed < obj.GetGeneration() {
			response.Phase = kthenaPhaseStopping
		}
	}
	modelID, _ := strconv.ParseUint(annotations[kthena.ModelIDAnnotation], 10, 64)
	response.PlatformModelID = uint(modelID)
	response.MaxRuntimeMinutes, _ = strconv.ParseInt(annotations[kthena.MaxRuntimeAnnotation], 10, 64)
	response.RuntimeStartedAt = annotations[kthena.RuntimeStartedAnnotation]
	response.RuntimeDeadline = annotations[kthena.RuntimeDeadlineAnnotation]
	response.StopRequestedAt = annotations[kthena.StoppedAtAnnotation]
	response.StopActor = annotations[kthena.StopActorAnnotation]
	response.StopReason = StopReason(annotations[kthena.StopReasonAnnotation])
	response.Queue = annotations[scheduling.QueueNameAnnotationKey]
	response.Shared = labels[kthena.SharedCallLabel] == kthena.SharedCallValue
	response.Shareable = labels[kthena.AccountIDLabel] == publicAccountLabel
	response.Engine, response.ServedModel, response.Roles = deployment.Engine, deployment.ServedModel, deployment.Roles
	response.Replicas, response.DesiredReplicas = deployment.Replicas, desiredServingReplicas(obj)
	response.InstanceResources = deployment.GroupResources()
	response.TotalResources = utils.MultiplyResources(response.InstanceResources, response.DesiredReplicas)
	return response, nil
}

func buildKthenaAccess(obj *unstructured.Unstructured, routing kthena.Routing) KthenaAccess {
	return KthenaAccess{
		RouteID: kthena.RouterModel(obj), ModelName: kthena.DisplayName(obj),
		ProxyBaseURL: "/v1/kthena/inference-services/" + obj.GetLabels()[kthena.PodDeploymentLabel] + "/" + kthenaProxyPrefix + "/v1",
		RouteName:    routing.Route, ServerName: routing.Server,
	}
}

func desiredServingReplicas(obj *unstructured.Unstructured) int64 {
	for _, key := range []string{kthena.PausedReplicasAnnotation, kthena.QueuedReplicasAnnotation} {
		if raw := obj.GetAnnotations()[key]; raw != "" {
			n, _ := strconv.ParseInt(raw, 10, 64)
			return n
		}
	}
	return kthena.Replicas(obj)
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
	items, err := s.listObjects(ctx, labels)
	if err != nil {
		return nil, err
	}
	return s.summarizeDeployments(ctx, items, labels)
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
