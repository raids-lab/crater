// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
package job_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/snaptest"
)

func TestJobPreviewMatchesSubmissionAcrossSources(t *testing.T) {
	raw, err := os.ReadFile("../../../internal/jobtemplate/testdata/requests.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Input struct {
			Type    string         `json:"type"`
			Version string         `json:"version"`
			Data    map[string]any `json:"data"`
		}
		Request map[string]any
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	templates := map[string]string{}
	dir := t.TempDir()
	for _, fixture := range fixtures {
		typ := fixture.Input.Type
		if _, exists := templates[typ]; exists {
			continue
		}
		fixture.Input.Data["envs"] = []any{map[string]any{"name": "TOKEN", "value": "private-value"}}
		encoded, err := json.Marshal(fixture.Input)
		if err != nil {
			t.Fatal(err)
		}
		templates[typ] = string(encoded)
		req := fixture.Request
		req["template"] = string(encoded)
		req["envs"] = []any{map[string]any{"name": "TOKEN", "value": "private-value"}}
		if err := os.WriteFile(filepath.Join(dir, typ+"-template.json"), encoded, 0600); err != nil {
			t.Fatal(err)
		}
		encoded, err = json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, typ+"-request.json"), encoded, 0600); err != nil {
			t.Fatal(err)
		}
		// Exact requests can express resources/selectors outside the web form,
		// and must not acquire an invented template.
		delete(req, "template")
		req["selectors"] = []any{map[string]any{"key": "example.com/label", "operator": "In", "values": []string{"value"}}}
		resource := map[string]any{"cpu": "0.5", "memory": "512Mi"}
		if tasks, ok := req["tasks"].([]any); ok {
			for _, task := range tasks {
				task.(map[string]any)["resource"] = resource
			}
		} else {
			req["resource"] = resource
		}
		encoded, err = json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, typ+"-advanced-request.json"), encoded, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	posts, reads := 0, 0
	var submitted map[string]any
	accountDenied := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			reads++
			if r.URL.Path == api.AuthCheckPath {
				if accountDenied {
					w.WriteHeader(403)
					fmt.Fprint(w, `{"code":40301,"msg":"preview access denied"}`)
					return
				}
				fmt.Fprint(w, `{"code":0,"data":{"context":{"queue":"research"}}}`)
				return
			}
			typ := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, api.VCJobsPrefix+"/"), "/template")
			if data, ok := templates[typ]; ok {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
				return
			}
		}
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, api.VCJobsPrefix+"/") {
			posts++
			submitted = nil
			if err := json.NewDecoder(r.Body).Decode(&submitted); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{"code":0,"data":{"metadata":{"name":"created"}}}`)
			return
		}
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer server.Close()
	bin := snaptest.CraterExecutable(t)
	env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
	run := func(args []string) *snaptest.Result {
		t.Helper()
		result, err := snaptest.Run(bin, env, args)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, typ := range []string{"custom", "jupyter", "webide", "pytorch", "tensorflow"} {
		modes := []string{"file", "file-advanced", "template", "job"}
		if typ == "custom" || typ == "jupyter" || typ == "webide" {
			modes = append(modes, "flags")
		}
		for _, mode := range modes {
			t.Run(typ+"/"+mode, func(t *testing.T) {
				args := []string{"job", "create", typ, "--json", "--no-interactive"}
				switch mode {
				case "file":
					args = append(args, "--file", filepath.Join(dir, typ+"-request.json"))
				case "file-advanced":
					args = append(args, "--file", filepath.Join(dir, typ+"-advanced-request.json"))
				case "template":
					args = append(args, "--from-template", filepath.Join(dir, typ+"-template.json"))
				case "job":
					args = append(args, "--from-job", typ)
				case "flags":
					args = append(args, "--name", "preview", "--image", "example/image:v1", "--memory", "8", "--env", "TOKEN=private-value")
				}
				if mode == "template" || mode == "job" {
					args = append(args, "--name", "preview-overridden", "--set", "nodeSelector.enable=false")
				}
				mu.Lock()
				before := posts
				mu.Unlock()
				redacted := run(append(append([]string{}, args...), "--preview"))
				if redacted.ExitCode != 0 {
					t.Fatal(redacted.Stderr)
				}
				if strings.Contains(redacted.Stdout, "private-value") {
					t.Fatal("default preview leaked env value")
				}
				result := run(append(append([]string{}, args...), "--preview", "--show-sensitive"))
				if result.ExitCode != 0 || result.Stderr != "" {
					t.Fatalf("preview failed: %+v", result)
				}
				var preview struct {
					Data struct {
						Preview  bool
						JobType  string `json:"job_type"`
						Request  map[string]any
						Context  struct{ Queue, Username string }
						Source   struct{ Kind, Value string }
						Redacted []string `json:"redacted_fields"`
					}
				}
				if err := json.Unmarshal([]byte(result.Stdout), &preview); err != nil {
					t.Fatal(err)
				}
				if !preview.Data.Preview || preview.Data.JobType != typ || preview.Data.Context.Queue != "research" || preview.Data.Context.Username != "alice" || len(preview.Data.Redacted) != 0 {
					t.Fatal(result.Stdout)
				}
				sourceKind := mode
				if mode == "file-advanced" {
					sourceKind = "file"
					if _, exists := preview.Data.Request["template"]; exists {
						t.Fatal("exact request acquired a template")
					}
					encoded, err := os.ReadFile(filepath.Join(dir, typ+"-advanced-request.json"))
					if err != nil {
						t.Fatal(err)
					}
					var original map[string]any
					if err := json.Unmarshal(encoded, &original); err != nil {
						t.Fatal(err)
					}
					if tasks, ok := original["tasks"].([]any); ok {
						actualTasks := preview.Data.Request["tasks"].([]any)
						if len(actualTasks) != len(tasks) {
							t.Fatal("exact request changed task count")
						}
						for i, task := range tasks {
							if !reflect.DeepEqual(actualTasks[i].(map[string]any)["resource"], task.(map[string]any)["resource"]) {
								t.Fatal("exact request changed task resources")
							}
						}
					}
					for _, field := range []string{"resource", "selectors", "envs"} {
						if !reflect.DeepEqual(preview.Data.Request[field], original[field]) {
							t.Fatalf("exact request changed %s", field)
						}
					}
				}
				if mode == "file" && preview.Data.Request["template"] != templates[typ] {
					t.Fatal("exact request changed its supplied template")
				}
				if preview.Data.Source.Kind != sourceKind || (mode != "flags" && preview.Data.Source.Value == "") {
					t.Fatal("preview lost its source")
				}
				if mode == "template" || mode == "job" {
					if preview.Data.Request["name"] != "preview-overridden" || preview.Data.Request["selectors"] != nil {
						t.Fatal("preview did not apply overrides")
					}
				}
				mu.Lock()
				after := posts
				mu.Unlock()
				if after != before {
					t.Fatal("preview submitted a job")
				}
				actual := run(append(args, "--preview=false"))
				if actual.ExitCode != 0 {
					t.Fatal(actual.Stderr)
				}
				mu.Lock()
				body := submitted
				after = posts
				mu.Unlock()
				if after != before+1 || !reflect.DeepEqual(preview.Data.Request, body) {
					t.Fatalf("preview did not match submitted request: %v / %v", preview.Data.Request, body)
				}
			})
		}
	}
	// The interactive GPU guard applies to the final form in every source mode,
	// while exact request files retain their existing advanced semantics.
	for _, typ := range []string{"jupyter", "webide"} {
		for _, mode := range []string{"flags", "template", "job", "file"} {
			for _, tc := range []struct {
				name             string
				cpu, memory, gpu int
				blocked          bool
			}{
				{"low-gpu-resources", 2, 4, 1, true},
				{"increase-cpu", 3, 4, 1, false},
				{"increase-memory", 2, 5, 1, false},
				{"cpu-only", 2, 4, 0, false},
			} {
				t.Run(typ+"/"+mode+"/"+tc.name, func(t *testing.T) {
					args := []string{"job", "create", typ, "--json", "--no-interactive"}
					switch mode {
					case "flags":
						args = append(args, "--name", "gpu-boundary", "--image", "example/image:v1")
					case "template":
						args = append(args, "--from-template", filepath.Join(dir, typ+"-template.json"))
					case "job":
						args = append(args, "--from-job", typ)
					case "file":
						path := filepath.Join(dir, "gpu-boundary.json")
						body := fmt.Sprintf(`{"name":"gpu-boundary","image":{"imageLink":"example/image:v1"},"resource":{"cpu":"%d","memory":"%dGi","nvidia.com/gpu":"%d"}}`, tc.cpu, tc.memory, tc.gpu)
						if err := os.WriteFile(path, []byte(body), 0600); err != nil {
							t.Fatal(err)
						}
						args = append(args, "--file", path)
					}
					if mode != "file" {
						args = append(args, "--cpu", fmt.Sprint(tc.cpu), "--memory", fmt.Sprint(tc.memory), "--gpu", fmt.Sprint(tc.gpu))
					}
					blocked := tc.blocked && mode != "file"
					for _, preview := range []bool{true, false} {
						mu.Lock()
						before := posts
						mu.Unlock()
						result := run(append(append([]string{}, args...), fmt.Sprintf("--preview=%v", preview)))
						if blocked {
							if result.ExitCode != 2 || result.Stdout != "" || !strings.Contains(result.Stderr, "more than 2 CPU cores or more than 4 GiB") {
								t.Fatalf("expected GPU resource error: %+v", result)
							}
						} else if result.ExitCode != 0 {
							t.Fatalf("valid boundary rejected: %+v", result)
						}
						mu.Lock()
						after, body := posts, submitted
						mu.Unlock()
						wantPosts := before
						if !blocked && !preview {
							wantPosts++
							resource := body["resource"].(map[string]any)
							if resource["cpu"] != fmt.Sprint(tc.cpu) || resource["memory"] != fmt.Sprintf("%dGi", tc.memory) {
								t.Fatal("resources were adjusted implicitly")
							}
						}
						if after != wantPosts {
							t.Fatalf("unexpected create requests: %d, want %d", after, wantPosts)
						}
					}
				})
			}
		}
	}
	// Missing credentials and local validation errors must not contact the server.
	mu.Lock()
	beforeReads, beforePosts := reads, posts
	mu.Unlock()
	missing, err := snaptest.Run(bin, append(append([]string{}, env...), "CRATER_TEST_SANDBOX_SESSION_EMPTY=1"), []string{
		"job", "create", "custom", "--from-template", filepath.Join(dir, "custom-template.json"), "--preview", "--json", "--no-interactive",
	})
	if err != nil {
		t.Fatal(err)
	}
	if missing.ExitCode == 0 || missing.Stdout != "" {
		t.Fatalf("preview accepted missing credentials: %+v", missing)
	}
	invalid := run([]string{"job", "create", "custom", "--from-template", filepath.Join(dir, "custom-template.json"), "--set", "task.resource.cpu=-1", "--preview", "--json"})
	if invalid.ExitCode == 0 || invalid.Stdout != "" {
		t.Fatalf("preview accepted invalid configuration: %+v", invalid)
	}
	mu.Lock()
	unchanged := reads == beforeReads && posts == beforePosts
	mu.Unlock()
	if !unchanged {
		t.Fatal("local preview failure contacted the server")
	}
	// Authentication failures must remain errors with no successful preview or creation.
	mu.Lock()
	accountDenied = true
	before := posts
	mu.Unlock()
	denied := run([]string{"job", "create", "custom", "--from-job", "custom", "--preview", "--json"})
	if denied.ExitCode == 0 || denied.Stdout != "" || !strings.Contains(denied.Stderr, "preview access denied") {
		t.Fatalf("%+v", denied)
	}
	mu.Lock()
	defer mu.Unlock()
	if posts != before || reads == 0 {
		t.Fatal("preview access failure mutated jobs")
	}
}

func TestJobPreviewSnapshots(t *testing.T) {
	raw, err := os.ReadFile("../../../internal/jobtemplate/testdata/requests.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct{ Input json.RawMessage }
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet {
			t.Errorf("preview issued %s", r.Method)
			http.Error(w, "unexpected mutation", 500)
			return
		}
		if r.URL.Path == api.AuthCheckPath {
			fmt.Fprint(w, `{"code":0,"data":{"context":{"queue":"research"}}}`)
			return
		}
		index := 0
		if strings.Contains(r.URL.Path, "pytorch") {
			index = 5
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": string(fixtures[index].Input)})
	}))
	defer server.Close()
	cases := []snaptest.Case{
		{ID: "custom-text", Args: []string{"job", "create", "custom", "--from-job", "custom", "--preview", "--no-interactive"}},
		{ID: "distributed-text", Args: []string{"job", "create", "pytorch", "--from-job", "pytorch", "--preview", "--no-interactive"}},
		{ID: "custom-json", Args: []string{"job", "create", "custom", "--from-job", "custom", "--preview", "--json"}},
		{ID: "sys-admin-requested", Args: []string{"job", "create", "custom", "--from-job", "custom", "--set", "sysAdminEnabled=true", "--preview", "--no-interactive"}},
		{ID: "ordinary-flags-text", Args: []string{"job", "create", "custom", "--name", "new-job", "--image", "example/image:v1", "--cpu", "4", "--memory", "8", "--preview", "--no-interactive"}},
		{ID: "sensitive-without-preview", Args: []string{"job", "create", "custom", "--show-sensitive", "--json"}},
		{ID: "sensitive-false-without-preview", Args: []string{"job", "create", "custom", "--show-sensitive=false", "--json"}},
		{ID: "sensitive-preview-false", Args: []string{"job", "create", "custom", "--show-sensitive", "--preview=false", "--json"}},
		{ID: "file-override", Args: []string{"job", "create", "pytorch", "--file", "request.json", "--name", "ignored", "--preview", "--json"}},
		{ID: "removed-template-flag", Args: []string{"job", "create", "custom", "--template", "old", "--preview", "--json"}},
		{ID: "memory-with-suffix", Args: []string{"job", "create", "custom", "--memory", "8Gi", "--preview", "--json"}},
		{ID: "fractional-cpu", Args: []string{"job", "create", "custom", "--cpu", "0.5", "--preview", "--json"}},
		{ID: "fractional-template-memory", Args: []string{"job", "create", "custom", "--from-job", "custom", "--set", "task.resource.memory=1.5", "--preview", "--json"}},
		{ID: "fractional-worker-memory", Args: []string{"job", "create", "pytorch", "--from-job", "pytorch", "--set", "worker.resource.memory=1.5", "--preview", "--json"}},
		{ID: "memory-with-suffix-text", Args: []string{"job", "create", "jupyter", "--memory", "8Gi", "--no-interactive"}},
		{ID: "fractional-cpu-text", Args: []string{"job", "create", "webide", "--cpu", "0.5", "--no-interactive"}},
		{ID: "negative-memory", Args: []string{"job", "create", "custom", "--from-job", "custom", "--memory", "-1", "--json"}},
		{ID: "jupyter-low-gpu-resources", Args: []string{"job", "create", "jupyter", "--name", "boundary", "--image", "example/image:v1", "--cpu", "2", "--memory", "4", "--gpu", "1", "--preview", "--json"}},
		{ID: "webide-low-gpu-resources-text", Args: []string{"job", "create", "webide", "--name", "boundary", "--image", "example/image:v1", "--cpu", "2", "--memory", "4", "--gpu", "1", "--preview", "--no-interactive"}},
	}
	bin := snaptest.CraterExecutable(t)
	for _, lang := range []string{"en", "zh-CN"} {
		t.Run(lang, func(t *testing.T) {
			env := append(snaptest.EnvMinimal(t.TempDir(), lang), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			results := runJobCases(t, bin, env, cases)
			for i, result := range results {
				if (result.ExitCode == 0) != (i < 5) {
					t.Fatalf("%s: %+v", cases[i].ID, result)
				}
				result.Stdout = strings.ReplaceAll(result.Stdout, server.URL, "https://example.invalid")
			}
			if err := snaptest.MatchOrUpdateGolden(snaptest.GoldenFileT(t, "job", "preview", lang), lang, cases, results, os.Getenv("UPDATE_SNAPSHOTS") == "1"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
