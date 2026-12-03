package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func TestBindDatasetListPageQuery(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantPage   int
		wantSize   int
		wantSearch string
		wantSort   string
		wantType   model.DataType
		wantErr    bool
	}{
		{
			name:     "defaults",
			query:    "",
			wantPage: 1,
			wantSize: 10,
			wantSort: "-updatedAt",
			wantType: "",
		},
		{
			name:       "normalizes supported query",
			query:      "page=2&page_size=20&search=%E6%B5%8B%E8%AF%95&owner=mine&sort=-mountCount&type=sharefile",
			wantPage:   2,
			wantSize:   20,
			wantSearch: "测试",
			wantSort:   "-mountCount",
			wantType:   model.DataTypeShareFile,
		},
		{
			name:    "rejects unsupported sort",
			query:   "sort=name",
			wantErr: true,
		},
		{
			name:    "rejects oversized search",
			query:   "search=" + strings.Repeat("a", datasetMaxSearchRunes+1),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			context, _ := gin.CreateTestContext(httptest.NewRecorder())
			context.Request = httptest.NewRequest(http.MethodGet, "/api/v1/dataset/mydataset?"+tt.query, http.NoBody)

			got, err := bindDatasetListPageQuery(context)
			if (err != nil) != tt.wantErr {
				t.Fatalf("bindDatasetListPageQuery() error = %v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if got.Page != tt.wantPage || got.PageSize != tt.wantSize || got.Search != tt.wantSearch ||
				got.Sort != tt.wantSort || got.Type != tt.wantType {
				t.Fatalf("unexpected query: %#v", got)
			}
		})
	}
}

func TestBindAdminDatasetListPageQuery(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantPage   int
		wantSize   int
		wantSearch string
		wantSort   string
		wantTypes  []string
		wantErr    bool
	}{
		{name: "defaults", query: "", wantPage: 1, wantSize: 10, wantSort: "-updatedAt"},
		{
			name: "normalizes filters", query: "page=2&page_size=20&search=%E6%B5%8B%E8%AF%95&type=model&type=dataset&sort=-mountCount,name",
			wantPage: 2, wantSize: 20, wantSearch: "测试", wantSort: "-mountCount,name", wantTypes: []string{"model", "dataset"},
		},
		{name: "rejects unsupported type", query: "type=unknown", wantErr: true},
		{name: "rejects unsupported sort", query: "sort=owner", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			context, _ := gin.CreateTestContext(httptest.NewRecorder())
			context.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/dataset/alldataset?"+tt.query, http.NoBody)

			got, types, err := bindAdminDatasetListPageQuery(context)
			if (err != nil) != tt.wantErr {
				t.Fatalf("bindAdminDatasetListPageQuery() error = %v, wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if got.Page != tt.wantPage || got.PageSize != tt.wantSize || got.Search != tt.wantSearch || got.Sort != tt.wantSort {
				t.Fatalf("unexpected query: %#v", got)
			}
			if strings.Join(types, ",") != strings.Join(tt.wantTypes, ",") {
				t.Fatalf("types = %v, want %v", types, tt.wantTypes)
			}
		})
	}
}

func TestAdminDatasetSortClauses(t *testing.T) {
	got := adminDatasetSortClauses("-mountCount,name")
	want := []string{"mount_count DESC", "name ASC", "id DESC"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("adminDatasetSortClauses() = %v, want %v", got, want)
	}
}

func TestNormalizedOrganizationLogoKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		organization string
		repositoryID string
		want         string
	}{
		{name: "explicit organization", organization: " Qwen ", repositoryID: "ignored", want: "qwen"},
		{name: "legacy repository", repositoryID: "qwen/qwen2-0.5b", want: "qwen"},
		{name: "manual resource name", repositoryID: "qwen2-0.5b", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := normalizedOrganizationLogoKey(tt.organization, tt.repositoryID); got != tt.want {
				t.Fatalf("normalizedOrganizationLogoKey(%q, %q) = %q, want %q", tt.organization, tt.repositoryID, got, tt.want)
			}
		})
	}
}

