package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bytedance/mockey"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/kthena/kthenatest"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/pkg/config"

	"gorm.io/datatypes"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
)

func servingPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set CRATER_TEST_POSTGRES_DSN for concurrent admission and settlement tests")
	}
	schema := fmt.Sprintf("serving_test_%d", time.Now().UnixNano())
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("invalid PostgreSQL test URL")
		}
		params := u.Query()
		params.Set("search_path", schema)
		u.RawQuery = params.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + schema
	}
	db, err := gorm.Open(
		postgres.Open(dsn),
		&gorm.Config{IgnoreRelationshipsWhenMigrating: true, DisableForeignKeyConstraintWhenMigrating: true},
	)
	must(t, err)
	pool, err := db.DB()
	must(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	must(t, db.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		if err := db.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	var current string
	must(t, db.Raw("SELECT current_schema()").Scan(&current).Error)
	if current != schema {
		t.Fatalf("expected isolated schema %s, got %s", schema, current)
	}

	return db
}

func TestPostgresServingBillingRetainsUnpaidIntervalForMissingPrincipal(t *testing.T) {
	checkServingBillingMissingPrincipal(t, func(t *testing.T) (*BillingService, *gorm.DB) {
		t.Helper()
		db := servingPostgres(t)
		return seedServingBilling(t, db), db
	})
}

func TestPostgresAdmissionLeavesConnectionsForPolicyQueries(t *testing.T) {
	policies := servingPostgres(t)
	pool, err := policies.DB()
	must(t, err)
	const requests = 2
	pool.SetMaxOpenConns(requests)
	locks, err := newAdmissionPool(policies)
	must(t, err)
	lockPool, err := locks.DB()
	must(t, err)
	t.Cleanup(func() { _ = lockPool.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered := make(chan struct{}, requests)
	proceed := make(chan struct{})
	results := make(chan error, requests)
	for userID := range uint(requests) {
		go func() {
			results <- withAdmissionLock(ctx, locks, userID+1, 1, func() error {
				entered <- struct{}{}
				select {
				case <-proceed:
				case <-ctx.Done():
					return ctx.Err()
				}
				return policies.WithContext(ctx).Exec("SELECT 1").Error
			})
		}()
	}
	for range requests {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(proceed)
	for range requests {
		must(t, <-results)
	}
}

func TestPostgresTrainingAndServingSettleTogether(t *testing.T) {
	db := servingPostgres(t)
	svc := seedServingBilling(t, db)
	start := time.Now().UTC().Truncate(time.Second)
	half, end := start.Add(30*time.Minute), start.Add(time.Hour)
	const gpu corev1.ResourceName = "nvidia.com/gpu"
	must(t, db.Model(&model.Resource{}).Where("resource_name = ?", "cpu").Update("unit_price", 3*BillingPointScale).Error)
	must(t, db.Create(&model.Resource{ResourceName: "memory", UnitPrice: BillingPointScale / 5}).Error)
	must(t, db.Create(&model.Resource{ResourceName: string(gpu), UnitPrice: 5 * BillingPointScale}).Error)
	resources := datatypes.NewJSONType(corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("512Mi"),
		gpu: resource.MustParse("2"),
	})
	job := model.Job{JobName: "training", UserID: 1, AccountID: 2, Status: batch.Running, RunningTimestamp: start, Resources: resources}
	must(t, db.Create(&job).Error)
	usage := model.ServingUsage{
		PodUID:        "pod",
		DeploymentID:  "serving",
		UserID:        1,
		AccountID:     2,
		StartedAt:     start,
		ObservedUntil: half,
		Resources:     resources,
	}
	must(t, svc.ObserveServingUsage(t.Context(), &usage))

	// Pause the batch at its first balance write. Another connection must already be unable to lock this Pod.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	balanceLocked, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	must(t, db.Callback().Update().After("gorm:update").Register("test:pause_balance", func(tx *gorm.DB) {
		if tx.Statement.Table == "user_accounts" {
			once.Do(func() {
				close(balanceLocked)
				select {
				case <-release:
				case <-ctx.Done():
				}
			})
		}
	}))
	periodic := make(chan error, 1)
	go func() {
		periodic <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			_, err := settleRunningJobsAtTx(ctx, tx, 0, half)
			return err
		})
	}()
	select {
	case <-balanceLocked:
	case err := <-periodic:
		t.Fatalf("batch ended before balance update: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	lockErr := db.WithContext(ctx).Exec("SELECT pod_uid FROM serving_usages WHERE pod_uid = ? FOR UPDATE NOWAIT", usage.PodUID).Error
	var pgErr interface{ SQLState() string }
	if !errors.As(lockErr, &pgErr) || pgErr.SQLState() != "55P03" {
		t.Errorf("usage row was not locked ahead of the job balance: %v", lockErr)
	}
	usage.ObservedUntil, usage.EndedAt = end, &end
	final := make(chan error, 1)
	go func() { final <- svc.ObserveServingUsage(ctx, &usage) }()
	close(release)
	must(t, <-periodic)
	must(t, <-final)
	must(t, svc.ObserveServingUsage(ctx, &usage))
	must(t, db.First(&job, job.ID).Error)
	must(t, db.First(&usage, "pod_uid = ?", usage.PodUID).Error)
	const halfHourCharge = 8_050_000
	if job.BilledPointsTotal != halfHourCharge || usage.BilledPointsTotal != 2*halfHourCharge {
		t.Fatalf("training charged %d, serving charged %d", job.BilledPointsTotal, usage.BilledPointsTotal)
	}
	summary, err := svc.ServingBilling(t.Context(), usage.DeploymentID, usage.UserID, usage.AccountID, false)
	must(t, err)
	if summary.BilledPoints != 16.10 {
		t.Fatalf("running deployment billing = %+v", summary)
	}
	var account model.UserAccount
	must(t, db.First(&account).Error)
	if account.PeriodFreeBalance != 100*BillingPointScale-3*halfHourCharge {
		t.Fatalf("balance = %d after half an hour of training and one hour of serving", account.PeriodFreeBalance)
	}
}

func TestPostgresServingBillingSwitchDuringObservationGap(t *testing.T) {
	db := servingPostgres(t)
	svc := seedServingBilling(t, db)
	must(t, db.AutoMigrate(&model.CronJobConfig{}))
	ctx := t.Context()
	start := time.Now().UTC().Truncate(time.Second).Add(-3 * time.Hour)
	usage := model.ServingUsage{
		PodUID:        "toggle-pod",
		DeploymentID:  "deployment",
		UserID:        1,
		AccountID:     2,
		StartedAt:     start,
		ObservedUntil: start.Add(5 * time.Minute),
		Resources:     datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}),
	}
	must(t, svc.ObserveServingUsage(ctx, &usage))
	toggle := func(at time.Time, state bool) {
		t.Helper()
		must(t, db.Transaction(func(tx *gorm.DB) error {
			return svc.applyStatusUpdateTx(
				ctx,
				tx,
				BillingUpdate{},
				true,
				true,
				false,
				false,
				at,
				map[string]string{model.ConfigKeyEnableBillingActive: strconv.FormatBool(state)},
			)
		}))
	}
	toggle(start.Add(30*time.Minute), false)
	usage.ObservedUntil = start.Add(45 * time.Minute)
	must(t, svc.ObserveServingUsage(ctx, &usage))
	var row model.ServingUsage
	must(t, db.First(&row, "pod_uid = ?", usage.PodUID).Error)
	if row.BilledPointsTotal != 30*BillingPointScale {
		t.Fatalf("unobserved active time before disable: billed %d", row.BilledPointsTotal)
	}
	toggle(start.Add(90*time.Minute), true)
	end := start.Add(2 * time.Hour)
	usage.EndedAt = &end
	usage.ObservedUntil = end
	for range 2 {
		must(t, svc.ObserveServingUsage(ctx, &usage))
	}
	must(t, db.First(&row, "pod_uid = ?", usage.PodUID).Error)
	if row.BilledPointsTotal != 60*BillingPointScale || row.LastSettledAt == nil || !row.LastSettledAt.Equal(end) {
		t.Fatalf("final settlement: %+v", row)
	}
}

