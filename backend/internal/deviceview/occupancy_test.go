package deviceview

import (
	"fmt"
	"testing"
	"time"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
)

func observedNode() Node {
	n := Node{Node: "node", CollectedAt: time.Now(), Sources: map[string]Source{}}
	for _, name := range []string{"discovery", "processes", "kubelet", "docker"} {
		n.Sources[name] = Source{Status: "ok"}
	}
	n.Sources["podman"] = Source{Status: "unavailable", Message: "No optional podman API socket is available"}
	return n
}

func TestSharedEightCardsKeepTwoOccupantsAndNestedProcesses(t *testing.T) {
	n := observedNode()
	ids := []string{}
	for i := 0; i < 8; i++ {
		id := fmt.Sprint("gpu-", i)
		ids = append(ids, id)
		n.Devices = append(n.Devices, Device{ID: id, Presence: "present", DevicePath: "/dev/gpu0"})
	}
	for _, id := range []string{"container-a", "container-b"} {
		n.Bindings = append(n.Bindings, Binding{Source: "docker", ContainerID: id, DeviceIDs: ids}, Binding{Source: "process", Scope: "docker", ContainerID: id, PID: 123, DeviceIDs: ids})
	}
	enrich(&n, nil, nil)
	assemble(&n, time.Now())
	if n.Summary.Devices != 8 || n.Summary.Occupied != 8 || n.Summary.Overlap != 8 {
		t.Fatalf("shared physical count: %+v", n.Summary)
	}
	for _, d := range n.Devices {
		if len(d.Occupants) != 2 || len(d.Occupants[0].Bindings) != 2 {
			t.Fatalf("lost grouping: %+v", d.Occupants)
		}
	}
	s := &Service{view: &View{Nodes: []Node{n}}}
	v, err := s.View(util.JWTMessage{RolePlatform: model.RoleUser}, "")
	if err != nil || v.Summary.Occupied != 8 || v.Summary.Overlap != 8 || len(v.Nodes[0].Devices[0].Occupants) != 2 {
		t.Fatalf("redaction merged occupants: %+v %v", v, err)
	}
}

func TestOccupancyDoesNotDependOnHealthOrPCIPresence(t *testing.T) {
	n := observedNode()
	n.Devices = []Device{{ID: "uuid", Presence: "unknown"}}
	n.Bindings = []Binding{{Source: "docker", ContainerID: "a", DeviceIDs: []string{"uuid"}}}
	assemble(&n, time.Now())
	if n.Summary.Occupied != 1 {
		t.Fatalf("allocation lost without metrics: %+v", n.Summary)
	}
	n.CollectedAt = time.Now().Add(-2 * time.Minute)
	assemble(&n, time.Now())
	if n.Summary.Unknown != 1 || n.Summary.Occupied != 0 {
		t.Fatalf("stale allocation asserted current: %+v", n.Summary)
	}
}

func TestOptionalAbsenceAndReadFailuresHaveDifferentCoverage(t *testing.T) {
	n := observedNode()
	n.Devices = []Device{{ID: "uuid", Presence: "present", DevicePath: "/dev/gpu0"}}
	assemble(&n, time.Now())
	if n.Summary.Free != 1 {
		t.Fatalf("absent optional API blocks observations: %+v", n.Summary)
	}
	n.Sources["docker"] = Source{Status: "unavailable", Message: "connection refused"}
	assemble(&n, time.Now())
	if n.Summary.Unknown != 1 {
		t.Fatalf("failed runtime hidden: %+v", n.Summary)
	}
	n.Sources["docker"] = Source{Status: "ok"}
	n.Bindings = []Binding{{Source: "docker", Kind: "device-binding", Resolution: "unresolved"}}
	assemble(&n, time.Now())
	if n.Summary.Unknown != 1 {
		t.Fatalf("unresolved binding treated as free: %+v", n.Summary)
	}
}

func TestUnmatchedIdentitiesDoNotInflateCardCount(t *testing.T) {
	n := observedNode()
	n.Devices = []Device{
		{ID: "uuid-a", Vendor: "metax", Model: "MXC500", IdentitySource: "exporter"},
		{ID: "uuid-b", Vendor: "metax", Model: "MXC500", IdentitySource: "exporter"},
		{ID: "pci-a", Vendor: "metax", IdentitySource: "pci-location", PCIAddress: "0000:08:00.0"},
		{ID: "pci-b", Vendor: "metax", IdentitySource: "pci-location", PCIAddress: "0000:18:00.0"},
		{ID: "pci-other", Vendor: "pci-8086", IdentitySource: "pci-location"},
	}
	assemble(&n, time.Now())
	if n.Summary.Devices != 2 || n.Summary.Unmatched != 2 || n.Summary.Unclassified != 1 || len(n.Devices) != 5 {
		t.Fatalf("ambiguous identities counted as physical cards: %+v", n)
	}
}

func TestManagementAccessIsEvidenceNotWorkloadOccupancy(t *testing.T) {
	n := observedNode()
	n.Devices = []Device{{ID: "uuid", Presence: "present", DevicePath: "/dev/gpu0"}}
	n.Bindings = []Binding{
		{Source: "process", Kind: "management-access", Layer: 4, PodUID: "monitoring", DeviceIDs: []string{"uuid"}},
		{Source: "process", Kind: "management-access", Resolution: "unresolved"},
	}
	assemble(&n, time.Now())
	if n.Summary.Free != 1 || n.Summary.Occupied != 0 || len(n.Devices[0].Bindings) != 1 {
		t.Fatalf("management access counted as a workload or discarded: %+v", n)
	}
	n.Bindings = append(n.Bindings, Binding{Source: "kubelet", Layer: 4, PodUID: "workload", DeviceIDs: []string{"uuid"}})
	assemble(&n, time.Now())
	if n.Summary.Kubernetes != 1 || n.Summary.Overlap != 0 {
		t.Fatalf("management access changed the actual Kubernetes allocation: %+v", n.Summary)
	}
}

func TestKnownComputeDriverKeepsCardButMissingAccessPathStaysUnknown(t *testing.T) {
	n := observedNode()
	n.Devices = []Device{{ID: "pci-mlu", Vendor: "pci-cabc", PCIVendorID: "0xcabc", PCIDeviceID: "0x0370", Driver: "cambricon-pci-drv_mlu370_pigeon", Presence: "present"}}
	assemble(&n, time.Now())
	if n.Summary.Devices != 1 || n.Summary.Unknown != 1 || n.Summary.Unclassified != 0 {
		t.Fatalf("compute PCI record misclassified: %+v", n.Summary)
	}
}
