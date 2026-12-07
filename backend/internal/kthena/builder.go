package kthena

import (
	"crypto/sha256"
	"fmt"
	"path"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	domain "github.com/raids-lab/crater/internal/serving"

	"github.com/google/uuid"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/bizerr"
)

const EnginePort int64 = 8000

// Placement contains the platform-owned scheduling and ownership inputs.
type Placement struct {
	UserID, AccountID                        uint
	Username, AccountName, Queue, PullSecret string
}

// NativeName reserves the display name within its owner scope. Each new root gets a fresh UUID.
func NativeName(name string, user, account uint) string {
	hash := sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%s", account, user, name)))
	return fmt.Sprintf("serving-%x", hash[:16])
}
func DisplayName(obj *unstructured.Unstructured) string {
	if name := obj.GetAnnotations()[DisplayNameAnnotation]; name != "" {
		return name
	}
	return obj.GetName()
}
func BuildModelServing(req *domain.DeploymentSpec, token *Placement, namespace string) (*unstructured.Unstructured, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	obj := inferenceMetadata(req, token, namespace)
	obj.SetGroupVersionKind(ServingGVK)
	labels := obj.GetLabels()
	labels[LayoutLabel] = NativeLayout
	labels[PodDeploymentLabel] = uuid.NewString()
	obj.SetLabels(labels)
	annotations := obj.GetAnnotations()
	annotations[scheduling.QueueNameAnnotationKey] = token.Queue
	annotations[ModelURIAnnotation] = req.ModelURI
	annotations[CacheURIAnnotation] = req.CacheURI
	annotations[EngineAnnotation] = EngineVLLM
	annotations[LayoutAnnotation] = LayoutCombined
	annotations[ModelAnnotation] = req.ServedModel
	if req.MaxRuntimeMinutes > 0 {
		annotations[MaxRuntimeAnnotation] = strconv.FormatInt(req.MaxRuntimeMinutes, 10)
	}
	obj.SetAnnotations(annotations)

	roles := make([]any, 0, len(req.Topology.Roles))
	minimum := map[string]any{}
	for i := range req.Topology.Roles {
		role := &req.Topology.Roles[i]
		entry, err := buildServingPod(req, role, token, labels)
		if err != nil {
			return nil, err
		}
		minimum[role.Name] = role.Instances
		roles = append(
			roles,
			map[string]any{
				"name":           role.Name,
				"replicas":       role.Instances,
				"workerReplicas": role.NodesPerInstance - 1,
				"entryTemplate":  entry,
			},
		)
	}
	obj.Object["spec"] = map[string]any{
		"schedulerName":  SchedulerName,
		"replicas":       req.Topology.Replicas,
		"recoveryPolicy": "ServingGroupRecreate",
		"template":       map[string]any{"gangPolicy": map[string]any{"minRoleReplicas": minimum}, "roles": roles},
	}
	return obj, nil
}

func kthenaConfiguredPort(req *domain.DeploymentSpec) int64 {
	if req.Port > 0 {
		return req.Port
	}
	return EnginePort
}

// Networking resources are owned by the created ModelServing, never by a name
// alone. Garbage collection removes both after the root is deleted.
func BuildNetworking(serving *unstructured.Unstructured, req *domain.DeploymentSpec) []*unstructured.Unstructured {
	server := kthenaOwnedObject(serving, ServerGVK)
	server.Object["spec"] = map[string]any{
		"model": req.ServedModel, "inferenceEngine": req.BackendType,
		"workloadSelector": map[string]any{"matchLabels": map[string]any{
			PodDeploymentLabel: serving.GetLabels()[PodDeploymentLabel],
			EntryLabel:         "true",
			ServingNameLabel:   serving.GetName(),
		}},
		"workloadPort": map[string]any{"port": kthenaConfiguredPort(req), "protocol": "http"},
	}
	const defaultRouteWeight int64 = 100
	route := kthenaOwnedObject(serving, RouteGVK)
	route.Object["spec"] = map[string]any{
		"modelName": RouterModel(serving),
		"rules": []any{
			map[string]any{
				"name":         "default",
				"targetModels": []any{map[string]any{"modelServerName": server.GetName(), "weight": defaultRouteWeight}},
			},
		},
	}
	return []*unstructured.Unstructured{server, route}
}

