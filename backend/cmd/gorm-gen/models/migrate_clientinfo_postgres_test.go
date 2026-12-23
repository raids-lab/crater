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

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
)

// TestImageBuildSubmissionMigrationPostgres verifies the new table's unique key and rollback.
func TestImageBuildSubmissionMigrationPostgres(t *testing.T) {
	db, _ := openClientInfoMigrationDB(t)
	migration := imageBuildSubmissionMigration()
	for attempt := 0; attempt < 2; attempt++ {
		if err := migration.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"first", "duplicate"} {
		row := model.ImageBuildSubmission{ID: id, ImageLink: "registry.example/alice/image:v1", UserID: 1,
			Namespace: "builds", JobName: id, State: model.ImageBuildPrepared, Payload: []byte(`{}`)}
		err := db.Create(&row).Error
		if (id == "first" && err != nil) || (id == "duplicate" && err == nil) {
			t.Fatalf("reservation %s: %v", id, err)
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := migration.Rollback(db); err != nil {
			t.Fatal(err)
		}
	}
	if db.Migrator().HasTable(&model.ImageBuildSubmission{}) {
		t.Fatal("rollback retained image build submissions")
	}
}

// TestJobClientInfoMigrationPostgres exercises the upgrade path against a real
// PostgreSQL database. Set CRATER_TEST_POSTGRES_DSN to enable it.
func TestJobClientInfoMigrationPostgres(t *testing.T) {
	db, schema := openClientInfoMigrationDB(t)
	createClientInfoLegacyJobs(t, db)

	testClientInfoMigrationUp(t, db, schema)
	testClientInfoMigrationRollback(t, db, schema)
}

// TestJobClientInfoPersistencePostgres verifies that the reconciler helper
// carries both CLI and Web metadata from annotations into the JSONB column.
func TestJobClientInfoPersistencePostgres(t *testing.T) {
	db, _ := openClientInfoMigrationDB(t)
	createClientInfoLegacyJobs(t, db)
	if err := jobClientInfoMigration().Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	tests := []struct {
		name string
		info util.ClientInfo
	}{
		{
			name: "cli",
			info: util.ClientInfo{Type: model.ClientTypeCLI, Version: "1.4.1"},
		},
		{
			name: "web",
			info: util.ClientInfo{
				Type:    model.ClientTypeWeb,
				OS:      "Windows",
				Browser: "Chrome",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			annotations := map[string]string{}
			vcjobservice.ApplyClientInfoAnnotations(annotations, tt.info)
			job := &batch.Job{ObjectMeta: metav1.ObjectMeta{Annotations: annotations}}
			record := &model.Job{}
			vcjobservice.ApplyClientInfoToRecord(record, job)
			if record.ClientInfo == nil {
				t.Fatal("record client_info is nil")
			}

			jobName := "persist-" + tt.name
			if err := db.Exec(
				`INSERT INTO jobs (job_name, status, client_info) VALUES (?, 'Pending', ?::jsonb)`,
				jobName, string(record.ClientInfo),
			).Error; err != nil {
				t.Fatalf("insert job: %v", err)
			}

			var raw []byte
			if err := db.Raw(`SELECT client_info FROM jobs WHERE job_name = ?`, jobName).
				Row().
				Scan(&raw); err != nil {
				t.Fatalf("read client_info: %v", err)
			}
			var got util.ClientInfo
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("decode client_info: %v", err)
			}
			if got != tt.info {
				t.Fatalf("client_info = %+v, want %+v", got, tt.info)
			}
		})
	}
}

func openClientInfoMigrationDB(t *testing.T) (db *gorm.DB, schema string) {
	t.Helper()

	dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("CRATER_TEST_POSTGRES_DSN is not set")
	}

	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	adminSQL, err := admin.DB()
	if err != nil {
		t.Fatalf("get postgres handle: %v", err)
	}
	t.Cleanup(func() {
		_ = adminSQL.Close()
	})

	schema = fmt.Sprintf("job_client_info_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE").Error; err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})

	db, err = gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open postgres schema: %v", err)
	}
	dbSQL, err := db.DB()
	if err != nil {
		t.Fatalf("get schema handle: %v", err)
	}
	dbSQL.SetMaxOpenConns(1)
	dbSQL.SetMaxIdleConns(1)
	t.Cleanup(func() {
		_ = dbSQL.Close()
	})
	if err := db.Exec("SET search_path TO " + schema).Error; err != nil {
		t.Fatalf("set search_path: %v", err)
	}

	return db, schema
}

