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

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"sigs.k8s.io/controller-runtime/pkg/client"
	clientfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/indexer"
)

const emptyJSONArray = "[]"

func requireListSuccess(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireListField[T comparable](t *testing.T, field string, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %v, want %v", field, got, want)
	}
}

func requireListSlice[T comparable](t *testing.T, got, want []T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("rows: got %v, want %v", got, want)
	}
}

func TestLegacyTemplateListAndExplicitPageShareRoute(t *testing.T) {
	router, _ := newJobTemplateRoutesTestRouter(t)
	for id := uint(4); id <= 14; id++ {
		if err := query.Jobtemplate.WithContext(t.Context()).Create(&model.Jobtemplate{
			Model: gorm.Model{ID: id}, Name: fmt.Sprintf("legacy-template-%d", id), Template: emptyTemplateJSON, UserID: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	legacy := requestJobTemplateRoute(t, router, "/v1/jobtemplate/list")
	var list resputil.Response[[]JobTemplateresp]
	if err := json.Unmarshal(legacy.Body.Bytes(), &list); err != nil || len(list.Data) != 14 {
		t.Fatalf("legacy complete array was lost: %s; %v", legacy.Body.String(), err)
	}
	pageResponse := requestJobTemplateRoute(t, router, "/v1/jobtemplate/list?page=2&page_size=5")
	var page resputil.Response[resputil.Page[JobTemplateresp]]
	if err := json.Unmarshal(pageResponse.Body.Bytes(), &page); err != nil || len(page.Data.Items) != 5 || page.Data.Total != 14 {
		t.Fatalf("explicit page was lost: %s; %v", pageResponse.Body.String(), err)
	}
	if _, err := query.Jobtemplate.WithContext(t.Context()).Where(query.Jobtemplate.ID.IsNotNull()).Delete(); err != nil {
		t.Fatal(err)
	}
	empty := requestJobTemplateRoute(t, router, "/v1/jobtemplate/list")
	var result map[string]json.RawMessage
	if err := json.Unmarshal(empty.Body.Bytes(), &result); err != nil || string(result["data"]) != "null" {
		t.Fatalf("empty legacy template data must be null: %s", empty.Body.String())
	}
}

func listCompatibilityContext(t *testing.T, path string, token util.JWTMessage) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, path, http.NoBody)
	util.SetJWTContext(ctx, token)
	return ctx, recorder
}

type completeNodePodTestClient struct {
	client.Client
	failed   bool
	requests int
}

func (c *completeNodePodTestClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	c.requests++
	options := &client.ListOptions{}
	options.ApplyOptions(opts)
	if options.Limit != 0 || options.Continue != "" || options.FieldSelector.String() != "spec.nodeName=node-a" {
		return bizerr.Internal.ServiceError.New(fmt.Sprintf("unexpected complete-list options: %+v", options))
	}
	if c.failed {
		return bizerr.Internal.K8sServiceError.New("test list failure")
	}
	return c.Client.List(ctx, list, opts...)
}

func TestNodePodsRemainComplete(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		count  int
		failed bool
	}{
		{name: "more than the former first batch", count: 55},
		{name: "empty"}, {name: "read failure", failed: true},
	} {
		for _, admin := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/admin=%t", scenario.name, admin), func(t *testing.T) {
				scheme := runtime.NewScheme()
				if err := corev1.AddToScheme(scheme); err != nil {
					t.Fatal(err)
				}
				pods := &corev1.PodList{}
				for i := 0; i < scenario.count; i++ {
					pods.Items = append(pods.Items, corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("pod-%03d", i), Namespace: "test"}, Spec: corev1.PodSpec{NodeName: "node-a"}})
				}
				base := clientfake.NewClientBuilder().WithScheme(scheme).WithLists(pods).WithIndex(&corev1.Pod{}, indexer.PodNodeNameIndex, func(obj client.Object) []string { return []string{obj.(*corev1.Pod).Spec.NodeName} }).Build()
				cache := &completeNodePodTestClient{Client: base, failed: scenario.failed}
				handler := &NodeMgr{nodeClient: &crclient.NodeClient{Client: cache}}
				ctx, recorder := listCompatibilityContext(t, "/v1/nodes/node-a/pods", util.JWTMessage{})
				ctx.Params = gin.Params{{Key: "name", Value: "node-a"}}
				if admin {
					handler.AdminGetPodsForNode(ctx)
				} else {
					handler.GetPodsForNode(ctx)
				}
				if cache.requests != 1 {
					t.Fatalf("expected one complete read, got %d", cache.requests)
				}
				var response resputil.Response[[]crclient.Pod]
				if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				if scenario.failed {
					if response.Code == 0 || response.Data != nil {
						t.Fatalf("read failure returned success: %s", recorder.Body.String())
					}
					return
				}
				if response.Code != 0 || len(response.Data) != scenario.count || response.Data == nil {
					t.Fatalf("incomplete Pod array: %s", recorder.Body.String())
				}
			})
		}
	}
}

