// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cronjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/robfig/cron/v3"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/testpostgres"
	"github.com/raids-lab/crater/pkg/patrol"
)

type patrolStatisticsFunc func(context.Context) (any, error)

func (f patrolStatisticsFunc) RunDailyAggregation(ctx context.Context) (any, error) { return f(ctx) }

func patrolTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	return testpostgres.Open(t, &model.CronJobConfig{}, &model.CronJobRecord{})
}

func patrolPeerDB(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	var schema string
	if err := db.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	return patrolSchemaDB(t, schema)
}

func patrolSchemaDB(t *testing.T, schema string) *gorm.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("CRATER_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	config.RuntimeParams["search_path"] = schema
	pool := stdlib.OpenDB(*config)
	pool.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = pool.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func createPatrol(t *testing.T, db *gorm.DB, name string) *model.CronJobConfig {
	t.Helper()
	config := &model.CronJobConfig{Name: name, Type: model.CronJobTypePatrolFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusIdle}
	if err := db.Create(config).Error; err != nil {
		t.Fatal(err)
	}
	return config
}

func bindPatrolDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	if query.Q.Available() {
		previous := query.Q.DB()
		t.Cleanup(func() { query.SetDefault(previous) })
	}
	query.SetDefault(db)
}

func waitPatrol(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("PostgreSQL patrol operation did not finish")
	}
}

// The same callback stays alive after the scheduler's wait expires. A newly
// started scheduler must neither reset Running nor enter that callback again.
//
//nolint:gocyclo // Follows one callback through timeout, takeover, suspension, and retry.
func TestPatrolLockAcrossManagersAndStopTimeout(t *testing.T) {
	for _, suspend := range []bool{false, true} {
		t.Run(fmt.Sprint(suspend), func(t *testing.T) {
			db := patrolTestDB(t)
			peer := patrolPeerDB(t, db)
			bindPatrolDB(t, db)
			config := createPatrol(t, db, patrol.TRIGGER_RESOURCE_USAGE_DAILY)
			entered, canceled, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
			var calls, active atomic.Int32
			var overlap atomic.Bool
			stats := patrolStatisticsFunc(func(ctx context.Context) (any, error) {
				if active.Add(1) > 1 {
					overlap.Store(true)
				}
				defer active.Add(-1)
				if calls.Add(1) == 1 {
					close(entered)
					<-ctx.Done()
					close(canceled)
					<-release
					return nil, ctx.Err()
				}
				return nil, nil
			})
			first := NewCronJobManager(nil, nil, nil, nil, nil, stats)
			second := NewCronJobManager(nil, nil, nil, nil, nil, stats)
			first.SyncCronJob()
			_, firstTick, err := first.buildEntry(config.Name, config.Spec, config.Type, nil)
			if err != nil {
				t.Fatal(err)
			}
			var once sync.Once
			first.cron.Schedule(cron.Every(time.Second), cron.FuncJob(func() { once.Do(func() { defer close(finished); firstTick.Run() }) }))
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			defer func() { unblock(); first.StopCron(); second.StopCron() }()
			waitPatrol(t, entered)
			first.stopCron(20 * time.Millisecond)
			waitPatrol(t, canceled)
			select {
			case <-finished:
				t.Fatal("callback did not outlive shutdown wait")
			default:
			}
			second.SyncCronJob()
			var stored model.CronJobConfig
			if err := db.First(&stored, config.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != model.CronJobConfigStatusRunning {
				t.Fatalf("new scheduler reset active status: %s", stored.Status)
			}
			if err := runPatrol(t.Context(), peer, config.Name, stats.RunDailyAggregation); !errors.Is(err, errExecutionRunning) {
				t.Fatalf("concurrent patrol returned %v", err)
			}
			_, secondTick, err := second.buildEntry(config.Name, config.Spec, config.Type, nil)
			if err != nil {
				t.Fatal(err)
			}
			secondTick.Run()
			if calls.Load() != 1 || overlap.Load() {
				t.Fatal("second manager entered the active patrol")
			}
			var count int64
			if err := db.Model(&model.CronJobRecord{}).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatal("skipped tick created an execution record")
			}
			if suspend {
				if err := db.Model(config).Update("status", model.CronJobConfigStatusSuspended).Error; err != nil {
					t.Fatal(err)
				}
			}
			unblock()
			waitPatrol(t, finished)
			var record model.CronJobRecord
			if err := db.First(&record).Error; err != nil {
				t.Fatal(err)
			}
			if record.Status != model.CronJobRecordStatusCanceled {
				t.Fatalf("canceled callback recorded %s", record.Status)
			}
			if err := db.First(&stored, config.ID).Error; err != nil {
				t.Fatal(err)
			}
			expected := model.CronJobConfigStatusIdle
			if suspend {
				expected = model.CronJobConfigStatusSuspended
			}
			if stored.Status != expected {
				t.Fatalf("final status %s, want %s", stored.Status, expected)
			}
			secondTick.Run()
			expectedCalls := int32(2)
			if suspend {
				expectedCalls = 1
			}
			if calls.Load() != expectedCalls || overlap.Load() {
				t.Fatalf("retry calls %d, overlap %v", calls.Load(), overlap.Load())
			}
		})
	}
}

