package kthena

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/kubernetes"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const ServingNameLabel = "modelserving.volcano.sh/name"

func ReadRouting(ctx context.Context, reader client.Reader, serving *unstructured.Unstructured) ([]RoutingResource, error) {
	resources := make([]RoutingResource, 0, 2)
	for _, gvk := range []schema.GroupVersionKind{ServerGVK, RouteGVK} {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		if err := reader.Get(ctx, client.ObjectKeyFromObject(serving), obj); err != nil {
			if APIAbsent(err) {
				continue
			}
			return nil, err
		}
		if isUsableServingResource(obj, serving) {
			resources = append(resources, RoutingResource{Kind: gvk.Kind, Name: obj.GetName()})
		}
	}
	return resources, nil
}

func DeploymentPods(ctx context.Context, kube kubernetes.Interface, serving *unstructured.Unstructured) ([]corev1.Pod, error) {
	if kube == nil {
		return nil, nil
	}
	selector := labels.Set{ServingNameLabel: serving.GetName(),
		PodDeploymentLabel: serving.GetLabels()[PodDeploymentLabel]}
	pods, err := kube.CoreV1().Pods(serving.GetNamespace()).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, err
	}
	return pods.Items, nil
}

// ListPods batches Pod observations for the deployments in a list.
func ListPods(
	ctx context.Context, kube kubernetes.Interface, namespace string, deployments []unstructured.Unstructured,
) (map[string][]*corev1.Pod, error) {
	if kube == nil || len(deployments) == 0 {
		return nil, nil
	}

	deploymentIDs := make(map[string]string, len(deployments))
	for i := range deployments {
		if id := deployments[i].GetLabels()[PodDeploymentLabel]; id != "" {
			deploymentIDs[deployments[i].GetName()] = id
		}
	}
	if len(deploymentIDs) == 0 {
		return nil, nil
	}
	pods, err := kube.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: PodDeploymentLabel,
	})
	if err != nil {
		return nil, err
	}
	result := make(map[string][]*corev1.Pod, len(deployments))
	for i := range pods.Items {
		pod := &pods.Items[i]
		name := pod.Labels[ServingNameLabel]
		if id := deploymentIDs[name]; id == "" || id != pod.Labels[PodDeploymentLabel] {
			continue
		}
		result[name] = append(result[name], pod)
	}
	return result, nil
}

// Match each child to its owner UID so a stale route for the same name cannot make a new deployment ready.
func ListRouting(
	ctx context.Context, reader client.Reader, namespace string, deployments []unstructured.Unstructured, scope client.MatchingLabels,
) (map[string][]RoutingResource, error) {
	if len(deployments) == 0 {
		return nil, nil
	}
	owners := make(map[string]*unstructured.Unstructured, len(deployments))
	for i := range deployments {
		owners[deployments[i].GetName()] = &deployments[i]
	}
	routing := make(map[string][]RoutingResource, len(deployments))
	for _, kind := range []schema.GroupVersionKind{ServerGVK, RouteGVK} {
		children := &unstructured.UnstructuredList{}
		children.SetGroupVersionKind(kind.GroupVersion().WithKind(kind.Kind + "List"))
		err := reader.List(ctx, children, client.InNamespace(namespace), scope)
		if APIAbsent(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for i := range children.Items {
			child := &children.Items[i]
			name := child.GetName()
			if owner := owners[name]; owner != nil && isUsableServingResource(child, owner) {
				routing[name] = append(routing[name], RoutingResource{Kind: kind.Kind, Name: name})
			}
		}
	}
	return routing, nil
}

func isUsableServingResource(obj, serving *unstructured.Unstructured) bool {
	if !obj.GetDeletionTimestamp().IsZero() || !OwnedBy(obj, serving) {
		return false
	}
	if obj.GetKind() != RouteGVK.Kind {
		return true
	}
	name, _, _ := unstructured.NestedString(obj.Object, "spec", "modelName")
	return serving.GetLabels()[PodDeploymentLabel] != "" && name == RouterModel(serving)
}
func OwnedBy(obj, serving *unstructured.Unstructured) bool {
	if obj == nil || serving == nil || obj.GetNamespace() != serving.GetNamespace() {
		return false
	}
	for _, owner := range obj.GetOwnerReferences() {
		if owner.Kind == serving.GetKind() && owner.APIVersion == serving.GetAPIVersion() && owner.Name == serving.GetName() &&
			owner.UID != "" && owner.UID == serving.GetUID() {
			return true
		}
	}
	return false
}

type RoutingResource struct {
	Kind string
	Name string
}

func APIAbsent(err error) bool { return meta.IsNoMatchError(err) || apierrors.IsNotFound(err) }
