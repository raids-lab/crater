// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package vcjob

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/util"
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
