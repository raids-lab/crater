package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.yaml.in/yaml/v2"
)

func TestChartUsesObserverReleaseImagesAndValidTimeout(t *testing.T) {
	root := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(root, "..", "..", "..", "charts", "crater", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Images struct {
			DeviceObserver struct{ Repository, Tag string } `yaml:"deviceObserver"`
		}
		Observer struct {
			Reservations struct{ Image, Interval, Settle, Timeout string }
		} `yaml:"deviceObserver"`
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	image := values.Images.DeviceObserver
	if image.Repository != "ghcr.io/raids-lab/crater-device-observer" || image.Tag != "latest" {
		t.Fatal("chart must default to the latest Observer release image")
	}
	reservations := values.Observer.Reservations
	if reservations.Image != "registry.aliyuncs.com/google_containers/pause:3.10" {
		t.Fatal("chart must use the public reservation image")
	}
	interval, e1 := time.ParseDuration(reservations.Interval)
	settle, e2 := time.ParseDuration(reservations.Settle)
	timeout, e3 := time.ParseDuration(reservations.Timeout)
	if e1 != nil || e2 != nil || e3 != nil || interval <= 0 || settle < interval || timeout <= settle {
		t.Fatal("invalid chart reservation timing")
	}
}
