package read_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/raids-lab/crater/cli/internal/api"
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
		{"image", []string{"image", "ls", "--all-pages"}, "images", "9007199254740992", 2, "duplicate resource ID"},
		{"orders", []string{"order", "ls", "--all-pages"}, "orders", "9007199254740992", 2, "duplicate resource ID"},
		{"admin user", []string{"admin", "user", "ls", "--all-pages"}, "users", "9007199254740992", 2, "duplicate resource ID"},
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
				items := fmt.Sprintf(`[{"id":%s,"jobName":"job-b","extra":"kept"}]`, id)
				if tc.name == "account member removed" && page == 2 {
					items = "[]"
				}
				_, _ = fmt.Fprintf(w, `{"code":0,"data":{"items":%s,"page":%d,"page_size":1,"total":%d}}`, items, page, total)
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

func TestOrderListModesPreserveCreationOrder(t *testing.T) {
	newer := time.Unix(2, 0)
	alice := api.ApprovalUserInfo{Username: "alice"}
	orders := []api.ApprovalOrder{
		{ID: 4, Creator: alice, Status: "Rejected", CreatedAt: newer},
		{ID: 3, Creator: alice, Status: "Approved", CreatedAt: newer},
		{ID: 7, Creator: alice, Status: "Pending", CreatedAt: time.Unix(1, 0)},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("sort") != "-createdAt" {
			t.Errorf("unexpected sort in %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		var data any = orders
		if q.Has("page") {
			page, err := strconv.Atoi(q.Get("page"))
			if err != nil || page < 1 || page > 2 || q.Get("page_size") != "2" {
				http.Error(w, "unexpected page", http.StatusBadRequest)
				return
			}
			data = api.Page[api.ApprovalOrder]{Items: orders[(page-1)*2 : min(page*2, len(orders))], Page: page, PageSize: 2, Total: int64(len(orders))}
		}
		_ = json.NewEncoder(w).Encode(api.Response[any]{Data: data})
	}))
	defer server.Close()
	bin := snaptest.CraterExecutable(t)
	env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
	for _, command := range []string{
		"order ls", "order ls --all-pages", "order ls --search alice",
		"admin order ls", "admin order ls --all-pages", "admin order ls --search alice", "admin order ls --creator alice",
	} {
		t.Run(command, func(t *testing.T) {
			args := append(strings.Fields(command), "--page-size", "2", "--json", "--no-interactive")
			result, err := snaptest.Run(bin, env, args)
			var response struct {
				Data struct{ Orders []struct{ ID uint } }
			}
			if err != nil || result.ExitCode != 0 || json.Unmarshal([]byte(result.Stdout), &response) != nil {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			var got []uint
			for _, order := range response.Data.Orders {
				got = append(got, order.ID)
			}
			want := []uint{4, 3}
			if slices.Contains(args, "--all-pages") {
				want = append(want, 7)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("order IDs = %v, want %v", got, want)
			}
		})
	}
}

func TestResourceSinglePageFiltersUseBackend(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		command, path, query, key string
	}{
		{"image ls --visibility Private", api.ImagesPrefix + "/image", "imageShareStatus=Private&page=2&page_size=1&sort=-createdAt", "images"},
		{"admin image ls", api.AdminImagesPrefix + "/image", "page=2&page_size=1&sort=-createdAt", "images"},
		{"admin user ls --role User --status Active", api.AdminUsersPrefix, "page=2&page_size=1&role=2&sort=-id&status=2", "users"},
		{"order ls --status pending --type job", api.ApprovalOrderPrefix, "page=2&page_size=1&sort=-createdAt&status=Pending&type=job", "orders"},
		{"admin order ls", api.AdminApprovalPrefix, "page=2&page_size=1&sort=-createdAt", "orders"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 || r.URL.Path != tc.path || r.URL.Query().Encode() != tc.query {
					t.Errorf("unexpected request %s", r.URL)
					http.Error(w, "wrong list request", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprint(w, `{"code":0,"data":{"items":[{"id":200}],"page":2,"page_size":1,"total":201}}`)
			}))
			defer server.Close()
			env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			args := append(strings.Fields(tc.command), "--page", "2", "--page-size", "1", "--json", "--no-interactive")
			result, err := snaptest.Run(bin, env, args)
			var response struct{ Data map[string]json.RawMessage }
			if err != nil || result.ExitCode != 0 || json.Unmarshal([]byte(result.Stdout), &response) != nil {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			var rows []struct{ ID int }
			var page api.Page[any]
			if json.Unmarshal(response.Data[tc.key], &rows) != nil || len(rows) != 1 || rows[0].ID != 200 ||
				json.Unmarshal(response.Data["pagination"], &page) != nil || page.Page != 2 || page.PageSize != 1 || page.Total != 201 || calls.Load() != 1 {
				t.Fatalf("invalid single page %s, requests=%d", result.Stdout, calls.Load())
			}
		})
	}
}

