package observer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func inventoryFixture(t *testing.T) (*Inventory, string, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "sys")
	if err := os.MkdirAll(filepath.Join(root, "bus/pci/devices/0000:01:00.0"), 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "inventory.json")
	i, err := OpenInventory(path, "node-a")
	if err != nil {
		t.Fatal(err)
	}
	return i, root, path
}

func inventorySample(at time.Time, status string, devices ...Device) *Snapshot {
	return &Snapshot{Node: "node-a", CollectedAt: at, Sources: map[string]Source{"health": {Status: status}}, Devices: devices, Bindings: []Binding{}}
}

func knownGPU() Device {
	return Device{ID: "GPU-a", Vendor: "nvidia", Index: "0", PCIAddress: "0000:01:00.0", Health: "no_fault_reported", Evidence: []Metric{{Name: "DCGM_FI_DEV_XID_ERRORS", Value: 0}}}
}

func TestInventoryDistinguishesMissingMetricsSourceAndPCI(t *testing.T) {
	i, sysfs, path := inventoryFixture(t)
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	s := inventorySample(at, "ok", knownGPU())
	if err := i.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	if s.Devices[0].Presence != "present" {
		t.Fatalf("%+v", s.Devices[0])
	}

	s = inventorySample(at.Add(time.Minute), "ok")
	if err := i.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	d := s.Devices[0]
	if d.Observation != "not_reporting" || d.Presence != "present" || d.Health != "unknown" || !d.LastSeen.Equal(at) {
		t.Fatalf("%+v", d)
	}

	// A restart must not erase the missing device or its previous evidence.
	i, err := OpenInventory(path, "node-a")
	if err != nil {
		t.Fatal(err)
	}
	s = inventorySample(at.Add(2*time.Minute), "error")
	if err := i.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	d = s.Devices[0]
	if d.Observation != "source_unavailable" || d.Presence != "present" || d.Health != "unknown" {
		t.Fatalf("%+v", d)
	}

	if err := os.Remove(filepath.Join(sysfs, "bus/pci/devices/0000:01:00.0")); err != nil {
		t.Fatal(err)
	}
	s = inventorySample(at.Add(3*time.Minute), "error")
	s.Bindings = []Binding{{Source: "kubelet", Pod: "job-a", Resource: "nvidia.com/gpu", Selectors: []string{"GPU-a"}}}
	if err := i.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	if s.Devices[0].Presence != "missing" {
		t.Fatalf("%+v", s.Devices[0])
	}
	found := false
	for _, e := range s.Events {
		if e.Code == "presence_changed" && e.Detail == "present -> missing" {
			found = len(e.Bindings) == 1 && e.Bindings[0].Pod == "job-a"
		}
	}
	if !found {
		t.Fatalf("missing event and owner evidence: %+v", s.Events)
	}

	if err := os.Mkdir(filepath.Join(sysfs, "bus/pci/devices/0000:01:00.0"), 0755); err != nil {
		t.Fatal(err)
	}
	s = inventorySample(at.Add(4*time.Minute), "ok", knownGPU())
	if err := i.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	if s.Devices[0].Observation != "reporting" || s.Devices[0].Presence != "present" || !s.Devices[0].FirstSeen.Equal(at) {
		t.Fatalf("%+v", s.Devices[0])
	}
	if len(s.Events) < 8 {
		t.Fatal("transition history was lost")
	}
}

func TestInventoryDoesNotCallUnreadableSysfsMissing(t *testing.T) {
	i, _, _ := inventoryFixture(t)
	s := inventorySample(time.Now(), "ok", knownGPU())
	if err := i.Reconcile(s, filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Fatal(err)
	}
	if s.Devices[0].Presence != "unknown" || s.Sources["presence"].Status != "error" {
		t.Fatalf("%+v", s)
	}
}

