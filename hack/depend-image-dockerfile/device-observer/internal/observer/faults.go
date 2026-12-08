package observer

import "time"

// Application Xids are retained as warnings, following the NVIDIA plugin's
// application-error exclusions. They do not establish hardware failure.
func applicationXID(value float64) bool {
	switch value {
	case 13, 31, 43, 45, 68:
		return true
	}
	return false
}

func conditionPolicy(vendor string, m Metric) (kind, severity string) {
	if vendor == "nvidia" && m.Name == "DCGM_FI_DEV_XID_ERRORS" && applicationXID(m.Value) {
		return "application_error", "warning"
	}
	return metricPolicy(m.Name)
}

// QuarantineEvidence is deliberately narrower than fault_reported: historical
// counters and unclassified Xids remain visible without automatic quarantine.
// It uses the age of the last successful exporter read as well as sample time,
// since retained evidence may have no explicit Prometheus timestamp.
func QuarantineEvidence(d Device, now time.Time) []Condition {
	if d.HealthObservedAt == nil || now.Sub(*d.HealthObservedAt) > 2*time.Minute {
		return nil
	}
	var selected []Metric
	for _, m := range d.Evidence {
		if !fresh(m, now) {
			continue
		}
		confirmed := false
		switch m.Name {
		case "DCGM_FI_DEV_XID_ERRORS":
			// Double-bit ECC, fallen off bus, contained/uncontained ECC errors.
			confirmed = d.Vendor == "nvidia" && (m.Value == 48 || m.Value == 79 || m.Value == 94 || m.Value == 95)
		case "DCGM_FI_DEV_ROW_REMAP_FAILURE":
			confirmed = d.Vendor == "nvidia" && m.Value == 1
		case "npu_chip_info_health_status":
			confirmed = d.Vendor == "ascend" && m.Value == 0
		case "mx_gpu_state":
			confirmed = d.Vendor == "metax" && m.Value == 0
		case "ix_ecc_dbe_vol_status":
			confirmed = d.Vendor == "iluvatar" && m.Value > 0
		}
		if confirmed {
			selected = append(selected, m)
		}
	}
	return healthConditions(d.Vendor, selected, now)
}

// RecoveryEvidenceAt returns the oldest of the healthy samples required to
// confirm recovery. An exporter timestamp takes precedence over the fetch time.
func RecoveryEvidenceAt(d Device, evidence []Condition, since, now time.Time) time.Time {
	if len(evidence) == 0 || d.HealthObservedAt == nil || !d.HealthObservedAt.After(since) ||
		now.Sub(*d.HealthObservedAt) > 2*time.Minute || d.Presence == "missing" || d.Health == "unknown" {
		return time.Time{}
	}
	if len(QuarantineEvidence(d, now)) != 0 {
		return time.Time{}
	}
	oldest := *d.HealthObservedAt
	for _, prior := range evidence {
		cleared := false
		for _, m := range d.Evidence {
			if m.Name != prior.Metric || !fresh(m, now) || (m.SampleTime != nil && !m.SampleTime.After(since)) {
				continue
			}
			want := 0.0
			if m.Name == "npu_chip_info_health_status" || m.Name == "mx_gpu_state" {
				want = 1
			}
			cleared = m.Value == want
			if m.SampleTime != nil && m.SampleTime.Before(oldest) {
				oldest = *m.SampleTime
			}
		}
		if !cleared {
			return time.Time{}
		}
	}
	return oldest
}

// AcceleratorResource excludes unrelated device plugins such as RDMA while
// accepting the vendor-specific resource names already resolved by Observer.
func AcceleratorResource(resource string) bool { return resourceVendor(resource) != "" }
