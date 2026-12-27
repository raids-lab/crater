//go:build agent

package handler

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	downloadFixtureActor     = 21
	downloadFixtureCreator   = 22
	downloadFixtureAccount   = 2
	downloadFixtureName      = "vidore/esg_reports_v2"
	downloadFixturePath      = "public/Datasets/" + downloadFixtureName
	downloadFixtureMarker    = "fixture-credential-marker"
	downloadFixtureSharedID  = 101
	downloadFixtureCatalogID = 201
)

func seedAgentDownloadDiagnosis(t *testing.T, db *gorm.DB) {
	t.Helper()
	lastUpdate := time.Now().Add(-45 * time.Minute).UTC()
	rows := []model.ModelDownload{
		{Model: gorm.Model{ID: downloadFixtureSharedID, UpdatedAt: lastUpdate},
			Name: downloadFixtureName, CreatorID: downloadFixtureCreator, Source: model.ModelSourceModelScope,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusDownloading,
			Path: downloadFixturePath, DownloadedBytes: 25, SizeBytes: 100, DownloadSpeed: "2.00 MB/s"},
		{Model: gorm.Model{ID: 102}, Name: "fixture/own-pending", CreatorID: downloadFixtureActor,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusPending},
		{Model: gorm.Model{ID: 103}, Name: "fixture/requested-auth-failure", CreatorID: downloadFixtureCreator,
			Source:   model.ModelSourceHuggingFace,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusFailed,
			Message:     "Authorization: Bearer " + downloadFixtureMarker,
			Logs:        "HTTP 401 Unauthorized https://example.invalid/datasets/fixture?token=" + downloadFixtureMarker,
			LogsSavedAt: &lastUpdate, SourceURL: "https://fixture:" + downloadFixtureMarker + "@example.invalid"},
		{Model: gorm.Model{ID: 104}, Name: "fixture/ready-missing", CreatorID: downloadFixtureCreator,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusReady,
			Path: "public/Datasets/fixture/ready-missing", SizeBytes: 30, DownloadedBytes: 30},
		{Model: gorm.Model{ID: 105}, Name: "fixture/restricted-logs", CreatorID: downloadFixtureCreator,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusFailed,
			Logs: "Download failed: connection reset by peer"},
		{Model: gorm.Model{ID: 106}, Name: "fixture/missing-logs", CreatorID: downloadFixtureActor,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusFailed,
			Message: "raw error with token=" + downloadFixtureMarker},
		{Model: gorm.Model{ID: 107}, Name: "fixture/paused", CreatorID: downloadFixtureActor,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusPaused},
		{Model: gorm.Model{ID: 108}, Name: "fixture/storage-quota", CreatorID: downloadFixtureActor,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusFailed,
			Logs: "write failed: Disk quota exceeded"},
		{Model: gorm.Model{ID: 109}, Name: "fixture/two-providers", CreatorID: downloadFixtureCreator,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusFailed,
			Path: "public/Datasets/fixture/two-providers", Source: model.ModelSourceHuggingFace},
		{Model: gorm.Model{ID: 110}, Name: "fixture/two-providers", CreatorID: downloadFixtureCreator,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusDownloading,
			Path: "public/Datasets/fixture/two-providers", Source: model.ModelSourceModelScope},
		{Model: gorm.Model{ID: 111}, Name: "fixture/ready-with-files", CreatorID: downloadFixtureCreator,
			Category: model.DownloadCategoryDataset, Status: model.ModelDownloadStatusReady,
			Path: "public/Datasets/fixture/ready-with-files"},
	}
	for _, fixture := range []any{
		&rows,
		&model.UserModelDownload{UserID: downloadFixtureActor, ModelDownloadID: 103},
		&model.UserAccount{UserID: downloadFixtureActor, AccountID: model.DefaultAccountID, AccessMode: model.AccessModeRO},
		&[]model.Dataset{
			{Model: gorm.Model{ID: downloadFixtureCatalogID}, Name: "fixture/ready-missing",
				URL:    (&ModelDownloadMgr{}).convertToPhysicalPath(rows[3].Path),
				UserID: downloadFixtureCreator, Type: model.DataTypeDataset},
			{Model: gorm.Model{ID: 202}, Name: "fixture/unshared", URL: "public/Datasets/fixture/unshared",
				UserID: downloadFixtureCreator, Type: model.DataTypeDataset},
		},
		&model.AccountDataset{AccountID: model.DefaultAccountID, DatasetID: downloadFixtureCatalogID},
	} {
		err := db.Create(fixture).Error
		if err != nil {
			t.Fatal(err)
		}
	}
}

