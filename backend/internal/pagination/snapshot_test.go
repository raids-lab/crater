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

package pagination_test

import (
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/pagination"
)

func openPageTestDB(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return db
}

func TestFindPageSharesScopedSnapshotWithCount(t *testing.T) {
	insert := func(db *gorm.DB, _ *model.Account) error {
		return db.Create(&model.Account{Name: "second", Nickname: "visible", Space: "second"}).Error
	}
	remove := func(db *gorm.DB, row *model.Account) error { return db.Delete(row).Error }
	rename := func(db *gorm.DB, row *model.Account) error { return db.Model(row).Update("nickname", "outside").Error }
	for _, tc := range []struct {
		name      string
		offset    int
		change    func(*gorm.DB, *model.Account) error
		wantRows  int
		nextTotal int64
	}{
		{"delete after full page", 0, remove, 1, 0},
		{"insert after full page", 0, insert, 1, 2},
		{"insert after empty page", 1, insert, 0, 2},
		{"update after full page", 0, rename, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.ToSlash(filepath.Join(t.TempDir(), "accounts.db")) + "?_journal_mode=WAL"
			reader, writer := openPageTestDB(t, path), openPageTestDB(t, path)
			if err := writer.AutoMigrate(&model.Account{}); err != nil {
				t.Fatal(err)
			}
			visible := model.Account{Name: "own", Nickname: "visible", Space: "own"}
			foreign := model.Account{Name: "unrelated", Nickname: "other", Space: "other"}
			if err := writer.Create(&visible).Error; err != nil {
				t.Fatal(err)
			}
			if err := writer.Create(&foreign).Error; err != nil {
				t.Fatal(err)
			}
			fired := false
			if err := reader.Callback().Query().After("gorm:query").Register("test:update_after_row_read", func(result *gorm.DB) {
				if fired || result.Error != nil {
					return
				}
				fired = true
				_ = result.AddError(tc.change(writer, &visible))
			}); err != nil {
				t.Fatal(err)
			}
			account := query.Use(reader).Account
			scoped := account.WithContext(t.Context()).Where(account.Nickname.Eq("visible")).Order(account.ID.Asc())
			rows, total, err := pagination.FindPage(scoped, tc.offset, 1)
			if err != nil {
				t.Fatal(err)
			}
			if !fired || total != 1 || len(rows) != tc.wantRows {
				t.Fatalf("write committed=%t rows=%v total=%d", fired, rows, total)
			}
			// Reusing the scoped DAO must observe the committed write on the next request.
			_, next, err := pagination.FindPage(scoped, 0, 1)
			if err != nil {
				t.Fatal(err)
			}
			if next != tc.nextTotal {
				t.Fatalf("next total=%d, want %d", next, tc.nextTotal)
			}
		})
	}
}
