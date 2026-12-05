package handler

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/kthena"
)

const kthenaServingNameLabel = "modelserving.volcano.sh/name"

func (mgr *KthenaMgr) readKthenaResources(ctx context.Context, serving *unstructured.Unstructured) ([]KthenaResource, error) {
	resources := make([]KthenaResource, 0, 2)
	for _, gvk := range []schema.GroupVersionKind{kthena.ServerGVK, kthena.RouteGVK} {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		if err := mgr.client.Get(ctx, client.ObjectKeyFromObject(serving), obj); err != nil {
			if servingAPIAbsent(err) {
				continue
			}
			return nil, err
		}
		if isUsableServingResource(obj, serving) {
			resources = append(resources, KthenaResource{Kind: gvk.Kind, Name: obj.GetName()})
		}
	}
	return resources, nil
}

func (mgr *KthenaMgr) readKthenaPods(ctx context.Context, serving *unstructured.Unstructured) ([]corev1.Pod, error) {
	if mgr.kubeClient == nil {
		return nil, nil
	}
	selector := labels.Set{kthenaServingNameLabel: serving.GetName(),
		kthena.PodDeploymentLabel: serving.GetLabels()[kthena.PodDeploymentLabel]}
	pods, err := mgr.kubeClient.CoreV1().Pods(serving.GetNamespace()).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, err
	}
	return pods.Items, nil
}

// listKthenaRuntimePods batches Pod observations for the deployments in a list.
func (mgr *KthenaMgr) listKthenaRuntimePods(
	ctx context.Context, deployments []unstructured.Unstructured,
) (map[string][]KthenaRuntimePod, error) {
	if mgr.kubeClient == nil || len(deployments) == 0 {
		return nil, nil
	}

	deploymentIDs := make(map[string]string, len(deployments))
	for i := range deployments {
		if id := deployments[i].GetLabels()[kthena.PodDeploymentLabel]; id != "" {
			deploymentIDs[deployments[i].GetName()] = id
		}
	}
	if len(deploymentIDs) == 0 {
		return nil, nil
	}
	pods, err := mgr.kubeClient.CoreV1().Pods(mgr.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: kthena.PodDeploymentLabel,
	})
	if err != nil {
		return nil, err
	}
	result := make(map[string][]KthenaRuntimePod, len(deployments))
	for i := range pods.Items {
		pod := &pods.Items[i]
		name := pod.Labels[kthenaServingNameLabel]
		if id := deploymentIDs[name]; id == "" || id != pod.Labels[kthena.PodDeploymentLabel] {
			continue
		}
		result[name] = append(result[name], kthenaRuntimePodFromPod(pod))
	}
	return result, nil
}

// Match each child to its owner UID so a stale route for the same name cannot make a new deployment ready.
func (mgr *KthenaMgr) listKthenaRouting(
	ctx context.Context, deployments []unstructured.Unstructured, scope client.MatchingLabels,
) (map[string][]KthenaResource, error) {
	if len(deployments) == 0 {
		return nil, nil
	}
	owners := make(map[string]*unstructured.Unstructured, len(deployments))
	for i := range deployments {
		owners[deployments[i].GetName()] = &deployments[i]
	}
	routing := make(map[string][]KthenaResource, len(deployments))
	for _, kind := range []schema.GroupVersionKind{kthena.ServerGVK, kthena.RouteGVK} {
		children := &unstructured.UnstructuredList{}
		children.SetGroupVersionKind(kind.GroupVersion().WithKind(kind.Kind + "List"))
		err := mgr.client.List(ctx, children, client.InNamespace(mgr.namespace), scope)
		if servingAPIAbsent(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for i := range children.Items {
			child := &children.Items[i]
			name := child.GetName()
			if owner := owners[name]; owner != nil && isUsableServingResource(child, owner) {
				routing[name] = append(routing[name], KthenaResource{Kind: kind.Kind, Name: name})
			}
		}
	}
	return routing, nil
}

func isUsableServingResource(obj, serving *unstructured.Unstructured) bool {
	if !obj.GetDeletionTimestamp().IsZero() || !isRelatedKthenaObject(obj, serving) {
		return false
	}
	if obj.GetKind() != kthenaKindModelRoute {
		return true
	}
	name, _, _ := unstructured.NestedString(obj.Object, "spec", "modelName")
	return serving.GetLabels()[kthena.PodDeploymentLabel] != "" && name == kthenaRouterModel(serving)
}
