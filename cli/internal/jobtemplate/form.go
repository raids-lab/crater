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

package jobtemplate

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/raids-lab/crater/cli/internal/api"
)

type Form struct {
	JobName           string            `json:"jobName"`
	SysAdminEnabled   bool              `json:"sysAdminEnabled"`
	AlertEnabled      bool              `json:"alertEnabled"`
	CpuPinningEnabled bool              `json:"cpuPinningEnabled"`
	TensorboardLogDir string            `json:"tensorboardLogDir"`
	VolumeMounts      []api.VolumeMount `json:"volumeMounts"`
	Envs              []api.EnvVar      `json:"envs"`
	Forwards          []api.Forward     `json:"forwards"`
	NodeSelector      NodeSelector      `json:"nodeSelector"`
	Task              *Task             `json:"task,omitempty"`
	PS                *Task             `json:"ps,omitempty"`
	Worker            *Task             `json:"worker,omitempty"`
}

type NodeSelector struct {
	Enable *bool    `json:"enable"`
	Mode   *string  `json:"mode"`
	Nodes  []string `json:"nodes"`
}

type Task struct {
	TaskName   string            `json:"taskName"`
	Replicas   int32             `json:"replicas"`
	Resource   Resource          `json:"resource"`
	Image      api.ImageBaseInfo `json:"image"`
	Shell      *string           `json:"shell,omitempty"`
	Command    *string           `json:"command,omitempty"`
	WorkingDir *string           `json:"workingDir,omitempty"`
	Ports      []api.PortRequest `json:"ports"`
}

type Resource struct {
	CPU    *int64 `json:"cpu"`
	Memory *int64 `json:"memory"`
	GPU    struct {
		Count int64  `json:"count"`
		Model string `json:"model,omitempty"`
	} `json:"gpu"`
	Network struct {
		Enabled bool   `json:"enabled"`
		Model   string `json:"model,omitempty"`
	} `json:"network"`
	VGPU struct {
		Enabled bool `json:"enabled"`
		Models  []struct {
			Label string `json:"label"`
			Value *int64 `json:"value"`
		} `json:"models,omitempty"`
	} `json:"vgpu"`
}

func (r Resource) resources() (api.ResourceList, error) {
	if r.CPU == nil || r.Memory == nil || *r.CPU < 0 || *r.Memory < 0 || r.GPU.Count < 0 {
		return nil, invalid("resources")
	}
	if r.Network.Enabled && r.Network.Model == "" {
		return nil, invalid("network")
	}
	for i, model := range r.VGPU.Models {
		if model.Value == nil {
			return nil, invalid("required", fmt.Sprintf("vgpu.models[%d].value", i))
		}
		if model.Label == "" || *model.Value < 0 {
			return nil, invalid("vgpu")
		}
	}
	result := api.ResourceList{"cpu": strconv.FormatInt(*r.CPU, 10), "memory": strconv.FormatInt(*r.Memory, 10) + "Gi"}
	add := func(name, value, field string) error {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name {
			return invalid("resource_name", field)
		}
		if _, exists := result[name]; exists {
			return invalid("resource_collision", field, name)
		}
		result[name] = value
		return nil
	}
	if r.GPU.Count > 0 {
		if strings.TrimSpace(r.GPU.Model) == "" {
			return nil, invalid("gpu_model")
		}
		if r.GPU.Model == "cpu" || r.GPU.Model == "memory" {
			return nil, invalid("gpu_resource")
		}
		if r.Network.Enabled {
			if err := add(r.Network.Model, "1", "network.model"); err != nil {
				return nil, err
			}
		}
		if r.VGPU.Enabled {
			for _, model := range r.VGPU.Models {
				if err := add(model.Label, strconv.FormatInt(*model.Value, 10), "vgpu.models.label"); err != nil {
					return nil, err
				}
			}
		}
		if err := add(r.GPU.Model, strconv.FormatInt(r.GPU.Count, 10), "gpu.model"); err != nil {
			return nil, err
		}
	}
	return result, nil
}

type Requests struct {
	Interactive api.CreateInteractiveJobRequest
	Training    api.CreateTrainingJobRequest
	Distributed api.CreateDistributedJobRequest
}

