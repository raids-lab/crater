package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

func TestApprovalOrdersByNameRespectResourceAccess(t *testing.T) {
	const (
		name           = "shared-name"
		deletedJobName = "deleted-job"
		jobFilter      = "?type=job"
	)
	seedApprovalOrderVisibility(t, name, deletedJobName)

	for _, tt := range []struct {
		name      string
		jobName   string
		userID    uint
		accountID uint
		role      model.Role
		filter    string
		status    int
		want      []uint
	}{
		{"job detail preserves legacy job orders", name, 11, 2, model.RoleUser, jobFilter, http.StatusOK, []uint{101}},
		{"job owner in another account", name, 11, 3, model.RoleUser, jobFilter, http.StatusOK, nil},
		{"another user in the same account", name, 12, 2, model.RoleUser, jobFilter, http.StatusOK, nil},
		{"CLI sees job and granted datasets", name, 11, 2, model.RoleUser, "", http.StatusOK, []uint{101, 102, 103, 104}},
		{"unrelated user sees only the public dataset", name, 13, 3, model.RoleUser, "", http.StatusOK, []uint{104}},
		{"dataset filter keeps granted target IDs", name, 11, 2, model.RoleUser, "?type=dataset", http.StatusOK, []uint{102, 103, 104}},
		{"admin sees targets across accounts", name, 12, 3, model.RoleAdmin, "", http.StatusOK, []uint{101, 102, 103, 104, 105, 107}},
		{"admin sees deleted job history", deletedJobName, 12, 3, model.RoleAdmin, jobFilter, http.StatusOK, []uint{109}},
		{"job owner cannot list deleted job history", deletedJobName, 11, 2, model.RoleUser, jobFilter, http.StatusOK, nil},
		{"invalid filter", name, 11, 2, model.RoleUser, "?type=invalid", http.StatusBadRequest, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			router := gin.New()
			router.Use(func(c *gin.Context) {
				util.SetJWTContext(c, util.JWTMessage{
					UserID: tt.userID, AccountID: tt.accountID, RolePlatform: tt.role,
				})
			})
			mgr := &ApprovalOrderMgr{}
			mgr.RegisterProtected(router.Group("/api/v1/approvalorder"))
			recorder := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(
				t.Context(), http.MethodGet, "/api/v1/approvalorder/name/"+tt.jobName+tt.filter, http.NoBody,
			)
			router.ServeHTTP(recorder, req)
			if recorder.Code != tt.status {
				t.Fatalf("HTTP status = %d, want %d: %s", recorder.Code, tt.status, recorder.Body)
			}
			if tt.status != http.StatusOK {
				return
			}
			var response resputil.Response[[]ApprovalOrderResp]
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Data == nil {
				t.Fatal("expected a JSON array for the order list")
			}
			got := make([]uint, 0, len(response.Data))
			for _, order := range response.Data {
				got = append(got, order.ID)
				if order.ID == 101 && (order.ReviewedAt == nil || order.ReviewedAt.Sub(order.CreatedAt) != 10*time.Minute) {
					t.Errorf("reviewedAt = %v, want ten minutes after %v", order.ReviewedAt, order.CreatedAt)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("order IDs = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAdminJobApprovalHistoryKeepsWithdrawnOrders(t *testing.T) {
	const (
		name        = "job-with-withdrawals"
		withdrawnID = 120
		currentID   = 121
	)
	seedApprovalOrderVisibility(t, name, "deleted-job")
	for i, id := range []uint{withdrawnID, currentID} {
		order := &model.ApprovalOrder{
			Model: gorm.Model{ID: id, CreatedAt: time.Date(2026, time.November, 28, i+1, 0, 0, 0, time.UTC)},
			Name:  name, Type: model.ApprovalOrderTypeJob, Status: model.ApprovalOrderStatusPending, CreatorID: 11,
			Content: datatypes.NewJSONType(model.ApprovalOrderContent{
				ApprovalOrderTypeID: 40, ApprovalOrderExtensionHours: 16,
			}),
		}
		if err := query.ApprovalOrder.WithContext(t.Context()).Create(order); err != nil {
			t.Fatal(err)
		}
	}

	routerFor := func(role model.Role) *gin.Engine {
		router := gin.New()
		router.Use(func(c *gin.Context) {
			util.SetJWTContext(c, util.JWTMessage{UserID: 11, AccountID: 2, RolePlatform: role})
		})
		mgr := &ApprovalOrderMgr{}
		mgr.RegisterProtected(router.Group("/approvalorder"))
		mgr.RegisterAdmin(router.Group("/admin/approvalorder"))
		return router
	}
	admin, owner := routerFor(model.RoleAdmin), routerFor(model.RoleUser)
	request := func(router *gin.Engine, method, path string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), method, path, http.NoBody))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s %s returned %d: %s", method, path, recorder.Code, recorder.Body)
		}
		return recorder
	}
	list := func(router *gin.Engine, path string) []ApprovalOrderResp {
		t.Helper()
		var response resputil.Response[[]ApprovalOrderResp]
		if err := json.Unmarshal(request(router, http.MethodGet, path).Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data
	}

	jobPath := "/approvalorder/name/" + name + "?type=job"
	historyPath := jobPath + "&includeWithdrawn=true"
	withdrawnPath := "/approvalorder/" + strconv.Itoa(withdrawnID)
	before := list(admin, historyPath)
	if len(before) != 3 || before[0].ID != currentID || before[1].ID != withdrawnID {
		t.Fatalf("expected three orders with the current order first and the order to withdraw second, got %+v", before)
	}
	request(owner, http.MethodDelete, withdrawnPath)
	after := list(admin, historyPath)
	assertSameApprovalRequests(t, before, after)
	if !after[1].Withdrawn || after[0].Withdrawn || after[1].Status != model.ApprovalOrderStatusCancelled {
		t.Fatalf("withdrawn order status = %q, want Canceled", after[1].Status)
	}
	if got := list(admin, jobPath); len(got) != 2 {
		t.Fatalf("default admin listing contains %d orders, want 2", len(got))
	}
	if got := list(owner, historyPath); len(got) != 2 {
		t.Fatalf("owner listing with history flag contains %d orders, want 2", len(got))
	}
	assertWithdrawnApprovalDetail(t, request(admin, http.MethodGet, "/admin"+withdrawnPath), withdrawnID)
}

func assertWithdrawnApprovalDetail(t *testing.T, recorder *httptest.ResponseRecorder, withdrawnID uint) {
	t.Helper()
	var detail resputil.Response[ApprovalOrderResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	order := detail.Data
	if order.ID != withdrawnID || !order.Withdrawn || order.ReviewerID != 0 || order.Status != model.ApprovalOrderStatusCancelled {
		t.Fatalf("expected withdrawn order %d without a reviewer, got %+v", withdrawnID, order)
	}
}

func assertSameApprovalRequests(t *testing.T, before, after []ApprovalOrderResp) {
	t.Helper()
	if !slices.EqualFunc(before, after, func(a, b ApprovalOrderResp) bool {
		return a.ID == b.ID && a.CreatedAt.Equal(b.CreatedAt) &&
			a.Content.ApprovalOrderExtensionHours == b.Content.ApprovalOrderExtensionHours
	}) {
		t.Fatalf("withdrawal changed order sequence or requested hours: before=%+v after=%+v", before, after)
	}
}

func seedApprovalOrderVisibility(t *testing.T, name, deletedJobName string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.AutoMigrate(&model.ApprovalOrder{}, &model.Dataset{}, &model.UserDataset{}, &model.AccountDataset{}); err != nil {
		t.Fatal(err)
	}
	useApprovalOrderTestAudit(t, db)
	if err := db.Exec(`CREATE TABLE jobs (id INTEGER PRIMARY KEY, job_name TEXT UNIQUE, user_id INTEGER, account_id INTEGER, deleted_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO jobs (id, job_name, user_id, account_id) VALUES (40, ?, 11, 2)`, name).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		`INSERT INTO jobs (id, job_name, user_id, account_id, deleted_at) VALUES (41, ?, 11, 2, CURRENT_TIMESTAMP)`, deletedJobName,
	).Error; err != nil {
		t.Fatal(err)
	}
	query.SetDefault(db)
	insert := func(record any) {
		t.Helper()
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	for id := uint(20); id <= 25; id++ {
		insert(&model.Dataset{Model: gorm.Model{ID: id}, Name: name, URL: "dataset-path"})
	}
	insert(&model.UserDataset{UserID: 11, DatasetID: 20})
	insert(&model.AccountDataset{AccountID: 2, DatasetID: 21})
	insert(&model.AccountDataset{AccountID: model.DefaultAccountID, DatasetID: 22})
	insert(&model.UserDataset{UserID: 12, DatasetID: 23})
	insert(&model.UserDataset{UserID: 11, DatasetID: 24})
	revoked := &model.UserDataset{UserID: 11, DatasetID: 25}
	insert(revoked)
	if err := db.Delete(revoked).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&model.Dataset{}, 24).Error; err != nil {
		t.Fatal(err)
	}
	for _, order := range []struct {
		id       uint
		resource uint
		kind     model.ApprovalOrderType
	}{
		{101, 1, model.ApprovalOrderTypeJob},
		{102, 20, model.ApprovalOrderTypeDataset},
		{103, 21, model.ApprovalOrderTypeDataset},
		{104, 22, model.ApprovalOrderTypeDataset},
		{105, 23, model.ApprovalOrderTypeDataset},
		{106, 24, model.ApprovalOrderTypeDataset},
		{107, 25, model.ApprovalOrderTypeDataset},
		{108, 0, model.ApprovalOrderTypeDataset},
	} {
		record := &model.ApprovalOrder{
			Model: gorm.Model{ID: order.id}, Name: name, Type: order.kind, CreatorID: 99,
			Content: datatypes.NewJSONType(model.ApprovalOrderContent{ApprovalOrderTypeID: order.resource}),
		}
		if order.kind == model.ApprovalOrderTypeJob {
			record.Status = model.ApprovalOrderStatusApproved
			record.CreatedAt = time.Date(2026, time.November, 9, 1, 0, 0, 0, time.UTC)
			record.UpdatedAt = record.CreatedAt.Add(10 * time.Minute)
		}
		insert(record)
	}
	insert(&model.ApprovalOrder{
		Model: gorm.Model{ID: 109}, Name: deletedJobName, Type: model.ApprovalOrderTypeJob,
		Status: model.ApprovalOrderStatusApproved, CreatorID: 11,
		Content: datatypes.NewJSONType(model.ApprovalOrderContent{ApprovalOrderTypeID: 41}),
	})
	insert(&model.ApprovalOrder{
		Name: "unrelated-name", Type: model.ApprovalOrderTypeDataset, CreatorID: 99,
		Content: datatypes.NewJSONType(model.ApprovalOrderContent{ApprovalOrderTypeID: 22}),
	})
}
