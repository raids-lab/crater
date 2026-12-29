package cronjob

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/util"
	"github.com/raids-lab/crater/pkg/utils"
)

const patrolRecordTimeout = 10 * time.Second

var errJobSuspended = errors.New("cron job is suspended")

// runScheduledPatrol resolves the context when the tick fires, rather than when
// the schedule is built on a replica that has not acquired leadership yet.
func (cm *CronJobManager) runScheduledPatrol(jobName string, anyFunc util.AnyFunc) {
	err := runPatrol(cm.executionContext(), query.Q.DB(), jobName, anyFunc)
	switch {
	case errors.Is(err, errExecutionRunning):
		klog.InfoS("Skipping patrol already executing", "job", jobName)
	case errors.Is(err, errJobSuspended), errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, context.Canceled):
	case err != nil:
		klog.ErrorS(err, "Could not execute patrol", "job", jobName)
	}
}

func runPatrol(ctx context.Context, db *gorm.DB, jobName string, anyFunc util.AnyFunc) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var config model.CronJobConfig
	if err := db.WithContext(ctx).Where("name = ? AND type = ?", jobName, model.CronJobTypePatrolFunc).First(&config).Error; err != nil {
		return err
	}
	return withExecutionLock(ctx, db, patrolLockNamespace, config.ID, func() error {
		if err := markCronJobRunning(ctx, db, config.ID); err != nil {
			return err
		}
		return executePatrol(ctx, db, &config, anyFunc)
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

func markCronJobRunning(ctx context.Context, db *gorm.DB, id uint) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cur := &model.CronJobConfig{}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("type = ?", model.CronJobTypePatrolFunc).
			First(cur, id).Error; err != nil {
			return err
		}
		if cur.IsSuspended() {
			return errJobSuspended
		}
		if cur.Status != model.CronJobConfigStatusIdle {
			klog.InfoS("Recovering patrol status under execution lock", "job", cur.Name, "status", cur.Status)
		}
		return tx.Model(cur).Update("status", model.CronJobConfigStatusRunning).Error
	})
}
