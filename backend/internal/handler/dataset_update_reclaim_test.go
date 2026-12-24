package handler

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/pkg/config"
)

func TestUpdateDatasetWithReclaim(t *testing.T) {
	const storageKey = "dataset-update-test"
	cfg := *config.GetConfig()
	cfg.Storage.Reclaim.Enabled = true
	cfg.Storage.Reclaim.StorageKey = storageKey
	reclaim.Configure(&cfg)
	t.Cleanup(func() { reclaim.Configure(nil) })

	publicModels := path.Join(cfg.Storage.Prefix.Public, "Models")
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *gorm.DB, *model.Dataset)
	}{
		{"target is being reclaimed", func(t *testing.T, db *gorm.DB, dataset *model.Dataset) {
			target := createDatasetUpdateReclaimTarget(t, db, storageKey, path.Join(publicModels, "deleting"), model.DataReclaimDeleting)
			requestDatasetUpdate(t, dataset.ID, "changed", "public/Models/deleting", http.StatusConflict, "Resource cleanup is in progress")
			assertDatasetUpdateRegistration(t, db, dataset, dataset.URL, dataset.Describe)
			assertDatasetUpdateReclaimState(t, db, target, model.DataReclaimDeleting)
		}},
		{"concurrent move wins", func(t *testing.T, db *gorm.DB, dataset *model.Dataset) {
			newPath := path.Join(publicModels, "other-editor")
			moved := false
			// The handler has read the old URL. Move the row on a separate connection before the guard locks it.
			requireListSuccess(t, db.Callback().Query().Before("gorm:query").Register("dataset_test:move_before_lock", func(tx *gorm.DB) {
				if _, locking := tx.Statement.Clauses["FOR"]; locking && !moved {
					moved = true
					requireListSuccess(t, db.Model(dataset).UpdateColumn("url", newPath).Error)
				}
			}))
			requestDatasetUpdate(t, dataset.ID, "changed", "public/Models/destination", http.StatusConflict, "Dataset registration changed")
			requireListField(t, "concurrent move ran", moved, true)
			assertDatasetUpdateRegistration(t, db, dataset, newPath, dataset.Describe)
		}},
		{"database write failure releases the guard", func(t *testing.T, db *gorm.DB, dataset *model.Dataset) {
			target := createDatasetUpdateReclaimTarget(t, db, storageKey, path.Join(publicModels, "destination"), model.DataReclaimQueued)
			// The handler writes name=changed. Force that write to fail after the guard commits.
			requireListSuccess(t, db.Model(target).UpdateColumn("name", "changed").Error)
			requireListSuccess(t, db.Exec("CREATE UNIQUE INDEX dataset_update_test_name ON datasets (name)").Error)
			requestDatasetUpdate(t, dataset.ID, "changed", "public/Models/destination", http.StatusInternalServerError, "failed to update dataset")
			assertDatasetUpdateRegistration(t, db, dataset, dataset.URL, dataset.Describe)
			// Cancellation shows that the guard ran; no remaining references shows that it was released.
			assertDatasetUpdateReclaimState(t, db, target, model.DataReclaimCancelled)
		}},
		{"repository URL can be omitted, cleared or replaced", testDatasetUpdateRepositoryURL},
		{"idle clock follows the registered directory", testDatasetUpdateIdleClock},
		{"legacy collection root can be edited and moved", func(t *testing.T, db *gorm.DB, dataset *model.Dataset) {
			requireListSuccess(t, db.Model(dataset).UpdateColumn("url", publicModels).Error)
			target := createDatasetUpdateReclaimTarget(t, db, storageKey, path.Join(publicModels, "destination"), model.DataReclaimQueued)
			requestDatasetUpdate(t, dataset.ID, "updated description", "", http.StatusOK, "")
			assertDatasetUpdateRegistration(t, db, dataset, publicModels, "updated description")
			assertDatasetUpdateReclaimState(t, db, target, model.DataReclaimQueued)

			requestDatasetUpdate(t, dataset.ID, "moved description", "public/Models/destination", http.StatusOK, "")
			assertDatasetUpdateRegistration(t, db, dataset, filepath.FromSlash(target.URL), "moved description")
			assertDatasetUpdateReclaimState(t, db, target, model.DataReclaimCancelled)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openDatasetUpdateReclaimTestDB(t)
			dataset := model.Dataset{Name: "original", URL: path.Join(publicModels, "original"), Describe: "original description", UserID: 1}
			requireListSuccess(t, db.Create(&dataset).Error)
			tc.run(t, db, &dataset)
		})
	}
}

func testDatasetUpdateIdleClock(t *testing.T, db *gorm.DB, dataset *model.Dataset) {
	t.Helper()
	idle := time.Now().UTC().AddDate(0, 0, -60).Truncate(time.Second)
	original := path.Join(config.GetConfig().Storage.Prefix.Public, "Models", "org", "original")
	requireListSuccess(t, db.Model(dataset).UpdateColumns(map[string]any{
		"url": "/" + original + "/", "reclaim_idle_since": idle,
	}).Error)

	for _, selected := range []string{"", "public/Models/org/original"} {
		requestDatasetUpdate(t, dataset.ID, "updated description", selected, http.StatusOK, "")
		var saved model.Dataset
		requireListSuccess(t, db.First(&saved, dataset.ID).Error)
		if saved.ReclaimIdleSince == nil || !saved.ReclaimIdleSince.Equal(idle) {
			t.Fatalf("editing the same directory reset its idle clock to %v", saved.ReclaimIdleSince)
		}
	}

	before := time.Now().UTC().Truncate(time.Microsecond)
	requestDatasetUpdate(t, dataset.ID, "moved description", "public/Models/org/new", http.StatusOK, "")
	var moved model.Dataset
	requireListSuccess(t, db.First(&moved, dataset.ID).Error)
	requireListField(t, "new directory", moved.URL, filepath.Join(path.Dir(original), "new"))
	if moved.ReclaimIdleSince == nil || moved.ReclaimIdleSince.Before(before) || moved.ReclaimIdleSince.After(time.Now()) {
		t.Fatalf("expected idle clock to start at the move, got %v", moved.ReclaimIdleSince)
	}
}

