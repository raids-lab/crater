package service

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
)

// ServingSettlementError reports a settlement failure after usage has been committed.
type ServingSettlementError struct{ Err error }

func (e *ServingSettlementError) Error() string {
	return "settle recorded serving usage: " + e.Err.Error()
}
func (e *ServingSettlementError) Unwrap() error { return e.Err }

// ObserveServingUsage commits occupancy before settlement so finance errors
// leave the full interval available for retry after the Pod is released.
func (s *BillingService) ObserveServingUsage(ctx context.Context, observed *model.ServingUsage) error {
	db := s.q.DB().WithContext(ctx)
	checkpoint := *observed
	if err := db.Transaction(func(tx *gorm.DB) error {
		return recordServingObservation(tx, &checkpoint)
	}); err != nil {
		return err
	}
	if checkpoint.SettlementBlockedAt != nil {
		return nil
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := lockServingBillingTimeline(tx, false); err != nil {
			return err
		}
		var current model.ServingUsage
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, "pod_uid = ?", observed.PodUID).Error; err != nil {
			return err
		}
		if current.SettlementBlockedAt != nil ||
			(current.LastSettledAt != nil && !current.LastSettledAt.Before(current.ObservedUntil)) {
			return nil
		}
		enabled, err := servingBillingEnabled(ctx, tx)
		if err != nil {
			return err
		}
		if current.EndedAt == nil && enabled {
			return nil
		}
		prices, err := loadUnitPriceMapTx(ctx, tx)
		if err != nil {
			return err
		}
		epoch, err := servingBillingEpoch(tx)
		if err != nil {
			return err
		}
		_, err = settleServingUsageTx(ctx, tx, &current, prices, epoch)
		return err
	}); err != nil {
		return &ServingSettlementError{Err: err}
	}
	return nil
}

func recordServingObservation(tx *gorm.DB, checkpoint *model.ServingUsage) error {
	if err := lockServingBillingTimeline(tx, false); err != nil {
		return err
	}
	if checkpoint.EndedAt != nil {
		checkpoint.ObservedUntil = *checkpoint.EndedAt
	} else if checkpoint.ObservedUntil.Before(checkpoint.StartedAt) {
		checkpoint.ObservedUntil = checkpoint.StartedAt
	}
	// Keep the first final observation, even if concurrent collectors report stale running state.
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "pod_uid"}},
		DoUpdates: clause.Assignments(map[string]any{
			"observed_until": gorm.Expr(`CASE WHEN excluded.ended_at IS NOT NULL
				OR excluded.observed_until > serving_usages.observed_until
				THEN excluded.observed_until ELSE serving_usages.observed_until END`),
			"ended_at":   gorm.Expr("excluded.ended_at"),
			"updated_at": gorm.Expr("excluded.updated_at"),
		}),
		Where: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "serving_usages.ended_at IS NULL"}}},
	}, clause.Returning{Columns: []clause.Column{{Name: "settlement_blocked_at"}}}).Create(checkpoint).Error
}

// Called by the same periodic, price-change and account-credit transactions as jobs.
func unsettledServingUsages(tx *gorm.DB, accountID uint) ([]model.ServingUsage, error) {
	var usages []model.ServingUsage
	q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Order("pod_uid")
	if accountID != 0 {
		q = q.Where("account_id = ?", accountID)
	}
	err := q.Where("observed_until > started_at").
		Where("last_settled_at IS NULL OR last_settled_at < observed_until").
		Where(`settlement_blocked_at IS NULL OR (
			EXISTS (SELECT 1 FROM users u WHERE u.id = serving_usages.user_id AND u.deleted_at IS NULL)
			AND EXISTS (SELECT 1 FROM user_accounts ua WHERE ua.user_id = serving_usages.user_id
				AND ua.account_id = serving_usages.account_id AND ua.deleted_at IS NULL)
		)`).Find(&usages).Error
	return usages, err
}

func settleServingUsagesTx(ctx context.Context, tx *gorm.DB, usages []model.ServingUsage, prices map[string]int64) (int, error) {
	if len(usages) == 0 {
		return 0, nil
	}
	epoch, err := servingBillingEpoch(tx)
	if err != nil {
		return 0, err
	}
	count := 0
	for i := range usages {
		cost, err := settleServingUsageTx(ctx, tx, &usages[i], prices, epoch)
		if err != nil {
			return 0, err
		}
		if cost > 0 {
			count++
		}
	}
	return count, nil
}

// Previous installs may still have a billing activation checkpoint.
func servingBillingEpoch(tx *gorm.DB) (time.Time, error) {
	var epoch model.SystemConfig
	if err := tx.Where("key = ?", model.ConfigKeyServingBillingEpoch).Limit(1).Find(&epoch).Error; err != nil {
		return time.Time{}, err
	}
	if epoch.Value == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, epoch.Value)
}