func createClientInfoLegacyJobs(t *testing.T, db *gorm.DB) {
	t.Helper()

	if err := db.Exec(`CREATE TABLE jobs (
		id bigserial PRIMARY KEY,
		job_name varchar(256) NOT NULL,
		status varchar(64) NOT NULL DEFAULT 'Pending',
		created_at timestamptz NOT NULL DEFAULT now()
	)`).Error; err != nil {
		t.Fatalf("create legacy jobs table: %v", err)
	}
	if err := db.Exec(`INSERT INTO jobs (job_name, status) VALUES ('legacy-job', 'Completed')`).Error; err != nil {
		t.Fatalf("seed legacy job: %v", err)
	}
}

func testClientInfoMigrationUp(t *testing.T, db *gorm.DB, schema string) {
	t.Helper()

	migration := jobClientInfoMigration()
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("idempotent migrate: %v", err)
	}

	assertClientInfoColumn(t, db, schema, 1)
	var clientInfo sql.NullString
	if err := db.Raw(`SELECT client_info FROM jobs WHERE job_name = ?`, "legacy-job").
		Row().
		Scan(&clientInfo); err != nil {
		t.Fatalf("read migrated job: %v", err)
	}
	if clientInfo.Valid {
		t.Fatalf("client_info = %q, want NULL", clientInfo.String)
	}
}

func testClientInfoMigrationRollback(t *testing.T, db *gorm.DB, schema string) {
	t.Helper()

	migration := jobClientInfoMigration()
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("idempotent rollback: %v", err)
	}

	assertClientInfoColumn(t, db, schema, 0)
}

func assertClientInfoColumn(t *testing.T, db *gorm.DB, schema string, want int64) {
	t.Helper()

	var count int64
	if err := db.Raw(`SELECT count(*) FROM information_schema.columns
		WHERE table_schema = ? AND table_name = 'jobs' AND column_name = 'client_info'`, schema).
		Scan(&count).Error; err != nil {
		t.Fatalf("check client_info column: %v", err)
	}
	if count != want {
		t.Fatalf("jobs.client_info count = %d, want %d", count, want)
	}
}

func legacyImageTargetMigrationDB(t *testing.T) (*gorm.DB, *model.Image) {
	t.Helper()
	db, _ := openClientInfoMigrationDB(t)
	if err := db.AutoMigrate(&model.Image{}); err != nil {
		t.Fatal(err)
	}
	user := model.User{Model: gorm.Model{ID: 1}, Name: "alice", Nickname: "Alice", Role: model.RoleUser, Status: model.StatusActive, Space: "/tmp/alice"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	first := model.Image{UserID: 1, ImageLink: "registry.example/alice/history:v1", ImageSource: model.ImageUploadType, TaskType: model.JobTypeJupyter}
	second := model.Image{UserID: 1, ImageLink: first.ImageLink, ImageSource: model.ImageUploadType, TaskType: model.JobTypeCustom}
	if err := db.Create(&first).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	return db, &second
}

func TestImageTargetMigrationPostgres(t *testing.T) {
	db, second := legacyImageTargetMigrationDB(t)
	migration := imageTargetMigration()
	if err := migration.Migrate(db); err == nil {
		t.Fatal("migration accepted historical duplicates")
	}
	if db.Migrator().HasIndex(&model.Image{}, "idx_images_owner_link_active") {
		t.Fatal("failed migration retained the index")
	}
	var history []model.Image
	if err := db.Find(&history).Error; err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].TaskType == history[1].TaskType {
		t.Fatal("failed migration changed historical metadata")
	}
	// Simulate separately reviewed archival, not automatic migration cleanup.
	if err := db.Delete(&second).Error; err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := migration.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	duplicate := model.Image{UserID: 1, ImageLink: second.ImageLink, ImageSource: model.ImageUploadType, TaskType: model.JobTypeCustom}
	if err := db.Create(&duplicate).Error; err == nil {
		t.Fatal("index allowed a duplicate active image")
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := migration.Rollback(db); err != nil {
			t.Fatal(err)
		}
	}
	if db.Migrator().HasIndex(&model.Image{}, "idx_images_owner_link_active") {
		t.Fatal("rollback retained the index")
	}
	var deleted model.Image
	if err := db.Unscoped().First(&deleted, second.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !deleted.DeletedAt.Valid {
		t.Fatal("rollback restored an archived image")
	}
}
