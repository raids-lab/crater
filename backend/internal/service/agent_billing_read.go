package service

import (
	"context"
	"slices"
	"strings"
	"time"

	v1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/dao/model"
)

type JobCostEstimate struct {
	EstimatedPoints   *float64 `json:"estimatedPoints,omitempty"`
	UnpricedResources []string `json:"unpricedResources,omitempty"`
	BillableSeconds   int64    `json:"billableSeconds"`
	FreeMinutes       int      `json:"freeMinutes"`
	Active            bool     `json:"billingActive"`
	Status            string   `json:"status"`
}

// EstimateJobCost uses settlement quantities, free runtime and point rounding without updating balances.
func (s *BillingService) EstimateJobCost(ctx context.Context, resources v1.ResourceList, duration time.Duration) (JobCostEstimate, error) {
	out := JobCostEstimate{Status: "disabled"}
	if !s.IsUserFacingEnabled(ctx) {
		return out, nil
	}
	out.Active, out.FreeMinutes = s.IsActive(ctx), s.GetJobFreeMinutes(ctx)
	now := time.Now()
	billable, _, _ := computeSettlementWindow(&model.Job{RunningTimestamp: now}, now.Add(duration), out.FreeMinutes)
	out.BillableSeconds = int64(billable / time.Second)
	prices, err := loadUnitPriceMapTx(ctx, s.q.Resource.WithContext(ctx).UnderlyingDB())
	if err != nil {
		return out, err
	}
	for name, quantity := range resources {
		if price, exists := prices[string(name)]; quantity.Sign() > 0 && (!exists || price < 0) {
			out.UnpricedResources = append(out.UnpricedResources, string(name))
		}
	}
	slices.Sort(out.UnpricedResources)
	if len(out.UnpricedResources) != 0 && billable > 0 {
		out.Status = "pricing_incomplete"
		return out, nil
	}
	points := ToDisplayPoints(calcJobCostMicroPoints(resources, prices, billable))
	out.EstimatedPoints, out.Status = &points, "estimated"
	return out, nil
}

// BillingAdmissionStatus exposes the job admission result without returning a balance or SQL error.
func BillingAdmissionStatus(err error) string {
	if err == nil {
		return "passed"
	}
	if strings.HasPrefix(err.Error(), "billing precheck blocked:") {
		return "insufficient_balance"
	}
	return "unavailable"
}