// Build generates both the effective request and its future clone snapshot from
// the same form. No API mutation is performed by this package.
func (t *Template) Build(username string) (Requests, error) {
	var out Requests
	data, err := json.Marshal(t.Data)
	if err != nil {
		return out, err
	}
	var form Form
	if err := unmarshalExactJSON(data, &form); err != nil {
		return out, invalid("data", err)
	}
	// Zod's string length limit uses JavaScript UTF-16 code units.
	if strings.TrimSpace(form.JobName) == "" || len(utf16.Encode([]rune(form.JobName))) > 40 {
		return out, invalid("name")
	}
	nodes := []string{}
	seen := map[string]bool{}
	for _, node := range form.NodeSelector.Nodes {
		node = strings.TrimSpace(node)
		if node != "" && !seen[node] {
			seen[node] = true
			nodes = append(nodes, node)
		}
	}
	if form.NodeSelector.Enable == nil {
		return out, invalid("required", "nodeSelector.enable")
	}
	mode := "include"
	if form.NodeSelector.Mode != nil {
		mode = *form.NodeSelector.Mode
	}
	if mode != "include" && mode != "exclude" {
		return out, invalid("node_mode")
	}
	if *form.NodeSelector.Enable && len(nodes) == 0 {
		return out, invalid("node_empty")
	}
	var selectors []api.NodeSelectorRequirement
	if *form.NodeSelector.Enable {
		op := "In"
		if mode == "exclude" {
			op = "NotIn"
		}
		selectors = []api.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: op, Values: nodes}}
	}
	// Dataset controls store the selected ID in subPath as well as datasetID.
	for i := range form.VolumeMounts {
		if form.VolumeMounts[i].Type == 2 {
			form.VolumeMounts[i].SubPath = strconv.FormatUint(uint64(form.VolumeMounts[i].DatasetID), 10)
		}
	}
	t.Data["volumeMounts"] = form.VolumeMounts
	for i, env := range form.Envs {
		if env.Name == "" || env.Value == "" {
			return out, invalid("env", i)
		}
	}
	// The web submit path replaces every legacy TensorBoard environment entry.
	if form.TensorboardLogDir != "" && !strings.HasPrefix(form.TensorboardLogDir, "/") {
		return out, invalid("logdir")
	}
	logDir := strings.TrimSpace(form.TensorboardLogDir)
	if logDir == "" {
		if username == "" || strings.ContainsAny(username, "/\\") {
			return out, invalid("username")
		}
		workspace := "/home/" + username
		if t.Type == "webide" {
			workspace += "/workspace"
		}
		logDir = workspace + "/tensorboard-runs/__CRATER_JOB_NAME__"
	}
	envs := []api.EnvVar{}
	for _, env := range form.Envs {
		if env.Name != "TENSORBOARD_LOGDIR" {
			envs = append(envs, env)
		}
	}
	envs = append(envs, api.EnvVar{Name: "TENSORBOARD_LOGDIR", Value: logDir})
	if t.Type != "custom" && t.Type != "jupyter" {
		form.CpuPinningEnabled = false
		delete(t.Data, "cpuPinningEnabled")
	}
	// Request-only defaults and node-list normalization must not rewrite the
	// saved form. Web submissions also keep the user's original field values.
	snapshot, err := json.Marshal(t)
	if err != nil {
		return out, err
	}
	common := api.JobCommonRequest{
		Name: form.JobName, VolumeMounts: form.VolumeMounts, Envs: envs, Forwards: form.Forwards,
		Selectors: selectors, Template: string(snapshot), AlertEnabled: form.AlertEnabled,
		SysAdminEnabled: form.SysAdminEnabled, CpuPinningEnabled: form.CpuPinningEnabled,
	}
	tasksToValidate := []*Task{form.Task}
	if len(t.TaskKeys()) == 2 {
		tasksToValidate = []*Task{form.PS, form.Worker}
	}
	for i, task := range tasksToValidate {
		if task == nil {
			return out, invalid("required", t.TaskKeys()[i])
		}
		if task.TaskName == "" || task.Replicas < 1 {
			return out, invalid("task_identity", t.TaskKeys()[i])
		}
		for _, port := range task.Ports {
			if port.Name == "" || port.Port < 1 || port.Port > 65535 {
				return out, invalid("ports", t.TaskKeys()[i])
			}
		}
	}
	if t.Type == "pytorch" || t.Type == "tensorflow" {
		expected := "master"
		if t.Type == "tensorflow" {
			expected = "ps"
		}
		if form.PS.TaskName != expected {
			return out, invalid("role", "ps.taskName", expected)
		}
		if form.Worker.TaskName != "worker" {
			return out, invalid("role", "worker.taskName", "worker")
		}
		a, b := form.PS.Resource.Network, form.Worker.Resource.Network
		if a.Enabled != b.Enabled || (a.Enabled && a.Model != b.Model) {
			return out, invalid("rdma_roles")
		}
		tasks := []api.TaskRequest{}
		for i, task := range []*Task{form.PS, form.Worker} {
			if task == nil {
				return out, invalid("required", t.TaskKeys()[i])
			}
			resource, err := task.Resource.resources()
			if err != nil {
				return out, invalid("task_resource", t.TaskKeys()[i], err)
			}
			tasks = append(tasks, api.TaskRequest{Name: task.TaskName, Replicas: task.Replicas,
				Resource: resource, Image: task.Image, Command: task.Command, WorkingDir: task.WorkingDir, Ports: task.Ports})
		}
		out.Distributed = api.CreateDistributedJobRequest{JobCommonRequest: common, Tasks: tasks}
	} else {
		if form.Task == nil {
			return out, invalid("task")
		}
		resource, err := form.Task.Resource.resources()
		if err != nil {
			return out, err
		}
		// Match the interactive pages' pre-submit GPU resource guard.
		r := form.Task.Resource
		if (t.Type == "jupyter" || t.Type == "webide") && r.GPU.Count > 0 && *r.CPU <= 2 && *r.Memory <= 4 {
			return out, invalid("interactive_gpu_resources", t.Type)
		}
		out.Interactive = api.CreateInteractiveJobRequest{JobCommonRequest: common, Resource: resource, Image: form.Task.Image}
		workingDir := ""
		if form.Task.WorkingDir != nil {
			workingDir = *form.Task.WorkingDir
		}
		out.Training = api.CreateTrainingJobRequest{CreateInteractiveJobRequest: out.Interactive, Shell: form.Task.Shell, Command: form.Task.Command, WorkingDir: workingDir}
	}
	return out, nil
}
