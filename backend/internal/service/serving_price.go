package service

import (
	"maps"
	"time"

	corev1 "k8s.io/api/core/v1"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

// Reconstruct the rates at the beginning of the billable window, then apply changes in time order.
// A Pod first observed after a price change can have run on both sides of that boundary.
func servingChargeAtRates(
	tx *gorm.DB, resources corev1.ResourceList, billed int64, prices map[string]int64, end time.Time, duration time.Duration,
) (total, cost int64, err error) {
	start := end.Add(-duration)
	if duration == 0 || len(resources) == 0 {
		return billed, 0, nil
	}
	names := make([]string, 0, len(resources))
	for name := range resources {
		names = append(names, string(name))
	}
	var changes []model.ServingPriceChange
	if err := tx.Where("resource_name IN ? AND effective_at > ?", names, start).Order("effective_at, id").Find(&changes).Error; err != nil {
		return 0, 0, err
	}
	if len(changes) == 0 {
		total, cost := calcSettlementCharge(resources, billed, prices, duration)
		return total, cost, nil
	}
	rates := maps.Clone(prices)
	for i := len(changes) - 1; i >= 0; i-- {
		rates[changes[i].ResourceName] = changes[i].PreviousPrice
	}
	subtotal := billed
	for i := range changes {
		change := &changes[i]
		if !change.EffectiveAt.Before(end) {
			break
		}
		subtotal, _ = calcSettlementCharge(resources, subtotal, rates, change.EffectiveAt.Sub(start))
		rates[change.ResourceName] = change.UnitPrice
		start = change.EffectiveAt
	}
	total, _ = calcSettlementCharge(resources, subtotal, rates, end.Sub(start))
	return total, total - billed, nil
}
