//go:build cli_compatibility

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

package image

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/internal/version"
)

type releasedCompatibilityCLI struct{ name, path string }

const releasedV4 = "v4"

func (binary releasedCompatibilityCLI) command(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	if !filepath.IsAbs(binary.path) {
		t.Fatal("compatibility binaries must use absolute paths")
	}
	info, err := os.Stat(binary.path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("compatibility binary is not a regular file: %s; %v", binary.path, err)
	}
	//nolint:gosec // G204: the operator explicitly supplies trusted test binaries; no shell or HTTP input is used.
	return exec.CommandContext(t.Context(), binary.path, args...)
}

type releasedCompatibilityCase struct {
	name     string
	args     []string
	key      string
	requests [2]int
}

type releasedCLIFixture struct {
	db           *gorm.DB
	mode         atomic.Int32
	traceMu      sync.Mutex
	trace        []string
	server       *httptest.Server
	humanHeaders map[string]string
	legacyOutput map[string]map[string]map[string]any
}

// TestReleasedCLICompatibility runs real binaries against actual handlers and
// isolated SQLite/Kubernetes fixtures. It never reads user credentials or calls
// a cluster. The explicit target requires both binaries instead of skipping.
func TestReleasedCLICompatibility(t *testing.T) {
	binaries := []releasedCompatibilityCLI{
		{releasedV4, os.Getenv("OLD_CLI_BIN")}, {"current", os.Getenv("NEW_CLI_BIN")},
	}
	for _, binary := range binaries {
		if binary.path == "" {
			t.Fatal("OLD_CLI_BIN and NEW_CLI_BIN are required")
		}
		command := binary.command(t, "version", "--json")
		command.Env = releasedDiagnosticEnv(t, "")
		output, err := command.Output()
		if err != nil {
			t.Fatalf("read %s version: %v", binary.name, err)
		}
		want := version.APIVersion
		if binary.name == releasedV4 {
			want = 4
		}
		assertReleasedCLIVersion(t, binary.name, want, output)
		t.Logf("%s binary: %s", binary.name, output)
	}
	fixture := newReleasedCLIFixture(t)
	defer fixture.server.Close()

	t.Run("diagnostic", func(t *testing.T) {
		checks := []struct {
			binary     releasedCompatibilityCLI
			api        int
			wantTooOld bool
		}{
			{binary: binaries[0], api: 4, wantTooOld: true},
			{binary: binaries[1], api: version.APIVersion},
			{binary: releasedCompatibilityCLI{"v8", os.Getenv("V8_CLI_BIN")}, api: 8, wantTooOld: true},
			{binary: releasedCompatibilityCLI{"v9", os.Getenv("V9_CLI_BIN")}, api: 9, wantTooOld: true},
			{binary: releasedCompatibilityCLI{"v10", os.Getenv("V10_CLI_BIN")}, api: 10, wantTooOld: true},
			{binary: releasedCompatibilityCLI{"v11", os.Getenv("V11_CLI_BIN")}, api: 11, wantTooOld: true},
			{binary: releasedCompatibilityCLI{"v12", os.Getenv("V12_CLI_BIN")}, api: 12, wantTooOld: true},
		}
		for _, tc := range checks {
			t.Run(tc.binary.name, func(t *testing.T) {
				if tc.binary.path == "" {
					t.Skipf("historical API V%d binary was not supplied", tc.api)
				}
				fixture.traceMu.Lock()
				fixture.trace = nil
				fixture.traceMu.Unlock()

				assertReleasedCLIDiagnostic(t, tc.binary, fixture.server.URL, tc.api, tc.wantTooOld)

				fixture.traceMu.Lock()
				defer fixture.traceMu.Unlock()
				if !reflect.DeepEqual(fixture.trace, []string{"/api/cli/compatibility"}) {
					t.Fatalf("unexpected diagnostic requests: %v", fixture.trace)
				}
				t.Logf("diagnostic requests: %v", fixture.trace)
			})
		}
	})
	cases := []releasedCompatibilityCase{
		{"templates", []string{"template", "ls"}, "templates", [2]int{1, 2}},
		{"builds", []string{"image", "build", "ls", "--all-pages"}, "builds", [2]int{1, 2}},
		{"images", []string{"image", "ls", "--all-pages"}, "images", [2]int{1, 2}},
		{"downloads", []string{"model-download", "ls", "--all-pages", "--page-size", "100"}, "downloads", [2]int{3, 3}},
		{"pods", []string{"node", "pods", "node-a", "--all-namespaces", "--all-pages"}, "pods", [2]int{1, 1}},
	}
	for _, scenario := range []int32{0, 3, 1, 2} {
		fixture.mode.Store(scenario)
		if scenario == 1 {
			for _, entity := range []any{&model.Jobtemplate{}, &model.Kaniko{}, &model.Image{}, &model.ModelDownload{}} {
				if err := fixture.db.Where("1 = 1").Delete(entity).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		for binaryIndex, binary := range binaries {
			for _, tc := range cases {
				t.Run(fmt.Sprintf("%s/%s/scenario-%d", binary.name, tc.name, scenario), func(t *testing.T) {
					fixture.checkRead(t, binary, binaryIndex, tc, scenario)
				})
			}
		}
	}
}

func cliCompatibilityResourceID(kind string, row map[string]any) string {
	switch kind {
	case "images", "builds":
		return fmt.Sprint(row["ID"])
	case "pods":
		return fmt.Sprint(row["namespace"], "/", row["name"])
	default:
		return fmt.Sprint(row["id"])
	}
}

func assertReleasedCLIVersion(t *testing.T, name string, want int, output []byte) {
	t.Helper()
	var response struct {
		Data struct {
			Version struct {
				API int `json:"api_version"`
			} `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(output, &response); err != nil {
		t.Fatal(err)
	}
	if response.Data.Version.API != want {
		t.Fatalf("%s binary implements API %d, want %d", name, response.Data.Version.API, want)
	}
}

func releasedDiagnosticEnv(t *testing.T, platform string) []string {
	t.Helper()
	profileDir := t.TempDir()
	return []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + profileDir, "XDG_CONFIG_HOME=" + profileDir,
		"CRATER_LANG=en", "CRATER_TEST_SANDBOX=1", "CRATER_TEST_SANDBOX_HTTP=passthrough",
		"CRATER_TEST_SANDBOX_PLATFORM_URL=" + platform,
	}
}

func assertReleasedCLIDiagnostic(t *testing.T, binary releasedCompatibilityCLI, platform string, cliAPI int, wantTooOld bool) {
	t.Helper()
	env := releasedDiagnosticEnv(t, platform)
	versionCommand := binary.command(t, "version", "--json")
	versionCommand.Env = env
	output, err := versionCommand.Output()
	if err != nil {
		t.Fatalf("read %s version: %v", binary.name, err)
	}
	assertReleasedCLIVersion(t, binary.name, cliAPI, output)
	command := binary.command(t, "compatibility", "--platform", platform, "--json", "--no-interactive")
	command.Env = env
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err = command.Output()
	if wantTooOld {
		var exitError *exec.ExitError
		var failure struct {
			Code    string `json:"code"`
			Context struct {
				Status     string `json:"status"`
				CLI        int    `json:"cli_api_version"`
				Backend    int    `json:"backend_api_version"`
				MinimumCLI int    `json:"backend_min_supported_cli_api_version"`
			} `json:"context"`
		}
		if !errors.As(err, &exitError) || exitError.ExitCode() != 4 || len(output) != 0 ||
			json.Unmarshal(stderr.Bytes(), &failure) != nil || failure.Code != "ERR_API_VERSION_MISMATCH" ||
			failure.Context.Status != "cli_maybe_too_old" || failure.Context.CLI != cliAPI ||
			failure.Context.Backend != version.APIVersion || failure.Context.MinimumCLI != version.MinSupportedCLIAPIVersion {
			t.Fatalf("API V%d diagnostic: stdout=%s stderr=%s error=%v", cliAPI, output, stderr.String(), err)
		}
		t.Logf("CLI API V%d, Backend API V%d, minimum CLI API V%d: %s, %s, exit %d",
			failure.Context.CLI, failure.Context.Backend, failure.Context.MinimumCLI, failure.Context.Status, failure.Code, exitError.ExitCode())
		return
	}

	var success struct {
		Data struct {
			Compatibility struct {
				Status  string `json:"status"`
				Backend struct {
					API        int `json:"api_version"`
					MinimumCLI int `json:"min_supported_cli_api_version"`
				} `json:"backend"`
			} `json:"compatibility"`
		} `json:"data"`
	}
	result := &success.Data.Compatibility
	if err != nil || stderr.Len() != 0 || json.Unmarshal(output, &success) != nil || result.Status != "compatible" ||
		result.Backend.API != version.APIVersion || result.Backend.MinimumCLI != version.MinSupportedCLIAPIVersion {
		t.Fatalf("API V%d diagnostic: stdout=%s stderr=%s error=%v", cliAPI, output, stderr.String(), err)
	}
}

func newReleasedCLIFixture(t *testing.T) *releasedCLIFixture {
	t.Helper()
	fixture := &releasedCLIFixture{db: setupKanikoListTestDB(t), humanHeaders: make(map[string]string), legacyOutput: make(map[string]map[string]map[string]any)}
	if err := fixture.db.AutoMigrate(&model.Jobtemplate{}, &model.Image{}, &model.ImageAccount{}, &model.ImageUser{}, &model.ModelDownload{}, &model.UserModelDownload{}); err != nil {
		t.Fatal(err)
	}
	createKanikoListTestUsers(t, fixture.db, "alice", "bob")
	for id := uint(1); id <= 201; id++ {
		if err := fixture.db.Create(&model.Jobtemplate{Model: gorm.Model{ID: id}, Name: fmt.Sprintf("compat-template-%03d", id), Template: "{}", UserID: 1}).Error; err != nil {
			t.Fatal(err)
		}
		createKanikoListTestRecords(t, fixture.db, model.Kaniko{Model: gorm.Model{ID: id}, UserID: 1})
		for _, row := range []any{
			&model.Image{Model: gorm.Model{ID: id}, UserID: 1, ImageLink: fmt.Sprintf("test.invalid/compat-image-%03d", id)},
			&model.ModelDownload{Model: gorm.Model{ID: id}, Name: fmt.Sprintf("compat-download-%03d", id), CreatorID: 1, Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady},
		} {
			if err := fixture.db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	createKanikoListTestRecords(t, fixture.db, model.Kaniko{Model: gorm.Model{ID: 202}, UserID: 2})
	if err := fixture.db.Create(&model.Image{Model: gorm.Model{ID: 202}, UserID: 2, ImageLink: "test.invalid/foreign-private-image"}).Error; err != nil {
		t.Fatal(err)
	}
	kubeClient := releasedCLICompatibilityKube(&fixture.mode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		fixture.traceMu.Lock()
		fixture.trace = append(fixture.trace, c.Request.URL.String())
		fixture.traceMu.Unlock()
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: 1, Username: "alice", RolePlatform: model.RoleUser, RoleAccount: model.RoleUser})
		if fixture.mode.Load() == 2 || (fixture.mode.Load() == 3 && c.Query("page") == "2") {
			resputil.HandleError(c, bizerr.Internal.DatabaseError.New("fixture list failed"))
			c.Abort()
			return
		}
		c.Next()
	})
	router.GET("/api/v1/jobtemplate/list", (&handler.JobTemplateMgr{}).UserListJobTemplates)
	router.GET("/api/v1/images/kaniko", func(c *gin.Context) {
		owner := util.GetToken(c).UserID
		(&ImagePackMgr{}).listKanikoPageWithDB(c, fixture.db, &owner)
	})
	router.GET("/api/v1/images/image", (&ImagePackMgr{}).UserListImage)
	router.GET("/api/v1/model-download/models/downloads", (&handler.ModelDownloadMgr{}).ListDownloads)
	router.GET("/api/cli/compatibility", (&handler.CLICompatibilityMgr{}).GetCompatibility)
	handler.NewNodeMgr(&handler.RegisterConfig{Client: kubeClient}).RegisterProtected(router.Group("/api/v1/nodes"))
	fixture.server = httptest.NewServer(router)
	return fixture
}

type releasedCompletePodClient struct {
	client.Client
	mode *atomic.Int32
}

func releasedCLICompatibilityKube(mode *atomic.Int32) client.Client {
	return &releasedCompletePodClient{mode: mode}
}

func (c *releasedCompletePodClient) List(_ context.Context, list client.ObjectList, opts ...client.ListOption) error {
	options := &client.ListOptions{}
	options.ApplyOptions(opts)
	if options.Limit != 0 || options.Continue != "" || options.FieldSelector.String() != "spec.nodeName=node-a" {
		return bizerr.Internal.ServiceError.New(fmt.Sprintf("unexpected complete Pod query: %+v", options))
	}
	pods := list.(*corev1.PodList)
	pods.Items = []corev1.Pod{}
	if c.mode.Load() != 1 {
		for i := 1; i <= 201; i++ {
			pods.Items = append(pods.Items, corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("compat-pod-%03d", i), Namespace: "test"}})
		}
	}
	return nil
}

func (fixture *releasedCLIFixture) checkRead(t *testing.T, binary releasedCompatibilityCLI, binaryIndex int, tc releasedCompatibilityCase, scenario int32) {
	t.Helper()
	fixture.traceMu.Lock()
	fixture.trace = nil
	fixture.traceMu.Unlock()
	args := append(append([]string{}, tc.args...), "--json", "--no-interactive")
	command := binary.command(t, args...)
	home := t.TempDir()
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home, "CRATER_LANG=en", "CRATER_TEST_SANDBOX=1", "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL=" + fixture.server.URL}
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	if scenario == 2 || (scenario == 3 && tc.requests[binaryIndex] > 1) {
		if err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), "fixture list failed") {
			t.Fatalf("failure must not produce a successful partial list: %v; %s; %s", err, stdout.String(), stderr.String())
		}
		return
	}
	if err != nil || stderr.Len() != 0 {
		t.Fatalf("CLI read failed: %v; %s", err, stderr.String())
	}
	want := 201
	if scenario == 1 {
		want = 0
	}
	expectNull := scenario == 1 && binary.name == releasedV4 && tc.name == "templates"
	items := assertReleasedCLIJSON(t, stdout.Bytes(), tc.key, want, expectNull)
	if scenario == 0 {
		fixture.assertCompleteOutput(t, binary.name, tc.name, items)
	}
	fixture.assertRequests(t, binary, binaryIndex, tc, scenario, len(items))
	if scenario == 0 {
		fixture.assertHumanOutput(t, binary, tc, home)
	}
	if directory := os.Getenv("CLI_COMPATIBILITY_OUTPUT"); directory != "" {
		name := fmt.Sprintf("%s-%s-%d.json", binary.name, tc.name, scenario)
		if err := os.WriteFile(filepath.Join(directory, name), stdout.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func (fixture *releasedCLIFixture) assertCompleteOutput(t *testing.T, cliName, kind string, items []json.RawMessage) {
	t.Helper()
	want := 201
	rows := make(map[string]map[string]any, len(items))
	for _, raw := range items {
		var row map[string]any
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		rows[cliCompatibilityResourceID(kind, row)] = row
	}
	if len(rows) != want {
		t.Fatalf("duplicate or missing resource identity: got %d unique rows, want %d", len(rows), want)
	}
	if cliName == releasedV4 {
		fixture.legacyOutput[kind] = rows
	} else if !reflect.DeepEqual(rows, fixture.legacyOutput[kind]) {
		t.Error("complete JSON resource fields or values differ between old and new CLI")
	}
}

func (fixture *releasedCLIFixture) assertHumanOutput(t *testing.T, binary releasedCompatibilityCLI, tc releasedCompatibilityCase, home string) {
	t.Helper()
	command := binary.command(t, append(append([]string{}, tc.args...), "--no-interactive")...)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home, "CRATER_LANG=en", "CRATER_TEST_SANDBOX=1", "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL=" + fixture.server.URL}
	humanOutput, err := command.Output()
	lines := strings.Split(strings.TrimSpace(string(humanOutput)), "\n")
	if err != nil || len(lines) < 202 || bytes.Contains(humanOutput, []byte("foreign-private-image")) {
		t.Fatalf("human output lost complete rows: lines=%d; %v", len(lines), err)
	}
	if binary.name == releasedV4 {
		fixture.humanHeaders[tc.name] = strings.Join(strings.Fields(lines[0]), " ")
	} else if strings.Join(strings.Fields(lines[0]), " ") != fixture.humanHeaders[tc.name] {
		t.Errorf("table header changed: %q, want %q", lines[0], fixture.humanHeaders[tc.name])
	}
	if directory := os.Getenv("CLI_COMPATIBILITY_OUTPUT"); directory != "" {
		if err := os.WriteFile(filepath.Join(directory, binary.name+"-"+tc.name+"-table.txt"), humanOutput, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func (fixture *releasedCLIFixture) assertRequests(t *testing.T, binary releasedCompatibilityCLI, binaryIndex int, tc releasedCompatibilityCase, scenario int32, count int) {
	t.Helper()
	fixture.traceMu.Lock()
	t.Logf("%s %s: count=%d requests=%v", binary.name, strings.Join(tc.args, " "), count, fixture.trace)
	if (scenario == 0 || scenario == 3) && len(fixture.trace) != tc.requests[binaryIndex] {
		t.Errorf("expected %d real list requests, got %v", tc.requests[binaryIndex], fixture.trace)
	}
	fixture.traceMu.Unlock()
}

func assertReleasedCLIJSON(t *testing.T, output []byte, key string, want int, expectNull bool) []json.RawMessage {
	t.Helper()
	var response struct{ Data map[string]json.RawMessage }
	if err := json.Unmarshal(output, &response); err != nil {
		t.Fatal(err)
	}
	if expectNull {
		if string(response.Data[key]) != "null" {
			t.Fatalf("empty legacy CLI template list must be null: %s", output)
		}
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(response.Data[key], &items); err != nil || items == nil {
		t.Fatalf("CLI resource array changed: %s; %v", string(output), err)
	}
	if len(items) != want || strings.Contains(string(output), "bob") {
		t.Fatalf("incomplete result or foreign-owner leak: got %d, want %d", len(items), want)
	}
	return items
}

func TestSupportedLegacyCLIListResponses(t *testing.T) {
	for _, tc := range []struct {
		binary releasedCompatibilityCLI
		api    int
	}{
		{releasedCompatibilityCLI{"v8", os.Getenv("V8_CLI_BIN")}, 8},
		{releasedCompatibilityCLI{"v9", os.Getenv("V9_CLI_BIN")}, 9},
		{releasedCompatibilityCLI{"v10", os.Getenv("V10_CLI_BIN")}, 10},
	} {
		t.Run(tc.binary.name, func(t *testing.T) {
			if tc.binary.path == "" {
				t.Skipf("historical API V%d binary was not supplied", tc.api)
			}
			output, err := tc.binary.command(t, "version", "--json").Output()
			if err != nil {
				t.Fatal(err)
			}
			assertReleasedCLIVersion(t, tc.binary.name, tc.api, output)

			fixture := newReleasedCLIFixture(t)
			t.Cleanup(fixture.server.Close)
			for _, list := range []struct {
				key, path string
				args      []string
			}{
				{"templates", "/api/v1/jobtemplate/list", []string{"template", "ls"}},
				{"builds", "/api/v1/images/kaniko", []string{"image", "build", "ls", "--all-pages"}},
			} {
				t.Run(list.key, func(t *testing.T) {
					fixture.traceMu.Lock()
					fixture.trace = nil
					fixture.traceMu.Unlock()
					args := append(list.args, "--json", "--no-interactive")
					cmd := tc.binary.command(t, args...)
					home := t.TempDir()
					cmd.Env = []string{
						"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home,
						"CRATER_LANG=en", "CRATER_TEST_SANDBOX=1", "CRATER_TEST_SANDBOX_HTTP=passthrough",
						"CRATER_TEST_SANDBOX_PLATFORM_URL=" + fixture.server.URL,
					}
					var stderr bytes.Buffer
					cmd.Stderr = &stderr
					stdout, err := cmd.Output()
					if err != nil || stderr.Len() != 0 {
						t.Fatalf("historical CLI list failed: %v, stderr=%s", err, stderr.String())
					}
					items := assertReleasedCLIJSON(t, stdout, list.key, 201, false)
					ids := make(map[string]struct{}, len(items))
					for _, item := range items {
						var row map[string]any
						if err := json.Unmarshal(item, &row); err != nil {
							t.Fatal(err)
						}
						ids[cliCompatibilityResourceID(list.key, row)] = struct{}{}
					}
					if len(ids) != 201 {
						t.Fatalf("got %d distinct identities, want 201", len(ids))
					}
					fixture.traceMu.Lock()
					defer fixture.traceMu.Unlock()
					if !reflect.DeepEqual(fixture.trace, []string{list.path}) {
						t.Fatalf("legacy request should omit pagination parameters: %v", fixture.trace)
					}
				})
			}
		})
	}
}
