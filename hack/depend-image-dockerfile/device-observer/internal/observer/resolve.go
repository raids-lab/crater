package observer

import (
	"regexp"
	"slices"
	"sort"
	"strings"
)

// ManagementAccessKind records device access that does not establish workload occupancy.
const ManagementAccessKind = "management-access"

var ascendDeviceID = regexp.MustCompile(`^Ascend(?:310P|310|910|910B)-(\d+)$`)
var iluvatarReplicaID = regexp.MustCompile(`^(GPU-[^:]+)::[0-9]+$`)

func Resolve(bindings []Binding, devices []Device) {
	for i := range bindings {
		b := &bindings[i]
		b.Kind = "device-binding"
		if b.Source == "process" {
			b.Kind = "device-open"
			if isManagementProcess(b.ProcessName) {
				b.Kind = ManagementAccessKind
			}
		}
		if b.Resource == "host-devices" || (b.Resource == "device-path" && len(b.Selectors) == 1 && b.Selectors[0] == "/dev") {
			b.Kind = "broad-device-access"
		}
		if b.Resource == "device-path" && len(b.Selectors) == 1 && auxiliaryDevice(b.Selectors[0]) {
			b.Kind = "auxiliary-device"
			b.Resolution = "not-applicable"
			continue
		}
		found := map[string]bool{}
		unresolved := false
		for _, s := range b.Selectors {
			if b.Resource == "device-path" && auxiliaryDevice(s) {
				continue
			}
			matches := resolveSelector(b.Resource, s, devices)
			if len(matches) == 0 {
				unresolved = true
			}
			for _, id := range matches {
				found[id] = true
			}
		}
		b.DeviceIDs = []string{}
		for id := range found {
			b.DeviceIDs = append(b.DeviceIDs, id)
		}
		sort.Strings(b.DeviceIDs)
		b.Resolution = "resolved"
		if unresolved || len(b.Selectors) == 0 {
			b.Resolution = "unresolved"
			if len(found) > 0 {
				b.Resolution = "partial"
			}
		}
	}
}

func isManagementProcess(name string) bool {
	// Linux exposes a short process name, which may be truncated to 15 bytes.
	switch name {
	case "nvidia-persiste", "nvidia-persistenced", "nvidia-device-p", "nv-hostengine", "dcgm-exporter", "npu-exporter",
		"nvml-exporter", "nv-fabricmanage", "nv-fabricmanager", "gpu-feature-dis", "ix-exporter", "ix-device-plugi",
		"mt-hostengine", "mthreads-gpu-dc", "gpu-monitoring-", "nvidia-smi", "npu-smi":
		return true
	}
	return false
}

func auxiliaryDevice(path string) bool {
	switch path {
	case "/dev/davinci_manager", "/dev/devmm_svm", "/dev/hisi_hdc", "/dev/nvidiactl", "/dev/nvidia-uvm", "/dev/nvidia-uvm-tools", "/dev/nvidia-modeset", "/dev/itrctl", "/dev/itrlink", "/dev/mxcd":
		return true
	// NVIDIA's global MIG configuration and monitoring capabilities do not
	// identify a compute device. Per-instance capability nodes stay observable.
	case "/dev/nvidia-caps/nvidia-cap1", "/dev/nvidia-caps/nvidia-cap2":
		return true
	}
	return false
}

func resolveSelector(resource, selector string, devices []Device) []string {
	vendor := resourceVendor(resource)
	if strings.HasPrefix(selector, "nvidia.com/gpu=") {
		vendor = "nvidia"
		selector = strings.TrimPrefix(selector, "nvidia.com/gpu=")
	}
	if match := ascendDeviceID.FindStringSubmatch(selector); match != nil && vendor == "ascend" {
		selector = match[1]
	}
	// The Iluvatar plugin appends a replica ordinal even with replicas=1.
	// Resolve the physical device while retaining the original binding selector.
	if vendor == "iluvatar" {
		if match := iluvatarReplicaID.FindStringSubmatch(selector); match != nil {
			selector = match[1]
		}
	}
	matches := []string{}
	current := []string{}
	// Stable IDs take precedence over historical PCI aliases.
	for _, d := range devices {
		if (vendor == "" || d.Vendor == vendor) && selector == d.ID {
			return []string{d.ID}
		}
	}
	for _, d := range devices {
		if vendor != "" && d.Vendor != vendor {
			continue
		}
		if slices.Contains(d.Aliases, selector) || selector == d.DevicePath || slices.Contains(d.DevicePaths, selector) || (vendor != "" && selector == d.Index) ||
			((vendor != "" || resource == "host-devices") && selector == "all") ||
			(resource == "device-path" && selector == "/dev") {
			matches = append(matches, d.ID)
			if d.Observation == "reporting" || d.Observation == "" {
				current = append(current, d.ID)
			}
		}
	}
	if len(current) > 0 {
		if len(current) > 1 && selector != "all" && selector != "/dev" {
			return nil
		}
		return current
	}
	// Retained identities may share an index after a replacement. Do not guess.
	if len(matches) > 1 && selector != "all" && selector != "/dev" {
		return nil
	}
	return matches
}
