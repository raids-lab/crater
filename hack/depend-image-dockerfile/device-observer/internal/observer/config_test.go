package observer

import (
	"path/filepath"
	"testing"
)

func TestSharedExporterDefaultsAndOverrides(t *testing.T) {
	rules, err := ExporterConfig("")
	if err != nil || len(rules) != 5 {
		t.Fatalf("%+v %v", rules, err)
	}
	root := t.TempDir()
	path := filepath.Join(root, "config.json")
	writeFixture(t, root, "config.json", `{"exporters":[{"vendor":"nvidia","namespace":"custom","port":9401},{"vendor":"ascend","disabled":true}]}`)
	rules, err = ExporterConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rules {
		if r.Vendor == "nvidia" && (r.Namespace != "custom" || r.Port != 9401 || r.Selector != "app=nvidia-dcgm-exporter") {
			t.Fatalf("%+v", r)
		}
		if r.Vendor == "ascend" && !r.Disabled {
			t.Fatalf("%+v", r)
		}
	}
	// A changed file is used by the next collection, without restarting.
	writeFixture(t, root, "config.json", `{"exporters":[{"vendor":"nvidia","port":9500}]}`)
	rules, err = ExporterConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rules {
		if r.Vendor == "nvidia" && r.Port != 9500 {
			t.Fatalf("stale rule: %+v", r)
		}
	}
}

func TestExporterConfigRejectsInvalidOrOldNodeTable(t *testing.T) {
	for _, config := range []string{`{"nodes":{"node":{}}}`, `{"exporters":[{"vendor":"unknown"}]}`, `{"exporters":[{"vendor":"nvidia","port":-1}]}`, `{"exporters":[{"vendor":"nvidia"},{"vendor":"nvidia"}]}`, `{} {}`, `{`} {
		root := t.TempDir()
		writeFixture(t, root, "config.json", config)
		if _, err := ExporterConfig(filepath.Join(root, "config.json")); err == nil {
			t.Fatalf("accepted %s", config)
		}
	}
}
