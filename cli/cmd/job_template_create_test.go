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
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/raids-lab/crater/cli/internal/jobtemplate"
	"github.com/spf13/cobra"
)

func customTemplateCommand(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "custom"}
	addCreateCommonFlags(cmd)
	addTemplateSourceFlags(cmd)
	cmd.Flags().String("command", "", "")
	cmd.Flags().String("shell", "sh", "")
	cmd.Flags().String("working-dir", "/workspace", "")
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func loadTemplateFixture(t *testing.T) *jobtemplate.Template {
	t.Helper()
	raw, err := os.ReadFile("../internal/jobtemplate/testdata/custom.json")
	if err != nil {
		t.Fatal(err)
	}
	source, err := jobtemplate.Parse(raw, "custom")
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Normalize(); err != nil {
		t.Fatal(err)
	}
	return source
}

func TestTemplateFlagsOnlyOverrideExplicitValues(t *testing.T) {
	source := loadTemplateFixture(t)
	before, err := prepareTemplateRequests(source, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := applyTemplateOverrides(customTemplateCommand(t), source); err != nil {
		t.Fatal(err)
	}
	after, err := prepareTemplateRequests(source, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("flag defaults changed template")
	}
	cmd := customTemplateCommand(t, "--name", "retry", "--cpu", "6", "--memory", "16384Mi", "--alert=false", "--env", "NEW=value", "--volume", "user/new:/new", "--selector", "kubernetes.io/hostname=NotIn:node-b", "--set", "task.resource.cpu=9")
	if err := applyTemplateOverrides(cmd, source); err != nil {
		t.Fatal(err)
	}
	result, err := prepareTemplateRequests(source, "alice")
	if err != nil {
		t.Fatal(err)
	}
	req := result.Training
	if req.Name != "retry" || req.AlertEnabled || req.Resource["cpu"] != "9" || req.Resource["memory"] != "16Gi" || req.Selectors[0].Values[0] != "node-b" {
		t.Fatal(req)
	}
	if len(req.VolumeMounts) != 2 || req.VolumeMounts[0].DatasetID != 7 || req.VolumeMounts[1].SubPath != "user/new" {
		t.Fatal(req.VolumeMounts)
	}
	if req.Envs[0].Name != "NEW" || len(req.Envs) != 2 {
		t.Fatal(req.Envs)
	}
	if source.Data["tensorboardLogDir"] != "" {
		t.Fatal("validation resolved username in original template")
	}
}

func TestTemplateSourceConflictsBeforeCredentials(t *testing.T) {
	for _, args := range [][]string{
		{"--file", "request.json", "--from-job", "source"},
		{"--from-template", "template.json", "--from-job", "source"},
		{"--set", "alertEnabled=false"},
		{"--from-template", ""},
		{"--from-job", "source", "--template", "old"},
	} {
		handled, err := tryCreateFromTemplate(customTemplateCommand(t, args...))
		if !handled || err == nil {
			t.Fatalf("args=%v handled=%v error=%v", args, handled, err)
		}
	}
}

func TestTemplateMemory(t *testing.T) {
	for value, want := range map[string]int64{"8Gi": 8, "8192Mi": 8, "1Ti": 1024, "8589934592": 8, "0": 0} {
		got, err := templateMemoryGiB(value)
		if err != nil || got != want {
			t.Fatalf("%s: %d %v", value, got, err)
		}
	}
	for _, value := range []string{"-1Gi", "512Mi", "garbage", "1e999Gi"} {
		if _, err := templateMemoryGiB(value); err == nil {
			t.Errorf("accepted %s", value)
		}
	}
}

func TestTemplateImageCaseAliasFailsBeforeSubmission(t *testing.T) {
	source := loadTemplateFixture(t)
	image := source.Data["task"].(map[string]any)["image"].(map[string]any)
	image["ImageLink"] = image["imageLink"]
	delete(image, "imageLink")
	if _, err := prepareTemplateRequests(source, "alice"); err == nil {
		t.Fatal("accepted a case alias in place of the required imageLink")
	}
}

func templateForType(t *testing.T, typ string) *jobtemplate.Template {
	t.Helper()
	source := loadTemplateFixture(t)
	source.Type = typ
	if typ == "pytorch" || typ == "tensorflow" {
		source.Data["ps"] = source.Data["task"]
		source.Data["worker"] = loadTemplateFixture(t).Data["task"]
		delete(source.Data, "task")
	}
	return source
}

func TestTemplateValidationBoundaries(t *testing.T) {
	for _, typ := range []string{"custom", "jupyter", "webide", "pytorch", "tensorflow"} {
		t.Run(typ, func(t *testing.T) {
			taskKey := templateForType(t, typ).TaskKeys()[0]
			for _, expression := range []string{
				`nodeSelector.mode=""`,
				taskKey + `.resource.vgpu.models=[{"label":"vendor.example/vmemory"}]`,
				`tensorboardLogDir=" /shared/logs"`,
				`tensorboardLogDir=" "`,
				`forwards=[{"name":" metrics ","port":8080}]`,
				`volumeMounts=[{"type":1,"subPath":"user","mountPath":" /workspace"}]`,
				`jobName="` + strings.Repeat("😀", 21) + `"`,
			} {
				t.Run(expression, func(t *testing.T) {
					source := templateForType(t, typ)
					if err := source.SetJSON(expression); err != nil {
						t.Fatal(err)
					}
					if err := source.Normalize(); err != nil {
						t.Fatal(err)
					}
					if _, err := prepareTemplateRequests(source, "alice"); err == nil {
						t.Fatal("accepted invalid override")
					}
					// Importing the same invalid form must fail as well.
					raw, err := json.Marshal(source)
					if err != nil {
						t.Fatal(err)
					}
					imported, err := jobtemplate.Parse(raw, typ)
					if err != nil {
						t.Fatal(err)
					}
					if err := imported.Normalize(); err != nil {
						t.Fatal(err)
					}
					if _, err := prepareTemplateRequests(imported, "alice"); err == nil {
						t.Fatal("accepted invalid imported form")
					}
				})
			}
			for _, missingSelector := range []bool{false, true} {
				source := templateForType(t, typ)
				if missingSelector {
					delete(source.Data, "nodeSelector")
				} else {
					delete(source.Data["nodeSelector"].(map[string]any), "enable")
				}
				if err := source.Normalize(); err != nil {
					t.Fatal(err)
				}
				if _, err := prepareTemplateRequests(source, "alice"); err == nil {
					t.Fatal("missing nodeSelector.enable was treated as false")
				}
			}
		})
	}
}

func TestTemplateValidBoundaryRoundTrip(t *testing.T) {
	for _, typ := range []string{"custom", "jupyter", "webide", "pytorch", "tensorflow"} {
		t.Run(typ, func(t *testing.T) {
			source := templateForType(t, typ)
			for _, key := range source.TaskKeys() {
				if err := source.SetJSON(key + `.resource.vgpu.models=[{"label":"vendor.example/vmemory","value":0}]`); err != nil {
					t.Fatal(err)
				}
			}
			source.Data["jobName"] = strings.Repeat("😀", 20)
			source.Data["tensorboardLogDir"] = "/shared/logs "
			delete(source.Data["nodeSelector"].(map[string]any), "mode")
			requests, err := prepareTemplateRequests(source, "alice")
			if err != nil {
				t.Fatal(err)
			}
			common := requests.Interactive.JobCommonRequest
			resources := requests.Interactive.Resource
			if len(source.TaskKeys()) == 2 {
				common = requests.Distributed.JobCommonRequest
				resources = requests.Distributed.Tasks[0].Resource
			}
			if len(common.Selectors) != 1 || common.Selectors[0].Operator != "In" || resources["vendor.example/vmemory"] != "0" {
				t.Fatalf("incorrect defaults or explicit zero: %#v, %#v", common.Selectors, resources)
			}
			if common.Envs[len(common.Envs)-1].Value != "/shared/logs" {
				t.Fatal("request did not trim the valid log directory")
			}
			cloned, err := jobtemplate.Parse([]byte(common.Template), typ)
			if err != nil {
				t.Fatal(err)
			}
			if cloned.Data["tensorboardLogDir"] != "/shared/logs " {
				t.Fatal("snapshot changed the valid original log directory")
			}
			if err := cloned.Normalize(); err != nil {
				t.Fatal(err)
			}
			again, err := prepareTemplateRequests(cloned, "alice")
			if err != nil || !reflect.DeepEqual(requests, again) {
				t.Fatalf("restoring changed the request or snapshot: %v", err)
			}
		})
	}
}