func TestPostgresServingPriceChangeSerializesFinalObservation(t *testing.T) {
	for _, state := range []string{"new usage", "settled through last observation"} {
		t.Run(state, func(t *testing.T) {
			db := servingPostgres(t)
			svc := seedServingBilling(t, db)
			start := time.Now().UTC().Truncate(time.Second).Add(-15 * time.Minute)
			resources := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}
			// The batch locks an unrelated training account. It cannot serialize this Pod's charge.
			must(t, db.Create(&model.UserAccount{UserID: 1, AccountID: 3, PeriodFreeBalance: 100 * BillingPointScale}).Error)
			must(t, db.Create(&model.Job{
				JobName: "training", UserID: 1, AccountID: 3, Status: batch.Running,
				RunningTimestamp: start, Resources: datatypes.NewJSONType(resources),
			}).Error)
			usage := model.ServingUsage{
				PodUID: "pod-price-change", DeploymentID: "deployment", UserID: 1, AccountID: 2,
				StartedAt: start, ObservedUntil: start.Add(5 * time.Minute),
				Resources: datatypes.NewJSONType(resources),
			}
			if state != "new usage" {
				must(t, svc.ObserveServingUsage(t.Context(), &usage))
				must(t, db.Transaction(func(tx *gorm.DB) error {
					_, err := settleRunningJobsAtTx(t.Context(), tx, usage.AccountID, usage.ObservedUntil)
					return err
				}))
			}
			var old model.Resource
			must(t, db.First(&old, "resource_name = ?", "cpu").Error)
			const newPrice = 120 * BillingPointScale
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			changeReady := make(chan time.Time, 1)
			release := make(chan struct{})
			must(t, db.Callback().Create().Before("gorm:create").Register("test:pause_price_change", func(tx *gorm.DB) {
				if change, ok := tx.Statement.Dest.(*model.ServingPriceChange); ok {
					changeReady <- change.EffectiveAt.Truncate(time.Microsecond)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
			}))
			priceDone := make(chan error, 1)
			go func() { priceDone <- svc.UpdateResourceUnitPrice(ctx, old.ID, newPrice) }()
			var effectiveAt time.Time
			select {
			case effectiveAt = <-changeReady:
			case err := <-priceDone:
				t.Fatalf("price transaction ended before recording the change: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			end := effectiveAt.Add(15 * time.Minute)
			usage.ObservedUntil, usage.EndedAt = end, &end
			observed := make(chan error, 1)
			go func() { observed <- svc.ObserveServingUsage(ctx, &usage) }()
			waitForServingTimelineObserver(t, ctx, db, observed)
			close(release)
			must(t, <-priceDone)
			must(t, <-observed)
			must(t, svc.ObserveServingUsage(ctx, &usage))
			var stored model.ServingUsage
			must(t, db.First(&stored, "pod_uid = ?", usage.PodUID).Error)
			var change model.ServingPriceChange
			must(t, db.First(&change).Error)
			amount := calcJobCostMicroPoints(resources, map[string]int64{resourceCPU: old.UnitPrice}, change.EffectiveAt.Sub(start))
			amount.Add(amount, calcJobCostMicroPoints(resources, map[string]int64{resourceCPU: newPrice}, end.Sub(change.EffectiveAt)))
			want, _, err := roundSettlement(amount, 0, "")
			must(t, err)
			if stored.BilledPointsTotal != want || stored.LastSettledAt == nil || !stored.LastSettledAt.Equal(end) {
				t.Fatalf("final usage billed %d, settled at %v; want %d through %v", stored.BilledPointsTotal, stored.LastSettledAt, want, end)
			}
			var balance model.UserAccount
			must(t, db.First(&balance, "user_id = ? AND account_id = ?", usage.UserID, usage.AccountID).Error)
			if balance.PeriodFreeBalance != 100*BillingPointScale-want {
				t.Fatalf("remaining balance = %d, charged = %d", balance.PeriodFreeBalance, want)
			}
		})
	}
}

func waitForServingTimelineObserver(t *testing.T, ctx context.Context, db *gorm.DB, observed <-chan error) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-observed:
			t.Fatalf("observer finished while price change was uncommitted: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
			var waiting bool
			must(t, db.WithContext(ctx).Raw(`
				SELECT EXISTS (SELECT 1 FROM pg_locks
					WHERE locktype = 'advisory' AND mode = 'ShareLock' AND NOT granted
					AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
					AND classid = ? AND objid = ? AND objsubid = 1)
			`, billingTimelineLockKey>>32, billingTimelineLockKey&0xffffffff).Scan(&waiting).Error)
			if waiting {
				return
			}
		}
	}
}

