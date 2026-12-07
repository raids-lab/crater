package observer

import (
	"fmt"
	"slices"
)

func (i *Inventory) addEvent(s *Snapshot, e Event) {
	i.state.Sequence++
	e.Sequence, e.ObservedAt = i.state.Sequence, s.CollectedAt
	if e.DeviceID != "" {
		for _, b := range s.Bindings {
			if slices.Contains(b.DeviceIDs, e.DeviceID) {
				e.Bindings = append(e.Bindings, b)
			}
		}
	}
	i.state.Events = append(i.state.Events, e)
	if len(i.state.Events) > eventLimit {
		i.state.Events = i.state.Events[len(i.state.Events)-eventLimit:]
	}
}

func (i *Inventory) deviceEvents(s *Snapshot, old, current Device) {
	if old.ID == "" {
		i.addEvent(s, Event{DeviceID: current.ID, Code: "device_discovered", Severity: "info", Detail: "Device added to persistent inventory"})
	}
	for _, change := range []struct{ code, before, after string }{
		{"observation_changed", old.Observation, current.Observation},
		{"presence_changed", old.Presence, current.Presence},
		{"health_changed", old.Health, current.Health},
	} {
		if change.before != change.after {
			severity := "info"
			if change.after == "missing" || change.after == "fault_reported" {
				severity = "error"
			}
			if change.after == "not_reporting" || change.after == "source_unavailable" || change.after == "warning_reported" {
				severity = "warning"
			}
			i.addEvent(s, Event{DeviceID: current.ID, Code: change.code, Severity: severity, Detail: fmt.Sprintf("%s -> %s", change.before, change.after)})
		}
	}
	if current.Observation != "reporting" {
		return
	}
	prior := map[string]Metric{}
	for _, m := range old.Evidence {
		if fresh(m, s.CollectedAt) {
			prior[m.Name] = m
		}
	}
	for _, m := range current.Evidence {
		if !fresh(m, s.CollectedAt) {
			continue
		}
		kind, severity := conditionPolicy(current.Vendor, m)
		if kind == "" {
			continue
		}
		before, exists := prior[m.Name]
		code, detail := "", ""
		if !exists && m.Value > 0 {
			code, detail = "error_evidence_observed", "First observed non-zero evidence; original occurrence time is unknown"
		} else if exists && before.Value != m.Value {
			code, detail = "error_evidence_changed", "Reported error evidence changed"
			if kind != "cumulative_counter" && m.Value == 0 {
				code, detail, severity = "error_evidence_cleared", "Previous error value is no longer reported; this alone does not establish repair", "info"
			}
			if kind == "cumulative_counter" {
				if m.Value > before.Value {
					code, detail = "counter_increased", "Cumulative counter increased since the previous sample"
				} else {
					code, detail, severity = "counter_reset", "Cumulative counter decreased; baseline reset, not proof of repair", "info"
				}
			}
		}
		if code == "" {
			continue
		}
		value := m.Value
		e := Event{DeviceID: current.ID, Code: code, Severity: severity, Detail: detail, Metric: m.Name, Value: &value, Labels: m.Labels, SampleTime: m.SampleTime}
		if exists {
			value := before.Value
			e.PreviousValue = &value
		}
		i.addEvent(s, e)
	}
}
