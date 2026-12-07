package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/cronjob"
	"github.com/raids-lab/crater/pkg/patrol"
)

const (
	defaultRunningSettlementIntervalMinutes = 5
	defaultBillingJobFreeMinutes            = 0
	defaultBillingIssueAmount               = 1000 * BillingPointScale
	defaultBillingIssuePeriodMinutes        = 43200
	minRunningSettlementIntervalMinutes     = 1
	billingCreateBlockedMsgPrefix           = "billing precheck blocked: account free balance (%d) and extra balance (%d) "
	billingCreateBlockedMsgSuffix           = "are both non-positive, please recharge or grant rewards first"
)

type BillingStatus struct {
	FeatureEnabled                    bool    `json:"featureEnabled"`
	Active                            bool    `json:"active"`
	RunningSettlementEnabled          bool    `json:"runningSettlementEnabled"`
	RunningSettlementIntervalMinutes  int     `json:"runningSettlementIntervalMinutes"`
	JobFreeMinutes                    int     `json:"jobFreeMinutes"`
	DefaultIssueAmount                float64 `json:"defaultIssueAmount"`
	DefaultIssuePeriodMinutes         int     `json:"defaultIssuePeriodMinutes"`
	AccountIssueAmountOverrideEnabled bool    `json:"accountIssueAmountOverrideEnabled"`
	AccountIssuePeriodOverrideEnabled bool    `json:"accountIssuePeriodOverrideEnabled"`
	BaseLoopCronStatus                string  `json:"baseLoopCronStatus"`
	BaseLoopCronEnabled               bool    `json:"baseLoopCronEnabled"`
}

type BillingUpdate struct {
	FeatureEnabled                    *bool  `json:"featureEnabled"`
	Active                            *bool  `json:"active"`
	RunningSettlementEnabled          *bool  `json:"runningSettlementEnabled"`
	RunningSettlementIntervalMinutes  *int   `json:"runningSettlementIntervalMinutes"`
	JobFreeMinutes                    *int   `json:"jobFreeMinutes"`
	DefaultIssueAmount                *int64 `json:"defaultIssueAmount"`
	DefaultIssuePeriodMinutes         *int   `json:"defaultIssuePeriodMinutes"`
	AccountIssueAmountOverrideEnabled *bool  `json:"accountIssueAmountOverrideEnabled"`
	AccountIssuePeriodOverrideEnabled *bool  `json:"accountIssuePeriodOverrideEnabled"`
}

type BillingResetAllResult struct {
	AccountsAffected     int       `json:"accountsAffected"`
	UserAccountsAffected int       `json:"userAccountsAffected"`
	IssuedAt             time.Time `json:"issuedAt"`
}

type billingStatusTargets struct {
	currentActive                   bool
	targetActive                    bool
	currentRunningSettlementEnabled bool
	targetRunningSettlementEnabled  bool
	currentFeatureEnabled           bool
	targetFeatureEnabled            bool
	currentBaseLoopCronEnabled      bool
}

type billingIssueConfig struct {
	defaultAmount         int64
	defaultPeriod         int
	amountOverrideEnabled bool
	periodOverrideEnabled bool
}

type BillingService struct {
	q                   *query.Query
	cronJobManager      *cronjob.CronJobManager
	lastTickMu          sync.Mutex
	lastRunningSettleAt time.Time
}

func NewBillingService(q *query.Query) *BillingService {
	return &BillingService{q: q}
}

func (s *BillingService) SetCronJobManager(cjm *cronjob.CronJobManager) {
	s.cronJobManager = cjm
}

func (s *BillingService) GetStatus(ctx context.Context) BillingStatus {
	cronStatus, cronEnabled := s.GetBaseLoopCronStatus(ctx)
	return BillingStatus{
		FeatureEnabled:                    s.IsFeatureEnabled(ctx),
		Active:                            s.IsActive(ctx),
		RunningSettlementEnabled:          s.IsRunningSettlementEnabled(ctx),
		RunningSettlementIntervalMinutes:  s.GetRunningSettlementIntervalMinutes(ctx),
		JobFreeMinutes:                    s.GetJobFreeMinutes(ctx),
		DefaultIssueAmount:                ToDisplayPoints(s.GetDefaultIssueAmount(ctx)),
		DefaultIssuePeriodMinutes:         s.GetDefaultIssuePeriodMinutes(ctx),
		AccountIssueAmountOverrideEnabled: s.IsAccountIssueAmountOverrideEnabled(ctx),
		AccountIssuePeriodOverrideEnabled: s.IsAccountIssuePeriodOverrideEnabled(ctx),
		BaseLoopCronStatus:                string(cronStatus),
		BaseLoopCronEnabled:               cronEnabled,
	}
}

func (s *BillingService) UpdateStatus(ctx context.Context, req BillingUpdate) error {
	if err := validateBillingUpdate(req); err != nil {
		return err
	}

	targets, err := s.resolveStatusTargets(ctx, req)
	if err != nil {
		return err
	}
	shouldIssueOnActivation := !targets.currentActive && targets.targetActive
	shouldPreSettleBeforeConfigUpdate := s.shouldPreSettleBeforeStatusUpdate(
		ctx,
		req,
		targets.currentFeatureEnabled,
		targets.currentActive,
		targets.targetFeatureEnabled,
		targets.targetActive,
	)
	updates := buildBillingStatusConfigUpdates(req, targets)
	err = query.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockBillingTimeline(tx, true); err != nil {
			return err
		}
		settleAt := time.Now().UTC().Truncate(time.Microsecond)
		return s.applyStatusUpdateTx(
			ctx,
			tx,
			req,
			targets.currentFeatureEnabled,
			targets.targetFeatureEnabled,
			shouldPreSettleBeforeConfigUpdate,
			shouldIssueOnActivation,
			settleAt,
			updates,
		)
	})
	if err != nil {
		return err
	}
	return s.syncBillingCronState(ctx, shouldSuspendBillingBaseLoopCron(targets))
}

