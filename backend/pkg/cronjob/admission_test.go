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
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gorm.io/datatypes"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/cleaner"
)

func TestCronConfigPostgresRejectsQueuedOldTriggers(t *testing.T) {
	for _, change := range []string{"spec", "type", "pause", "delete", "replace"} {
		t.Run(change, func(t *testing.T) {
			db := patrolTestDB(t)
			peer := patrolPeerDB(t, db)
			bindPatrolDB(t, db)
			config := &model.CronJobConfig{Name: cleaner.CLEAN_WAITING_JUPYTER_JOB, Type: model.CronJobTypeCleanerFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusIdle, Config: datatypes.JSON(`{"waitMinitues":5}`)}
			if err := db.Create(config).Error; err != nil {
				t.Fatal(err)
			}
			cm := NewCronJobManager(nil, nil, nil, nil, nil, nil)
			_, queued, err := cm.buildConfiguredEntry(config)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "spec":
				err = peer.Model(config).Update("spec", "0 1 1 1 *").Error
			case "type":
				err = peer.Model(config).Update("type", model.CronJobTypePatrolFunc).Error
			case "pause":
				err = peer.Model(config).Update("status", model.CronJobConfigStatusSuspended).Error
			case "delete", "replace":
				err = peer.Unscoped().Delete(config).Error
				if err == nil && change == "replace" {
					replacement := *config
					replacement.ID = 0
					err = peer.Create(&replacement).Error
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			// No reconcile has happened: invoke the original queued callback.
			// Clients are intentionally absent; entering business would fail.
			queued.Run()
			var count int64
			if err := db.Model(&model.CronJobRecord{}).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("stale callback created history: count=%d err=%v", count, err)
			}
		})
	}
}

//nolint:gocyclo // Verifies ordering, fixed parameters, and finalization across one blocked admission and run.
func TestCronConfigPostgresAdmissionSnapshotAndShortRowLock(t *testing.T) {
	db := patrolTestDB(t)
	peer := patrolPeerDB(t, db)
	config := createPatrol(t, db, "admission-snapshot")
	expected := scheduledTrigger{ID: config.ID, Name: config.Name, Type: config.Type, Spec: config.Spec}
	if err := peer.Model(config).Update("config", datatypes.JSON(`{"version":2}`)).Error; err != nil {
		t.Fatal(err)
	}
	selected, releaseAdmission := make(chan struct{}), make(chan struct{})
	running, releaseBusiness := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- runConfiguredPatrol(t.Context(), db, expected, func(snapshot *model.CronJobConfig) (func(context.Context) (any, error), error) {
			var parameters struct{ Version int }
			if err := json.Unmarshal(snapshot.Config, &parameters); err != nil || parameters.Version != 2 {
				t.Errorf("did not read latest committed parameters: %s", snapshot.Config)
			}
			close(selected)
			<-releaseAdmission
			return func(context.Context) (any, error) {
				close(running)
				<-releaseBusiness
				return map[string]any{"parameters": snapshot.Config}, nil
			}, nil
		})
	}()
	t.Cleanup(func() {
		select {
		case <-releaseAdmission:
		default:
			close(releaseAdmission)
		}
		select {
		case <-releaseBusiness:
		default:
			close(releaseBusiness)
		}
		waitPatrol(t, finished)
	})
	waitPatrol(t, selected)
	written := make(chan error, 1)
	go func() {
		written <- peer.Model(config).Updates(map[string]any{"config": datatypes.JSON(`{"version":3}`), "status": model.CronJobConfigStatusSuspended}).Error
	}()
	select {
	case err := <-written:
		t.Fatalf("writer bypassed admission row lock: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseAdmission)
	waitPatrol(t, running)
	// A writer must finish while business remains blocked: no long row transaction.
	select {
	case err := <-written:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("business retained admission row lock")
	}
	close(releaseBusiness)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var record model.CronJobRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatal(err)
	}
	var result struct{ Parameters struct{ Version int } }
	if err := json.Unmarshal(record.JobData, &result); err != nil || result.Parameters.Version != 2 {
		t.Fatalf("running snapshot changed after edit: %s", record.JobData)
	}
	var saved model.CronJobConfig
	if err := db.First(&saved, config.ID).Error; err != nil || !saved.IsSuspended() {
		t.Fatalf("finalization overwrote pause: status=%s err=%v", saved.Status, err)
	}
	if err := runConfiguredPatrol(t.Context(), db, expected, func(*model.CronJobConfig) (func(context.Context) (any, error), error) {
		t.Error("paused patrol entered its factory")
		return nil, nil
	}); !errors.Is(err, errJobSuspended) {
		t.Fatalf("paused admission returned %v", err)
	}
}

func TestCronConfigPostgresAdmissionIgnoresRolledBackEdit(t *testing.T) {
	db := patrolTestDB(t)
	peer := patrolPeerDB(t, db)
	config := createPatrol(t, db, "rollback-admission")
	tx := peer.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := tx.Model(config).Update("status", model.CronJobConfigStatusSuspended).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runConfiguredPatrol(t.Context(), db, scheduledTrigger{ID: config.ID, Name: config.Name, Type: config.Type, Spec: config.Spec}, func(*model.CronJobConfig) (func(context.Context) (any, error), error) {
			return func(context.Context) (any, error) { return nil, nil }, nil
		})
	}()
	select {
	case err := <-done:
		t.Fatalf("admission bypassed uncommitted writer: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("rolled-back pause affected admission: %v", err)
	}
}
