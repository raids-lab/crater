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
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestResourceErrorsIdentifyFormPaths(t *testing.T) {
	for _, role := range []string{"task", "ps", "worker"} {
		for _, field := range []string{"cpu", "memory"} {
			path := role + ".resource." + field
			for _, rawValue := range []string{`1.5`, `-1`, `"8Gi"`, `"8"`, `true`, `9223372036854775808`} {
				t.Run(path+"/"+rawValue, func(t *testing.T) {
					newSource := func() *Template {
						source := fixture(t)
						if role != "task" {
							source.Type = "pytorch"
							source.Data["ps"] = source.Data["task"]
							source.Data["worker"] = fixture(t).Data["task"]
							source.Data["ps"].(map[string]any)["taskName"] = "master"
							source.Data["worker"].(map[string]any)["taskName"] = "worker"
							delete(source.Data, "task")
						}
						return source
					}
					checkError := func(err error) {
						t.Helper()
						if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "non-negative integer") || strings.Contains(err.Error(), "cannot unmarshal") {
							t.Fatalf("missing useful resource error: %v", err)
						}
						if field == "memory" && !strings.Contains(err.Error(), "GiB") {
							t.Fatalf("missing unit: %v", err)
						}
					}
					source := newSource()
					before, _ := json.Marshal(source)
					checkError(source.SetJSON(path + "=" + rawValue))
					after, _ := json.Marshal(source)
					if string(before) != string(after) {
						t.Fatal("invalid resource override changed the source")
					}
					// Whole-object replacement must retain the specific nested path.
					checkError(source.SetJSON(role + ".resource=" + fmt.Sprintf(`{"%s":%s}`, field, rawValue)))
					// Import invalid values without --set to exercise saved files/jobs.
					var value any
					if err := json.Unmarshal([]byte(rawValue), &value); err != nil {
						t.Fatal(err)
					}
					source.Data[role].(map[string]any)["resource"].(map[string]any)[field] = value
					encoded, _ := json.Marshal(source)
					imported, err := Parse(encoded, source.Type)
					if err != nil {
						t.Fatal(err)
					}
					if err := imported.Normalize(); err != nil {
						t.Fatal(err)
					}
					_, err = imported.Build("alice")
					checkError(err)
				})
			}
		}
	}
}

func TestSharedWebMigrationFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/migrations.json")
	if err != nil {
		t.Fatal(err)
	}
	var groups []struct {
		Cases          []struct{ Name, Type, Version string }
		Data, Expected map[string]any
	}
	if err := json.Unmarshal(raw, &groups); err != nil {
		t.Fatal(err)
	}
	for _, group := range groups {
		want, err := json.Marshal(group.Expected)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range group.Cases {
			t.Run(tc.Name, func(t *testing.T) {
				input, err := json.Marshal(Template{Type: tc.Type, Version: tc.Version, Data: group.Data})
				if err != nil {
					t.Fatal(err)
				}
				result, err := Parse(input, tc.Type)
				if err != nil {
					t.Fatal(err)
				}
				got, err := json.Marshal(result.Data)
				if err != nil {
					t.Fatal(err)
				}
				if result.Version != CurrentVersion || string(got) != string(want) {
					t.Fatalf("got %s %s, want %s %s", result.Version, got, CurrentVersion, want)
				}
			})
		}
	}
}

