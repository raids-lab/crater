package cronjob

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/util"
	"github.com/raids-lab/crater/pkg/utils"
)

const patrolRecordTimeout = 10 * time.Second

var errJobSuspended = errors.New("cron job is suspended")

func runPatrol(ctx context.Context, db *gorm.DB, jobName string, anyFunc util.AnyFunc) error {
	return runConfiguredPatrol(
		ctx, db, scheduledTrigger{Name: jobName, Type: model.CronJobTypePatrolFunc},
		func(*model.CronJobConfig) (func(context.Context) (any, error), error) { return anyFunc, nil },
	)
}

func runConfiguredPatrol(
	ctx context.Context, db *gorm.DB, expected scheduledTrigger,
	build func(*model.CronJobConfig) (func(context.Context) (any, error), error),
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var lookup model.CronJobConfig
	if err := db.WithContext(ctx).Where("name = ? AND type = ?", expected.Name, model.CronJobTypePatrolFunc).First(&lookup).Error; err != nil {
		return err
	}
	return withExecutionLock(ctx, db, patrolLockNamespace, lookup.ID, func() error {
		var config *model.CronJobConfig
		var callback func(context.Context) (any, error)
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var err error
			config, err = loadAdmission(tx, lookup.ID, model.CronJobTypePatrolFunc, &expected)
			if err != nil {
				return err
			}
			callback, err = build(config)
			if err != nil {
				return err
			}
			return tx.Model(config).Update("status", model.CronJobConfigStatusRunning).Error
		})
		if err != nil {
			return err
		}
		return executePatrol(ctx, db, config, callback)
	})
}

func executePatrol(ctx context.Context, db *gorm.DB, config *model.CronJobConfig, anyFunc util.AnyFunc) error {
	executeTime := utils.GetLocalTime()
	jobResult, err := anyFunc(ctx)
	status := model.CronJobRecordStatusSuccess
	if err != nil {
		status = model.CronJobRecordStatusFailed
		klog.Errorf("Patrol %s failed: %v", config.Name, err)
	}
	if ctx.Err() != nil {
		status = model.CronJobRecordStatusCanceled
	}

	rec := &model.CronJobRecord{
		Name:        config.Name,
		ExecuteTime: executeTime,
		Message:     "",
		Status:      status,
	}

	if jobResult != nil {
		if data, err := json.Marshal(jobResult); err != nil {
			klog.Errorf("Patrol failed to marshal job result: %v", err)
		} else {
			rec.JobData = datatypes.JSON(data)
		}
	}

	// Persist cancellation and release Running with a bounded context that
	// survives manager shutdown. Do not resume the canceled business operation.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), patrolRecordTimeout)
	defer cancel()
	recordErr := db.WithContext(recordCtx).Create(rec).Error
	// A zero-row update is expected if an administrator suspended or deleted the
	// policy while the callback was running. Do not overwrite that decision.
	resetErr := db.WithContext(recordCtx).Model(&model.CronJobConfig{}).
		Where("id = ? AND status = ?", config.ID, model.CronJobConfigStatusRunning).
		Update("status", model.CronJobConfigStatusIdle).Error
	return errors.Join(recordErr, resetErr)
}
