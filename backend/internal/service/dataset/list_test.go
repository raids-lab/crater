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

package dataset

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

func setupListTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	if dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN"); dsn != "" {
		return setupPostgresListTestDB(t, dsn)
	}

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Dataset{}, &model.ModelDownload{}); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	query.SetDefault(db)

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql database: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

// Each test owns a schema and one connection, keeping fixtures isolated from
// other tests and preserving search_path throughout GORM preloads and queries.
func setupPostgresListTestDB(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("open isolated PostgreSQL test database failed")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	var version int
	if err := db.Raw("SHOW server_version_num").Scan(&version).Error; err != nil {
		t.Fatal(err)
	}
	if version/10000 != 16 {
		t.Fatalf("PostgreSQL 16 required, got version number %d", version)
	}
	schema := fmt.Sprintf("pagination_test_%d", time.Now().UnixNano())
	if err := db.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	if err := db.Exec("SET search_path TO " + schema).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Dataset{}, &model.ModelDownload{}); err != nil {
		t.Fatal(err)
	}
	query.SetDefault(db)
	return db
}

func createTestUser(t *testing.T, db *gorm.DB, id uint, name string) {
	t.Helper()
	if err := db.Create(&model.User{
		Model:  gorm.Model{ID: id},
		Name:   name,
		Role:   model.RoleUser,
		Status: model.StatusActive,
		Space:  "/tmp/" + name,
	}).Error; err != nil {
		t.Fatalf("create user %q: %v", name, err)
	}
}

func datasetScope(t *testing.T, ids ...uint) *gorm.DB {
	t.Helper()
	return query.Dataset.WithContext(t.Context()).UnderlyingDB().Model(&model.Dataset{}).
		Where("datasets.id IN ?", ids)
}

func TestListPaginatesAndFiltersBeforePagination(t *testing.T) {
	db := setupListTestDB(t)
	createTestUser(t, db, 1, "alice")
	createdAt := time.Date(2026, time.August, 5, 9, 0, 0, 0, time.UTC)
	datasets := []model.Dataset{
		{Model: gorm.Model{ID: 1, CreatedAt: createdAt}, Name: "测试 Alpha", Type: model.DataTypeShareFile, UserID: 1},
		{Model: gorm.Model{ID: 2, CreatedAt: createdAt}, Name: "unrelated", Type: model.DataTypeShareFile, UserID: 1},
		{Model: gorm.Model{ID: 3, CreatedAt: createdAt}, Name: "测试 Beta", Type: model.DataTypeShareFile, UserID: 1},
	}
	if err := db.Create(&datasets).Error; err != nil {
		t.Fatalf("create datasets: %v", err)
	}

	firstPage, total, err := List(t.Context(), &ListOptions{
		Scope:  datasetScope(t, 1, 2, 3),
		Offset: 0,
		Limit:  1,
		Search: "测试",
		Type:   model.DataTypeShareFile,
		Sort:   "createdAt",
	})
	if err != nil {
		t.Fatalf("list first page: %v", err)
	}
	secondPage, secondTotal, err := List(t.Context(), &ListOptions{
		Scope:  datasetScope(t, 1, 2, 3),
		Offset: 1,
		Limit:  1,
		Search: "测试",
		Type:   model.DataTypeShareFile,
		Sort:   "createdAt",
	})
	if err != nil {
		t.Fatalf("list second page: %v", err)
	}

	if total != 2 || secondTotal != 2 {
		t.Fatalf("search must count filtered rows: first=%d second=%d", total, secondTotal)
	}
	if len(firstPage) != 1 || firstPage[0].ID != 1 || len(secondPage) != 1 || secondPage[0].ID != 3 {
		t.Fatalf("unexpected pages: first=%#v second=%#v", firstPage, secondPage)
	}
}