func (s *BillingService) resolveStatusTargets(ctx context.Context, req BillingUpdate) (billingStatusTargets, error) {
	targets := billingStatusTargets{
		currentActive:                   s.IsActive(ctx),
		currentRunningSettlementEnabled: s.IsRunningSettlementEnabled(ctx),
	}
	if s.cronJobManager != nil {
		_, targets.currentBaseLoopCronEnabled = s.GetBaseLoopCronStatus(ctx)
	}
	targets.targetActive = targets.currentActive
	if req.Active != nil {
		targets.targetActive = *req.Active
	}
	targets.targetRunningSettlementEnabled = targets.currentRunningSettlementEnabled
	if req.RunningSettlementEnabled != nil {
		targets.targetRunningSettlementEnabled = *req.RunningSettlementEnabled
	}

	targets.currentFeatureEnabled, targets.targetFeatureEnabled = s.resolveBillingFeatureState(ctx, req)
	targets = normalizeBillingStatusTargets(targets)
	if targets.targetActive {
		if err := s.ValidateActivationReady(ctx); err != nil {
			return billingStatusTargets{}, err
		}
	}

	return targets, nil
}

func (s *BillingService) applyStatusUpdateTx(
	ctx context.Context,
	tx *gorm.DB,
	req BillingUpdate,
	currentFeatureEnabled bool,
	targetFeatureEnabled bool,
	shouldPreSettleBeforeConfigUpdate bool,
	shouldIssueOnActivation bool,
	settleAt time.Time,
	updates map[string]string,
) error {
	before, err := billingEnabledTx(ctx, tx)
	if err != nil {
		return err
	}
	if shouldPreSettleBeforeConfigUpdate {
		if _, err := settleRunningJobsAtTx(ctx, tx, 0, settleAt); err != nil {
			return err
		}
	}
	if err := applySystemConfigUpdates(ctx, tx, updates); err != nil {
		return err
	}
	after, err := billingEnabledTx(ctx, tx)
	if err != nil {
		return err
	}
	if before != after {
		if err := tx.Create(&model.ServingBillingChange{EffectiveAt: settleAt, PreviousEnabled: before, Enabled: after}).Error; err != nil {
			return err
		}
	}
	if err := s.bootstrapOnFirstFeatureEnable(ctx, tx, req, currentFeatureEnabled); err != nil {
		return err
	}
	if shouldIssueOnActivation {
		if _, _, err := s.issueConfiguredAccountsNowTx(ctx, tx, settleAt, true); err != nil {
			return err
		}
	}
	return ensureBillingBaseLoopCronConfig(ctx, tx, targetFeatureEnabled)
}

func (s *BillingService) HandleBaseLoopCronSuspended(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.lastTickMu.Lock()
	s.lastRunningSettleAt = time.Time{}
	s.lastTickMu.Unlock()

	return query.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return applySystemConfigUpdates(ctx, tx, map[string]string{
			model.ConfigKeyEnableRunningSettlement: strconv.FormatBool(false),
		})
	})
}

func (s *BillingService) IsFeatureEnabled(ctx context.Context) bool {
	return s.readBoolConfig(ctx, model.ConfigKeyEnableBillingFeature)
}

func (s *BillingService) IsActive(ctx context.Context) bool {
	return s.readBoolConfig(ctx, model.ConfigKeyEnableBillingActive)
}

func (s *BillingService) IsRunningSettlementEnabled(ctx context.Context) bool {
	return s.readBoolConfig(ctx, model.ConfigKeyEnableRunningSettlement)
}

func (s *BillingService) GetRunningSettlementIntervalMinutes(ctx context.Context) int {
	v := s.readIntConfig(ctx, model.ConfigKeyRunningSettlementIntervalMinute, defaultRunningSettlementIntervalMinutes)
	if v < minRunningSettlementIntervalMinutes {
		return defaultRunningSettlementIntervalMinutes
	}
	return v
}

func (s *BillingService) GetJobFreeMinutes(ctx context.Context) int {
	v := s.readIntConfig(ctx, model.ConfigKeyBillingJobFreeMinutes, defaultBillingJobFreeMinutes)
	if v < 0 {
		return defaultBillingJobFreeMinutes
	}
	return v
}

func (s *BillingService) GetDefaultIssueAmount(ctx context.Context) int64 {
	v := s.readAmountConfig(ctx, model.ConfigKeyBillingDefaultIssueAmount, defaultBillingIssueAmount)
	if v < 0 {
		return defaultBillingIssueAmount
	}
	return v
}

func (s *BillingService) GetDefaultIssuePeriodMinutes(ctx context.Context) int {
	v := s.readIntConfig(ctx, model.ConfigKeyBillingDefaultIssuePeriodMinute, defaultBillingIssuePeriodMinutes)
	if v <= 0 {
		return defaultBillingIssuePeriodMinutes
	}
	return v
}

func (s *BillingService) IsAccountIssueAmountOverrideEnabled(ctx context.Context) bool {
	return s.readBoolConfig(ctx, model.ConfigKeyBillingAccountIssueAmountOverrideEnabled)
}

func (s *BillingService) IsAccountIssuePeriodOverrideEnabled(ctx context.Context) bool {
	return s.readBoolConfig(ctx, model.ConfigKeyBillingAccountIssuePeriodOverrideEnabled)
}

func (s *BillingService) ResolveEffectiveIssueConfigForAccount(
	ctx context.Context,
	account *model.Account,
) (issueAmount int64, periodMinutes int) {
	return resolveEffectiveIssueConfig(
		account,
		s.IsAccountIssueAmountOverrideEnabled(ctx),
		s.IsAccountIssuePeriodOverrideEnabled(ctx),
		s.GetDefaultIssueAmount(ctx),
		s.GetDefaultIssuePeriodMinutes(ctx),
	)
}

func (s *BillingService) ResolveEffectiveIssueConfigForUserAccount(
	ctx context.Context,
	userAccount *model.UserAccount,
	account *model.Account,
) (issueAmount int64, periodMinutes int) {
	issueAmount, periodMinutes = s.ResolveEffectiveIssueConfigForAccount(ctx, account)
	issueAmount = resolveUserIssueAmount(issueAmount, userAccount, s.IsAccountIssueAmountOverrideEnabled(ctx))
	if periodMinutes <= 0 {
		periodMinutes = 0
	}
	return issueAmount, periodMinutes
}

