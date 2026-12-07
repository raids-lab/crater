package service

import (
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	apiresource "k8s.io/apimachinery/pkg/api/resource"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

const boolFalseString = "false"

func TestComputeSettlementDeductions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		periodFreeBalance int64
		extraBalance      int64
		jobCost           int64
		wantFreeDeduct    int64
		wantExtraDeduct   int64
		wantFreeDebt      int64
	}{
		{
			name:              "uses free balance first when sufficient",
			periodFreeBalance: 12,
			extraBalance:      8,
			jobCost:           7,
			wantFreeDeduct:    7,
			wantExtraDeduct:   0,
			wantFreeDebt:      0,
		},
		{
			name:              "consumes extra balance before creating debt",
			periodFreeBalance: 10,
			extraBalance:      5,
			jobCost:           20,
			wantFreeDeduct:    10,
			wantExtraDeduct:   5,
			wantFreeDebt:      5,
		},
		{
			name:              "skips negative free balance and spends extra",
			periodFreeBalance: -3,
			extraBalance:      6,
			jobCost:           4,
			wantFreeDeduct:    0,
			wantExtraDeduct:   4,
			wantFreeDebt:      0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			freeDeduct, extraDeduct, freeDebt := computeSettlementDeductions(
				tc.periodFreeBalance,
				tc.extraBalance,
				tc.jobCost,
			)

			if freeDeduct != tc.wantFreeDeduct {
				t.Fatalf("freeDeduct = %d, want %d", freeDeduct, tc.wantFreeDeduct)
			}
			if extraDeduct != tc.wantExtraDeduct {
				t.Fatalf("extraDeduct = %d, want %d", extraDeduct, tc.wantExtraDeduct)
			}
			if freeDebt != tc.wantFreeDebt {
				t.Fatalf("freeDebt = %d, want %d", freeDebt, tc.wantFreeDebt)
			}
		})
	}
}