func fixture(t *testing.T) *Template {
	t.Helper()
	raw, err := os.ReadFile("testdata/custom.json")
	if err != nil {
		t.Fatal(err)
	}
	result, err := Parse(raw, "custom")
	if err != nil {
		t.Fatal(err)
	}
	if err := result.Normalize(); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestOverridesRequestAndCloneSnapshot(t *testing.T) {
	source := fixture(t)
	for _, override := range []string{`jobName="retry"`, `task.command="bash retry.sh"`, `task.resource.cpu=8`, `alertEnabled=false`, `envs=[]`} {
		if err := source.SetJSON(override); err != nil {
			t.Fatal(err)
		}
	}
	requests, err := source.Build("alice")
	if err != nil {
		t.Fatal(err)
	}
	req := requests.Training
	if req.Name != "retry" || *req.Command != "bash retry.sh" || req.Resource["cpu"] != "8" || req.Resource["rdma/example"] != "1" || req.Resource["vendor.example/vmemory"] != "20" {
		t.Fatalf("request = %#v", req)
	}
	if req.AlertEnabled || req.SysAdminEnabled || !req.CpuPinningEnabled || len(req.VolumeMounts) != 2 || len(req.Forwards) != 1 {
		t.Fatalf("common = %#v", req.JobCommonRequest)
	}
	if len(req.Envs) != 1 || req.Envs[0].Value != "/home/alice/tensorboard-runs/__CRATER_JOB_NAME__" {
		t.Fatalf("envs=%#v", req.Envs)
	}
	if req.Selectors[0].Operator != "NotIn" || req.Selectors[0].Values[0] != "node-a" {
		t.Fatal(req.Selectors)
	}
	again, err := Parse([]byte(req.Template), "custom")
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Normalize(); err != nil {
		t.Fatal(err)
	}
	repeated, err := again.Build("alice")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(req, repeated.Training) {
		t.Fatalf("clone changed effective request\n%#v\n%#v", req, repeated.Training)
	}
}

func TestAllJobTypesAndLegacyImages(t *testing.T) {
	for typ := range oldestVersions {
		t.Run(typ, func(t *testing.T) {
			source := fixture(t)
			source.Type = typ
			delete(source.Data, "alertEnabled")
			task := source.Data["task"].(map[string]any)
			task["image"] = "example/legacy:v1"
			if typ == "webide" {
				task["image"] = map[string]any{"imageLink": "example/image:v1"}
			}
			resource := task["resource"].(map[string]any)
			delete(resource, "network")
			delete(resource, "vgpu")
			if typ == "pytorch" || typ == "tensorflow" {
				task["taskName"] = "master"
				if typ == "tensorflow" {
					task["taskName"] = "ps"
				}
				task["replicas"] = float64(1)
				task["ports"] = []any{map[string]any{"name": "worker", "port": float64(23456)}}
				source.Data["ps"] = task
				worker := map[string]any{}
				for k, v := range task {
					worker[k] = v
				}
				worker["taskName"] = "worker"
				worker["replicas"] = float64(3)
				source.Data["worker"] = worker
				delete(source.Data, "task")
			}
			if err := source.Normalize(); err != nil {
				t.Fatal(err)
			}
			result, err := source.Build("alice")
			if err != nil {
				t.Fatal(err)
			}
			if typ == "pytorch" || typ == "tensorflow" {
				if len(result.Distributed.Tasks) != 2 || result.Distributed.Tasks[1].Replicas != 3 || result.Distributed.Tasks[0].Image.Archs[0] != "linux/amd64" {
					t.Fatal(result)
				}
			} else {
				wantArchs := []string{"linux/amd64"}
				if typ == "webide" {
					wantArchs = []string{}
				}
				if !reflect.DeepEqual(result.Interactive.Image.Archs, wantArchs) || result.Interactive.Resource["memory"] != "8Gi" {
					t.Fatal(result)
				}
			}
			wantLogDir := "/home/alice/tensorboard-runs/__CRATER_JOB_NAME__"
			if typ == "webide" {
				wantLogDir = "/home/alice/workspace/tensorboard-runs/__CRATER_JOB_NAME__"
			}
			common := result.Interactive.JobCommonRequest
			if typ == "pytorch" || typ == "tensorflow" {
				common = result.Distributed.JobCommonRequest
			}
			if got := common.Envs[len(common.Envs)-1].Value; got != wantLogDir {
				t.Fatalf("default log directory = %q, want %q", got, wantLogDir)
			}
			var saved Template
			if err := json.Unmarshal([]byte(common.Template), &saved); err != nil {
				t.Fatal(err)
			}
			if saved.Data["tensorboardLogDir"] != "" {
				t.Fatalf("saved log directory = %v", saved.Data["tensorboardLogDir"])
			}
			if common.AlertEnabled || saved.Data["alertEnabled"] != false {
				t.Fatal("missing alertEnabled must default to false in the request and snapshot")
			}
			again, err := Parse([]byte(common.Template), typ)
			if err != nil {
				t.Fatal(err)
			}
			if err := again.Normalize(); err != nil {
				t.Fatal(err)
			}
			cloned, err := again.Build("bob")
			if err != nil {
				t.Fatal(err)
			}
			cloneCommon := cloned.Interactive.JobCommonRequest
			if typ == "pytorch" || typ == "tensorflow" {
				cloneCommon = cloned.Distributed.JobCommonRequest
			}
			wantCloneLogDir := strings.Replace(wantLogDir, "/alice/", "/bob/", 1)
			if got := cloneCommon.Envs[len(cloneCommon.Envs)-1].Value; got != wantCloneLogDir {
				t.Fatalf("clone log directory = %q, want %q", got, wantCloneLogDir)
			}
		})
	}
}

func TestWebIDEExplicitLogDirectory(t *testing.T) {
	source := fixture(t)
	source.Type = "webide"
	if err := source.SetJSON(`tensorboardLogDir="/shared/logs"`); err != nil {
		t.Fatal(err)
	}
	requests, err := source.Build("alice")
	if err != nil {
		t.Fatal(err)
	}
	if got := requests.Interactive.Envs[len(requests.Interactive.Envs)-1].Value; got != "/shared/logs" {
		t.Fatalf("explicit log directory changed to %q", got)
	}
	again, err := Parse([]byte(requests.Interactive.Template), "webide")
	if err != nil {
		t.Fatal(err)
	}
	if again.Data["tensorboardLogDir"] != "/shared/logs" {
		t.Fatalf("explicit directory was not preserved in the template: %v", again.Data["tensorboardLogDir"])
	}
	cloned, err := again.Build("bob")
	if err != nil {
		t.Fatal(err)
	}
	if got := cloned.Interactive.Envs[len(cloned.Interactive.Envs)-1].Value; got != "/shared/logs" {
		t.Fatalf("clone changed explicit directory to %q", got)
	}
}

func TestOmittedLogDirectoryStaysOmittedInSnapshot(t *testing.T) {
	source := fixture(t)
	delete(source.Data, "tensorboardLogDir")
	requests, err := source.Build("alice")
	if err != nil {
		t.Fatal(err)
	}
	var saved Template
	if err := json.Unmarshal([]byte(requests.Training.Template), &saved); err != nil {
		t.Fatal(err)
	}
	if _, exists := saved.Data["tensorboardLogDir"]; exists {
		t.Fatal("omitted log directory was added to the snapshot")
	}
	if got := requests.Training.Envs[len(requests.Training.Envs)-1].Value; got != "/home/alice/tensorboard-runs/__CRATER_JOB_NAME__" {
		t.Fatalf("request did not resolve the default directory: %q", got)
	}
}

func TestImportedFieldsUseExactNames(t *testing.T) {
	for _, alias := range []string{"sysadminEnabled", "sysadminenabled", "SysAdminEnabled"} {
		t.Run(alias, func(t *testing.T) {
			source := fixture(t)
			source.Data["sysAdminEnabled"] = true
			source.Data[alias] = true
			source.Data["nodeSelector"].(map[string]any)["Mode"] = "include"
			source.Data["task"].(map[string]any)["resource"].(map[string]any)["CPU"] = float64(99)
			source.Data["envs"].([]any)[0].(map[string]any)["Name"] = "WRONG"
			raw, err := json.Marshal(source)
			if err != nil {
				t.Fatal(err)
			}
			imported, err := Parse(raw, "custom")
			if err != nil {
				t.Fatal(err)
			}
			if err := imported.Normalize(); err != nil {
				t.Fatal(err)
			}
			for i, optIn := range []bool{false, true, false} {
				if i > 0 {
					if err := imported.Set("sysAdminEnabled", optIn); err != nil {
						t.Fatal(err)
					}
				}
				requests, err := imported.Build("alice")
				if err != nil {
					t.Fatal(err)
				}
				req := requests.Training
				if req.SysAdminEnabled != optIn || req.Selectors[0].Operator != "NotIn" || req.Resource["cpu"] != "4" || req.Envs[0].Name != "KEEP" {
					t.Fatalf("case aliases changed the request: %#v", req)
				}
			}
		})
	}
}

func TestCaseAliasesCannotSupplyRequiredFields(t *testing.T) {
	for _, path := range []string{"jobName", "task.resource.cpu", "envs.name"} {
		t.Run(path, func(t *testing.T) {
			source := fixture(t)
			parts := strings.Split(path, ".")
			parent := source.Data
			for _, key := range parts[:len(parts)-1] {
				if key == "envs" {
					parent = parent[key].([]any)[0].(map[string]any)
				} else {
					parent = parent[key].(map[string]any)
				}
			}
			name := parts[len(parts)-1]
			parent[strings.ToUpper(name)] = parent[name]
			delete(parent, name)
			if _, err := source.Build("alice"); err == nil {
				t.Fatalf("case alias supplied required field %s", path)
			}
		})
	}
}

func TestTemplateEnvelopeUsesExactNames(t *testing.T) {
	for _, field := range []string{"type", "version", "data"} {
		raw, err := json.Marshal(fixture(t))
		if err != nil {
			t.Fatal(err)
		}
		var envelope map[string]any
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatal(err)
		}
		envelope[strings.ToUpper(field)] = envelope[field]
		delete(envelope, field)
		raw, err = json.Marshal(envelope)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(raw, "custom"); err == nil {
			t.Errorf("accepted a nonstandard %s field", field)
		}
	}
}