func (s *BillingService) ComputeNextIssueAt(lastIssuedAt *time.Time, periodMinutes int, now time.Time) *time.Time {
	if periodMinutes <= 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	if lastIssuedAt == nil || lastIssuedAt.IsZero() {
		next := now
		return &next
	}
	next := lastIssuedAt.Add(time.Duration(periodMinutes) * time.Minute)
	if !next.After(now) {
		v := now
		return &v
	}
	return &next
}

func (s *BillingService) GetBaseLoopCronStatus(ctx context.Context) (model.CronJobConfigStatus, bool) {
	if s.cronJobManager == nil {
		return model.CronJobConfigStatusUnknown, false
	}
	configs, err := s.cronJobManager.GetCronjobConfigs(ctx, []string{patrol.TRIGGER_BILLING_BASE_LOOP_JOB}, nil, nil, nil)
	if err != nil || len(configs) == 0 || configs[0] == nil {
		return model.CronJobConfigStatusUnknown, false
	}
	status := configs[0].Status
	return status, status != model.CronJobConfigStatusSuspended
}

func (s *BillingService) ValidateActivationReady(ctx context.Context) error {
	r := query.Resource
	resources, err := r.WithContext(ctx).Where(r.DeletedAt.IsNull()).Find()
	if err != nil {
		return fmt.Errorf("billing activation blocked: failed to validate resource pricing: %w", err)
	}
	if len(resources) == 0 {
		return errors.New("billing activation blocked: no resources found")
	}
	for _, r := range resources {
		if r.UnitPrice < 0 {
			return fmt.Errorf("billing activation blocked: resource %q has invalid unitPrice=%d", r.ResourceName, r.UnitPrice)
		}
	}
	return nil
}

func (s *BillingService) OnJobCreateCheck(ctx context.Context, userID, accountID uint) error {
	if !s.IsFeatureEnabled(ctx) || !s.IsActive(ctx) {
		return nil
	}
	var (
		user model.User
		ua   model.UserAccount
	)
	u := query.User
	uaQuery := query.UserAccount
	foundUser, err := u.WithContext(ctx).Where(u.ID.Eq(userID), u.DeletedAt.IsNull()).First()
	if err != nil {
		return fmt.Errorf("billing precheck failed: user not found: %w", err)
	}
	foundUA, err := uaQuery.WithContext(ctx).
		Where(
			uaQuery.UserID.Eq(userID),
			uaQuery.AccountID.Eq(accountID),
			uaQuery.DeletedAt.IsNull(),
		).
		First()
	if err != nil {
		return fmt.Errorf("billing precheck failed: user-account relation not found: %w", err)
	}
	user = *foundUser
	ua = *foundUA
	if shouldBlockJobCreateForBalance(ua.PeriodFreeBalance, user.ExtraBalance) {
		return fmt.Errorf(
			billingCreateBlockedMsgPrefix+billingCreateBlockedMsgSuffix,
			ua.PeriodFreeBalance,
			user.ExtraBalance,
		)
	}
	return nil
}

func shouldBlockJobCreateForBalance(periodFreeBalance, extraBalance int64) bool {
	return periodFreeBalance <= 0 && extraBalance <= 0
}

func (s *BillingService) OnJobFinishedSettlement(ctx context.Context, job *model.Job) error {
	if job == nil || !s.IsFeatureEnabled(ctx) {
		return nil
	}
	settleAt := job.CompletedTimestamp
	if settleAt.IsZero() {
		settleAt = time.Now()
	}
	_, err := s.settleOneJobByIdentity(ctx, job.ID, job.JobName, settleAt)
	return err
}

func (s *BillingService) RunRunningSettlementTick(ctx context.Context) error {
	_, err := s.runRunningSettlementTickWithInterval(ctx, time.Now())
	return err
}

func (s *BillingService) runRunningSettlementTickWithInterval(
	ctx context.Context,
	now time.Time,
) (settled int, err error) {
	if !s.IsFeatureEnabled(ctx) || !s.IsActive(ctx) || !s.IsRunningSettlementEnabled(ctx) {
		return 0, nil
	}

	interval := time.Duration(s.GetRunningSettlementIntervalMinutes(ctx)) * time.Minute
	s.lastTickMu.Lock()
	defer s.lastTickMu.Unlock()
	if !s.lastRunningSettleAt.IsZero() && now.Sub(s.lastRunningSettleAt) < interval {
		return 0, nil
	}

	settled, err = s.runRunningSettlementTickOnce(ctx, now)
	if err != nil {
		return 0, err
	}
	s.lastRunningSettleAt = now
	return settled, nil
}

func (s *BillingService) RunBaseLoopOnce(ctx context.Context) (any, error) {
	featureEnabled := s.IsFeatureEnabled(ctx)
	if !featureEnabled {
		return map[string]any{
			"featureEnabled": false,
			"issuedAccounts": 0,
			"settledJobs":    0,
		}, nil
	}

	active := s.IsActive(ctx)
	issued := 0
	var err error
	if shouldIssueDueAccounts(featureEnabled, active) {
		issued, err = s.IssueDueAccounts(ctx)
		if err != nil {
			return nil, err
		}
	}

	settled := 0
	if active && s.IsRunningSettlementEnabled(ctx) {
		settled, err = s.runRunningSettlementTickWithInterval(ctx, time.Now())
		if err != nil {
			return nil, err
		}
	}

	return map[string]any{
		"featureEnabled": true,
		"issuedAccounts": issued,
		"settledJobs":    settled,
	}, nil
}

// ReconcileOnce keeps backward compatibility with old naming.
func (s *BillingService) ReconcileOnce(ctx context.Context) (any, error) {
	return s.RunBaseLoopOnce(ctx)
}

