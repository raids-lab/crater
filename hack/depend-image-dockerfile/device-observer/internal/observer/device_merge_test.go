package observer

import (
	"slices"
	"testing"
	"time"
)

func locationDevice() Device {
	return Device{ID: "PCI-node-a-0000:01:00.0", IdentitySource: "pci-location", Vendor: "nvidia", PCIAddress: "0000:01:00.0", Driver: "nvidia", DevicePaths: []string{"/dev/dri/renderD128"}, Health: "unknown", Evidence: []Metric{}}
}

func TestLocationPromotionAndExporterLossAcrossRestart(t *testing.T) {
	inventory, sysfs, path := inventoryFixture(t)
	at := time.Now().UTC()
	local := locationDevice()
	first := inventorySample(at, "unavailable", local)
	first.Sources["discovery"] = Source{Status: "ok"}
	if err := inventory.Reconcile(first, sysfs); err != nil {
		t.Fatal(err)
	}
	n := len(first.Events)
	stable := knownGPU()
	stable.IdentitySource = "exporter"
	stable.HealthObservedAt = &at
	current := MergeDiscoveredDevices([]Device{local, stable})
	if len(current) != 1 || current[0].ID != "GPU-a" || current[0].Driver != "nvidia" {
		t.Fatalf("%+v", current)
	}
	second := inventorySample(at.Add(time.Second), "ok", current...)
	if err := inventory.Reconcile(second, sysfs); err != nil {
		t.Fatal(err)
	}
	if len(second.Devices) != 1 || len(second.Events) <= n || !slices.Contains(second.Devices[0].Aliases, local.ID) {
		t.Fatalf("%+v", second)
	}
	// Earlier events keep their location identity rather than fabricating UUID history.
	if second.Events[0].DeviceID != local.ID {
		t.Fatal("rewrote historical identity")
	}
	inventory, err := OpenInventory(path, "node-a")
	if err != nil {
		t.Fatal(err)
	}
	third := inventorySample(at.Add(2*time.Second), "unavailable", local)
	third.Sources["health/nvidia"] = Source{Status: "unavailable"}
	third.Sources["discovery"] = Source{Status: "ok"}
	if err := inventory.Reconcile(third, sysfs); err != nil {
		t.Fatal(err)
	}
	if len(third.Devices) != 1 {
		t.Fatalf("duplicated location: %+v", third.Devices)
	}
	d := third.Devices[0]
	if d.ID != "GPU-a" || d.Health != "unknown" || d.Observation != "source_unavailable" || d.Presence != "present" || len(d.Evidence) == 0 {
		t.Fatalf("%+v", d)
	}
}

func TestMultiChipPCIHasDistinctIdentitiesAndNoGuessedPath(t *testing.T) {
	local := locationDevice()
	a, b := knownGPU(), knownGPU()
	a.IdentitySource, b.IdentitySource = "exporter", "exporter"
	a.ID, b.ID = "chip-a", "chip-b"
	current := MergeDiscoveredDevices([]Device{local, a, b})
	if len(current) != 2 || len(current[0].DevicePaths) != 0 || len(current[1].Aliases) != 0 {
		t.Fatalf("%+v", current)
	}
	bindings := []Binding{{Resource: "nvidia", Selectors: []string{"0"}}}
	Resolve(bindings, current)
	if bindings[0].Resolution != "unresolved" {
		t.Fatalf("ambiguous chip index: %+v", bindings)
	}
}

func TestDriverIdentityAndOptionalHealthMerge(t *testing.T) {
	inventory, sysfs, _ := inventoryFixture(t)
	at := time.Now().UTC()
	local := locationDevice()
	local.ID, local.IdentitySource = "GPU-a", "driver"
	health := knownGPU()
	health.IdentitySource, health.HealthObservedAt = "exporter", &at
	devices := MergeDiscoveredDevices([]Device{local, health})
	if len(devices) != 1 || devices[0].Health != "no_fault_reported" || devices[0].Driver != "nvidia" {
		t.Fatalf("%+v", devices)
	}
	if err := inventory.Reconcile(inventorySample(at, "ok", devices...), sysfs); err != nil {
		t.Fatal(err)
	}
	s := inventorySample(at.Add(time.Second), "unavailable", local)
	if err := inventory.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	d := s.Devices[0]
	if d.Health != "unknown" || d.Observation != "reporting" || d.HealthObservedAt == nil || !d.HealthObservedAt.Equal(at) {
		t.Fatalf("stale health shown as current: %+v", d)
	}
}

func TestMixedVendorsHaveIndependentSourceStatus(t *testing.T) {
	inventory, sysfs, _ := inventoryFixture(t)
	at := time.Now()
	nvidia := knownGPU()
	ascend := Device{ID: "chip-a", Vendor: "ascend", IdentitySource: "exporter", Health: "reported_healthy"}
	if err := inventory.Reconcile(inventorySample(at, "ok", nvidia, ascend), sysfs); err != nil {
		t.Fatal(err)
	}
	s := inventorySample(at.Add(time.Second), "partial")
	s.Sources["health/nvidia"] = Source{Status: "ok"}
	s.Sources["health/ascend"] = Source{Status: "unavailable"}
	if err := inventory.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	for _, d := range s.Devices {
		if d.Vendor == "nvidia" && d.Observation != "not_reporting" {
			t.Fatalf("%+v", d)
		}
		if d.Vendor == "ascend" && d.Observation != "source_unavailable" {
			t.Fatalf("%+v", d)
		}
	}
}
