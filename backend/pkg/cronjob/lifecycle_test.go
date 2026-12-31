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
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/patrol"
)

func lifecycleDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.CronJobConfig{}, &model.CronJobRecord{}); err != nil {
		t.Fatal(err)
	}
	query.SetDefault(db)
	return db
}

func waitLifecycle(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("lifecycle operation did not finish")
	}
}

func TestScheduledPatrolCancellationFinalizesRecord(t *testing.T) {
	for _, suspend := range []bool{false, true} {
		t.Run(fmt.Sprint(suspend), func(t *testing.T) {
			db := lifecycleDB(t)
			job := model.CronJobConfig{Name: "lifecycle", Type: model.CronJobTypePatrolFunc, Spec: "* * * * *", Status: model.CronJobConfigStatusRunning}
			if err := db.Create(&job).Error; err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered, finished := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(finished)
				if err := executePatrol(ctx, db, &job, func(ctx context.Context) (any, error) { close(entered); <-ctx.Done(); return nil, ctx.Err() }); err != nil {
					t.Error(err)
				}
			}()
			waitLifecycle(t, entered)
			if suspend {
				if err := db.Model(&job).Update("status", model.CronJobConfigStatusSuspended).Error; err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			waitLifecycle(t, finished)
			var record model.CronJobRecord
			if err := db.First(&record).Error; err != nil {
				t.Fatal(err)
			}
			if record.Status != model.CronJobRecordStatusCanceled {
				t.Fatalf("canceled task recorded as %s", record.Status)
			}
			if err := db.First(&job, job.ID).Error; err != nil {
				t.Fatal(err)
			}
			expected := model.CronJobConfigStatusIdle
			if suspend {
				expected = model.CronJobConfigStatusSuspended
			}
			if job.Status != expected {
				t.Fatalf("status = %s, want %s", job.Status, expected)
			}
		})
	}
}

func TestCronManagerCancellationWaitsForCallback(t *testing.T) {
	lifecycleDB(t)
	cm := NewCronJobManager(nil, nil, nil, nil, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, canceled, release, workerDone, managerDone := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	cm.cron.Schedule(cron.Every(time.Second), cron.FuncJob(func() {
		once.Do(func() {
			close(entered)
			<-cm.executionContext().Done()
			close(canceled)
			<-release
			close(workerDone)
		})
	}))
	go func() {
		defer close(managerDone)
		if err := cm.Start(ctx); err != nil {
			t.Error(err)
		}
	}()
	waitLifecycle(t, entered)
	cancel()
	waitLifecycle(t, canceled)
	select {
	case <-managerDone:
		t.Fatal("manager stopped without waiting for its callback")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	waitLifecycle(t, workerDone)
	waitLifecycle(t, managerDone)
	if _, scheduling := cm.ScheduleStates(); scheduling {
		t.Fatal("stopped manager still reports scheduling")
	}
}

func TestCronStopBoundsUncooperativeCallback(t *testing.T) {
	cm := NewCronJobManager(nil, nil, nil, nil, nil, nil)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	cm.cron.Schedule(cron.Every(time.Second), cron.FuncJob(func() { once.Do(func() { close(entered); <-release; close(finished) }) }))
	cm.cron.Start()
	waitLifecycle(t, entered)
	stopped := make(chan struct{})
	go func() { cm.stopCron(20 * time.Millisecond); close(stopped) }()
	waitLifecycle(t, stopped)
	if !errors.Is(cm.executionContext().Err(), context.Canceled) {
		t.Fatal("stop did not cancel the task context")
	}
	close(release)
	waitLifecycle(t, finished)
}

func TestCanceledPatrolDoesNotStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := runPatrol(ctx, nil, "already-stopped", func(context.Context) (any, error) {
		t.Fatal("canceled callback started business work")
		return nil, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled execution returned %v", err)
	}
}

func TestCronSyncPreservesPatrolExecutionStatus(t *testing.T) {
	db := lifecycleDB(t)
	jobs := []model.CronJobConfig{
		{Name: patrol.TRIGGER_RESOURCE_USAGE_DAILY, Type: model.CronJobTypePatrolFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusRunning},
		{Name: cleaner.CLEAN_WAITING_JUPYTER_JOB, Type: model.CronJobTypeCleanerFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusRunning, Config: datatypes.JSON(`{"waitMinitues":5}`)},
	}
	if err := db.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	cm := NewCronJobManager(nil, nil, nil, nil, nil, patrolStatisticsFunc(func(context.Context) (any, error) { return nil, nil }))
	defer cm.StopCron()
	cm.SyncCronJob()
	var stored []model.CronJobConfig
	if err := db.Order("id").Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if len(stored) != 2 || stored[0].Status != model.CronJobConfigStatusRunning || stored[1].Status != model.CronJobConfigStatusIdle {
		t.Fatalf("startup changed patrol state or failed legacy cleanup normalization: %+v", stored)
	}
}
