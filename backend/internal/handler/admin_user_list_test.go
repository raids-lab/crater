package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/utils"
)

func TestBindAdminUserPageQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/?page=3&page_size=20&search=%20alice%20", http.NoBody)

	request, err := bindAdminUserPageQuery(ctx)
	if err != nil {
		t.Fatalf("bindAdminUserPageQuery() error = %v", err)
	}
	if request.Page != 3 || request.PageSize != 20 || request.Search != "alice" || request.Sort != adminUserDefaultSort {
		t.Fatalf("unexpected request: %+v", request)
	}
}

func TestParseAdminUserFilters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/?role=1&role=3&status=2&banned=true", http.NoBody)

	roles, err := parseAdminUserIntFilters(ctx, "role")
	if err != nil || !reflect.DeepEqual(roles, []uint8{1, 3}) {
		t.Fatalf("roles = %v, error = %v", roles, err)
	}
	statuses, err := parseAdminUserIntFilters(ctx, "status")
	if err != nil || !reflect.DeepEqual(statuses, []uint8{2}) {
		t.Fatalf("statuses = %v, error = %v", statuses, err)
	}
	banned, err := parseAdminUserBannedFilters(ctx)
	if err != nil || !reflect.DeepEqual(banned, []bool{true}) {
		t.Fatalf("banned = %v, error = %v", banned, err)
	}
}

func TestAdminUserListReadsBillingSettingOnce(t *testing.T) {
	db := newDatasetPageTestDB(t, "file:admin-user-billing-reads?mode=memory&cache=shared", nil)
	requireListSuccess(t, db.AutoMigrate(&model.SystemConfig{}))
	setting := model.SystemConfig{Key: model.ConfigKeyEnableBillingFeature, Value: "true"}
	requireListSuccess(t, db.Create(&setting).Error)
	const balance = 12345
	requireListSuccess(t, db.Model(&model.User{}).Where("id = ?", 1).Update("extra_balance", balance).Error)
	reads := 0
	requireListSuccess(t, db.Callback().Query().After("gorm:query").Register("test:count_billing_setting", func(tx *gorm.DB) {
		if tx.Statement.Table == query.SystemConfig.TableName() {
			reads++
		}
	}))
	manager := UserMgr{billingService: service.NewBillingService(query.Q)}
	router := gin.New()
	manager.RegisterAdmin(router.Group("/users"))
	check := func(path string, wantRows, wantReads int, wantBalance float64) {
		t.Helper()
		reads = 0
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		requireListField(t, "HTTP status", w.Code, http.StatusOK)
		var resp resputil.Response[[]UserResp]
		requireListSuccess(t, json.Unmarshal(w.Body.Bytes(), &resp))
		requireListField(t, "rows", len(resp.Data), wantRows)
		requireListField(t, "billing setting SELECTs", reads, wantReads)
		if wantRows > 0 {
			requireListField(t, "first user balance", resp.Data[0].ExtraBalance, wantBalance)
		}
	}
	check("/users?sort=id", 2, 1, service.ToDisplayPoints(balance))
	requireListSuccess(t, db.Model(&setting).Update("value", "false").Error)
	check("/users?sort=id", 2, 1, 0)
	check("/users?search=missing-fixture-user", 0, 0, 0)
}

func TestAdminUserListRepeatedBannedFilters(t *testing.T) {
	db := newDatasetPageTestDB(t, "file:admin-user-banned-filters?mode=memory&cache=shared", nil)
	// SQLite compares timestamps as text. Use the same timezone as ban writes.
	bannedUntil := utils.GetLocalTime().Add(time.Hour)
	requireListSuccess(t, db.Model(&model.User{}).Where("id = ?", 1).Update("banned_timestamp", bannedUntil).Error)
	router := gin.New()
	(&UserMgr{}).RegisterAdmin(router.Group("/users"))
	for _, tc := range []struct {
		filter string
		ids    []uint
	}{
		{"banned=true&banned=true", []uint{1}},
		{"banned=false&banned=false", []uint{2}},
		{"banned=true&banned=false&banned=true", []uint{1, 2}},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/users?page=1&sort=id&"+tc.filter, http.NoBody))
			var result resputil.Response[resputil.Page[UserResp]]
			requireListField(t, "HTTP status", w.Code, http.StatusOK)
			requireListSuccess(t, json.Unmarshal(w.Body.Bytes(), &result))
			requireListField(t, "total", result.Data.Total, int64(len(tc.ids)))
			var ids []uint
			for _, item := range result.Data.Items {
				ids = append(ids, item.ID)
			}
			requireListSlice(t, ids, tc.ids)
		})
	}
}