func TestInvalidTemplatesAndOverrides(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `{"type":"custom","version":"future","data":{}}`, `{"type":"custom","version":"20261103","data":[]}`, `{"type":"jupyter","version":"20261103","data":{}}`, `{"type":"custom","version":"20261103","data":{}} {}`} {
		if _, err := Parse([]byte(raw), "custom"); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, override := range []string{`task.resource.cpu="8"`, `task.resource.cpu=1.5`, `task.resource.cpu=-1`, `task.resource.cpux=8`, `Task.resource.cpu=8`, `task.resource.CPU=8`, `nodeSelector={"Enable":true}`, `envs=null`, `envs=[null]`, `nodeSelector={"enabled":true}`, `nodeSelector.mode=null`, `worker.replicas=2`, `task.ports=[]`, `envs.0.name="x"`, `jobName=unquoted`, `version="future"`, `task..image="x"`} {
		if err := fixture(t).SetJSON(override); err == nil {
			t.Errorf("accepted %s", override)
		}
	}
	for _, override := range []string{`nodeSelector.mode="wrong"`, `nodeSelector.nodes=[]`, `task.resource.gpu.count=2`, `jobName=""`} {
		source := fixture(t)
		if strings.HasPrefix(override, "task.resource.gpu") {
			_ = source.SetJSON(`task.resource.gpu.model=""`)
		}
		if err := source.SetJSON(override); err != nil {
			t.Fatal(err)
		}
		if _, err := source.Build("alice"); err == nil {
			t.Errorf("built invalid %s", override)
		}
	}
}