func TestDeduplicateDatasets(t *testing.T) {
	t.Parallel()

	newerDuplicate := &model.Dataset{Name: "SKYLENAGE/SkyJM-Gen-4B", Type: model.DataTypeModel}
	newerDuplicate.ID = 92
	original := &model.Dataset{Name: "skylenage/SkyJM-Gen-4B", Type: model.DataTypeModel}
	original.ID = 91
	datasetWithSameName := &model.Dataset{Name: "SKYLENAGE/SkyJM-Gen-4B", Type: model.DataTypeDataset}
	datasetWithSameName.ID = 93

	downloadedKeys := map[string]struct{}{
		resourceMetadataKey("skylenage/skyjm-gen-4b", string(model.DataTypeModel)): {},
	}
	got := deduplicateDownloadedDatasets(
		[]*model.Dataset{newerDuplicate, original, datasetWithSameName}, downloadedKeys,
	)
	if len(got) != 2 {
		t.Fatalf("deduplicateDatasets() returned %d rows, want 2", len(got))
	}
	if got[0].ID != original.ID {
		t.Fatalf("deduplicateDatasets() kept ID %d, want canonical ID %d", got[0].ID, original.ID)
	}
	if got[1].ID != datasetWithSameName.ID {
		t.Fatalf("deduplicateDatasets() incorrectly merged different resource types")
	}
}

func TestDeduplicateDownloadedDatasetsPreservesUserResources(t *testing.T) {
	t.Parallel()

	first := &model.Dataset{Name: "experiment", Type: model.DataTypeDataset}
	first.ID = 1
	second := &model.Dataset{Name: "experiment", Type: model.DataTypeDataset}
	second.ID = 2

	got := deduplicateDownloadedDatasets([]*model.Dataset{first, second}, nil)
	if len(got) != 2 {
		t.Fatalf("deduplicateDownloadedDatasets() merged user resources, got %d rows", len(got))
	}
}

