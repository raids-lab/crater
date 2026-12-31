package service

import (
	"strconv"
	"testing"
	"time"

	"github.com/bytedance/mockey"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	apiresource "k8s.io/apimachinery/pkg/api/resource"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func TestBillingSettlementLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name           string
		freeMinutes    int
		initialFree    int64
		initialExtra   int64
		freeAfterTick  int64
		extraAfterTick int64
		freeAfterEnd   int64
		extraAfterEnd  int64
	}{
		{"free balance", 0, 30_000_000, 0, 21_950_000, 0, 13_900_000, 0},
		{"extra balance", 0, 5_000_000, 20_000_000, 0, 16_950_000, 0, 8_900_000},
		{"debt", 0, 5_000_000, 1_000_000, -2_050_000, 0, -10_100_000, 0},
		{"free duration", 15, 20_000_000, 0, 11_950_000, 0, 3_900_000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, svc, job := newBillingSettlementFixture(t, tc.initialFree, tc.initialExtra, tc.freeMinutes)
			// Only redirect the database singleton; pricing, transactions and writes use production code.
			dbMock := mockey.Mock(query.GetDB).Return(db).Build()
			t.Cleanup(func() { dbMock.UnPatch() })

			freeUntil := job.RunningTimestamp.Add(time.Duration(tc.freeMinutes) * time.Minute)
			if tc.freeMinutes > 0 {
				settled, err := svc.runRunningSettlementTickOnce(t.Context(), freeUntil)
				if err != nil || settled != 0 {
					t.Fatalf("free window: settled=%d, err=%v", settled, err)
				}
				assertBillingSettlementState(t, db, job, freeUntil, 0, tc.initialFree, tc.initialExtra)
			}

			tickAt := freeUntil.Add(30 * time.Minute)
			settled, err := svc.runRunningSettlementTickOnce(t.Context(), tickAt)
			if err != nil || settled != 1 {
				t.Fatalf("running window: settled=%d, err=%v", settled, err)
			}
			// (2 CPU * 3 + 0.5 GiB * 0.2 + 2 GPU * 5) * 0.5 hours = 8.05 points.
			const halfHourCost = 8_050_000
			assertBillingSettlementState(t, db, job, tickAt, halfHourCost, tc.freeAfterTick, tc.extraAfterTick)

			settled, err = svc.runRunningSettlementTickOnce(t.Context(), tickAt)
			if err != nil || settled != 0 {
				t.Fatalf("running retry: settled=%d, err=%v", settled, err)
			}
			assertBillingSettlementState(t, db, job, tickAt, halfHourCost, tc.freeAfterTick, tc.extraAfterTick)

			job.Status = batch.Completed
			job.CompletedTimestamp = tickAt.Add(30 * time.Minute)
			if err := db.Model(job).Updates(map[string]any{
				"status": job.Status, "completed_timestamp": job.CompletedTimestamp,
			}).Error; err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := svc.OnJobFinishedSettlement(t.Context(), job); err != nil {
					t.Fatal(err)
				}
				assertBillingSettlementState(
					t, db, job, job.CompletedTimestamp, 2*halfHourCost, tc.freeAfterEnd, tc.extraAfterEnd,
				)
			}
		})
	}
}

func newBillingSettlementFixture(t *testing.T, free, extra int64, freeMinutes int) (*gorm.DB, *BillingService, *model.Job) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
		IgnoreRelationshipsWhenMigrating:         true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	// User and Job both name an index "status"; SQLite shares index names across tables.
	if err := db.Migrator().DropIndex(&model.User{}, "status"); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Job{}, &model.UserAccount{}, &model.Resource{}, &model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	configs := []model.SystemConfig{
		{Key: model.ConfigKeyEnableBillingFeature, Value: "true"},
		{Key: model.ConfigKeyEnableBillingActive, Value: "true"},
		{Key: model.ConfigKeyBillingJobFreeMinutes, Value: strconv.Itoa(freeMinutes)},
	}
	prices := []model.Resource{
		{ResourceName: "cpu", UnitPrice: 3 * BillingPointScale},
		{ResourceName: "memory", UnitPrice: BillingPointScale / 5},
		{ResourceName: "nvidia.com/gpu", UnitPrice: 5 * BillingPointScale},
	}
	job := &model.Job{
		Model:            gorm.Model{ID: 1},
		UserID:           1,
		AccountID:        1,
		JobName:          "billing-mixed-resources",
		JobType:          model.JobTypeJupyter,
		Status:           batch.Running,
		RunningTimestamp: time.Date(2026, time.December, 7, 0, 0, 0, 0, time.UTC),
		Resources: datatypes.NewJSONType(v1.ResourceList{
			v1.ResourceCPU:    apiresource.MustParse("2"),
			v1.ResourceMemory: apiresource.MustParse("512Mi"),
			"nvidia.com/gpu":  apiresource.MustParse("2"),
		}),
	}
	for _, row := range []any{
		&configs, &prices,
		&model.User{Model: gorm.Model{ID: 1}, Name: "billing-user", ExtraBalance: extra},
		&model.UserAccount{UserID: 1, AccountID: 1, PeriodFreeBalance: free},
		job,
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db, NewBillingService(query.Use(db)), job
}

func assertBillingSettlementState(t *testing.T, db *gorm.DB, job *model.Job, until time.Time, total, free, extra int64) {
	t.Helper()
	var savedJob model.Job
	var savedUser model.User
	var savedAccount model.UserAccount
	if err := db.First(&savedJob, "id = ?", job.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&savedUser, job.UserID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&savedAccount, "user_id = ? AND account_id = ?", job.UserID, job.AccountID).Error; err != nil {
		t.Fatal(err)
	}
	if savedJob.LastSettledAt == nil || !savedJob.LastSettledAt.Equal(until) {
		t.Fatalf("LastSettledAt = %v, want %v", savedJob.LastSettledAt, until)
	}
	if savedJob.BilledPointsTotal != total || savedAccount.PeriodFreeBalance != free || savedUser.ExtraBalance != extra {
		t.Fatalf("total/free/extra = %d/%d/%d, want %d/%d/%d",
			savedJob.BilledPointsTotal, savedAccount.PeriodFreeBalance, savedUser.ExtraBalance, total, free, extra)
	}
}