func newLegacyDatabaseListsRouter(t *testing.T) *gin.Engine {
	t.Helper()
	router := newDatasetPageTestRouter(t, []uint{1})
	db := compatibilityFixtureDB(t)
	if err := db.AutoMigrate(&model.Account{}, &model.UserAccount{}, &model.Resource{}, &model.ApprovalOrder{}, &model.UserModelDownload{}); err != nil {
		t.Fatal(err)
	}
	for id := uint(1); id <= 14; id++ {
		if id > 2 {
			if err := db.Create(&model.User{Model: gorm.Model{ID: id}, Name: fmt.Sprintf("user-%02d", id), Space: fmt.Sprintf("/tmp/compat-user-%d", id), Role: model.RoleUser, Status: model.StatusActive}).Error; err != nil {
				t.Fatal(err)
			}
		}
		for _, row := range []any{
			&model.Account{Model: gorm.Model{ID: id}, Name: fmt.Sprintf("account-%d", id), Nickname: "compat", Space: fmt.Sprintf("/tmp/compat-account-%d", id)},
			&model.UserAccount{UserID: id, AccountID: 1, Role: model.RoleUser, AccessMode: model.AccessMode(2)},
			&model.Resource{Model: gorm.Model{ID: id}, ResourceName: fmt.Sprintf("resource-%d", id), ResourceType: "cpu", Format: "count"},
			&model.ApprovalOrder{Model: gorm.Model{ID: id}, Name: fmt.Sprintf("order-%d", id), CreatorID: 1},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Create(&model.Dataset{Model: gorm.Model{ID: id + 10}, Name: fmt.Sprintf("dataset-%d", id), Type: model.DataTypeDataset, UserID: 1}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.UserDataset{UserID: 1, DatasetID: id + 10}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.ApprovalOrder{Name: "foreign-order", CreatorID: 2}).Error; err != nil {
		t.Fatal(err)
	}
	account := &AccountMgr{}
	router.GET("/compat/accounts", account.AdminListAccounts)
	router.GET("/compat/users", (&UserMgr{}).AdminListUsers)
	router.GET("/compat/members/:aid", account.UserListAccountMembers)
	router.GET("/compat/admin-members/:aid", account.AdminListAccountMembers)
	router.GET("/compat/resources", (&ResourceMgr{}).ListResource)
	router.GET("/compat/orders", (&ApprovalOrderMgr{}).GetMyApprovalOrders)
	router.GET("/compat/admin-orders", (&ApprovalOrderMgr{}).ListAllApprovalOrders)
	return router
}

func TestLegacyDatabaseListsSharePermissionScopedPages(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	for _, tc := range []struct {
		path  string
		total int
	}{
		{"/compat/accounts", 14}, {"/compat/users", 14},
		{"/compat/members/1", 14}, {"/compat/admin-members/1", 14},
		{"/compat/orders", 14},
		{"/compat/admin-orders", 15},
		{"/v1/dataset/mydataset", 15}, {"/v1/admin/dataset/alldataset", 21},
	} {
		t.Run(tc.path, func(t *testing.T) {
			assertLegacyAndExplicitListPage(t, router, tc.path, tc.total)
		})
	}
}

func TestResourcesRetainCompleteArrayAndOriginalFilter(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	for _, scenario := range []struct {
		query string
		count int
	}{
		{"", 14},
		{"?withVendorDomain=true", 0},
	} {
		t.Run(scenario.query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/compat/resources"+scenario.query, http.NoBody))
			var response resputil.Response[[]ResourceResp]
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != http.StatusOK || response.Code != 0 || response.Data == nil || len(response.Data) != scenario.count {
				t.Fatalf("complete resource array changed: %s", recorder.Body.String())
			}
		})
	}
}

func TestLegacyDatabaseListsRespectScopes(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	for _, suffix := range []string{"", "?page=1&page_size=3"} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/compat/members/2"+suffix, http.NoBody))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("account membership denial changed: HTTP %d; %s", recorder.Code, recorder.Body.String())
		}
	}
	// This user has no visible datasets; neither mode may expose user 1's rows.
	for _, suffix := range []string{"", "?page=1&page_size=3"} {
		ctx, recorder := listCompatibilityContext(t, "/v1/dataset/mydataset"+suffix, util.JWTMessage{UserID: 14, AccountID: 14, RolePlatform: model.RoleUser})
		(&DatasetMgr{}).GetDatasets(ctx)
		if recorder.Code != http.StatusOK {
			t.Fatalf("empty dataset read failed: %s", recorder.Body.String())
		}
		var response resputil.Response[json.RawMessage]
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if suffix == "" && string(response.Data) != emptyJSONArray {
			t.Fatalf("empty legacy array changed: %s", response.Data)
		}
		if suffix != "" {
			var page resputil.Page[json.RawMessage]
			if err := json.Unmarshal(response.Data, &page); err != nil || page.Total != 0 || len(page.Items) != 0 || page.Items == nil {
				t.Fatalf("empty page leaked inaccessible datasets: %s; %v", response.Data, err)
			}
		}
	}
}