func TestListStableSortAndOwnerFilter(t *testing.T) {
	db := setupListTestDB(t)
	createTestUser(t, db, 1, "alice")
	createTestUser(t, db, 2, "bob")
	createdAt := time.Date(2026, time.August, 5, 9, 0, 0, 0, time.UTC)
	datasets := []model.Dataset{
		{Model: gorm.Model{ID: 1, CreatedAt: createdAt}, Name: "one", Type: model.DataTypeShareFile, UserID: 1},
		{Model: gorm.Model{ID: 2, CreatedAt: createdAt}, Name: "two", Type: model.DataTypeShareFile, UserID: 2},
		{Model: gorm.Model{ID: 3, CreatedAt: createdAt}, Name: "three", Type: model.DataTypeDataset, UserID: 1},
	}
	if err := db.Create(&datasets).Error; err != nil {
		t.Fatalf("create datasets: %v", err)
	}

	items, total, err := List(t.Context(), &ListOptions{
		Scope:  datasetScope(t, 1, 2, 3),
		Offset: 0,
		Limit:  10,
		Owner:  "others",
		Type:   model.DataTypeShareFile,
		UserID: 1,
		Sort:   "-createdAt",
	})
	if err != nil {
		t.Fatalf("list owner-filtered page: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != 2 {
		t.Fatalf("unexpected owner-filtered result: total=%d items=%#v", total, items)
	}

	allItems, _, err := List(t.Context(), &ListOptions{
		Scope:  datasetScope(t, 1, 2),
		Offset: 0,
		Limit:  1,
		Type:   model.DataTypeShareFile,
		Sort:   "-createdAt",
	})
	if err != nil {
		t.Fatalf("list stable page: %v", err)
	}
	if len(allItems) != 1 || allItems[0].ID != 2 {
		t.Fatalf("stable descending order must use ID tie-breaker: %#v", allItems)
	}
}

func TestListRequiresScope(t *testing.T) {
	db := setupListTestDB(t)
	var queries int
	if err := db.Callback().Query().Before("gorm:query").Register("test:unexpected_unscoped_read", func(*gorm.DB) {
		queries++
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		options *ListOptions
	}{
		{"missing options", nil},
		{"missing scope on page", &ListOptions{Limit: 10}},
		{"missing scope on complete list", &ListOptions{Limit: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, total, err := List(t.Context(), tc.options)
			scopeError, ok := bizerr.FromError(err)
			if !ok || scopeError.Code != bizerr.Internal.ServiceError ||
				scopeError.Message != "dataset list requires a permission scope" || items != nil || total != 0 {
				t.Fatalf("missing scope returned items=%v total=%d err=%v, want explicit service error", items, total, err)
			}
		})
	}
	if queries != 0 {
		t.Fatalf("missing scope executed %d database queries", queries)
	}
	t.Logf("database queries with missing scope: %d", queries)
}

func TestListWithNoVisibleRows(t *testing.T) {
	db := setupListTestDB(t)
	createTestUser(t, db, 1, "hidden-owner")
	if err := db.Create(&model.Dataset{
		Model: gorm.Model{ID: 1}, Name: "hidden-dataset", Type: model.DataTypeDataset, UserID: 1,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{-1, 10} {
		items, total, err := List(t.Context(), &ListOptions{Scope: datasetScope(t, 999), Limit: limit})
		if err != nil || total != 0 || items == nil || len(items) != 0 {
			t.Fatalf("valid empty scope with limit=%d returned items=%v total=%d err=%v", limit, items, total, err)
		}
	}
}

func TestListPropagatesDatabaseFailure(t *testing.T) {
	db := setupListTestDB(t)
	scope := datasetScope(t, 1)
	if err := db.Migrator().DropTable(&model.Dataset{}); err != nil {
		t.Fatal(err)
	}
	items, total, err := List(t.Context(), &ListOptions{Scope: scope, Limit: 10})
	if err == nil || items != nil || total != 0 {
		t.Fatalf("database failure returned items=%v total=%d err=%v", items, total, err)
	}
}

func TestListReturnsEmptyPageWhenOffsetIsOutOfRange(t *testing.T) {
	db := setupListTestDB(t)
	createTestUser(t, db, 1, "alice")
	for id := uint(1); id <= 2; id++ {
		if err := db.Create(&model.Dataset{
			Model:  gorm.Model{ID: id},
			Name:   fmt.Sprintf("sharefile-%d", id),
			Type:   model.DataTypeShareFile,
			UserID: 1,
		}).Error; err != nil {
			t.Fatalf("create dataset %d: %v", id, err)
		}
	}

	items, total, err := List(t.Context(), &ListOptions{
		Scope:  datasetScope(t, 1, 2),
		Offset: 10,
		Limit:  10,
		Type:   model.DataTypeShareFile,
		Sort:   "-createdAt",
	})
	if err != nil {
		t.Fatalf("list out-of-range page: %v", err)
	}
	if total != 2 || len(items) != 0 {
		t.Fatalf("out-of-range page must be empty while retaining total: total=%d items=%#v", total, items)
	}
}