func TestPostgresServingReclaimSerializesCreation(t *testing.T) {
	db := servingPostgres(t)
	must(t, db.AutoMigrate(&model.Dataset{}))
	mock := mockey.Mock(query.GetDB).Return(db).Build()
	defer mock.UnPatch()
	cfg := &config.Config{}
	cfg.Storage.Reclaim.StorageKey = "fixture"
	cfg.Storage.Prefix.Public = "shared"
	cfg.Storage.PVC.ReadWriteMany = "models"
	reclaim.Configure(cfg)
	defer reclaim.Configure(nil)
	spec := kthenatest.Request(t)
	spec.ModelSubPath = "shared/Models/test"
	root := kthenatest.Root(t, spec)
	modelRow := model.Dataset{Name: "test", Type: model.DataTypeModel, URL: spec.ModelSubPath}
	must(t, db.Create(&modelRow).Error)
	reserve := func(ctx context.Context) (reclaim.Reservation, error) {
		return reclaim.BeginModelServing(ctx, root, spec.ModelPVC, spec.ModelSubPath)
	}
	lease, err := reserve(t.Context())
	must(t, err)
	lease.BindSubmission(root)
	lease.CompleteSubmission(nil)
	must(t, db.First(&modelRow, modelRow.ID).Error)
	info := modelRow.ReclaimInfo.Data()
	if len(info.Uses) != 1 || !info.Uses[0].Confirmed || info.Uses[0].Kind != "ModelServing" {
		t.Fatalf("registration was not persisted: %+v", info.Uses)
	}
	tx := db.Begin()
	defer tx.Rollback()
	must(t, tx.Error)
	info.Uses = nil
	info.Operation = &model.DataReclaimOperation{Path: spec.ModelSubPath, State: model.DataReclaimDeleting, StorageKey: "fixture"}
	must(t, tx.Model(&modelRow).Update("reclaim_info", datatypes.NewJSONType(info)).Error)
	during, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if _, err := reserve(during); err == nil || during.Err() == nil {
		t.Fatalf("creation did not wait for reclaim row lock: %v", err)
	}
	must(t, tx.Commit().Error)
	if _, err := reserve(t.Context()); err == nil {
		t.Fatal("serving submission accepted a path being reclaimed")
	}
}

