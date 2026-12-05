package main

import (
	"testing"
	"time"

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
	change := servingBillingChangeMigration()
	for range 2 {
		if err := change.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	if !db.Migrator().HasTable(&model.ServingBillingChange{}) {
		t.Fatal("billing history missing")
	}
	if err := change.Rollback(db); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable(&model.ServingBillingChange{}) {
		t.Fatal("billing history rollback failed")
	}
	if err := db.First(&price, price.ID).Error; err != nil || price.UnitPrice != 23 {
		t.Fatalf("existing price history changed: %v", err)
	}
}
