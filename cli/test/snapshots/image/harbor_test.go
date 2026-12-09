// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package image_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/snaptest"
	"github.com/raids-lab/crater/cli/pkg/errorcodes"
)

func TestHarborVersionCommands(t *testing.T) {
	const (
		host       = "harbor.example"
		project    = "user-alice"
		repository = "team/demo"
		ref        = host + "/" + project + "/" + repository + ":v1"
	)
	digest := "sha256:" + strings.Repeat("a", 64)
	target := api.HarborVersionTarget{Repository: repository, Digest: digest}
	var imported, deleted, backendVersion atomic.Int32
	backendVersion.Store(14)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var data any = "saved"
		switch r.Method + " " + r.URL.Path {
		case "GET " + api.CompatibilityPath:
			data = api.CompatibilityInfo{APIVersion: int(backendVersion.Load()), MinSupportedCLIAPIVersion: 13}
		case "GET /api/v1/images/harbor/images":
			data = api.HarborImageList{Registry: host, Project: project, Images: []api.HarborImage{
				{HarborVersionTarget: target, Tags: []string{"v1"}, Architectures: []string{"linux/arm64"}},
				{HarborVersionTarget: api.HarborVersionTarget{Repository: "other", Digest: digest}, Tags: []string{"old"}},
			}}
		case "POST /api/v1/images/remove":
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || string(body["action"]) != `"delete-record"` {
				t.Errorf("build removal payload: %+v (%v)", body, err)
			}
		case "POST /api/v1/images/image":
			var body api.ImageUploadRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ImageLink != ref ||
				body.TaskType != "jupyter" || body.HarborVersion == nil || *body.HarborVersion != target {
				t.Errorf("import payload: %+v (%v)", body, err)
			}
			imported.Add(1)
		case "DELETE /api/v1/images/harbor/images":
			var body struct {
				api.HarborVersionTarget
				Action string `json:"action"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.HarborVersionTarget != target || body.Action != "version" {
				t.Errorf("delete payload: %+v (%v)", body, err)
			}
			deleted.Add(1)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewEncoder(w).Encode(api.Response[any]{Data: data}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	env := append(snaptest.EnvMinimal(t.TempDir(), "en"),
		"CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
	bin := snaptest.CraterExecutable(t)
	run := func(wantExit int, args ...string) *snaptest.Result {
		t.Helper()
		command := append([]string{"image", "harbor"}, args...)
		result, err := snaptest.Run(bin, env, append(command, "--json", "--no-interactive"))
		if err != nil || result.ExitCode != wantExit {
			t.Fatalf("%v: result=%+v error=%v", args, result, err)
		}
		return result
	}
	result := run(0, "ls", "--repository", repository, "--page-size", "1")
	var listed api.Response[struct {
		api.HarborImageList
		Pagination struct{ Total int }
	}]
	if err := json.Unmarshal([]byte(result.Stdout), &listed); err != nil || listed.Data.Project != project || listed.Data.Pagination.Total != 1 ||
		len(listed.Data.Images) != 1 || !slices.Equal(listed.Data.Images[0].Architectures, []string{"linux/arm64"}) {
		t.Fatalf("list response: %s (%v)", result.Stdout, err)
	}
	run(0, "import", repository, "v1", "--type", "jupyter")
	run(2, "import", repository, "old", "--type", "jupyter")
	run(2, "delete", repository, digest)
	run(2, "delete", repository, "v1", "--yes")
	if deleted.Load() != 0 || imported.Load() != 1 {
		t.Fatalf("unexpected mutations: imports=%d deletes=%d", imported.Load(), deleted.Load())
	}
	result, err := snaptest.Run(bin, env, []string{"image", "build", "remove", "--ids", "7", "--action", "delete-record", "--json"})
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("remove build record: %+v (%v)", result, err)
	}
	run(0, "delete", repository, digest, "--yes")
	backendVersion.Store(13)
	for _, args := range [][]string{
		{"ls"}, {"import", repository, "v1"}, {"delete", repository, digest, "--yes"},
	} {
		result := run(errorcodes.ExitAPI, args...)
		if !strings.Contains(result.Stderr, errorcodes.ErrAPIVersionMismatch) {
			t.Fatalf("version error for %v: %+v", args, result)
		}
	}
	if deleted.Load() != 1 {
		t.Fatalf("delete requests = %d, want 1", deleted.Load())
	}
}
