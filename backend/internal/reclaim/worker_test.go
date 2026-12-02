//go:build cgo

package reclaim

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/config"
)

func reclaimTestDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.ModelDownload{}, &model.Dataset{}); err != nil {
		t.Fatal(err)
	}
	previous := settings.Load()
	var cfg config.Config
	cfg.Storage.Prefix.Public = testSharedStorage
	cfg.Storage.Reclaim.StorageKey = testSharedStorage
	Configure(&cfg)
	t.Cleanup(func() { Configure(previous) })
	return db
}

func TestBatchItemPrefersSizeAtSubmission(t *testing.T) {
	dataset := model.Dataset{SizeBytes: 2048, UserID: 73}
	op := &model.DataReclaimOperation{State: model.DataReclaimDeleted, SizeBytes: 1024}
	setReclaimInfo(&dataset, &model.DataReclaimInfo{Operation: op})

	item := batchItem(&dataset)
	if item.SizeBytes != 1024 || item.OwnerID != 73 {
		t.Fatalf("batch item size = %d, owner = %d", item.SizeBytes, item.OwnerID)
	}
	op.SizeBytes = 0
	setReclaimInfo(&dataset, &model.DataReclaimInfo{Operation: op})
	if got := batchItem(&dataset).SizeBytes; got != 2048 {
		t.Fatalf("legacy batch item size = %d, want 2048", got)
	}
}

func TestQueuedReclaimWaitsForReadAndContinuesAfterRelease(t *testing.T) {
	db := reclaimTestDatabase(t)
	now := time.Now().UTC()
	idle := now.Add(-time.Hour)
	const target = "shared/Models/Qwen/model"
	download := model.ModelDownload{Name: "Qwen/model", Category: model.DownloadCategoryModel, Path: target,
		Status: model.ModelDownloadStatusReady, Model: gorm.Model{UpdatedAt: idle}}
	if err := db.Create(&download).Error; err != nil {
		t.Fatal(err)
	}
	row := model.Dataset{Name: download.Name, URL: target, Type: model.DataTypeModel, ReclaimIdleSince: &idle,
		Extra: datatypes.NewJSONType(model.ExtraContent{Tags: []string{"auto-download"}})}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	op := &model.DataReclaimOperation{BatchID: "read-test", StorageKey: testSharedStorage, Path: target,
		RevisionTime: row.UpdatedAt, State: model.DataReclaimQueued}
	read := model.DataReclaimReference{ID: "reader", StorageKey: testSharedStorage, ReadOnly: true}
	if err := checkOperationBeforeUse(db, op, &read, []string{target}); err != nil {
		t.Fatal(err)
	}
	setReclaimInfo(&row, &model.DataReclaimInfo{Operation: op, Uses: []model.DataReclaimReference{read}})
	if err := beginDeletion(db, &row, []model.Dataset{row}, &snapshot{}, now); err != nil {
		t.Fatal(err)
	}
	if op.State != model.DataReclaimQueued || op.Attempts != 0 || !op.NextAttemptAt.Equal(now.Add(reclaimRetryDelay)) {
		t.Fatalf("read did not defer the current batch: %+v", op)
	}

	setReclaimInfo(&row, &model.DataReclaimInfo{Operation: op})
	if err := beginDeletion(db, &row, []model.Dataset{row}, &snapshot{}, op.NextAttemptAt); err != nil {
		t.Fatal(err)
	}
	if op.State != model.DataReclaimDeleting {
		t.Fatalf("cleanup did not resume: %+v", op)
	}
	if err := checkOperationBeforeUse(db, op, &read, []string{target}); err == nil {
		t.Fatal("a new read was allowed during deletion")
	}
}

