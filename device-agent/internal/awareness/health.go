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
		if !selectedMetric(name) {
			continue
		}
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
			} else if d.Model == "" && identity.Model != "" {
				d.Model = identity.Model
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
		if m.Name == "DCGM_FI_DEV_XID_ERRORS" || m.Name == "ix_xid_errors" {
			if m.Value > 0 {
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
		if (m.Name == "ix_ecc_dbe_vol_status" || m.Name == "DCGM_FI_DEV_MEM_EDC_UNCORRECTABLE_COUNTER_TOTAL" || strings.HasPrefix(m.Name, "npu_chip_info_error_code") || strings.HasPrefix(m.Name, "DCGM_FI_DEV_ECC_DBE_")) && m.Value > 0 {
			return "fault_reported"
		}
	}
	return status
}
