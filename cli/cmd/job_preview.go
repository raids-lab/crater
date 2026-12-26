// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/i18n"
	"github.com/raids-lab/crater/cli/internal/output"
	"github.com/raids-lab/crater/cli/internal/session"
	"github.com/spf13/cobra"
)

const previewRedacted = "[REDACTED]"

type jobPreviewContext struct {
	PlatformURL string `json:"platform_url"`
	Username    string `json:"username"`
	Method      string `json:"method"`
	Queue       string `json:"queue"`
}
type jobPreviewSource struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}
type jobPreview struct {
	Preview        bool              `json:"preview"`
	JobType        string            `json:"job_type"`
	Context        jobPreviewContext `json:"context"`
	Source         jobPreviewSource  `json:"source"`
	Request        map[string]any    `json:"request"`
	RedactedFields []string          `json:"redacted_fields"`
}

func jobPreviewEnabled(cmd *cobra.Command) bool {
	enabled, _ := cmd.Flags().GetBool("preview")
	return enabled
}

// Called only after the real creation path has constructed and validated its
// request. The only additional API call is the existing account-context read.
func previewJob(cmd *cobra.Command, client *api.Client, active session.ActiveContext, request any) error {
	account, err := client.CurrentAccount()
	if err != nil {
		return cliErrFromAPI(err)
	}
	source := jobPreviewSource{Kind: "flags"}
	for _, entry := range []struct{ flag, kind string }{{"file", "file"}, {"from-template", "template"}, {"from-job", "job"}} {
		if cmd.Flags().Changed(entry.flag) {
			source.Kind = entry.kind
			source.Value, _ = cmd.Flags().GetString(entry.flag)
		}
	}
	reveal, _ := cmd.Flags().GetBool("show-sensitive")
	result, err := newJobPreview(cmd.Name(), jobPreviewContext{active.PlatformURL, active.Username, active.Method, account.Queue}, source, request, reveal)
	if err != nil {
		return err
	}
	return writeJobPreview(os.Stdout, outputJSON, result)
}

// Work on the exact JSON body, never mutate the request subsequently submitted
// by a normal invocation. Keep the API's serialized template string intact in
// shape, while masking its environment values too.
func newJobPreview(kind string, context jobPreviewContext, source jobPreviewSource, request any, reveal bool) (jobPreview, error) {
	result := jobPreview{Preview: true, JobType: kind, Context: context, Source: source, RedactedFields: []string{}}
	raw, err := json.Marshal(request)
	if err != nil {
		return result, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err = decoder.Decode(&result.Request); err != nil {
		return result, err
	}
	if reveal {
		return result, nil
	}
	generatedLogDir := source.Kind == "flags" || source.Kind == "template" || source.Kind == "job"
	result.RedactedFields = redactPreviewEnvs(result.Request, "/request", generatedLogDir)
	if saved, ok := result.Request["template"].(string); ok && saved != "" {
		var data any
		decoder = json.NewDecoder(strings.NewReader(saved))
		decoder.UseNumber()
		if !json.Valid([]byte(saved)) || decoder.Decode(&data) != nil {
			result.Request["template"] = previewRedacted
			result.RedactedFields = append(result.RedactedFields, "/request/template")
		} else if len(redactPreviewEnvs(data, "", false)) > 0 {
			encoded, err := json.Marshal(data)
			if err != nil {
				return result, err
			}
			result.Request["template"] = string(encoded)
			result.RedactedFields = append(result.RedactedFields, "/request/template")
		}
	}
	return result, nil
}

func redactPreviewEnvs(value any, path string, generatedLogDir bool) []string {
	paths := []string{}
	switch obj := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(obj))
		for key := range obj {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			childPath := path + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
			if key == "envs" {
				if envs, ok := obj[key].([]any); ok {
					for i, item := range envs {
						if env, ok := item.(map[string]any); ok {
							if generatedLogDir && path == "/request" && env["name"] == "TENSORBOARD_LOGDIR" {
								continue
							}
							if _, ok := env["value"]; ok {
								env["value"] = previewRedacted
								paths = append(paths, fmt.Sprintf("%s/%d/value", childPath, i))
							}
						}
					}
				} else if obj[key] != nil {
					obj[key] = previewRedacted
					paths = append(paths, childPath)
				}
			} else {
				paths = append(paths, redactPreviewEnvs(obj[key], childPath, false)...)
			}
		}
	case []any:
		for i, child := range obj {
			paths = append(paths, redactPreviewEnvs(child, fmt.Sprintf("%s/%d", path, i), false)...)
		}
	}
	return paths
}

