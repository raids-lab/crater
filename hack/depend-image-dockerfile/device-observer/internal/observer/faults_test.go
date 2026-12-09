package observer

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestQuarantineSeparatesApplicationErrorsAndHistoricalEvidence(t *testing.T) {
	for _, tc := range []struct {
		name       string
		value      float64
		health     string
		quarantine bool
	}{
		{"DCGM_FI_DEV_XID_ERRORS", 43, "warning_reported", false},
		{"DCGM_FI_DEV_XID_ERRORS", 31, "warning_reported", false},
		{"DCGM_FI_DEV_XID_ERRORS", 79, "fault_reported", true},
		{"DCGM_FI_DEV_XID_ERRORS", 48, "fault_reported", true},
		{"DCGM_FI_DEV_ECC_DBE_AGG_TOTAL", 3, "fault_reported", false},
		{"DCGM_FI_DEV_ROW_REMAP_FAILURE", 1, "fault_reported", true},
	} {
		t.Run(fmt.Sprintf("%s-%g", tc.name, tc.value), func(t *testing.T) {
			ds, err := ParseHealth(strings.NewReader(fmt.Sprintf("%s{UUID=\"GPU-a\"} %g\n", tc.name, tc.value)), "nvidia")
			if err != nil {
				t.Fatal(err)
			}
			d := ds[0]
			if d.Health != tc.health || (len(QuarantineEvidence(d, time.Now())) > 0) != tc.quarantine {
				t.Fatalf("policy: %+v", d)
			}
			if tc.value == 43 && d.Conditions[0].Kind != "application_error" {
				t.Fatal("application classification lost")
			}
			old := time.Now().Add(-3 * time.Minute)
			d.HealthObservedAt = &old
			if len(QuarantineEvidence(d, time.Now())) != 0 {
				t.Fatal("stale retained evidence used for new quarantine")
			}
		})
	}
}

func TestRecoveryRequiresAllOriginalFaultMetrics(t *testing.T) {
	now := time.Now()
	prior := now.Add(-time.Minute)
	d := Device{Vendor: "nvidia", HealthObservedAt: &now, Evidence: []Metric{{Name: "DCGM_FI_DEV_XID_ERRORS", Value: 0}}}
	evidence := []Condition{{Metric: "DCGM_FI_DEV_ROW_REMAP_FAILURE"}, {Metric: "DCGM_FI_DEV_XID_ERRORS"}}
	if !RecoveryEvidenceAt(d, evidence, prior, now).IsZero() {
		t.Fatal("missing row remap status accepted")
	}
	d.Evidence = append(d.Evidence, Metric{Name: "DCGM_FI_DEV_ROW_REMAP_FAILURE", Value: 0})
	if !RecoveryEvidenceAt(d, evidence, prior, now).Equal(now) {
		t.Fatal("fresh cleared evidence rejected")
	}
	oldSample := prior.Add(-time.Second)
	d.Evidence[0].SampleTime = &oldSample
	if !RecoveryEvidenceAt(d, evidence, prior, now).IsZero() {
		t.Fatal("re-reading a pre-fault sample accepted as recovery")
	}
	clearedAt := now.Add(-time.Second)
	d.Evidence[0].SampleTime = &clearedAt
	if !RecoveryEvidenceAt(d, evidence, prior, now).Equal(clearedAt) {
		t.Fatal("recovery must use the exporter sample timestamp when available")
	}
}

func TestNvidiaApplicationCodesDoNotApplyToOtherVendors(t *testing.T) {
	now := time.Now()
	metrics := []Metric{{Name: "DCGM_FI_DEV_XID_ERRORS", Value: 43}}
	for _, vendor := range []string{"nvidia", "mthreads"} {
		wantHealth, wantSeverity := "fault_reported", "error"
		if vendor == "nvidia" {
			wantHealth, wantSeverity = "warning_reported", "warning"
		}
		if got := healthState(vendor, metrics, now); got != wantHealth {
			t.Fatalf("%s health = %s, want %s", vendor, got, wantHealth)
		}
		conditions := healthConditions(vendor, metrics, now)
		if len(conditions) != 1 || conditions[0].Severity != wantSeverity {
			t.Fatalf("%s conditions = %+v", vendor, conditions)
		}
	}
}