func TestLegacyDownloadsPreserveArrayAndHistoricalPage(t *testing.T) {
	router := newDatasetPageTestRouter(t, nil)
	if err := compatibilityFixtureDB(t).AutoMigrate(&model.UserModelDownload{}); err != nil {
		t.Fatal(err)
	}
	for id := uint(3); id <= 27; id++ {
		if err := query.ModelDownload.WithContext(t.Context()).Create(&model.ModelDownload{
			Model: gorm.Model{ID: id}, Name: fmt.Sprintf("download-%d", id), CreatorID: 1,
			Category: model.DownloadCategoryModel, Source: model.ModelSourceHuggingFace, Status: model.ModelDownloadStatusReady,
		}); err != nil {
			t.Fatal(err)
		}
	}
	router.GET("/compat/downloads", (&ModelDownloadMgr{}).ListDownloads)
	for _, tc := range []struct {
		query string
		array bool
		size  int
		meta  bool
	}{
		{"", true, 27, false},
		{"?page=0", true, 27, false},
		{"?page=-1", true, 27, false},
		{"?pageSize=5", true, 27, false},
		{"?page=0&status=Failed&search=missing", true, 27, false},
		{"?page=2&pageSize=5", false, 5, false},
		{"?page=2&page_size=5", false, 5, true},
		{"?page=1&pageSize=500", false, 27, false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/compat/downloads"+tc.query, http.NoBody))
			var response resputil.Response[json.RawMessage]
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || recorder.Code != http.StatusOK {
				t.Fatalf("download compatibility read failed: %s; %v", recorder.Body.String(), err)
			}
			var items []ModelDownloadResp
			if tc.array {
				if err := json.Unmarshal(response.Data, &items); err != nil {
					t.Fatal(err)
				}
			} else {
				items = assertDownloadCompatibilityPage(t, response.Data, tc.meta)
			}
			if len(items) != tc.size {
				t.Fatalf("download list truncated: got %d, want %d", len(items), tc.size)
			}
			for _, item := range items {
				if !item.CanViewLogs || item.UserInfo.Username != "alice" {
					t.Fatalf("download creator permissions changed: %+v", item)
				}
			}
		})
	}
}

func TestAdminUserPaginationPreservesContainerPermission(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	if err := compatibilityFixtureDB(t).Model(&model.User{}).
		Where("id = ?", 1).Update("container_sys_admin_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"?search=alice", "?page=1&page_size=5&search=alice"} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/compat/users"+suffix, http.NoBody))
		if recorder.Code != http.StatusOK {
			t.Fatalf("list users failed: %s", recorder.Body.String())
		}
		var response resputil.Response[json.RawMessage]
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		var items []UserResp
		if strings.Contains(suffix, "page_size") {
			var page resputil.Page[UserResp]
			if err := json.Unmarshal(response.Data, &page); err != nil {
				t.Fatal(err)
			}
			items = page.Items
		} else if err := json.Unmarshal(response.Data, &items); err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 || !items[0].ContainerSysAdminEnabled {
			t.Fatalf("container permission was lost in user list: %s", response.Data)
		}
	}
}

