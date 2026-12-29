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
	"encoding/json"
	"testing"

	"github.com/go-gormigrate/gormigrate/v2"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

//nolint:gocyclo // One integration test verifies forward, repeated, rollback, and repeated rollback behavior.
func TestModelDatasetSourceMigrationAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:model_dataset_source_migration?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, statement := range []string{
		`CREATE TABLE datasets (id integer primary key, name text, url text, type text)`,
		`CREATE TABLE model_downloads (id integer primary key, name text, path text, category text)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("create legacy table: %v", err)
		}
	}

	migration := modelDatasetSourceMigration()
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("idempotent migrate: %v", err)
	}
	for _, table := range []any{&model.ModelDatasetSource{}, &model.ModelDatasetDiscovery{}} {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("missing migrated table %T", table)
		}
	}
	for table, value := range map[string]any{
		"datasets":        &model.Dataset{},
		"model_downloads": &model.ModelDownload{},
	} {
		if !db.Table(table).Migrator().HasColumn(value, "ModelDatasetSourceID") {
			t.Fatalf("%s is missing model_dataset_source_id", table)
		}
	}

	if err := migration.Rollback(db); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("idempotent rollback: %v", err)
	}
	if db.Migrator().HasTable(&model.ModelDatasetSource{}) || db.Migrator().HasTable(&model.ModelDatasetDiscovery{}) {
		t.Fatal("source or discovery table remains after rollback")
	}
	if db.Table("datasets").Migrator().HasColumn(&model.Dataset{}, "ModelDatasetSourceID") {
		t.Fatal("datasets.model_dataset_source_id remains after rollback")
	}
	if db.Table("model_downloads").Migrator().HasColumn(&model.ModelDownload{}, "ModelDatasetSourceID") {
		t.Fatal("model_downloads.model_dataset_source_id remains after rollback")
	}
}

//nolint:gocyclo // One integration test verifies creation, backfill, idempotency, and rollback.
func TestModelDownloadSubmissionMigrationAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:model_download_submission_migration?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.ModelDownload{}); err != nil {
		t.Fatalf("create model download table: %v", err)
	}
	active := model.ModelDownload{
		Name: "owner/active", Source: model.ModelSourceModelScope,
		Category: model.DownloadCategoryModel, Revision: "main", Path: "public/Models/owner/active",
		Status: model.ModelDownloadStatusDownloading, CreatorID: 7,
	}
	if err := db.Create(&active).Error; err != nil {
		t.Fatalf("seed active download: %v", err)
	}
	migration := modelDownloadSubmissionMigration()
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("idempotent migrate: %v", err)
	}
	if !db.Migrator().HasTable(&model.ModelDownloadSubmission{}) {
		t.Fatal("model download submission table was not created")
	}
	for _, field := range []string{"Status", "CompletedAt"} {
		if !db.Migrator().HasColumn(&model.ModelDownloadSubmission{}, field) {
			t.Fatalf("model download submission table is missing %s", field)
		}
	}
	var reservations []model.ModelDownloadSubmission
	if err := db.Where("model_download_id = ?", active.ID).Find(&reservations).Error; err != nil {
		t.Fatal(err)
	}
	if len(reservations) != 1 || reservations[0].UserID != active.CreatorID ||
		reservations[0].Status != model.ModelDownloadSubmissionReserved {
		t.Fatalf("active-download backfill = %+v, want one creator reservation", reservations)
	}
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("idempotent rollback: %v", err)
	}
	if db.Migrator().HasTable(&model.ModelDownloadSubmission{}) {
		t.Fatal("model download submission table remains after rollback")
	}
}

func TestStorageQuotaMigrationAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:storage_quota_migration?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	// Avoid tabs in CREATE TABLE DDL because GORM's SQLite DropColumn parser treats '\t' as a quote separator.
	if err := db.Exec(`CREATE TABLE users (id integer primary key, created_at datetime, updated_at datetime, deleted_at datetime, name text, space text)`).Error; err != nil {
		t.Fatalf("create legacy users table: %v", err)
	}

	migration := storageQuotaMigration()
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := migration.Migrate(db); err != nil {
		t.Fatalf("idempotent migrate: %v", err)
	}
	if !db.Table("users").Migrator().HasColumn(&model.User{}, "SpaceQuota") {
		t.Fatal("users.space_quota was not created")
	}
	if !db.Migrator().HasTable(&model.UserSpaceSize{}) {
		t.Fatal("user_space_sizes was not created")
	}

	if err := migration.Rollback(db); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("idempotent rollback: %v", err)
	}
	if db.Table("users").Migrator().HasColumn(&model.User{}, "SpaceQuota") {
		t.Fatal("users.space_quota remains after rollback")
	}
	if db.Migrator().HasTable(&model.UserSpaceSize{}) {
		t.Fatal("user_space_sizes remains after rollback")
	}
}

func TestUploadRecoveryMigrationPreservesExistingStagedBytes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"CREATE TABLE approval_orders (id integer primary key, creator_id integer, created_at datetime, deleted_at datetime, type text)",
		"CREATE TABLE file_upload_sessions (id integer primary key, status text, confirmed_bytes integer, updated_at datetime)",
		"INSERT INTO file_upload_sessions VALUES (1,'Waiting',19,'2026-12-01'),(2,'Completed',41,'2026-12-01')",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	m := uploadRecoveryMigration()
	for range 2 {
		if err := m.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	var reserved []int64
	if err := db.Model(&model.FileUploadSession{}).Order("id").Pluck("stage_reserved_bytes", &reserved).Error; err != nil {
		t.Fatal(err)
	}
	if len(reserved) != 2 || reserved[0] != 19 || reserved[1] != 0 {
		t.Fatalf("migrated reservations = %v", reserved)
	}
	var matched int64
	if err := db.Model(&model.FileUploadSession{}).Where("id=1 AND last_progress_at=updated_at").Count(&matched).Error; err != nil || matched != 1 {
		t.Fatalf("existing retention clock lost: %d, %v", matched, err)
	}
	if err := m.Rollback(db); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasColumn(&model.FileUploadSession{}, "LastProgressAt") {
		t.Fatal("rollback retained the progress field")
	}
}

func TestUserLastLoginMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.Exec(`CREATE TABLE users (id integer primary key, name text, created_at datetime)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO users (id, name, created_at) VALUES (1, 'historical-user', '2020-01-01')`).Error; err != nil {
		t.Fatal(err)
	}
	migration := userLastLoginMigration()
	for range 2 {
		if err := migration.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	var oldUser struct {
		Name        string
		LastLoginAt *string
	}
	if err := db.Table("users").First(&oldUser).Error; err != nil {
		t.Fatal(err)
	}
	if oldUser.Name != "historical-user" || oldUser.LastLoginAt != nil {
		t.Fatal("migration changed historical data or guessed login time")
	}
	for range 2 {
		if err := migration.Rollback(db); err != nil {
			t.Fatal(err)
		}
	}
	if db.Migrator().HasColumn("users", "last_login_at") {
		t.Fatal("rollback kept the login column")
	}
	var count int64
	if err := db.Table("users").Count(&count).Error; err != nil || count != 1 {
		t.Fatal("rollback lost existing users")
	}
}

func TestNoticeMigrationAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:notice_migration?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	migration := noticeMigration()
	for range 2 {
		if err := migration.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	if !db.Migrator().HasTable(&model.Notice{}) {
		t.Fatal("notice table was not created")
	}
	for _, field := range []string{"Title", "Content", "Active"} {
		if !db.Migrator().HasColumn(&model.Notice{}, field) {
			t.Fatalf("notice table is missing %s", field)
		}
	}

	for range 2 {
		if err := migration.Rollback(db); err != nil {
			t.Fatal(err)
		}
	}
	if db.Migrator().HasTable(&model.Notice{}) {
		t.Fatal("notice table remains after rollback")
	}
}

func TestNoticeCapabilityMigrationFromLegacyTable(t *testing.T) {
	db := newLegacyNoticeDB(t)
	migration := noticeCapabilityMigration()
	for range 2 {
		if err := migration.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	assertNoticeCapabilityMigrated(t, db)
	for range 2 {
		if err := migration.Rollback(db); err != nil {
			t.Fatal(err)
		}
	}
	assertNoticeCapabilityRolledBack(t, db)
}

func TestNoticeCapabilityRollbackRefusesPersonalNotifications(t *testing.T) {
	db := newLegacyNoticeDB(t)
	migration := noticeCapabilityMigration()
	if err := migration.Migrate(db); err != nil {
		t.Fatal(err)
	}
	userID := uint(42)
	personal := model.Notice{
		Title:     "personal notice",
		Content:   "personal body",
		Severity:  model.NoticeSeverityNormal,
		Audience:  model.NoticeAudienceUser,
		Source:    model.NoticeSourceAdmin,
		UserID:    &userID,
		CreatedBy: "admin",
		Active:    true,
	}
	if err := db.Create(&personal).Error; err != nil {
		t.Fatal(err)
	}

	if err := migration.Rollback(db); err == nil {
		t.Fatal("rollback succeeded while personal notifications exist")
	}
	for _, field := range []string{"Audience", "UserID", "SourceKey"} {
		if !db.Migrator().HasColumn(&model.Notice{}, field) {
			t.Fatalf("aborted rollback dropped notice column %s", field)
		}
	}
	if !db.Migrator().HasTable(&model.NoticeRead{}) {
		t.Fatal("aborted rollback dropped notice_reads")
	}
	var personalCount int64
	if err := db.Model(&model.Notice{}).Where("audience = ?", model.NoticeAudienceUser).Count(&personalCount).Error; err != nil || personalCount != 1 {
		t.Fatalf("personal notice count = %d, err=%v", personalCount, err)
	}

	if err := db.Unscoped().Delete(&personal).Error; err != nil {
		t.Fatal(err)
	}
	if err := migration.Rollback(db); err != nil {
		t.Fatalf("rollback after removing personal notifications failed: %v", err)
	}
	if db.Migrator().HasColumn(&model.Notice{}, "Audience") {
		t.Fatal("rollback kept Audience after personal notifications were removed")
	}
}

func newLegacyNoticeDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:notice_capability_migration?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.Exec(`CREATE TABLE notices (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME,
		title TEXT NOT NULL,
		content TEXT NOT NULL,
		active NUMERIC NOT NULL DEFAULT true
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO notices (title, content, active) VALUES (?, ?, ?)`,
		"legacy notice", "legacy body", true).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func assertNoticeCapabilityMigrated(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, field := range []string{
		"Category", "Severity", "Audience", "UserID", "Source", "SourceKey",
		"TemplateKey", "TemplateParams", "RelatedType", "RelatedID", "CreatedBy",
	} {
		if !db.Migrator().HasColumn(&model.Notice{}, field) {
			t.Fatalf("notice capability migration is missing %s", field)
		}
	}
	if !db.Migrator().HasTable(&model.NoticeRead{}) {
		t.Fatal("notice_reads table was not created")
	}
	var legacy model.Notice
	if err := db.First(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if legacy.Title != "legacy notice" || legacy.Severity != model.NoticeSeverityNormal ||
		legacy.Audience != model.NoticeAudiencePlatform || legacy.Source != model.NoticeSourceAdmin {
		t.Fatalf("legacy notice defaults were not applied: %+v", legacy)
	}
}

func assertNoticeCapabilityRolledBack(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, field := range []string{"Category", "Severity", "Audience", "UserID", "Source", "SourceKey"} {
		if db.Migrator().HasColumn(&model.Notice{}, field) {
			t.Fatalf("rollback kept notice column %s", field)
		}
	}
	if db.Migrator().HasTable(&model.NoticeRead{}) {
		t.Fatal("notice_reads remains after rollback")
	}
	var legacy model.Notice
	if err := db.First(&legacy).Error; err != nil {
		t.Fatal("rollback lost the legacy notice row")
	}
}
func TestBuildDownloadClientInfoMigrationAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:build_download_client_info_migration?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, statement := range []string{
		`CREATE TABLE kanikos (id integer primary key)`,
		`CREATE TABLE model_downloads (id integer primary key)`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("create legacy table: %v", err)
		}
	}

	migration := buildDownloadClientInfoMigration()
	for attempt := 0; attempt < 2; attempt++ {
		if err := migration.Migrate(db); err != nil {
			t.Fatalf("migrate attempt %d: %v", attempt+1, err)
		}
	}
	for table, value := range map[string]any{
		"kanikos":         &model.Kaniko{},
		"model_downloads": &model.ModelDownload{},
	} {
		if !db.Table(table).Migrator().HasColumn(value, "ClientInfo") {
			t.Fatalf("%s is missing client_info", table)
		}
	}

	for attempt := 0; attempt < 2; attempt++ {
		if err := migration.Rollback(db); err != nil {
			t.Fatalf("rollback attempt %d: %v", attempt+1, err)
		}
	}
	for table, value := range map[string]any{
		"kanikos":         &model.Kaniko{},
		"model_downloads": &model.ModelDownload{},
	} {
		if db.Table(table).Migrator().HasColumn(value, "ClientInfo") {
			t.Fatalf("%s retained client_info after rollback", table)
		}
	}
}

func TestNoticeMigrationIDsAreUnique(t *testing.T) {
	ids := map[string]string{}
	for name, id := range map[string]string{
		"noticeMigration":                  noticeMigration().ID,
		"noticeCapabilityMigration":        noticeCapabilityMigration().ID,
		"buildDownloadClientInfoMigration": buildDownloadClientInfoMigration().ID,
		"imageBuildRecoveryMigration":      imageBuildRecoveryMigration().ID,
		"userRecoveryMigration":            userRecoveryMigration().ID,
	} {
		if other, ok := ids[id]; ok {
			t.Fatalf("migration ID %q is shared by %s and %s", id, other, name)
		}
		ids[id] = name
	}
}
func TestImageBuildRecoveryMigrationAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	assertImageBuildRecoveryMigration(t, db)
}

func assertImageBuildRecoveryMigration(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec("CREATE TABLE kanikos (id integer primary key, image_pack_name text, status text)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO kanikos (id,image_pack_name,status) VALUES (1,?,?)", "legacy", model.BuildJobFailed).Error; err != nil {
		t.Fatal(err)
	}
	migration := imageBuildRecoveryMigration()
	for range 2 {
		if err := migration.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	if !db.Migrator().HasColumn(&model.Kaniko{}, "Submission") {
		t.Fatal("recovery column missing")
	}
	for range 2 {
		if err := migration.Rollback(db); err != nil {
			t.Fatal(err)
		}
	}
	if db.Migrator().HasColumn(&model.Kaniko{}, "Submission") {
		t.Fatal("rollback retained recovery column")
	}
	var status string
	if err := db.Table("kanikos").Select("status").Where("id = ?", 1).Scan(&status).Error; err != nil {
		t.Fatal(err)
	}
	if status != string(model.BuildJobFailed) {
		t.Fatal("migration changed historical build")
	}
}

func TestImageTargetMigrationAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	assertImageHistorySurvivesMigration(t, db)
}

// assertImageHistorySurvivesMigration exercises the upgrade with duplicate imports,
// an overlapping active build, and deleted records and grants from older releases.
func assertImageHistorySurvivesMigration(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, statement := range []string{
		"CREATE TABLE images (id integer primary key, user_id integer, image_link text, task_type text, description text, is_public boolean, deleted_at timestamp)",
		"CREATE TABLE image_users (id integer primary key, image_id integer, user_id integer, deleted_at timestamp)",
		"CREATE TABLE image_accounts (id integer primary key, image_id integer, account_id integer, deleted_at timestamp)",
		"CREATE TABLE kanikos (id integer primary key, user_id integer, image_link text, image_pack_name text, status text)",
		"INSERT INTO images VALUES (1,1,'registry.example/alice/history:v1','jupyter','first',false,NULL), (2,1,'registry.example/alice/history:v1','custom','second',true,NULL), (3,1,'registry.example/alice/history:v1','custom','archived',false,'2026-01-01 00:00:00')",
		"INSERT INTO image_users VALUES (1,1,2,NULL), (2,2,3,'2026-01-01 00:00:00')",
		"INSERT INTO image_accounts VALUES (1,1,1,NULL), (2,2,2,'2026-01-01 00:00:00')",
		"INSERT INTO kanikos VALUES (1,1,'registry.example/alice/history:v1','legacy-build','Running')",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	before := imageMigrationSnapshot(t, db)
	migration := gormigrate.New(db, gormigrate.DefaultOptions, []*gormigrate.Migration{imageBuildRecoveryMigration()})
	for range 2 {
		if err := migration.Migrate(); err != nil {
			t.Fatalf("upgrade with historical conflicts: %v", err)
		}
	}
	if !db.Migrator().HasColumn(&model.Kaniko{}, "Submission") {
		t.Fatal("upgrade did not add recovery data column")
	}
	if db.Migrator().HasIndex(&model.Image{}, "idx_images_owner_link_active") {
		t.Fatal("upgrade created a historical-data constraint")
	}
	if before != imageMigrationSnapshot(t, db) {
		t.Fatal("upgrade changed historical records or grants")
	}
	if err := migration.RollbackLast(); err != nil {
		t.Fatal(err)
	}
	if before != imageMigrationSnapshot(t, db) {
		t.Fatal("rollback changed historical records or grants")
	}
}

func imageMigrationSnapshot(t *testing.T, db *gorm.DB) string {
	t.Helper()
	snapshot := make(map[string][]map[string]any)
	for _, table := range []string{"images", "image_users", "image_accounts", "kanikos"} {
		columns := "*"
		if table == "kanikos" {
			columns = "id, user_id, image_link, image_pack_name, status"
		}
		var rows []map[string]any
		if err := db.Table(table).Select(columns).Order("id").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		snapshot[table] = rows
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAuthenticationRecoveryMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	requireRecoveryMigrationNoError(t, err)
	conn, err := db.DB()
	requireRecoveryMigrationNoError(t, err)
	defer conn.Close()
	requireRecoveryMigrationNoError(t, db.Exec(`CREATE TABLE users (id integer primary key, name text, space text, deleted_at datetime)`).Error)
	requireRecoveryMigrationNoError(t, db.Exec(`INSERT INTO users VALUES (7, 'old-user', 'old-space', '2026-01-01')`).Error)
	migration := userRecoveryMigration()
	for range 2 {
		requireRecoveryMigrationNoError(t, migration.Migrate(db))
	}
	var row struct {
		ID             uint
		Name           string
		Space          string
		DeletedAt      *string
		SessionVersion uint
		LDAPIdentity   string
	}
	requireRecoveryMigrationNoError(t, db.Table("users").First(&row).Error)
	if row.ID != 7 || row.Name != "old-user" || row.Space != "old-space" || row.DeletedAt == nil || row.SessionVersion != 0 || row.LDAPIdentity != "" {
		t.Fatal("migration changed historical identity or guessed a directory identifier")
	}
	for range 2 {
		requireRecoveryMigrationNoError(t, migration.Rollback(db))
	}
	if db.Migrator().HasColumn("users", "session_version") || db.Migrator().HasColumn("users", "ldap_identity") {
		t.Fatal("rollback kept recovery columns")
	}
}
func requireRecoveryMigrationNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
