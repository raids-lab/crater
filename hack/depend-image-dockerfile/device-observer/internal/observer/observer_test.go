package observer

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	podresources "k8s.io/kubelet/pkg/apis/podresources/v1"
)

func TestHealthEvidence(t *testing.T) {
	tests := []struct {
		name, input, vendor, state string
		count                      int
	}{
		{"xid", `DCGM_FI_DEV_XID_ERRORS{UUID="GPU-a",gpu="1",device="nvidia1",pci_bus_id="00000000:05:00.0",err_msg="GPU has fallen off the bus"} 79`, "nvidia", "fault_reported", 1},
		{"no xid", `DCGM_FI_DEV_XID_ERRORS{UUID="GPU-a",gpu="0"} 0`, "nvidia", "no_fault_reported", 1},
		{"temperature does not prove health", `DCGM_FI_DEV_GPU_TEMP{UUID="GPU-a",gpu="0"} 36`, "nvidia", "unknown", 1},
		{"sentinel", `DCGM_FI_DEV_XID_ERRORS{UUID="GPU-a",gpu="0"} 9223372036854775794`, "nvidia", "unknown", 1},
		{"ascend healthy", `npu_chip_info_health_status{vdie_id="chip-a",id="0"} 1`, "ascend", "reported_healthy", 1},
		{"ascend unhealthy", `npu_chip_info_health_status{vdie_id="chip-a",id="0"} 0`, "ascend", "fault_reported", 1},
		{"ascend unavailable", `npu_chip_info_health_status{vdie_id="chip-a",id="0"} -1`, "ascend", "unknown", 1},
		{"stale", `npu_chip_info_health_status{vdie_id="chip-a",id="0"} 1 1000`, "ascend", "unknown", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := ParseHealth(strings.NewReader(tt.input+"\n"), tt.vendor)
			if err != nil || len(d) != tt.count || d[0].Health != tt.state {
				t.Fatalf("devices=%+v err=%v", d, err)
			}
		})
	}
	input := "npu_chip_info_health_status{vdie_id=\"chip-a\",id=\"0\",pcie_bus_info=\"0000:01:00.0\"} 1\nnpu_chip_info_health_status{vdie_id=\"chip-b\",id=\"1\",pcie_bus_info=\"0000:01:00.0\"} 1\n"
	d, err := ParseHealth(strings.NewReader(input), "ascend")
	if err != nil || len(d) != 2 {
		t.Fatalf("chips sharing PCI address were merged: %+v %v", d, err)
	}
	d, err = ParseHealth(strings.NewReader("DCGM_FI_DEV_GPU_UTIL{UUID=\"GPU-a\"} 0\n"), "nvidia")
	if err != nil || len(d) != 1 || d[0].Health != "unknown" || len(d[0].Evidence) != 0 || len(d[0].UnavailableMetrics) == 0 {
		t.Fatalf("identity must remain available without treating activity as health: %+v %v", d, err)
	}
}

func TestBindingResolution(t *testing.T) {
	devices := []Device{{ID: "GPU-a", Vendor: "nvidia", Index: "0", DevicePath: "/dev/nvidia0"}, {ID: "chip-a", Vendor: "ascend", Index: "0", DevicePath: "/dev/davinci0"}}
	bindings := []Binding{
		{Resource: "nvidia.com/gpu", Selectors: []string{"GPU-a"}},
		{Resource: "huawei.com/Ascend310P", Selectors: []string{"Ascend310P-0"}},
		{Resource: "nvidia", Selectors: []string{"count:1"}},
		{Resource: "nvidia", Selectors: []string{"all"}},
		{Resource: "device-path", Selectors: []string{"/dev/davinci0"}},
		{Resource: "nvidia", Selectors: []string{"GPU-a", "GPU-missing"}},
		{Resource: "nvidia.com/gpu", Selectors: []string{"GPU-a::replica-1"}},
	}
	Resolve(bindings, devices)
	for i, want := range []string{"resolved", "resolved", "unresolved", "resolved", "resolved", "partial", "unresolved"} {
		if bindings[i].Resolution != want {
			t.Errorf("%d: %+v", i, bindings[i])
		}
	}
	if len(bindings[3].DeviceIDs) != 1 || bindings[3].DeviceIDs[0] != "GPU-a" {
		t.Fatal("all crossed vendor boundary")
	}
}

