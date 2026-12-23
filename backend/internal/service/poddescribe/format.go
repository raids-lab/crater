// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package poddescribe

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	bodyBudget  = 48 << 10
	eventBudget = 16 << 10
	truncation  = "\n... <truncated>\n"
)

type field struct{ label, value string }
type section struct {
	title  string
	fields []field
}
type eventRow struct {
	kind, reason, age, from string
	count                   int32
	summary                 string
}
type PodDiagnostic struct {
	sections          []section
	events            []eventRow
	eventsUnavailable bool
}

func (diag *PodDiagnostic) section(title string) *section {
	diag.sections = append(diag.sections, section{title: title})
	return &diag.sections[len(diag.sections)-1]
}
func (part *section) add(label, value string) {
	part.fields = append(part.fields, field{label, value})
}

func Format(diag PodDiagnostic) string {
	var body, events strings.Builder
	for _, part := range diag.sections {
		indent := ""
		if part.title != "" {
			fmt.Fprintf(&body, "\n%s:\n", part.title)
			indent = "  "
		}
		for _, entry := range part.fields {
			fmt.Fprintf(&body, "%s%-22s %s\n", indent, entry.label+":", entry.value)
		}
	}
	events.WriteString("\nEvents:\n")
	switch {
	case diag.eventsUnavailable:
		events.WriteString("  <events unavailable>\n")
	case len(diag.events) == 0:
		events.WriteString("  <none>\n")
	default:
		fmt.Fprintf(&events, "  %-8s %-18s %-8s %-16s %-5s %s\n", "Type", "Reason", "Age", "From", "Count", "Summary")
		for _, row := range diag.events {
			fmt.Fprintf(&events, "  %-8s %-18s %-8s %-16s %-5d %s\n", row.kind, row.reason, row.age, row.from, row.count, row.summary)
		}
	}
	return truncate(body.String(), bodyBudget) + truncate(events.String(), eventBudget)
}

func truncate(text string, budget int) string {
	if len(text) <= budget {
		return text
	}
	if budget < len(truncation) {
		return ""
	}
	end := budget - len(truncation)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + truncation
}
