// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package vcjob

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
	"github.com/raids-lab/crater/pkg/jobexec"
)

func TestExecRouteAccess(t *testing.T) {
	const adminRoute = "/api/v1/admin/vcjobs"
	const userRoute = "/api/v1/vcjobs"
	db := setupRegularJobListDB(t)
	if err := db.Create(&model.Job{JobName: "other-job", UserID: 2, AccountID: 2, JobType: model.JobTypeCustom}).Error; err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name         string
		path         string
		platformRole model.Role
		projectRole  model.Role
		bearer       bool
		wantStatus   int
	}{
		{"regular user", adminRoute + "/missing/exec", model.RoleUser, model.RoleUser, true, http.StatusForbidden},
		{"project administrator", adminRoute + "/missing/exec", model.RoleUser, model.RoleAdmin, true, http.StatusForbidden},
		{"query token administrator", adminRoute + "/missing/exec?token=fixture", model.RoleAdmin, model.RoleUser, false, http.StatusUnauthorized},
		{"bearer administrator", adminRoute + "/missing/exec", model.RoleAdmin, model.RoleUser, true, http.StatusNotFound},
		{"ordinary exec requires ownership for administrators", userRoute + "/other-job/exec",
			model.RoleAdmin, model.RoleUser, true, http.StatusForbidden},
		{"scope query does not grant administrator access", userRoute + "/other-job/exec?scope=admin",
			model.RoleAdmin, model.RoleUser, true, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := &VolcanojobMgr{}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				util.SetJWTContext(c, util.JWTMessage{
					UserID: 1, AccountID: 1, RolePlatform: tt.platformRole, RoleAccount: tt.projectRole,
				})
				c.Next()
			})
			mgr.RegisterAdmin(router.Group(adminRoute, middleware.AuthAdmin()))
			mgr.RegisterProtected(router.Group(userRoute))
			req := httptest.NewRequest(http.MethodGet, tt.path, http.NoBody)
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Protocol", jobexec.Subprotocol)
			if tt.bearer {
				req.Header.Set("Authorization", "Bearer fixture")
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus || rec.Header().Get(execScopeHeader) != "" {
				t.Fatalf("status = %d, scope = %q, body = %q; want status %d with no scope acknowledgement",
					rec.Code, rec.Header().Get(execScopeHeader), rec.Body.String(), tt.wantStatus)
			}
		})
	}
}

func TestAdminExecAuditAfterDisconnect(t *testing.T) {
	db := setupRegularJobListDB(t)
	if err := db.AutoMigrate(&model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("users").Create(&regularJobTestOwner{
		Model: gorm.Model{ID: 41}, Name: "operator", Nickname: "audit display", Space: "audit-fixture",
	}).Error; err != nil {
		t.Fatal(err)
	}
	previous := service.OpLog
	service.OpLog = service.NewOperationLogService(db)
	t.Cleanup(func() { service.OpLog = previous })

	// Request values still identify this operation. The accepted event gets its
	// own bounded write even after the WebSocket client disconnects.
	type requestKey struct{}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), requestKey{}, "accepted"))
	cancel()
	if err := db.Callback().Create().Before("gorm:create").Register("test:exec_audit_context", func(tx *gorm.DB) {
		writeCtx := tx.Statement.Context
		if _, bounded := writeCtx.Deadline(); !bounded || writeCtx.Err() != nil || writeCtx.Value(requestKey{}) != "accepted" {
			t.Error("audit write lost request values or lacks a live, bounded context")
		}
	}); err != nil {
		t.Fatal(err)
	}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/", http.NoBody)
	util.SetJWTContext(c, util.JWTMessage{UserID: 41, Username: "operator", RolePlatform: model.RoleAdmin, AccountID: 7})
	target := execSessionTarget{
		job: &model.Job{JobName: "training", UserID: 5, User: model.User{Name: "owner"}, AccountID: 13, Account: model.Account{Name: "project"}},
		pod: &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "training-pod", Namespace: "jobs"}}, container: "trainer",
	}
	target.recordAdminExec(c)

	var logs []model.OperationLog
	if err := db.Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("got %d audit records, want one", len(logs))
	}
	assertAdminExecAudit(t, &logs[0])
}

func assertAdminExecAudit(t *testing.T, log *model.OperationLog) {
	t.Helper()
	if log.Operator != "audit display" || log.OperatorRole != model.RoleAdmin.String() || log.OperationType != constants.OpTypeAdminJobExec ||
		log.Target != "training" || log.Status != constants.OpStatusSuccess {
		t.Fatalf("unexpected audit record: %+v", log)
	}
	var details map[string]any
	if err := json.Unmarshal(log.Details, &details); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"operatorUsername": "operator", "operatorUserID": float64(41), "owner": "owner", "ownerUserID": float64(5),
		"account": "project", "accountID": float64(13), "namespace": "jobs", "pod": "training-pod", "container": "trainer",
	}
	if !reflect.DeepEqual(details, want) {
		t.Fatalf("got audit details %+v, want %+v", details, want)
	}
}
