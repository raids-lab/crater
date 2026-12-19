package service

import (
	"context"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

type BillingIssueConfig struct {
	defaultAmount         int64
	defaultPeriod         int
	amountOverrideEnabled bool
	periodOverrideEnabled bool
	featureEnabled        bool
	active                bool
	jobFreeMinutes        int
}

// BillingSummary is the shared projection of one user's balances within one account.
type BillingSummary struct {
	PeriodFreeBalance           float64    `json:"periodFreeBalance"`
	ExtraBalance                float64    `json:"extraBalance"`
	TotalAvailable              float64    `json:"totalAvailable"`
	LastIssuedAt                *time.Time `json:"lastIssuedAt"`
	NextIssueAt                 *time.Time `json:"nextIssueAt"`
	EffectiveIssueAmount        float64    `json:"effectiveIssueAmount"`
	EffectiveIssuePeriodMinutes int        `json:"effectiveIssuePeriodMinutes"`
}

// LoadIssueConfig reads one request-scoped snapshot; resolving members issues no SQL.
func (s *BillingService) LoadIssueConfig(ctx context.Context) (BillingIssueConfig, error) {
	return loadBillingIssueConfigTx(ctx, s.q.DB())
}

func (cfg BillingIssueConfig) AccountOverrideFlags() (amountEnabled, periodEnabled bool) {
	return cfg.amountOverrideEnabled, cfg.periodOverrideEnabled
}

func (cfg BillingIssueConfig) ResolveForAccount(account *model.Account) (issueAmount int64, periodMinutes int) {
	return resolveEffectiveIssueConfig(
		account,
		cfg.amountOverrideEnabled,
		cfg.periodOverrideEnabled,
		cfg.defaultAmount,
		cfg.defaultPeriod,
	)
}

func (cfg BillingIssueConfig) ResolveForUserAccount(ua *model.UserAccount, account *model.Account) (issueAmount int64, periodMinutes int) {
	amount, period := cfg.ResolveForAccount(account)
	return resolveUserIssueAmount(amount, ua, cfg.amountOverrideEnabled), period
}

func (cfg BillingIssueConfig) Summary(ua *model.UserAccount, account *model.Account, user *model.User, now time.Time) BillingSummary {
	amount, period := cfg.ResolveForUserAccount(ua, account)
	return BillingSummary{
		PeriodFreeBalance:           ToDisplayPoints(ua.PeriodFreeBalance),
		ExtraBalance:                ToDisplayPoints(user.ExtraBalance),
		TotalAvailable:              ToDisplayPoints(ua.PeriodFreeBalance + user.ExtraBalance),
		LastIssuedAt:                account.BillingLastIssuedAt,
		NextIssueAt:                 computeNextIssueAt(account.BillingLastIssuedAt, period, now),
		EffectiveIssueAmount:        ToDisplayPoints(amount),
		EffectiveIssuePeriodMinutes: period,
	}
}

func loadBillingIssueConfigTx(ctx context.Context, tx *gorm.DB) (BillingIssueConfig, error) {
	keys := []string{
		model.ConfigKeyBillingDefaultIssueAmount, model.ConfigKeyBillingDefaultIssuePeriodMinute,
		model.ConfigKeyBillingAccountIssueAmountOverrideEnabled, model.ConfigKeyBillingAccountIssuePeriodOverrideEnabled,
		model.ConfigKeyEnableBillingFeature, model.ConfigKeyEnableBillingActive, model.ConfigKeyBillingJobFreeMinutes,
	}
	configQuery := query.Use(tx).SystemConfig
	rows, err := configQuery.WithContext(ctx).Where(configQuery.Key.In(keys...)).Find()
	if err != nil {
		return BillingIssueConfig{}, bizerr.Internal.DatabaseError.Wrap(err, "failed to load billing issue configuration")
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	amount := ParseBillingAmountConfigValue(values[model.ConfigKeyBillingDefaultIssueAmount], defaultBillingIssueAmount)
	if amount < 0 {
		amount = defaultBillingIssueAmount
	}
	period, err := strconv.Atoi(values[model.ConfigKeyBillingDefaultIssuePeriodMinute])
	if err != nil || period <= 0 {
		period = defaultBillingIssuePeriodMinutes
	}
	amountOverride, _ := strconv.ParseBool(values[model.ConfigKeyBillingAccountIssueAmountOverrideEnabled])
	periodOverride, _ := strconv.ParseBool(values[model.ConfigKeyBillingAccountIssuePeriodOverrideEnabled])
	featureEnabled, _ := strconv.ParseBool(values[model.ConfigKeyEnableBillingFeature])
	active, _ := strconv.ParseBool(values[model.ConfigKeyEnableBillingActive])
	freeMinutes, err := strconv.Atoi(values[model.ConfigKeyBillingJobFreeMinutes])
	if err != nil || freeMinutes < 0 {
		freeMinutes = defaultBillingJobFreeMinutes
	}
	return BillingIssueConfig{
		defaultAmount: amount, defaultPeriod: period,
		amountOverrideEnabled: amountOverride, periodOverrideEnabled: periodOverride,
		featureEnabled: featureEnabled, active: active, jobFreeMinutes: freeMinutes,
	}, nil
}