func TestDisableNodesAndFreshSysAdminOptIn(t *testing.T) {
	source := fixture(t)
	for _, override := range []string{`nodeSelector.enable=false`, `nodeSelector.nodes=[]`, `sysAdminEnabled=true`, `task.resource.gpu.count=0`} {
		if err := source.SetJSON(override); err != nil {
			t.Fatal(err)
		}
	}
	req, err := source.Build("alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Training.Selectors) != 0 || !req.Training.SysAdminEnabled || len(req.Training.Resource) != 2 {
		t.Fatal(req)
	}
	again, err := Parse([]byte(req.Training.Template), "custom")
	if err != nil {
		t.Fatal(err)
	}
	if again.Data["sysAdminEnabled"] != false {
		t.Fatal("clone retained SYS_ADMIN")
	}
}

func TestNodeOverridesEnableRestrictions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		overrides []string
		enabled   bool
	}{
		{"unchanged", nil, false},
		{"whole object", []string{`nodeSelector={"mode":"exclude","nodes":["node-b"]}`}, true},
		{"explicitly disabled object", []string{`nodeSelector={"enable":false,"mode":"exclude","nodes":["node-b"]}`}, false},
		{"node list", []string{`nodeSelector.nodes=["node-b"]`}, true},
		{"clear disabled list", []string{`nodeSelector.nodes=[]`}, false},
		{"mode only", []string{`nodeSelector.mode="exclude"`}, false},
		{"disable after setting nodes", []string{`nodeSelector.nodes=["node-b"]`, `nodeSelector.enable=false`}, false},
		{"set nodes after disabling", []string{`nodeSelector.enable=false`, `nodeSelector.nodes=["node-b"]`}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := fixture(t)
			source.Data["nodeSelector"].(map[string]any)["enable"] = false
			for _, expression := range tc.overrides {
				if err := source.SetJSON(expression); err != nil {
					t.Fatal(err)
				}
			}
			requests, err := source.Build("alice")
			if err != nil {
				t.Fatal(err)
			}
			selectors := requests.Training.Selectors
			if tc.enabled {
				if len(selectors) != 1 || selectors[0].Operator != "NotIn" || !reflect.DeepEqual(selectors[0].Values, []string{"node-b"}) {
					t.Fatalf("node override was not applied: %#v", selectors)
				}
			} else if len(selectors) != 0 {
				t.Fatalf("disabled restrictions were submitted: %#v", selectors)
			}
			var saved Template
			if err := json.Unmarshal([]byte(requests.Training.Template), &saved); err != nil {
				t.Fatal(err)
			}
			if got := saved.Data["nodeSelector"].(map[string]any)["enable"]; got != tc.enabled {
				t.Fatalf("saved enable = %v, want %v", got, tc.enabled)
			}
		})
	}
}

