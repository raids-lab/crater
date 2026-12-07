package handler

import (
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
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/resputil"
)

func newApprovalOrderListTestContext(rawQuery string) *gin.Context {
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/v1/approvalorder?"+rawQuery, http.NoBody)
	return context
}

func TestBindApprovalOrderListQuery(t *testing.T) {
	request, types, statuses, err := bindApprovalOrderListQuery(
		newApprovalOrderListTestContext("page=2&page_size=20&search=++demo+&type=job&type=dataset&status=Pending&sort=name,-createdAt"),
	)
	if err != nil {
		t.Fatalf("bindApprovalOrderListQuery returned error: %v", err)
	}
	if request.Page != 2 || request.PageSize != 20 || request.Search != "demo" {
		t.Fatalf("unexpected pagination query: %#v", request)
	}
	if request.Sort != "name,-createdAt" {
		t.Fatalf("unexpected sort: %q", request.Sort)
	}
	if strings.Join(types, ",") != "job,dataset" || strings.Join(statuses, ",") != "Pending" {
		t.Fatalf("unexpected filters: types=%v statuses=%v", types, statuses)
	}
}

func TestBindApprovalOrderListQueryDefaults(t *testing.T) {
	request, types, statuses, err := bindApprovalOrderListQuery(newApprovalOrderListTestContext(""))
	if err != nil {
		t.Fatalf("bindApprovalOrderListQuery returned error: %v", err)
	}
	if request.Page != 1 || request.PageSize != 10 || request.Sort != approvalOrderDefaultSort {
		t.Fatalf("unexpected defaults: %#v", request)
	}
	if len(types) != 0 || len(statuses) != 0 {
		t.Fatalf("unexpected default filters: types=%v statuses=%v", types, statuses)
	}
}

func TestBindApprovalOrderListQueryRejectsInvalidValues(t *testing.T) {
	testCases := []string{
		"page=0",
		"page_size=201",
		"type=unknown",
		"status=unknown",
		"sort=creator",
		"sort=name,name,name,name",
		"search=" + strings.Repeat("a", approvalOrderMaxSearchRunes+1),
	}

	for _, rawQuery := range testCases {
		t.Run(rawQuery, func(t *testing.T) {
			if _, _, _, err := bindApprovalOrderListQuery(newApprovalOrderListTestContext(rawQuery)); err == nil {
				t.Fatal("expected query validation error")
			}
		})
	}
}

func TestApprovalOrderListPreservesOptionalReviewer(t *testing.T) {
	reviewerID := uint(42)
	orders := []*model.ApprovalOrder{
		{ReviewerID: nil},
		{ReviewerID: &reviewerID, Reviewer: model.User{Name: "reviewer", Nickname: "Reviewer"}},
	}

	items := convertToApprovalOrderResps(orders)
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2", len(items))
	}
	if items[0].ReviewerID != 0 || items[0].Reviewer.Username != "" {
		t.Fatalf("unexpected reviewer for unreviewed order: %#v", items[0])
	}
	if items[1].ReviewerID != reviewerID || items[1].Reviewer.Username != "reviewer" || items[1].Reviewer.Nickname != "Reviewer" {
		t.Fatalf("unexpected reviewer for reviewed order: %#v", items[1])
	}
}