func TestLocallyFilteredListsUseOneCompleteRead(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		command, path, query, field, row string
	}{
		{"image ls --arch arm64 --owner k_ --search ä% --visibility Private", api.ImagesPrefix + "/image", "imageShareStatus=Private&sort=-createdAt", "images", `{"ID":1,"imageLink":"Ä%match","userInfo":{"nickname":"K_user"},"archs":["arm64"],"imageShareStatus":"Private"}`},
		{"admin order ls --creator Alice --type job", api.AdminApprovalPrefix, "sort=-createdAt&type=job", "orders", `{"id":1,"creator":{"username":"alice"},"type":"job"}`},
		{"admin user ls --search ALIce_ --role User --status Active", api.AdminUsersPrefix, "role=2&sort=-id&status=2", "users", `{"id":1,"name":"account","role":2,"status":2,"attributes":{"nickname":"Alice_1"}}`},
	} {
		t.Run(tc.command, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 || r.URL.Path != tc.path || r.URL.Query().Encode() != tc.query {
					t.Errorf("unexpected request %s", r.URL)
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				rows := []json.RawMessage{json.RawMessage(tc.row)}
				for id := 2; id <= 201; id++ {
					rows = append(rows, json.RawMessage(fmt.Sprintf(`{"id":%d,"type":"job","imageShareStatus":"Private","userInfo":{"username":"match"}}`, id)))
				}
				var data any = rows
				if tc.field == "images" {
					data = map[string]any{"imageList": rows}
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.Response[any]{Data: data})
			}))
			defer server.Close()
			env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			result, err := snaptest.Run(bin, env, append(strings.Fields(tc.command), "--json", "--no-interactive", "--page-size", "1"))
			var response struct{ Data map[string]json.RawMessage }
			var rows []struct{ ID int }
			var page api.Page[any]
			if err != nil || result.ExitCode != 0 || json.Unmarshal([]byte(result.Stdout), &response) != nil ||
				json.Unmarshal(response.Data[tc.field], &rows) != nil || len(rows) != 1 || rows[0].ID != 1 ||
				json.Unmarshal(response.Data["pagination"], &page) != nil || page.Total != 1 || calls.Load() != 1 {
				t.Fatalf("result=%+v err=%v requests=%d", result, err, calls.Load())
			}
		})
	}
}

func TestLegacySharedUsersPreservesLargeIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/dataset/1/usersIn" || r.URL.RawQuery != "" {
			t.Errorf("unexpected shared users request %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"code":0,"data":[{"id":9007199254740992},{"id":9007199254740993}]}`)
	}))
	defer server.Close()
	env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
	result, err := snaptest.Run(snaptest.CraterExecutable(t), env, []string{"dataset", "users", "1", "--json", "--no-interactive"})
	var response struct {
		Data struct{ Users []struct{ ID uint64 } }
	}
	if err != nil || result.ExitCode != 0 || json.Unmarshal([]byte(result.Stdout), &response) != nil || len(response.Data.Users) != 2 ||
		response.Data.Users[0].ID != 9007199254740992 || response.Data.Users[1].ID != 9007199254740993 {
		t.Fatalf("lost large IDs: result=%+v err=%v", result, err)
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

func TestAdminDownloadLiteralSearchBehindPageBoundary(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	prefix := strings.Repeat("x", 128)
	for _, tc := range []struct{ input, name string }{
		{prefix + "TAIL", prefix + "tail"},
		{"ä_%", "Ä_%"},
		{"group_x", "GROUP_x"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 || r.URL.Path != api.AdminModelDLPfx+"/models/downloads" || r.URL.Query().Encode() != "category=model" {
					t.Errorf("unexpected request %s", r.URL)
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				// The matching record at the end of the complete 201-row response
				// would be missed by taking the first 200 rows before filtering.
				items := make([]api.ModelDownloadResp, 201)
				for i := range items {
					items[i] = api.ModelDownloadResp{ID: uint(201 - i), Name: "other", Status: "Ready"}
				}
				items[0].Name, items[0].Status = tc.name, "Pending"
				items[1].Name, items[2].Name, items[200].Name = tc.name, tc.name, tc.name
				items[200].UpdatedAt = time.Unix(1, 0)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.Response[[]api.ModelDownloadResp]{Data: items})
			}))
			defer server.Close()
			env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			result, err := snaptest.Run(bin, env, []string{"admin", "model-download", "ls", "--search", tc.input, "--category", "model", "--status", "Ready", "--page-size", "2", "--json", "--no-interactive"})
			var response struct {
				Data struct {
					Downloads  []api.ModelDownloadResp
					Pagination api.Page[any]
				}
			}
			if err != nil || result.ExitCode != 0 || json.Unmarshal([]byte(result.Stdout), &response) != nil || calls.Load() != 1 ||
				response.Data.Pagination.Total != 3 || len(response.Data.Downloads) != 2 || response.Data.Downloads[0].ID != 1 || response.Data.Downloads[1].ID != 200 {
				t.Fatalf("result=%+v err=%v calls=%d", result, err, calls.Load())
			}
		})
	}
}

