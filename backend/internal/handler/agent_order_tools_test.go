//go:build agent

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/service"
)

func TestAgentApprovalOrderScopes(t *testing.T) {
	db := newExecutionTestDB(t, &model.User{}, &model.ApprovalOrder{})
	first := model.User{Model: gorm.Model{ID: 21}, Name: "owner", Space: "owner"}
	second := model.User{Model: gorm.Model{ID: 22}, Name: "other", Space: "other"}
	if err := db.Create(&[]model.User{first, second}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE jobs (job_name TEXT, user_id INTEGER, account_id INTEGER)").Error; err != nil {
		t.Fatal(err)
	}
	for _, order := range []model.ApprovalOrder{
		{Model: gorm.Model{ID: 1}, Name: "visible-order", Type: model.ApprovalOrderTypeDataset,
			Status: model.ApprovalOrderStatusPending, CreatorID: first.ID,
			Content: datatypes.NewJSONType(model.ApprovalOrderContent{
				ApprovalOrderTypeID: 100, ApprovalOrderReason: "private-test-reason",
			})},
		{Model: gorm.Model{ID: 2}, Name: "foreign-order", Type: model.ApprovalOrderTypeDataset,
			Status: model.ApprovalOrderStatusPending, CreatorID: second.ID},
		{Model: gorm.Model{ID: 3, DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true}},
			Name: "withdrawn-own-job", Type: model.ApprovalOrderTypeJob,
			Status: model.ApprovalOrderStatusPending, CreatorID: first.ID},
		{Model: gorm.Model{ID: 4, DeletedAt: gorm.DeletedAt{Time: time.Now(), Valid: true}},
			Name: "withdrawn-foreign-job", Type: model.ApprovalOrderTypeJob,
			Status: model.ApprovalOrderStatusPending, CreatorID: second.ID},
	} {
		if err := db.Create(&order).Error; err != nil {
			t.Fatal(err)
		}
	}
	mgr := AgentMgr{
		internalToken: strings.Repeat("a", 32), contextSigningKey: strings.Repeat("b", 32),
		diagnostics: service.NewAgentJobDiagnosticService(db, nil),
	}
	router := gin.New()
	mgr.registerApprovalTools(router.Group("/api/agent"))
	checks := []struct {
		name, path   string
		identity     service.AgentIdentity
		code         int
		want, absent string
	}{
		{"own list", "/approval-orders?status=Pending&pageSize=1", service.AgentIdentityUser, 200, "visible-order", "foreign-order"},
		{"user forbidden order", "/approval-orders/2", service.AgentIdentityUser, 404, "approval order not found", "foreign-order"},
		{"user detail projection", "/approval-orders/1", service.AgentIdentityUser, 200, "relatedDataset", "private-test-reason"},
		{"owner reads withdrawn detail", "/approval-orders/3", service.AgentIdentityUser, 200, `"withdrawn":true`, `"editable":true`},
		{"owner lists own withdrawals", "/approval-orders?status=Canceled", service.AgentIdentityUser, 200, "withdrawn-own-job", "withdrawn-foreign-job"},
		{"foreign withdrawal stays private", "/approval-orders/4", service.AgentIdentityUser, 404, "approval order not found", "withdrawn-foreign-job"},
		{"admin global filter", "/approval-orders?status=Pending&search=foreign", service.AgentIdentityAdmin, 200, "foreign-order", "visible-order"},
		{"admin detail", "/approval-orders/2", service.AgentIdentityAdmin, 200, "foreign-order", "\"editable\":true"},
		{"admin sees withdrawals", "/approval-orders?status=Canceled", service.AgentIdentityAdmin, 200, "withdrawn-foreign-job", "visible-order"},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			signed, err := service.SignAgentContext(first.ID, 1, tc.identity, mgr.contextSigningKey)
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodGet, "/api/agent"+tc.path, http.NoBody)
			request.Header.Set("Authorization", "Bearer "+mgr.internalToken)
			request.Header.Set("X-Crater-Agent-Context", signed)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request)
			body := w.Body.String()
			if w.Code != tc.code || !strings.Contains(body, tc.want) || strings.Contains(body, tc.absent) {
				t.Fatalf("status=%d body=%s", w.Code, body)
			}
		})
	}
}