func TestPostgresServingBillingSummary(t *testing.T) {
	db := servingPostgres(t)
	svc := seedServingBilling(t, db)
	start := time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	for _, pod := range []model.ServingUsage{
		{PodUID: "paid", DeploymentID: "mixed", UserID: 1, AccountID: 2, LastSettledAt: &end, EndedAt: &end, BilledPointsTotal: 8_175_001},
		{PodUID: "blocked", DeploymentID: "mixed", UserID: 1, AccountID: 2, SettlementBlockedAt: &end},
		{PodUID: "foreign", DeploymentID: "mixed", UserID: 9, AccountID: 2, BilledPointsTotal: 100_000_000},
		{PodUID: "free", DeploymentID: "free", UserID: 1, AccountID: 2, LastSettledAt: &end},
	} {
		pod.StartedAt, pod.ObservedUntil = start, end
		pod.Resources = datatypes.NewJSONType(corev1.ResourceList{})
		must(t, db.Create(&pod).Error)
	}
	for _, history := range []bool{false, true} {
		summary, err := svc.ServingBilling(t.Context(), "mixed", 1, 2, history)
		must(t, err)
		if summary.BilledPoints != 8.175001 || summary.MeteredPods != 2 || summary.LastSettledAt == nil ||
			!summary.LastSettledAt.Equal(end) || !summary.Pending || !summary.SettlementBlocked || (len(summary.PodRuns) == 1) != history {
			t.Fatalf("history=%t returned %+v", history, summary)
		}
	}
	for _, name := range []string{"free", "no-checkpoint"} {
		summary, err := svc.ServingBilling(t.Context(), name, 1, 2, false)
		must(t, err)
		if summary.BilledPoints != 0 || summary.Pending || summary.SettlementBlocked ||
			(summary.LastSettledAt != nil) != (name == "free") {
			t.Fatalf("%s returned %+v", name, summary)
		}
	}
}

