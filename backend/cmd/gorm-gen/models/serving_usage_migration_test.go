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