func TestQueueConfirmedDatasetsRechecksSelectionsAndOverlappingPaths(t *testing.T) {
	db := reclaimTestDatabase(t)
	now := time.Now().UTC()
	const idleDays = 30
	idle := now.AddDate(0, 0, -idleDays-1)
	var datasets []model.Dataset
	var downloads []model.ModelDownload
	for _, name := range []string{"Qwen/free", "Qwen/with-entry", "Qwen/with-download", "Qwen/redownloaded", "Qwen/changed-path"} {
		relative := testSharedStorage + "/Models/" + name
		datasets = append(datasets, model.Dataset{
			Name: name, URL: relative, Type: model.DataTypeModel, ReclaimIdleSince: &idle,
			Extra: datatypes.NewJSONType(model.ExtraContent{Tags: []string{"auto-download"}}),
		})
		downloads = append(downloads, model.ModelDownload{
			Name: name, Path: relative, Category: model.DownloadCategoryModel,
			Status: model.ModelDownloadStatusReady, Model: gorm.Model{UpdatedAt: idle},
		})
	}
	if err := db.Create(&datasets).Error; err != nil {
		t.Fatal(err)
	}
	child := model.Dataset{Name: "registered child", URL: datasets[1].URL + "/child", Type: model.DataTypeShareFile}
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	downloads = append(downloads,
		model.ModelDownload{Name: "Qwen/child-download", Path: datasets[2].URL + "/child", Status: model.ModelDownloadStatusDownloading},
		model.ModelDownload{Name: "Qwen/free-sibling", Path: datasets[0].URL + "-sibling", Status: model.ModelDownloadStatusDownloading},
	)
	if err := db.Create(&downloads).Error; err != nil {
		t.Fatal(err)
	}
	confirmed := make(map[uint]Selection, len(datasets))
	for i := range datasets {
		row := &datasets[i]
		confirmed[row.ID] = Selection{DatasetID: row.ID, Path: row.URL, Version: resourceVersion(row, &downloads[i])}
	}

	// 同一 Dataset ID 和目录已完成重新下载，但 Dataset 元数据尚未同步。
	if err := db.Model(&downloads[3]).UpdateColumn("updated_at", idle.Add(time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	changedPath := confirmed[datasets[4].ID]
	changedPath.Path += "-old"
	confirmed[changedPath.DatasetID] = changedPath

	batch := Batch{BatchHeader: BatchHeader{ID: "selected", CreatedAt: now}}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return queueConfirmedDatasets(tx, &batch, Filter{Days: idleDays}, confirmed)
	}); err != nil {
		t.Fatal(err)
	}
	if len(batch.Items) != 1 || batch.Items[0].ID != datasets[0].ID {
		t.Fatalf("queued items = %+v, want only %s", batch.Items, datasets[0].Name)
	}
	if _, err := findOperation(db, testSharedStorage, batch.ID, datasets[0].ID, model.DataReclaimQueued); err != nil {
		t.Fatalf("queued operation was not saved: %v", err)
	}
}

func TestQueueDatasetPreservesCompletedBatch(t *testing.T) {
	db := reclaimTestDatabase(t)
	now := time.Now().UTC()
	idle := now.AddDate(0, 0, -31)
	const path = "shared/Models/Qwen/model"
	row := model.Dataset{Name: "Qwen/model", URL: path, Type: model.DataTypeModel, ReclaimIdleSince: &idle}
	old := model.DataReclaimOperation{
		BatchID: "first", StorageKey: testSharedStorage, UserID: 1, Path: path,
		State: model.DataReclaimDeleted, CreatedAt: idle, SizeBytes: 1024, Attempts: 2, ReclaimedAt: &idle,
	}
	setReclaimInfo(&row, &model.DataReclaimInfo{Operation: &old})
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	candidate := Candidate{Path: path, revision: row.UpdatedAt, SizeBytes: 2048}
	batch := BatchHeader{ID: "second", UserID: 2, CreatedAt: now}
	if !queueDataset(&row, &candidate, &batch, 30) {
		t.Fatal("failed to queue resource again")
	}
	if err := saveOperation(db, &row); err != nil {
		t.Fatal(err)
	}

	latest, err := findOperation(db, testSharedStorage, batch.ID, row.ID, model.DataReclaimQueued)
	if err != nil {
		t.Fatal(err)
	}
	info := latest.ReclaimInfo.Data()
	if !reflect.DeepEqual(info.History, []model.DataReclaimOperation{old}) {
		t.Fatalf("archived operations = %+v, want %+v", info.History, old)
	}
	if info.Operation.SizeBytes != candidate.SizeBytes || info.Operation.ReclaimedAt == nil ||
		!info.Operation.ReclaimedAt.Equal(idle) {
		t.Fatalf("new operation lost its size or previous cleanup time: %+v", info.Operation)
	}
	if _, err := findOperation(db, testSharedStorage, old.BatchID, row.ID, model.DataReclaimDeleted); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("archived operation unexpectedly matched worker query: %v", err)
	}
}

