// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cmd

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/clierror"
	"github.com/raids-lab/crater/cli/internal/i18n"
	"github.com/raids-lab/crater/cli/internal/jobtemplate"
	"github.com/raids-lab/crater/cli/internal/session"
	"github.com/raids-lab/crater/cli/pkg/errorcodes"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Localize only resource flag errors; other flags retain the shared handler.
func jobResourceFlagError(cmd *cobra.Command, err error) error {
	var invalidValue *pflag.InvalidValueError
	if errors.As(err, &invalidValue) {
		name := invalidValue.GetFlag().Name
		if name == "cpu" || name == "memory" {
			return errUsageFromIssues([]usageIssue{jobResourceValueIssue(name, invalidValue.GetValue())})
		}
	}
	if parent := cmd.Parent(); parent != nil {
		return parent.FlagErrorFunc()(cmd, err)
	}
	return err
}

func jobResourceValueIssue(name, value string) usageIssue {
	return invalidIssue(name, i18n.T("err_job_"+name+"_integer", value))
}

func addTemplateSourceFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("preview", false, i18n.T("flag_preview"))
	cmd.Flags().Bool("show-sensitive", false, i18n.T("flag_show-sensitive"))
	cmd.Flags().String("from-template", "", i18n.T("flag_from-template"))
	cmd.Flags().String("from-job", "", i18n.T("flag_from-job"))
	cmd.Flags().StringArray("set", nil, i18n.T("flag_set"))
}

func addDistributedTemplateFlags(cmd *cobra.Command) {
	cmd.Flags().String("file", "", i18n.T("flag_file"))
	cmd.Flags().String("name", "", i18n.T("job_create_custom_flag_name"))
	cmd.Flags().Bool("alert", false, i18n.T("flag_alert"))
	cmd.Flags().StringArray("env", nil, i18n.T("flag_env"))
	cmd.Flags().StringArray("volume", nil, i18n.T("flag_volume"))
	cmd.Flags().StringArray("dataset", nil, i18n.T("flag_dataset"))
	cmd.Flags().StringArray("forward", nil, i18n.T("flag_forward"))
	cmd.Flags().StringArray("selector", nil, i18n.T("flag_selector"))
}

func templateUsageError(field string, err error) error {
	return errUsageFromIssues([]usageIssue{invalidIssue(field, i18n.T("err_job_template", templateErrorMessage(err)))})
}

