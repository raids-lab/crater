package handler

import (
	"net/http"
	"testing"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

func TestUserApprovalInFlightRegistrationUsesObservedPolicy(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	config.GetConfig().Auth.Normal.AllowRegister = true
	changed := false
	// Deterministically change the stored value after registration reads false.
	// Use the current transaction to exercise the policy boundary with SQLite.
	if err := db.Callback().Query().After("gorm:query").Register("test:enable_approval", func(tx *gorm.DB) {
		cfg, ok := tx.Statement.Dest.(*model.SystemConfig)
		if changed || !ok || cfg.Key != model.ConfigKeyUserApprovalRequired {
			return
		}
		changed = true
		writer := tx.Session(&gorm.Session{NewDB: true, Initialized: true})
		_ = tx.AddError(writer.Model(&model.SystemConfig{}).
			Where("key = ?", model.ConfigKeyUserApprovalRequired).Update("value", "true").Error)
	}); err != nil {
		t.Fatal(err)
	}
	requireAuthResponse(t, authRequest(t, mgr, "signup", `{"username":"inflight","password":"password"}`, ""), http.StatusOK, 0)
	if !changed || loadApprovalUser(t, db, "inflight").Status != model.StatusActive {
		t.Fatal("registration did not complete under its observed policy")
	}
	if enabled, err := mgr.configService.GetUserApprovalRequired(t.Context()); err != nil || !enabled {
		t.Fatalf("policy change was not saved: enabled=%t err=%v", enabled, err)
	}
	requireAuthResponse(t, authRequest(t, mgr, "signup", `{"username":"next","password":"password"}`, ""),
		http.StatusForbidden, bizerr.Forbidden.UserPendingApproval)
	if loadApprovalUser(t, db, "next").Status != model.StatusPending {
		t.Fatal("next registration ignored the new policy")
	}
}
