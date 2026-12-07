package observer

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

func sameLocation(a, b Device) bool {
	if a.Vendor != b.Vendor {
		return false
	}
	if a.PCIAddress != "" && b.PCIAddress != "" {
		return a.PCIAddress == b.PCIAddress
	}
	paths := append(append([]string{}, a.DevicePaths...), a.DevicePath)
	for _, p := range paths {
		if p != "" && (p == b.DevicePath || slices.Contains(b.DevicePaths, p)) {
			return true
		}
	}
	return false
}

// MergeDiscoveredDevices merges exact stable IDs and replaces provisional PCI
// records with exporter identities. Distinct chip IDs sharing a PCI stay distinct.
func MergeDiscoveredDevices(input []Device) []Device {
	byID := map[string]Device{}
	for _, d := range input {
		if old, ok := byID[d.ID]; ok {
			if old.IdentitySource == "exporter" {
				mergeIdentity(&old, d)
				d = old
			} else {
				mergeIdentity(&d, old)
			}
		}
		byID[d.ID] = d
	}
	for id, local := range byID {
		if local.IdentitySource != "pci-location" {
			continue
		}
		var matches []string
		for stableID, d := range byID {
			if d.IdentitySource != "pci-location" && sameLocation(local, d) {
				matches = append(matches, stableID)
			}
		}
		for _, stableID := range matches {
			d := byID[stableID]
			base := local
			if len(matches) > 1 {
				// A PCI function can contain multiple chips. Its device nodes
				// cannot all be assigned to each chip.
				base.DevicePath, base.DevicePaths, base.Index = "", nil, ""
			} else if !slices.Contains(d.Aliases, id) {
				d.Aliases = append(d.Aliases, id)
			}
			mergeIdentity(&d, base)
			byID[stableID] = d
		}
		if len(matches) > 0 {
			delete(byID, id)
		}
	}
	out := make([]Device, 0, len(byID))
	for _, d := range byID {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// reconcileLocations promotes a previously seen location without discarding its
// history. A stable identity absent from current sources stays unconfirmed even
// when hardware remains at its old PCI address.
func (i *Inventory) reconcileLocations(s *Snapshot, previous map[string]Device) {
	for oldID, old := range previous {
		if old.IdentitySource != "pci-location" {
			continue
		}
		var matches []int
		var ids []string
		for n, d := range s.Devices {
			if d.IdentitySource != "pci-location" && sameLocation(old, d) {
				matches = append(matches, n)
				ids = append(ids, d.ID)
			}
		}
		if len(matches) == 0 {
			continue
		}
		delete(previous, oldID)
		for _, n := range matches {
			d := &s.Devices[n]
			// FirstSeen starts with the stable identity. The earlier PCI
			// observation is not proof that it was the same physical hardware.
			if len(matches) == 1 && !slices.Contains(d.Aliases, oldID) {
				d.Aliases = append(d.Aliases, oldID)
			}
		}
		// Keep the original event identity: the previous observation only
		// established a location. Record the later resolution explicitly.
		i.addEvent(s, Event{Code: "device_identity_resolved", Severity: "info", Detail: fmt.Sprintf("PCI location %s now reports identities %v; earlier observations remain location-scoped", oldID, ids)})
	}
	current := s.Devices[:0]
	for _, d := range s.Devices {
		keep := true
		if d.IdentitySource == "pci-location" {
			for _, old := range previous {
				if old.IdentitySource != "pci-location" && sameLocation(d, old) {
					keep = false
					break
				}
			}
		}
		if keep {
			current = append(current, d)
		}
	}
	s.Devices = current
}

func deviceSource(s *Snapshot, d Device) Source {
	if d.IdentitySource == "pci-location" || d.IdentitySource == "driver" || d.IdentitySource == "device-tree" || strings.HasPrefix(d.ID, "TEGRA-") {
		return s.Sources["discovery"]
	}
	if source, ok := s.Sources["health/"+d.Vendor]; ok {
		return source
	}
	return s.Sources["health"]
}
