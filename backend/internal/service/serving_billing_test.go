package service

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func servingBillingFixture(t *testing.T) (*BillingService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{IgnoreRelationshipsWhenMigrating: true, DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return seedServingBilling(t, db), db
}

func seedServingBilling(t *testing.T, db *gorm.DB) *BillingService {
	t.Helper()
	if err := db.AutoMigrate(&model.ServingUsage{}, &model.ServingBillingChange{}, &model.ServingPriceChange{}, &model.User{}, &model.Account{}, &model.UserAccount{}, &model.SystemConfig{}, &model.Resource{}); err != nil {
		t.Fatal(err)
	}
	// User and Job declare the same legacy index name. This fixture exercises billing, not user status lookups.
	must(t, db.Migrator().DropIndex(&model.User{}, "status"))
	must(t, db.AutoMigrate(&model.Job{}))
	for _, row := range []any{
		&model.User{Model: gorm.Model{ID: 1}, ExtraBalance: 10 * BillingPointScale},
		&model.UserAccount{UserID: 1, AccountID: 2, PeriodFreeBalance: 100 * BillingPointScale},
		&model.SystemConfig{Key: model.ConfigKeyEnableBillingFeature, Value: "true"},
		&model.SystemConfig{Key: model.ConfigKeyEnableBillingActive, Value: "true"},
		&model.SystemConfig{Key: model.ConfigKeyBillingJobFreeMinutes, Value: "0"},
		&model.Resource{ResourceName: "cpu", UnitPrice: 60 * BillingPointScale},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return NewBillingService(query.Use(db))
}

func TestServingBillingReplayAndFinalSettlement(t *testing.T) {
	svc, db := servingBillingFixture(t)
	start := time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)
	observed := &model.ServingUsage{PodUID: "pod-1", DeploymentID: "deployment", Namespace: "jobs", ServiceName: "qwen", UserID: 1, AccountID: 2,
		Resources: datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")}), StartedAt: start, ObservedUntil: start.Add(30 * time.Minute)}
	if err := svc.ObserveServingUsage(t.Context(), observed); err != nil {
		t.Fatal(err)
	}
	settle := func() {
		t.Helper()
		if err := db.Transaction(func(tx *gorm.DB) error {
			_, err := settleRunningJobsAtTx(t.Context(), tx, 0, observed.ObservedUntil)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	settle()
	settle()
	end := start.Add(45 * time.Minute)
	observed.ObservedUntil = end
	observed.EndedAt = &end
	if err := svc.ObserveServingUsage(t.Context(), observed); err != nil {
		t.Fatal(err)
	}
	if err := svc.ObserveServingUsage(t.Context(), observed); err != nil {
		t.Fatal(err)
	}
	var usage model.ServingUsage
	if err := db.First(&usage, "pod_uid = ?", observed.PodUID).Error; err != nil {
		t.Fatal(err)
	}
	if usage.BilledPointsTotal != 90*BillingPointScale {
		t.Fatalf("cost = %d", usage.BilledPointsTotal)
	}
	var account model.UserAccount
	if err := db.First(&account).Error; err != nil {
		t.Fatal(err)
	}
	if account.PeriodFreeBalance != 10*BillingPointScale {
		t.Fatalf("balance = %d", account.PeriodFreeBalance)
	}
	summary, err := svc.ServingBilling(t.Context(), "deployment", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if summary.BilledPoints != 90 || summary.MeteredPods != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	foreign, err := svc.ServingBilling(t.Context(), "deployment", 1, 3)
	if err != nil || foreign.BilledPoints != 0 {
		t.Fatalf("foreign billing %+v %v", foreign, err)
	}
}

func TestServingBilledPointsExistenceAndScope(t *testing.T) {
	svc, db := servingBillingFixture(t)
	start := time.Unix(100, 0)
	for _, row := range []model.ServingUsage{
		{PodUID: "a", DeploymentID: "paid", UserID: 1, AccountID: 2, LastSettledAt: &start, BilledPointsTotal: 8_050_000},
		{PodUID: "b", DeploymentID: "paid", UserID: 1, AccountID: 2, LastSettledAt: &start, BilledPointsTotal: 125_000},
		{PodUID: "foreign", DeploymentID: "paid", UserID: 1, AccountID: 3, LastSettledAt: &start, BilledPointsTotal: 100_000_000},
		{PodUID: "blocked", DeploymentID: "blocked", UserID: 1, AccountID: 2, SettlementBlockedAt: &start},
		{PodUID: "free", DeploymentID: "free", UserID: 1, AccountID: 2, LastSettledAt: &start},
	} {
		row.Resources = datatypes.NewJSONType(corev1.ResourceList{})
		must(t, db.Create(&row).Error)
	}
	for _, tc := range []struct {
		deployment string
		user       uint
		want       float64
		available  bool
	}{
		{deployment: "paid", user: 1, want: 8.18, available: true},
		{deployment: "paid", user: 9},
		{deployment: "free", user: 1, available: true},
		{deployment: "blocked", user: 1},
		{deployment: "missing", user: 1},
	} {
		t.Run(fmt.Sprintf("%s/user%d", tc.deployment, tc.user), func(t *testing.T) {
			points, err := svc.ServingBilledPoints(t.Context(), tc.deployment, tc.user, 2)
			must(t, err)
			if (points != nil) != tc.available || (points != nil && *points != tc.want) {
				t.Fatalf("billed points = %v, want %g (available: %t)", points, tc.want, tc.available)
			}
		})
	}
}

func TestServingCompletedPodUsageScope(t *testing.T) {
	svc, db := servingBillingFixture(t)
	start := time.Unix(100, 0)
	end := start.Add(45 * time.Minute)
	pod := model.ServingUsage{
		PodUID: "completed-pod", DeploymentID: "completed-deployment", Namespace: "test-namespace",
		ServiceName: "qwen", UserID: 1, AccountID: 2, StartedAt: start, ObservedUntil: end, EndedAt: &end,
		Resources: datatypes.NewJSONType(corev1.ResourceList{}),
	}
	must(t, db.Create(&pod).Error)
	summary, err := svc.ServingBilling(t.Context(), pod.DeploymentID, pod.UserID, pod.AccountID)
	must(t, err)
	if len(summary.PodRuns) != 1 || summary.PodSeconds != 45*60 {
		t.Fatalf("unexpected Pod usage summary: %+v", summary)
	}
	history := summary.PodRuns[0]
	if history.UID != pod.PodUID || !history.StartedAt.Equal(start) || !history.EndedAt.Equal(end) {
		t.Fatalf("invalid Pod run: %+v", history)
	}
	run, err := svc.ServingPodUsage(t.Context(), pod.DeploymentID, pod.UserID, pod.AccountID, pod.Namespace, pod.PodUID)
	must(t, err)
	if run == nil || !run.StartedAt.Equal(start) || !run.EndedAt.Equal(end) {
		t.Fatalf("unexpected historical usage: %+v", run)
	}
	for _, scope := range []struct {
		id, namespace string
		user, account uint
	}{
		{id: "replacement", namespace: pod.Namespace, user: pod.UserID, account: pod.AccountID},
		{id: pod.DeploymentID, namespace: "other-namespace", user: pod.UserID, account: pod.AccountID},
		{id: pod.DeploymentID, namespace: pod.Namespace, user: 7, account: pod.AccountID},
		{id: pod.DeploymentID, namespace: pod.Namespace, user: pod.UserID, account: 7},
	} {
		run, err := svc.ServingPodUsage(t.Context(), scope.id, scope.user, scope.account, scope.namespace, pod.PodUID)
		must(t, err)
		if run != nil {
			t.Fatalf("historical Pod escaped deployment scope %+v: %+v", scope, run)
		}
	}
}

func TestServingBillingDisabledPeriodDoesNotBecomeDebt(t *testing.T) {
	svc, db := servingBillingFixture(t)
	start := time.Now().UTC().Truncate(time.Second)
	usage := &model.ServingUsage{PodUID: "new-pod", DeploymentID: "deployment", UserID: 1, AccountID: 2,
		Resources: datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}), StartedAt: start, ObservedUntil: start.Add(time.Hour)}
	if err := db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyEnableBillingActive).Update("value", "false").Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.ObserveServingUsage(t.Context(), usage); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyEnableBillingActive).Update("value", "true").Error; err != nil {
		t.Fatal(err)
	}
	end := start.Add(2 * time.Hour)
	usage.ObservedUntil = end
	usage.EndedAt = &end
	if err := svc.ObserveServingUsage(t.Context(), usage); err != nil {
		t.Fatal(err)
	}
	var saved model.ServingUsage
	if err := db.First(&saved, "pod_uid = ?", usage.PodUID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.BilledPointsTotal != 60*BillingPointScale {
		t.Fatalf("disabled hour was charged: %d", saved.BilledPointsTotal)
	}
}

func TestServingBillingActivationEpochAfterCollectorDowntime(t *testing.T) {
	svc, db := servingBillingFixture(t)
	start := time.Now().UTC().Truncate(time.Second)
	activated := start.Add(time.Hour)
	if err := db.Create(&model.SystemConfig{Key: model.ConfigKeyServingBillingEpoch, Value: activated.Format(time.RFC3339Nano)}).Error; err != nil {
		t.Fatal(err)
	}
	end := start.Add(2 * time.Hour)
	usage := &model.ServingUsage{PodUID: "epoch-pod", DeploymentID: "deployment", UserID: 1, AccountID: 2,
		Resources: datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}), StartedAt: start, ObservedUntil: end, EndedAt: &end}
	if err := svc.ObserveServingUsage(t.Context(), usage); err != nil {
		t.Fatal(err)
	}
	var saved model.ServingUsage
	if err := db.First(&saved, "pod_uid = ?", usage.PodUID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.BilledPointsTotal != 60*BillingPointScale {
		t.Fatalf("pre-activation interval charged: %d", saved.BilledPointsTotal)
	}
}

func TestServingBillingRetainsUnpaidIntervalForMissingPrincipal(t *testing.T) {
	checkServingBillingMissingPrincipal(t, servingBillingFixture)
}

func checkServingBillingMissingPrincipal(t *testing.T, fixture func(*testing.T) (*BillingService, *gorm.DB)) {
	t.Helper()
	for name, principal := range map[string]func(*gorm.DB) *gorm.DB{
		"deleted owner": func(db *gorm.DB) *gorm.DB {
			return db.Model(&model.User{}).Where("id = ?", 1)
		},
		"removed member": func(db *gorm.DB) *gorm.DB {
			return db.Model(&model.UserAccount{}).Where("user_id = ? AND account_id = ?", 1, 2)
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, db := fixture(t)
			start := time.Now().UTC().Truncate(time.Second)
			end := start.Add(time.Hour)
			usage := &model.ServingUsage{PodUID: "unpaid-pod", DeploymentID: "deployment", UserID: 1, AccountID: 2,
				Resources: datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}),
				StartedAt: start, ObservedUntil: end, EndedAt: &end}
			must(t, principal(db).Update("deleted_at", start).Error)
			must(t, svc.ObserveServingUsage(t.Context(), usage))
			var saved model.ServingUsage
			must(t, db.First(&saved, "pod_uid = ?", usage.PodUID).Error)
			if saved.EndedAt == nil || !saved.EndedAt.Equal(end) || saved.LastSettledAt != nil ||
				saved.BilledPointsTotal != 0 || saved.SettlementBlockedAt == nil {
				t.Fatalf("unpaid final interval was lost: %+v", saved)
			}
			must(t, svc.ObserveServingUsage(t.Context(), usage))
			pending, err := unsettledServingUsages(db, usage.AccountID)
			must(t, err)
			if len(pending) != 0 {
				t.Fatal("settlement attempted again while the principal was still unavailable")
			}
			history, err := svc.ServingBilling(t.Context(), usage.DeploymentID, usage.UserID, usage.AccountID)
			must(t, err)
			if !history.SettlementBlocked || history.PodSeconds != 3600 || len(history.PodRuns) != 1 {
				t.Fatalf("usage or outstanding status missing from history: %+v", history)
			}
			must(t, principal(db.Unscoped()).Update("deleted_at", nil).Error)
			for range 2 {
				must(t, db.Transaction(func(tx *gorm.DB) error {
					_, err := settleRunningJobsAtTx(t.Context(), tx, 0, end)
					return err
				}))
			}
			saved = model.ServingUsage{}
			must(t, db.First(&saved, "pod_uid = ?", usage.PodUID).Error)
			if saved.BilledPointsTotal != 60*BillingPointScale || saved.SettlementBlockedAt != nil {
				t.Fatalf("recovered charge or checkpoint = %+v", saved)
			}
			var membership model.UserAccount
			must(t, db.First(&membership, "user_id = ? AND account_id = ?", usage.UserID, usage.AccountID).Error)
			if membership.PeriodFreeBalance != 40*BillingPointScale {
				t.Fatalf("balance after recovery = %d", membership.PeriodFreeBalance)
			}
		})
	}
}

