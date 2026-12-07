package awareness

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

var healthMetrics = map[string]bool{
	"DCGM_FI_DEV_XID_ERRORS":        true,
	"DCGM_FI_DEV_ECC_DBE_VOL_TOTAL": true,
	"DCGM_FI_DEV_ECC_DBE_AGG_TOTAL": true,
	"DCGM_FI_DEV_GPU_TEMP":          true,
	"npu_chip_info_health_status":   true,
	"npu_chip_info_temperature":     true,
	"npu_chip_info_name":            true,
}

func ReadExporter(ctx context.Context, endpoint, vendor string) ([]Device, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("exporter HTTP %d", res.StatusCode)
	}
	return ParseHealth(io.LimitReader(res.Body, 16<<20), vendor)
}

// Only identity and health fields are retained; exporter activity metrics are discarded.
func ParseHealth(r io.Reader, vendor string) ([]Device, error) {
	parser := expfmt.NewTextParser(model.LegacyValidation)
	families, err := parser.TextToMetricFamilies(r)
	if err != nil {
		return nil, err
	}
	devices := map[string]*Device{}
	for name, f := range families {
		if !healthMetrics[name] && !strings.HasPrefix(name, "npu_chip_info_error_code") {
			continue
		}
		for _, m := range f.Metric {
			labels := map[string]string{}
			for _, l := range m.Label {
				labels[l.GetName()] = l.GetValue()
			}
			id, index, model, pci, path := labels["UUID"], labels["gpu"], labels["modelName"], labels["pci_bus_id"], ""
			if vendor == "nvidia" && labels["device"] != "" {
				path = "/dev/" + labels["device"]
			}
			if vendor == "ascend" {
				id, index, model, pci = labels["vdie_id"], labels["id"], labels["model_name"], labels["pcie_bus_info"]
				if index != "" {
					path = "/dev/davinci" + index
				}
			}
			if id == "" {
				continue
			}
			d := devices[id]
			if d == nil {
				d = &Device{ID: id, Vendor: vendor, Index: index, Model: model, PCIAddress: normalizePCI(pci), DevicePath: path, Health: "unknown", Evidence: []Metric{}}
				devices[id] = d
			}
			value := 0.0
			switch {
			case m.Gauge != nil:
				value = m.Gauge.GetValue()
			case m.Counter != nil:
				value = m.Counter.GetValue()
			case m.Untyped != nil:
				value = m.Untyped.GetValue()
			default:
				continue
			}
			if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 1e15 {
				continue
			} // DCGM sentinel values are not measurements.
			evidence := Metric{Name: name, Value: value, Labels: map[string]string{}}
			for _, k := range []string{"err_code", "err_msg"} {
				if v := labels[k]; v != "" {
					evidence.Labels[k] = v
				}
			}
			if m.TimestampMs != nil {
				t := time.UnixMilli(m.GetTimestampMs()).UTC()
				evidence.SampleTime = &t
			}
			d.Evidence = append(d.Evidence, evidence)
		}
	}
	out := []Device{}
	for _, d := range devices {
		d.Health = healthState(d.Evidence, time.Now())
		sort.Slice(d.Evidence, func(i, j int) bool { return d.Evidence[i].Name < d.Evidence[j].Name })
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) == 0 {
		return out, fmt.Errorf("no devices with stable identity in selected exporter metrics")
	}
	return out, nil
}

func normalizePCI(s string) string {
	s = strings.ToLower(s)
	if len(s) == 16 && strings.HasPrefix(s, "0000") {
		return s[4:]
	}
	return s
}

func healthState(metrics []Metric, now time.Time) string {
	status := "unknown"
	for _, m := range metrics {
		if m.SampleTime != nil && now.Sub(*m.SampleTime) > 2*time.Minute {
			continue
		}
		if m.Name == "npu_chip_info_health_status" {
			if m.Value == 0 {
				return "fault_reported"
			}
			if m.Value == 1 {
				status = "reported_healthy"
			}
		}
		if m.Name == "DCGM_FI_DEV_XID_ERRORS" {
			if m.Value > 0 {
				return "fault_reported"
			}
			if m.Value == 0 {
				status = "no_fault_reported"
			}
		}
		if (strings.HasPrefix(m.Name, "npu_chip_info_error_code") || strings.HasPrefix(m.Name, "DCGM_FI_DEV_ECC_DBE_")) && m.Value > 0 {
			return "fault_reported"
		}
	}
	return status
}
