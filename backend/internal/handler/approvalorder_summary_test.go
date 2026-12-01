package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

const approvalOrderSummaryPath = "/api/v1/admin/approvalorder/summary"

func newApprovalOrderSummaryFixture(t *testing.T) (reader, writer *gorm.DB) {
	t.Helper()
	dsn := filepath.ToSlash(filepath.Join(t.TempDir(), "approvals.db")) + "?_journal_mode=WAL&_busy_timeout=3000"
	open := func() *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		return db
	}
	reader, writer = open(), open()
	if err := writer.AutoMigrate(&model.ApprovalOrder{}); err != nil {
		t.Fatal(err)
	}
	previous := query.ApprovalOrder
	query.ApprovalOrder = &query.Use(reader).ApprovalOrder
	t.Cleanup(func() { query.ApprovalOrder = previous })
	return reader, writer
}

func requestApprovalOrderSummary(role model.Role, path string) *httptest.ResponseRecorder {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, RoleAccount: model.RoleAdmin, RolePlatform: role})
		c.Next()
	})
	mgr := &ApprovalOrderMgr{}
	mgr.RegisterAdmin(router.Group("/api/v1/admin/approvalorder", middleware.AuthAdmin()))
	mgr.RegisterProtected(router.Group("/api/v1/approvalorder"))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, http.NoBody))
	return response
}

func readApprovalOrderSummary(t *testing.T) ApprovalOrderSummaryResp {
	t.Helper()
	rec := requestApprovalOrderSummary(model.RoleAdmin, approvalOrderSummaryPath+"?page=8&page_size=1&type=job")
	var response resputil.Response[ApprovalOrderSummaryResp]
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("summary failed: HTTP %d, body %s, decode error %v", rec.Code, rec.Body.String(), err)
	}
	if stamp, err := time.Parse(time.RFC3339, response.Data.UpdatedAt); err != nil || stamp.Location() != time.UTC {
		t.Fatalf("expected an RFC3339 UTC timestamp, got %q", response.Data.UpdatedAt)
	}
	return response.Data
}

func TestApprovalOrderSummaryReadsOneSnapshot(t *testing.T) {
	reader, writer := newApprovalOrderSummaryFixture(t)
	var statements, commits int
	// Arm a new writer for the first completed SELECT of each request.
	armed := true
	if err := reader.Callback().Query().After("gorm:query").Register("test:commit_pending_dataset", func(result *gorm.DB) {
		if result.Statement.Table != query.ApprovalOrder.TableName() || result.Error != nil {
			return
		}
		statements++
		if !armed {
			return
		}
		armed = false
		err := writer.WithContext(t.Context()).Create(&model.ApprovalOrder{
			Name: "concurrent dataset", CreatorID: 2,
			Status: model.ApprovalOrderStatusPending, Type: model.ApprovalOrderTypeDataset,
		}).Error
		if err != nil {
			t.Error(err)
			return
		}
		commits++
	}); err != nil {
		t.Fatal(err)
	}

	for want := int64(0); want < 2; want++ {
		armed = true
		before := statements
		got := readApprovalOrderSummary(t)
		t.Logf("request %d: totalPending=%d pendingDataset=%d pendingJobDelay=%d SELECTs=%d committed inserts=%d",
			want+1, got.TotalPending, got.PendingDataset, got.PendingJobDelay, statements-before, commits)
		if got.TotalPending != want || got.PendingDataset != want || got.PendingJobDelay != 0 ||
			statements-before != 1 || int64(commits) != want+1 {
			t.Fatalf("statistics did not use one snapshot before commit %d: %+v", want+1, got)
		}
	}
}

func TestApprovalOrderSummaryPreservesCountingRules(t *testing.T) {
	_, writer := newApprovalOrderSummaryFixture(t)
	for _, tc := range []struct {
		name    string
		kind    model.ApprovalOrderType
		status  model.ApprovalOrderStatus
		creator uint
		hours   uint
		deleted bool
	}{
		{"pending dataset", model.ApprovalOrderTypeDataset, model.ApprovalOrderStatusPending, 2, 0, false},
		{"pending extension", model.ApprovalOrderTypeJob, model.ApprovalOrderStatusPending, 3, 8, false},
		{"pending permanent lock", model.ApprovalOrderTypeJob, model.ApprovalOrderStatusPending, 1, 0, false},
		{"pending historical type", "historical", model.ApprovalOrderStatusPending, 3, 4, false},
		{"auto-approved extension", model.ApprovalOrderTypeJob, model.ApprovalOrderStatusApproved, 1, 8, false},
		{"rejected dataset", model.ApprovalOrderTypeDataset, model.ApprovalOrderStatusRejected, 2, 0, false},
		{"canceled dataset", model.ApprovalOrderTypeDataset, model.ApprovalOrderStatusCancelled, 3, 0, false},
		{"deleted dataset", model.ApprovalOrderTypeDataset, model.ApprovalOrderStatusPending, 2, 0, true},
	} {
		row := model.ApprovalOrder{
			Name: tc.name, CreatorID: tc.creator, Type: tc.kind, Status: tc.status,
			Content: datatypes.NewJSONType(model.ApprovalOrderContent{ApprovalOrderExtensionHours: tc.hours}),
		}
		if err := writer.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		if tc.deleted {
			if err := writer.Delete(&row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	// Dataset and historical types affect counts without needing job-shaped content.
	if err := writer.Exec("UPDATE approval_orders SET content = ? WHERE type <> ?", "[]", model.ApprovalOrderTypeJob).Error; err != nil {
		t.Fatal(err)
	}
	got := readApprovalOrderSummary(t)
	if got.TotalPending != 4 || got.PendingDataset != 1 || got.PendingJobDelay != 1 {
		t.Fatalf("unexpected summary across creators and order types: %+v", got)
	}

	denied := requestApprovalOrderSummary(model.RoleUser, approvalOrderSummaryPath)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("account admin reached platform summary: HTTP %d", denied.Code)
	}
	protected := requestApprovalOrderSummary(model.RoleUser, "/api/v1/approvalorder/summary")
	if protected.Code == http.StatusOK {
		t.Fatalf("summary became accessible on the protected route: %s", protected.Body.String())
	}
}

func TestApprovalOrderSummaryKeepsJobDecodeErrors(t *testing.T) {
	_, writer := newApprovalOrderSummaryFixture(t)
	if err := writer.Exec("INSERT INTO approval_orders (name, type, status, content) VALUES (?, ?, ?, ?)",
		"invalid pending job", model.ApprovalOrderTypeJob, model.ApprovalOrderStatusPending,
		`{"approvalorderExtensionHours":"invalid"}`).Error; err != nil {
		t.Fatal(err)
	}
	rec := requestApprovalOrderSummary(model.RoleAdmin, approvalOrderSummaryPath)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("invalid job content should return HTTP 500, got %d: %s", rec.Code, rec.Body.String())
	}
}
