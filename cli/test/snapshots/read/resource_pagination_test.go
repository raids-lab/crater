package read_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/raids-lab/crater/cli/internal/snaptest"
)

func TestCompleteResourceListsValidateIdentities(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		name        string
		args        []string
		key, second string
		total       int
		wantError   string
	}{
		{"admin dataset reordered", []string{"admin", "dataset", "ls"}, "datasets", "9007199254740992", 2, "duplicate resource ID"},
		{"dataset same count precise IDs", []string{"dataset", "ls"}, "datasets", "9007199254740993", 2, ""},
		{"admin account member inserted", []string{"admin", "account", "members", "1"}, "members", "9007199254740993", 3, "count changed"},
		{"account member removed", []string{"account", "members", "1"}, "members", "9007199254740993", 1, "count changed"},
		{"dataset invalid identity", []string{"dataset", "ls"}, "datasets", "null", 2, "invalid resource ID"},
		{"job mutable sort", []string{"job", "ls", "--sort", "status", "--all-pages", "--page-size", "1"}, "jobs", "9007199254740993", 2, "duplicate resource ID"},
		{"admin account", []string{"admin", "account", "ls"}, "accounts", "9007199254740992", 2, "duplicate resource ID"},
		{"template", []string{"template", "ls"}, "templates", "9007199254740992", 2, "duplicate resource ID"},
		{"image builds", []string{"image", "build", "ls", "--all-pages", "--page-size", "1"}, "builds", "9007199254740992", 2, "duplicate resource ID"},
		{"image", []string{"image", "ls"}, "images", "9007199254740992", 2, "duplicate resource ID"},
		{"orders", []string{"order", "ls"}, "orders", "9007199254740992", 2, "duplicate resource ID"},
		{"admin user", []string{"admin", "user", "ls"}, "users", "9007199254740992", 2, "duplicate resource ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				page := calls.Add(1)
				id, total := "9007199254740992", 2
				if page == 2 {
					id, total = tc.second, tc.total
				}
				// Keep typed uint fixtures portable on 32-bit clients.
				if tc.key != "datasets" && tc.key != "members" {
					id = "1"
				}
				// The server may cap the requested batch size.
				if r.URL.Query().Get("page") != fmt.Sprint(page) || page > 2 {
					t.Errorf("unexpected request %s", r.URL)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"code":0,"data":{"items":[{"id":%s,"jobName":"job-b","extra":"kept"}],"page":%d,"page_size":1,"total":%d}}`, id, page, total)
			}))
			defer server.Close()
			env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			result, err := snaptest.Run(bin, env, append(tc.args, "--json", "--no-interactive"))
			if err != nil || calls.Load() != 2 {
				t.Fatalf("result=%+v err=%v calls=%d", result, err, calls.Load())
			}
			if tc.wantError != "" {
				if result.ExitCode != 4 || result.Stdout != "" || !strings.Contains(result.Stderr, tc.wantError) {
					t.Fatalf("want API error %q, got %+v", tc.wantError, result)
				}
				return
			}
			var envelope struct {
				Data map[string][]struct {
					ID    uint64
					Extra string
				}
			}
			if result.ExitCode != 0 || json.Unmarshal([]byte(result.Stdout), &envelope) != nil {
				t.Fatalf("unexpected response %+v", result)
			}
			rows := envelope.Data[tc.key]
			if len(rows) != 2 || rows[0].ID != 9007199254740992 || rows[1].ID != 9007199254740993 || rows[1].Extra != "kept" {
				t.Fatalf("rows=%+v", rows)
			}
		})
	}
}

func TestResourceListErrorSnapshots(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/dataset/mydataset" {
			w.WriteHeader(http.StatusPartialContent)
			_, _ = fmt.Fprint(w, `{"code":0,"msg":"server supplied metadata","data":{"items":[],"total":0,"page":2,"page_size":1}}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"code":0,"msg":"","data":{"items":[{"id":1},{"id":1}],"total":2,"page":1,"page_size":200}}`)
	}))
	defer server.Close()
	for _, lang := range []string{"en", "zh-CN"} {
		t.Run(lang, func(t *testing.T) {
			env := append(snaptest.EnvMinimal(t.TempDir(), lang), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			cases := []snaptest.Case{
				{ID: "duplicate-resource", Args: []string{"admin", "dataset", "ls", "--json", "--no-interactive"}},
				{ID: "wrong-page", Args: []string{"dataset", "ls", "--json", "--no-interactive"}},
			}
			var results []*snaptest.Result
			for _, tc := range cases {
				result, err := snaptest.Run(bin, env, tc.Args)
				if err != nil || result.ExitCode != 4 || result.Stdout != "" {
					t.Fatalf("case %s: result=%+v err=%v", tc.ID, result, err)
				}
				results = append(results, result)
			}
			path := snaptest.GoldenFileT(t, "read", "resource-list-errors", lang)
			update := os.Getenv("UPDATE_SNAPSHOTS") == "1" || os.Getenv("UPDATE_SNAPSHOTS") == "true"
			if err := snaptest.MatchOrUpdateGolden(path, lang, cases, results, update); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAdminDownloadReadPaths(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		name             string
		args             []string
		page, size, sort string
		ids              []uint
		total            int
	}{
		{"single page", []string{"--page", "2", "--page-size", "1"}, "2", "1", "", []uint{1}, 2},
		{"search before paging", []string{"--search", "Select", "--page-size", "1"}, "1", "200", "-id", []uint{1}, 1},
		{"complete result", []string{"--all-pages"}, "1", "200", "-id", []uint{2, 1}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				q := r.URL.Query()
				if r.URL.Path != "/api/v1/admin/model-download/models/downloads" || q.Get("page") != tc.page || q.Get("page_size") != tc.size || q.Get("sort") != tc.sort || q.Get("include_summary") != "false" || q.Has("search") {
					t.Errorf("unexpected request %s", r.URL)
				}
				items := `[{"id":2,"name":"other"},{"id":1,"name":"selected"}]`
				if tc.page == "2" {
					items = `[{"id":1,"name":"selected"}]`
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"code":0,"data":{"items":%s,"total":2,"page":%s,"page_size":%s}}`, items, tc.page, tc.size)
			}))
			defer server.Close()
			env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			args := append([]string{"admin", "model-download", "ls", "--json", "--no-interactive"}, tc.args...)
			result, err := snaptest.Run(bin, env, args)
			var response struct {
				Data struct {
					Downloads  []struct{ ID uint }
					Pagination *struct{ Total int }
					Summary    json.RawMessage
				}
			}
			if err != nil || result.ExitCode != 0 || json.Unmarshal([]byte(result.Stdout), &response) != nil || calls.Load() != 1 {
				t.Fatalf("result=%+v err=%v calls=%d", result, err, calls.Load())
			}
			var ids []uint
			for _, item := range response.Data.Downloads {
				ids = append(ids, item.ID)
			}
			p := response.Data.Pagination
			if !slices.Equal(ids, tc.ids) || (tc.total == 0 && p != nil) || (tc.total > 0 && (p == nil || p.Total != tc.total)) || response.Data.Summary != nil {
				t.Fatalf("unexpected payload: %s", result.Stdout)
			}
		})
	}
}
