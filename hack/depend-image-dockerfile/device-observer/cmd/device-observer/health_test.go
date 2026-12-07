package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
)

func TestUnconfiguredExporterIsOptional(t *testing.T) {
	devices, status := collectHealth(context.Background(), nil, errors.New("no service account"), "node-a", observer.Exporter{})
	if len(devices) != 0 || status.Status != "unavailable" || status.Error != "" || status.Message == "" {
		t.Fatalf("unexpected optional source result: %+v %+v", devices, status)
	}
}

type fixtureLocator struct{ url string }

func (f fixtureLocator) ExporterURL(_ context.Context, node string, e observer.Exporter) (string, error) {
	if node != "new-node" {
		return "", fmt.Errorf("unexpected node %s", node)
	}
	if e.Vendor == "nvidia" {
		return f.url, nil
	}
	if e.Vendor == "ascend" {
		return "", errors.New("ascend source unreachable")
	}
	return "", observer.ErrExporterUnavailable
}

func localFixture(t *testing.T) (string, string) {
	t.Helper()
	root, proc := t.TempDir(), t.TempDir()
	for pci, fields := range map[string]map[string]string{
		"0000:01:00.0": {"vendor": "0x10de", "device": "0x1234", "class": "0x030200"},
		"0000:02:00.0": {"vendor": "0x19e5", "device": "0x1234", "class": "0x120000"},
	} {
		dir := filepath.Join(root, "bus/pci/devices", pci)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		for field, value := range fields {
			if err := os.WriteFile(filepath.Join(dir, field), []byte(value), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root, proc
}

func TestNewNodeDiscoversMixedDevicesAndIsolatesExporterFailure(t *testing.T) {
	root, proc := localFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `DCGM_FI_DEV_XID_ERRORS{UUID="GPU-a",gpu="0",pci_bus_id="00000000:01:00.0"} 0`)
	}))
	defer server.Close()
	devices, sources := collectDevices(context.Background(), fixtureLocator{server.URL}, nil, "new-node", "", root, proc)
	if len(devices) != 2 || sources["discovery"].Status != "ok" || sources["health/nvidia"].Status != "ok" || sources["health/ascend"].Status != "error" || sources["health"].Status != "partial" {
		t.Fatalf("%+v %+v", devices, sources)
	}
	for _, d := range devices {
		if d.Vendor == "nvidia" && (d.ID != "GPU-a" || d.Health != "no_fault_reported") {
			t.Fatalf("%+v", d)
		}
		if d.Vendor == "ascend" && (d.IdentitySource != "pci-location" || d.Health != "unknown") {
			t.Fatalf("%+v", d)
		}
	}
}

func TestLocalDiscoverySurvivesMissingKubernetesAndInvalidReload(t *testing.T) {
	root, proc := localFixture(t)
	devices, sources := collectDevices(context.Background(), nil, errors.New("no Kubernetes credentials"), "new-node", "", root, proc)
	if len(devices) != 2 || sources["discovery"].Status != "ok" || sources["health"].Status != "unavailable" {
		t.Fatalf("%+v %+v", devices, sources)
	}
	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, []byte(`{"nodes":{}}`), 0644); err != nil {
		t.Fatal(err)
	}
	devices, sources = collectDevices(context.Background(), nil, nil, "new-node", config, root, proc)
	if len(devices) != 2 || sources["configuration"].Status != "error" {
		t.Fatalf("%+v %+v", devices, sources)
	}
}
