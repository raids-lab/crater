package cronjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/utils"
)

const (
	cleanupRunTimeout    = 2 * time.Minute
	cleanupRecordTimeout = 10 * time.Second
)

type cleanupTrigger string

const (
	triggerScheduled cleanupTrigger = "scheduled"
	triggerManual    cleanupTrigger = "manual"
	triggerAdHoc     cleanupTrigger = "ad_hoc"
)

// ErrCleanupParameters identifies invalid explicit parameters for an ad hoc cleanup.
var ErrCleanupParameters = errors.New("invalid cleanup parameters")

// CleanupOperator is the authenticated administrator who started a manual run.
type CleanupOperator struct {
	UserID   uint   `json:"userId"`
	Username string `json:"username"`
}

// CleanupExecution is the final result of a persisted run.
type CleanupExecution struct {
	ExecutionID uint                      `json:"executionId"`
	Status      model.CronJobRecordStatus `json:"status"`
	Message     string                    `json:"message,omitempty"`
	cleaner.CleanupResult
}

// Persist cleanup metadata and outcomes in the existing job_data JSON. The legacy
// deleted/reminded keys remain at the top level alongside the new fields.
type cleanupRecordData struct {
	Trigger    cleanupTrigger   `json:"trigger"`
	Operator   *CleanupOperator `json:"operator,omitempty"`
	Parameters datatypes.JSON   `json:"parameters"`
	Paused     bool             `json:"paused"`
	FinishedAt *time.Time       `json:"finishedAt,omitempty"`
	cleaner.CleanupResult
}

// RunCleanupPolicy runs the latest saved policy even if its automatic schedule is paused.
func (cm *CronJobManager) RunCleanupPolicy(ctx context.Context, name string, operator CleanupOperator) (*CleanupExecution, error) {
	return cm.runCleanup(ctx, name, &cleanupRecordData{Trigger: triggerManual, Operator: &operator})
}

// RunAdHocCleanup preserves the explicit-parameter contract of the existing CLI routes.
// Ad hoc and configured runs still contend for the same policy lock.
func (cm *CronJobManager) RunAdHocCleanup(
	ctx context.Context, name string, operator CleanupOperator, parameters datatypes.JSON,
) (*CleanupExecution, error) {
	return cm.runCleanup(ctx, name, &cleanupRecordData{Trigger: triggerAdHoc, Operator: &operator, Parameters: parameters})
}

func (cm *CronJobManager) runScheduledCleanup(name string) {
	ctx := cm.executionContext()
	if ctx.Err() != nil {
		return
	}
	_, err := cm.runCleanup(ctx, name, &cleanupRecordData{Trigger: triggerScheduled})
	if err != nil && !errors.Is(err, ErrCleanupRunning) && !errors.Is(err, errJobSuspended) && !errors.Is(err, gorm.ErrRecordNotFound) {
		klog.ErrorS(err, "Could not execute cleanup policy", "policy", name)
	}
}

func (cm *CronJobManager) runCleanup(
	ctx context.Context, name string, data *cleanupRecordData,
) (execution *CleanupExecution, err error) {
	db := query.Q.DB()
	var config model.CronJobConfig
	if err := db.WithContext(ctx).Where("name = ? AND type = ?", name, model.CronJobTypeCleanerFunc).Take(&config).Error; err != nil {
		return nil, fmt.Errorf("find cleanup policy: %w", err)
	}
	err = withCleanupLock(ctx, db, config.ID, func() error {
		var err error
		execution, err = cm.executeCleanup(ctx, db, config.ID, data)
		return err
	})
	return execution, err
}

