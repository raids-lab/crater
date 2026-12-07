// Package kthena defines the resource contract shared by deployment and workload APIs.
package kthena

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	resourcehelper "k8s.io/component-helpers/resource"

	"github.com/raids-lab/crater/pkg/utils"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
)

const (
	QueuedReplicasAnnotation = "crater.raids.io/queued-replicas"
	PausedReplicasAnnotation = "crater.raids.io/paused-replicas"
	apiVersion               = "v1alpha1"
	ManagedByLabel           = "crater.raids.io/managed-by"
	ManagedByValue           = "inference-service"
	LayoutLabel              = "crater.raids.io/inference-layout"
	NativeLayout             = "model-serving-v1"
	PodDeploymentLabel       = "crater.raids.io/inference-deployment"
	ModelURIAnnotation       = "crater.raids.io/model-uri"
	CacheURIAnnotation       = "crater.raids.io/cache-uri"
	ServingKind              = "ModelServing"
	EngineContainer          = "engine"
)

var (
	ServingGVK = schema.GroupVersionKind{Group: "workload.serving.volcano.sh", Version: apiVersion, Kind: ServingKind}
	ServerGVK  = schema.GroupVersionKind{Group: "networking.serving.volcano.sh", Version: apiVersion, Kind: "ModelServer"}
	RouteGVK   = schema.GroupVersionKind{Group: "networking.serving.volcano.sh", Version: apiVersion, Kind: "ModelRoute"}
)

func IsNative(obj *unstructured.Unstructured) bool {
	return obj.GetKind() == ServingKind && obj.GetLabels()[LayoutLabel] == NativeLayout &&
		obj.GetLabels()[ManagedByLabel] == ManagedByValue
}

// GetDeployment only returns a ModelServing managed by Crater.
func GetDeployment(ctx context.Context, c client.Reader, key client.ObjectKey) (*unstructured.Unstructured, error) {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(ServingGVK)
	if err := c.Get(ctx, key, obj); err != nil {
		return nil, err
	}
	if IsNative(obj) {
		return obj, nil
	}
	return nil, apierrors.NewNotFound(schema.GroupResource{Group: ServingGVK.Group, Resource: "modelservings"}, key.Name)
}

// ListDeployments returns managed ModelServings and propagates observation failures.
func ListDeployments(
	ctx context.Context, c client.Reader, namespace string, labels client.MatchingLabels,
) ([]unstructured.Unstructured, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(ServingGVK.GroupVersion().WithKind(ServingKind + "List"))
	if err := c.List(ctx, list, client.InNamespace(namespace), labels); err != nil {
		return nil, err
	}
	result := make([]unstructured.Unstructured, 0, len(list.Items))
	for _, obj := range list.Items {
		if IsNative(&obj) {
			result = append(result, obj)
		}
	}
	return result, nil
}

// Deployment reads actual native templates; runtime annotations contain only
// engine options not represented by Kubernetes fields.
type Deployment struct {
	Engine, ServedModel string
	Replicas, Port      int64
	Roles               []Role
}

// Role holds both the stored Pod templates and the settings displayed for the role.
type Role struct {
	Name             string         `json:"name"`
	Image            string         `json:"image"`
	Instances        int64          `json:"instances"`
	NodesPerInstance int64          `json:"nodesPerInstance"`
	TensorParallel   int64          `json:"tensorParallel"`
	Entry            corev1.PodSpec `json:"-"`
	Worker           corev1.PodSpec `json:"-"`
}

func ReadDeployment(obj *unstructured.Unstructured) (*Deployment, error) {
	roles, _, err := unstructured.NestedFieldNoCopy(obj.Object, "spec", "template", "roles")
	if err != nil {
		return nil, err
	}
	items, ok := roles.([]any)
	if !ok || len(items) == 0 {
		return nil, fmt.Errorf("serving roles missing or invalid")
	}
	annotations := obj.GetAnnotations()
	d := &Deployment{
		Engine: annotations[EngineAnnotation], ServedModel: annotations[ModelAnnotation],
		Replicas: Replicas(obj), Roles: make([]Role, 0, len(items)),
	}
	for _, raw := range items {
		role, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid role")
		}
		name, _, _ := unstructured.NestedString(role, "name")
		count, _, _ := unstructured.NestedInt64(role, "replicas")
		workers, _, _ := unstructured.NestedInt64(role, "workerReplicas")
		r := Role{Name: name, Instances: count, NodesPerInstance: workers + 1}
		port, err := readRolePod(role, "entryTemplate", &r.Entry, &r.Image, &r.TensorParallel)
		if err != nil {
			return nil, err
		}
		if workers > 0 {
			var image string
			var tensorParallel int64
			if _, err := readRolePod(role, "workerTemplate", &r.Worker, &image, &tensorParallel); err != nil {
				return nil, err
			}
		}
		if d.Port != 0 && d.Port != port {
			return nil, fmt.Errorf("serving role ports must match")
		}
		d.Port = port
		d.Roles = append(d.Roles, r)
	}
	return d, nil
}