func (s *BillingService) IssueDueAccounts(ctx context.Context) (int, error) {
	if !shouldIssueDueAccounts(s.IsFeatureEnabled(ctx), s.IsActive(ctx)) {
		return 0, nil
	}

	now := time.Now()
	issued := 0
	err := s.q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// These transactions settle accounts in account order. Acquire the
		// timeline lock before any rows so bulk settlement cannot interleave.
		if err := lockBillingTimeline(tx, true); err != nil {
			return err
		}
		issueConfig := loadBillingIssueConfigTx(ctx, tx)
		accountQuery := query.Use(tx).Account
		accounts, err := accountQuery.WithContext(ctx).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(accountQuery.DeletedAt.IsNull()).
			Find()
		if err != nil {
			return err
		}
		for i := range accounts {
			acc := accounts[i]
			issueAmount, periodMinutes := issueConfig.resolveForAccount(acc)
			if !isPeriodicIssueEnabled(periodMinutes) {
				continue
			}
			period := time.Duration(periodMinutes) * time.Minute
			if acc.BillingLastIssuedAt != nil && now.Sub(*acc.BillingLastIssuedAt) < period {
				continue
			}
			if _, err := s.issueAccountNowTx(ctx, tx, acc.ID, issueAmount, now); err != nil {
				return err
			}
			issued++
		}
		return nil
	})
	return issued, err
}

func (s *BillingService) IssueAccountNow(ctx context.Context, accountID uint) error {
	now := time.Now()
	return s.q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockBillingTimeline(tx, false); err != nil {
			return err
		}
		issueConfig := loadBillingIssueConfigTx(ctx, tx)
		accountQuery := query.Use(tx).Account
		account, err := accountQuery.WithContext(ctx).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(accountQuery.ID.Eq(accountID), accountQuery.DeletedAt.IsNull()).
			First()
		if err != nil {
			return err
		}
		issueAmount, _ := issueConfig.resolveForAccount(account)
		_, err = s.issueAccountNowTx(ctx, tx, accountID, issueAmount, now)
		return err
	})
}

func (s *BillingService) IssueUserAccountNow(ctx context.Context, userID, accountID uint) error {
	return query.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return s.issueUserAccountNowTx(ctx, query.Use(tx), userID, accountID)
	})
}

// IssueUserAccountNowInTransaction initializes one user-account billing balance in the caller's transaction.
func (s *BillingService) IssueUserAccountNowInTransaction(
	ctx context.Context,
	tx *query.Query,
	userID, accountID uint,
) error {
	return s.issueUserAccountNowTx(ctx, tx, userID, accountID)
}

func (s *BillingService) bootstrapIssueConfigOnFeatureEnableTx(ctx context.Context, tx *gorm.DB) error {
	issueConfig := loadBillingIssueConfigTx(ctx, tx)
	var accounts []model.Account
	accountQuery := query.Use(tx).Account
	foundAccounts, err := accountQuery.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(accountQuery.DeletedAt.IsNull()).
		Find()
	if err != nil {
		return err
	}
	accounts = make([]model.Account, 0, len(foundAccounts))
	for i := range foundAccounts {
		accounts = append(accounts, *foundAccounts[i])
	}
	for i := range accounts {
		acc := &accounts[i]
		updates := map[string]any{}
		if acc.BillingIssueAmount == nil {
			v := issueConfig.defaultAmount
			updates["billing_issue_amount"] = v
			acc.BillingIssueAmount = &v
		}
		if acc.BillingIssuePeriodMinutes == nil {
			v := issueConfig.defaultPeriod
			updates["billing_issue_period_minutes"] = v
			acc.BillingIssuePeriodMinutes = &v
		}
		if len(updates) > 0 {
			if _, err := accountQuery.WithContext(ctx).
				Where(accountQuery.ID.Eq(acc.ID), accountQuery.DeletedAt.IsNull()).
				Updates(updates); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *BillingService) issueAccountNowTx(
	ctx context.Context,
	tx *gorm.DB,
	accountID uint,
	issueAmount int64,
	now time.Time,
) (int, error) {
	if getSystemBoolWithTx(ctx, tx, model.ConfigKeyEnableBillingActive) {
		if _, err := settleRunningJobsAtTx(ctx, tx, accountID, now); err != nil {
			return 0, err
		}
	}

	txQuery := query.Use(tx)
	uaQuery := txQuery.UserAccount
	amountOverrideEnabled := getSystemBoolWithTx(ctx, tx, model.ConfigKeyBillingAccountIssueAmountOverrideEnabled)
	foundUserAccounts, err := uaQuery.WithContext(tx.Statement.Context).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(uaQuery.AccountID.Eq(accountID), uaQuery.DeletedAt.IsNull()).
		Find()
	if err != nil {
		return 0, err
	}
	for _, ua := range foundUserAccounts {
		issueAmountForUser := resolveUserIssueAmount(issueAmount, ua, amountOverrideEnabled)
		if _, err := uaQuery.WithContext(tx.Statement.Context).
			Where(uaQuery.UserID.Eq(ua.UserID), uaQuery.AccountID.Eq(ua.AccountID), uaQuery.DeletedAt.IsNull()).
			Update(uaQuery.PeriodFreeBalance, issueAmountForUser); err != nil {
			return 0, err
		}
	}

	accountQuery := txQuery.Account
	if _, err := accountQuery.WithContext(tx.Statement.Context).
		Where(accountQuery.ID.Eq(accountID), accountQuery.DeletedAt.IsNull()).
		Update(accountQuery.BillingLastIssuedAt, now); err != nil {
		return 0, err
	}
	return len(foundUserAccounts), nil
}

func (s *BillingService) issueUserAccountNowTx(ctx context.Context, tx *query.Query, userID, accountID uint) error {
	accountQuery := tx.Account
	account, err := accountQuery.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(accountQuery.ID.Eq(accountID), accountQuery.DeletedAt.IsNull()).
		First()
	if err != nil {
		return err
	}
	issueConfig := loadBillingIssueConfigTx(ctx, tx.SystemConfig.WithContext(ctx).UnderlyingDB())
	issueAmount, _ := issueConfig.resolveForAccount(account)

	uaQuery := tx.UserAccount
	ua, err := uaQuery.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(uaQuery.UserID.Eq(userID), uaQuery.AccountID.Eq(accountID), uaQuery.DeletedAt.IsNull()).
		First()
	if err != nil {
		return err
	}

	issueAmount = resolveUserIssueAmount(issueAmount, ua, issueConfig.amountOverrideEnabled)
	_, err = uaQuery.WithContext(ctx).
		Where(uaQuery.UserID.Eq(userID), uaQuery.AccountID.Eq(accountID), uaQuery.DeletedAt.IsNull()).
		Update(uaQuery.PeriodFreeBalance, issueAmount)
	return err
}

func (s *BillingService) runRunningSettlementTickOnce(ctx context.Context, settleAt time.Time) (int, error) {
	settledJobs := 0
	err := s.q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockBillingTimeline(tx, false); err != nil {
			return err
		}
		var err error
		settledJobs, err = settleRunningJobsAtTx(ctx, tx, 0, settleAt)
		return err
	})
	if err == nil {
		klog.Infof("[Billing] running settlement done, settledJobs=%d", settledJobs)
	}
	return settledJobs, err
}