func compatibilityFixtureDB(t *testing.T) *gorm.DB {
	t.Helper()
	connection, err := query.User.WithContext(t.Context()).UnderlyingDB().DB()
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.New(sqlite.Config{Conn: connection}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	query.SetDefault(db)
	return db
}

func assertLegacyAndExplicitListPage(t *testing.T, router *gin.Engine, path string, total int) {
	t.Helper()
	legacy := httptest.NewRecorder()
	legacyRequest := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	legacyRequest.Header.Set("X-Crater-API-Version", "5")
	router.ServeHTTP(legacy, legacyRequest)
	var response resputil.Response[[]json.RawMessage]
	if err := json.Unmarshal(legacy.Body.Bytes(), &response); err != nil || legacy.Code != http.StatusOK || len(response.Data) != total {
		t.Fatalf("legacy list incomplete: %s; %v; want %d", legacy.Body.String(), err, total)
	}
	page := httptest.NewRecorder()
	pageRequest := httptest.NewRequest(http.MethodGet, path+"?page=2&page_size=3", http.NoBody)
	pageRequest.Header.Set("X-Crater-API-Version", "4")
	router.ServeHTTP(page, pageRequest)
	var paged resputil.Response[resputil.Page[json.RawMessage]]
	if err := json.Unmarshal(page.Body.Bytes(), &paged); err != nil || page.Code != http.StatusOK || paged.Data.Total != int64(total) || len(paged.Data.Items) != 3 || paged.Data.Page != 2 || paged.Data.PageSize != 3 {
		t.Fatalf("explicit page changed: %s; %v", page.Body.String(), err)
	}
}

func assertDownloadCompatibilityPage(t *testing.T, data json.RawMessage, metadata bool) []ModelDownloadResp {
	t.Helper()
	var page struct {
		Items   []ModelDownloadResp `json:"items"`
		Total   int64               `json:"total"`
		Summary map[string]int64    `json:"summary"`
	}
	if err := json.Unmarshal(data, &page); err != nil || page.Total != 27 || page.Summary[string(model.ModelDownloadStatusReady)] != 27 {
		t.Fatalf("historical totals or summary changed: %s; %v", data, err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if (fields["page"] != nil) != metadata || (fields["page_size"] != nil) != metadata {
		t.Fatalf("page metadata changed historical response: %s", data)
	}
	return page.Items
}

func TestDownloadSummaryOnlyQueriesWhenRequested(t *testing.T) {
	router := newDatasetPageTestRouter(t, nil)
	db := compatibilityFixtureDB(t)
	requireListSuccess(t, db.AutoMigrate(&model.UserModelDownload{}))
	downloads := []model.ModelDownload{
		{Model: gorm.Model{ID: 3}, Name: "tiny-a", Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady, CreatorID: 1},
		{Model: gorm.Model{ID: 4}, Name: "tiny-b", Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady, CreatorID: 2},
		{Model: gorm.Model{ID: 5}, Name: "tiny-failed", Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusFailed, CreatorID: 1},
		{Model: gorm.Model{ID: 6}, Name: "tiny-data", Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusFailed, CreatorID: 2},
		{Model: gorm.Model{ID: 7, DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true}}, Name: "tiny-deleted", Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady, CreatorID: 1},
		{Model: gorm.Model{ID: 8}, Name: "different", Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusPaused, CreatorID: 1},
	}
	requireListSuccess(t, db.Create(&downloads).Error)
	type sqlCounts struct {
		selects int
		grouped int
	}
	var counts sqlCounts
	recordSQL := func(result *gorm.DB) {
		sql := strings.ToLower(result.Statement.SQL.String())
		if strings.HasPrefix(sql, "select ") {
			counts.selects++
		}
		if strings.Contains(sql, "model_downloads") && strings.Contains(sql, "group by") {
			counts.grouped++
		}
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:download_select", recordSQL); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:download_summary", recordSQL); err != nil {
		t.Fatal(err)
	}
	const userPath = "/v1/model-download/models/downloads"
	const adminPath = "/v1/admin/model-download/models/downloads"
	const filters = "&category=model&status=Ready&search=tiny&sort=name"
	const modelSummary = `{"Failed":1,"Paused":1,"Ready":3}`
	mgr := &ModelDownloadMgr{}
	mgr.RegisterProtected(router.Group("/v1/model-download"))
	mgr.RegisterAdmin(router.Group("/v1/admin/model-download"))
	read := func(t *testing.T, path, version string) (json.RawMessage, sqlCounts) {
		t.Helper()
		counts = sqlCounts{}
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		if version != "" {
			request.Header.Set("X-Crater-API-Version", version)
		}
		router.ServeHTTP(recorder, request)
		var response resputil.Response[json.RawMessage]
		requireListSuccess(t, json.Unmarshal(recorder.Body.Bytes(), &response))
		requireListField(t, "recorder.Code", recorder.Code, http.StatusOK)
		t.Logf("GET %s: SELECTs=%d, grouped status SELECTs=%d", path, counts.selects, counts.grouped)
		return response.Data, counts
	}
	t.Run("web_polling_cycle", func(t *testing.T) {
		page, listSQL := read(t, userPath+"?page=1&page_size=1&include_summary=false"+filters, "4")
		summary, summarySQL := read(t, userPath+"/summary?category=model", "")
		requireListField(t, "string(summary)", string(summary), modelSummary)
		requireListField(t, "summarySQL", summarySQL, sqlCounts{1, 1})
		requireListField(t, "listSQL", listSQL, sqlCounts{4, 0})
		var fields map[string]json.RawMessage
		requireListSuccess(t, json.Unmarshal(page, &fields))
		requireListField(t, "fields[\"summary\"] == nil", fields["summary"] == nil, true)
		t.Logf("list and summary poll used %d SELECTs, of which %d grouped", listSQL.selects+summarySQL.selects, listSQL.grouped+summarySQL.grouped)
	})
	for _, tc := range []struct {
		name       string
		path       string
		version    string
		fieldsPage string
		summary    string
		id         uint
		grouped    int
		admin      bool
	}{
		{"canonical_first_without_summary", userPath + "?page=1&page_size=1&include_summary=false" + filters, "10", "1", "", 3, 0, false},
		{"canonical_second_without_summary", userPath + "?page=2&page_size=1&include_summary=false" + filters, "99", "2", "", 4, 0, false},
		{"canonical_with_default_summary", userPath + "?page=2&page_size=1" + filters, "4", "2", modelSummary, 4, 1, false},
		{"canonical_explicit_summary", userPath + "?page=2&page_size=1&include_summary=true" + filters, "", "2", modelSummary, 4, 1, false},
		{"admin_page_without_summary", adminPath + "?page=2&page_size=1&include_summary=false" + filters, "", "2", "", 4, 0, true},
		{"legacy_keeps_summary", userPath + "?page=2&pageSize=1&include_summary=false" + filters, "10", "", modelSummary, 4, 1, false},
		{"legacy_ignores_unknown_value", userPath + "?page=2&pageSize=1&include_summary=invalid" + filters, "", "", modelSummary, 4, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, queries := read(t, tc.path, tc.version)
			requireListField(t, "queries", queries, sqlCounts{4 + tc.grouped, tc.grouped})
			var fields map[string]json.RawMessage
			requireListSuccess(t, json.Unmarshal(data, &fields))
			wantSize := ""
			if tc.fieldsPage != "" {
				wantSize = "1"
			}
			requireListField(t, "string(fields[\"summary\"])", string(fields["summary"]), tc.summary)
			requireListField(t, "string(fields[\"total\"])", string(fields["total"]), "2")
			requireListField(t, "string(fields[\"page\"])", string(fields["page"]), tc.fieldsPage)
			requireListField(t, "string(fields[\"page_size\"])", string(fields["page_size"]), wantSize)
			wantCanViewLogs := tc.admin || tc.id == 3
			var items []ModelDownloadResp
			requireListSuccess(t, json.Unmarshal(fields["items"], &items))
			requireListField(t, "len(items)", len(items), 1)
			requireListField(t, "items[0].ID", items[0].ID, tc.id)
			requireListField(t, "items[0].CanViewLogs", items[0].CanViewLogs, wantCanViewLogs)
		})
	}
	t.Run("legacy_array_ignores_summary_option", func(t *testing.T) {
		data, queries := read(t, userPath+"?include_summary=invalid", "10")
		var items []ModelDownloadResp
		requireListSuccess(t, json.Unmarshal(data, &items))
		requireListField(t, "len(items)", len(items), 7)
		requireListField(t, "queries.grouped", queries.grouped, 0)
	})
	t.Run("dedicated_category_and_global_totals", func(t *testing.T) {
		for _, tc := range []struct{ suffix, summary string }{
			{"?category=dataset", `{"Failed":1,"Ready":1}`}, {"", `{"Failed":2,"Paused":1,"Ready":4}`},
		} {
			data, queries := read(t, userPath+"/summary"+tc.suffix, "")
			requireListField(t, "string(data)", string(data), tc.summary)
			requireListField(t, "queries", queries, sqlCounts{1, 1})
		}
	})
	t.Run("computed_empty_summary_remains_an_object", func(t *testing.T) {
		requireListSuccess(t, db.Where("category = ?", model.DownloadCategoryDataset).Delete(&model.ModelDownload{}).Error)
		data, queries := read(t, userPath+"?page=1&pageSize=1&category=dataset", "")
		var fields map[string]json.RawMessage
		requireListSuccess(t, json.Unmarshal(data, &fields))
		requireListField(t, "summary", string(fields["summary"]), "{}")
		requireListField(t, "items", string(fields["items"]), emptyJSONArray)
		requireListField(t, "total", string(fields["total"]), "0")
		requireListField(t, "grouped SELECTs", queries.grouped, 1)
	})
}

func TestLegacyDatabaseListArraysDoNotCount(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	db := compatibilityFixtureDB(t)
	account := &AccountMgr{}
	account.RegisterProtected(router.Group("/v1/accounts"))
	account.RegisterAdmin(router.Group("/v1/admin/accounts"))
	(&UserMgr{}).RegisterAdmin(router.Group("/v1/admin/users"))
	orders := &ApprovalOrderMgr{}
	orders.RegisterProtected(router.Group("/v1/approvalorder"))
	orders.RegisterAdmin(router.Group("/v1/admin/approvalorder"))
	(&JobTemplateMgr{}).RegisterProtected(router.Group("/v1/jobtemplate"))
	downloads := &ModelDownloadMgr{}
	downloads.RegisterProtected(router.Group("/v1/model-download"))
	downloads.RegisterAdmin(router.Group("/v1/admin/model-download"))

	requireListSuccess(t, db.AutoMigrate(&model.Jobtemplate{}))
	first := time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC)
	for id := uint(1); id <= 5; id++ {
		owner := uint(1)
		if id == 5 {
			owner = 2
		}
		requireListSuccess(t, db.Create(&model.Jobtemplate{Model: gorm.Model{ID: id, CreatedAt: first.Add(time.Duration(id) * time.Hour)}, Name: fmt.Sprintf("count-template-%d", id), Template: emptyTemplateJSON, UserID: owner}).Error)
	}
	for id := uint(3); id <= 6; id++ {
		requireListSuccess(t, db.Create(&model.ModelDownload{Model: gorm.Model{ID: id, CreatedAt: first.Add(time.Duration(id) * time.Hour)}, Name: fmt.Sprintf("count-download-%d", id), CreatorID: 1, Source: model.ModelSourceHuggingFace, Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady}).Error)
	}
	// Dataset ID 1 is visible but was created before the newer fixture rows.
	// Giving it the newest updatedAt distinguishes legacy ordering from -createdAt.
	requireListSuccess(t, db.Model(&model.Dataset{}).Where("id = ?", 1).Update("updated_at", first).Error)

	var countSQL []string
	recordCount := func(result *gorm.DB) {
		sql := result.Statement.SQL.String()
		selectSQL := strings.ToLower(strings.TrimSpace(sql))
		if strings.HasPrefix(selectSQL, "select ") && strings.Contains(selectSQL, "count(") {
			countSQL = append(countSQL, sql)
		}
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:legacy_list_count", recordCount); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:legacy_list_count", recordCount); err != nil {
		t.Fatal(err)
	}
	read := func(t *testing.T, url string, wantCounts int) []byte {
		t.Helper()
		countSQL = nil
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, url, http.NoBody))
		t.Logf("GET %s: HTTP %d, COUNT=%d, SQL=%v", url, recorder.Code, len(countSQL), countSQL)
		requireListField(t, "len(countSQL)", len(countSQL), wantCounts)
		requireListField(t, "recorder.Code", recorder.Code, http.StatusOK)
		return recorder.Body.Bytes()
	}
	type row struct{ ID uint }
	for _, tc := range []struct {
		name, path, legacyParams, pageParams string
		total                                int64
		firstID, excludedID                  uint
	}{
		{"admin_accounts", "/v1/admin/accounts", "sort=-id", "sort=-id", 14, 14, 0},
		{"admin_users", "/v1/admin/users", "sort=-id", "sort=-id", 14, 14, 0},
		{"user_account_members", "/v1/accounts/1/users", "sort=-name&role=2&accessmode=2", "sort=-name&role=2&accessmode=2", 14, 14, 0},
		{"admin_account_members", "/v1/admin/accounts/userIn/1", "sort=-name&role=2&accessmode=2", "sort=-name&role=2&accessmode=2", 14, 14, 0},
		{"user_approval_orders", "/v1/approvalorder", "sort=-name", "sort=-name", 14, 9, 15},
		{"admin_approval_orders", "/v1/admin/approvalorder", "sort=-name", "sort=-name", 15, 9, 0},
		{"user_datasets", "/v1/dataset/mydataset", "", "sort=-updatedAt", 15, 1, 2},
		{"admin_datasets", "/v1/admin/dataset/alldataset", "sort=-updatedAt", "sort=-updatedAt", 21, 1, 0},
		{"job_templates", "/v1/jobtemplate/list", "owner=mine&sort=-createdAt", "owner=mine&sort=-createdAt", 4, 4, 5},
		{"user_downloads", "/v1/model-download/models/downloads", "", "sort=-createdAt&include_summary=false", 6, 6, 0},
		{"admin_downloads", "/v1/admin/model-download/models/downloads", "", "sort=-createdAt&include_summary=false", 6, 6, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			legacyURL := tc.path
			if tc.legacyParams != "" {
				legacyURL += "?" + tc.legacyParams
			}
			var legacy resputil.Response[[]row]
			body := read(t, legacyURL, 0)
			requireListSuccess(t, json.Unmarshal(body, &legacy))
			requireListField(t, "int64(len(legacy.Data))", int64(len(legacy.Data)), tc.total)
			requireListField(t, "legacy.Data[0].ID", legacy.Data[0].ID, tc.firstID)
			requireListField(t, "excluded ID is present", slices.Contains(legacy.Data, row{ID: tc.excludedID}), false)

			var page resputil.Response[resputil.Page[row]]
			body = read(t, tc.path+"?page=2&page_size=2&"+tc.pageParams, 1)
			requireListSuccess(t, json.Unmarshal(body, &page))
			requireListField(t, "page.Data.Total", page.Data.Total, tc.total)
			requireListField(t, "page.Data.Page", page.Data.Page, 2)
			requireListField(t, "page.Data.PageSize", page.Data.PageSize, 2)
			requireListSlice(t, page.Data.Items, legacy.Data[2:4])
		})
	}
	t.Run("historical_download_page_still_counts", func(t *testing.T) {
		body := read(t, "/v1/model-download/models/downloads?page=2&pageSize=2&category=model", 2)
		var page resputil.Response[ModelDownloadListResp]
		requireListSuccess(t, json.Unmarshal(body, &page))
		requireListField(t, "page.Data.Total", page.Data.Total, 5)
		requireListField(t, "len(page.Data.Items)", len(page.Data.Items), 2)
		requireListField(t, "page.Data.Page", page.Data.Page, 0)
		requireListField(t, "page.Data.PageSize", page.Data.PageSize, 0)
		requireListField(t, "page.Data.Summary != nil", page.Data.Summary != nil, true)
	})
}

