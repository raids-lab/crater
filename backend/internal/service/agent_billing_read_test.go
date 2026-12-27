//go:build agent

package service

import (
	"path/filepath"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

//nolint:gocyclo // Use the same price table for priced, unpriced, and free-window cases.
func TestAgentCostUsesSettlementPriceAndFreeWindow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cost.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SystemConfig{}, &model.Resource{}); err != nil {
		t.Fatal(err)
	}
	settings := []model.SystemConfig{
		{Key: model.ConfigKeyEnableBillingFeature, Value: "true"},
		{Key: model.ConfigKeyEnableBillingActive, Value: "true"},
		{Key: model.ConfigKeyBillingJobFreeMinutes, Value: "30"},
	}
	if err := db.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Resource{ResourceName: "cpu", UnitPrice: BillingPointScale}).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewBillingService(query.Use(db))
	requests := v1.ResourceList{v1.ResourceCPU: resource.MustParse("4")}
	out, err := svc.EstimateJobCost(t.Context(), requests, 2*time.Hour)
	if err != nil || out.EstimatedPoints == nil || *out.EstimatedPoints != 6 || out.BillableSeconds != 5_400 {
		t.Fatalf("estimate=%+v err=%v", out, err)
	}
	requests[v1.ResourceMemory] = resource.MustParse("16Gi")
	out, err = svc.EstimateJobCost(t.Context(), requests, 2*time.Hour)
	if err != nil || out.EstimatedPoints != nil || len(out.UnpricedResources) != 1 || out.UnpricedResources[0] != "memory" {
		t.Fatalf("incomplete estimate=%+v err=%v", out, err)
	}
	out, err = svc.EstimateJobCost(t.Context(), requests, 12*time.Minute)
	if err != nil || out.EstimatedPoints == nil || *out.EstimatedPoints != 0 || out.BillableSeconds != 0 {
		t.Fatalf("free estimate=%+v err=%v", out, err)
	}
}
