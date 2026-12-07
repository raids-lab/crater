package awareness

import (
	"regexp"
	"sort"
	"strings"
)

var ascendDeviceID = regexp.MustCompile(`^Ascend(?:310P|310|910|910B)-(\d+)$`)

func Resolve(bindings []Binding, devices []Device) {
	for i := range bindings {
		b := &bindings[i]
		b.Kind = "device-binding"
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

func auxiliaryDevice(path string) bool {
	switch path {
	case "/dev/davinci_manager", "/dev/devmm_svm", "/dev/hisi_hdc", "/dev/nvidiactl", "/dev/nvidia-uvm", "/dev/nvidia-uvm-tools":
		return true
	}
	return false
}

func resolveSelector(resource, selector string, devices []Device) []string {
	vendor := ""
	if strings.Contains(resource, "nvidia") {
		vendor = "nvidia"
	}
	if strings.Contains(resource, "huawei.com/") || resource == "ascend" {
		vendor = "ascend"
	}
	if strings.HasPrefix(selector, "nvidia.com/gpu=") {
		vendor = "nvidia"
		selector = strings.TrimPrefix(selector, "nvidia.com/gpu=")
	}
	if match := ascendDeviceID.FindStringSubmatch(selector); match != nil && vendor == "ascend" {
		selector = match[1]
	}
	matches := []string{}
	for _, d := range devices {
		if vendor != "" && d.Vendor != vendor {
			continue
		}
		if selector == d.ID || selector == d.DevicePath || (vendor != "" && selector == d.Index) ||
			((vendor != "" || resource == "host-devices") && selector == "all") ||
			(resource == "device-path" && selector == "/dev") {
			matches = append(matches, d.ID)
		}
	}
	return matches
}