func TestServingPriceChangeDuringObservationGap(t *testing.T) {
	svc, db := servingBillingFixture(t)
	memory := model.Resource{ResourceName: "memory", UnitPrice: BillingPointScale / 5}
	must(t, db.Create(&memory).Error)
	start := time.Now().UTC().Add(-2 * time.Hour)
	usage := &model.ServingUsage{
		PodUID: "price-pod", UserID: 1, AccountID: 2,
		Resources: datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("512Mi")}),
		StartedAt: start, ObservedUntil: start.Add(time.Hour),
	}
	must(t, svc.ObserveServingUsage(t.Context(), usage))
	must(t, svc.UpdateResourceUnitPrice(t.Context(), memory.ID, 3*BillingPointScale/5))
	var change model.ServingPriceChange
	must(t, db.First(&change).Error)
	end := change.EffectiveAt.Add(time.Hour)
	usage.ObservedUntil, usage.EndedAt = end, &end
	for range 2 {
		must(t, svc.ObserveServingUsage(t.Context(), usage))
	}
	var saved model.ServingUsage
	must(t, db.First(&saved, "pod_uid = ?", usage.PodUID).Error)
	// 512 MiB costs 0.10 points/h at the old price and 0.30 points/h at the new price.
	unsampled := change.EffectiveAt.Sub(start.Add(time.Hour))
	want := int64(400_000) + unsampled.Nanoseconds()*100_000/int64(time.Hour)
	if saved.BilledPointsTotal != want {
		t.Fatalf("charge across price change and replay = %d, want %d", saved.BilledPointsTotal, want)
	}
}

