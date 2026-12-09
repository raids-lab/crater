package observer

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
)

// Exporter rules are shared by every node. Pod discovery adds the node selector.
func ExporterConfig(path string) ([]Exporter, error) {
	rules := map[string]Exporter{
		"nvidia":   {Vendor: "nvidia", Namespace: "nvidia-gpu-operator", Selector: "app=nvidia-dcgm-exporter", Port: 9400},
		"ascend":   {Vendor: "ascend", Namespace: "npu-exporter", Selector: "app=npu-exporter", Port: 8082},
		"mthreads": {Vendor: "mthreads", Namespace: "mt-gpu-operator", Selector: "app=mt-dcgm-exporter", Port: 9400},
		"iluvatar": {Vendor: "iluvatar", Namespace: "kube-system", Selector: "app.kubernetes.io/name=ix-exporter", Port: 32021},
		"metax":    {Vendor: "metax", Namespace: "metax-monitor", Selector: "app.kubernetes.io/name=mx-exporter", Port: 8000},
	}
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var config struct {
			Exporters []Exporter `json:"exporters"`
		}
		decoder := json.NewDecoder(f)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&config); err != nil {
			return nil, fmt.Errorf("exporter configuration: %w", err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return nil, fmt.Errorf("exporter configuration must contain one JSON object")
		}
		seen := map[string]bool{}
		for _, override := range config.Exporters {
			base, ok := rules[override.Vendor]
			if !ok || seen[override.Vendor] {
				return nil, fmt.Errorf("unsupported or duplicate exporter vendor %q", override.Vendor)
			}
			seen[override.Vendor] = true
			if override.Namespace != "" {
				base.Namespace = override.Namespace
			}
			if override.Selector != "" {
				base.Selector = override.Selector
			}
			if override.Port != 0 {
				base.Port = override.Port
			}
			if base.Port < 1 || base.Port > 65535 {
				return nil, fmt.Errorf("invalid exporter port for %s", base.Vendor)
			}
			base.Disabled = override.Disabled
			rules[base.Vendor] = base
		}
	}
	out := make([]Exporter, 0, len(rules))
	for _, rule := range rules {
		out = append(out, rule)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Vendor < out[j].Vendor })
	return out, nil
}