func TestUpdateDatasetStoragePath(t *testing.T) {
	prefix := config.GetConfig().Storage.Prefix
	db := newDatasetPageTestDB(t, filepath.Join(t.TempDir(), "update.db"), nil)
	requireListSuccess(t, db.AutoMigrate(&model.Account{}))
	account := model.Account{Name: "admin-team", Space: "admin-team"}
	requireListSuccess(t, db.Create(&account).Error)
	requireListSuccess(t, db.Model(&model.User{}).Where("id = ?", 2).Update("space", "admin").Error)
	// A metadata save must omit the URL column, even if it would write the same value.
	requireListSuccess(t, db.Exec(`CREATE TRIGGER reject_url_echo BEFORE UPDATE OF url ON datasets
		WHEN OLD.url = NEW.url BEGIN SELECT RAISE(ABORT, 'URL was written unnecessarily'); END`).Error)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 2, AccountID: account.ID, RolePlatform: model.RoleAdmin})
	})
	(&DatasetMgr{}).RegisterProtected(router.Group("/v1/dataset"))
	postUpdate := func(id uint, description, pathFields string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"datasetId":%d,"name":"new name","describe":%q,"tags":["tag"]%s}`, id, description, pathFields)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/dataset/update", strings.NewReader(body)))
		return recorder
	}

	userPath := prefix.User + "/alice/demo"
	accountPath := prefix.Account + "/team/demo"
	for _, tc := range []struct {
		name, stored, pathFields, wantPath string
		wantError                          bool
	}{
		{"metadata only", userPath, "", userPath, false},
		{"legacy user display", userPath, `,"url":"user/alice/demo"`, userPath, false},
		{"legacy account display", accountPath, `,"url":"/account/team/demo"`, accountPath, false},
		{"legacy stored path", "/custom/demo", `,"url":"/custom/demo"`, "/custom/demo", false},
		{"legacy picker alone preserves the path", userPath, `,"url":"user/new"`, userPath, false},
		{"different legacy physical path", userPath, `,"url":"/custom/other"`, userPath, false},
		{"selected user matching display", userPath, `,"selectedUrl":"user/alice/demo"`, prefix.User + "/admin/alice/demo", false},
		{"selected account", accountPath, `,"selectedUrl":"account/new"`, filepath.Join(prefix.Account, "admin-team", "new"), false},
		{"selected public", userPath, `,"selectedUrl":"public/new"`, filepath.Join(prefix.Public, "new"), false},
		{"selection with stale legacy detail", accountPath, `,"url":"user/alice/demo","selectedUrl":"public/new"`, filepath.Join(prefix.Public, "new"), false},
		{"invalid selection", userPath, `,"selectedUrl":"unrecognized"`, userPath, true},
		{"selecting a public collection root is blocked", userPath, `,"selectedUrl":"public/Models"`, userPath, true},
		{"metadata on a legacy collection root", path.Join(prefix.Public, "Models"), "", path.Join(prefix.Public, "Models"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := model.Dataset{Name: "original", URL: tc.stored, Describe: "original", UserID: 1}
			requireListSuccess(t, db.Create(&row).Error)
			recorder := postUpdate(row.ID, "new description", tc.pathFields)
			var response resputil.Response[json.RawMessage]
			requireListSuccess(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			if (response.Code != resputil.OK) != tc.wantError {
				t.Fatalf("unexpected update response: %s", recorder.Body.String())
			}
			var saved model.Dataset
			requireListSuccess(t, db.First(&saved, row.ID).Error)
			requireListField(t, "storage path", saved.URL, tc.wantPath)
			if tc.wantError {
				requireListField(t, "unchanged description", saved.Describe, "original")
				return
			}
			requireListField(t, "description", saved.Describe, "new description")
			requireListField(t, "name", saved.Name, "new name")
			requireListSlice(t, saved.Extra.Data().Tags, []string{"tag"})
		})
	}

	t.Run("stale legacy form preserves a subsequent move", func(t *testing.T) {
		row := model.Dataset{Name: "original", URL: userPath, Describe: "original description", UserID: 1}
		requireListSuccess(t, db.Create(&row).Error)

		for _, step := range []struct{ description, pathFields string }{
			{"first editor selected a new path", `,"selectedUrl":"public/new"`},
			{"old form saved its description", `,"url":"user/alice/demo"`},
		} {
			recorder := postUpdate(row.ID, step.description, step.pathFields)
			requireListField(t, "HTTP status", recorder.Code, http.StatusOK)
			var response resputil.Response[json.RawMessage]
			requireListSuccess(t, json.Unmarshal(recorder.Body.Bytes(), &response))
			requireListField(t, "business code", response.Code, resputil.OK)
			var saved model.Dataset
			requireListSuccess(t, db.First(&saved, row.ID).Error)
			requireListField(t, "description", saved.Describe, step.description)
			requireListField(t, "storage path", saved.URL, filepath.Join(prefix.Public, "new"))
		}
	})

	t.Run("failed metadata write preserves the entire registration", func(t *testing.T) {
		row := model.Dataset{Name: "original", URL: userPath, Describe: "original description", UserID: 1}
		requireListSuccess(t, db.Create(&row).Error)
		requireListSuccess(t, db.Exec(`CREATE TRIGGER reject_metadata BEFORE UPDATE OF extra ON datasets
			BEGIN SELECT RAISE(ABORT, 'metadata write failed'); END`).Error)

		// The original handler had already committed the new path when its last write failed.
		recorder := postUpdate(row.ID, "changed", `,"selectedUrl":"user/new"`)
		requireListField(t, "HTTP status", recorder.Code, http.StatusInternalServerError)

		var saved model.Dataset
		requireListSuccess(t, db.First(&saved, row.ID).Error)
		requireListField(t, "name", saved.Name, row.Name)
		requireListField(t, "description", saved.Describe, row.Describe)
		requireListField(t, "storage path", saved.URL, row.URL)
	})
}

func TestDatasetUpdateReclaimPaths(t *testing.T) {
	public := config.GetConfig().Storage.Prefix.Public
	repository := path.Join(public, "Models", "org", "repo")
	const destination = "users/editor/new"
	for _, tc := range []struct {
		name, current, selected string
		want                    []string
	}{
		{"metadata on a legacy public root", public, "", nil},
		{"metadata on a legacy model collection", path.Join(public, "Models"), "", nil},
		{"metadata on a legacy dataset collection", path.Join(public, "Datasets"), "", nil},
		{"metadata in a model subdirectory", path.Join(public, "Models", "registered"), "", []string{path.Join(public, "Models", "registered")}},
		{"move away from a legacy collection", path.Join(public, "Models"), "users/editor/new", []string{path.Join(public, "Models"), "users/editor/new"}},
		{"explicit move", "accounts/team/current", "public/Datasets/selected", []string{"accounts/team/current", "public/Datasets/selected"}},
		{"move from repository with trailing space", repository + " ", destination, []string{repository + " ", destination}},
		{"move from repository without trailing space", repository, destination, []string{repository, destination}},
		{"missing legacy path", " ", "", nil},
		{"move from whitespace-only legacy path", " \t ", destination, []string{destination}},
		{"move from invalid legacy path", "invalid:path", "public/Datasets/selected", []string{"public/Datasets/selected"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireListSlice(t, datasetUpdateReclaimPaths(tc.current, tc.selected), tc.want)
		})
	}
}