// Called before the existing create path so --file retains its original exact
// request semantics. Flags and imported templates share one form/request builder.
// A true result means the invocation was handled or rejected.
func tryCreateFromForm(cmd *cobra.Command) (bool, error) {
	if cmd.Flags().Changed("show-sensitive") && !jobPreviewEnabled(cmd) {
		return true, errUsageFromIssues([]usageIssue{invalidIssue("show-sensitive", i18n.T("err_job_preview_sensitive"))})
	}
	if cmd.Flags().Changed("file") {
		var issues []usageIssue
		file, _ := cmd.Flags().GetString("file")
		if strings.TrimSpace(file) == "" {
			issues = append(issues, invalidIssue("file", i18n.T("err_value_empty", "file")))
		}
		for _, name := range []string{"from-template", "from-job", "set", "name", "image", "arch", "cpu", "memory", "gpu", "gpu-resource", "env", "volume", "dataset", "forward", "selector", "alert", "cpu-pinning", "command", "shell", "working-dir"} {
			if cmd.Flags().Changed(name) {
				issues = append(issues, invalidIssue(name, i18n.T("err_job_file_override", name)))
			}
		}
		if len(issues) > 0 {
			return true, errUsageFromIssues(issues)
		}
		return false, nil
	}
	sources := 0
	issues := []usageIssue{}
	for _, key := range []string{"from-template", "from-job"} {
		if cmd.Flags().Changed(key) {
			sources++
			value, _ := cmd.Flags().GetString(key)
			if strings.TrimSpace(value) == "" {
				issues = append(issues, invalidIssue(key, i18n.T("err_value_empty", key)))
			}
		}
	}
	templateMode := sources > 0
	if sources > 1 {
		issues = append(issues, invalidIssue("source", i18n.T("err_job_template_sources")))
	}
	if cmd.Flags().Changed("set") && !templateMode {
		issues = append(issues, invalidIssue("set", i18n.T("err_job_template_set_source")))
	}
	if len(issues) > 0 {
		return true, errUsageFromIssues(issues)
	}
	if !templateMode && (cmd.Name() == "pytorch" || cmd.Name() == "tensorflow") {
		return false, nil
	}
	for _, flag := range []string{"cpu", "memory", "gpu"} {
		if !cmd.Flags().Changed(flag) {
			continue
		}
		value := int64(0)
		if flag == "gpu" {
			n, _ := cmd.Flags().GetInt(flag)
			value = int64(n)
		} else {
			value, _ = cmd.Flags().GetInt64(flag)
		}
		if value < 0 {
			if flag == "gpu" {
				issues = append(issues, invalidIssue(flag, i18n.T("err_invalid_non_negative_int", flag)))
			} else {
				issues = append(issues, jobResourceValueIssue(flag, fmt.Sprint(value)))
			}
		}
	}
	if !templateMode {
		for _, field := range []struct{ flag, label string }{{"name", "job_label_display_name"}, {"image", "job_label_image"}} {
			value, _ := cmd.Flags().GetString(field.flag)
			if strings.TrimSpace(value) == "" {
				issues = append(issues, missingIssue(field.flag, field.label))
			}
		}
		if !cmd.Flags().Changed("memory") {
			issues = append(issues, missingIssue("memory", "job_label_memory"))
		}
	}
	if len(issues) > 0 {
		return true, errUsageFromIssues(issues)
	}
	var t *jobtemplate.Template
	var err error
	var raw []byte
	var client *api.Client
	var active session.ActiveContext
	fromFile, _ := cmd.Flags().GetString("from-template")
	if !templateMode {
		t = newFlagTemplate(cmd)
	} else if fromFile != "" {
		var err error
		raw, err = os.ReadFile(fromFile)
		if err != nil {
			return true, &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrCommandExecution, Message: i18n.T("err_read_file", fromFile, err.Error())}
		}
	} else {
		c, context, err := activeAPIClientWithContext()
		if err != nil {
			return true, err
		}
		client, active = c, context
		source, _ := cmd.Flags().GetString("from-job")
		snapshot, err := client.GetJobTemplate(source)
		if err != nil {
			return true, cliErrFromAPI(err)
		}
		raw = []byte(snapshot)
	}
	if templateMode {
		t, err = jobtemplate.Parse(raw, cmd.Name())
		if err != nil {
			return true, templateUsageError("source", err)
		}
	}
	if err := t.Normalize(); err != nil {
		return true, templateUsageError("source", err)
	}
	if err := applyFormOverrides(cmd, t, templateMode); err != nil {
		return true, err
	}
	if err := t.Normalize(); err != nil {
		return true, templateUsageError("set", err)
	}
	// Validate locally before loading credentials; the actual username only affects
	// the default log path. Build again with the captured active identity below.
	if client == nil {
		if _, err := prepareTemplateRequests(t, "template-user"); err != nil {
			return true, err
		}
		c, context, err := activeAPIClientWithContext()
		if err != nil {
			return true, err
		}
		client, active = c, context
	}
	requests, err := buildAndValidateTemplate(t, active.Username)
	if err != nil {
		return true, err
	}
	if jobPreviewEnabled(cmd) {
		var request any = requests.Interactive
		if t.Type == "custom" {
			request = requests.Training
		}
		if t.Type == "pytorch" || t.Type == "tensorflow" {
			request = requests.Distributed
		}
		return true, previewJob(cmd, client, active, request)
	}
	var result map[string]interface{}
	switch t.Type {
	case "jupyter":
		result, err = client.CreateJupyterJob(requests.Interactive)
	case "webide":
		result, err = client.CreateWebIDEJob(requests.Interactive)
	case "custom":
		result, err = client.CreateTrainingJob(requests.Training)
	case "pytorch":
		result, err = client.CreatePytorchJob(requests.Distributed)
	case "tensorflow":
		result, err = client.CreateTensorflowJob(requests.Distributed)
	}
	return true, writeCreateResult(result, err)
}

