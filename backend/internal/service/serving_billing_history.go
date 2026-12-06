package service

import (
	"context"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

func servingBillingEnabled(ctx context.Context, tx *gorm.DB) (bool, error) {
	var flags []model.SystemConfig
	names := []string{model.ConfigKeyEnableBillingFeature, model.ConfigKeyEnableBillingActive}
	if err := tx.WithContext(ctx).Where("key IN ?", names).Find(&flags).Error; err != nil {
		return false, err
	}
	if len(flags) != len(names) {
		return false, nil
	}
	for _, flag := range flags {
		enabled, err := strconv.ParseBool(flag.Value)
		if err != nil {
			return false, err
		}
		if !enabled {
			return false, nil
		}
	}
	return true, nil
}

// Take the lock before any Pod or balance locks. Concurrent observations share it;
// a configuration transaction timestamps its change after earlier observations commit.
func lockServingBillingTimeline(tx *gorm.DB, exclusive bool) error {
	if tx.Name() != "postgres" {
		return nil
	}
	if exclusive {
		return tx.Exec("SELECT pg_advisory_xact_lock(?)", servingBillingTimelineLockKey).Error
	}
	return tx.Exec("SELECT pg_advisory_xact_lock_shared(?)", servingBillingTimelineLockKey).Error
}

const servingBillingTimelineLockKey int64 = 0x43524154455242

func chargeEnabledServingIntervals(
	ctx context.Context,
	tx *gorm.DB,
	usage *model.ServingUsage,
	prices map[string]int64,
	start, end time.Time,
) (int64, error) {
	var changes []model.ServingBillingChange
	if err := tx.Where("effective_at > ?", start).Order("effective_at, id").Find(&changes).Error; err != nil {
		return 0, err
	}
	enabled, err := servingBillingEnabled(ctx, tx)
	if err != nil {
		return 0, err
	}
	if len(changes) > 0 {
		enabled = changes[0].PreviousEnabled
	}
	var cost int64
	charge := func(until time.Time) error {
		if enabled && until.After(start) {
			_, delta, err := servingChargeAtRates(tx, usage.Resources.Data(), usage.BilledPointsTotal+cost, prices, until, until.Sub(start))
			if err != nil {
				return err
			}
			cost += delta
		}
		start = until
		return nil
	}
	for _, change := range changes {
		if !change.EffectiveAt.Before(end) {
			break
		}
		if err := charge(change.EffectiveAt); err != nil {
			return 0, err
		}
		enabled = change.Enabled
	}
	if err := charge(end); err != nil {
		return 0, err
	}
	return cost, nil
}