func TestApprovalOrderSortBeforePagination(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	const route = "/v1/approvalorder"
	(&ApprovalOrderMgr{}).RegisterProtected(router.Group(route))
	db := compatibilityFixtureDB(t)
	created := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	statuses := []model.ApprovalOrderStatus{
		model.ApprovalOrderStatusPending, model.ApprovalOrderStatusPending,
		model.ApprovalOrderStatusPending, model.ApprovalOrderStatusApproved,
		model.ApprovalOrderStatusRejected, model.ApprovalOrderStatusCancelled, "LegacyUnknown", model.ApprovalOrderStatusQueued,
	}
	for index, status := range statuses {
		stamp := created.Add(time.Duration(index) * time.Hour)
		if index == 2 {
			stamp = created.Add(time.Hour)
		}
		if status == model.ApprovalOrderStatusRejected {
			stamp = created.Add(8 * time.Hour)
		}
		requireListSuccess(t, db.Create(&model.ApprovalOrder{
			Model: gorm.Model{ID: []uint{901, 902, 903, 904, 905, 906, 907, 908}[index], CreatedAt: stamp},
			Name:  "priority-fixture", CreatorID: 1, Status: status,
		}).Error)
	}
	requireListSuccess(t, db.Create(&model.ApprovalOrder{Name: "priority-fixture", CreatorID: 2, Status: model.ApprovalOrderStatusPending}).Error)
	for _, tc := range []struct {
		sort string
		want []uint
	}{
		{"", []uint{905, 908, 907, 906, 904, 903, 902, 901}},
		{"status,-createdAt", []uint{903, 902, 901, 908, 904, 905, 906, 907}},
		{"-status,createdAt", []uint{907, 906, 905, 904, 908, 901, 903, 902}},
	} {
		var got []uint
		for page := 1; page <= 4; page++ {
			recorder := httptest.NewRecorder()
			path := fmt.Sprintf("%s?page=%d&page_size=2&search=priority-fixture&sort=%s", route, page, tc.sort)
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, http.NoBody))
			var response resputil.Response[resputil.Page[ApprovalOrderResp]]
			requireListSuccess(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			requireListField(t, "recorder.Code", recorder.Code, http.StatusOK)
			requireListField(t, "response.Data.Total", response.Data.Total, 8)
			for _, item := range response.Data.Items {
				got = append(got, item.ID)
			}
		}
		requireListSlice(t, got, tc.want)
		t.Logf("protected order list, sort %q, pages 1–4: %v", tc.sort, got)
	}
	// An explicit chronological sort remains available to the user.
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet,
		route+"?page=1&page_size=1&search=priority-fixture&sort=-createdAt", http.NoBody))
	var response resputil.Response[resputil.Page[ApprovalOrderResp]]
	requireListSuccess(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	requireListField(t, "len(response.Data.Items)", len(response.Data.Items), 1)
	requireListField(t, "response.Data.Items[0].ID", response.Data.Items[0].ID, 905)

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, route+"?search=priority-fixture", http.NoBody))
	var legacy resputil.Response[[]ApprovalOrderResp]
	requireListSuccess(t, json.Unmarshal(recorder.Body.Bytes(), &legacy))
	var got []uint
	for _, row := range legacy.Data {
		got = append(got, row.ID)
	}
	requireListField(t, "recorder.Code", recorder.Code, http.StatusOK)
	requireListSlice(t, got, []uint{905, 908, 907, 906, 904, 903, 902, 901})
}

func TestAdminApprovalOrderDefaultSortBeforePagination(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	db := compatibilityFixtureDB(t)
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	id := uint(100)
	for index, status := range []model.ApprovalOrderStatus{
		model.ApprovalOrderStatusPending, model.ApprovalOrderStatusPending,
		model.ApprovalOrderStatusApproved, model.ApprovalOrderStatusApproved,
		model.ApprovalOrderStatusApproved, model.ApprovalOrderStatusRejected,
		model.ApprovalOrderStatusCancelled, "LegacyUnknown", model.ApprovalOrderStatusQueued,
	} {
		if err := db.Create(&model.ApprovalOrder{
			Model: gorm.Model{ID: id, CreatedAt: base.Add(time.Duration(index) * time.Hour)},
			Name:  "admin-priority", CreatorID: 1, Status: status, Type: model.ApprovalOrderTypeJob,
		}).Error; err != nil {
			t.Fatal(err)
		}
		id++
	}
	for _, tc := range []struct {
		query, want string
		total       int64
	}{
		{"page=1", "[108 107]", 9},
		{"page=2", "[106 105]", 9},
		{"page=4", "[102 101]", 9},
		{"page=1&sort=-createdAt", "[108 107]", 9},
		{"page=1&status=Queued", "[108]", 1},
		{"page=1&status=Approved&type=job", "[104 103]", 3},
	} {
		t.Run(tc.query, func(t *testing.T) {
			path := "/compat/admin-orders?page_size=2&search=admin-priority&" + tc.query
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, http.NoBody))
			var response resputil.Response[resputil.Page[ApprovalOrderResp]]
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			var ids []uint
			for _, row := range response.Data.Items {
				ids = append(ids, row.ID)
			}
			if recorder.Code != http.StatusOK || response.Data.Total != tc.total || fmt.Sprint(ids) != tc.want {
				t.Fatalf("unexpected admin approval page: %s", recorder.Body.String())
			}
		})
	}
}