func (s *BillingService) UpdateResourceUnitPrice(ctx context.Context, resourceID uint, unitPrice int64) error {
	return s.q.User.WithContext(ctx).UnderlyingDB().Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := lockBillingTimeline(tx, true); err != nil {
			return err
		}
		txQuery := query.Use(tx)
		resourceQuery := txQuery.Resource
		resource, err := resourceQuery.WithContext(ctx).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(resourceQuery.ID.Eq(resourceID), resourceQuery.DeletedAt.IsNull()).
			First()
		if err != nil {
			return err
		}
		if resource.UnitPrice == unitPrice {
			return nil
		}
		settleAt := time.Now().Truncate(time.Microsecond)
		if getSystemBoolWithTx(ctx, tx, model.ConfigKeyEnableBillingFeature) &&
			getSystemBoolWithTx(ctx, tx, model.ConfigKeyEnableBillingActive) {
			if _, err := settleRunningJobsAtTx(ctx, tx, 0, settleAt); err != nil {
				return err
			}
		}
		change := model.ServingPriceChange{ResourceName: resource.ResourceName, EffectiveAt: settleAt,
			PreviousPrice: resource.UnitPrice, UnitPrice: unitPrice}
		if err := tx.Create(&change).Error; err != nil {
			return err
		}
		_, err = resourceQuery.WithContext(ctx).
			Where(resourceQuery.ID.Eq(resourceID), resourceQuery.DeletedAt.IsNull()).
			Update(resourceQuery.UnitPrice, unitPrice)
		return err
	})
}

func (s *BillingService) settleOneJobByIdentity(ctx context.Context, jobID uint, jobName string, settleAt time.Time) (int64, error) {
	var charged int64
	err := s.q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockBillingTimeline(tx, false); err != nil {
			return err
		}
		jobs := query.Use(tx).Job
		target := jobs.JobName.Eq(jobName)
		if jobID > 0 {
			target = jobs.ID.Eq(jobID)
		}
		job, err := jobs.WithContext(ctx).Where(target, jobs.DeletedAt.IsNull()).
			Clauses(clause.Locking{Strength: "UPDATE"}).First()
		if err != nil {
			return err
		}
		if job.RunningTimestamp.IsZero() {
			return nil
		}
		timeline, err := loadBillingTimeline(ctx, tx, settlementStart(job.RunningTimestamp, job.LastSettledAt))
		if err != nil {
			return err
		}
		charged, err = settleLockedJob(tx, job, settleAt, timeline)
		return err
	})
	return charged, err
}

func settleLockedJob(tx *gorm.DB, job *model.Job, settleAt time.Time, timeline billingTimeline) (int64, error) {
	duration, until, ok := computeSettlementWindow(job.RunningTimestamp, job.LastSettledAt, settleAt, timeline.freeMinutes)
	if !ok {
		return 0, nil
	}
	amount := timeline.charge(job.Resources.Data(), until.Add(-duration), until)
	cost, fraction, err := roundSettlement(amount, job.BilledPointsTotal, job.BillingFraction)
	if err != nil {
		return 0, err
	}
	freeDeduct, extraDeduct, freeDebt, err := deductSettlementCost(tx, job.UserID, job.AccountID, cost)
	if err != nil {
		return 0, err
	}
	jobs := query.Use(tx).Job
	_, err = jobs.WithContext(tx.Statement.Context).
		Where(jobs.ID.Eq(job.ID), jobs.DeletedAt.IsNull()).
		Updates(map[string]any{
			"last_settled_at":     until,
			"billed_points_total": job.BilledPointsTotal + cost,
			"billing_fraction":    fraction,
			"updated_at":          time.Now(),
		})
	if err != nil {
		return 0, err
	}
	klog.Infof("[Billing] settled job=%s window=%s charged=%d free=%d extra=%d debt=%d",
		job.JobName, duration, cost, freeDeduct, extraDeduct, freeDebt)
	return cost, nil
}

func validateBillingUpdate(req BillingUpdate) error {
	if req.RunningSettlementIntervalMinutes != nil && *req.RunningSettlementIntervalMinutes < minRunningSettlementIntervalMinutes {
		return fmt.Errorf("runningSettlementIntervalMinutes must be >= %d", minRunningSettlementIntervalMinutes)
	}
	if req.JobFreeMinutes != nil && *req.JobFreeMinutes < 0 {
		return errors.New("jobFreeMinutes must be >= 0")
	}
	if req.DefaultIssueAmount != nil && *req.DefaultIssueAmount < 0 {
		return errors.New("defaultIssueAmount must be >= 0")
	}
	if req.DefaultIssuePeriodMinutes != nil && *req.DefaultIssuePeriodMinutes <= 0 {
		return errors.New("defaultIssuePeriodMinutes must be > 0")
	}
	return nil
}

func (s *BillingService) resolveBillingFeatureState(
	ctx context.Context,
	req BillingUpdate,
) (currentFeatureEnabled, targetFeatureEnabled bool) {
	currentFeatureEnabled = s.IsFeatureEnabled(ctx)
	targetFeatureEnabled = currentFeatureEnabled
	if req.FeatureEnabled != nil {
		targetFeatureEnabled = *req.FeatureEnabled
	}
	return currentFeatureEnabled, targetFeatureEnabled
}

