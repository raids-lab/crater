package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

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
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{IgnoreRelationshipsWhenMigrating: true, DisableForeignKeyConstraintWhenMigrating: true})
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
	resources := datatypes.NewJSONType(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")})
	job := model.Job{JobName: "training", UserID: 1, AccountID: 2, Status: batch.Running, RunningTimestamp: start, Resources: resources}
	must(t, db.Create(&job).Error)
	usage := model.ServingUsage{PodUID: "pod", DeploymentID: "serving", UserID: 1, AccountID: 2, StartedAt: start, ObservedUntil: half, Resources: resources}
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
	var account model.UserAccount
	must(t, db.First(&account).Error)
	if account.PeriodFreeBalance != 10*BillingPointScale {
		t.Fatalf("balance = %d after half an hour of training and one hour of serving", account.PeriodFreeBalance)
	}
}
