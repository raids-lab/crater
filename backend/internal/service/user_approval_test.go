package service

import (
	"fmt"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
)

func newUserApprovalTestService(t *testing.T) (*ConfigService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.SystemConfig{}, &model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	return NewConfigService(query.Use(db)), db
}

//nolint:gocyclo // Verify approval, disabled users and persisted status transitions together.
func TestUserApprovalDecisionMatrix(t *testing.T) {
	for _, required := range []bool{false, true} {
		for _, status := range []model.Status{model.StatusPending, model.StatusActive, model.StatusInactive} {
			for _, role := range []model.Role{model.RoleUser, model.RoleAdmin} {
				t.Run(fmt.Sprintf("required=%t/status=%s/role=%s", required, status, role), func(t *testing.T) {
					svc, db := newUserApprovalTestService(t)
					if err := svc.SetUserApprovalRequired(t.Context(), required, util.JWTMessage{Username: "reviewer", RolePlatform: model.RoleAdmin}); err != nil {
						t.Fatal(err)
					}
					user := model.User{Name: "alice", Space: "alice", Status: status, Role: role}
					if err := db.Create(&user).Error; err != nil {
						t.Fatal(err)
					}
					err := svc.RequireUserApproval(t.Context(), &user)
					pending := required && status == model.StatusPending && role != model.RoleAdmin
					if pending {
						businessError, ok := bizerr.FromError(err)
						if !ok || businessError.Code != bizerr.Forbidden.UserPendingApproval {
							t.Fatalf("pending user error = %v", err)
						}
					} else if err != nil {
						t.Fatal(err)
					}
					var stored model.User
					if err := db.First(&stored, user.ID).Error; err != nil {
						t.Fatal(err)
					}
					wantStatus := status
					if !required && status == model.StatusPending && role != model.RoleAdmin {
						wantStatus = model.StatusActive
					}
					if stored.Status != wantStatus || user.Status != wantStatus {
						t.Fatalf("status: stored=%s memory=%s want=%s", stored.Status, user.Status, wantStatus)
					}
					if !required {
						if err := svc.SetUserApprovalRequired(t.Context(), true, util.JWTMessage{Username: "reviewer", RolePlatform: model.RoleAdmin}); err != nil {
							t.Fatal(err)
						}
						if err := svc.RequireUserApproval(t.Context(), &stored); err != nil {
							t.Fatalf("re-enabling approval locked a previously admitted user: %v", err)
						}
					}
				})
			}
		}
	}
}

func TestUserApprovalConfigDefaultsAndFailures(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	enabled, err := svc.GetUserApprovalRequired(t.Context())
	if err != nil || enabled {
		t.Fatalf("default approval setting = %t, %v", enabled, err)
	}
	if err := db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyUserApprovalRequired).Update("value", "invalid").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetUserApprovalRequired(t.Context()); err == nil {
		t.Fatal("invalid configuration was accepted")
	}
	if err := db.Where("key = ?", model.ConfigKeyUserApprovalRequired).Delete(&model.SystemConfig{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetUserApprovalRequired(t.Context()); err == nil {
		t.Fatal("missing configuration was accepted")
	}
	if err := db.Migrator().DropTable(&model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	for _, status := range []model.Status{model.StatusActive, model.StatusInactive, model.StatusPending} {
		for _, role := range []model.Role{model.RoleUser, model.RoleAdmin} {
			err := svc.RequireUserApproval(t.Context(), &model.User{Status: status, Role: role})
			needsConfig := status == model.StatusPending && role != model.RoleAdmin
			if (err != nil) != needsConfig {
				t.Fatalf("configuration dependency: status=%s role=%s error=%v", status, role, err)
			}
		}
	}
}

func TestUserApprovalConcurrentActivation(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	first := model.User{Name: "alice", Space: "alice", Status: model.StatusPending, Role: model.RoleUser}
	if err := db.Create(&first).Error; err != nil {
		t.Fatal(err)
	}
	second := first // Both requests read Pending before either request activates the account.
	if err := svc.RequireUserApproval(t.Context(), &first); err != nil {
		t.Fatal(err)
	}
	// The second request must also receive the current role and profile, not its stale snapshot.
	if err := db.Model(&first).Updates(map[string]any{"role": model.RoleGuest, "nickname": "Updated"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.RequireUserApproval(t.Context(), &second); err != nil {
		t.Fatalf("already activated account could not authenticate: %v", err)
	}
	if second.Status != model.StatusActive || second.Role != model.RoleGuest || second.Nickname != "Updated" {
		t.Fatalf("second request retained stale identity: %+v", second)
	}
}

func TestUserApprovalAutomaticUpdateRejectsDeletedUser(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	user := model.User{Name: "alice", Space: "alice", Status: model.StatusPending, Role: model.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&user).Error; err != nil {
		t.Fatal(err)
	}
	err := svc.RequireUserApproval(t.Context(), &user)
	if businessError, ok := bizerr.FromError(err); !ok || businessError.Code != bizerr.Auth.TokenInvalid {
		t.Fatalf("deleted user error = %v", err)
	}
}

func TestUserApprovalAutomaticUpdateFailure(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	if err := db.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	user := model.User{Model: gorm.Model{ID: 1}, Status: model.StatusPending}
	if err := svc.RequireUserApproval(t.Context(), &user); err == nil || user.Status != model.StatusPending {
		t.Fatalf("automatic approval update failure: status=%s error=%v", user.Status, err)
	}
}

func TestUserApprovalAutomaticUpdatePreservesDisabledStatus(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	user := model.User{Name: "alice", Space: "alice", Status: model.StatusPending, Role: model.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&user).Update("status", model.StatusInactive).Error; err != nil {
		t.Fatal(err)
	}
	user.Status = model.StatusPending // 模拟读取用户后，管理员将账号停用。
	if err := svc.RequireUserApproval(t.Context(), &user); err == nil {
		t.Fatal("stale pending status allowed authentication")
	}
	var stored model.User
	if err := db.First(&stored, user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.StatusInactive {
		t.Fatal("automatic approval reactivated a disabled user")
	}
}