func settleServingUsageTx(
	ctx context.Context, tx *gorm.DB, usage *model.ServingUsage, prices map[string]int64, epoch time.Time,
) (int64, error) {
	cursor := usage.LastSettledAt
	if !epoch.IsZero() && (cursor == nil || cursor.Before(epoch)) {
		cursor = &epoch
	}
	freeMinutes := getSystemIntWithTx(ctx, tx, model.ConfigKeyBillingJobFreeMinutes, defaultBillingJobFreeMinutes)
	duration, until, ok := computeSettlementWindow(usage.StartedAt, cursor, usage.ObservedUntil, freeMinutes)
	if !ok {
		return 0, nil
	}
	cost, err := chargeEnabledServingIntervals(ctx, tx, usage, prices, until.Add(-duration), until)
	if err != nil {
		return 0, err
	}
	if cost > 0 {
		if _, _, _, err := deductSettlementCost(tx, usage.UserID, usage.AccountID, cost); errors.Is(err, gorm.ErrRecordNotFound) {
			if usage.SettlementBlockedAt != nil {
				return 0, nil
			}
			if err := tx.Model(usage).Update("settlement_blocked_at", time.Now()).Error; err != nil {
				return 0, err
			}
			klog.InfoS("serving settlement blocked: billing principal unavailable", "podUID", usage.PodUID)
			return 0, nil
		} else if err != nil {
			return 0, err
		}
	}
	total := usage.BilledPointsTotal + cost
	err = tx.Model(usage).Updates(map[string]any{"last_settled_at": until, "billed_points_total": total, "settlement_blocked_at": nil}).Error
	return cost, err
}

// ServingBillingSummary summarizes recorded Pod occupancy and settlements for one deployment.
type ServingBillingSummary struct {
	BilledPoints      float64         `json:"billedPoints"`
	LastSettledAt     *time.Time      `json:"lastSettledAt,omitempty"`
	SettlementBlocked bool            `json:"settlementBlocked,omitempty"`
	MeteredPods       int64           `json:"meteredPods"`
	FirstPodStartedAt *time.Time      `json:"firstPodStartedAt,omitempty"`
	LastPodEndedAt    *time.Time      `json:"lastPodEndedAt,omitempty"`
	PodSeconds        int64           `json:"podSeconds"`
	PodRuns           []ServingPodRun `json:"podRuns,omitempty"`
}

// ServingPodRun identifies a completed Pod and its recorded occupancy window.
type ServingPodRun struct {
	UID       string    `json:"uid"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt"`
}

func (s *BillingService) servingUsageScope(ctx context.Context, deploymentID string, userID, accountID uint) *gorm.DB {
	return s.q.User.WithContext(ctx).UnderlyingDB().Session(&gorm.Session{NewDB: true, Context: ctx}).
		Model(&model.ServingUsage{}).
		Where("deployment_id = ? AND user_id = ? AND account_id = ?", deploymentID, userID, accountID)
}

// ServingPodUsage finds one completed Pod within an authorized deployment.
func (s *BillingService) ServingPodUsage(
	ctx context.Context, deploymentID string, userID, accountID uint, namespace, podUID string,
) (*ServingPodRun, error) {
	var usage model.ServingUsage
	err := s.servingUsageScope(ctx, deploymentID, userID, accountID).
		Where("namespace = ? AND pod_uid = ? AND ended_at > started_at", namespace, podUID).
		Select("pod_uid, started_at, ended_at").Take(&usage).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ServingPodRun{UID: usage.PodUID, StartedAt: usage.StartedAt, EndedAt: *usage.EndedAt}, nil
}

// ServingBilledPoints returns a deployment's settled charges without loading its Pod history.
func (s *BillingService) ServingBilledPoints(
	ctx context.Context, deploymentID string, userID, accountID uint,
) (*float64, error) {
	var total sql.NullInt64
	err := s.servingUsageScope(ctx, deploymentID, userID, accountID).
		Where("last_settled_at IS NOT NULL").Select("SUM(billed_points_total)").Row().Scan(&total)
	if err != nil || !total.Valid {
		return nil, err
	}
	points := ToDisplayPoints(total.Int64)
	return &points, nil
}

func (s *BillingService) ServingBilling(
	ctx context.Context, deploymentID string, userID, accountID uint,
) (ServingBillingSummary, error) {
	var usage []model.ServingUsage
	err := s.servingUsageScope(ctx, deploymentID, userID, accountID).
		Select("pod_uid, started_at, observed_until, ended_at, last_settled_at, billed_points_total, settlement_blocked_at").
		Order("started_at DESC, pod_uid").Find(&usage).Error
	if err != nil {
		return ServingBillingSummary{}, err
	}
	summary := ServingBillingSummary{MeteredPods: int64(len(usage))}
	var billed int64
	for i := range usage {
		pod := &usage[i]
		billed += pod.BilledPointsTotal
		summary.SettlementBlocked = summary.SettlementBlocked || pod.SettlementBlockedAt != nil
		// Newest-first order leaves the earliest recorded start in the summary.
		if !pod.StartedAt.IsZero() {
			summary.FirstPodStartedAt = &pod.StartedAt
		}
		until := pod.ObservedUntil
		if pod.EndedAt != nil {
			until = *pod.EndedAt
			if !pod.StartedAt.IsZero() && until.After(pod.StartedAt) {
				summary.PodRuns = append(summary.PodRuns, ServingPodRun{UID: pod.PodUID, StartedAt: pod.StartedAt, EndedAt: until})
			}
			if summary.LastPodEndedAt == nil || pod.EndedAt.After(*summary.LastPodEndedAt) {
				summary.LastPodEndedAt = pod.EndedAt
			}
		}
		if !pod.StartedAt.IsZero() && until.After(pod.StartedAt) {
			summary.PodSeconds += int64(until.Sub(pod.StartedAt) / time.Second)
		}
		if pod.LastSettledAt != nil && (summary.LastSettledAt == nil || pod.LastSettledAt.After(*summary.LastSettledAt)) {
			summary.LastSettledAt = pod.LastSettledAt
		}
	}
	summary.BilledPoints = ToDisplayPoints(billed)
	return summary, nil
}