func buildBillingStatusConfigUpdates(req BillingUpdate, targets billingStatusTargets) map[string]string {
	updates := make(map[string]string)
	if req.FeatureEnabled != nil {
		updates[model.ConfigKeyEnableBillingFeature] = strconv.FormatBool(targets.targetFeatureEnabled)
	}
	if req.Active != nil || targets.currentActive != targets.targetActive {
		updates[model.ConfigKeyEnableBillingActive] = strconv.FormatBool(targets.targetActive)
	}
	if req.RunningSettlementEnabled != nil ||
		targets.currentRunningSettlementEnabled != targets.targetRunningSettlementEnabled {
		updates[model.ConfigKeyEnableRunningSettlement] = strconv.FormatBool(targets.targetRunningSettlementEnabled)
	}
	if req.RunningSettlementIntervalMinutes != nil {
		updates[model.ConfigKeyRunningSettlementIntervalMinute] = strconv.Itoa(*req.RunningSettlementIntervalMinutes)
	}
	if req.JobFreeMinutes != nil {
		updates[model.ConfigKeyBillingJobFreeMinutes] = strconv.Itoa(*req.JobFreeMinutes)
	}
	if req.DefaultIssueAmount != nil {
		updates[model.ConfigKeyBillingDefaultIssueAmount] = FormatBillingAmountConfigValue(*req.DefaultIssueAmount)
	}
	if req.DefaultIssuePeriodMinutes != nil {
		updates[model.ConfigKeyBillingDefaultIssuePeriodMinute] = strconv.Itoa(*req.DefaultIssuePeriodMinutes)
	}
	if req.AccountIssueAmountOverrideEnabled != nil {
		updates[model.ConfigKeyBillingAccountIssueAmountOverrideEnabled] = strconv.FormatBool(*req.AccountIssueAmountOverrideEnabled)
	}
	if req.AccountIssuePeriodOverrideEnabled != nil {
		updates[model.ConfigKeyBillingAccountIssuePeriodOverrideEnabled] = strconv.FormatBool(*req.AccountIssuePeriodOverrideEnabled)
	}
	return updates
}

func normalizeBillingStatusTargets(targets billingStatusTargets) billingStatusTargets {
	if !targets.targetFeatureEnabled {
		targets.targetActive = false
	}
	if !targets.currentBaseLoopCronEnabled {
		targets.targetRunningSettlementEnabled = false
	}
	if !targets.targetActive {
		targets.targetRunningSettlementEnabled = false
	}
	return targets
}

func shouldSuspendBillingBaseLoopCron(targets billingStatusTargets) bool {
	return !targets.targetFeatureEnabled || !targets.targetActive
}

