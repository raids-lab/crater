package kthena

import (
	"crypto/sha256"
	"fmt"
	"strconv"

	"github.com/google/uuid"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
)

const EnginePort = 8000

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
func BuildModelServing(req *CreateSpec, placement *Placement, namespace string) (*unstructured.Unstructured, error) {
	labels := map[string]string{
		ManagedByLabel: ManagedByValue, LayoutLabel: NativeLayout, PodDeploymentLabel: uuid.NewString(),
		UserIDLabel:    strconv.FormatUint(uint64(placement.UserID), 10),
		AccountIDLabel: strconv.FormatUint(uint64(placement.AccountID), 10),
	}
	template, err := buildServingPod(req, placement, labels)
	if err != nil {
		return nil, err
	}
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(ServingGVK)
	obj.SetName(NativeName(req.Name, placement.UserID, placement.AccountID))
	obj.SetNamespace(namespace)
	obj.SetLabels(labels)
	annotations := map[string]string{
		UsernameAnnotation: placement.Username, AccountAnnotation: placement.AccountName,
		DisplayNameAnnotation: req.Name, ModelAnnotation: req.ServedModel, EngineAnnotation: EngineVLLM,
		scheduling.QueueNameAnnotationKey: placement.Queue,
		SourceAnnotation:                  "platform", LayoutAnnotation: LayoutCombined,
		ModelURIAnnotation: "pvc:///" + req.ModelPVC + "/" + req.ModelSubPath,
		CacheURIAnnotation: "pvc://" + req.ModelPVC,
	}
	if req.PlatformModelID > 0 {
		annotations[ModelIDAnnotation] = strconv.FormatUint(uint64(req.PlatformModelID), 10)
	}
	if req.MaxRuntimeMinutes > 0 {
		annotations[MaxRuntimeAnnotation] = strconv.FormatInt(req.MaxRuntimeMinutes, 10)
	}
	obj.SetAnnotations(annotations)
	obj.Object["spec"] = map[string]any{
		"schedulerName": SchedulerName, "replicas": int64(1), "recoveryPolicy": "ServingGroupRecreate",
		"template": map[string]any{
			"gangPolicy": map[string]any{"minRoleReplicas": map[string]any{"server": int64(1)}},
			"roles": []any{map[string]any{
				"name": "server", "replicas": int64(1), "workerReplicas": int64(0), "entryTemplate": template,
			}},
		},
	}
	return obj, nil
}

// Networking resources are owned by the created ModelServing, never by a name
// alone. Garbage collection removes both after the root is deleted.
func BuildNetworking(serving *unstructured.Unstructured, engine, model string, port int64) []*unstructured.Unstructured {
	if port <= 0 {
		port = EnginePort
	}
	server := kthenaOwnedObject(serving, ServerGVK)
	server.Object["spec"] = map[string]any{
		"model": model, "inferenceEngine": engine,
		"workloadSelector": map[string]any{"matchLabels": map[string]any{
			PodDeploymentLabel: serving.GetLabels()[PodDeploymentLabel],
			EntryLabel:         "true",
			ServingNameLabel:   serving.GetName(),
		}},
		"workloadPort": map[string]any{"port": port, "protocol": "http"},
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
