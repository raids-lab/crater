package job_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/raids-lab/crater/cli/internal/snaptest"
	"github.com/raids-lab/crater/cli/pkg/errorcodes"
)

func newJobQueueSnapshotServer(t *testing.T) *httptest.Server {
	t.Helper()
	const olderJob = `{"name":"train","jobName":"vcjob-alice-train","jobType":"custom","accountId":1,"account":"Public","userInfo":{"username":"alice","nickname":"Alice"},"resources":{"cpu":"2","memory":"4Gi"},"createdAt":"2026-12-05T08:00:00Z","phase":"Pending","reason":"QueueQuotaExceeded"}`
	const myJob = `{"name":"notebook","jobName":"vcjob-bob-notebook","jobType":"jupyter","accountId":1,"account":"Public","userInfo":{"username":"bob","nickname":"Bob"},"resources":{"cpu":"1"},"createdAt":"2026-12-05T08:01:30Z","phase":"Inqueue"}`
	const projectJob = `{"name":"ddp","jobName":"vcjob-carol-ddp","jobType":"pytorch","accountId":7,"account":"Project","userInfo":{"username":"carol","nickname":"Carol"},"resources":{"nvidia.com/gpu":"2"},"createdAt":"2026-12-05T08:03:05Z","phase":"Init","reason":"NewAdmissionPolicy"}`
	const jobWithControls = `{
		"name":"multi-gpu","jobName":"vcjob-dana-distributed-training-中文实验\t01","jobType":"custom",
		"accountId":8,"account":"机器学习与分布式系统项目组\nGPU","userInfo":{"username":"dana\tli","nickname":"Dana"},
		"resources":{"cpu":"32","memory":"128Gi\r","nvidia.com/gpu":"4"},
		"createdAt":null,"phase":"Inqueue\b","reason":"SchedulerNewReason\u001b[31m"
	}`
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("queue request used %s, want GET", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		jobs := []json.RawMessage{json.RawMessage(olderJob), json.RawMessage(myJob)}
		reasonsAvailable := true
		switch {
		case r.URL.Path == "/api/v1/vcjobs/queue" && r.URL.RawQuery == "mine=true":
			jobs = jobs[1:]
		case r.URL.Path == "/api/v1/vcjobs/queue" && r.URL.RawQuery == "":
		case r.URL.Path == "/api/v1/admin/vcjobs/queue" && r.URL.RawQuery == "":
			jobs = append(jobs, json.RawMessage(jobWithControls), json.RawMessage(projectJob))
			reasonsAvailable = false
		default:
			t.Errorf("unexpected queue URL: %s", r.URL)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"observedAt": "2026-12-05T08:03:00Z", "reasonsAvailable": reasonsAvailable, "jobs": jobs,
			},
		}); err != nil {
			t.Errorf("write queue response: %v", err)
		}
	}))
}

