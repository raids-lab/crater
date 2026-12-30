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

package download_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/snaptest"
	"github.com/raids-lab/crater/cli/internal/version"
	"github.com/raids-lab/crater/cli/pkg/errorcodes"
)

func TestDownloadPagingAndBackendVersionAreIndependent(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		name    string
		version int
	}{
		{"backend reports minimum supported API", version.MinSupportedBackendAPIVersion},
		{"backend reports API V14", 14},
		{"backend reports API V13", 13},
		{"backend reports API V12", 12},
		{"backend reports API V11", 11},
		{"backend reports API V10", 10},
		{"backend reports API V9", 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var listCalls, compatibilityCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var data any
				switch {
				case r.Method == http.MethodGet && r.URL.Path == api.ModelDownloadListPath:
					listCalls.Add(1)
					q := r.URL.Query()
					if q.Get("page_size") != "1" || (q.Get("page") != "1" && q.Get("page") != "2") {
						t.Errorf("unexpected download query: %s", r.URL)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					list := map[string]any{
						"items": []api.ModelDownloadResp{{ID: 42}},
						"total": 2, "summary": map[string]int64{"Ready": 2},
					}
					// All versions return the same malformed first page and a valid second page.
					if q.Get("page") == "2" {
						list["page"], list["page_size"] = 2, 1
					}
					data = list
				case r.Method == http.MethodGet && r.URL.Path == api.CompatibilityPath:
					compatibilityCalls.Add(1)
					data = api.CompatibilityInfo{APIVersion: tc.version, MinSupportedCLIAPIVersion: 8}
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
			run := func(args ...string) *snaptest.Result {
				t.Helper()
				result, err := snaptest.Run(bin, env, append(args, "--json", "--no-interactive"))
				if err != nil {
					t.Fatal(err)
				}
				return result
			}

			for _, command := range []string{"download", "model-download"} {
				result := run(command, "ls", "--page", "1", "--page-size", "1")
				failure := downloadDiagnosticError(t, result)
				if failure.Code != errorcodes.ErrAPIOther || failure.Context["http_status"] != float64(http.StatusOK) ||
					!strings.Contains(failure.Message, "page and page_size must be positive integers") ||
					strings.Contains(strings.ToLower(failure.Message), "upgrade") {
					t.Fatalf("%s misclassified a malformed page: %s", command, result.Stderr)
				}
				for _, key := range []string{"status", "reason", "backend_api_version", "cli_min_supported_backend_api_version"} {
					if _, exists := failure.Context[key]; exists {
						t.Fatalf("%s added unverified version context %s", command, key)
					}
				}
			}

			// An explicit version diagnostic is not a gate on a valid business response.
			valid := run("download", "ls", "--page", "2", "--page-size", "1")
			var page struct {
				Data struct {
					Downloads []api.ModelDownloadResp `json:"downloads"`
				} `json:"data"`
			}
			if valid.ExitCode != 0 || valid.Stderr != "" || json.Unmarshal([]byte(valid.Stdout), &page) != nil ||
				len(page.Data.Downloads) != 1 || page.Data.Downloads[0].ID != 42 {
				t.Fatalf("valid pagination did not succeed: %+v", valid)
			}
			if listCalls.Load() != 3 || compatibilityCalls.Load() != 0 {
				t.Fatalf("ordinary commands made %d list requests and %d version requests, want 3 and 0",
					listCalls.Load(), compatibilityCalls.Load())
			}

			result := run("compatibility", "--platform", server.URL)
			if tc.version < version.MinSupportedBackendAPIVersion {
				failure := downloadDiagnosticError(t, result)
				if failure.Code != errorcodes.ErrAPIVersionMismatch ||
					failure.Context["status"] != "backend_maybe_too_old" ||
					failure.Context["backend_api_version"] != float64(tc.version) ||
					failure.Context["cli_min_supported_backend_api_version"] != float64(version.MinSupportedBackendAPIVersion) {
					t.Fatalf("explicit V%d version diagnostic: %s", tc.version, result.Stderr)
				}
			} else {
				var diagnostic struct {
					Data struct {
						Compatibility struct {
							Status  string `json:"status"`
							Backend struct {
								Version int `json:"api_version"`
							} `json:"backend"`
						} `json:"compatibility"`
					} `json:"data"`
				}
				if result.ExitCode != 0 || result.Stderr != "" || json.Unmarshal([]byte(result.Stdout), &diagnostic) != nil ||
					diagnostic.Data.Compatibility.Status != "compatible" || diagnostic.Data.Compatibility.Backend.Version != tc.version {
					t.Fatalf("explicit V%d version diagnostic: %+v", tc.version, result)
				}
			}
			if listCalls.Load() != 3 || compatibilityCalls.Load() != 1 {
				t.Fatalf("explicit diagnostics made %d list requests and %d version requests, want 3 and 1",
					listCalls.Load(), compatibilityCalls.Load())
			}
			t.Logf("ordinary commands used list endpoint only; explicit version request reported API V%d", tc.version)
		})
	}
}

type downloadDiagnosticFailure struct {
	Category string         `json:"category"`
	Code     string         `json:"code"`
	Message  string         `json:"message"`
	Context  map[string]any `json:"context"`
}

func downloadDiagnosticError(t *testing.T, result *snaptest.Result) downloadDiagnosticFailure {
	t.Helper()
	var failure downloadDiagnosticFailure
	if result.ExitCode != 4 || result.Stdout != "" || json.Unmarshal([]byte(result.Stderr), &failure) != nil ||
		failure.Category != errorcodes.CategoryAPI {
		t.Fatalf("expected a single API error and no successful output: %+v", result)
	}
	return failure
}