func TestDockerSocketBindings(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.51"})
	})
	mux.HandleFunc("GET /v1.51/containers/json", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]string{{"Id": "running"}, {"Id": "stopped"}})
	})
	mux.HandleFunc("GET /v1.51/containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		c := containerInspect{ID: r.PathValue("id"), Name: "/fixture"}
		c.State.Running = c.ID == "running"
		c.HostConfig.DeviceRequests = []deviceRequest{{Driver: "nvidia", DeviceIDs: []string{"GPU-a"}}}
		c.Config.Env = []string{"SECRET_TOKEN=not-collected"}
		json.NewEncoder(w).Encode(c)
	})
	server := &http.Server{Handler: mux}
	go server.Serve(listener)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	bindings, count, runtime, err := runtimeBindings(ctx, socket, "docker")
	if err != nil || runtime != "docker" || count != 2 || len(bindings) != 1 || bindings[0].Selectors[0] != "GPU-a" {
		t.Fatalf("%+v count=%d err=%v", bindings, count, err)
	}
	data, _ := json.Marshal(bindings)
	if strings.Contains(string(data), "SECRET_TOKEN") {
		t.Fatal("leaked environment")
	}
	if _, _, _, err := runtimeBindings(ctx, filepath.Join(t.TempDir(), "absent"), "docker"); err == nil {
		t.Fatal("missing daemon must report error")
	}
}

type fakePodResources struct {
	podresources.UnimplementedPodResourcesListerServer
}

func (fakePodResources) List(context.Context, *podresources.ListPodResourcesRequest) (*podresources.ListPodResourcesResponse, error) {
	return &podresources.ListPodResourcesResponse{PodResources: []*podresources.PodResources{{Name: "pod-a", Namespace: "test", Containers: []*podresources.ContainerResources{{Name: "worker", Devices: []*podresources.ContainerDevices{{ResourceName: "nvidia.com/gpu", DeviceIds: []string{"GPU-actual"}}}}}}}}, nil
}
func TestKubeletActualAllocation(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "kubelet.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	podresources.RegisterPodResourcesListerServer(server, fakePodResources{})
	go server.Serve(listener)
	defer server.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	b, err := KubeletBindings(ctx, socket)
	if err != nil || len(b) != 1 || b[0].Selectors[0] != "GPU-actual" || b[0].Pod != "pod-a" {
		t.Fatalf("%+v %v", b, err)
	}
}

func TestControlDevicesAndBroadAccessAreDistinct(t *testing.T) {
	devices := []Device{{ID: "chip-a", Vendor: "ascend", Index: "0", DevicePath: "/dev/davinci0"}}
	bindings := []Binding{
		{Resource: "device-path", Selectors: []string{"/dev/davinci_manager"}, DeviceIDs: []string{}},
		{Resource: "host-devices", Selectors: []string{"all"}, DeviceIDs: []string{}},
		{Resource: "device-path", Selectors: []string{"/dev/davinci0"}, DeviceIDs: []string{}},
	}
	Resolve(bindings, devices)
	if bindings[0].Kind != "auxiliary-device" || bindings[0].Resolution != "not-applicable" || len(bindings[0].DeviceIDs) != 0 {
		t.Fatalf("control device became card allocation: %+v", bindings[0])
	}
	if bindings[1].Kind != "broad-device-access" || bindings[2].Kind != "device-binding" {
		t.Fatal("broad access conflated with explicit binding")
	}
}