func TestInvalidNullFieldsAreRejected(t *testing.T) {
	for _, tc := range []struct {
		path  string
		value any
	}{
		{"alertEnabled", nil},
		{"cpuPinningEnabled", nil},
		{"tensorboardLogDir", nil},
		{"nodeSelector", nil},
		{"nodeSelector.enable", nil},
		{"nodeSelector.mode", nil},
		{"nodeSelector.nodes", []any{nil}},
		{"envs", nil},
		{"envs", []any{nil}},
		{"envs", []any{map[string]any{"name": "EXAMPLE", "value": nil}}},
		{"volumeMounts", nil},
		{"volumeMounts", []any{nil}},
		{"forwards", []any{nil}},
		{"task.image", nil},
		{"task.image.archs", nil},
		{"task.image.archs", []any{nil}},
		{"task.resource.gpu", nil},
		{"task.resource.gpu.count", nil},
		{"task.resource.network.enabled", nil},
		{"task.resource.vgpu.models", []any{map[string]any{"label": "vendor.example/vmemory", "value": nil}}},
		{"task.command", nil},
		{"task.shell", nil},
		{"task.workingDir", nil},
		{"task.ports", nil},
	} {
		t.Run(tc.path, func(t *testing.T) {
			source := fixture(t)
			parts := strings.Split(tc.path, ".")
			parent := source.Data
			for _, key := range parts[:len(parts)-1] {
				parent = parent[key].(map[string]any)
			}
			parent[parts[len(parts)-1]] = tc.value
			if err := source.Normalize(); err != nil {
				t.Fatal(err)
			}
			_, err := source.Build("alice")
			if err == nil || !strings.Contains(err.Error(), tc.path) || !strings.Contains(err.Error(), "null") {
				t.Fatalf("expected a field-specific null error, got %v", err)
			}
		})
	}
}

func TestPageSpecificNullCompatibility(t *testing.T) {
	for _, typ := range []string{"custom", "jupyter", "webide"} {
		for _, field := range []string{"forwards", "network", "vgpu"} {
			t.Run(typ+"/"+field, func(t *testing.T) {
				source := fixture(t)
				source.Type = typ
				if field == "forwards" {
					source.Data[field] = nil
				} else {
					source.Data["task"].(map[string]any)["resource"].(map[string]any)[field] = nil
				}
				if err := source.Normalize(); err != nil {
					t.Fatal(err)
				}
				_, err := source.Build("alice")
				compatible := typ != "webide" && (field != "forwards" || typ == "custom")
				if (err == nil) != compatible {
					t.Fatalf("compatible=%v, error=%v", compatible, err)
				}
			})
		}
	}
}

