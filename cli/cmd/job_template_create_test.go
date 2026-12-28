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
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/raids-lab/crater/cli/internal/i18n"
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
	if err := applyFormOverrides(customTemplateCommand(t), source, true); err != nil {
		t.Fatal(err)
	}
	after, err := prepareTemplateRequests(source, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("flag defaults changed template")
	}
	cmd := customTemplateCommand(t, "--name", "retry", "--cpu", "6", "--memory", "16", "--alert=false", "--env", "NEW=value", "--volume", "user/new:/new", "--selector", "kubernetes.io/hostname=NotIn:node-b", "--set", "task.resource.cpu=9")
	if err := applyFormOverrides(cmd, source, true); err != nil {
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

func TestTemplateMountsAfterOverrides(t *testing.T) {
	source := loadTemplateFixture(t)
	// Replacing the workspace retains the dataset mounted at /data.
	cmd := customTemplateCommand(t, "--volume", "user:/./data/")
	if err := applyFormOverrides(cmd, source, true); err != nil {
		t.Fatal(err)
	}
	want := i18n.T("err_duplicate_mount_path", 0, 1, "/data")
	if _, err := prepareTemplateRequests(source, "alice"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected a mount conflict at /data, got %v", err)
	}

	// A later override can resolve the conflict without rewriting the path.
	source = loadTemplateFixture(t)
	cmd = customTemplateCommand(t, "--volume", "user:/data", "--dataset", "9:/data/cache/")
	if err := applyFormOverrides(cmd, source, true); err != nil {
		t.Fatal(err)
	}
	result, err := prepareTemplateRequests(source, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if mounts := result.Training.VolumeMounts; len(mounts) != 2 || mounts[0].MountPath != "/data" || mounts[1].MountPath != "/data/cache/" {
		t.Fatal(mounts)
	}
}

func TestTemplateSourceConflictsBeforeCredentials(t *testing.T) {
	for _, args := range [][]string{
		{"--file", "request.json", "--from-job", "source"},
		{"--from-template", "template.json", "--from-job", "source"},
		{"--set", "alertEnabled=false"},
		{"--from-template", ""},
	} {
		handled, err := tryCreateFromForm(customTemplateCommand(t, args...))
		if !handled || err == nil {
			t.Fatalf("args=%v handled=%v error=%v", args, handled, err)
		}
	}
}

func TestCreationResourceFlagsRequireIntegers(t *testing.T) {
	for _, flag := range []string{"cpu", "memory"} {
		for _, value := range []string{"0.5", "1.5", "8Gi", "8192Mi", "garbage"} {
			cmd := customTemplateCommand(t)
			if err := cmd.ParseFlags([]string{"--" + flag, value}); err == nil {
				t.Fatalf("accepted --%s %s", flag, value)
			}
		}
		for _, source := range [][]string{nil, {"--from-job", "must-not-be-read"}} {
			cmd := customTemplateCommand(t, append(source, "--"+flag, "-1")...)
			if handled, err := tryCreateFromForm(cmd); !handled || err == nil {
				t.Fatalf("accepted negative --%s", flag)
			}
		}
	}
	if err := customTemplateCommand(t).ParseFlags([]string{"--template", "old"}); err == nil {
		t.Fatal("accepted removed --template flag")
	}
	cmd := customTemplateCommand(t, "--name", "test", "--image", "example/image:v1")
	if handled, err := tryCreateFromForm(cmd); !handled || err == nil || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("omitted memory must fail before authentication: %v", err)
	}
}

func TestOrdinaryFlagsSaveRestorableForm(t *testing.T) {
	for _, typ := range []string{"custom", "jupyter", "webide"} {
		for _, zero := range []bool{false, true} {
			for _, pinning := range []bool{false, true} {
				if typ == "webide" && pinning {
					continue
				}
				t.Run(fmt.Sprintf("%s/zero=%v/pinning=%v", typ, zero, pinning), func(t *testing.T) {
					cmd := &cobra.Command{Use: typ}
					addCreateCommonFlags(cmd)
					addTemplateSourceFlags(cmd)
					if typ == "custom" {
						cmd.Flags().String("shell", "sh", "")
						cmd.Flags().String("command", "", "")
						cmd.Flags().String("working-dir", "/workspace", "")
					}
					cpu, memory := "4", "8"
					if zero {
						cpu, memory = "0", "0"
					}
					args := []string{"--name", "new-job", "--image", "example/image:v1", "--cpu", cpu, "--memory", memory,
						"--env", "FOO=bar", "--volume", "user/alice:/data", "--dataset", "7:/dataset", "--forward", "metrics:8080",
						"--selector", "kubernetes.io/hostname=NotIn:node-a,node-a,node-b"}
					if pinning {
						args = append(args, "--cpu-pinning")
					}
					if err := cmd.ParseFlags(args); err != nil {
						t.Fatal(err)
					}
					form := newFlagTemplate(cmd)
					if err := form.Normalize(); err != nil {
						t.Fatal(err)
					}
					if err := applyFormOverrides(cmd, form, false); err != nil {
						t.Fatal(err)
					}
					built, err := buildAndValidateTemplate(form, "alice")
					if err != nil {
						t.Fatal(err)
					}
					req := built.Interactive
					if req.Resource["cpu"] != cpu || req.Resource["memory"] != memory+"Gi" || req.CpuPinningEnabled != pinning {
						t.Fatalf("incorrect resource values or CPU pinning: %+v", req)
					}
					if len(req.Selectors) != 1 || req.Selectors[0].Operator != "NotIn" || !reflect.DeepEqual(req.Selectors[0].Values, []string{"node-a", "node-b"}) {
						t.Fatalf("lost node restrictions: %v", req.Selectors)
					}
					cloned, err := jobtemplate.Parse([]byte(req.Template), typ)
					if err != nil {
						t.Fatal(err)
					}
					if cloned.Version != jobtemplate.CurrentVersion || cloned.Data["tensorboardLogDir"] != "" || cloned.Data["sysAdminEnabled"] != false {
						t.Fatal("incorrect snapshot metadata or defaults")
					}
					if gpu := templateField(cloned.Data, "task.resource.gpu"); !reflect.DeepEqual(gpu, map[string]any{"count": float64(0)}) {
						t.Fatalf("CPU-only template should have no GPU model: %v", gpu)
					}
					restored, err := buildAndValidateTemplate(cloned, "alice")
					if err != nil || !reflect.DeepEqual(built, restored) {
						t.Fatalf("clone changed the request: %v", err)
					}
				})
			}
		}
	}
}

func TestGPUModelAfterOverrides(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"add GPU", []string{"--gpu", "1"}, "nvidia.com/gpu"},
		{"set count", []string{"--set", "task.resource.gpu.count=1"}, "nvidia.com/gpu"},
		{"override model", []string{"--gpu", "1", "--gpu-resource", "vendor.example/a100"}, "vendor.example/a100"},
		{"cancel GPU", []string{"--gpu", "1", "--set", "task.resource.gpu.count=0"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := loadTemplateFixture(t)
			if err := source.SetJSON(`task.resource={"cpu":4,"memory":8,"gpu":{"count":0}}`); err != nil {
				t.Fatal(err)
			}
			if err := applyFormOverrides(customTemplateCommand(t, tc.args...), source, true); err != nil {
				t.Fatal(err)
			}
			built, err := buildAndValidateTemplate(source, "alice")
			if err != nil {
				t.Fatal(err)
			}
			saved, err := jobtemplate.Parse([]byte(built.Training.Template), "custom")
			if err != nil {
				t.Fatal(err)
			}
			model := templateField(saved.Data, "task.resource.gpu.model")
			if tc.want == "" {
				if model != nil || len(built.Training.Resource) != 2 {
					t.Fatalf("unexpected GPU after reset: %v, %v", model, built.Training.Resource)
				}
			} else if model != tc.want || built.Training.Resource[tc.want] != "1" {
				t.Fatalf("saved model=%v, resources=%v, want %q", model, built.Training.Resource, tc.want)
			}
		})
	}
}