func TestInventoryCounterHistoryAndRestartDeduplication(t *testing.T) {
	i, sysfs, path := inventoryFixture(t)
	at := time.Now()
	observe := func(inventory *Inventory, n float64) *Snapshot {
		t.Helper()
		d := knownGPU()
		d.Evidence = append(d.Evidence, Metric{Name: "DCGM_FI_DEV_PCIE_REPLAY_COUNTER", Value: n})
		s := inventorySample(at, "ok", d)
		if err := inventory.Reconcile(s, sysfs); err != nil {
			t.Fatal(err)
		}
		at = at.Add(30 * time.Second)
		return s
	}
	s := observe(i, 20)
	n := len(s.Events)
	i, err := OpenInventory(path, "node-a")
	if err != nil {
		t.Fatal(err)
	}
	s = observe(i, 20)
	if len(s.Events) != n {
		t.Fatal("unchanged counter was reported as a new event after restart")
	}
	s = observe(i, 25)
	e := s.Events[len(s.Events)-1]
	if e.Code != "counter_increased" || *e.PreviousValue != 20 || *e.Value != 25 {
		t.Fatalf("%+v", e)
	}
	s = observe(i, 0)
	e = s.Events[len(s.Events)-1]
	if e.Code != "counter_reset" || e.Severity != "info" {
		t.Fatalf("%+v", e)
	}
}

func TestInventoryStartsEmptyAndRejectsCorruptOrForeignState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory.json")
	i, err := OpenInventory(path, "node-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(i.state.Devices) != 0 || len(i.state.Events) != 0 {
		t.Fatalf("%+v %v", i, err)
	}
	if err := i.save(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenInventory(path, "node-b"); err == nil {
		t.Fatal("accepted another node's inventory")
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenInventory(path, "node-a"); err == nil {
		t.Fatal("corrupt state silently replaced")
	}
}

func TestReplacementDoesNotResolveOldAndNewCardsToOneIndex(t *testing.T) {
	old := knownGPU()
	old.Observation = "not_reporting"
	current := knownGPU()
	current.ID, current.Observation = "GPU-new", "reporting"
	bindings := []Binding{{Resource: "nvidia", Selectors: []string{"0"}}, {Resource: "nvidia", Selectors: []string{"GPU-a"}}}
	Resolve(bindings, []Device{old, current})
	if len(bindings[0].DeviceIDs) != 1 || bindings[0].DeviceIDs[0] != "GPU-new" || bindings[1].DeviceIDs[0] != "GPU-a" {
		t.Fatalf("%+v", bindings)
	}
}

func TestNewFaultSignalsAndHistoricalSemantics(t *testing.T) {
	for _, tc := range []struct{ name, health, kind string }{
		{"DCGM_FI_DEV_ROW_REMAP_FAILURE", "fault_reported", "current_status"},
		{"DCGM_FI_DEV_RETIRED_PENDING", "warning_reported", "current_status"},
		{"DCGM_FI_DEV_ECC_DBE_AGG_TOTAL", "fault_reported", "cumulative_counter"},
		{"DCGM_FI_DEV_PCIE_REPLAY_COUNTER", "warning_reported", "cumulative_counter"},
		{"DCGM_FI_DEV_NVLINK_CRC_DATA_ERROR_COUNT_TOTAL", "warning_reported", "cumulative_counter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			devices, err := ParseHealth(strings.NewReader(tc.name+"{UUID=\"GPU-a\",gpu=\"0\"} 1\n"), "nvidia")
			if err != nil {
				t.Fatal(err)
			}
			d := devices[0]
			if d.Health != tc.health || len(d.Conditions) != 1 || d.Conditions[0].Kind != tc.kind {
				t.Fatalf("%+v", d)
			}
		})
	}
}

func TestClearedErrorIsInformationalAndKeepsOriginalEvidence(t *testing.T) {
	i, sysfs, _ := inventoryFixture(t)
	at := time.Now().UTC()
	d := knownGPU()
	d.Evidence = []Metric{{Name: "DCGM_FI_DEV_XID_ERRORS", Value: 31, Labels: map[string]string{"err_msg": "GPU memory page fault"}, SampleTime: &at}}
	s := inventorySample(at, "ok", d)
	if err := i.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	d.Evidence = []Metric{{Name: "DCGM_FI_DEV_XID_ERRORS", Value: 0}}
	s = inventorySample(at.Add(time.Second), "ok", d)
	if err := i.Reconcile(s, sysfs); err != nil {
		t.Fatal(err)
	}
	e := s.Events[len(s.Events)-1]
	if e.Code != "error_evidence_cleared" || e.Severity != "info" {
		t.Fatalf("%+v", e)
	}
	for _, e := range s.Events {
		if e.Code == "error_evidence_observed" && e.Labels["err_msg"] == "GPU memory page fault" && e.SampleTime.Equal(at) {
			return
		}
	}
	t.Fatal("original error details missing from history")
}
