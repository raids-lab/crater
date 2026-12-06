package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

func TestApprovalOrderJobTargetUsesOwnerAndActiveAccount(t *testing.T) {
	db := newApprovalOrderTestDB(t, batch.Running)
	router, actor := approvalWorkflowRouter(t, db)
	initial := `{"name":"test-job","type":"job","approvalOrderExtensionHours":24,"approvalOrderReason":"draft"}`
	for _, tc := range []struct {
		name          string
		user, account uint
		status        int
	}{
		{"other creator in same account", 2, 1, http.StatusNotFound},
		{"same creator in other account", 1, 2, http.StatusNotFound},
		{"owner in active account", 1, 1, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actor.UserID, actor.AccountID = tc.user, tc.account
			approvalWorkflowRequest(t, router, http.MethodPost, "/orders", initial, tc.status)
		})
	}
	var order model.ApprovalOrder
	if err := db.First(&order).Error; err != nil || order.CreatorID != 1 || order.Status != model.ApprovalOrderStatusPending {
		t.Fatalf("stored order=%+v err=%v", order, err)
	}
	if err := db.Exec("INSERT INTO jobs (id, job_name, status, user_id, account_id) VALUES (2, 'foreign-job', ?, 2, 1)", batch.Running).
		Error; err != nil {
		t.Fatal(err)
	}
	path := "/orders/" + strconv.FormatUint(uint64(order.ID), 10)
	retarget := strings.Replace(initial, "test-job", "foreign-job", 1)
	approvalWorkflowRequest(t, router, http.MethodPut, path, retarget, http.StatusNotFound)
	revision := strings.Replace(initial, "draft", "edited reason", 1)
	actor.AccountID = 2
	approvalWorkflowRequest(t, router, http.MethodPut, path, revision, http.StatusNotFound)
	assertApprovalOrderDetail(t, router, path, model.ApprovalOrderStatusPending, false, false, "draft")
	actor.AccountID = 1
	approvalWorkflowRequest(t, router, http.MethodPut, path, revision, http.StatusOK)
	assertApprovalOrderDetail(t, router, path, model.ApprovalOrderStatusPending, false, true, "edited reason")
	actor.UserID = 2
	approvalWorkflowRequest(t, router, http.MethodGet, path, "", http.StatusForbidden)
	approvalWorkflowRequest(t, router, http.MethodPut, path, initial, http.StatusForbidden)
	approvalWorkflowRequest(t, router, http.MethodDelete, path, "", http.StatusForbidden)
}

func TestApprovalOrderWithdrawalAndAuditRemainVisibleToAdmin(t *testing.T) {
	db := newApprovalOrderTestDB(t, batch.Running)
	router, actor := approvalWorkflowRouter(t, db)
	create := `{"name":"test-job","type":"job","approvalOrderExtensionHours":24,"approvalOrderReason":"private-draft"}`
	approvalWorkflowRequest(t, router, http.MethodPost, "/orders", create, http.StatusOK)
	var order model.ApprovalOrder
	if err := db.First(&order).Error; err != nil {
		t.Fatal(err)
	}
	path := "/orders/" + strconv.FormatUint(uint64(order.ID), 10)
	revision := `{"name":"test-job","type":"job","approvalOrderExtensionHours":36,"approvalOrderReason":"private-revision"}`
	approvalWorkflowRequest(t, router, http.MethodPut, path, revision, http.StatusOK)
	approvalWorkflowRequest(t, router, http.MethodDelete, path, "", http.StatusOK)
	assertApprovalOrderDetail(t, router, path, model.ApprovalOrderStatusCancelled, true, false, "private-revision")
	actor.UserID = 2
	approvalWorkflowRequest(t, router, http.MethodGet, path, "", http.StatusForbidden)
	actor.UserID = 1
	approvalWorkflowRequest(t, router, http.MethodPut, path, revision, http.StatusNotFound)
	approvalWorkflowRequest(t, router, http.MethodDelete, path, "", http.StatusNotFound)
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/orders", 0},
		{"/admin/orders?status=Pending", 0},
		{"/admin/orders?status=Canceled", 1},
	} {
		reply := approvalWorkflowRequest(t, router, http.MethodGet, tc.path, "", http.StatusOK)
		var page resputil.Response[[]ApprovalOrderResp]
		if err := json.Unmarshal(reply, &page); err != nil || len(page.Data) != tc.want {
			t.Fatalf("%s data=%+v err=%v", tc.path, page.Data, err)
		}
		if tc.want == 1 {
			item := page.Data[0]
			if !item.Withdrawn || item.Status != model.ApprovalOrderStatusCancelled || item.Content.ApprovalOrderExtensionHours != 36 {
				t.Fatalf("admin order=%+v", item)
			}
		}
	}

	var entries []model.OperationLog
	if err := db.Order("id").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	want := []string{constants.OpTypeSubmitApprovalOrder, constants.OpTypeEditApprovalOrder, constants.OpTypeWithdrawApprovalOrder}
	if len(entries) != len(want) {
		t.Fatalf("audit entries=%d, want %d", len(entries), len(want))
	}
	for i, entry := range entries {
		if entry.OperationType != want[i] || entry.Target != "test-job" || strings.Contains(string(entry.Details), "private-") {
			t.Fatalf("unexpected audit entry %+v", entry)
		}
	}
}

func assertApprovalOrderDetail(
	t *testing.T, router *gin.Engine, path string, status model.ApprovalOrderStatus, withdrawn, editable bool, reason string,
) {
	t.Helper()
	reply := approvalWorkflowRequest(t, router, http.MethodGet, path, "", http.StatusOK)
	var response resputil.Response[ApprovalOrderResp]
	err := json.Unmarshal(reply, &response)
	detail := response.Data
	if err != nil || detail.Status != status || detail.Withdrawn != withdrawn || detail.Editable == nil ||
		*detail.Editable != editable || detail.Content.ApprovalOrderReason != reason {
		t.Fatalf("unexpected order detail: %+v err=%v", detail, err)
	}
}

func approvalWorkflowRouter(t *testing.T, db *gorm.DB) (*gin.Engine, *util.JWTMessage) {
	t.Helper()
	previous := *query.Q
	query.SetDefault(db)
	t.Cleanup(func() { *query.Q = previous })
	actor := &util.JWTMessage{UserID: 1, AccountID: model.DefaultAccountID, RolePlatform: model.RoleUser}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		claims := *actor
		if strings.HasPrefix(c.Request.URL.Path, "/admin/") {
			claims.RolePlatform = model.RoleAdmin
		}
		util.SetJWTContext(c, claims)
	})
	mgr := &ApprovalOrderMgr{}
	mgr.RegisterProtected(router.Group("/orders"))
	mgr.RegisterAdmin(router.Group("/admin/orders"))
	return router, actor
}

func approvalWorkflowRequest(t *testing.T, router *gin.Engine, method, path, body string, want int) []byte {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	reply := httptest.NewRecorder()
	router.ServeHTTP(reply, req)
	if reply.Code != want {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, reply.Code, want, reply.Body)
	}
	return reply.Body.Bytes()
}
