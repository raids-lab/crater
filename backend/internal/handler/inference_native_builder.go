package handler

import (
	"path"
	"strings"

	"github.com/google/uuid"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

const kthenaEnginePort int64 = 8000

func buildModelServing(req *CreateKthenaReq, token util.JWTMessage, namespace string) (*unstructured.Unstructured, error) {
	obj := inferenceMetadata(req, token, namespace)
	obj.SetGroupVersionKind(kthena.ServingGVK)
	labels := obj.GetLabels()
	labels[kthena.LayoutLabel] = kthena.NativeLayout
	labels[kthena.PodDeploymentLabel] = uuid.NewString()
	obj.SetLabels(labels)
	annotations := obj.GetAnnotations()
	annotations[scheduling.QueueNameAnnotationKey] = vcqueue.ResolveJobQueueName(token)
	annotations[kthena.ModelURIAnnotation] = req.ModelURI
	annotations[kthena.CacheURIAnnotation] = req.CacheURI
	annotations[kthena.EngineAnnotation] = kthena.EngineVLLM
	annotations[kthena.LayoutAnnotation] = kthena.LayoutCombined
	annotations[kthena.ModelAnnotation] = req.ServedModel
	obj.SetAnnotations(annotations)

	entry, err := buildServingPod(req, token, labels)
	if err != nil {
		return nil, err
	}
	obj.Object["spec"] = map[string]any{
		"schedulerName":  kthenaSchedulerName,
		"replicas":       int64(1),
		"recoveryPolicy": "ServingGroupRecreate",
		"template": map[string]any{
			"gangPolicy": map[string]any{"minRoleReplicas": map[string]any{"server": int64(1)}},
			"roles": []any{map[string]any{
				"name":           "server",
				"replicas":       int64(1),
				"workerReplicas": int64(0),
				"entryTemplate":  entry,
			}},
		},
	}
	return obj, nil
}

func kthenaConfiguredPort(req *CreateKthenaReq) int64 {
	if req.Port > 0 {
		return req.Port
	}
	return kthenaEnginePort
}

// Networking resources are owned by the created ModelServing, never by a name
// alone. Garbage collection removes both after the root is deleted.
func buildKthenaNetworking(serving *unstructured.Unstructured, req *CreateKthenaReq) []*unstructured.Unstructured {
	server := kthenaOwnedObject(serving, kthena.ServerGVK)
	server.Object["spec"] = map[string]any{
		"model": req.ServedModel, "inferenceEngine": req.BackendType,
		"workloadSelector": map[string]any{"matchLabels": map[string]any{
			kthena.PodDeploymentLabel:      serving.GetLabels()[kthena.PodDeploymentLabel],
			kthena.EntryLabel:              "true",
			"modelserving.volcano.sh/name": serving.GetName(),
		}},
		"workloadPort": map[string]any{"port": kthenaConfiguredPort(req), "protocol": "http"},
	}
	if req.Layout == kthena.LayoutPD {
		spec := server.Object["spec"].(map[string]any)
		spec["workloadSelector"].(map[string]any)["pdGroup"] = map[string]any{
			"groupKey":      kthena.GroupLabel,
			"prefillLabels": map[string]any{kthena.RoleLabel: "prefill"},
			"decodeLabels":  map[string]any{kthena.RoleLabel: "decode"},
		}
		if req.BackendType == kthena.EngineVLLM {
			spec["kvConnector"] = map[string]any{"type": "nixl"}
		}
	}
	const defaultRouteWeight int64 = 100
	route := kthenaOwnedObject(serving, kthena.RouteGVK)
	route.Object["spec"] = map[string]any{
		"modelName": kthenaRouterModel(serving),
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
func kthenaRouterModel(serving *unstructured.Unstructured) string {
	return "crater-" + serving.GetLabels()[kthena.PodDeploymentLabel]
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

const servingModelMountPath = "/model-cache"

func buildKthenaModelStorage(req *CreateKthenaReq) (volume, mount map[string]any, err error) {
	if req.ModelPVC == "" || req.ModelSubPath == "" || path.Clean(req.ModelSubPath) != req.ModelSubPath ||
		path.IsAbs(req.ModelSubPath) || strings.HasPrefix(req.ModelSubPath, "..") || req.ModelSubPath == "." {
		return nil, nil, bizerr.BadRequest.ParameterError.New("authorized model storage is required")
	}
	return map[string]any{
			"name":                  "model-cache",
			"persistentVolumeClaim": map[string]any{"claimName": req.ModelPVC, "readOnly": true},
		}, map[string]any{
			"name": "model-cache", "mountPath": servingModelMountPath, "subPath": req.ModelSubPath, "readOnly": true,
		}, nil
}