func writeJobPreview(writer io.Writer, jsonOutput bool, result jobPreview) error {
	if jsonOutput {
		return output.WriteSuccessJSON(writer, output.SuccessEnvelope(map[string]interface{}{
			"preview": result.Preview, "job_type": result.JobType, "context": result.Context,
			"source": result.Source, "request": result.Request, "redacted_fields": result.RedactedFields,
		}))
	}
	var text strings.Builder
	row := func(label string, value any) {
		rendered := previewValue(value)
		// Preserve multiline commands without allowing terminal control sequences.
		lines := strings.Split(rendered, "\n")
		for i, line := range lines {
			if i == 0 {
				fmt.Fprintf(&text, "  %s: %s\n", output.EscapeTerminalControls(label), output.EscapeTerminalControls(line))
			} else {
				fmt.Fprintf(&text, "    %s\n", output.EscapeTerminalControls(line))
			}
		}
	}
	field := func(key string, value any) { row(i18n.T("job_preview_"+key), value) }
	section := func(key string) { fmt.Fprintf(&text, "\n%s\n", i18n.T("job_preview_"+key)) }
	fmt.Fprintln(&text, i18n.T("job_preview_title"))
	field("platform", result.Context.PlatformURL)
	field("user", result.Context.Username)
	field("method", result.Context.Method)
	field("queue", result.Context.Queue)
	field("type", result.JobType)
	field("source", i18n.T("job_preview_source_"+result.Source.Kind))
	if result.Source.Value != "" {
		field("source_value", result.Source.Value)
	}
	req := result.Request
	field("name", req["name"])
	renderTask := func(task map[string]any, distributed bool) {
		section("run")
		if distributed {
			field("role", task["name"])
			field("replicas", task["replicas"])
		}
		image, _ := task["image"].(map[string]any)
		field("image", image["imageLink"])
		archs, _ := image["archs"].([]any)
		if len(archs) == 0 {
			field("arch", i18n.T("job_preview_arch_unspecified"))
		} else {
			field("arch", archs)
		}
		field("shell", task["shell"])
		field("command", task["command"])
		field("working_dir", task["workingDir"])
		section("resources")
		resources, _ := task["resource"].(map[string]any)
		field("cpu", resources["cpu"])
		field("memory", resources["memory"])
		keys := []string{}
		for key := range resources {
			if key != "cpu" && key != "memory" {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		if len(keys) == 0 {
			field("extended", i18n.T("job_preview_none"))
		}
		for _, key := range keys {
			row(key, resources[key])
		}
		ports, _ := task["ports"].([]any)
		if distributed {
			field("ports", ports)
		}
	}
	if tasks, ok := req["tasks"].([]any); ok {
		for _, task := range tasks {
			if value, ok := task.(map[string]any); ok {
				renderTask(value, true)
			}
		}
	} else {
		renderTask(req, false)
	}
	section("nodes")
	selectors, _ := req["selectors"].([]any)
	if len(selectors) == 0 {
		field("restriction", i18n.T("job_preview_unrestricted"))
	}
	for _, item := range selectors {
		sel, _ := item.(map[string]any)
		mode := previewValue(sel["operator"])
		if sel["key"] == "kubernetes.io/hostname" {
			if mode == "In" {
				mode = i18n.T("job_preview_whitelist")
			} else if mode == "NotIn" {
				mode = i18n.T("job_preview_blacklist")
			}
		}
		row(previewValue(sel["key"])+" ("+mode+")", sel["values"])
	}
	section("mounts")
	mounts, _ := req["volumeMounts"].([]any)
	if len(mounts) == 0 {
		field("mounts", i18n.T("job_preview_none"))
	}
	for _, item := range mounts {
		mount, _ := item.(map[string]any)
		label := i18n.T("job_preview_personal")
		if previewValue(mount["type"]) == "2" {
			label = i18n.T("job_preview_dataset") + " " + previewValue(mount["datasetID"])
		}
		row(label, previewValue(mount["subPath"])+" → "+previewValue(mount["mountPath"]))
	}
	section("envs")
	envs, _ := req["envs"].([]any)
	if len(envs) == 0 {
		field("envs", i18n.T("job_preview_none"))
	}
	for _, item := range envs {
		env, _ := item.(map[string]any)
		row(previewValue(env["name"]), env["value"])
	}
	section("other")
	forwards, _ := req["forwards"].([]any)
	field("forwards", forwards)
	field("alert", req["alertEnabled"] == true)
	field("pinning", req["cpuPinningEnabled"] == true)
	if req["sysAdminEnabled"] == true {
		row("SYS_ADMIN", i18n.T("job_preview_requested"))
	}
	section("template")
	saved, _ := req["template"].(string)
	var template map[string]any
	if saved == "" {
		field("template", i18n.T("job_preview_none"))
	} else if json.Unmarshal([]byte(saved), &template) != nil || template == nil {
		field("template", i18n.T("job_preview_opaque"))
	} else {
		field("type", template["type"])
		field("version", template["version"])
		data, _ := template["data"].(map[string]any)
		field("raw_logdir", data["tensorboardLogDir"])
	}
	if len(result.RedactedFields) > 0 {
		fmt.Fprintln(&text, "\n"+i18n.T("job_preview_redacted"))
	}
	fmt.Fprintln(&text, "\n"+i18n.T("job_preview_footer"))
	_, err := io.WriteString(writer, text.String())
	return err
}

func previewValue(value any) string {
	if value == nil {
		return i18n.T("job_preview_unspecified")
	}
	switch v := value.(type) {
	case string:
		if v == "" {
			return i18n.T("job_preview_empty")
		}
		if v == previewRedacted {
			return i18n.T("job_preview_hidden")
		}
		return v
	case bool:
		if v {
			return i18n.T("job_preview_enabled")
		}
		return i18n.T("job_preview_disabled")
	case []any:
		if len(v) == 0 {
			return i18n.T("job_preview_none")
		}
		parts := make([]string, len(v))
		for i, item := range v {
			parts[i] = previewValue(item)
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, key+"="+previewValue(v[key]))
		}
		return strings.Join(parts, " ")
	default:
		return fmt.Sprint(value)
	}
}
