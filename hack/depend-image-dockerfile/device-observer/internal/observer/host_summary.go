package observer

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode"
)

// WriteHostSummary exports allocation text that any host command can print.
func WriteHostSummary(path string, s *Snapshot) error {
	text := hostSummaryText(s)
	return writeFile(path, 0644, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
}

type hostAllocation struct {
	source, name string
	devices      map[string]bool
	unresolved   bool
}

func hostSummaryText(s *Snapshot) string {
	var text strings.Builder
	devices := make(map[string]Device, len(s.Devices))
	for _, d := range s.Devices {
		devices[d.ID] = d
	}
	type workloadKey struct{ source, namespace, kind, name, uid string }
	groups := map[workloadKey]*hostAllocation{}
	var rows []*hostAllocation
	for _, b := range s.Bindings {
		if !strings.HasPrefix(b.Source, "kubelet") {
			continue
		}
		w := b.Kubernetes
		if w == nil {
			w = &KubernetesWorkload{Source: "unknown", Kind: "Pod", Name: b.Pod, UID: b.PodUID}
		}
		key := workloadKey{w.Source, b.Namespace, w.Kind, w.Name, w.UID}
		row := groups[key]
		if row == nil {
			name := w.Name
			if w.DisplayName != "" {
				name = w.DisplayName
			}
			source := "Unknown"
			if w.Source == "crater" {
				source = "Crater"
			} else if w.Source == "kubernetes" {
				source = "Kubernetes"
			}
			row = &hostAllocation{source: source, name: name, devices: map[string]bool{}}
			groups[key] = row
			rows = append(rows, row)
		}
		for _, id := range b.DeviceIDs {
			d, found := devices[id]
			switch {
			case found && d.DevicePath != "":
				row.devices[d.DevicePath] = true
			case found && d.Index != "":
				row.devices[d.Vendor+" "+d.Index] = true
			default:
				row.unresolved = true
			}
		}
		if b.Resolution != "resolved" || len(b.DeviceIDs) == 0 {
			row.unresolved = true
		}
	}
	if len(rows) == 0 {
		return ""
	}
	slices.SortStableFunc(rows, func(a, b *hostAllocation) int {
		return strings.Compare(a.source+"/"+a.name, b.source+"/"+b.name)
	})
	text.WriteString("Job | Source | Devices\n")
	for _, row := range rows {
		cards := strings.Join(slices.Sorted(maps.Keys(row.devices)), ", ")
		if row.unresolved {
			if cards != "" {
				cards += ", "
			}
			cards += "Unresolved"
		}
		fmt.Fprintf(&text, "%s | %s | %s\n", terminalText(row.name), row.source, terminalText(cards))
	}
	text.WriteString("\nThe devices listed above are already in use. Do not use them. If you need access, contact the corresponding job owner.\n")
	return text.String()
}

func terminalText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.C, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, value)
}
