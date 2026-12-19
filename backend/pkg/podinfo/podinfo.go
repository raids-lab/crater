// Package podinfo projects the Pod fields used by runtime and job tools.
package podinfo

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
)

// Container exposes state and requests without returning the container spec.
type Container struct {
	Name            string                `json:"name"`
	Image           string                `json:"image"`
	State           corev1.ContainerState `json:"state"`
	Resources       corev1.ResourceList   `json:"resources,omitempty"`
	Ready           bool                  `json:"ready"`
	RestartCount    int32                 `json:"restartCount"`
	Node            string                `json:"node,omitempty"`
	IsInitContainer bool                  `json:"isInitContainer"`
}

func Ready(pod *corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func Containers(pod *corev1.Pod) []Container {
	result := make([]Container, 0, len(pod.Spec.Containers)+len(pod.Spec.InitContainers))
	result = appendStates(result, pod.Spec.InitContainers, pod.Status.InitContainerStatuses, pod.Spec.NodeName, true)
	return appendStates(result, pod.Spec.Containers, pod.Status.ContainerStatuses, pod.Spec.NodeName, false)
}

func appendStates(
	result []Container, containers []corev1.Container, statuses []corev1.ContainerStatus, node string, init bool,
) []Container {
	for i := range containers {
		container := &containers[i]
		item := Container{
			Name: container.Name, Image: container.Image, Resources: container.Resources.Requests,
			Node: node, IsInitContainer: init,
		}
		if index := slices.IndexFunc(statuses, func(status corev1.ContainerStatus) bool { return status.Name == container.Name }); index >= 0 {
			status := &statuses[index]
			item.State, item.Ready, item.RestartCount = *status.State.DeepCopy(), status.Ready, status.RestartCount
			if item.State.Terminated != nil {
				item.State.Terminated.ContainerID = ""
			}
		} else {
			item.State.Waiting = &corev1.ContainerStateWaiting{}
		}
		result = append(result, item)
	}
	return result
}