func TestServingUsagePersistsWhenSettlementFails(t *testing.T) {
	svc, db := servingBillingFixture(t)
	start := time.Now().UTC().Add(-time.Hour)
	end := start.Add(time.Hour)
	usage := &model.ServingUsage{
		PodUID: "settlement-retry", DeploymentID: "deployment", UserID: 1, AccountID: 2,
		Resources: datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}),
		StartedAt: start, ObservedUntil: end, EndedAt: &end,
	}
	must(t, db.Migrator().DropTable(&model.ServingPriceChange{}))
	var pending *ServingSettlementError
	if err := svc.ObserveServingUsage(t.Context(), usage); !errors.As(err, &pending) {
		t.Fatalf("expected only settlement to fail, got %v", err)
	}
	var recorded model.ServingUsage
	must(t, db.First(&recorded, "pod_uid = ?", usage.PodUID).Error)
	if recorded.EndedAt == nil || !recorded.EndedAt.Equal(end) || recorded.LastSettledAt != nil {
		t.Fatalf("recorded interval = %+v", recorded)
	}
	must(t, db.AutoMigrate(&model.ServingPriceChange{}))
	for range 2 {
		must(t, svc.ObserveServingUsage(t.Context(), usage))
	}
	must(t, db.First(&recorded, "pod_uid = ?", usage.PodUID).Error)
	if recorded.BilledPointsTotal != 60*BillingPointScale || recorded.LastSettledAt == nil || !recorded.LastSettledAt.Equal(end) {
		t.Fatalf("retried settlement = %+v", recorded)
	}
}