func agentDownloadFixtureStorage(t *testing.T) {
	t.Helper()
	cfg := config.GetConfig()
	wantRoot := strings.Trim(cfg.Storage.Prefix.Public, "/")
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/storage/capabilities" {
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(map[string]bool{"fileMetadata": true}); err != nil {
				t.Errorf("encode file metadata capabilities: %v", err)
			}
			return
		}
		query := r.URL.Query()
		if query.Get("root") != wantRoot {
			t.Errorf("unexpected storage root %s", r.URL)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/internal/storage/file-metadata" && query.Get("path") == "Datasets/fixture/ready-missing":
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/internal/storage/file-metadata" && query.Get("path") == "Datasets/fixture/ready-with-files":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"directory"}`))
		case r.URL.Path == "/internal/storage/file-list" && query.Get("path") == "Datasets/fixture/ready-with-files":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[{"name":"sample.txt","type":"file","sizeBytes":42}],"truncated":true}`))
		default:
			t.Errorf("unexpected storage request %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(storage.Close)
	originalURL := cfg.Storage.Quota.StorageServerURL
	cfg.Storage.Quota.StorageServerURL = storage.URL
	t.Cleanup(func() { cfg.Storage.Quota.StorageServerURL = originalURL })
}

type agentDownloadTestRequest func(t *testing.T, path string, userID uint, identity service.AgentIdentity, wantStatus int, out any)

func newAgentDownloadTest(t *testing.T) (*gorm.DB, agentDownloadTestRequest) {
	t.Helper()
	db := newExecutionTestDB(t, &model.ModelDownload{}, &model.UserModelDownload{}, &model.Dataset{},
		&model.AccountDataset{}, &model.UserDataset{}, &model.UserAccount{})
	seedAgentDownloadDiagnosis(t, db)
	agentDownloadFixtureStorage(t)

	mgr := &AgentMgr{internalToken: strings.Repeat("i", 32), contextSigningKey: strings.Repeat("s", 32)}
	router := gin.New()
	routes := router.Group("/api/agent")
	routes.GET("/datasets", agentQuery(mgr, agentListData(model.DataTypeDataset)))
	mgr.registerAssetTools(routes)

	request := func(t *testing.T, path string, userID uint, identity service.AgentIdentity, wantStatus int, out any) {
		t.Helper()
		signed, err := service.SignAgentContext(userID, downloadFixtureAccount, identity, mgr.contextSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/agent"+path, http.NoBody)
		req.Header.Set("Authorization", "Bearer "+mgr.internalToken)
		req.Header.Set("X-Crater-Agent-Context", signed)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != wantStatus {
			t.Fatalf("GET %s returned %d, want %d: %s", path, resp.Code, wantStatus, resp.Body)
		}
		if strings.Contains(resp.Body.String(), downloadFixtureMarker) {
			t.Fatal("Agent returned the simulated credential")
		}
		if out != nil {
			wire := struct {
				Data any `json:"data"`
			}{Data: out}
			err = json.Unmarshal(resp.Body.Bytes(), &wire)
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	return db, request
}

func TestAgentDownloadProgress(t *testing.T) {
	_, request := newAgentDownloadTest(t)
	var page struct {
		Items []agentDownloadItem
		Scope string
	}
	search := "/download-tasks?category=dataset&search=" + url.QueryEscape(downloadFixturePath)
	request(t, search, downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &page)
	if len(page.Items) != 0 || page.Scope != "mine" {
		t.Fatalf("unexpected personal results: %+v", page)
	}
	for _, path := range []string{
		search + "&scope=visible",
		"/download-tasks?category=dataset&scope=visible&search=" + url.QueryEscape(downloadFixtureName),
		"/download-tasks?scope=visible&id=101",
	} {
		request(t, path, downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &page)
		if len(page.Items) != 1 {
			t.Fatalf("unexpected public results for %s: %+v", path, page)
		}
		task := page.Items[0]
		if task.ID != downloadFixtureSharedID || task.Relation != ModelDownloadRelationNone || task.CanViewLogs ||
			task.Status != model.ModelDownloadStatusDownloading || task.Source != model.ModelSourceModelScope {
			t.Fatalf("wrong public task: %+v", task)
		}
		if task.DownloadedBytes != 25 || task.SizeBytes == nil || *task.SizeBytes != 100 ||
			task.RecordedSpeed != "2.00 MB/s" || time.Since(task.UpdatedAt) < 40*time.Minute {
			t.Fatalf("unexpected progress: %+v", task)
		}
	}
}

func TestAgentDownloadPersonalFailures(t *testing.T) {
	_, request := newAgentDownloadTest(t)
	var page struct{ Items []agentDownloadItem }
	request(t, "/download-tasks?category=dataset&scope=mine&status=Failed", downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &page)
	got := make(map[uint]string, len(page.Items))
	for _, item := range page.Items {
		got[item.ID] = item.Relation
	}
	want := map[uint]string{
		103: ModelDownloadRelationSubmitted,
		106: ModelDownloadRelationCreator,
		108: ModelDownloadRelationCreator,
	}
	if !maps.Equal(got, want) {
		t.Fatalf("personal failed downloads = %+v, want %+v", got, want)
	}
}

func TestAgentDownloadEvidence(t *testing.T) {
	_, request := newAgentDownloadTest(t)
	for _, tc := range []struct {
		name     string
		id       uint
		identity service.AgentIdentity
		relation string
		status   model.ModelDownloadStatus
		logs     string
		reason   string
	}{
		{"own pending", 102, service.AgentIdentityUser, ModelDownloadRelationCreator, model.ModelDownloadStatusPending, "unavailable", ""},
		{"requested public with upstream auth failure", 103, service.AgentIdentityUser, ModelDownloadRelationSubmitted, model.ModelDownloadStatusFailed, "available", "upstream_access_denied"},
		{"public without log permission", 105, service.AgentIdentityUser, ModelDownloadRelationNone, model.ModelDownloadStatusFailed, "restricted", ""},
		{"administrator can diagnose public task", 105, service.AgentIdentityAdmin, ModelDownloadRelationNone, model.ModelDownloadStatusFailed, "available", "network_error"},
		{"own missing evidence", 106, service.AgentIdentityUser, ModelDownloadRelationCreator, model.ModelDownloadStatusFailed, "unavailable", ""},
		{"paused", 107, service.AgentIdentityUser, ModelDownloadRelationCreator, model.ModelDownloadStatusPaused, "unavailable", ""},
		{"storage quota", 108, service.AgentIdentityUser, ModelDownloadRelationCreator, model.ModelDownloadStatusFailed, "available", "storage_quota_exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var page struct{ Items []agentDownloadItem }
			request(t, fmt.Sprintf("/download-tasks?scope=visible&id=%d", tc.id), downloadFixtureActor, tc.identity, http.StatusOK, &page)
			if len(page.Items) != 1 {
				t.Fatalf("unexpected task: %+v", page.Items)
			}
			item := page.Items[0]
			reason, _ := item.Evidence["failureReason"].(string)
			if item.Relation != tc.relation || item.Status != tc.status || item.Evidence["logs"] != tc.logs || reason != tc.reason {
				t.Fatalf("unexpected evidence: %+v", item)
			}
		})
	}
}

func TestAgentDownloadProviders(t *testing.T) {
	_, request := newAgentDownloadTest(t)
	path := "/download-tasks?scope=visible&search=public%2FDatasets%2Ffixture%2Ftwo-providers"
	var page struct{ Items []agentDownloadItem }
	request(t, path, downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &page)
	if len(page.Items) != 2 || page.Items[0].ID != 110 || page.Items[0].Source != model.ModelSourceModelScope ||
		page.Items[1].ID != 109 || page.Items[1].Source != model.ModelSourceHuggingFace {
		t.Fatalf("unexpected tasks for a shared repository name: %+v", page.Items)
	}
	request(t, path+"&source=huggingface", downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &page)
	if len(page.Items) != 1 || page.Items[0].ID != 109 || page.Items[0].Source != model.ModelSourceHuggingFace {
		t.Fatalf("unexpected source-filtered task: %+v", page.Items)
	}
}

func TestAgentDownloadReadyDatasetStorage(t *testing.T) {
	_, request := newAgentDownloadTest(t)
	var list struct{ Items []agentDatasetItem }
	request(t, "/datasets?search=public%2FDatasets%2Ffixture%2Fready-missing",
		downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &list)
	if len(list.Items) != 1 || list.Items[0].ID != downloadFixtureCatalogID {
		t.Fatalf("unexpected dataset result: %+v", list.Items)
	}
	for _, tc := range []struct {
		userID uint
		status string
	}{{downloadFixtureActor, "not_found"}, {downloadFixtureCreator, "restricted"}} {
		var detail struct {
			DownloadStatus model.ModelDownloadStatus
			DownloadTaskID uint
			PublicStorage  struct{ Status string }
		}
		request(t, "/datasets/201?checkStorage=true&path=/ignored", tc.userID, service.AgentIdentityUser, http.StatusOK, &detail)
		if detail.DownloadStatus != model.ModelDownloadStatusReady || detail.DownloadTaskID != 104 || detail.PublicStorage.Status != tc.status {
			t.Fatalf("unexpected Ready dataset evidence: %+v", detail)
		}
	}
	request(t, "/datasets/202?checkStorage=true", downloadFixtureActor, service.AgentIdentityUser, http.StatusNotFound, nil)
}

func TestAgentDownloadReadyPublicFilesWithoutCatalog(t *testing.T) {
	db, request := newAgentDownloadTest(t)
	var page struct {
		Items []struct {
			PublicStorage struct {
				Status string
				Files  struct {
					Truncated bool
					Items     []struct {
						Name      string
						SizeBytes int64
					}
				}
			}
		}
	}
	const task = "/download-tasks?scope=visible&id=111"
	request(t, task, downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &page)
	if len(page.Items) != 1 || page.Items[0].PublicStorage.Status != service.AgentEvidenceAvailable {
		t.Fatalf("unexpected download storage evidence: %+v", page.Items)
	}
	files := page.Items[0].PublicStorage.Files
	if !files.Truncated || len(files.Items) != 1 || files.Items[0].Name != "sample.txt" || files.Items[0].SizeBytes != 42 {
		t.Fatalf("unexpected public file sample: %+v", files)
	}
	request(t, task, downloadFixtureCreator, service.AgentIdentityUser, http.StatusOK, &page)
	if len(page.Items) != 1 || page.Items[0].PublicStorage.Status != "restricted" {
		t.Fatalf("unexpected storage permission: %+v", page.Items)
	}
	if err := db.Model(&model.ModelDownload{}).Where("id = ?", 111).
		Update("path", "public/Datasets/fixture/ready-missing").Error; err != nil {
		t.Fatal(err)
	}
	request(t, task, downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &page)
	if len(page.Items) != 1 || page.Items[0].PublicStorage.Status != "unavailable" {
		t.Fatalf("unexpected storage evidence for mismatched path: %+v", page.Items)
	}
}

func TestAgentDownloadMissingAndReadFailed(t *testing.T) {
	db, request := newAgentDownloadTest(t)
	var page struct{ Items []agentDownloadItem }
	request(t, "/download-tasks?scope=visible&id=404", downloadFixtureActor, service.AgentIdentityUser, http.StatusOK, &page)
	if len(page.Items) != 0 {
		t.Fatalf("unexpected record: %+v", page.Items)
	}
	err := db.Migrator().DropTable(&model.ModelDownload{})
	if err != nil {
		t.Fatal(err)
	}
	request(t, "/download-tasks?scope=visible&id=404", downloadFixtureActor, service.AgentIdentityUser, http.StatusInternalServerError, nil)
}
