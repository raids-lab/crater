package deviceview

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Occupancy is derived from allocations and device access, never metric values.
func assemble(n *Node, now time.Time) {
	if n.Devices == nil {
		n.Devices = []Device{}
	}
	if n.Bindings == nil {
		n.Bindings = []Binding{}
	}
	if n.Events == nil {
		n.Events = []Event{}
	}
	n.Stale = n.Stale || now.Sub(n.CollectedAt) > 90*time.Second
	n.Summary = Counts{}
	complete := occupancyComplete(n)
	classifyInventory(n)
	for i := range n.Devices {
		d := &n.Devices[i]
		if d.Evidence == nil {
			d.Evidence = []Metric{}
		}
		if d.Conditions == nil {
			d.Conditions = []Condition{}
		}
		attachOccupants(d, n.Bindings)
		d.Occupancy = "unknown"
		if !n.Stale {
			if len(d.Occupants) > 0 {
				d.Occupancy = occupancyOccupied
			} else if complete && d.Presence == "present" && d.DevicePath != "" {
				d.Occupancy = "free"
			}
		}
		d.Overlap = len(d.Occupants) > 1
		counts := deviceCounts(d)
		addCounts(&n.Summary, &counts)
	}
}

func attachOccupants(d *Device, bindings []Binding) {
	d.Bindings = []Binding{}
	d.Occupants = []Occupant{}
	groups := map[string]*Occupant{}
	for i := range bindings {
		b := &bindings[i]
		if !slices.Contains(b.DeviceIDs, d.ID) {
			continue
		}
		d.Bindings = append(d.Bindings, *b)
		key, kind := occupantKey(b)
		if key == "" {
			continue
		}
		if groups[key] == nil {
			groups[key] = &Occupant{Kind: kind}
		}
		groups[key].Bindings = append(groups[key].Bindings, *b)
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		d.Occupants = append(d.Occupants, *groups[key])
	}
}

func occupantKey(b *Binding) (key, kind string) {
	if b.Kind == "broad-device-access" || b.Kind == "auxiliary-device" || managementAccess(b) {
		return "", ""
	}
	if b.Layer == layerKubernetes {
		if allocation := allocationKey(b); allocation != "" {
			return allocation, sourceKubernetes
		}
		return "", ""
	}
	if runtime := containerRuntime(b); runtime != "" {
		id := b.ContainerID
		if id == "" {
			id = b.Container
		}
		return runtime + "/" + id, runtime
	}
	if b.Source == sourceProcess {
		if b.Scope == scopeHost {
			owner := b.LoginUID
			if owner == "" || owner == "4294967295" {
				owner = b.UID
			}
			if owner != "" {
				return "host/" + owner, scopeHost
			}
		}
		return fmt.Sprintf("process/%d", b.PID), scopeHost
	}
	return "", ""
}

func allocationKey(b *Binding) string {
	// Unassigned monitoring Pods opening device nodes do not reserve cards.
	switch {
	case b.Job != nil:
		return "job/" + b.Job.JobName
	case b.PodUID != "":
		return "pod/" + b.PodUID
	case b.Pod != "":
		return "pod/" + b.Namespace + "/" + b.Pod
	case strings.HasPrefix(b.Source, "kubelet"):
		return "allocation/" + b.Container
	default:
		return ""
	}
}

func containerRuntime(b *Binding) string {
	switch {
	case b.Source == sourcePodman || b.Scope == sourcePodman:
		return sourcePodman
	case b.Source == sourceDocker || b.Scope == sourceDocker:
		return sourceDocker
	default:
		return ""
	}
}

func managementAccess(b *Binding) bool {
	if b.Source != sourceProcess {
		return false
	}
	switch b.ProcessName {
	case "nvidia-persiste", "nvidia-persistenced", "nvidia-device-p", "nv-hostengine", "dcgm-exporter", "npu-exporter",
		"nvml-exporter", "nv-fabricmanage", "nv-fabricmanager", "gpu-feature-dis", "ix-exporter", "ix-device-plugi",
		"mt-hostengine", "mthreads-gpu-dc", "gpu-monitoring-":
		return true
	}
	return false
}

