package observer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOptionalMetricsDoNotCreateFaultsOrHideIdentities(t *testing.T) {
	for _, tc := range []struct{ name, vendor, metrics, health, missing string }{
		{"nvidia basic exporter", "nvidia", `DCGM_FI_DEV_GPU_TEMP{UUID="gpu-a"} 40`, "unknown", "DCGM_FI_DEV_XID_ERRORS"},
		{"xid without optional counters", "nvidia", `DCGM_FI_DEV_XID_ERRORS{UUID="gpu-a"} 0`, "no_fault_reported", "DCGM_FI_DEV_ECC_DBE_VOL_TOTAL"},
		{"fault still reported", "nvidia", `DCGM_FI_DEV_XID_ERRORS{UUID="gpu-a"} 79`, "fault_reported", "DCGM_FI_DEV_ECC_DBE_VOL_TOTAL"},
		{"ascend identity only", "ascend", `npu_chip_info_name{vdie_id="chip-a",id="0"} 1`, "unknown", "npu_chip_info_health_status"},
		{"ascend unsupported status", "ascend", `npu_chip_info_health_status{vdie_id="chip-a"} -1`, "unknown", "npu_chip_info_health_status"},
		{"ascend stale status", "ascend", `npu_chip_info_health_status{vdie_id="chip-a"} 1 1000`, "unknown", "npu_chip_info_health_status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			devices, err := ParseHealth(strings.NewReader(tc.metrics+"\n"), tc.vendor)
			if err != nil || len(devices) != 1 {
				t.Fatalf("devices=%+v err=%v", devices, err)
			}
			d := devices[0]
			if d.Health != tc.health || !slices.Contains(d.UnavailableMetrics, tc.missing) {
				t.Fatalf("unexpected optional metric result: %+v", d)
			}
		})
	}
	devices, err := ParseHealth(strings.NewReader("process_cpu_seconds_total 1\n"), "nvidia")
	if err != nil || len(devices) != 0 {
		t.Fatalf("no exposed device is a valid empty result: %+v %v", devices, err)
	}
}

func TestAbsentExporterIsUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &ClusterClient{client: server.Client(), base: server.URL, tokenPath: path}
	_, err := c.ExporterURL(context.Background(), "node-a", Exporter{Vendor: "nvidia", Namespace: "test", Selector: "app=exporter", Port: 9400})
	if !errors.Is(err, ErrExporterUnavailable) {
		t.Fatalf("expected unavailable exporter, got %v", err)
	}
}

func TestExporterDiscoverySelectsThisNodeAndTreatsAbsentNamespaceAsOptional(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/optional-ns/pods" || r.URL.Query().Get("fieldSelector") != "spec.nodeName=new-node" || r.URL.Query().Get("labelSelector") != "app=exporter" {
			t.Errorf("incorrect discovery query %s", r.URL.String())
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &ClusterClient{client: server.Client(), base: server.URL, tokenPath: path}
	_, err := c.ExporterURL(context.Background(), "new-node", Exporter{Namespace: "optional-ns", Selector: "app=exporter", Port: 9400})
	if !errors.Is(err, ErrExporterUnavailable) {
		t.Fatalf("%v", err)
	}
}
