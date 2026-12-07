package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v2"
)

// Catch the release regression that left the chart on v1.2.0 after the image
// fixes. Read only the observer section; do not emit unrelated chart values.
func TestChartUsesCurrentObserverVersionAndValidTimeout(t *testing.T) {
	root := filepath.Join("..", "..")
	version, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "..", "..", "..", "charts", "crater", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Observer struct {
			Image        struct{ Repository, Tag string }
			Reservations struct{ Image, Interval, Settle, Timeout string }
		} `yaml:"deviceObserver"`
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	o := values.Observer
	if o.Image.Tag != strings.TrimSpace(string(version)) {
		t.Fatalf("chart observer tag %s differs from VERSION %s", o.Image.Tag, version)
	}
	if o.Image.Repository != "ghcr.io/raids-lab/crater-device-observer" || o.Reservations.Image != "registry.aliyuncs.com/google_containers/pause:3.10" {
		t.Fatal("observer and reservation images must use the release repositories")
	}
	interval, e1 := time.ParseDuration(o.Reservations.Interval)
	settle, e2 := time.ParseDuration(o.Reservations.Settle)
	timeout, e3 := time.ParseDuration(o.Reservations.Timeout)
	if e1 != nil || e2 != nil || e3 != nil || interval <= 0 || settle < interval || timeout <= settle {
		t.Fatal("invalid chart reservation timing")
	}
}
