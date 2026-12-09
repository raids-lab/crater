package observer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVendorIdentityAndHealth(t *testing.T) {
	tests := []struct{ vendor, input, id, path, health string }{
		{"iluvatar", `ix_xid_errors{uuid="GPU-iv-a",gpu="2",name="Iluvatar BI-V150"} 0`, "GPU-iv-a", "/dev/iluvatar2", "no_fault_reported"},
		{"iluvatar", `ix_ecc_dbe_vol_status{uuid="GPU-iv-a",gpu="2",name="Iluvatar BI-V150"} 1`, "GPU-iv-a", "/dev/iluvatar2", "fault_reported"},
		{"mthreads", `DCGM_FI_DEV_XID_ERRORS{UUID="mt-a",gpu="0",device="mtgpu0",modelName="MTT S4000"} 0`, "mt-a", "/dev/mtgpu.0", "no_fault_reported"},
		{"metax", "mx_gpu_state{uuid=\"GPU-mx-a\",deviceId=\"1\",modelName=\"MXC500\"} 1\nmx_ras_status{uuid=\"GPU-mx-a\",deviceId=\"1\",modelName=\"MXC500\",register_name=\"PCIE reg0\"} 53248", "GPU-mx-a", "", "no_fault_reported"},
		{"metax", `mx_gpu_state{uuid="GPU-mx-a",deviceId="1",modelName="MXC500",unavailable_reason="lost"} 0`, "GPU-mx-a", "", "fault_reported"},
	}
	for _, tt := range tests {
		t.Run(tt.vendor+tt.health, func(t *testing.T) {
			d, err := ParseHealth(strings.NewReader(tt.input+"\n"), tt.vendor)
			if err != nil || len(d) != 1 {
				t.Fatalf("%+v %v", d, err)
			}
			if d[0].ID != tt.id || d[0].DevicePath != tt.path || d[0].Health != tt.health {
				t.Fatalf("%+v", d[0])
			}
		})
	}
}

func TestIluvatarReplicaIDsResolveToPhysicalDevices(t *testing.T) {
	const id = "GPU-5020332b-19bd-52dd-9a9c-00496701884f"
	devices := []Device{{ID: id, Vendor: "iluvatar", Index: "0", DevicePath: "/dev/iluvatar0"}, {ID: "GPU-nvidia", Vendor: "nvidia"}}
	for _, tt := range []struct {
		resource, selector string
		resolved           bool
	}{
		{"iluvatar.com/gpu", id + "::0", true},
		{"iluvatar.com/gpu", id + "::1", true},
		{"iluvatar.com/gpu", id, true},
		{"iluvatar.com/gpu", "GPU-unknown::0", false},
		{"iluvatar.com/gpu", id + "::-1", false},
		{"iluvatar.com/gpu", id + "::x", false},
		{"iluvatar.com/gpu", id + "::0::1", false},
		{"nvidia.com/gpu", "GPU-nvidia::0", false},
	} {
		t.Run(tt.resource+"/"+tt.selector, func(t *testing.T) {
			bindings := []Binding{{Source: "kubelet", Resource: tt.resource, Selectors: []string{tt.selector}}}
			Resolve(bindings, devices)
			b := bindings[0]
			if (b.Resolution == "resolved") != tt.resolved || b.Selectors[0] != tt.selector {
				t.Fatalf("incorrect resolution or modified plugin selector: %+v", b)
			}
			if tt.resolved && (len(b.DeviceIDs) != 1 || b.DeviceIDs[0] != id) {
				t.Fatalf("incorrect physical device: %+v", b)
			}
		})
	}
}

func TestTegraIdentityDoesNotImplyHealth(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{"firmware/devicetree/base/model": "NVIDIA Jetson AGX Orin Developer Kit\x00", "firmware/devicetree/base/serial-number": "123\x00", "class/thermal/thermal_zone0/type": "gpu-thermal\n", "class/thermal/thermal_zone0/temp": "40531\n", "class/devfreq/17000000.gpu/present": ""}
	for path, data := range files {
		target := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	d, err := ReadTegra(root)
	if err != nil || len(d) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	if d[0].ID != "TEGRA-123-gpu" || d[0].Health != "unknown" || d[0].Evidence[0].Value != 40.531 {
		t.Fatalf("%+v", d[0])
	}
}

func TestMThreadsPathMapping(t *testing.T) {
	root := t.TempDir()
	pci := filepath.Join(root, "devices/pci0000:0c/0000:0d:00.0")
	for _, dir := range []string{filepath.Join(pci, "drm/card1"), filepath.Join(pci, "drm/renderD128"), filepath.Join(root, "class/misc/mtgpu.0")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(pci, filepath.Join(root, "class/misc/mtgpu.0/device")); err != nil {
		t.Fatal(err)
	}
	devices := []Device{{Vendor: "mthreads", ID: "mt-a", Index: "0", DevicePath: "/dev/mtgpu.0"}}
	if err := EnrichMThreads(root, devices); err != nil {
		t.Fatal(err)
	}
	bindings := []Binding{{Resource: "device-path", Selectors: []string{"/dev/dri/renderD128"}}}
	Resolve(bindings, devices)
	if devices[0].PCIAddress != "0000:0d:00.0" || bindings[0].Resolution != "resolved" || bindings[0].DeviceIDs[0] != "mt-a" {
		t.Fatalf("%+v %+v", devices, bindings)
	}
}

func TestAscendPartialLabelsKeepModel(t *testing.T) {
	input := "npu_chip_info_name{vdie_id=\"chip-a\",id=\"0\",name=\"910B\"} 1\nnpu_chip_info_health_status{vdie_id=\"chip-a\",id=\"0\",model_name=\"910B3-Ascend-V1\"} 1\n"
	devices, err := ParseHealth(strings.NewReader(input), "ascend")
	if err != nil || len(devices) != 1 || devices[0].Model != "910B3-Ascend-V1" {
		t.Fatalf("%+v %v", devices, err)
	}
}
