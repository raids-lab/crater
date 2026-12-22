// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package handler

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func newDatasetPageTestRouter(t *testing.T, visibleIDs []uint) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	newDatasetPageTestDB(t, "file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared", visibleIDs)
	return datasetPageTestRouter(2)
}

func newDatasetPageTestDB(t *testing.T, dsn string, visibleIDs []uint) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open dataset page test database: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Dataset{}, &model.ModelDownload{}, &model.UserDataset{}, &model.AccountDataset{}); err != nil {
		t.Fatalf("migrate dataset page test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get dataset page test database: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	query.SetDefault(db)
	users := []model.User{
		{Model: gorm.Model{ID: 1}, Name: "alice", Space: "/tmp/dataset-page-alice", Role: model.RoleUser, Status: model.StatusActive},
		{Model: gorm.Model{ID: 2}, Name: "bob", Space: "/tmp/dataset-page-bob", Role: model.RoleUser, Status: model.StatusActive},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatalf("create dataset page users: %v", err)
	}
	createdAt := time.Date(2026, time.October, 14, 0, 0, 0, 0, time.UTC)
	datasets := []model.Dataset{
		{Model: gorm.Model{ID: 1, CreatedAt: createdAt}, Name: "Repo", Type: model.DataTypeDataset, UserID: 1},
		{Model: gorm.Model{ID: 2, CreatedAt: createdAt}, Name: "Repo", Describe: "duplicate-only", Type: model.DataTypeDataset, UserID: 2},
		{Model: gorm.Model{ID: 3, CreatedAt: createdAt}, Name: "Other", Type: model.DataTypeDataset, UserID: 1},
		{Model: gorm.Model{ID: 4, CreatedAt: createdAt}, Name: "Repo", Type: model.DataTypeModel, UserID: 1},
		{Model: gorm.Model{ID: 5, CreatedAt: createdAt}, Name: "Repo", Type: model.DataTypeModel, UserID: 2},
		{Model: gorm.Model{ID: 6, CreatedAt: createdAt}, Name: "experiment", Type: model.DataTypeDataset, UserID: 1},
		{Model: gorm.Model{ID: 7, CreatedAt: createdAt}, Name: "experiment", Type: model.DataTypeDataset, UserID: 1},
		{Model: gorm.Model{ID: 8, CreatedAt: createdAt}, Name: "Repo", Type: model.DataTypeShareFile, UserID: 1},
		{Model: gorm.Model{ID: 9, CreatedAt: createdAt}, Name: "Repo", Type: model.DataTypeShareFile, UserID: 2},
	}
	if err := db.Create(&datasets).Error; err != nil {
		t.Fatalf("create dataset page rows: %v", err)
	}
	for index, id := range visibleIDs {
		// Exercise both direct sharing and the public account's sharing scope.
		if index%2 == 0 {
			if err := db.Create(&model.UserDataset{UserID: 1, DatasetID: id}).Error; err != nil {
				t.Fatalf("share dataset with user: %v", err)
			}
		} else if err := db.Create(&model.AccountDataset{AccountID: model.DefaultAccountID, DatasetID: id}).Error; err != nil {
			t.Fatalf("share dataset with public account: %v", err)
		}
	}
	for _, category := range []model.DownloadCategory{model.DownloadCategoryDataset, model.DownloadCategoryModel} {
		if err := db.Create(&model.ModelDownload{
			Name: "Repo", Source: model.ModelSourceHuggingFace, Category: category,
			Status: model.ModelDownloadStatusReady, Path: "/tmp/dataset-page-repo", CreatorID: 1,
		}).Error; err != nil {
			t.Fatalf("create dataset page download: %v", err)
		}
	}
	return db
}

func datasetPageTestRouter(accountID uint) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		role := model.RoleUser
		if strings.HasPrefix(c.Request.URL.Path, "/v1/admin/") {
			role = model.RoleAdmin
		}
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, Username: "alice", AccountID: accountID, RolePlatform: role})
		c.Next()
	})
	mgr := &DatasetMgr{}
	mgr.RegisterProtected(router.Group("/v1/dataset"))
	mgr.RegisterAdmin(router.Group("/v1/admin/dataset"))
	return router
}

func readDatasetTestPage(t *testing.T, router *gin.Engine, path string) resputil.Page[DatasetResp] {
	t.Helper()
	requestURL, err := url.Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	values := requestURL.Query()
	if !values.Has("page") && !values.Has("page_size") {
		values.Set("page", "1")
		requestURL.RawQuery = values.Encode()
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, requestURL.String(), http.NoBody))
	if recorder.Code != http.StatusOK {
		t.Fatalf("dataset page HTTP %d: %s", recorder.Code, recorder.Body.String())
	}
	var result resputil.Response[resputil.Page[DatasetResp]]
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode dataset page: %v", err)
	}
	if result.Code != resputil.OK || result.Data.Items == nil {
		t.Fatalf("unexpected dataset page envelope: %+v", result)
	}
	return result.Data
}

