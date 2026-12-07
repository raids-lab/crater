package observer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Reconcile retains previously seen devices when an exporter drops them or fails.
// PCI presence is independent of the exporter's ability to query a device.
func (i *Inventory) Reconcile(s *Snapshot, sysfs string) error {
	previous := make(map[string]Device, len(i.state.Devices))
	for _, d := range i.state.Devices {
		if managementDisplay(d.PCIVendorID, d.PCIDeviceID) {
			continue
		}
		previous[d.ID] = d
	}
	i.reconcileLocations(s, previous)
	seen := make(map[string]bool, len(s.Devices))
	devices := make([]Device, 0, len(previous)+len(s.Devices))
	for _, d := range s.Devices {
		seen[d.ID] = true
		old, exists := previous[d.ID]
		if exists {
			mergeIdentity(&d, old)
			d.FirstSeen = old.FirstSeen
			if d.HealthObservedAt == nil && len(d.Evidence) == 0 && d.IdentitySource != "device-tree" {
				d.Evidence, d.HealthObservedAt = old.Evidence, old.HealthObservedAt
				if d.HealthObservedAt == nil && len(old.Evidence) > 0 {
					at := old.LastSeen
					d.HealthObservedAt = &at
				}
			}
		} else {
			d.FirstSeen = s.CollectedAt
		}
		d.LastSeen, d.Observation = s.CollectedAt, "reporting"
		devices = append(devices, d)
	}
	for id, old := range previous {
		if seen[id] {
			continue
		}
		d := old
		d.Health, d.Conditions = "unknown", []Condition{}
		if !strings.HasPrefix(d.ID, "TEGRA-") {
			d.UnavailableMetrics = unavailableHealthMetrics(d.Vendor, nil, s.CollectedAt)
		}
		d.Observation = "source_unavailable"
		if deviceSource(s, d).Status == "ok" {
			d.Observation = "not_reporting"
		}
		devices = append(devices, d)
	}
	entries, err := os.ReadDir(filepath.Join(sysfs, "bus/pci/devices"))
	pci := map[string]bool{}
	for _, e := range entries {
		pci[normalizePCI(e.Name())] = true
	}
	s.Sources["presence"] = Source{Status: "ok", CollectedAt: s.CollectedAt}
	if err != nil {
		s.Sources["presence"] = Source{Status: "error", Error: err.Error(), CollectedAt: s.CollectedAt}
	}
	for n := range devices {
		d := &devices[n]
		d.Presence = "unknown"
		if d.PCIAddress != "" && err == nil {
			d.Presence = "missing"
			if pci[normalizePCI(d.PCIAddress)] {
				d.Presence = "present"
			}
		}
		if strings.HasPrefix(d.ID, "TEGRA-") {
			// Read the parent first so an absent sysfs mount is not a missing GPU.
			paths, readErr := os.ReadDir(filepath.Join(sysfs, "class/devfreq"))
			if readErr == nil {
				d.Presence = "missing"
				for _, p := range paths {
					if p.Name() == "17000000.gpu" {
						d.Presence = "present"
					}
				}
			} else {
				s.Sources["presence"] = Source{Status: "error", Error: readErr.Error(), CollectedAt: s.CollectedAt}
			}
		}
		if d.Presence != "unknown" {
			src := s.Sources["presence"]
			src.Records++
			s.Sources["presence"] = src
		}
		if d.Observation != "reporting" {
			d.Conditions = append(d.Conditions, Condition{Code: d.Observation, Severity: "warning", Kind: "observation", Detail: "Device identity retained from inventory; current health is unknown"})
		}
		if d.Presence == "missing" {
			d.Health = "unknown"
			d.Conditions = append(d.Conditions, Condition{Code: "device_missing", Severity: "error", Kind: "observation", Detail: "Previously known device is absent from host sysfs enumeration"})
		}
	}
	sort.Slice(devices, func(a, b int) bool { return devices[a].ID < devices[b].ID })
	s.Devices = devices
	Resolve(s.Bindings, devices)
	Resolve(s.Reservations, devices)
	for _, d := range devices {
		i.deviceEvents(s, previous[d.ID], d)
	}
	healthSource := s.Sources["health"].Status
	if healthSource != i.state.HealthSource {
		severity, detail := "info", fmt.Sprintf("%s -> %s", i.state.HealthSource, healthSource)
		if healthSource != "ok" {
			severity = "warning"
		}
		if text := s.Sources["health"].Error; text != "" {
			detail += ": " + text
		}
		i.addEvent(s, Event{Code: "health_source_changed", Severity: severity, Detail: detail})
	}
	i.state.Devices, i.state.HealthSource = devices, healthSource
	s.Events = append([]Event{}, i.state.Events...)
	return i.save()
}