func TestAdminListProductionSort(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	asRole := func(c *gin.Context) {
		if c.GetHeader("X-Test-Role") == model.RoleUser.String() {
			token := util.GetToken(c)
			token.RolePlatform = model.RoleUser
			util.SetJWTContext(c, token)
		}
		c.Next()
	}
	(&AccountMgr{}).RegisterAdmin(router.Group("/v1/admin/accounts", asRole, middleware.AuthAdmin()))
	(&UserMgr{}).RegisterAdmin(router.Group("/v1/admin/users", asRole, middleware.AuthAdmin()))
	db := compatibilityFixtureDB(t)

	stamp := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	id := uint(101)
	for _, testRow := range []struct {
		name, nickname string
		created        time.Time
		role           model.Role
	}{
		{"sort-fixture-z", "Beta", stamp, model.RoleUser},
		{"sort-fixture-c", "Alpha", stamp, model.RoleUser},
		{"sort-fixture-a", "Alpha", stamp, model.RoleUser},
		{"sort-fixture-b", "Alpha", stamp.Add(time.Hour), model.RoleUser},
		{"sort-fixture-filtered", "Alpha", stamp.Add(-time.Hour), model.RoleAdmin},
	} {
		row := gorm.Model{ID: id, CreatedAt: testRow.created}
		id++
		account := model.Account{Model: row, Name: testRow.name, Nickname: testRow.nickname, Space: testRow.name}
		user := model.User{Model: row, Name: testRow.name, Nickname: testRow.nickname, Space: testRow.name,
			Role: testRow.role, Status: model.StatusActive}
		requireListSuccess(t, db.Create(&account).Error)
		requireListSuccess(t, db.Create(&user).Error)
		if testRow.role == model.RoleAdmin {
			requireListSuccess(t, db.Delete(&account).Error)
		}
	}

	var reads []string
	if err := db.Callback().Query().After("gorm:query").Register("test:admin_sort_selects", func(result *gorm.DB) {
		reads = append(reads, result.Statement.SQL.String())
	}); err != nil {
		t.Fatal(err)
	}
	type row struct{ ID uint }
	t.Run("legacy defaults with no query parameters", func(t *testing.T) {
		for _, tc := range []struct {
			path string
			want []row
		}{
			{"/v1/admin/accounts", []row{{101}, {102}, {103}, {104}}},
			{"/v1/admin/users", []row{{105}, {104}, {103}, {102}, {101}}},
		} {
			t.Run(tc.path, func(t *testing.T) {
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, http.NoBody))
				var result resputil.Response[[]row]
				requireListField(t, "HTTP status", rec.Code, http.StatusOK)
				requireListSuccess(t, json.Unmarshal(rec.Body.Bytes(), &result))
				var fixtures []row
				for _, item := range result.Data {
					if item.ID >= 101 {
						fixtures = append(fixtures, item)
					}
				}
				requireListSlice(t, fixtures, tc.want)
			})
		}
	})
	for _, tc := range []struct {
		path, filters, explicitSort string
		defaultIDs, explicitIDs     []row
	}{
		{"/v1/admin/accounts", "", "nickname,createdAt", []row{{103}, {104}, {102}, {101}}, []row{{103}, {102}, {104}, {101}}},
		{"/v1/admin/users", "&role=2&status=2", "createdAt,name", []row{{104}, {103}, {102}, {101}}, []row{{103}, {102}, {101}, {104}}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			request := func(query, role string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, tc.path+"?search=SORT-FIXTURE"+tc.filters+query, http.NoBody)
				if role != "" {
					req.Header.Set("X-Test-Role", role)
				}
				reads = nil
				router.ServeHTTP(rec, req)
				return rec
			}
			for _, sort := range []struct {
				query string
				want  []row
			}{{"", tc.defaultIDs}, {"&sort=" + tc.explicitSort, tc.explicitIDs}, {"&sort=-id", []row{{104}, {103}, {102}, {101}}}} {
				rec := request(sort.query, "")
				var legacy resputil.Response[[]row]
				requireListSuccess(t, json.Unmarshal(rec.Body.Bytes(), &legacy))
				requireListField(t, "rec.Code", rec.Code, http.StatusOK)
				requireListSlice(t, legacy.Data, sort.want)
				requireListField(t, "len(reads)", len(reads), 1)
				requireListField(t, "SQL or error message contains expected text", strings.Contains(strings.ToUpper(reads[0]), "ORDER BY"), true)
				t.Logf("legacy%s: %s; IDs: %v", sort.query, reads[0], legacy.Data)
				for page := 1; page <= 2; page++ {
					rec := request(fmt.Sprintf("%s&page_size=2&page=%d", sort.query, page), "")
					var result resputil.Response[resputil.Page[row]]
					requireListSuccess(t, json.Unmarshal(rec.Body.Bytes(), &result))
					requireListField(t, "rec.Code", rec.Code, http.StatusOK)
					requireListField(t, "result.Data.Page", result.Data.Page, page)
					requireListField(t, "result.Data.PageSize", result.Data.PageSize, 2)
					requireListField(t, "result.Data.Total", result.Data.Total, 4)
					requireListSlice(t, result.Data.Items, sort.want[(page-1)*2:page*2])
					requireListField(t, "len(reads)", len(reads), 2)
					requireListField(t, "SQL or error message contains expected text", strings.Contains(strings.ToUpper(strings.Join(reads, " ")), "COUNT("), true)
				}
			}
			for _, input := range []string{"quota", "--name", "+name", "name ASC", "name;select", "name,-name"} {
				rec := request("&sort="+url.QueryEscape(input), "")
				var result resputil.Response[json.RawMessage]
				requireListSuccess(t, json.Unmarshal(rec.Body.Bytes(), &result))
				requireListField(t, "rec.Code", rec.Code, http.StatusBadRequest)
				requireListField(t, "result.Code", result.Code, bizerr.BadRequest.ParameterError)
				requireListField(t, "SQL or error message contains expected text", strings.Contains(result.Message, "sort field"), true)
				requireListField(t, "len(reads)", len(reads), 0)
			}
			rec := request("&sort=name", model.RoleUser.String())
			requireListField(t, "rec.Code", rec.Code, http.StatusForbidden)
			requireListField(t, "len(reads)", len(reads), 0)
		})
	}
}