func assertDatasetPageIDs(t *testing.T, page resputil.Page[DatasetResp], total int64, wantIDs []uint) {
	t.Helper()
	ids := make([]uint, 0, len(page.Items))
	for i := range page.Items {
		ids = append(ids, page.Items[i].ID)
	}
	if page.Total != total || !reflect.DeepEqual(ids, wantIDs) {
		t.Fatalf("total=%d ids=%v, want total=%d ids=%v", page.Total, ids, total, wantIDs)
	}
}

func TestDatasetReadScopeAndHistoricalPaths(t *testing.T) {
	router := newDatasetPageTestRouter(t, nil)
	db := compatibilityFixtureDB(t)
	requireListSuccess(t, db.AutoMigrate(&model.Account{}, &model.AccountDataset{}))
	// User 1 owns dataset 1. Exercise each supported grant independently.
	for _, grant := range []model.AccountDataset{{AccountID: 2, DatasetID: 2}, {AccountID: model.DefaultAccountID, DatasetID: 4}} {
		requireListSuccess(t, db.Create(&grant).Error)
	}
	requireListSuccess(t, db.Create(&model.UserDataset{UserID: 1, DatasetID: 5}).Error)
	// Use a non-owner for the public grant to distinguish it from ownership.
	requireListSuccess(t, db.Model(&model.Dataset{}).Where("id = ?", 4).Update("user_id", 2).Error)
	read := func(path string) resputil.Response[json.RawMessage] {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/dataset/"+path, http.NoBody))
		var result resputil.Response[json.RawMessage]
		requireListSuccess(t, json.Unmarshal(rec.Body.Bytes(), &result))
		return result
	}
	for _, id := range []int{1, 2, 4, 5, 9, 999} {
		for _, resource := range []string{"users", "queues"} {
			path := fmt.Sprintf("%d/%s", id, resource)
			legacy, current := read(path), read(path+"In")
			requireListField(t, "same code", legacy.Code, current.Code)
			requireListField(t, "same data", string(legacy.Data), string(current.Data))
			requireListField(t, "dataset visible", current.Code == resputil.OK, id != 9 && id != 999)
		}
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	util.SetJWTContext(ctx, util.JWTMessage{UserID: 1, AccountID: 2, RolePlatform: model.RoleAdmin})
	row, err := visibleDataset(ctx, 9).First()
	requireListSuccess(t, err)
	requireListField(t, "administrator's selected ID", row.ID, uint(9))
}

func TestDatasetSharedUsersReturnsCompleteArray(t *testing.T) {
	router := newDatasetPageTestRouter(t, []uint{1})
	cfg := config.GetConfig()
	previousFields := cfg.UserFields
	t.Cleanup(func() { cfg.UserFields = previousFields })
	cfg.UserFields = map[string]config.UserFieldConfig{"nickname": {ShowToAll: true}}
	db := query.User.WithContext(t.Context()).UnderlyingDB().Session(&gorm.Session{NewDB: true})
	for id := uint(2); id <= 14; id++ {
		if id > 2 {
			if err := db.Create(&model.User{Model: gorm.Model{ID: id}, Name: fmt.Sprintf("user-%02d", id), Space: fmt.Sprintf("/tmp/dataset-shared-user-%d", id), Status: model.StatusActive}).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Create(&model.UserDataset{UserID: id, DatasetID: 1}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := query.User.WithContext(t.Context()).Where(query.User.ID.Eq(2)).
		Updates(map[string]any{"nickname": "Bob", "attributes": datatypes.NewJSONType(model.UserAttribute{Nickname: "Stale Bob"})}); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "?page=2&page_size=1"} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/dataset/1/usersIn"+suffix, http.NoBody))
		assertDatasetSharedUsers(t, recorder, suffix)
	}

	// Private nicknames must fall back even when the caller owns the dataset.
	cfg.UserFields["nickname"] = config.UserFieldConfig{}
	assertDatasetSharedUsersPrivate(t, router)

	// The unshared dataset must return an empty array, not null or other datasets' users.
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/dataset/3/usersIn", http.NoBody))
	var empty resputil.Response[[]UserOfDatasetResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || empty.Code != resputil.OK || empty.Data == nil || len(empty.Data) != 0 {
		t.Fatalf("unexpected empty shared-user list: %s", recorder.Body.String())
	}
}

func assertDatasetSharedUsersPrivate(t *testing.T, router *gin.Engine) {
	t.Helper()
	privateRecorder := httptest.NewRecorder()
	router.ServeHTTP(privateRecorder, httptest.NewRequest(http.MethodGet, "/v1/dataset/1/usersIn", http.NoBody))
	var private resputil.Response[[]UserOfDatasetResp]
	if err := json.Unmarshal(privateRecorder.Body.Bytes(), &private); err != nil {
		t.Fatal(err)
	}
	if privateRecorder.Code != http.StatusOK || private.Code != resputil.OK || len(private.Data) != 14 {
		t.Fatalf("unexpected private shared-user list: %s", privateRecorder.Body.String())
	}
	for i := range private.Data {
		row := &private.Data[i]
		if row.UserInfo.Data().Nickname != row.Name {
			t.Fatalf("private nickname disclosed: %+v", row)
		}
	}
}

func TestDatasetPageRoutesDeduplicateBeforePagination(t *testing.T) {
	router := newDatasetPageTestRouter(t, []uint{1, 2, 3, 4, 5, 6, 7, 8, 9})
	for _, prefix := range []string{"/v1/dataset/mydataset", "/v1/admin/dataset/alldataset"} {
		t.Run(prefix, func(t *testing.T) {
			wantDatasetIDs := []uint{1, 3, 6, 7}
			wantSharedFileIDs := []uint{8, 9}
			if strings.HasPrefix(prefix, "/v1/admin/") {
				// Administrator sorts retain their existing descending ID tie-breaker.
				wantDatasetIDs = []uint{7, 6, 3, 1}
				wantSharedFileIDs = []uint{9, 8}
			}
			page := readDatasetTestPage(t, router, prefix+"?page_size=10&type=dataset&sort=createdAt")
			assertDatasetPageIDs(t, page, 4, wantDatasetIDs)
			for index, query := range []string{"page=1", "page=2", "page=3", "page=4"} {
				page = readDatasetTestPage(t, router, prefix+"?"+query+"&page_size=1&type=dataset&sort=createdAt")
				assertDatasetPageIDs(t, page, 4, []uint{wantDatasetIDs[index]})
				if page.Page != index+1 || page.PageSize != 1 {
					t.Fatalf("requested page was not preserved: %+v", page)
				}
			}
			page = readDatasetTestPage(t, router, prefix+"?page=5&page_size=1&type=dataset&sort=createdAt")
			assertDatasetPageIDs(t, page, 4, []uint{})
			if page.Page != 5 {
				t.Fatalf("empty page changed requested page: %+v", page)
			}
			page = readDatasetTestPage(t, router, prefix+"?type=model")
			assertDatasetPageIDs(t, page, 1, []uint{4})
			page = readDatasetTestPage(t, router, prefix+"?type=sharefile&sort=createdAt")
			assertDatasetPageIDs(t, page, 2, wantSharedFileIDs)
			page = readDatasetTestPage(t, router, prefix+"?type=dataset&search=repo")
			assertDatasetPageIDs(t, page, 1, []uint{1})
			page = readDatasetTestPage(t, router, prefix+"?type=dataset&search=duplicate-only")
			assertDatasetPageIDs(t, page, 0, []uint{})
		})
	}
	page := readDatasetTestPage(t, router, "/v1/dataset/mydataset?type=dataset&search=repo&owner=mine")
	assertDatasetPageIDs(t, page, 1, []uint{1})
	page = readDatasetTestPage(t, router, "/v1/dataset/mydataset?type=dataset&owner=others")
	assertDatasetPageIDs(t, page, 0, []uint{})
	page = readDatasetTestPage(t, router, "/v1/admin/dataset/alldataset?sort=createdAt")
	assertDatasetPageIDs(t, page, 7, []uint{9, 8, 7, 6, 4, 3, 1})
}

func TestDatasetSharedFilesRespectOwnerAndPage(t *testing.T) {
	const list = "/v1/dataset/mydataset?type=sharefile&sort=createdAt&page_size=1"
	t.Run("shared", func(t *testing.T) {
		router := newDatasetPageTestRouter(t, []uint{8, 9})
		assertDatasetPageIDs(t, readDatasetTestPage(t, router, list+"&page=1"), 2, []uint{8})
		assertDatasetPageIDs(t, readDatasetTestPage(t, router, list+"&page=2"), 2, []uint{9})
		assertDatasetPageIDs(t, readDatasetTestPage(t, router, list+"&owner=mine"), 1, []uint{8})
		assertDatasetPageIDs(t, readDatasetTestPage(t, router, list+"&owner=others"), 1, []uint{9})
	})
	t.Run("other owner without sharing", func(t *testing.T) {
		router := newDatasetPageTestRouter(t, []uint{8})
		assertDatasetPageIDs(t, readDatasetTestPage(t, router, list+"&owner=others"), 0, []uint{})
	})
}

func TestDatasetPageCanonicalizationUsesVisibleRows(t *testing.T) {
	router := newDatasetPageTestRouter(t, []uint{2, 3})
	page := readDatasetTestPage(t, router, "/v1/dataset/mydataset?type=dataset&sort=createdAt")
	assertDatasetPageIDs(t, page, 2, []uint{2, 3})
	page = readDatasetTestPage(t, router, "/v1/dataset/mydataset?type=dataset&search=repo&owner=others")
	assertDatasetPageIDs(t, page, 1, []uint{2})
	page = readDatasetTestPage(t, router, "/v1/dataset/mydataset?type=model")
	assertDatasetPageIDs(t, page, 0, []uint{})
	page = readDatasetTestPage(t, router, "/v1/admin/dataset/alldataset?type=dataset&sort=createdAt")
	assertDatasetPageIDs(t, page, 4, []uint{7, 6, 3, 1})
}

func TestDatasetPageCanonicalizationWithNoAccess(t *testing.T) {
	router := newDatasetPageTestRouter(t, nil)
	page := readDatasetTestPage(t, router, "/v1/dataset/mydataset?type=dataset")
	assertDatasetPageIDs(t, page, 0, []uint{})
}

func TestDatasetListRequiresAuthenticatedScope(t *testing.T) {
	db := newDatasetPageTestDB(t, "file:"+t.Name()+"?mode=memory&cache=shared", nil)
	if err := db.AutoMigrate(&model.Account{}, &model.UserAccount{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]model.Account{
		{Model: gorm.Model{ID: 2}, Name: "empty-account", Space: "/tmp/empty-account"},
		{Model: gorm.Model{ID: 3}, Name: "other-account", Space: "/tmp/other-account"},
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserAccount{
		UserID: 1, AccountID: 2, Role: model.RoleAdmin, AccessMode: model.AccessModeRO,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.AccountDataset{AccountID: 3, DatasetID: 1}).Error; err != nil {
		t.Fatal(err)
	}

	makeToken := func(accountID uint) string {
		t.Helper()
		token, _, err := util.GetTokenMgr().CreateTokens(&util.JWTMessage{
			UserID: 1, AccountID: accountID, RolePlatform: model.RoleUser, RoleAccount: model.RoleAdmin,
		})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	authorized, noMembership := makeToken(2), makeToken(3)
	mgr := &DatasetMgr{}
	router := gin.New()
	mgr.RegisterProtected(router.Group("/api/v1/dataset", middleware.AuthProtected(nil)))
	mgr.RegisterAdmin(router.Group("/api/v1/admin/dataset", middleware.AuthProtected(nil), middleware.AuthAdmin()))
	read := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, http.NoBody)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	const list = "/api/v1/dataset/mydataset"
	t.Run("missing identity and account membership fail closed", func(t *testing.T) {
		requireAuthResponse(t, read(list, ""), http.StatusUnauthorized, bizerr.Auth.TokenInvalid)
		requireAuthResponse(t, read(list+"?page=1", noMembership), http.StatusForbidden, bizerr.Forbidden.NoProjectAccess)
		requireAuthResponse(t, read("/api/v1/admin/dataset/alldataset?page=1", authorized),
			http.StatusForbidden, bizerr.Forbidden.PermissionDenied)
	})
	t.Run("valid scope returns empty legacy array and page", func(t *testing.T) {
		legacy := read(list, authorized)
		requireAuthResponse(t, legacy, http.StatusOK, resputil.OK)
		var array resputil.Response[[]DatasetResp]
		if err := json.Unmarshal(legacy.Body.Bytes(), &array); err != nil || array.Data == nil || len(array.Data) != 0 {
			t.Fatalf("wanted an empty legacy array, got %s (%v)", legacy.Body, err)
		}
		rec := read(list+"?page=1&page_size=2", authorized)
		requireAuthResponse(t, rec, http.StatusOK, resputil.OK)
		var page resputil.Response[resputil.Page[DatasetResp]]
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		assertDatasetPageIDs(t, page.Data, 0, []uint{})
		if page.Data.Items == nil || page.Data.Page != 1 || page.Data.PageSize != 2 {
			t.Fatalf("unexpected empty page: %s", rec.Body)
		}
	})
}

func TestDatasetOriginalRoutesUseSharedPage(t *testing.T) {
	router := newDatasetPageTestRouter(t, []uint{1, 2, 3, 4, 5, 6, 7, 8, 9})
	for _, path := range []string{"/v1/dataset/mydataset", "/v1/admin/dataset/alldataset"} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path+"?page=1&page_size=200", http.NoBody))
		if recorder.Code != http.StatusOK {
			t.Fatalf("dataset list HTTP %d: %s", recorder.Code, recorder.Body.String())
		}
		var result resputil.Response[resputil.Page[DatasetResp]]
		if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
			t.Fatalf("decode dataset page: %v", err)
		}
		ids := make([]uint, 0, len(result.Data.Items))
		for i := range result.Data.Items {
			ids = append(ids, result.Data.Items[i].ID)
		}
		slices.Sort(ids)
		if result.Code != resputil.OK || result.Data.Total != 7 || !reflect.DeepEqual(ids, []uint{1, 3, 4, 6, 7, 8, 9}) {
			t.Fatalf("dataset page changed: code=%d ids=%v", result.Code, ids)
		}
	}
}

func TestDatasetDetailReadErrors(t *testing.T) {
	router := newDatasetPageTestRouter(t, nil)
	db := query.Dataset.WithContext(t.Context()).UnderlyingDB()
	read := func(id uint) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		path := fmt.Sprintf("/v1/dataset/detail/%d", id)
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		return recorder
	}
	requireListSuccess(t, db.Delete(&model.Dataset{}, 3).Error)

	t.Run("visible dataset", func(t *testing.T) {
		recorder := read(1)
		requireAuthResponse(t, recorder, http.StatusOK, resputil.OK)
		var response resputil.Response[[]DatasetResp]
		requireListSuccess(t, json.Unmarshal(recorder.Body.Bytes(), &response))
		if len(response.Data) != 1 || response.Data[0].ID != 1 {
			t.Fatalf("unexpected dataset detail: %+v", response.Data)
		}
	})

	missing := read(99)
	for _, tc := range []struct {
		name     string
		response *httptest.ResponseRecorder
	}{
		{"missing dataset", missing},
		{"invisible dataset", read(2)},
		{"soft-deleted dataset", read(3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireAuthResponse(t, tc.response, http.StatusNotFound, bizerr.NotFound.DataBaseNotFound)
			requireListField(t, "not-found response", tc.response.Body.String(), missing.Body.String())
		})
	}

	t.Run("database failure", func(t *testing.T) {
		err := db.Callback().Query().Before("gorm:query").Register("test:dataset-detail-failure", func(tx *gorm.DB) {
			_ = tx.AddError(driver.ErrBadConn)
		})
		requireListSuccess(t, err)
		recorder := read(1)
		requireAuthResponse(t, recorder, http.StatusInternalServerError, bizerr.Internal.DatabaseError)
		if strings.Contains(recorder.Body.String(), driver.ErrBadConn.Error()) {
			t.Fatal("failure response exposed the database cause")
		}
	})
}