func TestNodeNormalizationDoesNotRewriteSnapshot(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		source := fixture(t)
		original := map[string]any{"enable": enabled, "mode": "exclude", "nodes": []any{" node-a ", "node-a", "", "node-b"}}
		source.Data["nodeSelector"] = original
		requests, err := source.Build("alice")
		if err != nil {
			t.Fatal(err)
		}
		selectors := requests.Training.Selectors
		if enabled {
			if len(selectors) != 1 || !reflect.DeepEqual(selectors[0].Values, []string{"node-a", "node-b"}) || selectors[0].Operator != "NotIn" {
				t.Fatalf("unexpected effective selectors: %#v", selectors)
			}
		} else if len(selectors) != 0 {
			t.Fatal("disabled nodes produced selectors")
		}
		saved, err := Parse([]byte(requests.Training.Template), "custom")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(saved.Data["nodeSelector"], original) {
			t.Fatalf("snapshot changed node input: %#v", saved.Data["nodeSelector"])
		}
		if err := saved.Normalize(); err != nil {
			t.Fatal(err)
		}
		cloned, err := saved.Build("alice")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(cloned.Training, requests.Training) {
			t.Fatal("restoring the saved template changed the request")
		}
	}
}

func TestWebIDEImageCompatibility(t *testing.T) {
	for _, archs := range [][]string{{}, {"linux/arm64"}, {"linux/amd64", "linux/arm64"}} {
		source := fixture(t)
		source.Type = "webide"
		source.Data["task"].(map[string]any)["image"].(map[string]any)["archs"] = archs
		if err := source.Normalize(); err != nil {
			t.Fatal(err)
		}
		requests, err := source.Build("alice")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(requests.Interactive.Image.Archs, archs) {
			t.Fatalf("explicit archs changed: %v", requests.Interactive.Image.Archs)
		}
	}
	source := fixture(t)
	source.Type = "webide"
	source.Data["task"].(map[string]any)["image"] = "example/legacy:v1"
	if err := source.Normalize(); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Build("alice"); err == nil {
		t.Fatal("WebIDE must require an image object, like its web form")
	}
}

func TestWholeObjectOverrideKeepsWebFormFields(t *testing.T) {
	source := fixture(t)
	if err := source.SetJSON(`task={"resource":{"cpu":2,"memory":4},"image":{"imageLink":"example/new:v1"},"workingDir":"/workspace"}`); err != nil {
		t.Fatal(err)
	}
	if err := source.Normalize(); err != nil {
		t.Fatal(err)
	}
	requests, err := source.Build("alice")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot Template
	if err := json.Unmarshal([]byte(requests.Training.Template), &snapshot); err != nil {
		t.Fatal(err)
	}
	task := snapshot.Data["task"].(map[string]any)
	if task["taskName"] != "training" || task["replicas"] != float64(1) || task["ports"] == nil {
		t.Fatal(task)
	}
	resource := task["resource"].(map[string]any)
	if resource["gpu"].(map[string]any)["count"] != float64(0) || resource["network"] == nil || resource["vgpu"] == nil {
		t.Fatal(resource)
	}
	if requests.Training.Resource["memory"] != "4Gi" || len(requests.Training.Resource) != 2 {
		t.Fatal(requests.Training.Resource)
	}
}

func TestResourceNamesCannotOverwriteRequests(t *testing.T) {
	for _, expression := range []string{
		`task.resource.network.model="cpu"`,
		`task.resource.network.model="memory"`,
		`task.resource.network.model="vendor.example/gpu"`,
		`task.resource.network.model=" rdma/example "`,
		`task.resource.vgpu.models=[{"label":"cpu","value":1}]`,
		`task.resource.vgpu.models=[{"label":"memory","value":1}]`,
		`task.resource.vgpu.models=[{"label":"vendor.example/gpu","value":1}]`,
		`task.resource.vgpu.models=[{"label":"rdma/example","value":1}]`,
		`task.resource.vgpu.models=[{"label":"vendor.example/memory","value":1},{"label":"vendor.example/memory","value":2}]`,
	} {
		t.Run(expression, func(t *testing.T) {
			source := fixture(t)
			if err := source.SetJSON(expression); err != nil {
				t.Fatal(err)
			}
			if _, err := source.Build("alice"); err == nil {
				t.Fatal("accepted conflicting resource")
			}
		})
	}
}

