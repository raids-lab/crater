//go:build cgo

package storage

import (
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/pkg/config"
)

func reclaimExecutionDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&model.Dataset{}, &model.ModelDownload{}, &model.OperationLog{},
		&model.UserDataset{}, &model.AccountDataset{}); err != nil {
		t.Fatal(err)
	}
	previous := *query.Q
	query.SetDefault(db)
	t.Cleanup(func() { *query.Q = previous })
	var cfg config.Config
	cfg.Storage.Prefix.Public = "shared"
	cfg.Storage.Reclaim.StorageKey = "test-storage"
	reclaim.Configure(&cfg)
	t.Cleanup(func() { reclaim.Configure(nil) })
	return db
}

func requireReclaimSuccess(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestReclaimDirectoryExecution(t *testing.T) {
	for _, tc := range []struct {
		name     string
		replaced bool
		started  bool
		want     model.DataReclaimState
	}{
		{"unchanged", false, false, model.DataReclaimDeleted},
		{"replaced before deletion", true, false, model.DataReclaimCancelled},
		{"replaced after deletion started", true, true, model.DataReclaimFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := reclaimExecutionDB(t)
			root, err := os.OpenRoot(t.TempDir())
			requireReclaimSuccess(t, err)
			defer root.Close()
			const target = "shared/uploads/item"
			const replacement = "replacement contents"
			requireReclaimSuccess(t, root.MkdirAll(target, 0o700))
			requireReclaimSuccess(t, root.WriteFile(target+"/original", []byte("original contents"), 0o600))
			info, err := root.Stat(target)
			requireReclaimSuccess(t, err)
			identity, err := reclaimDirectoryIdentity(info)
			requireReclaimSuccess(t, err)
			op := &model.DataReclaimOperation{
				BatchID: "test", StorageKey: "test-storage", State: model.DataReclaimDeleting,
				Path: target, ExpectedIdentity: identity, NextAttemptAt: time.Now().Add(time.Minute),
			}
			item := model.Dataset{Name: "item", URL: target, Type: model.DataTypeDataset,
				ReclaimInfo: datatypes.NewJSONType(model.DataReclaimInfo{Operation: op})}
			requireReclaimSuccess(t, db.Create(&item).Error)
			download := model.ModelDownload{Path: target, Status: model.ModelDownloadStatusReady}
			requireReclaimSuccess(t, db.Create(&download).Error)
			if tc.started {
				requireReclaimSuccess(t, reclaim.SaveDirectoryIdentity(t.Context(), &item, identity))
			}
			if tc.replaced {
				// Keep the old directory alive so its inode cannot be reused.
				requireReclaimSuccess(t, root.Rename(target, target+"-old"))
				requireReclaimSuccess(t, root.Mkdir(target, 0o700))
				requireReclaimSuccess(t, root.WriteFile(target+"/new", []byte(replacement), 0o600))
			}

			var status int
			requireReclaimSuccess(t, reclaim.WithCleanupExecution(t.Context(), item.ID, func() {
				status, _ = executeReclaim(t.Context(), root, item.ID, op.BatchID)
			}))
			var saved model.Dataset
			requireReclaimSuccess(t, db.Unscoped().First(&saved, item.ID).Error)
			requireReclaimSuccess(t, db.First(&download, download.ID).Error)
			result := saved.ReclaimInfo.Data().Operation
			if result.State != tc.want || result.ExpectedIdentity != identity {
				t.Fatalf("unexpected result: %+v", result)
			}
			if !tc.replaced {
				checkSuccessfulReclaim(t, root, &saved, download.Status, status)
				return
			}
			if status != http.StatusConflict || result.Reason == "" || saved.DeletedAt.Valid {
				t.Fatalf("expected a recorded conflict, got HTTP %d, %+v", status, result)
			}
			if data, err := root.ReadFile(target + "/new"); err != nil || string(data) != replacement {
				t.Fatalf("replacement modified: %q, %v", data, err)
			}
			if !tc.started && (!result.NextAttemptAt.IsZero() || download.Status != model.ModelDownloadStatusReady) {
				t.Fatal("canceled operation still scheduled or invalidated the download")
			}
			checkReclaimMount(t, db, target, tc.started)
		})
	}
}

func checkReclaimMount(t *testing.T, db *gorm.DB, target string, blocked bool) {
	t.Helper()
	use, err := reclaim.BeginUseWithDB(t.Context(), db, reclaim.Reference{Kind: "VolcanoJob"}, target)
	if err == nil {
		use.Release()
	}
	if (err != nil) != blocked {
		t.Fatalf("expected blocked=%t, mount returned %v", blocked, err)
	}
}

func checkSuccessfulReclaim(t *testing.T, root *os.Root, saved *model.Dataset, download model.ModelDownloadStatus, status int) {
	t.Helper()
	_, err := root.Stat(saved.URL)
	if status != http.StatusOK || !errors.Is(err, os.ErrNotExist) || !saved.DeletedAt.Valid || download != model.ModelDownloadStatusFailed {
		t.Fatalf("cleanup incomplete: HTTP %d, stat %v, deleted %t, download %s", status, err, saved.DeletedAt.Valid, download)
	}
}