func testDatasetUpdateRepositoryURL(t *testing.T, db *gorm.DB, dataset *model.Dataset) {
	t.Helper()
	original := "https://example.com/original"
	const replacement = "https://example.com/replacement"
	dataset.Extra = datatypes.NewJSONType(model.ExtraContent{WebURL: &original})
	requireListSuccess(t, db.Model(dataset).UpdateColumn("extra", dataset.Extra).Error)
	for _, tc := range []struct {
		name, webURLJSON, want string
	}{
		{name: "omitted", want: original},
		{name: "null", webURLJSON: "null", want: original},
		{name: "empty", webURLJSON: `""`},
		{name: "replacement", webURLJSON: fmt.Sprintf("%q", replacement), want: replacement},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"datasetID":%d,"name":"original","describe":"updated"`, dataset.ID)
			if tc.webURLJSON != "" {
				body += `,"weburl":` + tc.webURLJSON
			}
			assertDatasetUpdateResponse(t, body+"}", http.StatusOK, "")
			var saved model.Dataset
			requireListSuccess(t, db.First(&saved, dataset.ID).Error)
			webURL := saved.Extra.Data().WebURL
			if webURL == nil {
				t.Fatal("repository URL is missing")
			}
			requireListField(t, "repository URL", *webURL, tc.want)
		})
	}
}

func openDatasetUpdateReclaimTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dialector := sqlite.Open(filepath.Join(t.TempDir(), "reclaim.db"))
	if dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN"); dsn != "" {
		admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatal("open isolated PostgreSQL test database failed")
		}
		adminPool, err := admin.DB()
		requireListSuccess(t, err)
		t.Cleanup(func() { _ = adminPool.Close() })
		schema := fmt.Sprintf("dataset_update_reclaim_%d", time.Now().UnixNano())
		requireListSuccess(t, admin.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() {
			if err := admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
				t.Error(err)
			}
		})
		if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
			connURL, err := url.Parse(dsn)
			if err != nil {
				t.Fatal("invalid PostgreSQL test URL")
			}
			values := connURL.Query()
			values.Set("search_path", schema)
			connURL.RawQuery = values.Encode()
			dsn = connURL.String()
		} else {
			dsn += " search_path=" + schema
		}
		dialector = postgres.Open(dsn)
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	if err != nil {
		t.Fatal("open dataset update test database failed")
	}
	sqlDB, err := db.DB()
	requireListSuccess(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	requireListSuccess(t, db.AutoMigrate(&model.User{}, &model.Dataset{}, &model.OperationLog{}))
	requireListSuccess(t, db.Create(&model.User{Name: "alice", Space: "alice", Role: model.RoleUser, Status: model.StatusActive}).Error)
	query.SetDefault(db)
	return db
}

func createDatasetUpdateReclaimTarget(t *testing.T, db *gorm.DB, storageKey, location string, state model.DataReclaimState) *model.Dataset {
	t.Helper()
	target := model.Dataset{
		Name: "target", URL: location, UserID: 1,
		ReclaimInfo: datatypes.NewJSONType(model.DataReclaimInfo{
			Operation: &model.DataReclaimOperation{StorageKey: storageKey, State: state, Path: location},
		}),
	}
	requireListSuccess(t, db.Create(&target).Error)
	return &target
}

func requestDatasetUpdate(t *testing.T, id uint, description, selectedPath string, wantStatus int, wantMessage string) {
	t.Helper()
	body := fmt.Sprintf(`{"datasetID":%d,"name":"changed","describe":%q`, id, description)
	if selectedPath != "" {
		body += fmt.Sprintf(`,"selectedUrl":%q`, selectedPath)
	}
	assertDatasetUpdateResponse(t, body+"}", wantStatus, wantMessage)
}

func assertDatasetUpdateResponse(t *testing.T, body string, wantStatus int, wantMessage string) {
	t.Helper()
	response := httptest.NewRecorder()
	datasetPageTestRouter(2).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/dataset/update", strings.NewReader(body)))
	if response.Code != wantStatus || !strings.Contains(response.Body.String(), wantMessage) {
		t.Fatalf("dataset update returned HTTP %d with %s, want HTTP %d containing %q", response.Code, response.Body, wantStatus, wantMessage)
	}
}

func assertDatasetUpdateRegistration(t *testing.T, db *gorm.DB, before *model.Dataset, wantPath, wantDescription string) {
	t.Helper()
	var saved model.Dataset
	requireListSuccess(t, db.First(&saved, before.ID).Error)
	requireListField(t, "registered path", saved.URL, wantPath)
	requireListField(t, "description", saved.Describe, wantDescription)
	requireListField(t, "temporary reservations on source", len(saved.ReclaimInfo.Data().Uses), 0)
}

func assertDatasetUpdateReclaimState(t *testing.T, db *gorm.DB, target *model.Dataset, state model.DataReclaimState) {
	t.Helper()
	var saved model.Dataset
	requireListSuccess(t, db.First(&saved, target.ID).Error)
	info := saved.ReclaimInfo.Data()
	if info.Operation == nil {
		t.Fatal("missing reclaim operation")
	}
	requireListField(t, "reclaim state", info.Operation.State, state)
	requireListField(t, "temporary reservations on target", len(info.Uses), 0)
}
