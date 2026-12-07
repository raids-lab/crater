package service

import (
	"strconv"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func TestBillingIssueSnapshotQueriesAndOverrides(t *testing.T) {
	for _, count := range []int{1, 200} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			db := newBillingConfigTestDB(t)
			configs := []model.SystemConfig{
				{Key: model.ConfigKeyBillingDefaultIssueAmount, Value: "10000000"},
				{Key: model.ConfigKeyBillingDefaultIssuePeriodMinute, Value: "60"},
				{Key: model.ConfigKeyBillingAccountIssueAmountOverrideEnabled, Value: "true"},
				{Key: model.ConfigKeyBillingAccountIssuePeriodOverrideEnabled, Value: "true"},
			}
			if err := db.Create(&configs).Error; err != nil {
				t.Fatal(err)
			}
			queries := 0
			if err := db.Callback().Query().Before("gorm:query").Register("billing_config_count", func(tx *gorm.DB) {
				if tx.Statement.Table == "system_configs" {
					queries++
				}
			}); err != nil {
				t.Fatal(err)
			}
			svc := NewBillingService(query.Use(db))
			cfg := svc.LoadIssueConfig(t.Context())
			accountAmount, userAmount := int64(20_000_000), int64(30_000_000)
			period := 120
			now := time.Date(2026, time.December, 8, 0, 0, 0, 0, time.UTC)
			account := &model.Account{BillingIssueAmount: &accountAmount, BillingIssuePeriodMinutes: &period, BillingLastIssuedAt: &now}
			ua := &model.UserAccount{PeriodFreeBalance: 2_000_000, BillingIssueAmountOverride: &userAmount}
			user := &model.User{ExtraBalance: 3_000_000}
			for range count {
				summary := cfg.Summary(ua, account, user, now)
				if summary.EffectiveIssueAmount != 30 || summary.EffectiveIssuePeriodMinutes != 120 || summary.TotalAvailable != 5 {
					t.Fatalf("summary = %+v", summary)
				}
				if summary.NextIssueAt == nil || !summary.NextIssueAt.Equal(now.Add(2*time.Hour)) {
					t.Fatalf("next issue = %v", summary.NextIssueAt)
				}
			}
			if queries != 1 {
				t.Fatalf("members=%d config queries=%d, want 1", count, queries)
			}
			// A snapshot stays stable, while the next request sees changed settings.
			if err := db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyBillingAccountIssueAmountOverrideEnabled).Update("value", "false").Error; err != nil {
				t.Fatal(err)
			}
			oldAmount, _ := cfg.ResolveForUserAccount(ua, account)
			newAmount, _ := svc.LoadIssueConfig(t.Context()).ResolveForUserAccount(ua, account)
			if oldAmount != userAmount || newAmount != 10_000_000 {
				t.Fatalf("old/new amount=%d/%d", oldAmount, newAmount)
			}
		})
	}
}

func TestBillingIssueSnapshotDefaultsAndZeroOverrides(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	svc := NewBillingService(query.Use(db))
	cfg := svc.LoadIssueConfig(t.Context())
	amount, period := cfg.ResolveForUserAccount(nil, nil)
	if amount != defaultBillingIssueAmount || period != defaultBillingIssuePeriodMinutes {
		t.Fatalf("default amount/period=%d/%d", amount, period)
	}
	zero := int64(0)
	cfg.amountOverrideEnabled, cfg.periodOverrideEnabled = true, true
	disabledPeriod := 0
	amount, period = cfg.ResolveForUserAccount(&model.UserAccount{BillingIssueAmountOverride: &zero}, &model.Account{BillingIssuePeriodMinutes: &disabledPeriod})
	if amount != 0 || period != 0 {
		t.Fatalf("zero overrides amount/period=%d/%d", amount, period)
	}
}

func TestBillingRunningBatchReadsFreeDurationOnce(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.Job{}, &model.Resource{}, &model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, time.December, 8, 0, 0, 0, 0, time.UTC)
	for i := range uint(20) {
		job := model.Job{Model: gorm.Model{ID: i + 1}, JobName: strconv.FormatUint(uint64(i), 10), Status: batch.Running, RunningTimestamp: start}
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
	}
	queries := 0
	if err := db.Callback().Query().Before("gorm:query").Register("billing_free_duration_count", func(tx *gorm.DB) {
		if tx.Statement.Table == "system_configs" {
			queries++
		}
	}); err != nil {
		t.Fatal(err)
	}
	svc := NewBillingService(query.Use(db))
	if err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		_, err := svc.settleAllRunningJobsAtTx(t.Context(), tx, start.Add(time.Hour))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if queries != 1 {
		t.Fatalf("free duration queries=%d for 20 jobs, want 1", queries)
	}
}

func newBillingConfigTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	return db
}
