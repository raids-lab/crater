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
	"fmt"
	"math/big"
	"os"
	"strings"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/clierror"
	"github.com/raids-lab/crater/cli/internal/i18n"
	"github.com/raids-lab/crater/cli/internal/jobtemplate"
	"github.com/raids-lab/crater/cli/pkg/errorcodes"
	"github.com/spf13/cobra"
)

func addTemplateSourceFlags(cmd *cobra.Command) {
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
// request semantics. A true result means this invocation used a template source.
func tryCreateFromTemplate(cmd *cobra.Command) (bool, error) {
	templateMode := cmd.Flags().Changed("from-template") || cmd.Flags().Changed("from-job")
	if !templateMode && !cmd.Flags().Changed("set") {
		return false, nil
	}
	sources := []string{}
	issues := []usageIssue{}
	for _, key := range []string{"file", "from-template", "from-job"} {
		if cmd.Flags().Changed(key) {
			sources = append(sources, key)
			value, _ := cmd.Flags().GetString(key)
			if strings.TrimSpace(value) == "" {
				issues = append(issues, invalidIssue(key, i18n.T("err_value_empty", key)))
			}
		}
	}
	if len(sources) > 1 {
		issues = append(issues, invalidIssue("source", i18n.T("err_job_template_sources")))
	}
	if cmd.Flags().Changed("set") && !templateMode {
		issues = append(issues, invalidIssue("set", i18n.T("err_job_template_set_source")))
	}
	if templateMode && cmd.Flags().Changed("template") {
		issues = append(issues, invalidIssue("template", i18n.T("err_job_template_snapshot")))
	}
	if len(issues) > 0 {
		return true, errUsageFromIssues(issues)
	}
	if !templateMode {
		return false, nil
	}

	var raw []byte
	var client *api.Client
	var username string
	fromFile, _ := cmd.Flags().GetString("from-template")
	if fromFile != "" {
		var err error
		raw, err = os.ReadFile(fromFile)
		if err != nil {
			return true, &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrCommandExecution, Message: i18n.T("err_read_file", fromFile, err.Error())}
		}
	} else {
		c, active, err := activeAPIClientWithContext()
		if err != nil {
			return true, err
		}
		client, username = c, active.Username
		source, _ := cmd.Flags().GetString("from-job")
		snapshot, err := client.GetJobTemplate(source)
		if err != nil {
			return true, cliErrFromAPI(err)
		}
		raw = []byte(snapshot)
	}
	t, err := jobtemplate.Parse(raw, cmd.Name())
	if err != nil {
		return true, templateUsageError("source", err)
	}
	if err := t.Normalize(); err != nil {
		return true, templateUsageError("source", err)
	}
	if err := applyTemplateOverrides(cmd, t); err != nil {
		return true, err
	}
	if err := t.Normalize(); err != nil {
		return true, templateUsageError("set", err)
	}
	// Validate locally before loading credentials; the actual username only affects
	// the default log path. Build again with the captured active identity below.
	if _, err := prepareTemplateRequests(t, "template-user"); err != nil {
		return true, err
	}
	if client == nil {
		c, active, err := activeAPIClientWithContext()
		if err != nil {
			return true, err
		}
		client, username = c, active.Username
	}
	requests, err := buildAndValidateTemplate(t, username)
	if err != nil {
		return true, err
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

func applyTemplateOverrides(cmd *cobra.Command, t *jobtemplate.Template) error {
	issues := []usageIssue{}
	set := func(flag, path string, value any) {
		if err := t.Set(path, value); err != nil {
			issues = append(issues, invalidIssue(flag, i18n.T("err_job_template", templateErrorMessage(err))))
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
		value, _ := cmd.Flags().GetFloat64("cpu")
		set("cpu", "task.resource.cpu", value)
	}
	if cmd.Flags().Changed("gpu") {
		value, _ := cmd.Flags().GetInt("gpu")
		set("gpu", "task.resource.gpu.count", value)
	}
	if cmd.Flags().Changed("memory") {
		value, _ := cmd.Flags().GetString("memory")
		memory, err := templateMemoryGiB(value)
		if err != nil {
			issues = append(issues, invalidIssue("memory", i18n.T("err_job_template_memory")))
		} else {
			set("memory", "task.resource.memory", memory)
		}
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
		}
	}
	if len(issues) > 0 {
		return errUsageFromIssues(issues)
	}
	return nil
}

func templateMemoryGiB(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	factor := big.NewRat(1, 1<<30)
	for _, unit := range []struct {
		name  string
		bytes int64
	}{{"Ti", 1 << 40}, {"Gi", 1 << 30}, {"Mi", 1 << 20}, {"Ki", 1 << 10}, {"T", 1000000000000}, {"G", 1000000000}, {"M", 1000000}, {"K", 1000}} {
		if strings.HasSuffix(value, unit.name) {
			value = strings.TrimSuffix(value, unit.name)
			factor = big.NewRat(unit.bytes, 1<<30)
			break
		}
	}
	number, ok := new(big.Rat).SetString(value)
	if !ok {
		return 0, fmt.Errorf("invalid memory")
	}
	number.Mul(number, factor)
	if number.Sign() < 0 || !number.IsInt() || !number.Num().IsInt64() {
		return 0, fmt.Errorf("memory must be whole GiB")
	}
	return number.Num().Int64(), nil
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
