package storage

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

func storageAuthFixture(t *testing.T) (*gorm.DB, model.User, string) {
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
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	previous := *query.Q
	query.SetDefault(db)
	t.Cleanup(func() { *query.Q = previous })
	user := model.User{Name: "storage-admin", Space: "storage-admin", Status: model.StatusPending, Role: model.RoleAdmin}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	access, _, err := util.GetTokenMgr().CreateTokens(&util.JWTMessage{
		UserID: user.ID, Username: user.Name, AccountID: model.DefaultAccountID,
		RolePlatform: model.RoleAdmin, AccountAccessMode: model.AccessModeRO,
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, user, access
}

func storageAuthContext(access string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/ss/admin/files", http.NoBody)
	c.Request.Header.Set("Authorization", "Bearer "+access)
	return c, w
}

func TestStorageAuthenticationReloadsRoleAndStatus(t *testing.T) {
	db, user, access := storageAuthFixture(t)
	c, _ := storageAuthContext(access)
	token, err := CheckJWTToken(c)
	if err != nil || GetPermissionFromToken(token) != model.ReadWrite {
		t.Fatalf("pending administrator access: token=%+v error=%v", token, err)
	}
	for _, tc := range []struct {
		name   string
		status model.Status
		code   bizerr.BizCode
	}{
		{"pending demoted admin", model.StatusPending, bizerr.Forbidden.UserPendingApproval},
		{"active demoted admin", model.StatusActive, 0},
		{"disabled user", model.StatusInactive, bizerr.Forbidden.AccountDisabled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.Model(&user).Updates(map[string]any{
				"role": model.RoleUser, "status": tc.status, "name": "current-name",
			}).Error; err != nil {
				t.Fatal(err)
			}
			c, _ := storageAuthContext(access)
			token, err := CheckJWTToken(c)
			if tc.code != 0 {
				if businessError, ok := bizerr.FromError(err); !ok || businessError.Code != tc.code {
					t.Fatalf("current account validation = %v, want %d", err, tc.code)
				}
				return
			}
			if err != nil || token.RolePlatform != model.RoleUser || token.Username != "current-name" ||
				GetPermissionFromToken(token) != model.ReadOnly {
				t.Fatalf("old administrator token retained elevated access: token=%+v error=%v", token, err)
			}
		})
	}
}

func TestStorageAuthenticationRejectsMissingAccount(t *testing.T) {
	db, user, access := storageAuthFixture(t)
	if err := db.Delete(&user).Error; err != nil {
		t.Fatal(err)
	}
	c, _ := storageAuthContext(access)
	_, err := CheckJWTToken(c)
	if businessError, ok := bizerr.FromError(err); !ok || businessError.Code != bizerr.Auth.TokenInvalid {
		t.Fatalf("deleted user validation = %v", err)
	}
	if err := db.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	_, err = CheckJWTToken(c)
	if businessError, ok := bizerr.FromError(err); !ok || businessError.Code != bizerr.Internal.DatabaseError {
		t.Fatalf("database failure validation = %v", err)
	}
}

func TestStorageHandlersRejectDemotedPendingAdminToken(t *testing.T) {
	db, user, access := storageAuthFixture(t)
	if err := db.Model(&user).Update("role", model.RoleUser).Error; err != nil {
		t.Fatal(err)
	}
	for name, handler := range map[string]gin.HandlerFunc{
		"list": GetFiles, "admin list": GetAllFiles, "download": Download,
		"upload": UploadFile, "move": MoveFile, "remove": RemoveFile,
		"mkdir": CreateDirectory, "resumable upload": readResumableUpload,
	} {
		t.Run(name, func(t *testing.T) {
			c, w := storageAuthContext(access)
			handler(c)
			var response resputil.Response[any]
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusForbidden || response.Code != bizerr.Forbidden.UserPendingApproval {
				t.Fatalf("old admin session: HTTP %d, body %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestStorageAuthenticationRejectsRestoredAccountOldToken(t *testing.T) {
	db, user, access := storageAuthFixture(t)
	if err := db.Delete(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Unscoped().Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
		"deleted_at": nil, "session_version": 1,
	}).Error; err != nil {
		t.Fatal(err)
	}
	c, _ := storageAuthContext(access)
	if _, err := CheckJWTToken(c); err == nil {
		t.Fatal("restoration revived the old storage token")
	}
	next, _, err := util.GetTokenMgr().CreateTokens(&util.JWTMessage{
		UserID: user.ID, Username: user.Name, AccountID: model.DefaultAccountID, SessionVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	c, _ = storageAuthContext(next)
	if _, err := CheckJWTToken(c); err != nil {
		t.Fatal("fresh storage session was rejected", err)
	}
}