func TestResolveUserIssueAmount(t *testing.T) {
	t.Parallel()

	override := int64(25)
	tests := []struct {
		name                  string
		baseAmount            int64
		userAccount           *model.UserAccount
		amountOverrideEnabled bool
		want                  int64
	}{
		{
			name:                  "uses override when switch is enabled",
			baseAmount:            10,
			userAccount:           &model.UserAccount{BillingIssueAmountOverride: &override},
			amountOverrideEnabled: true,
			want:                  25,
		},
		{
			name:                  "ignores override when switch is disabled",
			baseAmount:            10,
			userAccount:           &model.UserAccount{BillingIssueAmountOverride: &override},
			amountOverrideEnabled: false,
			want:                  10,
		},
		{
			name:                  "clamps negative result to zero",
			baseAmount:            -3,
			userAccount:           nil,
			amountOverrideEnabled: false,
			want:                  0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := resolveUserIssueAmount(tc.baseAmount, tc.userAccount, tc.amountOverrideEnabled)
			if got != tc.want {
				t.Fatalf("resolveUserIssueAmount() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestShouldIssueDueAccounts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		featureEnabled bool
		active         bool
		want           bool
	}{
		{
			name:           "requires feature enabled and active",
			featureEnabled: true,
			active:         true,
			want:           true,
		},
		{
			name:           "skips when feature disabled",
			featureEnabled: false,
			active:         true,
			want:           false,
		},
		{
			name:           "skips when inactive",
			featureEnabled: true,
			active:         false,
			want:           false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := shouldIssueDueAccounts(tc.featureEnabled, tc.active)
			if got != tc.want {
				t.Fatalf("shouldIssueDueAccounts() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPeriodicIssueRequiresPositivePeriod(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		periodMinutes int
		want          bool
	}{
		{
			name:          "positive period enables periodic issuance",
			periodMinutes: 60,
			want:          true,
		},
		{
			name:          "zero period disables periodic issuance",
			periodMinutes: 0,
			want:          false,
		},
		{
			name:          "negative period disables periodic issuance",
			periodMinutes: -1,
			want:          false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := isPeriodicIssueEnabled(tc.periodMinutes); got != tc.want {
				t.Fatalf("isPeriodicIssueEnabled() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestImmediateIssueOverwritesBalancesWhenAccountAmountIsZero(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:billing_zero_account_amount?mode=memory&cache=shared"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Account{}, &model.UserAccount{}, &model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}

	zeroAmount := int64(0)
	zeroPeriod := 0
	account := model.Account{
		Model:                     gorm.Model{ID: 2},
		Name:                      "zero-base",
		Nickname:                  "Zero Base",
		Space:                     "zero-base",
		BillingIssueAmount:        &zeroAmount,
		BillingIssuePeriodMinutes: &zeroPeriod,
	}
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	memberAmount := int64(12) * BillingPointScale
	overriddenUserAccount := model.UserAccount{
		UserID:                     7,
		AccountID:                  account.ID,
		Role:                       model.RoleUser,
		AccessMode:                 model.AccessModeRO,
		BillingIssueAmountOverride: &memberAmount,
		PeriodFreeBalance:          1,
	}
	baseUserAccount := model.UserAccount{
		UserID:            8,
		AccountID:         account.ID,
		Role:              model.RoleUser,
		AccessMode:        model.AccessModeRO,
		PeriodFreeBalance: 5 * BillingPointScale,
	}
	if err := db.Create(&[]model.UserAccount{overriddenUserAccount, baseUserAccount}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SystemConfig{
		Key:   model.ConfigKeyBillingAccountIssueAmountOverrideEnabled,
		Value: "true",
	}).Error; err != nil {
		t.Fatal(err)
	}

	billingService := NewBillingService(query.Use(db))
	err = db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		_, _, issueErr := billingService.issueConfiguredAccountsNowTx(t.Context(), tx, time.Now(), false)
		return issueErr
	})
	if err != nil {
		t.Fatal(err)
	}

	var updatedOverride model.UserAccount
	if err := db.Where("user_id = ? AND account_id = ?", overriddenUserAccount.UserID, account.ID).
		First(&updatedOverride).Error; err != nil {
		t.Fatal(err)
	}
	if updatedOverride.PeriodFreeBalance != memberAmount {
		t.Fatalf("overridden period free balance = %d, want %d", updatedOverride.PeriodFreeBalance, memberAmount)
	}

	var updatedBase model.UserAccount
	if err := db.Where("user_id = ? AND account_id = ?", baseUserAccount.UserID, account.ID).
		First(&updatedBase).Error; err != nil {
		t.Fatal(err)
	}
	if updatedBase.PeriodFreeBalance != 0 {
		t.Fatalf("base period free balance = %d, want 0", updatedBase.PeriodFreeBalance)
	}
}

func TestShouldBlockJobCreateForBalance(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		periodFreeBalance int64
		extraBalance      int64
		want              bool
	}{
		{
			name:              "blocks when both balances are zero",
			periodFreeBalance: 0,
			extraBalance:      0,
			want:              true,
		},
		{
			name:              "blocks when free balance is negative and extra balance is zero",
			periodFreeBalance: -1,
			extraBalance:      0,
			want:              true,
		},
		{
			name:              "allows when free balance is positive",
			periodFreeBalance: 1,
			extraBalance:      0,
			want:              false,
		},
		{
			name:              "allows when extra balance is positive",
			periodFreeBalance: 0,
			extraBalance:      1,
			want:              false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := shouldBlockJobCreateForBalance(tc.periodFreeBalance, tc.extraBalance)
			if got != tc.want {
				t.Fatalf("shouldBlockJobCreateForBalance() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCalcSettlementChargeResourceUnits(t *testing.T) {
	t.Parallel()

	const unitPrice = BillingPointScale / 5 // 0.2 points per billing unit per hour.
	tests := []struct {
		name     string
		resource v1.ResourceName
		quantity string
		duration time.Duration
		price    int64
		wantCost int64
	}{
		{"memory Gi", v1.ResourceMemory, "1Gi", time.Hour, unitPrice, unitPrice},
		{"memory Mi", v1.ResourceMemory, "1024Mi", time.Hour, unitPrice, unitPrice},
		{"memory Ki", v1.ResourceMemory, "1048576Ki", time.Hour, unitPrice, unitPrice},
		{"memory bytes", v1.ResourceMemory, "1073741824", time.Hour, unitPrice, unitPrice},
		{"memory Ti", v1.ResourceMemory, "1Ti", time.Hour, unitPrice, 1024 * unitPrice},
		{"memory below GiB", v1.ResourceMemory, "512Mi", time.Hour, unitPrice, unitPrice / 2},
		{"memory fractional Gi", v1.ResourceMemory, "1.5Gi", time.Hour, unitPrice, 3 * unitPrice / 2},
		{"memory half hour", v1.ResourceMemory, "1Gi", 30 * time.Minute, unitPrice, unitPrice / 2},
		{"memory micro point floor", v1.ResourceMemory, "1Mi", time.Hour, unitPrice, 195},
		{"memory free", v1.ResourceMemory, "1Gi", time.Hour, 0, 0},
		{"CPU millicores", v1.ResourceCPU, "500m", time.Hour, unitPrice, unitPrice / 2},
		{"GPU count", "nvidia.com/gpu", "2", time.Hour, unitPrice, 2 * unitPrice},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			job := &model.Job{
				Resources: datatypes.NewJSONType(v1.ResourceList{
					tc.resource: apiresource.MustParse(tc.quantity),
				}),
				BilledPointsTotal: BillingPointScale,
			}
			newTotalMicro, jobCost := calcSettlementCharge(
				job, map[string]int64{string(tc.resource): tc.price}, tc.duration,
			)
			if jobCost != tc.wantCost {
				t.Fatalf("jobCost = %d, want %d", jobCost, tc.wantCost)
			}
			if wantTotal := BillingPointScale + tc.wantCost; newTotalMicro != wantTotal {
				t.Fatalf("newTotalMicro = %d, want %d", newTotalMicro, wantTotal)
			}
		})
	}
}

func TestCalcSettlementChargeAccumulatesOnTotal(t *testing.T) {
	t.Parallel()

	resources := v1.ResourceList{
		v1.ResourceCPU:    apiresource.MustParse("2"),
		v1.ResourceMemory: apiresource.MustParse("512Mi"),
		"nvidia.com/gpu":  apiresource.MustParse("2"),
	}
	priceMap := map[string]int64{
		string(v1.ResourceCPU):    3 * BillingPointScale,
		string(v1.ResourceMemory): BillingPointScale / 5,
		"nvidia.com/gpu":          5 * BillingPointScale,
	}

	job := &model.Job{
		Resources:         datatypes.NewJSONType(resources),
		BilledPointsTotal: BillingPointScale,
	}
	newTotalMicro, jobCost := calcSettlementCharge(job, priceMap, 30*time.Minute)
	const wantCost = 8_050_000 // (2*3 + 0.5*0.2 + 2*5) * 0.5 hours.
	if jobCost != wantCost {
		t.Fatalf("jobCost = %d, want %d", jobCost, wantCost)
	}
	if wantTotal := BillingPointScale + wantCost; newTotalMicro != wantTotal {
		t.Fatalf("newTotalMicro = %d, want %d", newTotalMicro, wantTotal)
	}
}

func TestDeductSettlementCostSkipsNonPositiveCost(t *testing.T) {
	t.Parallel()

	freeDeduct, extraDeduct, freeDebt, err := deductSettlementCost(nil, nil, 0)
	if err != nil {
		t.Fatalf("deductSettlementCost() err = %v, want nil", err)
	}
	if freeDeduct != 0 || extraDeduct != 0 || freeDebt != 0 {
		t.Fatalf("deductions = (%d, %d, %d), want (0, 0, 0)", freeDeduct, extraDeduct, freeDebt)
	}
}

func TestNormalizeBillingStatusTargets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   billingStatusTargets
		want    billingStatusTargets
		suspend bool
	}{
		{
			name: "disabling feature forces active and running settlement off",
			input: billingStatusTargets{
				targetFeatureEnabled:           false,
				targetActive:                   true,
				targetRunningSettlementEnabled: true,
			},
			want: billingStatusTargets{
				targetFeatureEnabled:           false,
				targetActive:                   false,
				targetRunningSettlementEnabled: false,
			},
			suspend: true,
		},
		{
			name: "disabling active forces running settlement off",
			input: billingStatusTargets{
				targetFeatureEnabled:           true,
				targetActive:                   false,
				targetRunningSettlementEnabled: true,
			},
			want: billingStatusTargets{
				targetFeatureEnabled:           true,
				targetActive:                   false,
				targetRunningSettlementEnabled: false,
			},
			suspend: true,
		},
		{
			name: "disabled base loop cron forces running settlement off only",
			input: billingStatusTargets{
				targetFeatureEnabled:           true,
				targetActive:                   true,
				targetRunningSettlementEnabled: true,
				currentBaseLoopCronEnabled:     false,
			},
			want: billingStatusTargets{
				targetFeatureEnabled:           true,
				targetActive:                   true,
				targetRunningSettlementEnabled: false,
				currentBaseLoopCronEnabled:     false,
			},
			suspend: false,
		},
		{
			name: "feature and active on keep base loop eligible",
			input: billingStatusTargets{
				targetFeatureEnabled:           true,
				targetActive:                   true,
				targetRunningSettlementEnabled: true,
				currentBaseLoopCronEnabled:     true,
			},
			want: billingStatusTargets{
				targetFeatureEnabled:           true,
				targetActive:                   true,
				targetRunningSettlementEnabled: true,
				currentBaseLoopCronEnabled:     true,
			},
			suspend: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := normalizeBillingStatusTargets(tc.input)
			if got != tc.want {
				t.Fatalf("normalizeBillingStatusTargets() = %#v, want %#v", got, tc.want)
			}
			if shouldSuspendBillingBaseLoopCron(got) != tc.suspend {
				t.Fatalf(
					"shouldSuspendBillingBaseLoopCron() = %v, want %v",
					shouldSuspendBillingBaseLoopCron(got),
					tc.suspend,
				)
			}
		})
	}
}

func TestBuildBillingStatusConfigUpdates(t *testing.T) {
	t.Parallel()

	req := BillingUpdate{FeatureEnabled: boolPtr(false)}
	targets := billingStatusTargets{
		currentActive:                   true,
		targetActive:                    false,
		currentRunningSettlementEnabled: true,
		targetRunningSettlementEnabled:  false,
		currentFeatureEnabled:           true,
		targetFeatureEnabled:            false,
	}

	updates := buildBillingStatusConfigUpdates(req, targets)

	if updates[model.ConfigKeyEnableBillingFeature] != boolFalseString {
		t.Fatalf("featureEnabled update = %q, want false", updates[model.ConfigKeyEnableBillingFeature])
	}
	if updates[model.ConfigKeyEnableBillingActive] != boolFalseString {
		t.Fatalf("active update = %q, want false", updates[model.ConfigKeyEnableBillingActive])
	}
	if updates[model.ConfigKeyEnableRunningSettlement] != boolFalseString {
		t.Fatalf(
			"runningSettlement update = %q, want false",
			updates[model.ConfigKeyEnableRunningSettlement],
		)
	}
}

func TestBuildBillingStatusConfigUpdatesWritesNormalizedFalseWhenRequestAskedTrue(t *testing.T) {
	t.Parallel()

	req := BillingUpdate{
		Active:                   boolPtr(true),
		RunningSettlementEnabled: boolPtr(true),
	}
	targets := billingStatusTargets{
		currentActive:                   false,
		targetActive:                    true,
		currentRunningSettlementEnabled: false,
		targetRunningSettlementEnabled:  true,
		currentFeatureEnabled:           true,
		targetFeatureEnabled:            true,
	}

	updates := buildBillingStatusConfigUpdates(req, targets)

	if updates[model.ConfigKeyEnableBillingActive] != "true" {
		t.Fatalf("active update = %q, want true", updates[model.ConfigKeyEnableBillingActive])
	}
	if updates[model.ConfigKeyEnableRunningSettlement] != "true" {
		t.Fatalf(
			"runningSettlement update = %q, want true",
			updates[model.ConfigKeyEnableRunningSettlement],
		)
	}
}

func boolPtr(v bool) *bool {
	return &v
}
