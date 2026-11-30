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
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/raids-lab/crater/dao/model"
)

// TestJobClientIdentityMigrationPostgres exercises the upgrade path against a
// real PostgreSQL database. Set CRATER_TEST_POSTGRES_DSN to enable it.
func TestJobClientIdentityMigrationPostgres(t *testing.T) {
	db, schema := openPostgresMigrationDB(t)
	createLegacyJobsTable(t, db)

	testClientIdentityMigrationUp(t, db, schema)
	testClientIdentityMigrationRollback(t, db, schema)
}

func openPostgresMigrationDB(t *testing.T) (db *gorm.DB, schema string) {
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

	schema = fmt.Sprintf("job_client_identity_%d", time.Now().UnixNano())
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

func createLegacyJobsTable(t *testing.T, db *gorm.DB) {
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

func testClientIdentityMigrationUp(t *testing.T, db *gorm.DB, schema string) {
	t.Helper()

	migration := jobClientIdentityMigration()
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("idempotent migrate: %v", err)
	}

	assertLegacyJobUnknown(t, db)
	assertJobClientColumns(t, db, schema, 1)
}

func testClientIdentityMigrationRollback(t *testing.T, db *gorm.DB, schema string) {
	t.Helper()

	migration := jobClientIdentityMigration()
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("idempotent rollback: %v", err)
	}

	assertJobClientColumns(t, db, schema, 0)
}

func assertLegacyJobUnknown(t *testing.T, db *gorm.DB) {
	t.Helper()

	var clientType string
	var clientVersion sql.NullString
	if err := db.Raw(`SELECT client_type, client_version FROM jobs WHERE job_name = ?`, "legacy-job").
		Row().
		Scan(&clientType, &clientVersion); err != nil {
		t.Fatalf("read migrated job: %v", err)
	}
	if clientType != string(model.ClientTypeUnknown) {
		t.Fatalf("client_type = %q, want %q", clientType, model.ClientTypeUnknown)
	}
	if clientVersion.Valid {
		t.Fatalf("client_version = %q, want NULL", clientVersion.String)
	}
}

func assertJobClientColumns(t *testing.T, db *gorm.DB, schema string, want int64) {
	t.Helper()

	for _, field := range []string{"client_type", "client_version"} {
		var count int64
		if err := db.Raw(`SELECT count(*) FROM information_schema.columns
			WHERE table_schema = ? AND table_name = 'jobs' AND column_name = ?`, schema, field).
			Scan(&count).Error; err != nil {
			t.Fatalf("check column %s: %v", field, err)
		}
		if count != want {
			t.Fatalf("jobs.%s count = %d, want %d", field, count, want)
		}
	}
}
