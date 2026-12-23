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

package imagetarget

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/raids-lab/crater/dao/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func integrityDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())),
		&gorm.Config{DisableForeignKeyConstraintWhenMigrating: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Image{}, &model.ImageUser{}, &model.ImageAccount{}, &model.Kaniko{}, &model.ImageBuildSubmission{}); err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { _ = pool.Close() })
	return db
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestInspectPreservesHistoricalMetadataAndSharing(t *testing.T) {
	db := integrityDB(t)
	first := model.Image{UserID: 1, ImageLink: "registry.example/alice/history:v1", TaskType: model.JobTypeJupyter, ImageSource: model.ImageUploadType}
	second := model.Image{UserID: 1, ImageLink: first.ImageLink, TaskType: model.JobTypeCustom, ImageSource: model.ImageUploadType}
	check(t, db.Create(&first).Error)
	check(t, db.Create(&second).Error)
	check(t, db.Create(&model.ImageAccount{ImageID: first.ID, AccountID: model.DefaultAccountID}).Error)
	revoked := model.ImageUser{ImageID: second.ID, UserID: 9}
	check(t, db.Create(&revoked).Error)
	check(t, db.Delete(&revoked).Error)
	check(t, db.Create(&model.ImageUser{ImageID: first.ID, UserID: 2}).Error)
	before := integritySnapshot(t, db)
	report, err := Inspect(db)
	check(t, err)
	if len(report.Duplicates) != 1 || len(report.Duplicates[0].Records) != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	rows := report.Duplicates[0].Records
	if rows[0].IsPublic || !rows[0].EffectivePublic || !reflect.DeepEqual(rows[0].SharedUsers, []uint{2}) ||
		len(rows[1].SharedUsers) != 0 || rows[0].TaskType == rows[1].TaskType {
		t.Fatal("report lost public/share/metadata distinctions or revived a revoked grant")
	}
	if err := EnsureActiveIndex(db); err == nil {
		t.Fatal("migration accepted historical duplicates")
	}
	if db.Migrator().HasIndex(&model.Image{}, ActiveIndex) {
		t.Fatal("failed migration retained the index")
	}
	if before != integritySnapshot(t, db) {
		t.Fatal("preflight or failed migration changed historical data")
	}
}

func integritySnapshot(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var images []model.Image
	var users []model.ImageUser
	var accounts []model.ImageAccount
	check(t, db.Unscoped().Order("id").Find(&images).Error)
	check(t, db.Unscoped().Order("id").Find(&users).Error)
	check(t, db.Unscoped().Order("id").Find(&accounts).Error)
	data, err := json.Marshal([]any{images, users, accounts})
	check(t, err)
	return string(data)
}

func TestActiveIndexSoftDeletionAndTenantIsolation(t *testing.T) {
	db := integrityDB(t)
	first := model.Image{UserID: 1, ImageLink: "registry.example/shared:v1", TaskType: model.JobTypeCustom}
	check(t, db.Create(&first).Error)
	check(t, EnsureActiveIndex(db))
	check(t, EnsureActiveIndex(db))
	duplicate := model.Image{UserID: 1, ImageLink: first.ImageLink, TaskType: model.JobTypeCustom}
	if err := db.Create(&duplicate).Error; err == nil {
		t.Fatal("index allowed a duplicate active target")
	}
	other := model.Image{UserID: 2, ImageLink: first.ImageLink, TaskType: model.JobTypeCustom}
	check(t, db.Create(&other).Error)
	check(t, db.Delete(&first).Error)
	replacement := model.Image{UserID: 1, ImageLink: first.ImageLink, TaskType: model.JobTypeJupyter}
	check(t, db.Create(&replacement).Error)
	check(t, DropActiveIndex(db))
	check(t, DropActiveIndex(db))
	var deleted model.Image
	check(t, db.Unscoped().First(&deleted, first.ID).Error)
	if !deleted.DeletedAt.Valid {
		t.Fatal("schema rollback restored a deleted image")
	}
}

func TestPreflightDetectsBuildImportOverlap(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(fmt.Sprint(pending), func(t *testing.T) {
			db := integrityDB(t)
			image := model.Image{UserID: 1, ImageLink: "registry.example/alice/overlap:v1", TaskType: model.JobTypeCustom}
			check(t, db.Create(&image).Error)
			if pending {
				check(t, db.Create(&model.ImageBuildSubmission{ID: "pending", UserID: 1, ImageLink: image.ImageLink,
					JobName: "build", Namespace: "builds", State: model.ImageBuildPrepared, Payload: []byte(`{}`)}).Error)
			} else {
				check(t, db.Create(&model.Kaniko{UserID: 1, ImageLink: image.ImageLink, ImagePackName: "build", NameSpace: "builds", Status: model.BuildJobRunning}).Error)
			}
			report, err := Inspect(db)
			check(t, err)
			if len(report.Overlaps) != 1 || report.Overlaps[0].ImageID != image.ID {
				t.Fatalf("overlap missing: %+v", report)
			}
			if err := EnsureActiveIndex(db); err == nil {
				t.Fatal("migration ignored a legacy build/import overlap")
			}
		})
	}
}

func TestInspectSuggestsOnlyIdenticalImports(t *testing.T) {
	db := integrityDB(t)
	for i := 0; i < 2; i++ {
		check(t, db.Create(&model.Image{UserID: 1, ImageLink: "registry.example/alice/same:v1",
			TaskType: model.JobTypeJupyter, ImageSource: model.ImageUploadType}).Error)
	}
	before := integritySnapshot(t, db)
	report, err := Inspect(db)
	check(t, err)
	if len(report.Duplicates) != 1 || report.Duplicates[0].SuggestedKeepID == nil ||
		*report.Duplicates[0].SuggestedKeepID != report.Duplicates[0].Records[0].ID {
		t.Fatal("identical imports have no stable suggested survivor")
	}
	if before != integritySnapshot(t, db) {
		t.Fatal("suggestion changed historical data")
	}
}
