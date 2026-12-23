package service

import (
	"context"
	"math"
	"math/big"
	"sort"
	"strconv"
	"time"

	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

// Keep a single rate and enablement snapshot for each settlement transaction.
type billingTimeline struct {
	prices       map[string]int64
	priceChanges []model.ServingPriceChange
	switches     []model.ServingBillingChange
	enabled      bool
	freeMinutes  int
}

func loadUnitPrices(ctx context.Context, db *query.Query) (map[string]int64, error) {
	price := db.Resource
	rows, err := price.WithContext(ctx).Where(price.DeletedAt.IsNull()).Find()
	if err != nil {
		return nil, err
	}
	prices := make(map[string]int64, len(rows))
	for _, row := range rows {
		prices[row.ResourceName] = row.UnitPrice
	}
	return prices, nil
}

func loadBillingTimeline(ctx context.Context, tx *gorm.DB, since time.Time) (billingTimeline, error) {
	timeline := billingTimeline{
		freeMinutes: getSystemIntWithTx(ctx, tx, model.ConfigKeyBillingJobFreeMinutes, defaultBillingJobFreeMinutes),
	}
	var err error
	timeline.prices, err = loadUnitPrices(ctx, query.Use(tx))
	if err != nil {
		return timeline, err
	}
	timeline.enabled, err = billingEnabledTx(ctx, tx)
	if err != nil {
		return timeline, err
	}
	if err := tx.Where("effective_at > ?", since).Order("effective_at, id").Find(&timeline.switches).Error; err != nil {
		return timeline, err
	}
	err = tx.Where("effective_at > ?", since).Order("effective_at, id").Find(&timeline.priceChanges).Error
	return timeline, err
}

// charge reconstructs the rates and enabled state at start, then walks both
// histories in time order. Rounding happens only after all intervals are added.
func (t billingTimeline) charge(resources v1.ResourceList, start, end time.Time) *big.Rat {
	total := new(big.Rat)
	if !end.After(start) {
		return total
	}
	priceIndex := sort.Search(len(t.priceChanges), func(i int) bool { return t.priceChanges[i].EffectiveAt.After(start) })
	switchIndex := sort.Search(len(t.switches), func(i int) bool { return t.switches[i].EffectiveAt.After(start) })
	prices := t.pricesAt(resources, priceIndex)
	enabled := t.enabled
	if switchIndex < len(t.switches) {
		enabled = t.switches[switchIndex].PreviousEnabled
	}
	for start.Before(end) {
		next := end
		if priceIndex < len(t.priceChanges) && t.priceChanges[priceIndex].EffectiveAt.Before(next) {
			next = t.priceChanges[priceIndex].EffectiveAt
		}
		if switchIndex < len(t.switches) && t.switches[switchIndex].EffectiveAt.Before(next) {
			next = t.switches[switchIndex].EffectiveAt
		}
		if enabled {
			total.Add(total, calcJobCostMicroPoints(resources, prices, next.Sub(start)))
		}
		start = next
		for priceIndex < len(t.priceChanges) && t.priceChanges[priceIndex].EffectiveAt.Equal(next) {
			change := t.priceChanges[priceIndex]
			if _, relevant := prices[change.ResourceName]; relevant {
				prices[change.ResourceName] = change.UnitPrice
			}
			priceIndex++
		}
		for switchIndex < len(t.switches) && t.switches[switchIndex].EffectiveAt.Equal(next) {
			enabled = t.switches[switchIndex].Enabled
			switchIndex++
		}
	}
	return total
}

// Rewind the current prices for the resources used by this workload.
func (t billingTimeline) pricesAt(resources v1.ResourceList, nextChange int) map[string]int64 {
	if nextChange == len(t.priceChanges) {
		return t.prices
	}
	prices := make(map[string]int64, len(resources))
	for name := range resources {
		prices[string(name)] = t.prices[string(name)]
	}
	for i := len(t.priceChanges) - 1; i >= nextChange; i-- {
		change := t.priceChanges[i]
		if _, relevant := prices[change.ResourceName]; relevant {
			prices[change.ResourceName] = change.PreviousPrice
		}
	}
	return prices
}

func settlementStart(startAt time.Time, previous *time.Time) time.Time {
	if previous != nil && previous.After(startAt) {
		return *previous
	}
	return startAt
}

func computeSettlementWindow(startAt time.Time, previous *time.Time, settleAt time.Time, freeMinutes int) (
	billableDuration time.Duration, billedUntil time.Time, ok bool,
) {
	// PostgreSQL persists timestamps at microsecond precision.
	settleAt = settleAt.Truncate(time.Microsecond)
	start := settlementStart(startAt, previous)
	if startAt.IsZero() || !settleAt.After(start) {
		return 0, time.Time{}, false
	}
	freeUntil := startAt.Add(time.Duration(max(freeMinutes, 0)) * time.Minute)
	if start.Before(freeUntil) {
		start = freeUntil
	}
	return max(settleAt.Sub(start), 0), settleAt, true
}

func calcJobCostMicroPoints(resources v1.ResourceList, prices map[string]int64, duration time.Duration) *big.Rat {
	total := new(big.Rat)
	if duration <= 0 {
		return total
	}
	for name, qty := range resources {
		price := prices[string(name)]
		if price <= 0 {
			continue
		}
		amount, err := quantityToRat(qty)
		if err != nil || amount.Sign() <= 0 {
			continue
		}
		total.Add(total, amount.Mul(amount, big.NewRat(price, resourceUnitDivisor(name))))
	}
	return total.Mul(total, big.NewRat(duration.Nanoseconds(), int64(time.Hour)))
}

// roundSettlement carries only the fraction below one micro-point. Whole
// micro-points, the remainder and the cursor are committed in the same transaction.
func roundSettlement(amount *big.Rat, billed int64, previousFraction string) (cost int64, remainder string, err error) {
	if previousFraction != "" {
		fraction, ok := new(big.Rat).SetString(previousFraction)
		if !ok || fraction.Sign() < 0 || fraction.Cmp(big.NewRat(1, 1)) >= 0 {
			return 0, "", bizerr.Internal.DatabaseError.New("invalid stored billing fraction")
		}
		amount.Add(amount, fraction)
	}
	whole := new(big.Int).Quo(amount.Num(), amount.Denom())
	if !whole.IsInt64() || whole.Int64() > math.MaxInt64-billed {
		return 0, "", bizerr.Internal.ServiceError.New("billing total exceeds the micro-point range")
	}
	cost = whole.Int64()
	amount.Sub(amount, big.NewRat(cost, 1))
	if amount.Sign() == 0 {
		return cost, "", nil
	}
	return cost, amount.RatString(), nil
}

func billingEnabledTx(ctx context.Context, tx *gorm.DB) (bool, error) {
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
func lockBillingTimeline(tx *gorm.DB, exclusive bool) error {
	if tx.Name() != "postgres" {
		return nil
	}
	if exclusive {
		return tx.Exec("SELECT pg_advisory_xact_lock(?)", billingTimelineLockKey).Error
	}
	return tx.Exec("SELECT pg_advisory_xact_lock_shared(?)", billingTimelineLockKey).Error
}

const billingTimelineLockKey int64 = 0x43524154455242