// newFlagTemplate creates a current-version form; it does not import/reset a
// saved snapshot or inherit image metadata from another job.
func newFlagTemplate(cmd *cobra.Command) *jobtemplate.Template {
	task := map[string]any{
		"taskName": "training", "replicas": 1, "ports": []any{},
		"image": map[string]any{"imageLink": "", "archs": []any{}},
		"resource": map[string]any{"cpu": 1, "memory": 0,
			"gpu": map[string]any{"count": 0}},
	}
	if cmd.Name() == "webide" {
		task["taskName"] = "webide"
	}
	if cmd.Name() == "custom" {
		for _, field := range []struct{ flag, key string }{{"working-dir", "workingDir"}, {"shell", "shell"}, {"command", "command"}} {
			value, _ := cmd.Flags().GetString(field.flag)
			task[field.key] = value
		}
	}
	return &jobtemplate.Template{Type: cmd.Name(), Version: jobtemplate.CurrentVersion, Data: map[string]any{
		"jobName": "", "task": task, "alertEnabled": false, "sysAdminEnabled": false,
		"tensorboardLogDir": "", "nodeSelector": map[string]any{"enable": false, "mode": "include", "nodes": []any{}},
	}}
}

func buildAndValidateTemplate(t *jobtemplate.Template, username string) (jobtemplate.Requests, error) {
	requests, err := t.Build(username)
	if err != nil {
		return requests, templateUsageError("data", err)
	}
	switch t.Type {
	case "jupyter", "webide":
		err = validateInteractiveRequest(requests.Interactive)
	case "custom":
		err = validateTrainingRequest(requests.Training)
	default:
		err = validateDistributedRequest(requests.Distributed)
	}
	return requests, err
}

func prepareTemplateRequests(t *jobtemplate.Template, username string) (jobtemplate.Requests, error) {
	// Build normalizes top-level snapshot fields; preserve the original form.
	copyTemplate := *t
	copyTemplate.Data = make(map[string]any, len(t.Data))
	for key, value := range t.Data {
		copyTemplate.Data[key] = value
	}
	return buildAndValidateTemplate(&copyTemplate, username)
}

