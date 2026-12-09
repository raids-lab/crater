package observer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcessFileAccessAndUserAttribution(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"1/ns", "42/ns", "42/fd"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{"passwd": "alice:x:1001:1001::/home/alice:/bin/sh\n", "42/status": "Name:\tpython\nUid:\t1001\t1001\t1001\t1001\n", "42/cgroup": "0::/user.slice/user-1001.slice/session-2.scope\n", "42/loginuid": "1001", "42/stat": "42 (python with spaces) S " + strings.Repeat("0 ", 18) + "123 0"}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"1/ns/mnt": "mnt:[7]", "42/ns/mnt": "mnt:[7]", "42/fd/5": "/dev/nvidia0", "42/fd/6": "/dev/nvidiactl", "42/fd/7": "/dev/nvidia-caps/nvidia-cap2", "42/fd/8": "/dev/nvidia-modeset"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	b, err := ProcessBindings(context.Background(), root, filepath.Join(root, "passwd"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 1 || b[0].PID != 42 || b[0].RunAs != "alice" || b[0].LoginUser != "alice" || b[0].Scope != "host" || len(b[0].Selectors) != 1 {
		t.Fatalf("bad process binding: %+v", b)
	}
	Resolve(b, []Device{{ID: "uuid-a", Vendor: "nvidia", DevicePath: "/dev/nvidia0"}})
	if b[0].Kind != "device-open" || len(b[0].DeviceIDs) != 1 || b[0].DeviceIDs[0] != "uuid-a" {
		t.Fatalf("file access mislabeled or unresolved: %+v", b)
	}
	if err := os.WriteFile(filepath.Join(root, "42/status"), []byte("Name:\tpython\nUid:\t1001\t0\t0\t0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	b, err = ProcessBindings(context.Background(), root, filepath.Join(root, "passwd"))
	if err != nil || len(b) != 1 || b[0].UID != "1001" || b[0].EffectiveUID != "0" || b[0].RunAs != "uid:0" || b[0].LoginUser != "alice" {
		t.Fatalf("effective identity confused with login identity: %+v %v", b, err)
	}
}

func TestContainerProcessNotCountedAsBareHost(t *testing.T) {
	id := strings.Repeat("a", 64)
	scope, container, pod := processScope("0::/kubepods.slice/kubepods-pod12345678_abcd_abcd_abcd_123456789abc.slice/cri-containerd-"+id+".scope", false)
	if scope != "kubernetes" || container != id || pod != "12345678-abcd-abcd-abcd-123456789abc" {
		t.Fatalf("unexpected association: %s %s %s", scope, container, pod)
	}
	scope, container, _ = processScope("0::/system.slice/docker-"+id+".scope", false)
	if scope != "docker" || container != id {
		t.Fatal("Docker process classified as bare host")
	}
}

func TestManagementAccessKeepsPhysicalDeviceEvidence(t *testing.T) {
	bindings := []Binding{
		{Source: "process", ProcessName: "nv-fabricmanage", Resource: "device-path", Selectors: []string{"/dev/nvidia0"}},
		{Source: "process", ProcessName: "nvidia-smi", Resource: "device-path", Selectors: []string{"/dev/nvidia0"}},
		{Source: "process", ProcessName: "npu-smi", Resource: "device-path", Selectors: []string{"/dev/nvidia0"}},
		{Source: "docker", ProcessName: "nvidia-smi", Resource: "device-path", Selectors: []string{"/dev/nvidia0"}},
	}
	Resolve(bindings, []Device{{ID: "gpu", DevicePath: "/dev/nvidia0"}})
	for i, want := range []string{ManagementAccessKind, ManagementAccessKind, ManagementAccessKind, "device-binding"} {
		b := &bindings[i]
		if b.Kind != want || len(b.DeviceIDs) != 1 || b.DeviceIDs[0] != "gpu" {
			t.Fatalf("binding %d: expected %s mapped to gpu, got %+v", i, want, b)
		}
	}
}

func TestPodmanProcessesAreNotCountedAsBareHost(t *testing.T) {
	id := strings.Repeat("b", 64)
	for _, cgroup := range []string{
		"0::/machine.slice/libpod-" + id + ".scope",
		"0::/user.slice/user-1001.slice/user@1001.service/user.slice/libpod-" + id + ".scope",
		"0::/libpod_parent/libpod/" + id,
	} {
		scope, container, pod := processScope(cgroup, true)
		if scope != "podman" || container != id || pod != "" {
			t.Fatalf("Podman association lost: %s %s %s", scope, container, pod)
		}
	}
}
