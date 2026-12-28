// Copyright 2026 The Crater Project Team, RAIDS-Lab
package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
)

func newNoticeServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:notice_service_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.Notice{}, &model.NoticeRead{}, &model.OperationLog{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func createNoticeServiceTestNotice(t *testing.T, db *gorm.DB, title string) model.Notice {
	t.Helper()
	notice := model.Notice{
		Title:     title,
		Content:   "body",
		Severity:  model.NoticeSeverityNormal,
		Audience:  model.NoticeAudiencePlatform,
		Source:    model.NoticeSourceAdmin,
		Active:    true,
		CreatedBy: "admin",
	}
	if err := db.Create(&notice).Error; err != nil {
		t.Fatal(err)
	}
	return notice
}

func TestNoticeUpdateIfUnchangedRejectsStaleVersion(t *testing.T) {
	db := newNoticeServiceTestDB(t)
	notice := createNoticeServiceTestNotice(t, db, "A")
	stale := notice

	// Simulate another administrator committing an edit after this snapshot.
	if err := db.Model(&model.Notice{}).Where("id = ?", notice.ID).Updates(map[string]any{
		"title":      "B",
		"updated_at": notice.UpdatedAt.Add(time.Minute),
	}).Error; err != nil {
		t.Fatal(err)
	}

	rows, err := updateNoticeIfUnchanged(db, &stale, map[string]any{"title": "C"})
	if err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("stale update affected %d rows, want 0", rows)
	}
	var stored model.Notice
	if err := db.First(&stored, notice.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Title != "B" {
		t.Fatalf("stale update changed title to %q", stored.Title)
	}
}

func TestCreatePlatformAnnouncementIsIdempotent(t *testing.T) {
	db := newNoticeServiceTestDB(t)
	svc := NewNoticeService(db)
	operator := util.JWTMessage{Username: "admin", RolePlatform: model.RoleAdmin}
	input := &UpsertNoticeInput{
		Title:    "关于违规占用 GPU 资源的通报",
		Content:  "平台已核实并停止相关违规占用 GPU 资源的作业。",
		Category: "资源管理",
		Severity: string(model.NoticeSeverityImportant),
		Audience: string(model.NoticeAudiencePlatform),
	}
	const key = "gpu-analysis:42:confirm-stop:announcement"

	first, created, err := svc.CreatePlatformAnnouncement(context.Background(), operator, key, input)
	if err != nil || !created {
		t.Fatalf("first announcement = %+v, created=%v, err=%v", first, created, err)
	}
	changed := *input
	changed.Title = "重复提交不应覆盖"
	second, created, err := svc.CreatePlatformAnnouncement(context.Background(), operator, key, &changed)
	if err != nil || created || second.ID != first.ID || second.Title != first.Title {
		t.Fatalf("duplicate announcement = %+v, created=%v, err=%v", second, created, err)
	}
	var noticeCount int64
	if err := db.Model(&model.Notice{}).Count(&noticeCount).Error; err != nil || noticeCount != 1 {
		t.Fatalf("notice count = %d, err=%v", noticeCount, err)
	}
	var logCount int64
	if err := db.Model(&model.OperationLog{}).Count(&logCount).Error; err != nil || logCount != 1 {
		t.Fatalf("audit log count = %d, err=%v", logCount, err)
	}
}

func TestNoticeUpdateRejectsConcurrentEditWithoutAuditLog(t *testing.T) {
	db := newNoticeServiceTestDB(t)
	notice := createNoticeServiceTestNotice(t, db, "A")
	simulated := false
	if err := db.Callback().Query().After("gorm:query").Register("test:notice_race", func(tx *gorm.DB) {
		if simulated || tx.Statement.Table != "notices" {
			return
		}
		simulated = true
		if _, err := tx.Statement.ConnPool.ExecContext(
			context.Background(),
			"UPDATE notices SET title = ?, updated_at = ? WHERE id = ?",
			"B", notice.UpdatedAt.Add(time.Minute), notice.ID,
		); err != nil {
			t.Fatalf("simulate concurrent update: %v", err)
		}
	}); err != nil {
		t.Fatal(err)
	}

	svc := NewNoticeService(db)
	operator := util.JWTMessage{Username: "admin", RolePlatform: model.RoleAdmin}
	_, err := svc.Update(context.Background(), operator, notice.ID, &UpdateNoticeInput{
		Title: "C", Content: "body", Severity: string(model.NoticeSeverityNormal), UpdatedAt: notice.UpdatedAt,
	})
	assertNoticeConflict(t, db, err, &notice)

	// A fresh read/update must still work after the conflict.
	updated, err := svc.Update(context.Background(), operator, notice.ID, &UpdateNoticeInput{
		Title: "D", Content: "body", Severity: string(model.NoticeSeverityNormal), UpdatedAt: notice.UpdatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "D" {
		t.Fatalf("fresh update title = %q", updated.Title)
	}
	var updatedLogs int64
	if err := db.Model(&model.OperationLog{}).Count(&updatedLogs).Error; err != nil {
		t.Fatal(err)
	}
	if updatedLogs != 1 {
		t.Fatalf("fresh update wrote %d audit logs, want 1", updatedLogs)
	}
}

func TestNoticeUpdateRejectsStaleVersion(t *testing.T) {
	db := newNoticeServiceTestDB(t)
	notice := createNoticeServiceTestNotice(t, db, "A")
	svc := NewNoticeService(db)
	operator := util.JWTMessage{Username: "admin", RolePlatform: model.RoleAdmin}

	updated, err := svc.Update(context.Background(), operator, notice.ID, &UpdateNoticeInput{
		Title: "B", Content: "body", Severity: string(model.NoticeSeverityNormal), UpdatedAt: notice.UpdatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "B" {
		t.Fatalf("first update title = %q", updated.Title)
	}

	_, err = svc.Update(context.Background(), operator, notice.ID, &UpdateNoticeInput{
		Title: "C", Content: "body", Severity: string(model.NoticeSeverityNormal), UpdatedAt: notice.UpdatedAt,
	})
	if err == nil {
		t.Fatal("stale update unexpectedly succeeded")
	}
	be, ok := bizerr.FromError(err)
	if !ok || be.Code.Group() != 409 {
		t.Fatalf("stale update error = %v, want conflict", err)
	}
	var stored model.Notice
	if err := db.First(&stored, notice.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Title != "B" {
		t.Fatalf("stale update overwrote title with %q", stored.Title)
	}
	var logs int64
	if err := db.Model(&model.OperationLog{}).Count(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if logs != 1 {
		t.Fatalf("stale update wrote %d audit logs, want 1", logs)
	}
}

func assertNoticeConflict(t *testing.T, db *gorm.DB, err error, notice *model.Notice) {
	t.Helper()
	if err == nil {
		t.Fatal("concurrent update unexpectedly succeeded")
	}
	be, ok := bizerr.FromError(err)
	if !ok || be.Code.Group() != 409 {
		t.Fatalf("concurrent update error = %v, want conflict", err)
	}
	var logs int64
	if err := db.Model(&model.OperationLog{}).Count(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if logs != 0 {
		t.Fatalf("conflict wrote %d audit logs", logs)
	}
	var stored model.Notice
	if err := db.First(&stored, notice.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Title != notice.Title {
		t.Fatalf("rolled-back transaction left title %q", stored.Title)
	}
}
func TestHasNoticeBySourceKey(t *testing.T) {
	db := newNoticeServiceTestDB(t)
	svc := NewNoticeService(db)
	key := "gpu-analysis:42:confirm-stop"
	notice := createNoticeServiceTestNotice(t, db, "personal stop")
	if err := db.Model(&model.Notice{}).Where("id = ?", notice.ID).Update("source_key", &key).Error; err != nil {
		t.Fatal(err)
	}
	exists, err := svc.HasNoticeBySourceKey(context.Background(), key)
	if err != nil || !exists {
		t.Fatalf("existing source key: exists=%v err=%v", exists, err)
	}
	missing, err := svc.HasNoticeBySourceKey(context.Background(), "missing-key")
	if err != nil || missing {
		t.Fatalf("missing source key: exists=%v err=%v", missing, err)
	}
}