func applyFormOverrides(cmd *cobra.Command, t *jobtemplate.Template, imported bool) error {
	issues := []usageIssue{}
	originalImages, originalGPUs := map[string]any{}, map[string]any{}
	for _, task := range t.TaskKeys() {
		originalImages[task] = templateField(t.Data, task+".image.imageLink")
		originalGPUs[task] = templateField(t.Data, task+".resource.gpu.model")
	}
	supplied := map[string]bool{}
	var record func(string, any)
	record = func(path string, value any) {
		for key := range supplied {
			if key == path || strings.HasPrefix(key, path+".") {
				delete(supplied, key)
			}
		}
		supplied[path] = true
		if obj, ok := value.(map[string]any); ok {
			for key, child := range obj {
				record(path+"."+key, child)
			}
		}
	}
	set := func(flag, path string, value any) {
		if err := t.Set(path, value); err != nil {
			issues = append(issues, invalidIssue(flag, i18n.T("err_job_template", templateErrorMessage(err))))
		} else {
			record(path, templateField(t.Data, path))
		}
	}
	for _, pair := range [][2]string{{"name", "jobName"}, {"image", "task.image.imageLink"}, {"command", "task.command"}, {"shell", "task.shell"}, {"working-dir", "task.workingDir"}, {"gpu-resource", "task.resource.gpu.model"}} {
		if cmd.Flags().Changed(pair[0]) {
			value, _ := cmd.Flags().GetString(pair[0])
			set(pair[0], pair[1], value)
		}
	}
	for _, pair := range [][2]string{{"alert", "alertEnabled"}, {"cpu-pinning", "cpuPinningEnabled"}} {
		if cmd.Flags().Changed(pair[0]) {
			value, _ := cmd.Flags().GetBool(pair[0])
			set(pair[0], pair[1], value)
		}
	}
	if cmd.Flags().Changed("arch") {
		value, _ := cmd.Flags().GetStringSlice("arch")
		set("arch", "task.image.archs", value)
	}
	if cmd.Flags().Changed("cpu") {
		value, _ := cmd.Flags().GetInt64("cpu")
		set("cpu", "task.resource.cpu", value)
	}
	if cmd.Flags().Changed("gpu") {
		value, _ := cmd.Flags().GetInt("gpu")
		set("gpu", "task.resource.gpu.count", value)
	}
	if cmd.Flags().Changed("memory") {
		value, _ := cmd.Flags().GetInt64("memory")
		set("memory", "task.resource.memory", value)
	}
	for _, flag := range []string{"env", "forward", "volume", "dataset", "selector"} {
		if !cmd.Flags().Changed(flag) {
			continue
		}
		var err error
		switch flag {
		case "env":
			var values []api.EnvVar
			values, err = parseEnvFlags(cmd)
			if err == nil {
				set(flag, "envs", values)
			}
		case "forward":
			var values []api.Forward
			values, err = parseForwardFlags(cmd)
			if err == nil {
				set(flag, "forwards", values)
			}
		case "volume", "dataset":
			var values []api.VolumeMount
			mountType := volumeTypeFile
			if flag == "volume" {
				values, err = parseVolumeFlags(cmd)
			} else {
				values, err = parseDatasetFlags(cmd)
				for i := range values {
					values[i].SubPath = fmt.Sprint(values[i].DatasetID)
				}
				mountType = volumeTypeDataset
			}
			if err == nil {
				// Preserve mounts of the other type, including form-only metadata.
				all := []any{}
				if mounts, ok := t.Data["volumeMounts"].([]any); ok {
					for _, v := range mounts {
						if m, ok := v.(map[string]any); ok && m["type"] != float64(mountType) {
							all = append(all, v)
						}
					}
				}
				for _, mount := range values {
					all = append(all, mount)
				}
				set(flag, "volumeMounts", all)
			}
		case "selector":
			var values []api.NodeSelectorRequirement
			values, err = parseSelectorFlags(cmd)
			if err == nil {
				if len(values) != 1 || values[0].Key != "kubernetes.io/hostname" || (values[0].Operator != "In" && values[0].Operator != "NotIn") {
					issues = append(issues, invalidIssue(flag, i18n.T("err_job_template_selector")))
				} else {
					mode := "include"
					if values[0].Operator == "NotIn" {
						mode = "exclude"
					}
					enabled := true
					set(flag, "nodeSelector", jobtemplate.NodeSelector{Enable: &enabled, Mode: &mode, Nodes: values[0].Values})
				}
			}
		}
		if err != nil {
			issues = append(issues, invalidIssue(flag, err.Error()))
		}
	}
	expressions, _ := cmd.Flags().GetStringArray("set")
	for _, expression := range expressions {
		if err := t.SetJSON(expression); err != nil {
			issues = append(issues, invalidIssue("set", i18n.T("err_job_template", templateErrorMessage(err))))
		} else {
			path, _, _ := strings.Cut(expression, "=")
			record(path, templateField(t.Data, path))
		}
	}
	// Apply the single-task flag default after all overrides, before checking
	// model-dependent settings. An explicit empty model must still fail validation.
	if flag := cmd.Flags().Lookup("gpu-resource"); flag != nil && supplied["task.resource.gpu.count"] {
		gpu, _ := templateField(t.Data, "task.resource.gpu").(map[string]any)
		count, _ := gpu["count"].(float64)
		if _, specified := gpu["model"]; !specified && count > 0 {
			gpu["model"] = flag.DefValue
		}
	}
	for _, task := range t.TaskKeys() {
		if imported && !reflect.DeepEqual(originalImages[task], templateField(t.Data, task+".image.imageLink")) && !supplied[task+".image.archs"] {
			issues = append(issues, invalidIssue(task+".image", i18n.T("err_job_image_arch", task)))
		}
		if imported && !reflect.DeepEqual(originalGPUs[task], templateField(t.Data, task+".resource.gpu.model")) {
			for _, field := range []struct{ kind, selection string }{{"network", "model"}, {"vgpu", "models"}} {
				path := task + ".resource." + field.kind
				if templateField(t.Data, path+".enabled") == true && !supplied[path+"."+field.selection] {
					issues = append(issues, invalidIssue(path, i18n.T("err_job_gpu_dependencies", path, field.selection)))
				}
			}
		}
	}
	if len(issues) > 0 {
		return errUsageFromIssues(issues)
	}
	return nil
}

func templateErrorMessage(err error) string {
	if detail, ok := err.(*jobtemplate.Error); ok {
		args := make([]any, len(detail.Args))
		for i, arg := range detail.Args {
			if nested, ok := arg.(error); ok {
				args[i] = templateErrorMessage(nested)
			} else {
				args[i] = arg
			}
		}
		return i18n.T("job_template_"+detail.Code, args...)
	}
	return err.Error()
}

// Read normalized template fields without adding request defaults to the snapshot.
func templateField(data map[string]any, path string) any {
	var current any = data
	for _, key := range strings.Split(path, ".") {
		obj, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = obj[key]
	}
	return current
}