func TestPostgresTrainingAndServingSettlementCarryFractionAcrossPolicyChanges(t *testing.T) {
	db := servingPostgres(t)
	svc := seedServingBilling(t, db)
	ctx := t.Context()
	start := time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)
	resources := datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1m")})
	job := model.Job{JobName: "training", UserID: 1, AccountID: 2, Status: batch.Running,
		RunningTimestamp: start, Resources: resources}
	must(t, db.Create(&job).Error)
	usage := model.ServingUsage{PodUID: "incremental", UserID: 1, AccountID: 2, StartedAt: start, Resources: resources}
	must(t, db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyBillingJobFreeMinutes).Update("value", "5").Error)
	must(t, db.Model(&model.Resource{}).Where("resource_name = ?", "cpu").Update("unit_price", 20_000).Error)
	must(t, db.Create(&model.ServingPriceChange{ResourceName: "cpu", EffectiveAt: start.Add(35 * time.Minute),
		PreviousPrice: 10_000, UnitPrice: 20_000}).Error)
	must(t, db.Create(&[]model.ServingBillingChange{
		{EffectiveAt: start.Add(45 * time.Minute), PreviousEnabled: true, Enabled: false},
		{EffectiveAt: start.Add(50 * time.Minute), PreviousEnabled: false, Enabled: true},
	}).Error)
	for minute := 5; minute <= 60; minute += 5 {
		usage.ObservedUntil = start.Add(time.Duration(minute) * time.Minute)
		must(t, svc.ObserveServingUsage(ctx, &usage))
		for range 2 {
			_, err := svc.runRunningSettlementTickOnce(ctx, usage.ObservedUntil)
			must(t, err)
		}
	}
	delayed := usage
	delayed.PodUID, delayed.EndedAt = "one-window", &usage.ObservedUntil
	must(t, svc.ObserveServingUsage(ctx, &delayed))
	must(t, svc.ObserveServingUsage(ctx, &delayed))
	must(t, db.First(&job, job.ID).Error)
	must(t, db.First(&usage, "pod_uid = ?", usage.PodUID).Error)
	must(t, db.First(&delayed, "pod_uid = ?", delayed.PodUID).Error)
	// 30 minutes at 10 micro-points/h and 20 minutes at 20 micro-points/h.
	const want, fraction = 11, "2/3"
	for _, got := range []struct {
		kind      string
		billed    int64
		remainder string
		cursor    *time.Time
	}{
		{"training", job.BilledPointsTotal, job.BillingFraction, job.LastSettledAt},
		{"serving five-minute windows", usage.BilledPointsTotal, usage.BillingFraction, usage.LastSettledAt},
		{"serving delayed finalization", delayed.BilledPointsTotal, delayed.BillingFraction, delayed.LastSettledAt},
	} {
		if got.billed != want || got.remainder != fraction || got.cursor == nil || !got.cursor.Equal(start.Add(time.Hour)) {
			t.Errorf("%s settled %d + %q through %v", got.kind, got.billed, got.remainder, got.cursor)
		}
	}
	var account model.UserAccount
	must(t, db.First(&account, "user_id = ? AND account_id = ?", 1, 2).Error)
	if account.PeriodFreeBalance != 100*BillingPointScale-3*want {
		t.Fatalf("repeated settlement changed the balance: %d", account.PeriodFreeBalance)
	}
}

func TestPostgresTrainingBulkBalanceResetWaitsForSettlement(t *testing.T) {
	db := servingPostgres(t)
	svc := seedServingBilling(t, db)
	must(t, db.Create(&model.Account{Model: gorm.Model{ID: 2}, Name: "account", Nickname: "Account", Space: "account"}).Error)
	tx := db.WithContext(t.Context()).Begin()
	t.Cleanup(func() { _ = tx.Rollback().Error })
	must(t, tx.Error)
	must(t, lockBillingTimeline(tx, false))

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := svc.ResetAllPeriodFreeBalances(ctx); err == nil || ctx.Err() == nil {
		t.Fatalf("bulk balance reset did not wait for the active settlement: %v", err)
	}
	must(t, tx.Rollback().Error)
	result, err := svc.ResetAllPeriodFreeBalances(t.Context())
	must(t, err)
	if result.AccountsAffected != 1 || result.UserAccountsAffected != 1 {
		t.Fatalf("reset did not resume after settlement: %+v", result)
	}
}
