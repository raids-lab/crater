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

func TestSettlementFractionMigrationPostgres(t *testing.T) {
	db, _ := openClientInfoMigrationDB(t)
	for _, sql := range []string{
		"CREATE TABLE jobs (job_name text PRIMARY KEY, last_settled_at timestamptz, billed_points_total bigint)",
		"CREATE TABLE serving_usages (pod_uid text PRIMARY KEY, last_settled_at timestamptz, billed_points_total bigint)",
		"INSERT INTO jobs VALUES ('v145-job', '2026-06-01 01:30:00+00', 7250000)",
		"INSERT INTO serving_usages VALUES ('existing-pod', '2026-06-01 01:30:00+00', 8050000)",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	migration := settlementFractionMigration()
	for range 2 {
		if err := migration.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	for table, want := range map[string]int64{"jobs": 7_250_000, "serving_usages": 8_050_000} {
		var row struct {
			LastSettledAt     time.Time
			BilledPointsTotal int64
			BillingFraction   string
		}
		if err := db.Table(table).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.BilledPointsTotal != want || row.BillingFraction != "" ||
			!row.LastSettledAt.Equal(time.Date(2026, 6, 1, 1, 30, 0, 0, time.UTC)) {
			t.Errorf("existing %s checkpoint changed: %+v", table, row)
		}
	}
	if err := migration.Rollback(db); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasColumn("jobs", "billing_fraction") || db.Migrator().HasColumn("serving_usages", "billing_fraction") {
		t.Fatal("rollback left a fraction column behind")
	}
}