func (cm *CronJobManager) executeCleanup(
	ctx context.Context, db *gorm.DB, configID uint, data *cleanupRecordData,
) (*CleanupExecution, error) {
	var config model.CronJobConfig
	if err := db.WithContext(ctx).Where("type = ?", model.CronJobTypeCleanerFunc).First(&config, configID).Error; err != nil {
		return nil, fmt.Errorf("load saved cleanup policy under its lock: %w", err)
	}
	data.Paused = config.IsSuspended()
	if data.Trigger == triggerScheduled && data.Paused {
		return nil, errJobSuspended
	}
	if data.Trigger != triggerAdHoc {
		data.Parameters = config.Config
	}
	run, configErr := cleaner.GetCleanerFunc(config.Name, cm.cleanerClients, data.Parameters, data.Paused)
	if configErr != nil && data.Trigger == triggerAdHoc {
		return nil, fmt.Errorf("%w: %w", ErrCleanupParameters, configErr)
	}
	record, err := startCleanupRecord(ctx, db, config.Name, data)
	if err != nil {
		return nil, err
	}
	execution := &CleanupExecution{ExecutionID: record.ID}
	runCtx, cancel := context.WithTimeout(ctx, cleanupRunTimeout)
	defer cancel()
	if configErr != nil {
		execution.Status = model.CronJobRecordStatusFailed
		execution.Message = "The saved cleanup parameters are invalid. Edit the policy before running it again."
		klog.ErrorS(configErr, "Invalid saved cleanup policy", "policy", config.Name, "executionID", record.ID)
	} else {
		result, runErr := run(runCtx)
		execution.CleanupResult = result
		execution.Status, execution.Message = cleanupOutcome(&result, runErr, runCtx.Err())
		if runErr != nil {
			klog.ErrorS(runErr, "Cleanup policy did not complete", "policy", config.Name, "executionID", record.ID)
		}
	}
	if err := finishCleanupRecord(ctx, db, record.ID, execution, data); err != nil {
		return execution, err
	}
	return execution, nil
}

func cleanupOutcome(result *cleaner.CleanupResult, runErr, contextErr error) (status model.CronJobRecordStatus, message string) {
	if contextErr != nil && runErr != nil {
		return model.CronJobRecordStatusCanceled, "The cleanup was canceled. The result shows actions confirmed before cancellation."
	}
	if runErr == nil && len(result.Failed) == 0 {
		return model.CronJobRecordStatusSuccess, ""
	}
	if len(result.Deleted)+len(result.Reminded) > 0 {
		return model.CronJobRecordStatusPartial, "Some cleanup actions failed."
	}
	return model.CronJobRecordStatusFailed, "The cleanup failed. Check the execution record and backend logs."
}

func startCleanupRecord(ctx context.Context, db *gorm.DB, name string, data *cleanupRecordData) (*model.CronJobRecord, error) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("encode cleanup parameters: %w", err)
	}
	record := &model.CronJobRecord{
		Name: name, ExecuteTime: utils.GetLocalTime(), Status: model.CronJobRecordStatusRunning, JobData: encoded,
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Holding the guard means any previous unfinished record has lost its worker.
		if err := tx.Model(&model.CronJobRecord{}).Where("name = ? AND status = ?", name, model.CronJobRecordStatusRunning).
			Updates(map[string]any{
				"status":  model.CronJobRecordStatusCanceled,
				"message": "The previous execution was interrupted before a final result was recorded.",
			}).Error; err != nil {
			return err
		}
		return tx.Create(record).Error
	})
	if err != nil {
		return nil, fmt.Errorf("start cleanup execution record: %w", err)
	}
	return record, nil
}

func finishCleanupRecord(
	ctx context.Context, db *gorm.DB, id uint, execution *CleanupExecution, data *cleanupRecordData,
) error {
	finished := utils.GetLocalTime()
	data.FinishedAt = &finished
	data.CleanupResult = execution.CleanupResult
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode cleanup result: %w", err)
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupRecordTimeout)
	defer cancel()
	update := db.WithContext(recordCtx).Model(&model.CronJobRecord{}).
		Where("id = ? AND status = ?", id, model.CronJobRecordStatusRunning).Updates(map[string]any{
		"status": execution.Status, "message": execution.Message, "job_data": datatypes.JSON(encoded),
	})
	if update.Error != nil {
		return fmt.Errorf("save cleanup execution %d: %w", id, update.Error)
	}
	if update.RowsAffected != 1 {
		return fmt.Errorf("missing cleanup execution record %d", id)
	}
	return nil
}
