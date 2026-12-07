package main

import (
	"time"

	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

func servingUsageMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID:       "202610041200",
		Migrate:  func(tx *gorm.DB) error { return createTableIfMissing(tx, &model.ServingUsage{}) },
		Rollback: func(tx *gorm.DB) error { return dropTableIfPresent(tx, &model.ServingUsage{}) },
	}
}

func servingPriceChangeMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID:       "202612020001",
		Migrate:  func(tx *gorm.DB) error { return createTableIfMissing(tx, &model.ServingPriceChange{}) },
		Rollback: func(tx *gorm.DB) error { return dropTableIfPresent(tx, &model.ServingPriceChange{}) },
	}
}

func servingBillingChangeMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID:       "202612060002",
		Migrate:  func(tx *gorm.DB) error { return createTableIfMissing(tx, &model.ServingBillingChange{}) },
		Rollback: func(tx *gorm.DB) error { return dropTableIfPresent(tx, &model.ServingBillingChange{}) },
	}
}

func modelDeploymentGrantMigration() *gormigrate.Migration {
	type userDeploymentGrant struct {
		ModelDeploymentEnabled bool `gorm:"not null;default:false"`
	}
	return &gormigrate.Migration{
		ID: "202612070001",
		Migrate: func(tx *gorm.DB) error {
			return addColumnIfMissing(tx, "users", &userDeploymentGrant{}, "ModelDeploymentEnabled")
		},
		Rollback: func(tx *gorm.DB) error {
			return dropColumnIfPresent(tx, "users", &userDeploymentGrant{}, "ModelDeploymentEnabled")
		},
	}
}

func servingSettlementBlockedMigration() *gormigrate.Migration {
	type checkpoint struct{ SettlementBlockedAt *time.Time }
	return &gormigrate.Migration{
		ID: "202612070002",
		Migrate: func(tx *gorm.DB) error {
			return addColumnIfMissing(tx, "serving_usages", &checkpoint{}, "SettlementBlockedAt")
		},
		Rollback: func(tx *gorm.DB) error {
			return dropColumnIfPresent(tx, "serving_usages", &checkpoint{}, "SettlementBlockedAt")
		},
	}
}

// Existing cursors and charges keep their original values. Only newly metered
// intervals contribute a fractional remainder after the upgrade.
func settlementFractionMigration() *gormigrate.Migration {
	type checkpoint struct {
		BillingFraction string `gorm:"type:text;not null;default:''"`
	}
	return &gormigrate.Migration{
		ID: "202612070003",
		Migrate: func(tx *gorm.DB) error {
			if err := addColumnIfMissing(tx, "jobs", &checkpoint{}, "BillingFraction"); err != nil {
				return err
			}
			return addColumnIfMissing(tx, "serving_usages", &checkpoint{}, "BillingFraction")
		},
		Rollback: func(tx *gorm.DB) error {
			if err := dropColumnIfPresent(tx, "serving_usages", &checkpoint{}, "BillingFraction"); err != nil {
				return err
			}
			return dropColumnIfPresent(tx, "jobs", &checkpoint{}, "BillingFraction")
		},
	}
}