func TestAdminDownloadReadPaths(t *testing.T) {
	bin := snaptest.CraterExecutable(t)
	for _, tc := range []struct {
		name                           string
		args                           []string
		first, size, requests          int
		sort, search, category, status string
		ids                            []uint
		total                          int
	}{
		{
			name: "single page", args: []string{"--page", "2", "--page-size", "1"},
			first: 2, size: 1, requests: 1, ids: []uint{201}, total: 201,
		},
		{
			name: "one search match among 201", args: []string{"--search", "Unique", "--page-size", "1"},
			first: 1, size: 1, requests: 1, search: "Unique", ids: []uint{1}, total: 1,
		},
		{
			name:  "second filtered page",
			args:  []string{"--search", "Match", "--category", "model", "--status", "Ready", "--page", "2", "--page-size", "1"},
			first: 2, size: 1, requests: 1, search: "Match", category: "model", status: "Ready", ids: []uint{3}, total: 3,
		},
		{
			name:  "all filtered pages",
			args:  []string{"--search", "Match", "--category", "model", "--status", "Ready", "--all-pages", "--page", "7", "--page-size", "2"},
			first: 1, size: 2, requests: 2, sort: "-id", search: "Match", category: "model", status: "Ready", ids: []uint{1, 3, 2},
		},
		{
			name: "default aggregation batch", args: []string{"--search", "Unique", "--all-pages"},
			first: 1, size: 200, requests: 1, sort: "-id", search: "Unique", ids: []uint{1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := int(calls.Add(1))
				q := r.URL.Query()
				page := tc.first + call - 1
				if call > tc.requests || r.URL.Path != "/api/v1/admin/model-download/models/downloads" ||
					q.Get("page") != strconv.Itoa(page) || q.Get("page_size") != strconv.Itoa(tc.size) ||
					q.Get("sort") != tc.sort || q.Get("include_summary") != "false" ||
					q.Get("search") != tc.search || q.Get("category") != tc.category || q.Get("status") != tc.status {
					t.Errorf("unexpected request %s", r.URL)
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				// Page two sees a new, unrelated download. The matching set stays stable.
				items := make([]api.ModelDownloadResp, 0)
				for id := 200 + call; id > 0; id-- {
					item := api.ModelDownloadResp{ID: uint(id), Name: "other", Category: "dataset", Status: "Pending"}
					switch id {
					case 1:
						item.Name, item.Category, item.Status, item.UpdatedAt = "unique match", "model", "Ready", time.Unix(1, 0)
					case 2, 3:
						item.Name, item.Category, item.Status = "match", "model", "Ready"
					case 4:
						item.Name, item.Category = "match", "model"
					case 5:
						item.Name, item.Status = "match", "Ready"
					}
					if !strings.Contains(item.Name, strings.ToLower(q.Get("search"))) ||
						(q.Has("category") && q.Get("category") != item.Category) ||
						(q.Has("status") && q.Get("status") != item.Status) {
						continue
					}
					items = append(items, item)
				}
				if tc.sort != "-id" {
					slices.SortStableFunc(items, func(a, b api.ModelDownloadResp) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
				}
				start, end := min((page-1)*tc.size, len(items)), min(page*tc.size, len(items))
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.Response[api.Page[api.ModelDownloadResp]]{
					Data: api.Page[api.ModelDownloadResp]{Items: items[start:end], Total: int64(len(items)), Page: page, PageSize: tc.size},
				})
			}))
			defer server.Close()
			env := append(snaptest.EnvMinimal(t.TempDir(), "en"), "CRATER_TEST_SANDBOX_HTTP=passthrough", "CRATER_TEST_SANDBOX_PLATFORM_URL="+server.URL)
			args := append([]string{"admin", "model-download", "ls", "--json", "--no-interactive"}, tc.args...)
			result, err := snaptest.Run(bin, env, args)
			var response struct {
				Data struct {
					Downloads  []struct{ ID uint }
					Pagination *struct {
						Page, Total int
						PageSize    int `json:"page_size"`
					}
					Summary json.RawMessage
				}
			}
			if err != nil || result.ExitCode != 0 || json.Unmarshal([]byte(result.Stdout), &response) != nil || int(calls.Load()) != tc.requests {
				t.Fatalf("result=%+v err=%v calls=%d", result, err, calls.Load())
			}
			var ids []uint
			for _, item := range response.Data.Downloads {
				ids = append(ids, item.ID)
			}
			p := response.Data.Pagination
			if !slices.Equal(ids, tc.ids) || (tc.total == 0 && p != nil) ||
				(tc.total > 0 && (p == nil || p.Total != tc.total || p.Page != tc.first || p.PageSize != tc.size)) || response.Data.Summary != nil {
				t.Fatalf("unexpected payload: %s", result.Stdout)
			}
		})
	}
}
