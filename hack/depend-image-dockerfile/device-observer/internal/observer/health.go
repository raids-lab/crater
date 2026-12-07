package observer

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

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
		for _, m := range f.Metric {
			labels := map[string]string{}
			for _, l := range m.Label {
				labels[l.GetName()] = l.GetValue()
			}
			identity := exporterDevice(vendor, labels)
			if identity.ID == "" {
				continue
			}
			d := devices[identity.ID]
			if d == nil {
				d = &identity
				devices[identity.ID] = d
			} else {
				mergeIdentity(d, identity)
			}
			if !selectedMetric(name) {
				continue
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
			for _, k := range []string{"err_code", "err_msg", "register_name", "unavailable_reason"} {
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
		now := time.Now().UTC()
		d.HealthObservedAt = &now
		d.Health = healthState(d.Vendor, d.Evidence, now)
		d.Conditions = healthConditions(d.Vendor, d.Evidence, now)
		d.UnavailableMetrics = unavailableHealthMetrics(vendor, d.Evidence, now)
		sort.Slice(d.Evidence, func(i, j int) bool { return d.Evidence[i].Name < d.Evidence[j].Name })
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func normalizePCI(s string) string {
	s = strings.ToLower(s)
	if len(s) == 16 && strings.HasPrefix(s, "0000") {
		return s[4:]
	}
	return s
}

func healthState(vendor string, metrics []Metric, now time.Time) string {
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
		if m.Name == "DCGM_FI_DEV_XID_ERRORS" || m.Name == "ix_xid_errors" {
			if m.Value > 0 {
				if vendor == "nvidia" && m.Name == "DCGM_FI_DEV_XID_ERRORS" && applicationXID(m.Value) {
					continue // Classified as a warning below.
				}
				return "fault_reported"
			}
			if m.Value == 0 {
				status = "no_fault_reported"
			}
		}
		if m.Name == "mx_gpu_state" {
			if m.Value == 0 {
				return "fault_reported"
			}
			if m.Value == 1 {
				status = "no_fault_reported"
			}
		}
	}
	for _, c := range healthConditions(vendor, metrics, now) {
		if c.Severity == "error" {
			return "fault_reported"
		}
		if c.Severity == "warning" {
			status = "warning_reported"
		}
	}
	return status
}

func mergeIdentity(d *Device, identity Device) {
	if d.Model == "" {
		d.Model = identity.Model
	}
	if d.Index == "" {
		d.Index = identity.Index
	}
	if d.PCIAddress == "" {
		d.PCIAddress = identity.PCIAddress
	}
	if d.DevicePath == "" {
		d.DevicePath = identity.DevicePath
	}
	for _, path := range identity.DevicePaths {
		if !slices.Contains(d.DevicePaths, path) {
			d.DevicePaths = append(d.DevicePaths, path)
		}
	}
	for _, alias := range identity.Aliases {
		if !slices.Contains(d.Aliases, alias) {
			d.Aliases = append(d.Aliases, alias)
		}
	}
	if d.Driver == "" {
		d.Driver = identity.Driver
	}
	if d.PCIVendorID == "" {
		d.PCIVendorID = identity.PCIVendorID
	}
	if d.PCIDeviceID == "" {
		d.PCIDeviceID = identity.PCIDeviceID
	}
}
