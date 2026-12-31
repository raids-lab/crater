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

// Package jobtemplate imports the same saved form snapshots as the web UI.
// Keep migrations in sync with frontend/src/components/form/types.ts; shared
// fixtures exercise both implementations without requiring a JS runtime in CLI.
package jobtemplate

import (
	"strings"
)

const CurrentVersion = "20261103"

var oldestVersions = map[string]string{
	"custom": "20250317", "jupyter": "20250420", "webide": "20251126",
	"pytorch": "20240528", "tensorflow": "20240528",
}

type Template struct {
	Version string         `json:"version"`
	Type    string         `json:"type"`
	Data    map[string]any `json:"data"`
}

// Parse validates the envelope, migrates supported versions and resets privileges
// even for current-version templates, exactly as web imports do.
func Parse(raw []byte, expectedType string) (*Template, error) {
	var t Template
	if err := unmarshalExactJSON(raw, &t); err != nil {
		return nil, invalid("json", err)
	}
	oldest, supported := oldestVersions[t.Type]
	if !supported {
		return nil, invalid("type", t.Type)
	}
	if t.Type != expectedType {
		return nil, invalid("type_mismatch", t.Type, expectedType)
	}
	if t.Data == nil {
		return nil, invalid("data_object")
	}
	legacyTensorboard := "20260729"
	if t.Type == "custom" {
		legacyTensorboard = "20260728"
	}
	for t.Version != CurrentVersion {
		switch t.Version {
		case oldest:
			t.Data["nodeSelector"] = migrateNodes(t.Data["nodeSelector"])
			t.Version = "20260707"
		case "20260707", legacyTensorboard:
			delete(t.Data, "scheduleType")
			t.Version = "20260922"
		case "20260922":
			logDir := strings.TrimSpace(stringField(t.Data["tensorboardLogDir"]))
			if logDir == "" {
				if envs, ok := t.Data["envs"].([]any); ok {
					for _, v := range envs {
						env, ok := v.(map[string]any)
						if ok && env["name"] == "TENSORBOARD_LOGDIR" {
							if value, ok := env["value"].(string); ok {
								logDir = strings.TrimSpace(value)
								break
							}
						}
					}
				}
			}
			t.Data["tensorboardLogDir"] = logDir
			t.Version = "20261030"
		case "20261030":
			t.Version = CurrentVersion
		default:
			return nil, invalid("version", t.Version, t.Type, CurrentVersion)
		}
	}
	t.Data["sysAdminEnabled"] = false
	return &t, nil
}

func stringField(v any) string { s, _ := v.(string); return s }

func uniqueStrings(v any) []string {
	result := []string{}
	seen := map[string]bool{}
	if values, ok := v.([]any); ok {
		for _, value := range values {
			s := strings.TrimSpace(stringField(value))
			if s != "" && !seen[s] {
				seen[s] = true
				result = append(result, s)
			}
		}
	}
	return result
}

func migrateNodes(v any) map[string]any {
	nodes, _ := v.(map[string]any)
	values := uniqueStrings(nodes["nodes"])
	enabled := nodes["enable"] == true
	mode := "include"
	if len(values) > 0 {
		if nodes["mode"] == "exclude" {
			mode = "exclude"
		}
	} else if name := strings.TrimSpace(stringField(nodes["nodeName"])); enabled && name != "" {
		values = []string{name}
	} else if excluded := uniqueStrings(nodes["excludedNodes"]); len(excluded) > 0 {
		values, mode, enabled = excluded, "exclude", true
	} else {
		enabled = false
	}
	return map[string]any{"enable": enabled, "mode": mode, "nodes": values}
}

// Normalize applies the job pages' image and optional-field compatibility rules.
func (t *Template) Normalize() error {
	for _, key := range t.TaskKeys() {
		task, ok := t.Data[key].(map[string]any)
		if !ok {
			return invalid("object", key)
		}
		// The backend defaults to sh only when the shell is omitted.
		if shell, ok := task["shell"].(string); t.Type == "custom" && ok && strings.TrimSpace(shell) == "" {
			delete(task, "shell")
		}
		// Single-node requests omit task identity, but web forms still require it.
		if key == "task" {
			if _, exists := task["taskName"]; !exists {
				name := "training"
				if t.Type == "webide" {
					name = "webide"
				}
				task["taskName"] = name
			}
			if _, exists := task["replicas"]; !exists {
				task["replicas"] = 1
			}
		}
		if _, exists := task["ports"]; !exists {
			task["ports"] = []any{}
		}
		if link, ok := task["image"].(string); ok && t.Type != "webide" {
			task["image"] = map[string]any{"imageLink": link, "archs": []string{"linux/amd64"}}
		} else if image, ok := task["image"].(map[string]any); ok {
			if _, exists := image["archs"]; !exists {
				archs := []string{"linux/amd64"}
				if t.Type == "webide" {
					archs = []string{}
				}
				image["archs"] = archs
			}
		}
		if resource, ok := task["resource"].(map[string]any); ok {
			if _, exists := resource["gpu"]; !exists {
				resource["gpu"] = map[string]any{"count": 0}
			}
			if gpu, ok := resource["gpu"].(map[string]any); ok {
				if _, exists := gpu["count"]; !exists {
					gpu["count"] = 0
				}
			}
			for _, optional := range []string{"network", "vgpu"} {
				value, exists := resource[optional]
				if !exists || (value == nil && t.Type != "webide") {
					resource[optional] = map[string]any{"enabled": false}
				}
			}
		}
	}
	for _, key := range []string{"envs", "volumeMounts", "forwards"} {
		value, exists := t.Data[key]
		// Only these pages explicitly normalize null forwards before validation.
		legacyForwards := key == "forwards" && (t.Type == "custom" || len(t.TaskKeys()) == 2)
		if !exists || (value == nil && legacyForwards) {
			t.Data[key] = []any{}
		}
	}
	if _, exists := t.Data["alertEnabled"]; !exists {
		t.Data["alertEnabled"] = false
	}
	if _, exists := t.Data["cpuPinningEnabled"]; !exists {
		t.Data["cpuPinningEnabled"] = false
	}
	return nil
}

func (t *Template) TaskKeys() []string {
	if t.Type == "pytorch" || t.Type == "tensorflow" {
		return []string{"ps", "worker"}
	}
	return []string{"task"}
}
