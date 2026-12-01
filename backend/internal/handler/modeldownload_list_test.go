package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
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