func TestResourceFlagErrorsAreLocalizedAndScoped(t *testing.T) {
	previous := i18n.GetCurrentLanguage()
	defer i18n.SetLanguage(previous)
	for _, lang := range []string{"en", "zh-CN"} {
		i18n.SetLanguage(lang)
		for _, flag := range []string{"cpu", "memory"} {
			for _, value := range []string{"0.5", "8Gi", "", "9223372036854775808"} {
				cmd := customTemplateCommand(t)
				err := cmd.ParseFlags([]string{"--" + flag, value})
				if err == nil {
					t.Fatalf("accepted --%s %q", flag, value)
				}
				err = cmd.FlagErrorFunc()(cmd, err)
				if err.Error() != i18n.T("err_job_"+flag+"_integer", value) {
					t.Fatalf("unhelpful error: %v", err)
				}
			}
		}
	}
	parent := &cobra.Command{Use: "create"}
	want := errors.New("shared flag handler")
	parent.SetFlagErrorFunc(func(*cobra.Command, error) error { return want })
	for _, args := range [][]string{{"--unknown"}, {"--gpu", "fraction"}, {"--cpu"}} {
		cmd := customTemplateCommand(t)
		parent.AddCommand(cmd)
		err := cmd.ParseFlags(args)
		if err == nil || cmd.FlagErrorFunc()(cmd, err) != want {
			t.Fatalf("changed unrelated flag error: %v", args)
		}
		parent.RemoveCommand(cmd)
	}
}

