package main

import (
	"testing"
	"time"

	"github.com/go-gormigrate/gormigrate/v2"

	"github.com/raids-lab/crater/dao/model"
)

func TestServingBillingHistoryMigrationPostgres(t *testing.T) {
	db, _ := openClientInfoMigrationDB(t)
	if err := servingUsageMigration().Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := servingPriceChangeMigration().Migrate(db); err != nil {
		t.Fatal(err)
	}
	price := model.ServingPriceChange{ResourceName: "cpu", EffectiveAt: time.Now(), UnitPrice: 23}
	if err := db.Create(&price).Error; err != nil {
		t.Fatal(err)
	}
	// Simulate an upgrade from main, where the upload recovery migration has already run.
	if err := db.Exec("CREATE TABLE migrations (id varchar(255) PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO migrations (id) VALUES (?)", uploadRecoveryMigration().ID).Error; err != nil {
		t.Fatal(err)
	}
	migrations := gormigrate.New(db, gormigrate.DefaultOptions, []*gormigrate.Migration{servingBillingChangeMigration()})
	for range 2 {
		if err := migrations.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	if !db.Migrator().HasTable(&model.ServingBillingChange{}) {
		t.Fatal("billing history missing")
	}
	if err := migrations.RollbackLast(); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable(&model.ServingBillingChange{}) {
		t.Fatal("billing history rollback failed")
	}
	if err := db.First(&price, price.ID).Error; err != nil || price.UnitPrice != 23 {
		t.Fatalf("existing price history changed: %v", err)
	}
}

func TestServingBlockedSettlementMigrationPostgres(t *testing.T) {
	db, _ := openClientInfoMigrationDB(t)
	if err := db.Exec("CREATE TABLE serving_usages (pod_uid text PRIMARY KEY, billed_points_total bigint)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO serving_usages VALUES ('legacy-pod', 42)").Error; err != nil {
		t.Fatal(err)
	}
	migration := servingSettlementBlockedMigration()
	for range 2 {
		if err := migration.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	var usage model.ServingUsage
	if err := db.Select("pod_uid", "billed_points_total", "settlement_blocked_at").Take(&usage).Error; err != nil ||
		usage.PodUID != "legacy-pod" || usage.BilledPointsTotal != 42 || usage.SettlementBlockedAt != nil {
		t.Fatalf("existing usage changed: %+v: %v", usage, err)
	}
	if err := migration.Rollback(db); err != nil || db.Migrator().HasColumn("serving_usages", "settlement_blocked_at") {
		t.Fatalf("rollback did not remove the marker: %v", err)
	}
}