func TestAdminApprovalOrderProductionSort(t *testing.T) {
	const route = "/v1/admin/approvalorder"
	const name = "admin-priority-production"
	router := newLegacyDatabaseListsRouter(t)
	(&ApprovalOrderMgr{}).RegisterAdmin(router.Group(route, middleware.AuthAdmin()))
	db := compatibilityFixtureDB(t)

	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	order := func(id uint, hour int, status model.ApprovalOrderStatus, kind model.ApprovalOrderType) model.ApprovalOrder {
		return model.ApprovalOrder{
			Model: gorm.Model{ID: id, CreatedAt: base.Add(time.Duration(hour) * time.Hour)},
			Name:  name, CreatorID: 1, Status: status, Type: kind,
		}
	}
	orders := []model.ApprovalOrder{
		order(101, 0, model.ApprovalOrderStatusPending, model.ApprovalOrderTypeJob),
		order(102, 1, model.ApprovalOrderStatusPending, model.ApprovalOrderTypeDataset),
		order(103, 1, model.ApprovalOrderStatusPending, model.ApprovalOrderTypeJob),
		order(301, 30, model.ApprovalOrderStatusRejected, model.ApprovalOrderTypeJob),
		order(302, 31, model.ApprovalOrderStatusCancelled, model.ApprovalOrderTypeJob),
		order(303, 32, "LegacyUnknown", model.ApprovalOrderTypeJob),
	}
	for id, hour := uint(201), 10; id <= 210; id, hour = id+1, hour+1 {
		kind := model.ApprovalOrderTypeDataset
		if id%2 == 0 {
			kind = model.ApprovalOrderTypeJob
		}
		orders = append(orders, order(id, hour, model.ApprovalOrderStatusApproved, kind))
	}
	requireListSuccess(t, db.Create(&orders).Error)
	var selectSQL string
	if err := db.Callback().Query().After("gorm:query").Register("test:approval_order_select", func(tx *gorm.DB) {
		if tx.Statement.Table == query.ApprovalOrder.TableName() && strings.Contains(tx.Statement.SQL.String(), "ORDER BY") {
			selectSQL = tx.Statement.SQL.String()
		}
	}); err != nil {
		t.Fatal(err)
	}

	get := func(t *testing.T, suffix string) []byte {
		t.Helper()
		selectSQL = ""
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route+suffix, http.NoBody))
		requireListField(t, "rec.Code", rec.Code, http.StatusOK)
		requireListField(t, "selectSQL != \"\"", selectSQL != "", true)
		t.Logf("GET %s%s: %s", route, suffix, selectSQL)
		return rec.Body.Bytes()
	}
	ids := func(items []ApprovalOrderResp) []uint {
		result := make([]uint, 0, len(items))
		for _, row := range items {
			result = append(result, row.ID)
		}
		return result
	}
	assertPage := func(t *testing.T, suffix string, page, size, total int, want []uint) {
		t.Helper()
		var response resputil.Response[resputil.Page[ApprovalOrderResp]]
		requireListSuccess(t, json.Unmarshal(get(t, suffix), &response))
		got := response.Data
		requireListField(t, "response.Code", response.Code, resputil.OK)
		requireListField(t, "got.Page", got.Page, page)
		requireListField(t, "got.PageSize", got.PageSize, size)
		requireListField(t, "got.Total", got.Total, int64(total))
		requireListField(t, "got.Items != nil", got.Items != nil, true)
		requireListSlice(t, ids(got.Items), want)
	}
	search := "?search=" + name
	approvedAndPending := search + "&status=Pending&status=Approved"

	t.Run("ten newer approvals can fill a chronological first page", func(t *testing.T) {
		assertPage(t, approvedAndPending+"&page=1", 1, 10, 13, []uint{210, 209, 208, 207, 206, 205, 204, 203, 202, 201})
		assertPage(t, approvedAndPending+"&page=2", 2, 10, 13, []uint{103, 102, 101})
	})
	t.Run("explicit descending creation sort", func(t *testing.T) {
		assertPage(t, approvedAndPending+"&page=1&sort=-createdAt", 1, 10, 13, []uint{210, 209, 208, 207, 206, 205, 204, 203, 202, 201})
		assertPage(t, approvedAndPending+"&page=2&sort=-createdAt", 2, 10, 13, []uint{103, 102, 101})
	})
	t.Run("mixed statuses and equal timestamps stay ordered across pages", func(t *testing.T) {
		want := []uint{303, 302, 301, 210, 209, 208, 207, 206, 205, 204, 203, 202, 201, 103, 102, 101}
		for _, size := range []int{1, 2, 10} {
			for offset := 0; offset < len(want); offset += size {
				page := offset/size + 1
				suffix := fmt.Sprintf("%s&page=%d&page_size=%d", search, page, size)
				assertPage(t, suffix, page, size, len(want), want[offset:min(offset+size, len(want))])
			}
		}
		assertPage(t, search+"&page=9&page_size=2", 9, 2, len(want), []uint{})
	})
	t.Run("page size alone, type filtering, and explicit sorts", func(t *testing.T) {
		filter := approvedAndPending + "&type=job&page_size=10"
		assertPage(t, filter, 1, 10, 7, []uint{210, 208, 206, 204, 202, 103, 101})
		assertPage(t, filter+"&sort=createdAt", 1, 10, 7, []uint{101, 103, 202, 204, 206, 208, 210})
		assertPage(t, filter+"&sort=status,-createdAt", 1, 10, 7, []uint{210, 208, 206, 204, 202, 103, 101})
	})
	t.Run("legacy array retains chronological order", func(t *testing.T) {
		var response resputil.Response[[]ApprovalOrderResp]
		requireListSuccess(t, json.Unmarshal(get(t, search), &response))
		want := []uint{303, 302, 301, 210, 209, 208, 207, 206, 205, 204, 203, 202, 201, 103, 102, 101}
		requireListField(t, "response.Code", response.Code, resputil.OK)
		requireListSlice(t, ids(response.Data), want)
	})
	t.Run("invalid sort returns parameter error", func(t *testing.T) {
		for _, sort := range []string{"creator", "--createdAt", "+name", "name DESC", "name,-name", "id;select"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route+search+"&sort="+url.QueryEscape(sort), http.NoBody))
			var response resputil.Response[json.RawMessage]
			requireListSuccess(t, json.Unmarshal(rec.Body.Bytes(), &response))
			requireListField(t, "rec.Code", rec.Code, http.StatusBadRequest)
			requireListField(t, "response.Code", response.Code, bizerr.BadRequest.ParameterError)
			requireListField(t, "SQL or error message contains expected text", strings.Contains(response.Message, "sort field"), true)
		}
	})
}