func TestAssociatedUsersPreviewDeduplicatesAndSkipsDeletedLinks(t *testing.T) {
	db := reclaimTestDatabase(t)
	users := setupAssociatedUserLinks(t, db)
	candidates := [...]Candidate{{DatasetIDs: []uint{1, 2}}, {DatasetIDs: []uint{3}}}
	if err := attachAssociatedUsers(db, candidates[:]); err != nil {
		t.Fatal(err)
	}
	linked, empty := &candidates[0], &candidates[1]
	preview := linked.AssociatedUsers
	if len(preview) != 4 || linked.AssociatedUserCount != 5 {
		t.Fatalf("preview = %v, total = %d", preview, linked.AssociatedUserCount)
	}
	for i, user := range preview {
		if user.Username != users[i].Name || user.Nickname != users[i].Nickname {
			t.Fatalf("user %d = %+v, want %s (%s)", i, user, users[i].Name, users[i].Nickname)
		}
	}
	if empty.AssociatedUserCount != 0 || len(empty.AssociatedUsers) != 0 || empty.AssociatedUsers == nil {
		t.Fatalf("empty candidate users = %#v", empty.AssociatedUsers)
	}
}

func setupAssociatedUserLinks(t *testing.T, db *gorm.DB) []model.User {
	t.Helper()
	if err := db.AutoMigrate(&model.UserDataset{}); err != nil {
		t.Fatal(err)
	}
	users := make([]model.User, 7)
	for i := range users {
		name := fmt.Sprintf("user%d", i+1)
		users[i] = model.User{Name: name, Space: name, Nickname: name + "-nickname"}
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	links := []model.UserDataset{
		{DatasetID: 1, UserID: users[0].ID}, {DatasetID: 2, UserID: users[0].ID},
		{DatasetID: 1, UserID: users[1].ID}, {DatasetID: 1, UserID: users[2].ID},
		{DatasetID: 1, UserID: users[3].ID}, {DatasetID: 2, UserID: users[4].ID},
		{DatasetID: 2, UserID: users[5].ID}, {DatasetID: 2, UserID: users[6].ID},
	}
	for _, link := range links {
		if err := db.Create(&link).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Where("dataset_id = ? AND user_id = ?", 2, users[5].ID).Delete(&model.UserDataset{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&users[6]).Error; err != nil {
		t.Fatal(err)
	}
	return users
}

//nolint:gocyclo // Each scenario checks the operation, invalidated downloads, and stale batch lookup together.
func TestBeginDeletionProtectsBusyResourcesAndInvalidatesDownloadHistory(t *testing.T) {
	for _, scenario := range []struct {
		name            string
		occupiedPath    string
		downloadChanged bool
	}{
		{name: "idle"},
		{name: "parent is occupied", occupiedPath: "shared/Models/Qwen"},
		{name: "new download version", downloadChanged: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			db := reclaimTestDatabase(t)
			const repository = "public/Models/Qwen/model"
			const physical = "shared/Models/Qwen/model"
			const sibling = "public/Models/Qwen/model2"
			now := time.Now().UTC()
			idleSince := now.AddDate(0, 0, -31)
			records := []model.ModelDownload{
				{Name: "Qwen/model", Revision: "latest", Category: model.DownloadCategoryModel, Path: repository, Status: model.ModelDownloadStatusReady, Model: gorm.Model{UpdatedAt: idleSince}},
				{Name: "Qwen/model", Revision: "old", Category: model.DownloadCategoryModel, Path: physical, Status: model.ModelDownloadStatusReady, Model: gorm.Model{UpdatedAt: idleSince}},
				{Name: "Qwen/model2", Category: model.DownloadCategoryModel, Path: sibling, Status: model.ModelDownloadStatusReady},
			}
			for i := range records {
				records[i].JobName = fmt.Sprintf("completed-download-%d", i)
			}
			if err := db.Create(&records).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Delete(&records[1]).Error; err != nil {
				t.Fatal(err)
			}
			row := model.Dataset{
				Name: "Qwen/model", URL: physical, Type: model.DataTypeModel, ReclaimIdleSince: &idleSince,
				Extra: datatypes.NewJSONType(model.ExtraContent{Tags: []string{"auto-download"}}),
			}
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Delete(&row).Error; err != nil {
				t.Fatal(err)
			}
			op := &model.DataReclaimOperation{BatchID: "latest", StorageKey: testSharedStorage, Path: physical,
				RevisionTime: row.UpdatedAt, ResourceVersion: resourceVersion(&row, &records[1]), State: model.DataReclaimQueued, IdleDays: 30}
			if scenario.downloadChanged {
				if err := db.Model(&records[0]).UpdateColumn("updated_at", idleSince.Add(time.Second)).Error; err != nil {
					t.Fatal(err)
				}
			}
			setReclaimInfo(&row, &model.DataReclaimInfo{Operation: op})
			if err := saveOperation(db, &row); err != nil {
				t.Fatal(err)
			}
			observed := &snapshot{}
			if scenario.occupiedPath != "" {
				observed.paths.add(scenario.occupiedPath)
			}
			err := db.Transaction(func(tx *gorm.DB) error {
				if err := beginDeletion(tx, &row, []model.Dataset{row}, observed, now); err != nil {
					return err
				}
				return saveOperation(tx, &row)
			})
			if err != nil {
				t.Fatal(err)
			}
			var persisted []model.ModelDownload
			if err := db.Unscoped().Order("id").Find(&persisted).Error; err != nil {
				t.Fatal(err)
			}
			wantState, wantDownload := model.DataReclaimDeleting, model.ModelDownloadStatusFailed
			if scenario.occupiedPath != "" || scenario.downloadChanged {
				wantState, wantDownload = model.DataReclaimSkipped, model.ModelDownloadStatusReady
			}
			if op.State != wantState || persisted[0].Status != wantDownload || persisted[1].Status != wantDownload ||
				!persisted[1].DeletedAt.Valid || persisted[2].Status != model.ModelDownloadStatusReady {
				t.Fatalf("unexpected reclaim state: %s and download results: %+v", op.State, persisted)
			}
			for i := range persisted {
				wantJob := records[i].JobName
				if persisted[i].Status == model.ModelDownloadStatusFailed {
					wantJob = ""
				}
				if persisted[i].JobName != wantJob {
					t.Fatalf("record %d job = %q, want %q", i, persisted[i].JobName, wantJob)
				}
			}
			if _, err := findOperation(db, testSharedStorage, "previous", row.ID, wantState); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("stale batch matched the current operation: %v", err)
			}
			if _, err := findOperation(db, testSharedStorage, "latest", row.ID, wantState); err != nil {
				t.Fatalf("current operation not found: %v", err)
			}
		})
	}
}

func TestReleaseOnlyStartsIdleClockAfterLastUse(t *testing.T) {
	db := reclaimTestDatabase(t)
	row := model.Dataset{Name: "Qwen/model", URL: "shared/Models/Qwen/model", Type: model.DataTypeModel}
	setReclaimInfo(&row, &model.DataReclaimInfo{Uses: []model.DataReclaimReference{
		{ID: "first", StorageKey: testSharedStorage, Kind: volcanoJobKind}, {ID: "last", StorageKey: testSharedStorage, Kind: imageBuildJobKind},
	}})
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	load := func() model.Dataset {
		t.Helper()
		var fresh model.Dataset
		if err := db.First(&fresh, row.ID).Error; err != nil {
			t.Fatal(err)
		}
		return fresh
	}
	for _, id := range []string{"first", "last", "last"} {
		fresh := load()
		if err := updateUses(db.WithContext(context.Background()), []model.Dataset{fresh}, testSharedStorage,
			func(use model.DataReclaimReference) (bool, bool) { return use.ID == id, false }); err != nil {
			t.Fatal(err)
		}
		after := load()
		switch {
		case id == "first" && (len(after.ReclaimInfo.Data().Uses) != 1 || after.ReclaimIdleSince != nil):
			t.Fatal("released a dataset with another active use")
		case id == "last" && (len(after.ReclaimInfo.Data().Uses) != 0 || after.ReclaimIdleSince == nil):
			t.Fatal("last release did not start the idle clock")
		case fresh.ReclaimIdleSince != nil && !after.ReclaimIdleSince.Equal(*fresh.ReclaimIdleSince):
			t.Fatal("duplicate release restarted the idle clock")
		}
	}
}

//nolint:gocyclo // The regression test exercises both release sequences with persisted timestamps.
func TestFileReleasePreservesIdleClockWhileWorkloadReleaseRestartsIt(t *testing.T) {
	db := reclaimTestDatabase(t)
	idle := time.Now().UTC().Add(-48 * time.Hour)
	row := model.Dataset{Name: "Qwen/files", URL: "shared/Models/Qwen/files", Type: model.DataTypeModel, ReclaimIdleSince: &idle}
	setReclaimInfo(&row, &model.DataReclaimInfo{
		IdleStorageKey: testSharedStorage,
		Uses:           []model.DataReclaimReference{{ID: "file", StorageKey: testSharedStorage}},
	})
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := updateUses(db, []model.Dataset{row}, testSharedStorage, func(use model.DataReclaimReference) (bool, bool) {
		return use.ID == "file", false
	}); err != nil {
		t.Fatal(err)
	}
	var fresh model.Dataset
	if err := db.First(&fresh, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if fresh.ReclaimIdleSince == nil || !fresh.ReclaimIdleSince.Equal(idle) || len(fresh.ReclaimInfo.Data().Uses) != 0 {
		t.Fatal("a file request reset the idle clock")
	}

	setReclaimInfo(&fresh, &model.DataReclaimInfo{Uses: []model.DataReclaimReference{
		{ID: "job", StorageKey: testSharedStorage, Kind: "VolcanoJob"}, {ID: "file", StorageKey: testSharedStorage},
	}})
	fresh.ReclaimIdleSince = nil
	if err := saveDatasetReclaim(db, []model.Dataset{fresh}); err != nil {
		t.Fatal(err)
	}
	if err := updateUses(db, []model.Dataset{fresh}, testSharedStorage, func(use model.DataReclaimReference) (bool, bool) {
		return use.ID == "job", false
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&fresh, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if fresh.ReclaimIdleSince == nil || fresh.ReclaimIdleSince.Before(time.Now().Add(-time.Minute)) ||
		len(fresh.ReclaimInfo.Data().Uses) != 1 {
		t.Fatal("last workload release did not restart the idle clock during a file request")
	}

	created := model.Dataset{Name: "Qwen/new", URL: "shared/Models/Qwen/new", Type: model.DataTypeModel}
	if err := db.Create(&created).Error; err != nil {
		t.Fatal(err)
	}
	if created.ReclaimIdleSince == nil || !created.ReclaimIdleSince.Equal(created.CreatedAt) {
		t.Fatal("a new Dataset should start its idle clock at creation")
	}
}

func TestEmptyDatasetURLDoesNotProtectOtherResources(t *testing.T) {
	db := reclaimTestDatabase(t)
	idle := time.Now().UTC().Add(-time.Hour)
	download := model.ModelDownload{
		Name: "Qwen/free-model", Path: "public/Models/Qwen/free-model",
		Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady,
		Model: gorm.Model{UpdatedAt: idle},
	}
	if err := db.Create(&download).Error; err != nil {
		t.Fatal(err)
	}
	normal := model.Dataset{
		Model: gorm.Model{ID: 1}, Name: download.Name, Type: model.DataTypeModel,
		URL: "shared/Models/Qwen/free-model", ReclaimIdleSince: &idle,
		Extra: datatypes.NewJSONType(model.ExtraContent{Tags: []string{"auto-download"}}),
	}
	for _, raw := range []string{"", " ", "/", "./", string(rune(92))} {
		for _, deleted := range []bool{false, true} {
			bad := model.Dataset{Model: gorm.Model{ID: 26}, Name: "data", URL: raw, Type: model.DataTypeDataset}
			if deleted {
				bad.DeletedAt = gorm.DeletedAt{Time: idle, Valid: true}
			}
			setReclaimInfo(&bad, &model.DataReclaimInfo{Uses: []model.DataReclaimReference{
				{ID: "old", StorageKey: testSharedStorage, Kind: "Pod", Name: "old-pod", Confirmed: true},
			}})
			data, err := catalogForRows(db, []model.Dataset{normal, bad})
			if err != nil {
				t.Fatal(err)
			}
			items := data.matchingCandidates(Filter{Days: 0}, time.Now().UTC())
			if len(items) != 1 || items[0].DatasetID != normal.ID {
				t.Fatalf("empty URL %q (deleted=%t) hid a valid candidate: %+v", raw, deleted, items)
			}
		}
	}
}
