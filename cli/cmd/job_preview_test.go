// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/raids-lab/crater/cli/internal/i18n"
)

func TestPreviewRedactsWithoutChangingRequest(t *testing.T) {
	for _, source := range []string{"flags", "file", "template", "job"} {
		t.Run(source, func(t *testing.T) {
			req := map[string]any{"envs": []any{map[string]any{"name": "TOKEN", "value": "private-secret"}, map[string]any{"name": "TENSORBOARD_LOGDIR", "value": "/logs"}}, "template": `{"type":"custom","version":"20261103","data":{"envs":[{"name":"OLD_TOKEN","value":"nested-secret"}],"tensorboardLogDir":""}}`}
			before, _ := json.Marshal(req)
			result, err := newJobPreview("custom", jobPreviewContext{}, jobPreviewSource{Kind: source}, req, false)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(result)
			if strings.Contains(string(raw), "private-secret") || strings.Contains(string(raw), "nested-secret") {
				t.Fatal("preview leaked values")
			}
			expected := []string{"/request/envs/0/value", "/request/template"}
			if source == "file" {
				expected = []string{"/request/envs/0/value", "/request/envs/1/value", "/request/template"}
			}
			if !reflect.DeepEqual(result.RedactedFields, expected) {
				t.Fatal(result.RedactedFields)
			}
			after, _ := json.Marshal(req)
			if !bytes.Equal(before, after) {
				t.Fatal("preview mutated the request")
			}
			revealed, err := newJobPreview("custom", jobPreviewContext{}, jobPreviewSource{Kind: source}, req, true)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ = json.Marshal(revealed.Request)
			if !bytes.Equal(raw, before) || len(revealed.RedactedFields) != 0 {
				t.Fatal("revealed preview differs from request")
			}
		})
	}
	for _, opaque := range []string{"plain-secret", `{"envs": ["broken-secret"]`} {
		result, err := newJobPreview("custom", jobPreviewContext{}, jobPreviewSource{Kind: "file"}, map[string]any{"template": opaque}, false)
		if err != nil || result.Request["template"] != previewRedacted {
			t.Fatalf("opaque template leaked: %v %v", result, err)
		}
	}
}

func TestPreviewOptionRelationships(t *testing.T) {
	for _, args := range [][]string{{"--show-sensitive"}, {"--show-sensitive=false"}, {"--preview=false", "--show-sensitive"}, {"--preview", "--file", "req.json", "--name", "ignored"}, {"--preview", "--set", "alertEnabled=true"}} {
		handled, err := tryCreateFromForm(customTemplateCommand(t, args...))
		if !handled || err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	for _, args := range [][]string{{"--preview"}, {"--preview", "--show-sensitive"}, {"--preview", "--show-sensitive=false"}, {"--preview=false"}, {"--preview", "--file", "req.json"}} {
		handled, err := tryCreateFromForm(customTemplateCommand(t, append(args, "--file", "req.json")...))
		if handled || err != nil {
			t.Fatalf("blocked %v: %v", args, err)
		}
	}
}

func TestHumanPreviewHidesDisabledSysAdminAndEscapesControls(t *testing.T) {
	old := i18n.GetCurrentLanguage()
	defer i18n.SetLanguage(old)
	for _, lang := range []string{"en", "zh-CN"} {
		i18n.SetLanguage(lang)
		for _, enabled := range []bool{false, true} {
			command := "echo first\necho " + strings.Repeat("x", 256) + "\x1b[2J"
			result, err := newJobPreview("custom", jobPreviewContext{Username: "alice"}, jobPreviewSource{Kind: "file"}, map[string]any{"command": command, "sysAdminEnabled": enabled}, false)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := writeJobPreview(&buf, false, result); err != nil {
				t.Fatal(err)
			}
			output := buf.String()
			if strings.Contains(output, "SYS_ADMIN") != enabled {
				t.Fatal(output)
			}
			if strings.Contains(output, "\x1b") || !strings.Contains(output, strings.Repeat("x", 256)) {
				t.Fatal("command unsafe or truncated")
			}
			if strings.Contains(output, "job_preview_") {
				t.Fatal("missing translation")
			}
		}
	}
}

type previewFailWriter struct{}

func (previewFailWriter) Write([]byte) (int, error) { return 0, errors.New("output unavailable") }
func TestPreviewPropagatesOutputFailure(t *testing.T) {
	for _, structured := range []bool{false, true} {
		if err := writeJobPreview(previewFailWriter{}, structured, jobPreview{Request: map[string]any{}}); err == nil {
			t.Fatal("lost write error")
		}
	}
}
