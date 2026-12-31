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

	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/patrol"
)

var errStaleTrigger = errors.New("scheduled trigger no longer matches saved configuration")

type scheduledTrigger struct {
	ID   uint
	Name string
	Type model.CronJobType
	Spec string
}

func (t scheduledTrigger) check(config *model.CronJobConfig) error {
	if config.IsSuspended() {
		return errJobSuspended
	}
	if (t.ID != 0 && t.ID != config.ID) || t.Name != config.Name || t.Type != config.Type || (t.Spec != "" && t.Spec != config.Spec) {
		return errStaleTrigger
	}
	return nil
}

func (cm *CronJobManager) scheduledCallback(expected scheduledTrigger) cron.FuncJob {
	return func() {
		ctx := cm.executionContext()
		if ctx.Err() != nil {
			return
		}
		var err error
		switch expected.Type {
		case model.CronJobTypePatrolFunc:
			err = runConfiguredPatrol(ctx, query.Q.DB(), expected, func(config *model.CronJobConfig) (func(context.Context) (any, error), error) {
				f, err := patrol.GetPatrolFunc(config.Name, cm.patrolClients, config.Config)
				return f, err
			})
		case model.CronJobTypeCleanerFunc:
			_, err = cm.runCleanup(ctx, expected.Name, &cleanupRecordData{Trigger: triggerScheduled, expected: &expected})
		default:
			err = fmt.Errorf("unsupported cron job type: %s", expected.Type)
		}
		if err == nil || ctx.Err() != nil {
			return
		}
		switch {
		case errors.Is(err, errStaleTrigger), errors.Is(err, errJobSuspended), errors.Is(err, gorm.ErrRecordNotFound),
			errors.Is(err, errExecutionRunning), errors.Is(err, ErrCleanupRunning):
			return
		default:
			klog.ErrorS(err, "Could not execute scheduled task", "job", expected.Name)
		}
	}
}

// Admission holds a row lock only while selecting a configuration snapshot.
// Writers touching the same row are ordered before or after this point.
func loadAdmission(tx *gorm.DB, id uint, jobType model.CronJobType, expected *scheduledTrigger) (*model.CronJobConfig, error) {
	var config model.CronJobConfig
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("type = ?", jobType).First(&config, id).Error; err != nil {
		return nil, err
	}
	if expected != nil {
		if err := expected.check(&config); err != nil {
			return nil, err
		}
	}
	return &config, nil
}