func applySystemConfigUpdates(ctx context.Context, tx *gorm.DB, updates map[string]string) error {
	for k, v := range updates {
		if err := upsertSystemConfigTx(ctx, tx, k, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *BillingService) bootstrapOnFirstFeatureEnable(
	ctx context.Context,
	tx *gorm.DB,
	req BillingUpdate,
	currentFeatureEnabled bool,
) error {
	if req.FeatureEnabled != nil && *req.FeatureEnabled && !currentFeatureEnabled {
		return s.bootstrapIssueConfigOnFeatureEnableTx(ctx, tx)
	}
	return nil
}

func (s *BillingService) shouldPreSettleBeforeStatusUpdate(
	ctx context.Context,
	req BillingUpdate,
	currentFeatureEnabled bool,
	currentActive bool,
	targetFeatureEnabled bool,
	targetActive bool,
) bool {
	if !currentFeatureEnabled || !currentActive {
		return false
	}
	if !targetFeatureEnabled || !targetActive {
		return true
	}
	if req.JobFreeMinutes != nil && *req.JobFreeMinutes != s.GetJobFreeMinutes(ctx) {
		return true
	}
	return false
}

func (s *BillingService) issueConfiguredAccountsNowTx(
	ctx context.Context,
	tx *gorm.DB,
	now time.Time,
	onlyNeverIssued bool,
) (accountsAffected, userAccountsAffected int, err error) {
	issueConfig := loadBillingIssueConfigTx(ctx, tx)
	accountQuery := query.Use(tx).Account
	foundAccounts, err := accountQuery.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(accountQuery.DeletedAt.IsNull()).
		Find()
	if err != nil {
		return 0, 0, err
	}
	for _, account := range foundAccounts {
		if onlyNeverIssued && account.BillingLastIssuedAt != nil && !account.BillingLastIssuedAt.IsZero() {
			continue
		}
		issueAmount, _ := issueConfig.resolveForAccount(account)
		issuedUserAccounts, err := s.issueAccountNowTx(ctx, tx, account.ID, issueAmount, now)
		if err != nil {
			return 0, 0, err
		}
		accountsAffected++
		userAccountsAffected += issuedUserAccounts
	}
	return accountsAffected, userAccountsAffected, nil
}

func (s *BillingService) ResetAllPeriodFreeBalances(ctx context.Context) (*BillingResetAllResult, error) {
	now := time.Now()
	result := &BillingResetAllResult{IssuedAt: now}
	err := s.q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockBillingTimeline(tx, true); err != nil {
			return err
		}
		accountsAffected, userAccountsAffected, err := s.issueConfiguredAccountsNowTx(ctx, tx, now, false)
		if err != nil {
			return err
		}
		result.AccountsAffected = accountsAffected
		result.UserAccountsAffected = userAccountsAffected
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func ensureBillingBaseLoopCronConfig(ctx context.Context, tx *gorm.DB, targetFeatureEnabled bool) error {
	jobName := patrol.TRIGGER_BILLING_BASE_LOOP_JOB
	cronQuery := query.Use(tx).CronJobConfig
	_, cronErr := cronQuery.WithContext(ctx).Where(cronQuery.Name.Eq(jobName)).First()
	if errors.Is(cronErr, gorm.ErrRecordNotFound) {
		if targetFeatureEnabled {
			newJob := &model.CronJobConfig{
				Name:    jobName,
				Type:    model.CronJobTypePatrolFunc,
				Spec:    "*/1 * * * *",
				Status:  model.CronJobConfigStatusSuspended,
				Config:  datatypes.JSON("{}"),
				EntryID: -1,
			}
			return tx.WithContext(ctx).Create(newJob).Error
		}
		return nil
	}
	return cronErr
}

func deductSettlementCost(tx *gorm.DB, userID, accountID uint, jobCost int64) (freeDeduct, extraDeduct, freeDebt int64, err error) {
	if jobCost <= 0 {
		return 0, 0, 0, nil
	}
	txQuery := query.Use(tx)
	uaQuery := txQuery.UserAccount
	ua, err := uaQuery.WithContext(tx.Statement.Context).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(uaQuery.UserID.Eq(userID), uaQuery.AccountID.Eq(accountID), uaQuery.DeletedAt.IsNull()).
		First()
	if err != nil {
		return 0, 0, 0, err
	}
	userQuery := txQuery.User
	user, err := userQuery.WithContext(tx.Statement.Context).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(userQuery.ID.Eq(userID), userQuery.DeletedAt.IsNull()).
		First()
	if err != nil {
		return 0, 0, 0, err
	}

	freeDeduct, extraDeduct, freeDebt = computeSettlementDeductions(ua.PeriodFreeBalance, user.ExtraBalance, jobCost)
	newPeriodFreeBalance := ua.PeriodFreeBalance - freeDeduct - freeDebt
	newExtraBalance := user.ExtraBalance - extraDeduct

	if _, err := uaQuery.WithContext(tx.Statement.Context).
		Where(uaQuery.UserID.Eq(ua.UserID), uaQuery.AccountID.Eq(ua.AccountID), uaQuery.DeletedAt.IsNull()).
		Update(uaQuery.PeriodFreeBalance, newPeriodFreeBalance); err != nil {
		return 0, 0, 0, err
	}
	if extraDeduct > 0 {
		if _, err := userQuery.WithContext(tx.Statement.Context).
			Where(userQuery.ID.Eq(user.ID), userQuery.DeletedAt.IsNull()).
			Update(userQuery.ExtraBalance, newExtraBalance); err != nil {
			return 0, 0, 0, err
		}
	}
	return freeDeduct, extraDeduct, freeDebt, nil
}

func computeSettlementDeductions(periodFreeBalance, extraBalance, jobCost int64) (freeDeduct, extraDeduct, freeDebt int64) {
	if jobCost <= 0 {
		return 0, 0, 0
	}

	freeAvailable := periodFreeBalance
	if freeAvailable < 0 {
		freeAvailable = 0
	}
	extraAvailable := extraBalance
	if extraAvailable < 0 {
		extraAvailable = 0
	}

	remaining := jobCost
	freeDeduct = minInt64(remaining, freeAvailable)
	remaining -= freeDeduct
	extraDeduct = minInt64(remaining, extraAvailable)
	remaining -= extraDeduct
	freeDebt = remaining

	return freeDeduct, extraDeduct, freeDebt
}

func settleRunningJobsAtTx(ctx context.Context, tx *gorm.DB, accountID uint, settleAt time.Time) (int, error) {
	txQuery := query.Use(tx)
	// Final Pod settlement locks its usage row before a balance. Reserve those rows in
	// the same order here, before training jobs can acquire any of the shared balances.
	usages, err := unsettledServingUsages(tx, accountID)
	if err != nil {
		return 0, err
	}
	jobQuery := txQuery.Job
	jobs := jobQuery.WithContext(ctx).Where(jobQuery.DeletedAt.IsNull(), jobQuery.Status.Eq(string(batch.Running)))
	if accountID != 0 {
		jobs = jobs.Where(jobQuery.AccountID.Eq(accountID))
	}
	foundJobs, err := jobs.Order(jobQuery.ID).Clauses(clause.Locking{Strength: "UPDATE"}).Find()
	if err != nil {
		return 0, err
	}

	if len(foundJobs)+len(usages) == 0 {
		return 0, nil
	}
	timeline, err := loadBillingTimeline(ctx, tx, earliestSettlementStart(settleAt, foundJobs, usages))
	if err != nil {
		return 0, err
	}
	settledJobs := 0
	for _, job := range foundJobs {
		charged, settleErr := settleLockedJob(tx, job, settleAt, timeline)
		if settleErr != nil {
			return 0, settleErr
		}
		if charged > 0 {
			settledJobs++
		}
	}
	for i := range usages {
		charged, err := settleServingUsageTx(tx, &usages[i], timeline)
		if err != nil {
			return 0, err
		}
		if charged > 0 {
			settledJobs++
		}
	}
	return settledJobs, nil
}

func earliestSettlementStart(settleAt time.Time, foundJobs []*model.Job, usages []model.ServingUsage) time.Time {
	since := settleAt
	for _, job := range foundJobs {
		if start := settlementStart(job.RunningTimestamp, job.LastSettledAt); !start.IsZero() && start.Before(since) {
			since = start
		}
	}
	for i := range usages {
		if start := settlementStart(usages[i].StartedAt, usages[i].LastSettledAt); start.Before(since) {
			since = start
		}
	}
	return since
}

func resolveEffectiveIssueConfig(
	account *model.Account,
	amountOverrideEnabled bool,
	periodOverrideEnabled bool,
	defaultAmount int64,
	defaultPeriod int,
) (issueAmount int64, periodMinutes int) {
	issueAmount = defaultAmount
	periodMinutes = defaultPeriod
	if amountOverrideEnabled && account != nil && account.BillingIssueAmount != nil {
		issueAmount = *account.BillingIssueAmount
	}
	if periodOverrideEnabled && account != nil && account.BillingIssuePeriodMinutes != nil {
		periodMinutes = *account.BillingIssuePeriodMinutes
	}
	if issueAmount < 0 {
		issueAmount = 0
	}
	if periodMinutes <= 0 {
		periodMinutes = 0
	}
	return issueAmount, periodMinutes
}

func resolveUserIssueAmount(issueAmount int64, userAccount *model.UserAccount, amountOverrideEnabled bool) int64 {
	if amountOverrideEnabled && userAccount != nil && userAccount.BillingIssueAmountOverride != nil {
		issueAmount = *userAccount.BillingIssueAmountOverride
	}
	if issueAmount < 0 {
		return 0
	}
	return issueAmount
}

func (cfg billingIssueConfig) resolveForAccount(account *model.Account) (issueAmount int64, periodMinutes int) {
	return resolveEffectiveIssueConfig(
		account,
		cfg.amountOverrideEnabled,
		cfg.periodOverrideEnabled,
		cfg.defaultAmount,
		cfg.defaultPeriod,
	)
}

func shouldIssueDueAccounts(featureEnabled, active bool) bool {
	return featureEnabled && active
}

func isPeriodicIssueEnabled(periodMinutes int) bool {
	return periodMinutes > 0
}

func upsertSystemConfigTx(ctx context.Context, tx *gorm.DB, key, value string) error {
	cfgQuery := query.Use(tx).SystemConfig
	if _, err := cfgQuery.WithContext(ctx).
		Where(cfgQuery.Key.Eq(key)).
		Update(cfgQuery.Value, value); err != nil {
		return err
	}
	cnt, err := cfgQuery.WithContext(ctx).Where(cfgQuery.Key.Eq(key)).Count()
	if err != nil {
		return err
	}
	if cnt > 0 {
		return nil
	}
	return tx.WithContext(ctx).Create(&model.SystemConfig{Key: key, Value: value}).Error
}

func getSystemIntWithTx(ctx context.Context, tx *gorm.DB, key string, def int) int {
	cfgQuery := query.Use(tx).SystemConfig
	cfg, err := cfgQuery.WithContext(ctx).Where(cfgQuery.Key.Eq(key)).First()
	if err != nil {
		return def
	}
	v, err := strconv.Atoi(cfg.Value)
	if err != nil {
		return def
	}
	return v
}

func getDefaultIssueAmountWithTx(ctx context.Context, tx *gorm.DB) int64 {
	cfgQuery := query.Use(tx).SystemConfig
	cfg, err := cfgQuery.WithContext(ctx).Where(cfgQuery.Key.Eq(model.ConfigKeyBillingDefaultIssueAmount)).First()
	if err != nil {
		return defaultBillingIssueAmount
	}
	return ParseBillingAmountConfigValue(cfg.Value, defaultBillingIssueAmount)
}

func getSystemBoolWithTx(ctx context.Context, tx *gorm.DB, key string) bool {
	cfgQuery := query.Use(tx).SystemConfig
	cfg, err := cfgQuery.WithContext(ctx).Where(cfgQuery.Key.Eq(key)).First()
	if err != nil {
		return false
	}
	v, err := strconv.ParseBool(cfg.Value)
	if err != nil {
		return false
	}
	return v
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func loadBillingIssueConfigTx(ctx context.Context, tx *gorm.DB) billingIssueConfig {
	defaultAmount := getDefaultIssueAmountWithTx(ctx, tx)
	if defaultAmount < 0 {
		defaultAmount = defaultBillingIssueAmount
	}
	defaultPeriod := getSystemIntWithTx(ctx, tx, model.ConfigKeyBillingDefaultIssuePeriodMinute, defaultBillingIssuePeriodMinutes)
	if defaultPeriod <= 0 {
		defaultPeriod = defaultBillingIssuePeriodMinutes
	}
	return billingIssueConfig{
		defaultAmount:         defaultAmount,
		defaultPeriod:         defaultPeriod,
		amountOverrideEnabled: getSystemBoolWithTx(ctx, tx, model.ConfigKeyBillingAccountIssueAmountOverrideEnabled),
		periodOverrideEnabled: getSystemBoolWithTx(ctx, tx, model.ConfigKeyBillingAccountIssuePeriodOverrideEnabled),
	}
}

func (s *BillingService) syncBillingCronState(ctx context.Context, shouldSuspend bool) error {
	if s.cronJobManager == nil {
		return nil
	}
	if !shouldSuspend {
		return nil
	}
	configs, err := s.cronJobManager.GetCronjobConfigs(ctx, []string{patrol.TRIGGER_BILLING_BASE_LOOP_JOB}, nil, nil, nil)
	if err != nil {
		return fmt.Errorf("sync billing cron state failed: %w", err)
	}
	if len(configs) == 0 {
		return nil
	}
	if configs[0] == nil || configs[0].Status == model.CronJobConfigStatusSuspended {
		return nil
	}
	desiredStatus := model.CronJobConfigStatusSuspended
	if err := s.cronJobManager.UpdateJobConfig(nil, patrol.TRIGGER_BILLING_BASE_LOOP_JOB, nil, nil, &desiredStatus, nil); err != nil {
		return fmt.Errorf("update billing cron state failed: %w", err)
	}
	return nil
}

func (s *BillingService) IsUserFacingEnabled(ctx context.Context) bool {
	return s.IsFeatureEnabled(ctx) && s.IsActive(ctx)
}

func (s *BillingService) readBoolConfig(ctx context.Context, key string) bool {
	val := s.readConfigValue(ctx, key)
	if val == "" {
		return false
	}
	b, err := strconv.ParseBool(val)
	if err != nil {
		return false
	}
	return b
}

func (s *BillingService) readIntConfig(ctx context.Context, key string, def int) int {
	val := s.readConfigValue(ctx, key)
	if val == "" {
		return def
	}
	i, err := strconv.Atoi(val)
	if err != nil {
		return def
	}
	return i
}

func (s *BillingService) readAmountConfig(ctx context.Context, key string, def int64) int64 {
	val := s.readConfigValue(ctx, key)
	if val == "" {
		return def
	}
	return ParseBillingAmountConfigValue(val, def)
}

func (s *BillingService) readConfigValue(ctx context.Context, key string) string {
	sc := s.q.SystemConfig
	cfg, err := sc.WithContext(ctx).Where(sc.Key.Eq(key)).First()
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			klog.Errorf("[Billing] read config %s failed: %v", key, err)
		}
		return ""
	}
	return cfg.Value
}
