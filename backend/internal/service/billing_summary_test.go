package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

const billingConfigTable = "system_configs"

func countBillingConfigQueries(t *testing.T, db *gorm.DB) *int {
	t.Helper()
	queries := 0
	if err := db.Callback().Query().Before("gorm:query").Register("count_billing_config_queries", func(tx *gorm.DB) {
		if tx.Statement.Table == billingConfigTable {
			queries++
		}
	}); err != nil {
		t.Fatal(err)
	}
	return &queries
}

func TestBillingIssueDueAccountsReusesConfig(t *testing.T) {
	db, accounts := newBillingIssueTestDB(t)
	queries := countBillingConfigQueries(t, db)
	issued, _, err := NewBillingService(query.Use(db)).issueDueAccounts(t.Context())
	if err != nil || issued != len(accounts) || *queries != 1 {
		t.Fatalf("issued=%d config queries=%d err=%v", issued, *queries, err)
	}
	for _, account := range accounts {
		assertBillingIssueState(t, db, account.ID, 12*BillingPointScale, true)
	}
}

func TestBillingIssueConfigReadErrorPreventsBalanceWrites(t *testing.T) {
	db, accounts := newBillingIssueTestDB(t)
	svc := NewBillingService(query.Use(db))
	wantErr := sql.ErrConnDone
	if err := db.Callback().Query().Before("gorm:query").Register("fail_issue_config", func(tx *gorm.DB) {
		if tx.Statement.Table == billingConfigTable {
			_ = tx.AddError(wantErr)
		}
	}); err != nil {
		t.Fatal(err)
	}
	accountID := accounts[0].ID
	for name, issue := range map[string]func(context.Context) error{
		"scheduled": func(ctx context.Context) error { _, err := svc.RunBaseLoopOnce(ctx); return err },
		"account":   func(ctx context.Context) error { return svc.IssueAccountNow(ctx, accountID) },
		"member":    func(ctx context.Context) error { return svc.IssueUserAccountNow(ctx, 7, accountID) },
		"reset all": func(ctx context.Context) error { _, err := svc.ResetAllPeriodFreeBalances(ctx); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := issue(t.Context()); !errors.Is(err, wantErr) {
				t.Fatalf("issue error=%v, want %v", err, wantErr)
			}
			for _, account := range accounts {
				assertBillingIssueState(t, db, account.ID, 3*BillingPointScale, false)
			}
		})
	}
}

func TestBillingActivationRollsBackOnIssueConfigReadError(t *testing.T) {
	db, accounts := newBillingIssueTestDB(t)
	ctx := t.Context()
	if err := db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyEnableBillingActive).Update("value", "false").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Query().Before("gorm:query").Register("fail_activation_config", func(tx *gorm.DB) {
		if tx.Statement.Table == billingConfigTable {
			_ = tx.AddError(sql.ErrConnDone)
		}
	}); err != nil {
		t.Fatal(err)
	}
	svc := NewBillingService(query.Use(db))
	now := time.Now()
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return svc.applyStatusUpdateTx(ctx, tx, BillingUpdate{}, true, true, false, true, now, map[string]string{
			model.ConfigKeyEnableBillingActive: "true",
		})
	})
	if !errors.Is(err, sql.ErrConnDone) {
		t.Fatalf("activation error=%v, want %v", err, sql.ErrConnDone)
	}
	if err := db.Callback().Query().Remove("fail_activation_config"); err != nil {
		t.Fatal(err)
	}
	if svc.IsActive(ctx) {
		t.Fatal("billing became active despite failing to read the issue configuration")
	}
	for _, account := range accounts {
		assertBillingIssueState(t, db, account.ID, 3*BillingPointScale, false)
	}
}

func newBillingIssueTestDB(t *testing.T) (*gorm.DB, []model.Account) {
	t.Helper()
	db := newBillingConfigTestDB(t)
	if err := db.AutoMigrate(&model.Account{}, &model.UserAccount{}, &model.Resource{}, &model.Job{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]model.SystemConfig{
		{Key: model.ConfigKeyEnableBillingFeature, Value: "true"},
		{Key: model.ConfigKeyEnableBillingActive, Value: "true"},
		{Key: model.ConfigKeyBillingAccountIssueAmountOverrideEnabled, Value: "true"},
	}).Error; err != nil {
		t.Fatal(err)
	}
	var accounts []model.Account
	for i := range 3 {
		name := fmt.Sprintf("billing-issue-%d", i)
		account := model.Account{Name: name, Nickname: name, Space: name}
		if err := db.Create(&account).Error; err != nil {
			t.Fatal(err)
		}
		override := 12 * BillingPointScale
		if err := db.Create(&model.UserAccount{
			UserID: 7, AccountID: account.ID, BillingIssueAmountOverride: &override,
			PeriodFreeBalance: 3 * BillingPointScale,
		}).Error; err != nil {
			t.Fatal(err)
		}
		accounts = append(accounts, account)
	}
	return db, accounts
}

func assertBillingIssueState(t *testing.T, db *gorm.DB, accountID uint, balance int64, issued bool) {
	t.Helper()
	var member model.UserAccount
	if err := db.Where("account_id = ? AND user_id = ?", accountID, 7).First(&member).Error; err != nil {
		t.Fatal(err)
	}
	var account model.Account
	if err := db.First(&account, accountID).Error; err != nil {
		t.Fatal(err)
	}
	if member.PeriodFreeBalance != balance || (account.BillingLastIssuedAt != nil) != issued {
		t.Fatalf("balance=%d, last issued=%v, want balance=%d issued=%v", member.PeriodFreeBalance, account.BillingLastIssuedAt, balance, issued)
	}
}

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
			queries := countBillingConfigQueries(t, db)
			svc := NewBillingService(query.Use(db))
			cfg, err := svc.LoadIssueConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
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
			if *queries != 1 {
				t.Fatalf("members=%d config queries=%d, want 1", count, *queries)
			}
			// A snapshot stays stable, while the next request sees changed settings.
			if err := db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyBillingAccountIssueAmountOverrideEnabled).Update("value", "false").Error; err != nil {
				t.Fatal(err)
			}
			oldAmount, _ := cfg.ResolveForUserAccount(ua, account)
			freshCfg, err := svc.LoadIssueConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			newAmount, _ := freshCfg.ResolveForUserAccount(ua, account)
			if oldAmount != userAmount || newAmount != 10_000_000 {
				t.Fatalf("old/new amount=%d/%d", oldAmount, newAmount)
			}
		})
	}
}

func TestBillingIssueSnapshotDefaultsAndZeroOverrides(t *testing.T) {
	db := newBillingConfigTestDB(t)
	svc := NewBillingService(query.Use(db))
	cfg, err := svc.LoadIssueConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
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
	queries := countBillingConfigQueries(t, db)
	svc := NewBillingService(query.Use(db))
	if err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		_, err := svc.settleAllRunningJobsAtTx(t.Context(), tx, start.Add(time.Hour))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if *queries != 1 {
		t.Fatalf("free duration queries=%d for 20 jobs, want 1", *queries)
	}
}

func newBillingConfigTestDB(t *testing.T) *gorm.DB {
	t.Helper()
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
	if err := db.AutoMigrate(&model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	return db
}