func distributedFixture(t *testing.T, typ string) *Template {
	source := fixture(t)
	source.Type = typ
	task := source.Data["task"].(map[string]any)
	task["taskName"] = "master"
	if typ == "tensorflow" {
		task["taskName"] = "ps"
	}
	task["replicas"] = float64(1)
	raw, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	var worker map[string]any
	if err := json.Unmarshal(raw, &worker); err != nil {
		t.Fatal(err)
	}
	worker["taskName"] = "worker"
	source.Data["ps"], source.Data["worker"] = task, worker
	delete(source.Data, "task")
	return source
}

func TestDistributedTemplateConstraints(t *testing.T) {
	for _, typ := range []string{"pytorch", "tensorflow"} {
		for _, expression := range []string{`ps.taskName="coordinator"`, `worker.taskName="other"`, `worker.resource.network.enabled=false`, `worker.resource.network.model="rdma/other"`} {
			t.Run(typ+"/"+expression, func(t *testing.T) {
				source := distributedFixture(t, typ)
				if err := source.SetJSON(expression); err != nil {
					t.Fatal(err)
				}
				if _, err := source.Build("alice"); err == nil {
					t.Fatal("accepted invalid distributed configuration")
				}
				raw, err := json.Marshal(source)
				if err != nil {
					t.Fatal(err)
				}
				imported, err := Parse(raw, typ)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := imported.Build("alice"); err == nil {
					t.Fatal("import bypassed constraint")
				}
			})
		}
		source := distributedFixture(t, typ)
		if _, err := source.Build("alice"); err != nil {
			t.Fatal(err)
		}
		for _, expression := range []string{`ps.resource.network.enabled=false`, `worker.resource.network.enabled=false`, `worker.resource.network.model="rdma/other"`} {
			if err := source.SetJSON(expression); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := source.Build("alice"); err != nil {
			t.Fatal(err)
		}
	}
}

// Check CLI requests, saved snapshots and restore behavior against expected
// field semantics, ignoring optional-field JSON spelling and whitespace.
func TestRequestAndSnapshotFixtures(t *testing.T) {
	raw, err := os.ReadFile("testdata/requests.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Username string
		Input          json.RawMessage
		Request        map[string]any
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			var envelope Template
			if err := json.Unmarshal(tc.Input, &envelope); err != nil {
				t.Fatal(err)
			}
			source, err := Parse(tc.Input, envelope.Type)
			if err != nil {
				t.Fatal(err)
			}
			if err := source.Normalize(); err != nil {
				t.Fatal(err)
			}
			built, err := source.Build(tc.Username)
			if err != nil {
				t.Fatal(err)
			}
			var req any = built.Interactive
			if source.Type == "custom" {
				req = built.Training
			} else if len(source.TaskKeys()) == 2 {
				req = built.Distributed
			}
			encoded, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			snapshot := got["template"].(string)
			delete(got, "template")
			for _, key := range []string{"sysAdminEnabled", "cpuPinningEnabled"} {
				if _, ok := got[key]; !ok {
					got[key] = false
				}
			}
			for _, key := range []string{"envs", "forwards", "selectors", "volumeMounts"} {
				if _, ok := got[key]; !ok {
					got[key] = []any{}
				}
			}
			if tasks, ok := got["tasks"].([]any); ok {
				for _, task := range tasks {
					v := task.(map[string]any)
					if _, ok := v["ports"]; !ok {
						v["ports"] = []any{}
					}
				}
			}
			if !reflect.DeepEqual(got, tc.Request) {
				t.Fatalf("request=%s\nexpected=%v", encoded, tc.Request)
			}
			var saved Template
			if err := json.Unmarshal([]byte(snapshot), &saved); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved.Data, envelope.Data) {
				t.Fatalf("snapshot differs: %s", snapshot)
			}
			restored, err := Parse([]byte(snapshot), source.Type)
			if err != nil {
				t.Fatal(err)
			}
			again, err := restored.Build(tc.Username)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(built, again) {
				t.Fatal("restored request differs")
			}
		})
	}
}