func TestPatrolLockHeldThroughFinalization(t *testing.T) {
	db := patrolTestDB(t)
	peer := patrolPeerDB(t, db)
	config := createPatrol(t, db, "finalization")
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	if err := db.Callback().Create().Before("gorm:create").Register("test:block-patrol-result", func(tx *gorm.DB) {
		if tx.Statement.Table == "cron_job_records" {
			once.Do(func() { close(entered); <-release })
		}
	}); err != nil {
		t.Fatal(err)
	}
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	finished := make(chan struct{})
	var runErr error
	go func() {
		defer close(finished)
		runErr = runPatrol(t.Context(), db, config.Name, func(context.Context) (any, error) { return nil, nil })
	}()
	defer func() { unblock(); waitPatrol(t, finished) }()
	waitPatrol(t, entered)
	if err := runPatrol(t.Context(), peer, config.Name, func(context.Context) (any, error) { t.Error("entered during result persistence"); return nil, nil }); !errors.Is(err, errExecutionRunning) {
		t.Fatalf("finalization lost lock: %v", err)
	}
	unblock()
	waitPatrol(t, finished)
	if runErr != nil {
		t.Fatal(runErr)
	}
	if err := runPatrol(t.Context(), peer, config.Name, func(context.Context) (any, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
}

func TestPatrolLockScopeAndSuspension(t *testing.T) {
	db := patrolTestDB(t)
	peer := patrolPeerDB(t, db)
	first := createPatrol(t, db, "first")
	other := createPatrol(t, db, "other")
	if err := withExecutionLock(t.Context(), db, patrolLockNamespace, first.ID, func() error {
		if err := runPatrol(t.Context(), peer, first.Name, func(context.Context) (any, error) { t.Error("same task overlapped"); return nil, nil }); !errors.Is(err, errExecutionRunning) {
			return fmt.Errorf("same task: %w", err)
		}
		return runPatrol(t.Context(), peer, other.Name, func(context.Context) (any, error) { return nil, nil })
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(first).Update("status", model.CronJobConfigStatusSuspended).Error; err != nil {
		t.Fatal(err)
	}
	if err := runPatrol(t.Context(), peer, first.Name, func(context.Context) (any, error) { t.Error("suspended task ran"); return nil, nil }); !errors.Is(err, errJobSuspended) {
		t.Fatalf("suspended patrol returned %v", err)
	}
	// A free execution lock, rather than the stale Running value, permits retry.
	if err := db.Model(first).Update("status", model.CronJobConfigStatusRunning).Error; err != nil {
		t.Fatal(err)
	}
	if err := runPatrol(t.Context(), peer, first.Name, func(context.Context) (any, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
}

func TestExecutionLockPreservesCleanupProtocol(t *testing.T) {
	db := patrolTestDB(t)
	peer := patrolPeerDB(t, db)
	config := createPatrol(t, db, "protocol")
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(current_schema()::text || ':crater:cleanup'), CAST(? AS integer))", config.ID).Error; err != nil {
			return err
		}
		if err := withCleanupLock(t.Context(), peer, config.ID, func() error { t.Error("cleanup lock protocol changed"); return nil }); !errors.Is(err, ErrCleanupRunning) {
			return fmt.Errorf("cleanup busy error: %w", err)
		}
		return runPatrol(t.Context(), peer, config.Name, func(context.Context) (any, error) { return nil, nil })
	})
	if err != nil {
		t.Fatal(err)
	}
}
