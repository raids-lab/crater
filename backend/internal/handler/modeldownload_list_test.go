package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
)

func TestBindModelDownloadPageQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(
		http.MethodGet,
		"/?page=2&page_size=20&search=%20llama%20&category=model&status=Ready&sort=-updatedAt,name",
		http.NoBody,
	)

	request, statuses, err := bindModelDownloadPageQuery(ctx)
	if err != nil {
		t.Fatalf("bindModelDownloadPageQuery() error = %v", err)
	}
	if request.Page != 2 || request.PageSize != 20 || request.Search != "llama" || request.Category != "model" {
		t.Fatalf("unexpected request: %+v", request)
	}
	if !reflect.DeepEqual(statuses, []string{"Ready"}) {
		t.Fatalf("statuses = %v", statuses)
	}
}

func TestModelDownloadProductionSort(t *testing.T) {
	router := newLegacyDatabaseListsRouter(t)
	(&ModelDownloadMgr{}).RegisterProtected(router.Group("/v1/model-download"))
	db := compatibilityFixtureDB(t)
	stamp := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		id      uint
		name    string
		updated time.Time
	}{
		{101, "sort-download-a", stamp},
		{102, "sort-download-a", stamp},
		{103, "sort-download-b", stamp},
		{104, "sort-download-z", stamp.Add(time.Hour)},
	} {
		if err := db.Create(&model.ModelDownload{
			Model: gorm.Model{ID: tc.id, UpdatedAt: tc.updated}, Name: tc.name, CreatorID: 1,
			Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady,
			Source: model.ModelSourceHuggingFace, Revision: fmt.Sprint(tc.id), Path: fmt.Sprintf("/tmp/sort-download-%d", tc.id),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for index, want := range []uint{104, 102, 101, 103} {
		path := fmt.Sprintf("/v1/model-download/models/downloads?sort=-updatedAt,name&search=sort-download&page_size=1&page=%d", index+1)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		var body resputil.Response[resputil.Page[struct{ ID uint }]]
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK ||
			body.Data.Total != 4 || body.Data.Page != index+1 || body.Data.PageSize != 1 ||
			len(body.Data.Items) != 1 || body.Data.Items[0].ID != want {
			t.Fatalf("page %d: got HTTP %d %s, want ID %d, decode=%v", index+1, rec.Code, rec.Body, want, err)
		}
	}
}

func TestBindModelDownloadPageQueryRejectsInvalidValues(t *testing.T) {
	tests := []string{
		"page=0&page_size=20",
		"page=-1&page_size=20",
		"page_size=201",
		"page_size=20&category=other",
		"page_size=20&status=Unknown",
		"page_size=20&sort=source",
		"page_size=20&sort=name,name",
		"page_size=20&include_summary=invalid",
	}
	for _, query := range tests {
		t.Run(query, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/?"+query, http.NoBody)
			if _, _, err := bindModelDownloadPageQuery(ctx); err == nil {
				t.Fatal("bindModelDownloadPageQuery() error = nil, want validation error")
			}
		})
	}
}

func TestModelDownloadHistoricalPageSizeRemainsCompatible(t *testing.T) {
	for _, tc := range []struct {
		query string
		size  int
		bad   bool
	}{
		{"page=2", 20, false}, {"page=2&pageSize=25", 25, false},
		{"page=2&pageSize=0", 20, false}, {"page=2&pageSize=-1", 20, false},
		{"page=2&pageSize=500", 100, false},
		{"page=2&page_size=200", 200, false},
		{"page=2&page_size=25&pageSize=25", 25, false},
		{"page=2&page_size=25&pageSize=26", 0, true},
	} {
		t.Run(tc.query, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/?"+tc.query, http.NoBody)
			request, _, err := bindModelDownloadPageQuery(ctx)
			if (err != nil) != tc.bad || (!tc.bad && request.PageSize != tc.size) {
				t.Fatalf("request=%+v err=%v; want size %d, bad=%v", request, err, tc.size, tc.bad)
			}
		})
	}
}

func TestDownloadSummarySharesPageSnapshot(t *testing.T) {
	dsn := filepath.ToSlash(filepath.Join(t.TempDir(), "downloads.db")) + "?_journal_mode=WAL"
	reader := newDatasetPageTestDB(t, dsn, nil)
	requireListSuccess(t, reader.AutoMigrate(&model.UserModelDownload{}))
	writer, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	requireListSuccess(t, err)
	pool, err := writer.DB()
	requireListSuccess(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	router := datasetPageTestRouter(2)
	(&ModelDownloadMgr{}).RegisterProtected(router.Group("/v1/model-download"))

	committed := false
	requireListSuccess(t, reader.Callback().Query().After("gorm:query").Register("test:commit_download", func(tx *gorm.DB) {
		if committed || tx.Statement.Table != "model_downloads" || tx.Error != nil {
			return
		}
		committed = true
		_ = tx.AddError(writer.Create(&model.ModelDownload{
			Name: "new model", Category: model.DownloadCategoryModel, Status: model.ModelDownloadStatusReady, CreatorID: 1,
		}).Error)
	}))

	read := func() ModelDownloadListResp {
		t.Helper()
		rec := httptest.NewRecorder()
		path := "/v1/model-download/models/downloads?page=1&page_size=1&category=model&sort=id"
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		var reply resputil.Response[ModelDownloadListResp]
		requireListSuccess(t, json.Unmarshal(rec.Body.Bytes(), &reply))
		requireListField(t, "HTTP", rec.Code, http.StatusOK)
		requireListField(t, "code", reply.Code, resputil.OK)
		requireListField(t, "items", len(reply.Data.Items), 1)
		requireListField(t, "first ID", reply.Data.Items[0].ID, uint(2))
		if reply.Data.Summary == nil {
			t.Fatal("expected embedded summary")
		}
		return reply.Data
	}
	for _, count := range []int64{1, 2} {
		page := read()
		requireListField(t, "committed", committed, true)
		requireListField(t, "total", page.Total, count)
		requireListField(t, "ready", (*page.Summary)["Ready"], count)
	}
	// A failed optional SELECT still returns the materialized page and an empty object.
	requireListSuccess(t, reader.Callback().Row().Before("gorm:row").Register("test:summary_error", func(tx *gorm.DB) {
		if _, grouped := tx.Statement.Clauses["GROUP BY"]; grouped {
			tx.Statement.Table = "missing_summary_fixture"
		}
	}))
	page := read()
	requireListField(t, "total after optional failure", page.Total, int64(2))
	requireListField(t, "empty summary", len(*page.Summary), 0)
}