func TestApprovalOrderFilterRoutes(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	orders := &ApprovalOrderMgr{}
	orders.RegisterProtected(router.Group("/v1/approvalorder"))
	orders.RegisterAdmin(router.Group("/v1/admin/approvalorder", middleware.AuthAdmin()))
	db := compatibilityFixtureDB(t)
	stamp := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if err := db.Create(&[]model.ApprovalOrder{
		{Model: gorm.Model{ID: 101, CreatedAt: stamp}, Name: "filter-route", CreatorID: 1, Type: model.ApprovalOrderTypeJob, Status: model.ApprovalOrderStatusPending},
		{Model: gorm.Model{ID: 102, CreatedAt: stamp}, Name: "filter-route", CreatorID: 1, Type: model.ApprovalOrderTypeDataset, Status: model.ApprovalOrderStatusApproved},
		{Model: gorm.Model{ID: 103, CreatedAt: stamp}, Name: "filter-route", CreatorID: 1, Type: model.ApprovalOrderTypeJob, Status: model.ApprovalOrderStatusRejected},
		{Model: gorm.Model{ID: 104, CreatedAt: stamp}, Name: "filter-route", CreatorID: 2, Type: model.ApprovalOrderTypeDataset, Status: model.ApprovalOrderStatusPending},
		{Model: gorm.Model{ID: 105, CreatedAt: stamp}, Name: "filter-route", CreatorID: 1, Type: model.ApprovalOrderTypeJob, Status: model.ApprovalOrderStatusCancelled},
	}).Error; err != nil {
		t.Fatal(err)
	}

	for _, route := range []struct {
		path   string
		allIDs []uint
	}{
		{"/v1/approvalorder", []uint{105, 103, 102, 101}},
		{"/v1/admin/approvalorder", []uint{105, 104, 103, 102, 101}},
	} {
		t.Run(route.path, func(t *testing.T) {
			for _, tc := range []struct {
				name, filters  string
				total          int64
				want           []uint
				badFilterValue string
			}{
				{name: "omitted", total: int64(len(route.allIDs)), want: route.allIDs},
				{name: "single", filters: "&type=dataset&status=Approved", total: 1, want: []uint{102}},
				{name: "multiple", filters: "&type=job&type=dataset&status=Approved&status=Rejected", total: 2, want: []uint{103, 102}},
				{name: "repeated", filters: "&type=dataset&type=dataset&status=Approved&status=Approved", total: 1, want: []uint{102}},
				{name: "filtered_second_page", filters: "&type=job&status=Pending&status=Rejected&status=Canceled&page=2", total: 3, want: []uint{103}},
				{name: "invalid_type", filters: "&type=invalid", badFilterValue: `"invalid"`},
				{name: "mixed_status", filters: "&status=Pending&status=invalid", badFilterValue: `"invalid"`},
				{name: "mixed_type", filters: "&type=job&type=invalid", badFilterValue: `"invalid"`},
				{name: "empty_type", filters: "&type=", badFilterValue: `""`},
				{name: "empty_status", filters: "&status=Pending&status=", badFilterValue: `""`},
				{name: "case_sensitive_type", filters: "&type=Job", badFilterValue: `"Job"`},
				{name: "case_sensitive_status", filters: "&status=pending", badFilterValue: `"pending"`},
			} {
				t.Run(tc.name, func(t *testing.T) {
					size := 10
					if tc.name == "filtered_second_page" {
						size = 1
					}
					path := fmt.Sprintf("%s?search=filter-route&sort=-createdAt&page_size=%d%s", route.path, size, tc.filters)
					rec := httptest.NewRecorder()
					router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
					var response resputil.Response[resputil.Page[ApprovalOrderResp]]
					if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
						t.Fatal(err)
					}
					if tc.badFilterValue != "" {
						wantMessage := "unsupported approval order filter " + tc.badFilterValue
						if rec.Code != http.StatusBadRequest || response.Code != bizerr.BadRequest.ParameterError ||
							response.Message != wantMessage {
							t.Fatalf("got HTTP %d %s, want 400/%d with %q", rec.Code, rec.Body, bizerr.BadRequest.ParameterError, wantMessage)
						}
						return
					}
					var got []uint
					for _, item := range response.Data.Items {
						got = append(got, item.ID)
					}
					if rec.Code != http.StatusOK || response.Code != resputil.OK || response.Data.Total != tc.total || !slices.Equal(got, tc.want) {
						t.Fatalf("got HTTP %d %s, want total=%d IDs=%v", rec.Code, rec.Body, tc.total, tc.want)
					}
				})
			}
		})
	}
}