func occupancyComplete(n *Node) bool {
	for _, name := range []string{"kubelet", "processes"} {
		if n.Sources[name].Status != "ok" {
			return false
		}
	}
	// Optional runtime APIs can be absent. Actual connection/read failures still
	// prevent us from reporting a card as free. The UI reports coverage separately.
	for _, name := range []string{sourceDocker, sourcePodman} {
		s := n.Sources[name]
		optionalMissing := s.Status == statusUnavailable && s.Message == "No optional "+name+" API socket is available"
		if s.Status != "ok" && !optionalMissing {
			return false
		}
	}
	for i := range n.Bindings {
		b := &n.Bindings[i]
		if b.Kind != "broad-device-access" && b.Kind != "auxiliary-device" && b.Resolution == "unresolved" && !managementAccess(b) {
			return false
		}
	}
	return true
}

func deviceCounts(d *Device) Counts {
	if d.InventoryStatus == "unmatched" {
		return Counts{Unmatched: 1}
	}
	if d.InventoryStatus == "unclassified" {
		return Counts{Unclassified: 1}
	}
	c := Counts{Devices: 1}
	switch d.Occupancy {
	case occupancyOccupied:
		c.Occupied = 1
	case "free":
		c.Free = 1
	default:
		c.Unknown = 1
	}
	if d.Occupancy == occupancyOccupied {
		if d.Overlap {
			c.Overlap = 1
		}
		for _, o := range d.Occupants {
			switch o.Kind {
			case sourceKubernetes:
				c.Kubernetes = 1
			case sourceDocker:
				c.Docker = 1
			case sourcePodman:
				c.Podman = 1
			case scopeHost:
				c.Host = 1
			}
			for i := range o.Bindings {
				if o.Bindings[i].Crater {
					c.Crater = 1
				}
			}
		}
	}
	return c
}

func finalizeView(v *View) {
	v.Summary = Counts{}
	for i := range v.Nodes {
		addCounts(&v.Summary, &v.Nodes[i].Summary)
	}
}

func addCounts(dst, c *Counts) {
	dst.Unmatched += c.Unmatched
	dst.Unclassified += c.Unclassified
	dst.Devices += c.Devices
	dst.Occupied += c.Occupied
	dst.Free += c.Free
	dst.Unknown += c.Unknown
	dst.Kubernetes += c.Kubernetes
	dst.Crater += c.Crater
	dst.Docker += c.Docker
	dst.Podman += c.Podman
	dst.Host += c.Host
	dst.Overlap += c.Overlap
}

// Preserve raw records without adding potentially duplicate or unclassified
// PCI functions to the confirmed card total. Never pair devices by ordinal.
func classifyInventory(n *Node) {
	unlocated := map[string]bool{}
	for i := range n.Devices {
		d := &n.Devices[i]
		if d.IdentitySource == "exporter" && d.PCIAddress == "" {
			unlocated[d.Vendor] = true
		}
	}
	for i := range n.Devices {
		d := &n.Devices[i]
		d.InventoryStatus = "identified"
		// The bound MLU370 driver confirms these PCI functions are compute cards.
		if d.PCIVendorID == "0xcabc" && d.PCIDeviceID == "0x0370" && d.Driver == "cambricon-pci-drv_mlu370_pigeon" {
			d.Vendor = "cambricon"
			d.Model = "Cambricon MLU370"
		}
		if strings.HasPrefix(d.Vendor, "pci-") {
			d.InventoryStatus = "unclassified"
		} else if d.IdentitySource == "pci-location" && unlocated[d.Vendor] {
			d.InventoryStatus = "unmatched"
		}
	}
}