func TestJobQueueSnapshots(t *testing.T) {
	cases := []snaptest.Case{
		{ID: "01-current-account-table", Args: []string{"job", "queue", "--no-interactive"}},
		{ID: "02-mine-json", Args: []string{"job", "queue", "--mine", "--json"}},
		{ID: "03-admin-all-table", Args: []string{"admin", "job", "queue", "--no-interactive"}},
		{ID: "04-admin-account-json", Args: []string{"admin", "job", "queue", "--account", "7", "--json"}},
		{ID: "05-admin-empty-json", Args: []string{"admin", "job", "queue", "--account", "999", "--json"}},
		{ID: "06-admin-empty-table", Args: []string{"admin", "job", "queue", "--account", "999", "--no-interactive"}},
		{ID: "07-extra-arg-json", Args: []string{"job", "queue", "extra", "--json"}},
		{ID: "08-admin-invalid-account-json", Args: []string{"admin", "job", "queue", "--account", "invalid", "--json"}},
		{ID: "09-admin-account-raw-json", Args: []string{"admin", "job", "queue", "--account", "8", "--json"}},
		{ID: "10-user-option-zsh", Args: []string{"__complete", "zsh", "4", "crater", "job", "queue", "--mi"}},
		{ID: "11-admin-option-zsh", Args: []string{"__complete", "zsh", "5", "crater", "admin", "job", "queue", "--acc"}},
	}
	server := newJobQueueSnapshotServer(t)
	defer server.Close()
	bin := snaptest.CraterExecutable(t)
	update := os.Getenv("UPDATE_SNAPSHOTS") == "1" || os.Getenv("UPDATE_SNAPSHOTS") == "true"
	for _, lang := range []string{"en", "zh-CN"} {
		t.Run(lang, func(t *testing.T) {
			env := append(snaptest.EnvMinimal(t.TempDir(), lang),
				"CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			results := runJobCases(t, bin, env, cases)
			path := snaptest.GoldenFileT(t, "job", "queue", lang)
			if err := snaptest.MatchOrUpdateGolden(path, lang, cases, results, update); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestJobQueueErrors(t *testing.T) {
	const observedAt = `"observedAt":"2026-12-05T08:03:00Z"`
	tests := []struct {
		name       string
		httpStatus int
		body       string
		craterCode int
		wantCode   string
		wantMsg    string
	}{
		{
			name:       "admin access denied",
			httpStatus: http.StatusForbidden,
			body:       `{"code":40301,"msg":"permission denied"}`,
			craterCode: 40301,
			wantCode:   errorcodes.ErrForbidden403,
			wantMsg:    "permission denied",
		},
		{
			name:       "server unavailable",
			httpStatus: http.StatusServiceUnavailable,
			body:       `{"code":50002,"msg":"queue service unavailable"}`,
			craterCode: 50002,
			wantCode:   errorcodes.ErrServerInternal5XX,
			wantMsg:    "queue service unavailable",
		},
		{
			name:       "missing jobs",
			httpStatus: http.StatusOK,
			body:       `{"code":0,"data":{` + observedAt + `,"reasonsAvailable":true}}`,
			wantCode:   errorcodes.ErrAPIOther,
			wantMsg:    "job queue response is missing jobs",
		},
		{
			name:       "invalid createdAt",
			httpStatus: http.StatusOK,
			body:       `{"code":0,"data":{` + observedAt + `,"reasonsAvailable":true,"jobs":[{"createdAt":"bad-time"}]}}`,
			wantCode:   errorcodes.ErrAPIOther,
			wantMsg:    "platform returned an invalid response",
		},
		{
			name:     "timeout",
			wantCode: errorcodes.ErrNetworkFailure,
			wantMsg:  "context deadline exceeded",
		},
	}
	bin := snaptest.CraterExecutable(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := snaptest.EnvMinimal(t.TempDir(), "en")
			if tt.httpStatus == 0 {
				env = append(env, "CRATER_TEST_SANDBOX_HTTP=timeout")
			} else {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != "/api/v1/admin/vcjobs/queue" {
						t.Errorf("unexpected request: %s %s", r.Method, r.URL)
						http.NotFound(w, r)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tt.httpStatus)
					_, _ = io.WriteString(w, tt.body)
				}))
				t.Cleanup(server.Close)
				env = append(env, "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			}
			result, err := snaptest.Run(bin, env, []string{"admin", "job", "queue", "--json"})
			if err != nil {
				t.Fatal(err)
			}
			if result.ExitCode != errorcodes.ExitAPI || result.Stdout != "" {
				t.Fatalf("exit=%d stdout=%q stderr=%s, want API exit and no stdout", result.ExitCode, result.Stdout, result.Stderr)
			}

			var got struct {
				Category string `json:"category"`
				Code     string `json:"code"`
				Message  string `json:"message"`
				Context  struct {
					HTTPStatus *int   `json:"http_status"`
					CraterCode int    `json:"crater_code"`
					Msg        string `json:"msg"`
				} `json:"context"`
			}
			if err := json.Unmarshal([]byte(result.Stderr), &got); err != nil {
				t.Fatalf("decode JSON error %q: %v", result.Stderr, err)
			}
			if got.Category != errorcodes.CategoryAPI || got.Code != tt.wantCode ||
				!strings.Contains(got.Message, tt.wantMsg) || !strings.Contains(got.Context.Msg, tt.wantMsg) ||
				got.Context.CraterCode != tt.craterCode {
				t.Errorf("unexpected JSON error: %s", result.Stderr)
			}
			if tt.httpStatus == 0 {
				if got.Context.HTTPStatus != nil {
					t.Errorf("unexpected HTTP status in timeout error: %s", result.Stderr)
				}
			} else if got.Context.HTTPStatus == nil || *got.Context.HTTPStatus != tt.httpStatus {
				t.Errorf("want HTTP status %d, got JSON error: %s", tt.httpStatus, result.Stderr)
			}
		})
	}
}
