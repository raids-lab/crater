package reservation

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
)

// buildView accepts only an unambiguous one-device/one-card pool. It deliberately
// does not guess how shared, virtual, or unrecognized plugin IDs map to cards.
func buildView(in Input, namespace string) (View, error) {
	v := View{Cards: map[string]Card{}, Targets: map[string]bool{}, Business: map[string]bool{}, Held: map[string]string{}, Unavailable: map[string]string{}, RetiredPods: map[string]bool{}}
	v.Warnings = append(v.Warnings, in.Warnings...)
	raw, err := buildPool(in, &v)
	if err != nil {
		return v, err
	}
	byPod := map[string]core.Pod{}
	containers := map[string]bool{}
	var signature []string
	for _, p := range in.Pods {
		if p.Spec.NodeName != in.Node.Name {
			return v, fmt.Errorf("Pod list includes another node")
		}
		byPod[podKey(p)] = p
		for _, statuses := range [][]core.ContainerStatus{p.Status.ContainerStatuses, p.Status.InitContainerStatuses, p.Status.EphemeralContainerStatuses} {
			for _, s := range statuses {
				_, id, ok := strings.Cut(s.ContainerID, "://")
				if ok && id != "" {
					containers[id] = true
				}
			}
		}
		if ownedPod(p, in.Node, namespace) {
			if err := validateOwned(p); err != nil {
				return v, err
			}
			if !v.Resources[p.Annotations[ResourceAnnotation]] {
				return v, fmt.Errorf("reservation resource %s is absent from the current device pool", p.Annotations[ResourceAnnotation])
			}
			v.Owned = append(v.Owned, p)
		}
		if ownedPod(p, in.Node, namespace) || podUsesResources(p, v.Resources) {
			signature = append(signature, fmt.Sprintf("%s/%s/%s/%v", podKey(p), p.UID, p.Status.Phase, p.DeletionTimestamp))
		}
	}
	actual := map[string]int{}
	cardOwner := map[string]string{}
	for _, b := range in.Bindings {
		key := b.Namespace + "/" + b.Pod
		p, exists := byPod[key]
		for _, selector := range b.Selectors {
			id, tracked := raw[b.Resource+"\x00"+selector]
			if !tracked {
				if !v.Resources[b.Resource] {
					continue
				}
				id = resolveAssigned(b.Resource, selector, in.Devices)
				v.Unavailable[id] = b.Resource
				v.Warnings = append(v.Warnings, fmt.Sprintf("assigned %s device %s is outside the healthy pool", b.Resource, selector))
				if exists && ownedPod(p, in.Node, namespace) {
					v.RetiredPods[p.Name] = true
				}
			}
			actual[key+"\x00"+b.Container+"\x00"+b.Resource]++
			signature = append(signature, key+"/"+b.Container+"/"+b.Resource+"/"+selector)
			if owner := cardOwner[id]; owner != "" && owner != key {
				return v, fmt.Errorf("device %s has multiple Kubernetes allocations", id)
			}
			cardOwner[id] = key
			if !exists || p.DeletionTimestamp != nil || terminated(p) {
				if tracked {
					v.InFlight = append(v.InFlight, "releasing "+key)
				}
				if !exists || !ownedPod(p, in.Node, namespace) {
					v.Business[id] = true
				}
			} else if ownedPod(p, in.Node, namespace) {
				if p.Annotations[ResourceAnnotation] != b.Resource || b.Container != "hold" || len(b.Selectors) != 1 {
					return v, fmt.Errorf("reservation Pod %s has unexpected actual allocation", p.Name)
				}
				if tracked {
					v.Held[id] = p.Name
				}
			} else {
				v.Business[id] = true
			}
		}
	}
	for _, p := range in.Pods {
		if ownedPod(p, in.Node, namespace) || terminated(p) {
			continue
		}
		for _, c := range append(append([]core.Container{}, p.Spec.Containers...), p.Spec.InitContainers...) {
			if completedInit(p, c.Name) {
				continue
			}
			requests := c.Resources.Requests.DeepCopy()
			if requests == nil {
				requests = core.ResourceList{}
			}
			for r, q := range c.Resources.Limits {
				if _, exists := requests[r]; !exists {
					requests[r] = q
				}
			}
			for r, q := range requests {
				if !v.Resources[string(r)] {
					continue
				}
				key := podKey(p) + "\x00" + c.Name + "\x00" + string(r)
				if int64(actual[key]) != q.Value() || p.DeletionTimestamp != nil {
					v.InFlight = append(v.InFlight, podKey(p)+"/"+c.Name)
				}
			}
		}
	}
	// A host may expose graphics devices without advertising any accelerator to
	// kubelet (for example a Jetson desktop). There is no resource to reserve.
	if len(v.Resources) == 0 {
		return v, nil
	}
	ext := append([]observer.Binding(nil), in.External...)
	observer.Resolve(ext, in.Devices)
	conflicts := map[string]bool{}
	for _, b := range ext {
		if b.Kind == "broad-device-access" || b.Kind == "auxiliary-device" || managementProcess(b) || containers[b.ContainerID] || b.Scope == "kubernetes" {
			continue
		}
		if b.Source == "process" && b.Scope != "host" && b.Scope != "docker" && b.Scope != "podman" {
			v.Warnings = append(v.Warnings, fmt.Sprintf("process %d has unknown container scope", b.PID))
			continue
		}
		if b.Resolution != "resolved" || len(b.DeviceIDs) == 0 {
			v.Warnings = append(v.Warnings, fmt.Sprintf("%s device binding is incomplete; reserving only identified cards", b.Source))
		}
		for _, id := range b.DeviceIDs {
			if _, exists := v.Cards[id]; !exists {
				v.Warnings = append(v.Warnings, fmt.Sprintf("external device %s has no allocatable device-plugin mapping", id))
				continue
			}
			if v.Business[id] {
				conflicts[id] = true
			} else {
				v.Targets[id] = true
			}
		}
	}
	v.Conflicts = keys(conflicts)
	sort.Slice(v.Owned, func(i, j int) bool { return v.Owned[i].Name < v.Owned[j].Name })
	sort.Strings(signature)
	encoded, err := json.Marshal([]any{signature, v.Targets, v.Cards})
	v.Signature = string(encoded)
	return v, err
}

func podUsesResources(p core.Pod, supported map[string]bool) bool {
	for _, c := range append(append([]core.Container{}, p.Spec.Containers...), p.Spec.InitContainers...) {
		for _, resources := range []core.ResourceList{c.Resources.Requests, c.Resources.Limits} {
			for name := range resources {
				if supported[string(name)] {
					return true
				}
			}
		}
	}
	return false
}

func completedInit(p core.Pod, name string) bool {
	for _, s := range p.Status.InitContainerStatuses {
		if s.Name == name && s.State.Terminated != nil && s.State.Terminated.ExitCode == 0 {
			return true
		}
	}
	return false
}

func managementProcess(b observer.Binding) bool {
	if b.Source != "process" {
		return false
	}
	// Same management processes excluded by the existing device-view occupancy
	// model. /proc/comm truncates several of these executable names to 15 bytes.
	switch b.ProcessName {
	case "nvidia-persiste", "nvidia-persistenced", "nvidia-device-p", "nv-hostengine", "dcgm-exporter", "npu-exporter",
		"nvml-exporter", "nv-fabricmanage", "nv-fabricmanager", "gpu-feature-dis", "ix-exporter", "ix-device-plugi", "mt-hostengine", "mthreads-gpu-dc", "gpu-monitoring-", "nvidia-smi", "npu-smi":
		return true
	}
	return false
}