func TestInteractiveGPUResourceBoundaries(t *testing.T) {
	for _, typ := range []string{"custom", "jupyter", "webide", "pytorch", "tensorflow"} {
		for _, tc := range []struct {
			cpu, memory, gpu int
			blocked          bool
		}{
			{2, 4, 1, true}, {1, 2, 1, true}, {0, 0, 1, true},
			{3, 4, 1, false}, {2, 5, 1, false}, {0, 5, 1, false}, {3, 0, 1, false},
			{2, 4, 0, false}, {0, 0, 0, false},
		} {
			t.Run(fmt.Sprintf("%s/%d/%d/%d", typ, tc.cpu, tc.memory, tc.gpu), func(t *testing.T) {
				source := templateForType(t, typ)
				for _, task := range source.TaskKeys() {
					resource := source.Data[task].(map[string]any)["resource"].(map[string]any)
					resource["cpu"], resource["memory"] = tc.cpu, tc.memory
					resource["gpu"].(map[string]any)["count"] = tc.gpu
				}
				before, _ := json.Marshal(source.Data)
				requests, err := prepareTemplateRequests(source, "alice")
				interactive := typ == "jupyter" || typ == "webide"
				blocked := tc.blocked && interactive
				if (err != nil) != blocked {
					t.Fatalf("blocked=%v: %v", blocked, err)
				}
				if interactive && !blocked {
					resources := requests.Interactive.Resource
					if resources["cpu"] != fmt.Sprint(tc.cpu) || resources["memory"] != fmt.Sprintf("%dGi", tc.memory) {
						t.Fatalf("resources were adjusted implicitly: %v", resources)
					}
				}
				after, _ := json.Marshal(source.Data)
				if string(before) != string(after) {
					t.Fatal("validation changed the resource configuration")
				}
			})
		}
	}
}

