//go:build agent

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

func TestAdminAgentAuditRequiresPlatformAdministrator(t *testing.T) {
	t.Parallel()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "agent.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.AgentConversation{}, &model.AgentRun{}, &model.AgentMessage{}, &model.Account{}); err != nil {
		t.Fatal(err)
	}
	conversation := model.AgentConversation{ID: uuid.NewString(), UserID: 2, IdentityScope: string(service.AgentIdentityUser)}
	if err := db.Create(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	manager := &AgentMgr{conversations: service.NewAgentConversationService(db)}
	for _, tc := range []struct {
		name   string
		role   model.Role
		prefix string
		status int
	}{
		{"platform admin", model.RoleAdmin, "/api/v1/admin/agent", http.StatusOK},
		{"account admin only", model.RoleUser, "/api/v1/admin/agent", http.StatusForbidden},
		{"portal route", model.RoleUser, "/api/v1/agent", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			router := gin.New()
			router.Use(func(c *gin.Context) {
				util.SetJWTContext(c, util.JWTMessage{UserID: 1, RolePlatform: tc.role, RoleAccount: model.RoleAdmin})
				c.Next()
			})
			manager.RegisterAdmin(router.Group("/api/v1/admin/agent", middleware.AuthAdmin()))
			manager.RegisterProtected(router.Group("/api/v1/agent"))
			response := httptest.NewRecorder()
			path := tc.prefix + "/conversations/" + conversation.ID + "/audit"
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, http.NoBody))
			if response.Code != tc.status {
				t.Fatalf("got HTTP %d, want %d: %s", response.Code, tc.status, response.Body.String())
			}
			if tc.status == http.StatusOK {
				var detail resputil.Response[service.AdminAgentAuditDetail]
				if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil || detail.Data.Messages == nil || detail.Data.Runs == nil {
					t.Fatalf("expected empty audit arrays, got %s: %v", response.Body.String(), err)
				}
				legacyResponse := httptest.NewRecorder()
				legacyPath := tc.prefix + "/conversations/" + conversation.ID + "/messages"
				router.ServeHTTP(legacyResponse, httptest.NewRequest(http.MethodGet, legacyPath, http.NoBody))
				if legacyResponse.Code != http.StatusNotFound {
					t.Fatalf("raw admin message route returned HTTP %d, want 404", legacyResponse.Code)
				}
			}
		})
	}
}