func TestDatasetListReadErrors(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		failTable string
		wantCode  bizerr.BizCode
		wantMsg   string
	}{
		{name: "user association scope", path: "/v1/dataset/mydataset", failTable: "user_datasets", wantCode: bizerr.Internal.DatabaseError, wantMsg: "list datasets failed"},
		{name: "account association scope", path: "/v1/dataset/mydataset", failTable: "account_datasets", wantCode: bizerr.Internal.DatabaseError, wantMsg: "list datasets failed"},
		{name: "paged user association scope", path: "/v1/dataset/mydataset?page=1", failTable: "user_datasets", wantCode: bizerr.Internal.DatabaseError, wantMsg: "list datasets failed"},
		{name: "paged account association scope", path: "/v1/dataset/mydataset?page=1", failTable: "account_datasets", wantCode: bizerr.Internal.DatabaseError, wantMsg: "list datasets failed"},
		{name: "dataset rows", path: "/v1/dataset/mydataset?type=dataset", failTable: "datasets", wantCode: bizerr.Internal.DatabaseError, wantMsg: "list datasets failed"},
		{name: "admin paginated count", path: "/v1/admin/dataset/alldataset?page=1", failTable: "datasets", wantCode: bizerr.Internal.DatabaseError, wantMsg: "count admin datasets failed"},
		{name: "admin complete list rows", path: "/v1/admin/dataset/alldataset", failTable: "datasets", wantCode: bizerr.Internal.DatabaseError, wantMsg: "list admin datasets failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := newDatasetPageTestRouter(t, []uint{1, 3})
			db := query.UserDataset.WithContext(t.Context()).UnderlyingDB()
			const cause = "isolated dataset query failure"
			if err := db.Callback().Query().After("gorm:query").Register("test:dataset-read-failure", func(tx *gorm.DB) {
				if tx.Statement.Table == tt.failTable || strings.Contains(tx.Statement.SQL.String(), tt.failTable) {
					_ = tx.AddError(bizerr.Internal.DatabaseError.New(cause))
				}
			}); err != nil {
				t.Fatalf("register failure callback: %v", err)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, tt.path, http.NoBody))
			var response resputil.Response[any]
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode failure response: %v", err)
			}
			if recorder.Code != http.StatusInternalServerError || response.Code != tt.wantCode || response.Message != tt.wantMsg || response.Data != nil {
				t.Fatalf("HTTP %d response=%+v, want HTTP 500 code=%d msg=%q and null data", recorder.Code, response, tt.wantCode, tt.wantMsg)
			}
			if strings.Contains(recorder.Body.String(), cause) {
				t.Fatal("failure response exposed the database cause")
			}
		})
	}
}

