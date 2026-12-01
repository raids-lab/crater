package read_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/snaptest"
	"github.com/raids-lab/crater/cli/pkg/errorcodes"
)

func TestReviewListCommandsRejectInvalidResponses(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		name     string
		args     []string
		status   int
		body     string
		wantCode string
	}{
		{"template bad gateway", []string{"template", "ls"}, 502, `{"broken"`, errorcodes.ErrServerInternal5XX},
		{"operation log bad gateway", []string{"admin", "operation-logs"}, 502, `{"broken"`, errorcodes.ErrServerInternal5XX},
		{"download bad gateway", []string{"download", "ls"}, 502, `{"broken"`, errorcodes.ErrServerInternal5XX},
		{"V11 paginated request got array", []string{"template", "ls"}, 200, `{"code":0,"data":[{"id":1}]}`, errorcodes.ErrAPIOther},
		{"download missing page metadata", []string{"download", "ls"}, 200, `{"code":0,"data":{"items":[],"total":0,"summary":{}}}`, errorcodes.ErrAPIOther},
		{"image returns empty first page for nonempty list", []string{"image", "ls", "--page-size", "1"}, 200, `{"code":0,"data":{"items":[],"total":201,"page":1,"page_size":1}}`, errorcodes.ErrAPIOther},
		{"download returns incomplete last page", []string{"download", "ls", "--page", "2", "--page-size", "2"}, 200, `{"code":0,"data":{"items":[],"total":3,"page":2,"page_size":2}}`, errorcodes.ErrAPIOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			env := append(snaptest.EnvMinimal(t.TempDir(), "en"),
				"CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			result, err := snaptest.Run(bin, env, append(tc.args, "--json", "--no-interactive"))
			var failure struct {
				Code    string `json:"code"`
				Context struct {
					HTTPStatus int `json:"http_status"`
				} `json:"context"`
			}
			if err != nil || result.ExitCode != 4 || result.Stdout != "" ||
				json.Unmarshal([]byte(result.Stderr), &failure) != nil || failure.Code != tc.wantCode ||
				(tc.status == 502 && failure.Context.HTTPStatus != 502) || strings.Contains(result.Stderr, "upgrade the backend") {
				t.Fatalf("result=%+v err=%v; want code=%s and no successful output", result, err, tc.wantCode)
			}
		})
	}
}

func TestReviewImageBuildSinglePage(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		path string
		args []string
	}{
		{"/api/v1/images/kaniko", []string{"image", "build", "ls"}},
		{"/api/v1/admin/images/kaniko", []string{"admin", "image", "build-ls"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				query := r.URL.Query()
				if r.URL.Path != tc.path || query.Get("page") != "1" || query.Get("page_size") != "1" || query.Get("sort") != "-createdAt" {
					t.Errorf("requested %s; want the single visible page", r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.Response[api.Page[api.KanikoInfo]]{
					Data: api.Page[api.KanikoInfo]{Items: []api.KanikoInfo{{ID: 201}}, Total: 201, Page: 1, PageSize: 1},
				})
			}))
			defer server.Close()
			env := append(snaptest.EnvMinimal(t.TempDir(), "en"),
				"CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			result, err := snaptest.Run(bin, env, append(tc.args, "--page-size", "1", "--json", "--no-interactive"))
			var response struct {
				Data struct {
					Builds     []api.KanikoInfo         `json:"builds"`
					Pagination api.Page[api.KanikoInfo] `json:"pagination"`
				} `json:"data"`
			}
			if err != nil || result.ExitCode != 0 || requests.Load() != 1 ||
				json.Unmarshal([]byte(result.Stdout), &response) != nil || len(response.Data.Builds) != 1 ||
				response.Data.Builds[0].ID != 201 || response.Data.Pagination.Total != 201 ||
				response.Data.Pagination.PageSize != 1 {
				t.Fatalf("result=%+v err=%v, requests=%d", result, err, requests.Load())
			}
		})
	}
}

