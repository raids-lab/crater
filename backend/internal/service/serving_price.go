package service

import (
	"maps"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

// Reconstruct the rates at the beginning of the billable window, then apply changes in time order.
// A Pod first observed after a price change can have run on both sides of that boundary.
func servingChargeAtRates(
	tx *gorm.DB, job *model.Job, prices map[string]int64, end time.Time, duration time.Duration,
) (total, cost int64, err error) {
	start := end.Add(-duration)
	resources := job.Resources.Data()
	if duration == 0 || len(resources) == 0 {
		return job.BilledPointsTotal, 0, nil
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
		total, cost := calcSettlementCharge(job, prices, duration)
		return total, cost, nil
	}
	rates := maps.Clone(prices)
	for i := len(changes) - 1; i >= 0; i-- {
		rates[changes[i].ResourceName] = changes[i].PreviousPrice
	}
	window := *job
	for i := range changes {
		change := &changes[i]
		if !change.EffectiveAt.Before(end) {
			break
		}
		window.BilledPointsTotal, _ = calcSettlementCharge(&window, rates, change.EffectiveAt.Sub(start))
		rates[change.ResourceName] = change.UnitPrice
		start = change.EffectiveAt
	}
	total, _ = calcSettlementCharge(&window, rates, end.Sub(start))
	return total, total - job.BilledPointsTotal, nil
}
