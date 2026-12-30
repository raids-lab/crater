//go:build cgo

package reclaim

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

func TestCatalogHistoricalRegistrations(t *testing.T) {
	db := reclaimTestDatabase(t)
	now := time.Now().UTC()
	const parent = "shared/Models/org/item"
	const child = parent + "/sub"
	for _, tc := range []struct {
		name   string
		active string
		other  string
		state  model.DataReclaimState
		live   bool
		inUse  bool
		allow  bool
	}{
		{name: "deleted child", active: parent, other: child, allow: true},
		{name: "deleted parent", active: child, other: parent, allow: true},
		{name: "canceled child", active: parent, other: child, state: model.DataReclaimCancelled, allow: true},
		{name: "registered child", active: parent, other: child, live: true},
		{name: "busy parent", active: child, other: parent, inUse: true},
		{name: "queued child", active: parent, other: child, state: model.DataReclaimQueued},
		{name: "deleting child", active: parent, other: child, state: model.DataReclaimDeleting},
		{name: "failed parent", active: child, other: parent, state: model.DataReclaimFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active := model.Dataset{Model: gorm.Model{ID: 1, CreatedAt: now}, URL: tc.active, Type: model.DataTypeModel}
			other := model.Dataset{Model: gorm.Model{ID: 2, CreatedAt: now}, URL: tc.other, Type: model.DataTypeModel}
			other.DeletedAt = gorm.DeletedAt{Time: now, Valid: !tc.live}
			var info model.DataReclaimInfo
			if tc.state != "" {
				info.Operation = &model.DataReclaimOperation{StorageKey: storageKey(), State: tc.state, Path: tc.other}
			}
			if tc.inUse {
				info.Uses = []model.DataReclaimReference{{ID: "active"}}
			}
			setReclaimInfo(&other, &info)
			data, err := catalogForRows(db, []model.Dataset{active, other})
			if err != nil {
				t.Fatal(err)
			}
			items := data.matchingCandidates(Filter{}, now)
			if (tc.allow && (len(items) != 1 || items[0].Path != tc.active)) || (!tc.allow && len(items) != 0) {
				t.Fatalf("unexpected candidates: %+v", items)
			}
		})
	}
}

func TestHistoricalParentWithReadyDownloadStillProtectsChild(t *testing.T) {
	db := reclaimTestDatabase(t)
	const child = "shared/Models/org/item"
	download := model.ModelDownload{
		Name: "org/item", Category: model.DownloadCategoryModel, Path: child, Status: model.ModelDownloadStatusReady,
	}
	if err := db.Create(&download).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	rows := []model.Dataset{
		{Model: gorm.Model{ID: 1, CreatedAt: now}, URL: child, Type: model.DataTypeModel, Name: "old-name"},
		{Model: gorm.Model{ID: 2, CreatedAt: now}, URL: child + "/sub", Type: model.DataTypeModel},
	}
	rows[0].DeletedAt = gorm.DeletedAt{Time: now, Valid: true}
	data, err := catalogForRows(db, rows)
	if err != nil {
		t.Fatal(err)
	}
	if !data.blocked.overlaps(rows[1].URL) {
		t.Fatal("a Ready download must still protect nested registrations")
	}
}

func TestFailedDownloadWithHistoricalChild(t *testing.T) {
	db := reclaimTestDatabase(t)
	const target = "shared/Models/org/item"
	download := model.ModelDownload{
		Name: "org/item", Category: model.DownloadCategoryModel, Path: target, Status: model.ModelDownloadStatusFailed,
	}
	if err := db.Create(&download).Error; err != nil {
		t.Fatal(err)
	}
	child := model.Dataset{Name: "sub", URL: target + "/sub", Type: model.DataTypeModel}
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&child).Error; err != nil {
		t.Fatal(err)
	}
	data, err := loadCatalog(db)
	if err != nil {
		t.Fatal(err)
	}
	items := data.matchingCandidates(Filter{}, time.Now().UTC())
	if len(items) != 1 || items[0].DownloadID != download.ID {
		t.Fatalf("expected failed download, got %+v", items)
	}
	selection := Selection{DownloadID: download.ID, Path: target, Version: items[0].Version, Identity: "expected"}
	confirmed := make(map[uint]Selection)
	if err := includeFailedDownloads(db, []Selection{selection}, confirmed); err != nil {
		t.Fatal(err)
	}
	batch := &Batch{BatchHeader: BatchHeader{ID: "test", CreatedAt: time.Now().UTC()}}
	if err := queueConfirmedDatasets(db, batch, Filter{}, confirmed); err != nil {
		t.Fatal(err)
	}
	if len(batch.Items) != 1 {
		t.Fatalf("failed download was not queued: %+v", batch)
	}
	rows, err := lockDatasets(db, []string{target})
	if err != nil {
		t.Fatal(err)
	}
	var item model.Dataset
	if err := db.Unscoped().First(&item, batch.Items[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := beginDeletion(db, &item, rows, &snapshot{}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if op := item.ReclaimInfo.Data().Operation; !item.DeletedAt.Valid || op.State != model.DataReclaimDeleting {
		t.Fatalf("expected a soft-deleted placeholder ready for cleanup, got %+v", op)
	}
}

func TestReclaimedFailedDownloadDoesNotReappear(t *testing.T) {
	db := reclaimTestDatabase(t)
	const target = "shared/Models/org/item"
	download := model.ModelDownload{
		Name: "org/item", Category: model.DownloadCategoryModel, Path: target, Status: model.ModelDownloadStatusFailed,
	}
	if err := db.Create(&download).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(time.Second)
	row := model.Dataset{Name: download.Name, URL: target, Type: model.DataTypeModel}
	row.DeletedAt = gorm.DeletedAt{Valid: true, Time: now}
	setReclaimInfo(&row, &model.DataReclaimInfo{Operation: &model.DataReclaimOperation{
		StorageKey: storageKey(), Path: target, State: model.DataReclaimDeleted, ReclaimedAt: &now,
	}})
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	data, err := loadCatalog(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.candidates) != 0 {
		t.Fatalf("old failed download offered again: %+v", data.candidates)
	}
}