func TestReviewOperationLogsRead201DuringConcurrentWrites(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := requests.Add(1)
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("limit") == "201" && q.Get("page") == "1" && !q.Has("page_size") {
			items := make([]json.RawMessage, 201)
			for i := range items {
				items[i] = json.RawMessage(fmt.Sprintf(`{"id":%d}`, 201-i))
			}
			_ = json.NewEncoder(w).Encode(api.Response[api.OperationLogs]{
				Data: api.OperationLogs{Items: items, Total: 201},
			})
			return
		}
		// The baseline's bounded pages see a new record arrive before page two.
		items := make([]int, 200)
		for i := range items {
			items[i] = 201 - i
		}
		if call == 2 {
			items = []int{2, 1}
		}
		_ = json.NewEncoder(w).Encode(api.Response[api.Page[int]]{
			Data: api.Page[int]{Items: items, Total: 200 + int64(call), Page: int(call), PageSize: 200},
		})
	}))
	defer server.Close()
	env := append(snaptest.EnvMinimal(t.TempDir(), "en"),
		"CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
	result, err := snaptest.Run(bin, env, []string{"admin", "operation-logs", "--limit", "201", "--json", "--no-interactive"})
	var response struct {
		Data struct {
			Logs api.OperationLogs `json:"operation_logs"`
		} `json:"data"`
	}
	if err != nil || result.ExitCode != 0 || requests.Load() != 1 ||
		json.Unmarshal([]byte(result.Stdout), &response) != nil || response.Data.Logs.Total != 201 ||
		len(response.Data.Logs.Items) != 201 {
		t.Fatalf("result=%+v err=%v requests=%d", result, err, requests.Load())
	}
	for i, row := range response.Data.Logs.Items {
		var log struct{ ID int }
		if err := json.Unmarshal(row, &log); err != nil || log.ID != 201-i {
			t.Fatalf("row %d = %s; want ID %d", i, row, 201-i)
		}
	}
}

