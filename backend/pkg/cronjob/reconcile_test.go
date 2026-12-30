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
	"sync"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/patrol"
)

func syncFixture(t *testing.T) (*gorm.DB, *CronJobManager, *model.CronJobConfig) {
	t.Helper()
	db := lifecycleDB(t)
	job := &model.CronJobConfig{Name: cleaner.CLEAN_WAITING_JUPYTER_JOB, Type: model.CronJobTypeCleanerFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusIdle, Config: datatypes.JSON(`{"waitMinitues":5,"extra":true}`)}
	if err := db.Create(job).Error; err != nil {
		t.Fatal(err)
	}
	cm := NewCronJobManager(nil, nil, nil, nil, nil, patrolStatisticsFunc(func(context.Context) (any, error) { return nil, nil }))
	cm.SyncCronJob()
	t.Cleanup(cm.StopCron)
	return db, cm, job
}

//nolint:gocyclo // Tracks one policy through synchronization, stable polling, pause, resume, and deletion.
func TestCronReconcileFollowerUpdateAndStableEntries(t *testing.T) {
	db, leader, job := syncFixture(t)
	follower := NewCronJobManager(nil, nil, nil, nil, nil, nil)
	original := leader.entries[job.Name]
	if err := follower.UpdateJobConfig(nil, job.Name, nil, ptr.To("0 1 1 1 *"), nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(follower.entries) != 0 {
		t.Fatal("follower started scheduling")
	}
	if leader.entries[job.Name] != original {
		t.Fatal("follower modified leader memory")
	}
	if err := leader.reconcileCron(t.Context()); err != nil {
		t.Fatal(err)
	}
	applied := leader.entries[job.Name]
	if applied == original {
		t.Fatal("leader did not apply saved schedule")
	}
	if err := db.Model(job).Updates(map[string]any{"status": model.CronJobConfigStatusRunning, "entry_id": 999, "config": datatypes.JSON(`{ "extra":true, "waitMinitues":5 }`)}).Error; err != nil {
		t.Fatal(err)
	}
	before := leader.cron.Entry(applied).Next
	if err := leader.reconcileCron(t.Context()); err != nil {
		t.Fatal(err)
	}
	if leader.entries[job.Name] != applied || !leader.cron.Entry(applied).Next.Equal(before) {
		t.Fatal("execution status or JSON formatting reset the schedule")
	}
	if err := follower.UpdateJobConfig(nil, job.Name, nil, nil, ptr.To(model.CronJobConfigStatusSuspended), nil); err != nil {
		t.Fatal(err)
	}
	if err := leader.reconcileCron(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := leader.entries[job.Name]; ok {
		t.Fatal("paused task still scheduled")
	}
	if err := follower.UpdateJobConfig(nil, job.Name, nil, nil, ptr.To(model.CronJobConfigStatusIdle), nil); err != nil {
		t.Fatal(err)
	}
	if err := leader.reconcileCron(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := leader.entries[job.Name]; !ok {
		t.Fatal("resumed task missing")
	}
	if err := db.Delete(job).Error; err != nil {
		t.Fatal(err)
	}
	if err := leader.reconcileCron(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(leader.entries) != 0 {
		t.Fatal("deleted task still scheduled")
	}
}

func TestCronReconcileInvalidConfigAndReadFailure(t *testing.T) {
	db, leader, job := syncFixture(t)
	other := &model.CronJobConfig{Name: patrol.TRIGGER_RESOURCE_USAGE_DAILY, Type: model.CronJobTypePatrolFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusRunning}
	if err := db.Create(other).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(job).Update("spec", "invalid").Error; err != nil {
		t.Fatal(err)
	}
	if err := leader.reconcileCron(t.Context()); err == nil {
		t.Fatal("invalid cron spec was accepted")
	}
	if _, ok := leader.entries[job.Name]; ok {
		t.Fatal("invalid config retained old schedule")
	}
	if _, ok := leader.entries[other.Name]; !ok {
		t.Fatal("valid task was blocked by another invalid config")
	}
	if err := db.Model(job).Update("spec", "0 0 1 1 *").Error; err != nil {
		t.Fatal(err)
	}
	if err := leader.reconcileCron(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := leader.entries[job.Name]
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = pool.Close()
	if err := leader.reconcileCron(t.Context()); err == nil {
		t.Fatal("closed DB was treated as an empty config table")
	}
	if leader.entries[job.Name] != before {
		t.Fatal("read failure removed a valid entry")
	}
}

func TestCronReconcileSerializedWithLocalWrite(t *testing.T) {
	db, leader, job := syncFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	if err := db.Callback().Query().After("gorm:query").Register("test:hold-config-snapshot", func(tx *gorm.DB) {
		if tx.Statement.Table == "cron_job_configs" {
			once.Do(func() { close(entered); <-release })
		}
	}); err != nil {
		t.Fatal(err)
	}
	done, updated := make(chan error, 1), make(chan error, 1)
	go func() { done <- leader.reconcileCron(t.Context()) }()
	waitLifecycle(t, entered)
	var unblock sync.Once
	defer func() { unblock.Do(func() { close(release) }) }()
	go func() { updated <- leader.UpdateJobConfig(nil, job.Name, nil, ptr.To("0 2 1 1 *"), nil, nil) }()
	select {
	case err := <-updated:
		t.Fatalf("write bypassed snapshot serialization: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	unblock.Do(func() { close(release) })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	if leader.applied[job.Name].Spec != "0 2 1 1 *" {
		t.Fatal("old snapshot overwrote local update")
	}
}

func TestCronReconcileCannotRestartStoppedManager(t *testing.T) {
	_, leader, job := syncFixture(t)
	leader.StopCron()
	if err := leader.reconcileCron(leader.executionContext()); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped reconciliation returned %v", err)
	}
	if _, running := leader.ScheduleStates(); running {
		t.Fatal("reconciliation restarted scheduler")
	}
	if err := leader.applyConfigs(context.Background(), []*model.CronJobConfig{job}, true); err != nil {
		t.Fatal(err)
	}
	if _, running := leader.ScheduleStates(); running {
		t.Fatal("late snapshot restarted scheduler")
	}
}

func TestScheduledTriggerAdmissionVersions(t *testing.T) {
	job := &model.CronJobConfig{Name: "test", Type: model.CronJobTypePatrolFunc, Spec: "* * * * *", Status: model.CronJobConfigStatusRunning}
	job.ID = 3
	trigger := scheduledTrigger{ID: 3, Name: job.Name, Type: job.Type, Spec: job.Spec}
	if err := trigger.check(job); err != nil {
		t.Fatal(err)
	}
	job.Spec = "*/2 * * * *"
	if !errors.Is(trigger.check(job), errStaleTrigger) {
		t.Fatal("old schedule was admitted")
	}
	job.Spec = trigger.Spec
	job.ID = 4
	if !errors.Is(trigger.check(job), errStaleTrigger) {
		t.Fatal("replaced configuration was admitted")
	}
	job.ID = 3
	job.Status = model.CronJobConfigStatusSuspended
	if !errors.Is(trigger.check(job), errJobSuspended) {
		t.Fatal("paused task was admitted")
	}
}

func TestCronReconcileCancellationWhileWaitingForConfig(t *testing.T) {
	_, leader, _ := syncFixture(t)
	if err := leader.lockConfig(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer leader.unlockConfig()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := leader.reconcileCron(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("waiting reconciliation returned %v", err)
		}
	}()
	cancel()
	waitLifecycle(t, done)
}

func waitConfig(t *testing.T, cm *CronJobManager, name, spec string) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		cm.cronMutex.RLock()
		applied := cm.applied[name]
		cm.cronMutex.RUnlock()
		if applied.Spec == spec {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("scheduler did not load %s = %s", name, spec)
}

func TestCronReconcilePeriodicLoopAndTakeover(t *testing.T) {
	db := lifecycleDB(t)
	job := &model.CronJobConfig{Name: cleaner.CLEAN_WAITING_JUPYTER_JOB, Type: model.CronJobTypeCleanerFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusIdle, Config: datatypes.JSON(`{"waitMinitues":5}`)}
	if err := db.Create(job).Error; err != nil {
		t.Fatal(err)
	}
	first := NewCronJobManager(nil, nil, nil, nil, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = first.Start(ctx) }()
	t.Cleanup(func() { cancel(); waitLifecycle(t, done) })
	waitConfig(t, first, job.Name, job.Spec)
	follower := NewCronJobManager(nil, nil, nil, nil, nil, nil)
	if err := follower.UpdateJobConfig(nil, job.Name, nil, ptr.To("0 1 1 1 *"), nil, nil); err != nil {
		t.Fatal(err)
	}
	// Exercise Start's ticker, without invoking reconciliation from the test.
	waitConfig(t, first, job.Name, "0 1 1 1 *")
	cancel()
	waitLifecycle(t, done)
	if err := follower.UpdateJobConfig(nil, job.Name, nil, ptr.To("0 2 1 1 *"), nil, nil); err != nil {
		t.Fatal(err)
	}
	follower.SyncCronJob()
	t.Cleanup(follower.StopCron)
	waitConfig(t, follower, job.Name, "0 2 1 1 *")
	if _, active := first.ScheduleStates(); active {
		t.Fatal("old scheduler remained active after takeover")
	}
}

func TestCronReconcileSavedUpdateSurvivesSchedulerCancellation(t *testing.T) {
	db, leader, job := syncFixture(t)
	if err := db.Callback().Update().After("gorm:update").Register("test:cancel-after-write", func(*gorm.DB) {
		leader.runCancel()
	}); err != nil {
		t.Fatal(err)
	}
	spec := "0 3 1 1 *"
	if err := leader.UpdateJobConfig(nil, job.Name, nil, &spec, nil, nil); err != nil {
		t.Fatalf("committed update was reported as a failure: %v", err)
	}
	var saved model.CronJobConfig
	if err := db.First(&saved, job.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Spec != spec || leader.applied[job.Name].Spec == spec {
		t.Fatal("test did not exercise a committed update with deferred local application")
	}
}

func TestCronReconcileLegacyStatusTimeoutContinuesStartup(t *testing.T) {
	db := lifecycleDB(t)
	job := &model.CronJobConfig{Name: cleaner.CLEAN_WAITING_JUPYTER_JOB, Type: model.CronJobTypeCleanerFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusRunning, Config: datatypes.JSON(`{"waitMinitues":5}`)}
	if err := db.Create(job).Error; err != nil {
		t.Fatal(err)
	}
	// Simulate a database write waiting until its deadline, without allowing a
	// canceled SQLite auto-transaction to discard the in-memory database.
	query.SetDefault(db.Session(&gorm.Session{SkipDefaultTransaction: true}))
	if err := db.Callback().Update().Before("gorm:update").Register("test:blocked-legacy-status", func(tx *gorm.DB) {
		if _, bounded := tx.Statement.Context.Deadline(); !bounded {
			t.Error("legacy status write has no deadline")
			_ = tx.AddError(errors.New("missing legacy status deadline"))
			return
		}
		select {
		case <-tx.Statement.Context.Done():
			if !errors.Is(tx.Statement.Context.Err(), context.DeadlineExceeded) {
				t.Errorf("legacy write stopped with %v", tx.Statement.Context.Err())
			}
			_ = tx.AddError(tx.Statement.Context.Err())
		case <-time.After(legacyStatusTimeout + time.Second):
			t.Error("legacy write exceeded its timeout")
			_ = tx.AddError(errors.New("legacy write did not time out"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	cm := NewCronJobManager(nil, nil, nil, nil, nil, nil)
	t.Cleanup(cm.StopCron)
	cm.SyncCronJob()
	states, active := cm.ScheduleStates()
	if !active || !states[job.Name].Scheduled || cm.executionContext().Err() != nil {
		t.Fatal("legacy write timeout prevented scheduler startup")
	}
}

func TestCronReconcileDoesNotBackfillMissedRuns(t *testing.T) {
	for _, scenario := range []string{"resume", "reschedule", "takeover"} {
		t.Run(scenario, func(t *testing.T) {
			db := lifecycleDB(t)
			missed := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
			spec := fmt.Sprintf("%d %d * * *", missed.Minute(), missed.Hour())
			job := &model.CronJobConfig{Name: cleaner.CLEAN_WAITING_JUPYTER_JOB, Type: model.CronJobTypeCleanerFunc, Spec: spec, Status: model.CronJobConfigStatusIdle, Config: datatypes.JSON(`{"waitMinitues":5}`)}
			switch scenario {
			case "resume":
				job.Status = model.CronJobConfigStatusSuspended
			case "reschedule":
				job.Spec = "0 0 1 1 *"
			}
			if err := db.Create(job).Error; err != nil {
				t.Fatal(err)
			}
			leader := NewCronJobManager(nil, nil, nil, nil, nil, nil)
			leader.cron = cron.New(cron.WithLocation(time.UTC))
			t.Cleanup(leader.StopCron)
			if scenario != "takeover" {
				leader.SyncCronJob()
				follower := NewCronJobManager(nil, nil, nil, nil, nil, nil)
				if err := follower.UpdateJobConfig(nil, job.Name, nil, &spec, ptr.To(model.CronJobConfigStatusIdle), nil); err != nil {
					t.Fatal(err)
				}
				if err := leader.reconcileCron(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else {
				leader.SyncCronJob()
			}
			states, _ := leader.ScheduleStates()
			if !states[job.Name].NextRun.Equal(missed.AddDate(0, 0, 1)) {
				t.Fatalf("missed daily run was not skipped: next=%s", states[job.Name].NextRun)
			}
			leader.StopCron()
			var records int64
			if err := db.Model(&model.CronJobRecord{}).Count(&records).Error; err != nil || records != 0 {
				t.Fatalf("missed run was backfilled: records=%d err=%v", records, err)
			}
		})
	}
}
