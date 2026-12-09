package observer

import (
	"sort"
	"strings"
	"time"
)

// Cumulative evidence is historical. Its presence alone does not date an error.
func metricPolicy(name string) (kind, severity string) {
	switch name {
	case "DCGM_FI_DEV_XID_ERRORS", "ix_xid_errors":
		return "last_error", "error"
	case "DCGM_FI_DEV_ROW_REMAP_FAILURE", "ix_ecc_dbe_vol_status":
		return "current_status", "error"
	case "DCGM_FI_DEV_RETIRED_PENDING", "ix_ecc_sbe_vol_status":
		return "current_status", "warning"
	case "DCGM_FI_DEV_ECC_DBE_VOL_TOTAL", "DCGM_FI_DEV_ECC_DBE_AGG_TOTAL",
		"DCGM_FI_DEV_MEM_EDC_UNCORRECTABLE_COUNTER_TOTAL", "DCGM_FI_DEV_RETIRED_DBE",
		"DCGM_FI_DEV_UNCORRECTABLE_REMAPPED_ROWS":
		return "cumulative_counter", "error"
	case "DCGM_FI_DEV_ECC_SBE_VOL_TOTAL", "DCGM_FI_DEV_ECC_SBE_AGG_TOTAL",
		"DCGM_FI_DEV_RETIRED_SBE", "DCGM_FI_DEV_CORRECTABLE_REMAPPED_ROWS",
		"DCGM_FI_DEV_PCIE_REPLAY_COUNTER", "DCGM_FI_DEV_NVLINK_CRC_FLIT_ERROR_COUNT_TOTAL",
		"DCGM_FI_DEV_NVLINK_CRC_DATA_ERROR_COUNT_TOTAL", "DCGM_FI_DEV_NVLINK_REPLAY_ERROR_COUNT_TOTAL",
		"DCGM_FI_DEV_NVLINK_RECOVERY_ERROR_COUNT_TOTAL", "DCGM_FI_DEV_THERMAL_VIOLATION":
		return "cumulative_counter", "warning"
	}
	if strings.HasPrefix(name, "npu_chip_info_error_code") {
		return "current_status", "error"
	}
	return "", ""
}

func fresh(m Metric, now time.Time) bool {
	return m.SampleTime == nil || now.Sub(*m.SampleTime) <= 2*time.Minute
}

func healthConditions(vendor string, metrics []Metric, now time.Time) []Condition {
	out := []Condition{}
	for _, m := range metrics {
		if !fresh(m, now) {
			continue
		}
		kind, severity := conditionPolicy(vendor, m)
		active := kind != "" && m.Value > 0
		if m.Name == "npu_chip_info_health_status" || m.Name == "mx_gpu_state" {
			kind, severity, active = "current_status", "error", m.Value == 0
		}
		if !active {
			continue
		}
		detail := "Exporter reports an error or pending maintenance condition"
		if kind == "cumulative_counter" {
			detail = "Non-zero historical counter; increases are recorded separately"
		}
		if kind == "last_error" {
			detail = "Last error reported by the exporter; occurrence time and recovery are not established"
		}
		if kind == "application_error" {
			detail = "Application-class Xid; this event alone does not establish hardware failure"
		}
		if text := m.Labels["err_msg"]; text != "" {
			detail += ": " + text
		}
		if text := m.Labels["unavailable_reason"]; text != "" {
			detail += ": " + text
		}
		value := m.Value
		out = append(out, Condition{Code: "reported_" + m.Name, Severity: severity, Kind: kind, Detail: detail, Metric: m.Name, Value: &value})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}