func TestReviewPaginatedErrorClassification(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		name       string
		args       []string
		status     int
		body       string
		code       string
		craterCode int
		message    string
		detail     string
	}{
		{"transport disconnect", []string{"template", "ls"}, 0, "", errorcodes.ErrNetworkFailure, 0, "", ""},
		{"invalid HTTP 200 JSON", []string{"template", "ls"}, http.StatusOK, `{"marker":"private-fixture"`, errorcodes.ErrAPIOther, 0, "platform returned an invalid response", ""},
		{"invalid HTTP 200 download page", []string{"download", "ls"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":{"items":[],"total":0}}`, errorcodes.ErrAPIOther, 0, "fixture response", "page and page_size must be positive integers"},
		{"invalid HTTP 200 page", []string{"template", "ls"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":{"items":{},"total":0,"page":1,"page_size":200}}`, errorcodes.ErrAPIOther, 0, "fixture response", "invalid paginated list response"},
		{"invalid HTTP 200 operation log data", []string{"admin", "operation-logs", "--limit", "201"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":{"items":{},"total":0}}`, errorcodes.ErrAPIOther, 0, "fixture response", "invalid operation log list response"},
		{"HTTP 502 malformed operation log response", []string{"admin", "operation-logs", "--limit", "201"}, http.StatusBadGateway, `{"marker":"private-fixture"`, errorcodes.ErrServerInternal5XX, 0, "Bad Gateway", ""},
		{"HTTP 502 base users", []string{"admin", "user", "ls", "--base"}, http.StatusBadGateway, `{"marker":"private-fixture"`, errorcodes.ErrServerInternal5XX, 0, "Bad Gateway", ""},
		{"HTTP 502 available images", []string{"image", "ls", "--available"}, http.StatusBadGateway, `{"marker":"private-fixture"`, errorcodes.ErrServerInternal5XX, 0, "Bad Gateway", ""},
		{"HTTP 502 shared dataset users", []string{"dataset", "users", "1"}, http.StatusBadGateway, `{"marker":"private-fixture"`, errorcodes.ErrServerInternal5XX, 0, "Bad Gateway", ""},
		{"complete image list rejects page shape", []string{"image", "ls", "--arch", "arm64"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":{"items":[],"page":1,"page_size":200,"total":0}}`, errorcodes.ErrAPIOther, 0, "fixture response", "missing imageList"},
		{"complete image list rejects null payload", []string{"image", "ls", "--arch", "arm64"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":{"imageList":null}}`, errorcodes.ErrAPIOther, 0, "fixture response", "imageList must be an array"},
		{"complete user list rejects null payload", []string{"admin", "user", "ls", "--search", "nickname"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":null}`, errorcodes.ErrAPIOther, 0, "fixture response", "expected an array"},
		{"complete order results reject duplicate IDs", []string{"order", "ls", "--search", "job"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":[{"id":1},{"id":1}]}`, errorcodes.ErrAPIOther, 0, "fixture response", "duplicate resource ID"},
		{"single user page rejects duplicate IDs", []string{"admin", "user", "ls", "--page-size", "2"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":{"items":[{"id":1},{"id":1}],"total":201,"page":1,"page_size":2}}`, errorcodes.ErrAPIOther, 0, "fixture response", "duplicate resource ID"},
		{"download returns rows beyond total", []string{"download", "ls", "--page", "2", "--page-size", "1"}, http.StatusOK, `{"code":0,"msg":"fixture response","data":{"items":[{"id":1}],"total":1,"page":2,"page_size":1}}`, errorcodes.ErrAPIOther, 0, "fixture response", "items extend past total"},
		{"HTTP 502 business error", []string{"template", "ls"}, http.StatusBadGateway, `{"code":50201,"msg":"gateway upstream error"}`, errorcodes.ErrServerInternal5XX, 50201, "gateway upstream error", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status == 0 {
					conn, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close()
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(server.Close)
			server.Config.SetKeepAlivesEnabled(false)

			env := append(snaptest.EnvMinimal(t.TempDir(), "en"),
				"CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			result, err := snaptest.Run(bin, env, append(tc.args, "--json", "--no-interactive"))
			if err != nil || result.ExitCode != 4 || result.Stdout != "" {
				t.Fatalf("expected failure with empty stdout, result=%+v error=%v", result, err)
			}
			var failure struct {
				Category string `json:"category"`
				Code     string `json:"code"`
				Context  struct {
					HTTPStatus *int   `json:"http_status"`
					CraterCode *int   `json:"crater_code"`
					Message    string `json:"msg"`
					Detail     string `json:"detail"`
				} `json:"context"`
			}
			if err := json.Unmarshal([]byte(result.Stderr), &failure); err != nil {
				t.Fatalf("expected a single JSON error: %v; %s", err, result.Stderr)
			}
			if failure.Category != "api_error" || failure.Code != tc.code ||
				!strings.Contains(failure.Context.Message, tc.message) || strings.Contains(result.Stderr, "private-fixture") {
				t.Fatalf("unexpected error: %s", result.Stderr)
			}
			if got := failure.Context.HTTPStatus; (got == nil) != (tc.status == 0) || (got != nil && *got != tc.status) {
				t.Fatalf("wanted HTTP status %d (0 means absent); got %s", tc.status, result.Stderr)
			}
			if tc.detail == "" && failure.Context.Detail != "" || !strings.Contains(failure.Context.Detail, tc.detail) {
				t.Fatalf("wanted local detail %q; got %s", tc.detail, result.Stderr)
			}
			wantCraterCode := tc.craterCode != 0 || tc.detail != ""
			if got := failure.Context.CraterCode; (got != nil) != wantCraterCode || (got != nil && *got != tc.craterCode) {
				t.Fatalf("wanted Crater code %d (present=%t); got %s", tc.craterCode, wantCraterCode, result.Stderr)
			}
		})
	}
}