func TestAdminDownloadIDTraversalSurvivesProgressUpdate(t *testing.T) {
	router := newDatasetPageTestRouter(t, nil)
	db := compatibilityFixtureDB(t)
	requireListSuccess(t, db.AutoMigrate(&model.UserModelDownload{}))
	const rowCount = 201
	const firstID = 1000
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	downloads := make([]model.ModelDownload, rowCount)
	id := uint(firstID)
	for i := range downloads {
		downloads[i] = model.ModelDownload{
			Model: gorm.Model{ID: id, UpdatedAt: start.Add(time.Duration(i) * time.Minute)},
			Name:  fmt.Sprintf("progress-fixture-%d", i), CreatorID: 1,
			Category: model.DownloadCategoryModel, Source: model.ModelSourceHuggingFace,
			Status: model.ModelDownloadStatusDownloading,
		}
		id++
	}
	requireListSuccess(t, db.CreateInBatches(downloads, 100).Error)
	(&ModelDownloadMgr{}).RegisterAdmin(router.Group("/v1/admin/model-download"))
	const route = "/v1/admin/model-download/models/downloads?search=progress-fixture"
	readPage := func(page, size int, sort string) resputil.Page[ModelDownloadResp] {
		t.Helper()
		path := fmt.Sprintf("%s&page=%d&page_size=%d&sort=%s", route, page, size, sort)
		result := httptest.NewRecorder()
		router.ServeHTTP(result, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		var envelope resputil.Response[resputil.Page[ModelDownloadResp]]
		requireListSuccess(t, json.Unmarshal(result.Body.Bytes(), &envelope))
		requireListField(t, "result.Code", result.Code, http.StatusOK)
		requireListField(t, "envelope.Data.Total", envelope.Data.Total, rowCount)
		requireListField(t, "envelope.Data.Page", envelope.Data.Page, page)
		requireListField(t, "envelope.Data.PageSize", envelope.Data.PageSize, size)
		return envelope.Data
	}

	seen := make([]uint, 0, rowCount)
	for page := 1; page <= 2; page++ {
		if page == 2 {
			requireListSuccess(t, db.Model(&model.ModelDownload{}).Where("id = ?", firstID).
				Updates(map[string]any{"updated_at": start.Add(24 * time.Hour), "downloaded_bytes": 1024}).Error)
		}
		for _, item := range readPage(page, 200, "-id").Items {
			seen = append(seen, item.ID)
		}
	}
	requireListField(t, "len(seen)", len(seen), rowCount)
	wantID := uint(firstID + rowCount - 1)
	for _, got := range seen {
		requireListField(t, "got", got, wantID)
		wantID--
	}
	page := readPage(1, 1, "-updatedAt")
	requireListField(t, "len(page.Items)", len(page.Items), 1)
	requireListField(t, "page.Items[0].ID", page.Items[0].ID, firstID)
}

func TestCanonicalDownloadPageSortsUnsetTimesLikeCLI(t *testing.T) {
	router := newDatasetPageTestRouter(t, nil)
	db := compatibilityFixtureDB(t)
	requireListSuccess(t, db.AutoMigrate(&model.UserModelDownload{}))
	now := time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range []uint{901, 902, 903, 904} {
		requireListSuccess(t, db.Create(&model.ModelDownload{
			Model: gorm.Model{ID: id, UpdatedAt: now},
			Name:  fmt.Sprintf("nullable-clock-%d", id), CreatorID: 1,
			Category: model.DownloadCategoryModel, Source: model.ModelSourceHuggingFace, Status: model.ModelDownloadStatusReady,
		}).Error)
	}
	requireListSuccess(t, db.Model(&model.ModelDownload{}).Where("id = ?", 902).UpdateColumn("updated_at", nil).Error)
	requireListSuccess(t, db.Model(&model.ModelDownload{}).Where("id = ?", 904).UpdateColumn("updated_at", time.Time{}).Error)
	(&ModelDownloadMgr{}).RegisterAdmin(router.Group("/v1/admin/model-download"))
	var ids []uint
	for page := 1; page <= 2; page++ {
		path := fmt.Sprintf("/v1/admin/model-download/models/downloads?page=%d&page_size=2&search=nullable-clock&include_summary=false", page)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		requireListField(t, "HTTP status", rec.Code, http.StatusOK)
		var result resputil.Response[resputil.Page[ModelDownloadResp]]
		requireListSuccess(t, json.Unmarshal(rec.Body.Bytes(), &result))
		requireListField(t, "total", result.Data.Total, 4)
		for _, row := range result.Data.Items {
			ids = append(ids, row.ID)
		}
	}
	requireListSlice(t, ids, []uint{903, 901, 904, 902})
}
