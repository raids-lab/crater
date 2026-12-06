package inference

import (
	"maps"
	"slices"

	"github.com/raids-lab/crater/internal/serving"

	corev1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/internal/kthena"
)

func projectServingPod(pod *corev1.Pod) KthenaPod {
	result := KthenaPod{
		KthenaRuntimePod: kthenaRuntimePodFromPod(pod), UID: string(pod.UID), Namespace: pod.Namespace,
		NodeName: pod.Spec.NodeName, IP: pod.Status.PodIP, Phase: pod.Status.Phase,
		Resources: kthena.PodRequests(&pod.Spec), CreatedAt: pod.CreationTimestamp.Time,
		Containers: make([]KthenaContainer, 0, len(pod.Spec.Containers)+len(pod.Spec.InitContainers)),
	}
	result.Containers = appendContainerStates(result.Containers, pod.Spec.InitContainers, pod.Status.InitContainerStatuses, true)
	result.Containers = appendContainerStates(result.Containers, pod.Spec.Containers, pod.Status.ContainerStatuses, false)
	return result
}

func appendContainerStates(
	result []KthenaContainer, containers []corev1.Container, statuses []corev1.ContainerStatus, init bool,
) []KthenaContainer {
	for i := range containers {
		container := &containers[i]
		item := KthenaContainer{
			Name: container.Name, Image: container.Image, Resources: container.Resources.Requests,
			IsInitContainer: init,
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

func kthenaRuntimePodFromPod(pod *corev1.Pod) KthenaRuntimePod {
	ready := isPodReady(pod)
	stage, reason, message := runtimePodStage(pod, ready)
	return KthenaRuntimePod{
		Group:    pod.Labels[kthena.GroupLabel],
		Role:     pod.Labels[kthena.RoleLabel],
		Instance: pod.Labels["modelserving.volcano.sh/role-id"],
		Entry:    pod.Labels[kthena.EntryLabel] == kthena.EntryValue,
		Name:     pod.Name,
		Ready:    ready,
		Stage:    stage,
		Reason:   reason,
		Message:  message,
	}
}

func isPodReady(pod *corev1.Pod) bool {
	if !pod.DeletionTimestamp.IsZero() || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return false
	}
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

const (
	runtimePodBlocked     = "blocked"
	runtimePodFailed      = "failed"
	runtimePodScheduling  = "scheduling"
	runtimePodTerminating = "terminating"
)

func runtimePodStage(pod *corev1.Pod, ready bool) (stage, reason, message string) {
	switch {
	case !pod.DeletionTimestamp.IsZero():
		return runtimePodTerminating, "", ""
	case pod.Status.Phase == corev1.PodFailed:
		return runtimePodFailed, pod.Status.Reason, pod.Status.Message
	case ready:
		return "ready", "", ""
	case pod.Spec.NodeName == "":
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodScheduled && condition.Status == corev1.ConditionFalse {
				return runtimePodScheduling, condition.Reason, condition.Message
			}
		}
		return runtimePodScheduling, "", ""
	}
	for _, statuses := range [][]corev1.ContainerStatus{pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses} {
		if reason, message := blockedContainer(statuses); reason != "" {
			return runtimePodBlocked, reason, message
		}
	}
	return "starting", "", ""
}

func blockedContainer(statuses []corev1.ContainerStatus) (reason, message string) {
	for i := range statuses {
		state := &statuses[i].State
		if terminated := state.Terminated; terminated != nil && terminated.ExitCode != 0 {
			return nonEmpty(terminated.Reason, "ContainerExited"), terminated.Message
		}
		if waiting := state.Waiting; waiting != nil {
			switch waiting.Reason {
			case "", "PodInitializing", "ContainerCreating":
			default:
				return waiting.Reason, waiting.Message
			}
		}
	}
	return "", ""
}

func applyServingObservation(response *KthenaServiceResp) {
	groups, ready, active := servingRuntimeGroups(response.Roles, response.RuntimePods)
	if response.Pods != nil {
		response.RuntimeGroups = groups
	}
	if response.Phase == kthenaPhaseSuspended && len(response.RuntimePods) != 0 {
		response.Phase = kthenaPhaseStopping
	}
	if response.Phase == kthenaPhaseStopping || response.Phase == kthenaPhaseSuspended {
		ready := int64(0)
		response.ReadyReplicas = &ready
		return
	}
	response.ReadyReplicas = &ready

	if response.Access.RouteName == "" || response.Access.ServerName == "" {
		response.Diagnostics = append(response.Diagnostics, KthenaDiagnostic{
			Level:   kthenaDiagnosticLevelWarning,
			Reason:  "RoutingResourcesMissing",
			Message: "Routing resources are incomplete; retry deployment repair",
		})
		if response.Phase != "Prequeue" && response.Phase != "Deleting" {
			response.Phase = kthenaPhaseProgressing
		}
		return
	}
	response.Phase = observedServingPhase(response.Phase, response.Replicas, ready, active, response.RuntimePods)
}

func observedServingPhase(phase string, replicas, ready, active int64, pods []KthenaRuntimePod) string {
	switch phase {
	case kthenaPhaseReady, kthenaPhaseActive:
		if ready != replicas || active != replicas {
			return kthenaPhaseDegraded
		}
	case kthenaPhasePending, kthenaPhaseProgressing:
		return currentServingStartupPhase(phase, pods)
	}
	return phase
}

func currentServingStartupPhase(phase string, pods []KthenaRuntimePod) string {
	for i := range pods {
		pod := &pods[i]
		switch pod.Stage {
		case runtimePodFailed, runtimePodBlocked:
			return kthenaPhaseDegraded
		case runtimePodScheduling, runtimePodTerminating:
		default:
			phase = kthenaPhaseProgressing
		}
	}
	return phase
}

type runtimeRolePods map[string][]*KthenaRuntimePod // instance name to Pods

func servingRuntimeGroups(roles []serving.RoleSpec, pods []KthenaRuntimePod) (groups []KthenaRuntimeGroup, ready, active int64) {
	groupPods := make(map[string]map[string]runtimeRolePods)
	for i := range pods {
		pod := &pods[i]
		if groupPods[pod.Group] == nil {
			groupPods[pod.Group] = make(map[string]runtimeRolePods)
		}
		if groupPods[pod.Group][pod.Role] == nil {
			groupPods[pod.Group][pod.Role] = make(runtimeRolePods)
		}
		instances := groupPods[pod.Group][pod.Role]
		instances[pod.Instance] = append(instances[pod.Instance], pod)
	}

	groups = make([]KthenaRuntimeGroup, 0, len(groupPods))
	for _, name := range slices.Sorted(maps.Keys(groupPods)) {
		group, hasActivePods := runtimeGroup(name, roles, groupPods[name])
		if group.Ready {
			ready++
		}
		if hasActivePods {
			active++
		}
		groups = append(groups, group)
	}
	return groups, ready, active
}

func runtimeGroup(name string, roles []serving.RoleSpec, pods map[string]runtimeRolePods) (KthenaRuntimeGroup, bool) {
	group := KthenaRuntimeGroup{Name: name, Ready: name != "" && len(roles) > 0}
	var active bool
	for i := range roles {
		role := &roles[i]
		status, activeInstances := runtimeRole(role.Name, role.Instances, role.NodesPerInstance, pods[role.Name])
		group.Ready = group.Ready && status.ReadyInstances == role.Instances && activeInstances == role.Instances
		active = active || activeInstances > 0
		group.Roles = append(group.Roles, status)
		delete(pods, role.Name)
	}
	// Pods from a retired role can still be terminating after an update.
	for _, role := range slices.Sorted(maps.Keys(pods)) {
		status, activeInstances := runtimeRole(role, 0, 0, pods[role])
		group.Ready = group.Ready && activeInstances == 0
		active = active || activeInstances > 0
		group.Roles = append(group.Roles, status)
	}
	return group, active
}

func runtimeRole(name string, desired, nodes int64, pods runtimeRolePods) (role KthenaRuntimeRole, active int64) {
	role = KthenaRuntimeRole{Name: name, DesiredInstances: desired, Instances: make([]KthenaRuntimeInstance, 0, len(pods))}
	for _, name := range slices.Sorted(maps.Keys(pods)) {
		instance, hasActivePods := runtimeInstance(name, nodes, pods[name])
		if instance.Ready {
			role.ReadyInstances++
		}
		if hasActivePods {
			active++
		}
		role.Instances = append(role.Instances, instance)
	}
	return role, active
}

func runtimeInstance(name string, nodes int64, pods []*KthenaRuntimePod) (KthenaRuntimeInstance, bool) {
	instance := KthenaRuntimeInstance{Name: name, PodNames: make([]string, 0, len(pods))}
	var active, ready, entries int64
	for _, pod := range pods {
		instance.PodNames = append(instance.PodNames, pod.Name)
		if pod.Stage == runtimePodTerminating {
			continue
		}
		active++
		if pod.Entry {
			entries++
		}
		if pod.Ready {
			ready++
		}
	}
	instance.Ready = name != "" && nodes > 0 && entries == 1 && active == nodes && ready == nodes
	return instance, active > 0
}
