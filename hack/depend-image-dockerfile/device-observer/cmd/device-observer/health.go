package main

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
)

type exporterLocator interface {
	ExporterURL(context.Context, string, observer.Exporter) (string, error)
}

func collectHealth(ctx context.Context, cluster exporterLocator, discoveryErr error, node string, exporter observer.Exporter) ([]observer.Device, observer.Source) {
	var devices []observer.Device
	var err error
	switch {
	case exporter.Disabled || exporter.Vendor == "":
		status := source(0, nil)
		status.Status, status.Message = "unavailable", "Optional health exporter is disabled"
		return devices, status
	case discoveryErr != nil:
		err = discoveryErr
	default:
		var endpoint string
		endpoint, err = cluster.ExporterURL(ctx, node, exporter)
		if err == nil {
			devices, err = observer.ReadExporter(ctx, endpoint, exporter.Vendor)
		}
	}
	status := source(len(devices), err)
	if errors.Is(err, observer.ErrExporterUnavailable) || (err == nil && len(devices) == 0) {
		status.Status, status.Error = "unavailable", ""
		status.Message = "Optional health data is unavailable; no ready exporter or device identities were found"
	}
	return devices, status
}

func collectDevices(ctx context.Context, cluster exporterLocator, discoveryErr error, node, config, sysfs, proc string) ([]observer.Device, map[string]observer.Source) {
	local, err := observer.DiscoverDevices(ctx, node, sysfs, proc)
	sources := map[string]observer.Source{"discovery": source(len(local), err)}
	rules, err := observer.ExporterConfig(config)
	sources["configuration"] = source(len(rules), err)
	var mu sync.Mutex
	var wg sync.WaitGroup
	devices := append([]observer.Device{}, local...)
	for _, rule := range rules {
		wg.Add(1)
		go func() {
			defer wg.Done()
			found, status := collectHealth(ctx, cluster, discoveryErr, node, rule)
			var pathErr error
			if rule.Vendor == "mthreads" && len(found) > 0 {
				pathErr = observer.EnrichMThreads(sysfs, found)
			}
			mu.Lock()
			defer mu.Unlock()
			sources["health/"+rule.Vendor] = status
			if rule.Vendor == "mthreads" && len(found) > 0 {
				sources["device-paths"] = source(len(found), pathErr)
			}
			devices = append(devices, found...)
		}()
	}
	wg.Wait()
	// Uninstalled exporters of absent vendors do not make a healthy source partial.
	aggregate := source(0, nil)
	available, incomplete := 0, err != nil
	for name, status := range sources {
		if !strings.HasPrefix(name, "health/") {
			continue
		}
		aggregate.Records += status.Records
		if status.Status == "ok" || status.Status == "partial" {
			available++
		}
		applicable := status.Error != ""
		for _, d := range local {
			if name == "health/"+d.Vendor && d.IdentitySource != "device-tree" {
				applicable = true
			}
		}
		if applicable && status.Status != "ok" {
			incomplete = true
		}
	}
	if available == 0 {
		aggregate.Status, aggregate.Message = "unavailable", "No optional exporter data; see per-vendor sources and local discovery"
	} else if incomplete {
		aggregate.Status, aggregate.Message = "partial", "Some optional health sources are unavailable; see per-vendor sources"
	}
	sources["health"] = aggregate
	return observer.MergeDiscoveredDevices(devices), sources
}