func assertDatasetSharedUsers(t *testing.T, recorder *httptest.ResponseRecorder, suffix string) {
	t.Helper()
	var result resputil.Response[[]UserOfDatasetResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || result.Code != resputil.OK || len(result.Data) != 14 {
		t.Fatalf("query=%s response=%s", suffix, recorder.Body.String())
	}
	expectedID := uint(1)
	for index := range result.Data {
		user := &result.Data[index]
		if user.ID != expectedID || user.IsOwner != (user.ID == 1) {
			t.Fatalf("shared user identity changed: %+v", user)
		}
		expectedID++
	}
	if result.Data[1].UserInfo.Data().Nickname != "Bob" {
		t.Fatalf("shared user attributes lost: %+v", result.Data[1])
	}
}

func newDatasetLegacyOrderTestRouter(t *testing.T) *gin.Engine {
	t.Helper()
	router := newDatasetPageTestRouter(t, []uint{1, 2, 3})
	db := query.Dataset.WithContext(t.Context()).UnderlyingDB()
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for _, row := range []struct {
		id               uint
		created, updated time.Time
	}{
		{1, from, from.Add(12 * time.Hour)},
		{2, from.Add(3 * time.Hour), from.Add(24 * time.Hour)}, // Visible duplicate of ID 1.
		{3, from.Add(time.Hour), from.Add(8 * time.Hour)},
		{6, from.Add(4 * time.Hour), from.Add(48 * time.Hour)}, // Outside the caller's scope.
	} {
		if err := db.Session(&gorm.Session{NewDB: true}).Model(&model.Dataset{}).Where("id = ?", row.id).
			Updates(map[string]any{"created_at": row.created, "updated_at": row.updated}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return router
}

func TestDatasetLegacyDefaultUsesUpdatedAt(t *testing.T) {
	router := newDatasetLegacyOrderTestRouter(t)
	const path = "/v1/dataset/mydataset"
	for _, tc := range []struct {
		name, suffix string
		want         []uint
	}{
		{"no query parameters", "", []uint{1, 3}},
		{"filter with default sort", "?type=dataset", []uint{1, 3}},
		{"explicit creation descending", "?sort=-createdAt", []uint{3, 1}},
		{"explicit update ascending", "?sort=updatedAt", []uint{3, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path+tc.suffix, http.NoBody))
			var response resputil.Response[[]DatasetResp]
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			var ids []uint
			for _, row := range response.Data {
				ids = append(ids, row.ID)
			}
			if recorder.Code != http.StatusOK || response.Code != resputil.OK || !slices.Equal(ids, tc.want) {
				t.Fatalf("legacy query %q: got %v, want %v; %s", tc.suffix, ids, tc.want, recorder.Body.String())
			}
			t.Logf("legacy %q: IDs %v", tc.suffix, ids)
		})
	}

	for _, tc := range []struct {
		name, suffix string
		page, size   int
		want         []uint
	}{
		{"page only", "?page=1", 1, 10, []uint{3, 1}},
		{"page size only", "?page_size=1", 1, 1, []uint{3}},
		{"second page", "?page=2&page_size=1", 2, 1, []uint{1}},
		{"paged update descending", "?page=1&page_size=1&sort=-updatedAt", 1, 1, []uint{1}},
		{"paged creation ascending", "?page=1&page_size=1&sort=createdAt", 1, 1, []uint{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := readDatasetTestPage(t, router, path+tc.suffix)
			assertDatasetPageIDs(t, page, 2, tc.want)
			if page.Page != tc.page || page.PageSize != tc.size {
				t.Fatalf("unexpected metadata for %q: %+v", tc.suffix, page)
			}
		})
	}
}

func TestDatasetLegacyOrderWithInterleavedDuplicates(t *testing.T) {
	router := newDatasetLegacyOrderTestRouter(t)
	db := compatibilityFixtureDB(t)
	requireListSuccess(t, db.Where("id > ?", 3).Delete(&model.Dataset{}).Error)
	// Update order is duplicate 2, unrelated 3, original 1. Legacy callers
	// see resource 1 in the position of 2, with the original row's ID and data.
	between := time.Date(2026, 10, 1, 16, 0, 0, 0, time.UTC)
	requireListSuccess(t, db.Model(&model.Dataset{}).Where("id = ?", 3).Update("updated_at", between).Error)
	checkArray := func(path string, want ...uint) {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		var response resputil.Response[[]DatasetResp]
		requireListSuccess(t, json.Unmarshal(recorder.Body.Bytes(), &response))
		if recorder.Code != http.StatusOK || response.Code != resputil.OK || response.Data == nil {
			t.Fatalf("%s: %s", path, recorder.Body.String())
		}
		var ids []uint
		for i := range response.Data {
			ids = append(ids, response.Data[i].ID)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("%s: IDs %v, want %v", path, ids, want)
		}
	}
	const personal = "/v1/dataset/mydataset"
	const admin = "/v1/admin/dataset/alldataset"
	for _, path := range []string{personal, admin} {
		checkArray(path, 1, 3)
		checkArray(path+"?type=dataset", 1, 3)
		checkArray(path+"?sort=-createdAt&type=dataset", 3, 1)
		checkArray(path + "?search=duplicate-only")
		assertDatasetTraversal(t, router, path+"?sort=-updatedAt", []uint{3, 1}, 1, 2)
	}
	checkArray(personal + "?owner=others")
	// Removing access to the most recently updated duplicate must also remove
	// its influence on the personal list's ordering.
	requireListSuccess(t, db.Where("dataset_id = ?", 2).Delete(&model.AccountDataset{}).Error)
	checkArray(personal, 3, 1)
	checkArray(admin, 1, 3)

	requireListSuccess(t, db.Model(&model.Dataset{}).Where("id = ?", 2).UpdateColumn("type", model.DataTypeModel).Error)
	checkArray(personal + "?sort=-createdAt&type=model")
	checkArray(admin+"?sort=-createdAt&type=model", 2)
}

func TestDatasetPageUsesCanonicalSQLRowsThroughEnrichment(t *testing.T) {
	router := newDatasetPageTestRouter(t, []uint{1, 3})
	db := query.Dataset.WithContext(t.Context()).UnderlyingDB()
	// SQLite LOWER handles ASCII while the historical Go comparison also folds É.
	for id, name := range map[uint]string{1: "Répo", 3: "RÉPO"} {
		if err := db.Session(&gorm.Session{NewDB: true}).Model(&model.Dataset{}).Where("id = ?", id).
			Updates(map[string]any{"name": name, "describe": "case folding fixture"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Session(&gorm.Session{NewDB: true}).Create(&model.ModelDownload{
		Name: "Répo", Category: model.DownloadCategoryDataset, CreatorID: 1,
		Source: model.ModelSourceHuggingFace, Status: model.ModelDownloadStatusReady,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/v1/dataset/mydataset", "/v1/admin/dataset/alldataset"} {
		t.Run(route, func(t *testing.T) {
			path := route + "?type=dataset&search=case+folding+fixture&sort=-createdAt"
			assertDatasetTraversal(t, router, path, []uint{3, 1}, 1, 2, 10)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, http.NoBody))
			var legacy resputil.Response[[]DatasetResp]
			if err := json.Unmarshal(recorder.Body.Bytes(), &legacy); err != nil || recorder.Code != http.StatusOK {
				t.Fatalf("legacy dataset list: %s; %v", recorder.Body.String(), err)
			}
			if len(legacy.Data) != 1 || legacy.Data[0].ID != 1 {
				t.Fatalf("legacy Unicode comparison lost lowest ID: %s", recorder.Body.String())
			}
		})
	}
}

func assertDatasetTraversal(t *testing.T, router *gin.Engine, path string, want []uint, sizes ...int) {
	t.Helper()
	for _, size := range sizes {
		t.Run(fmt.Sprintf("page_size=%d", size), func(t *testing.T) {
			page := 1
			for offset := 0; offset < len(want); offset += size {
				path := fmt.Sprintf("%s&page=%d&page_size=%d", path, page, size)
				got := readDatasetTestPage(t, router, path)
				assertDatasetPageIDs(t, got, int64(len(want)), want[offset:min(offset+size, len(want))])
				if got.Page != page || got.PageSize != size {
					t.Fatalf("unexpected page metadata: %+v", got)
				}
				page++
			}
			empty := readDatasetTestPage(t, router, fmt.Sprintf("%s&page=%d&page_size=%d", path, page, size))
			assertDatasetPageIDs(t, empty, int64(len(want)), []uint{})
		})
	}
}

func TestDatasetPageCanonicalizationAcrossAccounts(t *testing.T) {
	db := newDatasetPageTestDB(t, "file:canonical-across-accounts?mode=memory&cache=shared", []uint{3, 7})
	if err := db.Create(&[]model.AccountDataset{
		{AccountID: 2, DatasetID: 1}, {AccountID: 2, DatasetID: 2}, {AccountID: 2, DatasetID: 6},
		{AccountID: 3, DatasetID: 2},
	}).Error; err != nil {
		t.Fatal(err)
	}
	// Multiple ready revisions still refer to one downloaded logical resource.
	if err := db.Create(&model.ModelDownload{
		Name: "Repo", Source: model.ModelSourceHuggingFace, Category: model.DownloadCategoryDataset,
		Status: model.ModelDownloadStatusReady, Revision: "other", Path: "/tmp/other-revision", CreatorID: 2,
	}).Error; err != nil {
		t.Fatal(err)
	}
	const path = "/v1/dataset/mydataset?type=dataset&sort=createdAt"
	for _, tc := range []struct {
		accountID uint
		want      []uint
	}{
		{2, []uint{1, 3, 6, 7}},
		{3, []uint{2, 3, 7}},
	} {
		t.Run(fmt.Sprintf("account=%d", tc.accountID), func(t *testing.T) {
			router := datasetPageTestRouter(tc.accountID)
			assertDatasetTraversal(t, router, path, tc.want, 1, 2, 3, 10)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, http.NoBody))
			var legacy resputil.Response[[]DatasetResp]
			if err := json.Unmarshal(recorder.Body.Bytes(), &legacy); err != nil || recorder.Code != http.StatusOK {
				t.Fatalf("legacy account list: %s; %v", recorder.Body.String(), err)
			}
			var ids []uint
			for _, row := range legacy.Data {
				ids = append(ids, row.ID)
			}
			if !slices.Equal(ids, tc.want) {
				t.Fatalf("legacy account list returned ids=%v, want %v", ids, tc.want)
			}
		})
	}
}

func TestDatasetPageKeepsCountAndItemsInOneSnapshot(t *testing.T) {
	for _, route := range []string{"/v1/dataset/mydataset", "/v1/admin/dataset/alldataset"} {
		t.Run(route, func(t *testing.T) {
			dsn := filepath.ToSlash(filepath.Join(t.TempDir(), "dataset-page.db")) + "?_journal_mode=WAL&_busy_timeout=3000"
			reader := newDatasetPageTestDB(t, dsn, []uint{3})
			writer, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := writer.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pool.Close() })
			if err := writer.Model(&model.Dataset{}).Where("id = ?", 3).Update("describe", "snapshot fixture").Error; err != nil {
				t.Fatal(err)
			}
			committed := false
			if err := reader.Callback().Query().After("gorm:query").Register("test:share_dataset_after_count", func(tx *gorm.DB) {
				if committed || tx.Error != nil || tx.Statement.Table != "datasets" ||
					!strings.Contains(strings.ToLower(tx.Statement.SQL.String()), "count(") {
					return
				}
				err := writer.Transaction(func(tx *gorm.DB) error {
					if err := tx.Create(&model.Dataset{
						Model: gorm.Model{ID: 10, CreatedAt: time.Date(2026, time.October, 15, 0, 0, 0, 0, time.UTC)},
						Name:  "snapshot new row", Describe: "snapshot fixture", Type: model.DataTypeDataset, UserID: 1,
					}).Error; err != nil {
						return err
					}
					return tx.Create(&model.UserDataset{UserID: 1, DatasetID: 10}).Error
				})
				if err != nil {
					t.Errorf("commit between count and rows: %v", err)
					return
				}
				committed = true
			}); err != nil {
				t.Fatal(err)
			}

			router := datasetPageTestRouter(2)
			path := route + "?type=dataset&search=snapshot+fixture&sort=createdAt&page=1&page_size=10"
			before := readDatasetTestPage(t, router, path)
			if !committed {
				t.Fatal("writer did not commit between the count and page reads")
			}
			assertDatasetPageIDs(t, before, 1, []uint{3})
			assertDatasetPageIDs(t, readDatasetTestPage(t, router, path), 2, []uint{3, 10})
		})
	}
}
