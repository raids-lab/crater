package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/util"
)

func TestBindAdminAccountPageQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/?page=2&page_size=25&search=%20lab%20", http.NoBody)

	request, err := bindAdminAccountPageQuery(ctx)
	if err != nil {
		t.Fatalf("bindAdminAccountPageQuery() error = %v", err)
	}
	if request.Page != 2 || request.PageSize != 25 || request.Search != "lab" || request.Sort != adminAccountDefaultSort {
		t.Fatalf("unexpected request: %+v", request)
	}
}

func TestAccountMemberPageSortsBeforePagingAndFilters(t *testing.T) {
	newDatasetPageTestRouter(t, nil)
	db := query.User.WithContext(t.Context()).UnderlyingDB().Session(&gorm.Session{NewDB: true})
	if err := db.AutoMigrate(&model.UserAccount{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]model.UserAccount{
		{UserID: 1, AccountID: 1, Role: model.RoleUser, AccessMode: model.AccessMode(2)},
		{UserID: 2, AccountID: 1, Role: model.RoleAdmin, AccessMode: model.AccessMode(3)},
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query string
		want  uint
		total int64
	}{
		{"/?sort=-name&page_size=1", 2, 2},
		{"/?sort=-name&page=2&page_size=1", 1, 2},
		{"/?role=2&page_size=1", 1, 1},
		{"/?accessmode=3&page_size=1", 2, 1},
		{"/?search=ALICE&page_size=1", 1, 1},
	} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodGet, tc.query, http.NoBody)
		util.SetJWTContext(ctx, util.JWTMessage{UserID: 1, RolePlatform: model.RoleAdmin})
		request, err := bindAccountMembersPageQuery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		items, total, err := (&AccountMgr{}).getUsersInAccountPage(ctx, 1, request)
		if err != nil || total != tc.total || len(items) != 1 || items[0].ID != tc.want {
			t.Fatalf("query=%s items=%+v total=%d err=%v", tc.query, items, total, err)
		}
	}
}

// A SQL driver may still inspect the statement context after an HTTP response.
// Give it the stable request context, including its cancellation and values.
func TestAdminAccountPageUsesHTTPRequestContext(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	db := compatibilityFixtureDB(t)
	(&AccountMgr{}).RegisterAdmin(router.Group("/v1/admin/accounts"))
	type marker struct{}
	reads := 0
	if err := db.Callback().Query().After("gorm:query").Register("test:page_request_context", func(result *gorm.DB) {
		if result.Statement.Table != "accounts" {
			return
		}
		reads++
		if _, pooled := result.Statement.Context.(*gin.Context); pooled {
			t.Error("database statement kept a pooled Gin context")
		}
		if result.Statement.Context.Value(marker{}) != true {
			t.Error("database statement lost request values")
		}
	}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.WithValue(t.Context(), marker{}, true), http.MethodGet, "/v1/admin/accounts?page_size=1", http.NoBody)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || reads != 2 {
		t.Fatalf("status=%d reads=%d", rec.Code, reads)
	}
}