func TestOrdinaryFlagsRejectUnrepresentableFields(t *testing.T) {
	for _, args := range [][]string{
		{"--selector", "custom.example/label=In:value"},
		{"--selector", "kubernetes.io/hostname=In:a", "--selector", "kubernetes.io/hostname=NotIn:b"},
		{"--selector", "kubernetes.io/hostname=In:"},
		{"--gpu", "1", "--gpu-resource", ""},
		{"--env", "EMPTY="},
		{"--volume", "user:/data", "--dataset", "7:/data"},
		{"--env", "TENSORBOARD_LOGDIR=/logs"},
		{"--name", strings.Repeat("n", 41)},
	} {
		cmd := customTemplateCommand(t, append([]string{"--name", "new-job", "--image", "example/image:v1", "--memory", "8"}, args...)...)
		form := newFlagTemplate(cmd)
		if err := form.Normalize(); err != nil {
			t.Fatal(err)
		}
		err := applyFormOverrides(cmd, form, false)
		if err == nil {
			_, err = buildAndValidateTemplate(form, "alice")
		}
		if err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	cmd := &cobra.Command{Use: "webide"}
	addCreateCommonFlags(cmd)
	if err := cmd.ParseFlags([]string{"--cpu-pinning"}); err == nil {
		t.Fatal("accepted CPU pinning for WebIDE")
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
		name := "master"
		if typ == "tensorflow" {
			name = "ps"
		}
		source.Data["ps"].(map[string]any)["taskName"] = name
		source.Data["worker"].(map[string]any)["taskName"] = "worker"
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
				`volumeMounts=[{"type":1,"subPath":"one","mountPath":"/data"},{"type":1,"subPath":"two","mountPath":"/data/"}]`,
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

func TestTemplateOverrideDependencies(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		invalid bool
	}{
		{"image needs arch", []string{"--image", "example/new:v2"}, true},
		{"same image", []string{"--image", "example/image:v1"}, false},
		{"explicit arch", []string{"--image", "example/new:v2", "--arch", "linux/arm64"}, false},
		{"set image needs arch", []string{"--set", `task.image.imageLink="example/new:v2"`}, true},
		{"whole image", []string{"--set", `task.image={"imageLink":"example/new:v2","archs":[]}`}, false},
		{"replaced arch is not explicit", []string{"--set", `task.image.archs=[]`, "--set", `task.image={"imageLink":"example/new:v2"}`}, true},
		{"gpu count inherits the model", []string{"--gpu", "1"}, false},
		{"gpu inherited dependencies", []string{"--gpu-resource", "vendor.example/new"}, true},
		{"gpu explicitly disabled dependencies", []string{"--gpu-resource", "vendor.example/new", "--set", "task.resource.network.enabled=false", "--set", "task.resource.vgpu.enabled=false"}, false},
		{"gpu explicit selection", []string{"--set", `task.resource.network.model="rdma/new"`, "--set", `task.resource.vgpu.models=[{"label":"vendor.example/new-memory","value":30}]`, "--set", `task.resource.gpu.model="vendor.example/new"`}, false},
		{"reserved env flag", []string{"--env", "TENSORBOARD_LOGDIR=/logs"}, true},
		{"reserved env set", []string{"--set", `envs=[{"name":"TENSORBOARD_LOGDIR","value":"/logs"}]`}, true},
		{"explicit logdir", []string{"--set", `tensorboardLogDir="/logs"`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := loadTemplateFixture(t)
			err := applyFormOverrides(customTemplateCommand(t, tc.args...), source, true)
			if (err != nil) != tc.invalid {
				t.Fatalf("error=%v, want invalid=%v", err, tc.invalid)
			}
			if err != nil {
				return
			}
			built, err := buildAndValidateTemplate(source, "alice")
			if err != nil {
				t.Fatal(err)
			}
			saved, err := jobtemplate.Parse([]byte(built.Training.Template), "custom")
			if err != nil {
				t.Fatal(err)
			}
			restored, err := buildAndValidateTemplate(saved, "alice")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(built, restored) {
				t.Fatal("restored request differs from explicit overrides")
			}
		})
	}
}

func TestExactFileRejectsOverrides(t *testing.T) {
	for _, typ := range []string{"custom", "jupyter", "webide", "pytorch", "tensorflow"} {
		for _, flag := range []string{"name", "selector", "env", "alert"} {
			t.Run(typ+"/"+flag, func(t *testing.T) {
				cmd := &cobra.Command{Use: typ}
				if typ == "pytorch" || typ == "tensorflow" {
					addDistributedTemplateFlags(cmd)
				} else {
					addCreateCommonFlags(cmd)
				}
				addTemplateSourceFlags(cmd)
				value := "value"
				if flag == "alert" {
					value = "false"
				}
				if err := cmd.ParseFlags([]string{"--file", "missing.json", "--" + flag, value}); err != nil {
					t.Fatal(err)
				}
				handled, err := tryCreateFromForm(cmd)
				if !handled || err == nil || !strings.Contains(err.Error(), "--"+flag) {
					t.Fatalf("handled=%v err=%v", handled, err)
				}
			})
		}
	}
	cmd := customTemplateCommand(t, "--file", "missing.json")
	if handled, err := tryCreateFromForm(cmd); handled || err != nil {
		t.Fatalf("plain file blocked: %v %v", handled, err)
	}
}
