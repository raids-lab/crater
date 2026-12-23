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

func ReadRouting(ctx context.Context, reader client.Reader, serving *unstructured.Unstructured) (Routing, error) {
	var resources Routing
	for _, gvk := range []schema.GroupVersionKind{ServerGVK, RouteGVK} {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		if err := reader.Get(ctx, client.ObjectKeyFromObject(serving), obj); err != nil {
			if APIAbsent(err) {
				continue
			}
			return Routing{}, err
		}
		if isUsableServingResource(obj, serving) {
			resources.record(gvk, obj.GetName())
		}
	}
	return resources, nil
}

func DeploymentPods(ctx context.Context, kube kubernetes.Interface, serving *unstructured.Unstructured) ([]*corev1.Pod, error) {
	if kube == nil {
		return nil, nil
	}
	selector := labels.Set{ServingNameLabel: serving.GetName(),
		PodDeploymentLabel: serving.GetLabels()[PodDeploymentLabel]}
	pods, err := kube.CoreV1().Pods(serving.GetNamespace()).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, err
	}
	var owned []*corev1.Pod
	for i := range pods.Items {
		if OwnsPod(serving, &pods.Items[i]) {
			owned = append(owned, &pods.Items[i])
		}
	}
	return owned, nil
}

// OwnsPod checks both the immutable Crater deployment ID and the Kthena controller identity.
func OwnsPod(serving *unstructured.Unstructured, pod *corev1.Pod) bool {
	owner := metav1.GetControllerOf(pod)
	id := serving.GetLabels()[PodDeploymentLabel]
	return owner != nil && owner.UID != "" && owner.UID == serving.GetUID() &&
		owner.APIVersion == ServingGVK.GroupVersion().String() && owner.Kind == ServingKind &&
		owner.Name == serving.GetName() && pod.Namespace == serving.GetNamespace() &&
		pod.Labels[ServingNameLabel] == serving.GetName() && id != "" && pod.Labels[PodDeploymentLabel] == id
}

// IsServingPod keeps the generic job tools from operating on inference workloads.
func IsServingPod(pod *corev1.Pod) bool {
	owner := metav1.GetControllerOf(pod)
	return pod.Labels[ManagedByLabel] == ManagedByValue ||
		(owner != nil && owner.Kind == ServingKind && owner.APIVersion == ServingGVK.GroupVersion().String())
}

// ListPods batches Pod observations for the deployments in a list.
func ListPods(
	ctx context.Context, kube kubernetes.Interface, namespace string, deployments []unstructured.Unstructured,
) (map[string][]*corev1.Pod, error) {
	if kube == nil || len(deployments) == 0 {
		return nil, nil
	}

	owners := make(map[string]*unstructured.Unstructured, len(deployments))
	for i := range deployments {
		if id := deployments[i].GetLabels()[PodDeploymentLabel]; id != "" {
			owners[deployments[i].GetName()] = &deployments[i]
		}
	}
	if len(owners) == 0 {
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
		if owner := owners[name]; owner == nil || !OwnsPod(owner, pod) {
			continue
		}
		result[name] = append(result[name], pod)
	}
	return result, nil
}

// Match each child to its owner UID so a stale route for the same name cannot make a new deployment ready.
func ListRouting(
	ctx context.Context, reader client.Reader, namespace string, deployments []unstructured.Unstructured, scope client.MatchingLabels,
) (map[string]Routing, error) {
	if len(deployments) == 0 {
		return nil, nil
	}
	owners := make(map[string]*unstructured.Unstructured, len(deployments))
	for i := range deployments {
		owners[deployments[i].GetName()] = &deployments[i]
	}
	routing := make(map[string]Routing, len(deployments))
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
				route := routing[name]
				route.record(kind, name)
				routing[name] = route
			}
		}
	}
	return routing, nil
}

func isUsableServingResource(obj, serving *unstructured.Unstructured) bool {
	if !obj.GetDeletionTimestamp().IsZero() || !OwnedBy(obj, serving) {
		return false
	}
	if obj.GetKind() == ServerGVK.Kind {
		match, _, err := unstructured.NestedStringMap(obj.Object, "spec", "workloadSelector", "matchLabels")
		return err == nil && serving.GetLabels()[PodDeploymentLabel] != "" &&
			match[PodDeploymentLabel] == serving.GetLabels()[PodDeploymentLabel] &&
			match[ServingNameLabel] == serving.GetName() && match[EntryLabel] == EntryValue
	}
	return routeTargetsDeployment(obj, serving)
}

func routeTargetsDeployment(obj, serving *unstructured.Unstructured) bool {
	name, _, _ := unstructured.NestedString(obj.Object, "spec", "modelName")
	rules, _, err := unstructured.NestedSlice(obj.Object, "spec", "rules")
	if err != nil || len(rules) == 0 || serving.GetLabels()[PodDeploymentLabel] == "" || name != RouterModel(serving) {
		return false
	}
	for _, raw := range rules {
		rule, ok := raw.(map[string]any)
		if !ok {
			return false
		}
		targets, _, err := unstructured.NestedSlice(rule, "targetModels")
		if err != nil || len(targets) == 0 {
			return false
		}
		for _, item := range targets {
			target, ok := item.(map[string]any)
			if !ok || target["modelServerName"] != serving.GetName() {
				return false
			}
		}
	}
	return true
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

type Routing struct{ Server, Route string }

func (r *Routing) record(kind schema.GroupVersionKind, name string) {
	if kind == ServerGVK {
		r.Server = name
	} else {
		r.Route = name
	}
}

func APIAbsent(err error) bool { return meta.IsNoMatchError(err) || apierrors.IsNotFound(err) }
