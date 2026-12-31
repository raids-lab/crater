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

package job_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/snaptest"
)

func TestTemplateCreateSnapshots(t *testing.T) {
	raw, err := os.ReadFile("../../../internal/jobtemplate/testdata/custom.json")
	if err != nil {
		t.Fatal(err)
	}
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/vcjobs/"), "/template")
			if name == "forbidden" {
				w.WriteHeader(403)
				fmt.Fprint(w, `{"code":40301,"msg":"template access denied"}`)
				return
			}
			var source map[string]any
			_ = json.Unmarshal(raw, &source)
			if name == "future" {
				source["version"] = "20990101"
			} else if name == "missing" {
				source = nil
			} else if name == "null-alert" {
				source["data"].(map[string]any)["alertEnabled"] = nil
			} else {
				source["type"] = name
				if name == "pytorch" || name == "tensorflow" {
					data := source["data"].(map[string]any)
					task := data["task"].(map[string]any)
					task["taskName"] = "master"
					if name == "tensorflow" {
						task["taskName"] = "ps"
					}
					task["replicas"] = 1
					task["ports"] = []any{}
					data["ps"] = task
					worker := map[string]any{}
					for k, v := range task {
						worker[k] = v
					}
					worker["taskName"] = "worker"
					worker["replicas"] = 2
					data["worker"] = worker
					delete(data, "task")
				}
			}
			encoded, _ := json.Marshal(source)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": string(encoded)})
			return
		}
		if r.Method != http.MethodPost {
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(405)
			return
		}
		posts.Add(1)
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		var common api.JobCommonRequest
		encoded, _ := json.Marshal(body)
		_ = json.Unmarshal(encoded, &common)
		if common.Name != "retry" || common.AlertEnabled || common.SysAdminEnabled || len(common.Selectors) != 1 || common.Selectors[0].Operator != "NotIn" {
			t.Errorf("unexpected request: %s", encoded)
		}
		var saved struct {
			Version string
			Type    string
			Data    map[string]any
		}
		if err := json.Unmarshal([]byte(common.Template), &saved); err != nil {
			t.Error(err)
		}
		if saved.Version != "20261103" || saved.Data["jobName"] != "retry" || saved.Data["alertEnabled"] != false {
			t.Errorf("unexpected saved template: %s", common.Template)
		}
		expectedPath := saved.Type
		if expectedPath == "custom" {
			expectedPath = "training"
		}
		if r.URL.Path != "/api/v1/vcjobs/"+expectedPath {
			t.Errorf("unexpected create path %s", r.URL.Path)
		}
		if saved.Type == "custom" {
			var req api.CreateTrainingJobRequest
			_ = json.Unmarshal(encoded, &req)
			if req.Command == nil || *req.Command != "bash retry.sh" || req.Resource["cpu"] != "4" {
				t.Errorf("custom body=%s", encoded)
			}
			task := saved.Data["task"].(map[string]any)
			if task["command"] != "bash retry.sh" {
				t.Error("saved command differs")
			}
		}
		if saved.Type == "pytorch" || saved.Type == "tensorflow" {
			var req api.CreateDistributedJobRequest
			_ = json.Unmarshal(encoded, &req)
			if len(req.Tasks) != 2 || req.Tasks[1].Replicas != 4 {
				t.Errorf("distributed body=%s", encoded)
			}
		}
		fmt.Fprint(w, `{"code":0,"data":{"metadata":{"name":"new-job"}}}`)
	}))
	t.Cleanup(server.Close)
	bin := snaptest.CraterExecutable(t)
	path := "../../../internal/jobtemplate/testdata/custom.json"
	cases := []snaptest.Case{}
	for _, typ := range []string{"custom", "jupyter", "webide", "pytorch", "tensorflow"} {
		args := []string{"job", "create", typ, "--from-job", typ, "--name", "retry", "--alert=false", "--no-interactive", "--json"}
		if typ == "custom" {
			args = append(args, "--command", "bash retry.sh")
		}
		if typ == "pytorch" || typ == "tensorflow" {
			args = append(args, "--set", "worker.replicas=4")
		}
		cases = append(cases, snaptest.Case{ID: "clone-" + typ, Args: args})
	}
	cases = append(cases,
		snaptest.Case{ID: "file-custom", Args: []string{"job", "create", "custom", "--from-template", path, "--name", "retry", "--command", "bash retry.sh", "--alert=false", "--no-interactive"}},
		snaptest.Case{ID: "source-conflict", Args: []string{"job", "create", "custom", "--from-job", "custom", "--from-template", path, "--json"}},
		snaptest.Case{ID: "set-without-source", Args: []string{"job", "create", "custom", "--set", "alertEnabled=false", "--json"}},
		snaptest.Case{ID: "future-version", Args: []string{"job", "create", "custom", "--from-job", "future", "--json"}},
		snaptest.Case{ID: "missing-template", Args: []string{"job", "create", "custom", "--from-job", "missing", "--json"}},
		snaptest.Case{ID: "type-mismatch", Args: []string{"job", "create", "custom", "--from-job", "jupyter", "--json"}},
		snaptest.Case{ID: "invalid-set", Args: []string{"job", "create", "custom", "--from-job", "custom", "--set", "task.resource.typo=4", "--json"}},
		snaptest.Case{ID: "forbidden", Args: []string{"job", "create", "custom", "--from-job", "forbidden", "--json"}},
		snaptest.Case{ID: "null-alert", Args: []string{"job", "create", "custom", "--from-job", "null-alert", "--json"}},
	)
	for _, invalid := range []struct{ id, expression string }{
		{"resource-collision", `task.resource.network.model="cpu"`},
		{"reserved-log-env", `envs=[{"name":"TENSORBOARD_LOGDIR","value":"/logs"}]`},
		{"image-without-arch", `task.image.imageLink="example/new:v2"`},
		{"gpu-with-inherited-dependencies", `task.resource.gpu.model="vendor.example/new"`},
		{"empty-node-mode", `nodeSelector.mode=""`},
		{"missing-vgpu-value", `task.resource.vgpu.models=[{"label":"vendor.example/vmemory"}]`},
		{"invalid-logdir", `tensorboardLogDir=" /shared/logs"`},
		{"invalid-forward", `forwards=[{"name":" metrics ","port":8080}]`},
		{"invalid-mount", `volumeMounts=[{"type":1,"subPath":"user","mountPath":" /workspace"}]`},
	} {
		cases = append(cases, snaptest.Case{ID: invalid.id, Args: []string{"job", "create", "custom", "--from-template", path, "--set", invalid.expression, "--json"}})
	}
	cases = append(cases,
		snaptest.Case{ID: "file-override", Args: []string{"job", "create", "pytorch", "--file", "request.json", "--name", "ignored", "--json"}},
		snaptest.Case{ID: "invalid-role", Args: []string{"job", "create", "pytorch", "--from-job", "pytorch", "--set", `ps.taskName="other"`, "--json"}},
		snaptest.Case{ID: "invalid-rdma-roles", Args: []string{"job", "create", "tensorflow", "--from-job", "tensorflow", "--set", `worker.resource.network.enabled=false`, "--json"}},
		snaptest.Case{ID: "custom-help", Args: []string{"job", "create", "custom", "--help"}},
		snaptest.Case{ID: "pytorch-help", Args: []string{"job", "create", "pytorch", "--help"}},
	)
	for _, lang := range []string{"en", "zh-CN"} {
		t.Run(lang, func(t *testing.T) {
			env := append(snaptest.EnvMinimal(t.TempDir(), lang), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			results := runJobCases(t, bin, env, cases)
			for i, result := range results {
				if i < 6 && result.ExitCode != 0 {
					t.Fatalf("%s failed: %s", cases[i].ID, result.Stderr)
				}
				if i >= 6 && !strings.HasSuffix(cases[i].ID, "-help") && result.ExitCode == 0 {
					t.Fatalf("%s unexpectedly succeeded", cases[i].ID)
				}
			}
			// The committed fixture path keeps argv deterministic across machines.
			if err := snaptest.MatchOrUpdateGolden(snaptest.GoldenFileT(t, "job", "template_create", lang), lang, cases, results, os.Getenv("UPDATE_SNAPSHOTS") == "1"); err != nil {
				t.Fatal(err)
			}
		})
	}
	if posts.Load() != 12 {
		t.Errorf("POST count=%d, want 12; failed imports must never create a job", posts.Load())
	}
}
