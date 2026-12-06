package service

import (
	"encoding/json"
	"testing"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

func TestUserApprovalPolicyAudit(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	operator := util.JWTMessage{Username: "reviewer", RolePlatform: model.RoleAdmin}
	for _, enabled := range []bool{true, true, false} {
		if err := svc.SetUserApprovalRequired(t.Context(), enabled, operator); err != nil {
			t.Fatal(err)
		}
	}
	var logs []model.OperationLog
	if err := db.Order("id").Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 {
		t.Fatalf("policy change logs = %d, want 2", len(logs))
	}
	for i, log := range logs {
		var details struct{ OldValue, NewValue bool }
		if err := json.Unmarshal(log.Details, &details); err != nil {
			t.Fatal(err)
		}
		if log.Operator != operator.Username || log.OperatorRole != model.RoleAdmin.String() ||
			log.OperationType != constants.OpTypeUpdateUserApprovalConfig || log.CreatedAt.IsZero() ||
			log.Target != model.ConfigKeyUserApprovalRequired || details.OldValue != (i == 1) || details.NewValue != (i == 0) {
			t.Fatalf("policy audit = %+v / %+v", log, details)
		}
	}
}

func TestUserApprovalPolicyAuditRollback(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	operator := util.JWTMessage{Username: "reviewer", RolePlatform: model.RoleAdmin}
	if err := db.Migrator().DropTable(&model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetUserApprovalRequired(t.Context(), true, operator); err == nil {
		t.Fatal("policy changed without an audit log")
	}
	if enabled, err := svc.GetUserApprovalRequired(t.Context()); err != nil || enabled {
		t.Fatalf("policy audit failure did not roll back: enabled=%t err=%v", enabled, err)
	}
}

func TestUserApprovalAutoActivationAudit(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	user := model.User{Name: "alice", Space: "alice", Status: model.StatusPending, Role: model.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	second := user
	for _, snapshot := range []*model.User{&user, &second} {
		if err := svc.RequireUserApproval(t.Context(), snapshot); err != nil {
			t.Fatal(err)
		}
	}
	var logs []model.OperationLog
	if err := db.Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("automatic activation logs = %d, want 1", len(logs))
	}
	var details struct {
		UserID           uint         `json:"userId"`
		Source           string       `json:"source"`
		ApprovalRequired bool         `json:"approvalRequired"`
		Status           model.Status `json:"status"`
	}
	if err := json.Unmarshal(logs[0].Details, &details); err != nil {
		t.Fatal(err)
	}
	if logs[0].Operator != "system" || logs[0].Target != user.Name || logs[0].CreatedAt.IsZero() ||
		logs[0].OperationType != constants.OpTypeAutoActivateUser || details.UserID != user.ID ||
		details.Source != "approval_disabled" || details.ApprovalRequired || details.Status != model.StatusActive {
		t.Fatalf("automatic activation audit = %+v / %+v", logs[0], details)
	}
}

func TestUserApprovalAutoActivationAuditRollback(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	user := model.User{Name: "alice", Space: "alice", Status: model.StatusPending, Role: model.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequireUserApproval(t.Context(), &user); err == nil || user.Status != model.StatusPending {
		t.Fatalf("failed activation changed caller state: user=%+v err=%v", user, err)
	}
	var stored model.User
	if err := db.First(&stored, user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.StatusPending {
		t.Fatal("audit failure did not roll back activation")
	}
}

func TestUserApprovalInFlightActivationUsesObservedPolicy(t *testing.T) {
	svc, db := newUserApprovalTestService(t)
	user := model.User{Name: "alice", Space: "alice", Status: model.StatusPending, Role: model.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	changed := false
	// Toggle the policy after the request loads false, before it starts activation.
	if err := db.Callback().Query().After("gorm:query").Register("test:enable_approval", func(tx *gorm.DB) {
		cfg, ok := tx.Statement.Dest.(*model.SystemConfig)
		if changed || !ok || cfg.Key != model.ConfigKeyUserApprovalRequired {
			return
		}
		changed = true
		err := svc.SetUserApprovalRequired(t.Context(), true, util.JWTMessage{Username: "reviewer", RolePlatform: model.RoleAdmin})
		_ = tx.AddError(err)
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequireUserApproval(t.Context(), &user); err != nil || user.Status != model.StatusActive {
		t.Fatalf("in-flight activation: status=%s err=%v", user.Status, err)
	}
	if enabled, err := svc.GetUserApprovalRequired(t.Context()); err != nil || !enabled || !changed {
		t.Fatalf("new policy was not saved: enabled=%t err=%v", enabled, err)
	}
	next := model.User{Name: "next", Space: "next", Status: model.StatusPending, Role: model.RoleUser}
	if err := db.Create(&next).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.RequireUserApproval(t.Context(), &next); err == nil {
		t.Fatal("request reading the new policy activated a pending user")
	}
}