func readRolePod(role map[string]any, key string, pod *corev1.PodSpec, image *string, parallel *int64) (int64, error) {
	raw, _, err := unstructured.NestedFieldNoCopy(role, key, "spec")
	if err != nil {
		return 0, err
	}
	spec, ok := raw.(map[string]any)
	if !ok {
		return 0, fmt.Errorf("invalid %s Pod spec", key)
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(spec, pod); err != nil {
		return 0, err
	}
	meta, _, _ := unstructured.NestedString(role, key, "metadata", "annotations", RoleConfigAnnotation)
	var config struct {
		TensorParallel int64  `json:"tensorParallel"`
		GPUModel       string `json:"gpuModel"`
	}
	if err := json.Unmarshal([]byte(meta), &config); err != nil {
		return 0, fmt.Errorf("invalid %s runtime metadata: %w", key, err)
	}
	for i := range pod.Containers {
		c := &pod.Containers[i]
		if c.Name == EngineContainer {
			*image, *parallel = c.Image, config.TensorParallel
			for _, port := range c.Ports {
				if port.Name == "http" {
					return int64(port.ContainerPort), nil
				}
			}
			return 0, nil
		}
	}
	return 0, fmt.Errorf("engine container missing")
}

func (d *Deployment) TotalResources() corev1.ResourceList {
	return utils.MultiplyResources(d.GroupResources(), d.Replicas)
}

// GroupResources returns the resources of one complete serving group.
func (d *Deployment) GroupResources() corev1.ResourceList {
	result := corev1.ResourceList{}
	for i := range d.Roles {
		r := &d.Roles[i]
		result = utils.SumResources(result, utils.MultiplyResources(PodRequests(&r.Entry), r.Instances))
		if r.NodesPerInstance > 1 {
			result = utils.SumResources(result, utils.MultiplyResources(PodRequests(&r.Worker), r.Instances*(r.NodesPerInstance-1)))
		}
	}
	return result
}

func Replicas(obj *unstructured.Unstructured) int64 {
	replicas, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	return replicas
}

// ServingPodGroups indexes exact controller UIDs for batch observations.
func ServingPodGroups(groups []scheduling.PodGroup) map[types.UID][]*scheduling.PodGroup {
	result := make(map[types.UID][]*scheduling.PodGroup)
	for i := range groups {
		group := &groups[i]
		if owner := metav1.GetControllerOfNoCopy(group); isServingController(owner) && owner.UID != "" {
			result[owner.UID] = append(result[owner.UID], group)
		}
	}
	return result
}

func isServingController(owner *metav1.OwnerReference) bool {
	return owner != nil && owner.Kind == ServingKind && owner.APIVersion == ServingGVK.GroupVersion().String()
}

func OwnsPodGroup(serving *unstructured.Unstructured, group *scheduling.PodGroup) bool {
	owner := metav1.GetControllerOfNoCopy(group)
	return isServingController(owner) && owner.UID != "" && owner.UID == serving.GetUID() &&
		group.Namespace == serving.GetNamespace() && owner.Name == serving.GetName()
}

// IsDesiredPodGroup excludes groups being removed by a pause, scale-down or deletion.
func IsDesiredPodGroup(serving *unstructured.Unstructured, group *scheduling.PodGroup) bool {
	if !OwnsPodGroup(serving, group) || !serving.GetDeletionTimestamp().IsZero() {
		return false
	}
	replicas := Replicas(serving)
	ordinal, ok := strings.CutPrefix(group.Name, serving.GetName()+"-")
	if !ok {
		return false
	}
	index, err := strconv.ParseInt(ordinal, 10, 64)
	return err == nil && index >= 0 && index < replicas
}

// PodRequests includes restartable init sidecars and Pod overhead, using the
// same peak-init versus steady-state rule as Kubernetes scheduling.
// PodConsumesResources includes allocated Pods until a terminal phase is observed.
func PodConsumesResources(pod *corev1.Pod) bool {
	return pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed &&
		(pod.Spec.NodeName != "" || pod.Status.Phase == corev1.PodRunning)
}

func PodRequests(pod *corev1.PodSpec) corev1.ResourceList {
	podCopy := pod.DeepCopy()
	for i := range podCopy.Containers {
		podCopy.Containers[i].Resources.Requests = effectiveRequests(podCopy.Containers[i].Resources)
	}
	for i := range podCopy.InitContainers {
		podCopy.InitContainers[i].Resources.Requests = effectiveRequests(podCopy.InitContainers[i].Resources)
	}
	return resourcehelper.PodRequests(&corev1.Pod{Spec: *podCopy}, resourcehelper.PodResourcesOptions{})
}
func Phase(obj *unstructured.Unstructured) string {
	if obj.GetAnnotations()[PausedReplicasAnnotation] != "" {
		return "Suspended"
	}
	if obj.GetAnnotations()[QueuedReplicasAnnotation] != "" {
		return "Prequeue"
	}
	if !IsNative(obj) {
		return ""
	}
	desired := Replicas(obj)
	available, _, _ := unstructured.NestedInt64(obj.Object, "status", "availableReplicas")
	observed, _, _ := unstructured.NestedInt64(obj.Object, "status", "observedGeneration")
	if observed < obj.GetGeneration() {
		return "Progressing"
	}
	if desired > 0 && available >= desired {
		return "Ready"
	}
	if available > 0 {
		return "Degraded"
	}
	return "Pending"
}

func effectiveRequests(resources corev1.ResourceRequirements) corev1.ResourceList {
	requests := resources.Limits.DeepCopy()
	if requests == nil {
		requests = corev1.ResourceList{}
	}
	for k, v := range resources.Requests {
		requests[k] = v.DeepCopy()
	}
	return requests
}