// The router indexes model names across namespaces. A deployment UUID keeps
// its routes distinct from deployments that use the same display name.
func RouterModel(serving *unstructured.Unstructured) string {
	return "crater-" + serving.GetLabels()[PodDeploymentLabel]
}

func kthenaOwnedObject(serving *unstructured.Unstructured, gvk schema.GroupVersionKind) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(gvk)
	obj.SetName(serving.GetName())
	obj.SetNamespace(serving.GetNamespace())
	obj.SetLabels(serving.GetLabels())
	controller := true
	obj.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: serving.GetAPIVersion(), Kind: serving.GetKind(), Name: serving.GetName(),
		UID: serving.GetUID(), Controller: &controller,
	}})
	return obj
}

const ModelMountPath = "/model-cache"

func buildKthenaModelStorage(req *domain.DeploymentSpec) (volume, mount map[string]any, err error) {
	if req.ModelPVC == "" || req.ModelSubPath == "" || path.Clean(req.ModelSubPath) != req.ModelSubPath ||
		path.IsAbs(req.ModelSubPath) || strings.HasPrefix(req.ModelSubPath, "..") || req.ModelSubPath == "." {
		return nil, nil, bizerr.BadRequest.ParameterError.New("authorized model storage is required")
	}
	return map[string]any{
			"name":                  "model-cache",
			"persistentVolumeClaim": map[string]any{"claimName": req.ModelPVC, "readOnly": true},
		}, map[string]any{
			"name": "model-cache", "mountPath": ModelMountPath, "subPath": req.ModelSubPath, "readOnly": true,
		}, nil
}

const (
	kthenaTolerationEffectKey = "effect"
	kthenaSelectorKey         = "key"
	kthenaSelectorOperatorKey = "operator"
)

func inferenceMetadata(req *domain.DeploymentSpec, token *Placement, namespace string) *unstructured.Unstructured {
	labels := map[string]string{
		ManagedByLabel: ManagedByValue,
		UserIDLabel:    strconv.FormatUint(uint64(token.UserID), 10),
		AccountIDLabel: strconv.FormatUint(uint64(token.AccountID), 10),
	}
	annotations := map[string]string{
		UsernameAnnotation: token.Username,
		AccountAnnotation:  token.AccountName,
		SourceAnnotation:   req.ModelSource, DisplayNameAnnotation: req.Name,
	}
	if req.PlatformModelID > 0 {
		annotations[ModelIDAnnotation] = strconv.FormatUint(uint64(req.PlatformModelID), 10)
	}

	obj := &unstructured.Unstructured{}
	obj.SetName(NativeName(req.Name, token.UserID, token.AccountID))
	obj.SetNamespace(namespace)
	obj.SetLabels(labels)
	obj.SetAnnotations(annotations)
	return obj
}

func buildServingAffinity(selectors []corev1.NodeSelectorRequirement) map[string]any {
	if len(selectors) == 0 {
		return nil
	}
	expressions := make([]any, 0, len(selectors))
	for _, selector := range selectors {
		values := make([]any, 0, len(selector.Values))
		for _, value := range selector.Values {
			values = append(values, value)
		}
		expressions = append(expressions, map[string]any{
			kthenaSelectorKey:         selector.Key,
			kthenaSelectorOperatorKey: string(selector.Operator),
			"values":                  values,
		})
	}
	return map[string]any{
		"nodeAffinity": map[string]any{
			"requiredDuringSchedulingIgnoredDuringExecution": map[string]any{
				"nodeSelectorTerms": []any{
					map[string]any{
						"matchExpressions": expressions,
					},
				},
			},
		},
	}
}
