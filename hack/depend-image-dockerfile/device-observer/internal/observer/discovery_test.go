package observer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeFixture(t *testing.T, root, path, value string) {
	t.Helper()
	path = filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0644); err != nil {
		t.Fatal(err)
	}
}

func pciFixture(t *testing.T, root, address, vendor, class string) {
	t.Helper()
	for field, value := range map[string]string{"vendor": vendor, "class": class, "device": "0x1234"} {
		writeFixture(t, root, "bus/pci/devices/"+address+"/"+field, value)
	}
}

func TestDiscoveryWithoutExporterAndMultipleVendors(t *testing.T) {
	root, proc := t.TempDir(), t.TempDir()
	pciFixture(t, root, "0000:01:00.0", "0x10de", "0x030200")
	pciFixture(t, root, "0000:01:00.1", "0x10de", "0x040300") // audio
	pciFixture(t, root, "0000:02:00.0", "0x19e5", "0x120000")
	pciFixture(t, root, "0000:03:00.0", "0x19e5", "0x020000") // NIC
	pciFixture(t, root, "0000:04:00.0", "0x1234", "0x030000") // unknown vendor
	if err := os.Symlink("/sys/bus/pci/drivers/nvidia", filepath.Join(root, "bus/pci/devices/0000:01:00.0/driver")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "bus/pci/devices/0000:01:00.0/drm/renderD128/uevent", "DEVNAME=dri/renderD128\n")
	if err := os.MkdirAll(filepath.Join(root, "class/drm"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "bus/pci/devices/0000:01:00.0/drm/renderD128"), filepath.Join(root, "class/drm/renderD128")); err != nil {
		t.Fatal(err)
	}
	devices, err := DiscoverDevices(context.Background(), "new-node", root, proc)
	if err != nil || len(devices) != 3 {
		t.Fatalf("%+v %v", devices, err)
	}
	d := devices[0]
	if d.ID != "PCI-new-node-0000:01:00.0" || d.IdentitySource != "pci-location" || d.Driver != "nvidia" || d.Index != "" || d.Health != "unknown" || !slices.Contains(d.DevicePaths, "/dev/dri/renderD128") {
		t.Fatalf("%+v", d)
	}
	if devices[1].Vendor != "ascend" || devices[2].Vendor != "pci-1234" {
		t.Fatalf("%+v", devices)
	}
	bindings := []Binding{{Resource: "device-path", Selectors: []string{"/dev/dri/renderD128"}}}
	Resolve(bindings, devices)
	if bindings[0].Resolution != "resolved" || bindings[0].DeviceIDs[0] != d.ID {
		t.Fatalf("%+v", bindings)
	}
}

func TestDiscoveryNVIDIAUUIDComesFromDriverWithoutExporter(t *testing.T) {
	root, proc := t.TempDir(), t.TempDir()
	pciFixture(t, root, "0000:01:00.0", "0x10de", "0x030200")
	writeFixture(t, proc, "driver/nvidia/gpus/0000:01:00.0/information", "Model: NVIDIA GPU\nGPU UUID: GPU-real\nDevice Minor: 3\n")
	devices, err := DiscoverDevices(context.Background(), "node", root, proc)
	if err != nil || len(devices) != 1 {
		t.Fatalf("%+v %v", devices, err)
	}
	d := devices[0]
	if d.ID != "GPU-real" || d.IdentitySource != "driver" || d.DevicePath != "/dev/nvidia3" || d.Index != "" || d.Health != "unknown" {
		t.Fatalf("%+v", d)
	}
}

func TestDiscoveryRetainsOtherDevicesWhenOnePCIEntryIsInvalid(t *testing.T) {
	root := t.TempDir()
	pciFixture(t, root, "0000:01:00.0", "0x10de", "invalid")
	pciFixture(t, root, "0000:02:00.0", "0x19e5", "0x120000")
	devices, err := DiscoverDevices(context.Background(), "node", root, t.TempDir())
	if err == nil || len(devices) != 1 || devices[0].Vendor != "ascend" {
		t.Fatalf("%+v %v", devices, err)
	}
}

func TestTegraDiscoveredAutomatically(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bus/pci/devices"), 0755); err != nil {
		t.Fatal(err)
	}
	for path, value := range map[string]string{"firmware/devicetree/base/model": "NVIDIA Jetson AGX Orin", "firmware/devicetree/base/serial-number": "abc", "class/devfreq/17000000.gpu/present": ""} {
		writeFixture(t, root, path, value)
	}
	devices, err := DiscoverDevices(context.Background(), "node", root, t.TempDir())
	if err != nil || len(devices) != 1 || devices[0].ID != "TEGRA-abc-gpu" || devices[0].IdentitySource != "device-tree" {
		t.Fatalf("%+v %v", devices, err)
	}
}

func TestDiscoverySkipsManagementDisplaysAndClassFiles(t *testing.T) {
	root := t.TempDir()
	for i, pair := range [][2]string{{"0x102b", "0x0534"}, {"0x1a03", "0x2000"}, {"0x19e5", "0x1711"}, {"0x102b", "0x0536"}} {
		address := []string{"0000:01:00.0", "0000:02:00.0", "0000:03:00.0", "0000:05:00.0"}[i]
		pciFixture(t, root, address, pair[0], "0x030000")
		writeFixture(t, root, "bus/pci/devices/"+address+"/device", pair[1])
	}
	pciFixture(t, root, "0000:04:00.0", "0x10de", "0x030200")
	writeFixture(t, root, "class/drm/version", "drm 1.1.0")
	devices, err := DiscoverDevices(context.Background(), "node", root, t.TempDir())
	if err != nil || len(devices) != 1 || devices[0].Vendor != "nvidia" {
		t.Fatalf("%+v %v", devices, err)
	}
}

func TestIluvatarDriverMinorResolvesExporterIdentity(t *testing.T) {
	root := t.TempDir()
	pciFixture(t, root, "0000:10:00.0", "0x1e3e", "0x120000")
	writeFixture(t, root, "bus/pci/devices/0000:10:00.0/minor", "3")
	writeFixture(t, root, "class/iluvatar-sys/iluvatar3/dev", "508:3")
	devices, err := DiscoverDevices(context.Background(), "node", root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	devices = MergeDiscoveredDevices(append(devices, Device{ID: "GPU-uuid", Vendor: "iluvatar", DevicePath: "/dev/iluvatar3", IdentitySource: "exporter"}))
	if len(devices) != 1 || devices[0].ID != "GPU-uuid" || devices[0].PCIAddress != "0000:10:00.0" {
		t.Fatalf("duplicate physical card: %+v", devices)
	}
}
