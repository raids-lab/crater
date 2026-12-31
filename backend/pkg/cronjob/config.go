package cronjob

import (
	"context"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/robfig/cron/v3"
	"k8s.io/klog/v2"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/patrol"
)

const (
	cronStopTimeout     = 10 * time.Second
	legacyStatusTimeout = 3 * time.Second
)

// buildEntry validates the spec and builds the callback without touching the scheduler
func (cm *CronJobManager) buildEntry(
	jobName string,
	jobSpec string,
	jobType model.CronJobType,
	jobConfig datatypes.JSON,
) (cron.Schedule, cron.FuncJob, error) {
	return cm.buildConfiguredEntry(&model.CronJobConfig{Name: jobName, Spec: jobSpec, Type: jobType, Config: jobConfig})
}

func (cm *CronJobManager) buildConfiguredEntry(config *model.CronJobConfig) (cron.Schedule, cron.FuncJob, error) {
	schedule, err := cron.ParseStandard(config.Spec)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid cron spec %q for job %s: %w", config.Spec, config.Name, err)
	}
	if err := cm.validateJobConfig(config.Name, config.Type, config.Config); err != nil {
		return nil, nil, err
	}
	expected := scheduledTrigger{ID: config.ID, Name: config.Name, Type: config.Type, Spec: config.Spec}
	return schedule, cm.scheduledCallback(expected), nil
}

// replaceEntry swaps the schedule of a job; the caller must hold cronMutex
func (cm *CronJobManager) replaceEntry(jobName string, schedule cron.Schedule, f cron.FuncJob) {
	cm.removeEntry(jobName)
	cm.entries[jobName] = cm.cron.Schedule(schedule, f)
}

// removeEntry drops the schedule of a job if this process holds one; the caller must hold cronMutex
func (cm *CronJobManager) removeEntry(jobName string) {
	if entryID, ok := cm.entries[jobName]; ok {
		cm.cron.Remove(entryID)
		delete(cm.entries, jobName)
	}
}

func (cm *CronJobManager) validateJobConfig(name string, jobType model.CronJobType, parameters datatypes.JSON) error {
	switch jobType {
	case model.CronJobTypeCleanerFunc:
		_, err := cleaner.GetCleanerFunc(name, cm.cleanerClients, parameters, false)
		return err
	case model.CronJobTypePatrolFunc:
		_, err := patrol.GetPatrolFunc(name, cm.patrolClients, parameters)
		return err
	default:
		return fmt.Errorf("unsupported cron job type: %s", jobType)
	}
}

// UpdateJobConfig updates the configuration of an existing cron job
func (cm *CronJobManager) UpdateJobConfig(
	c *gin.Context,
	name string,
	jobType *model.CronJobType,
	spec *string,
	status *model.CronJobConfigStatus,
	config *string,
) error {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	if err := cm.lockConfig(ctx); err != nil {
		return err
	}
	defer cm.unlockConfig()
	var saved *model.CronJobConfig
	err := query.Q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cur, err := cm.getCurrentJobConfigFromDB(tx, name)
		if err != nil {
			return err
		}
		update := cm.prepareUpdateConfig(cur, jobType, spec, status, config)
		if !update.IsSuspended() {
			if _, _, err := cm.buildEntry(name, update.Spec, update.Type, update.Config); err != nil {
				return err
			}
			if status != nil || update.Status == model.CronJobConfigStatusUnknown {
				update.Status = model.CronJobConfigStatusIdle
			}
		}
		if err := cm.saveJobConfig(tx, cur, update); err != nil {
			return err
		}
		update.ID = cur.ID
		saved = update
		return nil
	})
	if err != nil {
		return err
	}
	// A follower persists only. The active scheduler also applies locally after
	// commit; periodic reconciliation remains the authority across replicas.
	// Once committed, a local scheduling failure must not turn a saved update
	// into an API error or prevent callers from completing their follow-up work.
	if err := cm.applyConfigs(cm.executionContext(), []*model.CronJobConfig{saved}, false); err != nil {
		klog.ErrorS(err, "Cron configuration saved; local application deferred", "job", name)
	}
	return nil
}

// getCurrentJobConfigFromDB retrieves current job configuration from database with row-level lock
func (cm *CronJobManager) getCurrentJobConfigFromDB(tx *gorm.DB, name string) (*model.CronJobConfig, error) {
	cur := &model.CronJobConfig{}
	if txErr := tx.
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Model(cur).
		Where(query.CronJobConfig.Name.Eq(name)).
		First(cur).Error; txErr != nil {
		err := fmt.Errorf("CronJobManager.getCurrentJobConfigFromDB failed: %w", txErr)
		klog.Error(err)
		return nil, err
	}
	return cur, nil
}

// prepareUpdateConfig creates update configuration
func (cm *CronJobManager) prepareUpdateConfig(
	cur *model.CronJobConfig,
	jobType *model.CronJobType,
	spec *string,
	status *model.CronJobConfigStatus,
	config *string,
) *model.CronJobConfig {
	update := &model.CronJobConfig{
		Name:   cur.Name,
		Type:   cur.Type,
		Spec:   cur.Spec,
		Config: cur.Config,
		Status: cur.Status,
	}
	if jobType != nil {
		update.Type = *jobType
	}
	if spec != nil && *spec != "" {
		update.Spec = *spec
	}
	if status != nil {
		update.Status = *status
	}
	if config != nil && *config != "" {
		update.Config = datatypes.JSON(*config)
	}
	if update.Type == model.CronJobTypeCleanerFunc && update.Status == model.CronJobConfigStatusRunning {
		update.Status = model.CronJobConfigStatusIdle
	}
	return update
}

// saveJobConfig persists the update; EntryID stays zero so that gorm leaves the column alone
func (cm *CronJobManager) saveJobConfig(tx *gorm.DB, cur, update *model.CronJobConfig) error {
	if err := tx.Model(cur).Where(query.CronJobConfig.Name.Eq(cur.Name)).Updates(update).Error; err != nil {
		err := fmt.Errorf("DB failed to update cron job config for job %s: %w", cur.Name, err)
		klog.Error(err)
		return err
	}
	return nil
}

// SyncCronJob synchronizes cron jobs from database and starts the scheduler
func (cm *CronJobManager) SyncCronJob() {
	ctx := cm.executionContext()
	cm.cronMutex.Lock()
	if ctx.Err() != nil {
		cm.cronMutex.Unlock()
		return
	}
	cm.scheduling = true
	cm.cronMutex.Unlock()
	// This is a one-time legacy compatibility write, not part of polling.
	legacyCtx, cancel := context.WithTimeout(ctx, legacyStatusTimeout)
	err := query.Q.DB().WithContext(legacyCtx).Model(&model.CronJobConfig{}).
		Where("type = ? AND status = ?", model.CronJobTypeCleanerFunc, model.CronJobConfigStatusRunning).
		Update("status", model.CronJobConfigStatusIdle).Error
	cancel()
	if err != nil && ctx.Err() == nil {
		klog.ErrorS(err, "Could not normalize legacy cleanup status")
	}
	if err := cm.reconcileCron(ctx); err != nil && ctx.Err() == nil {
		klog.ErrorS(err, "Could not load cron configurations")
	}
	cm.cronMutex.Lock()
	defer cm.cronMutex.Unlock()
	if cm.scheduling && ctx.Err() == nil {
		cm.cron.Start()
	}
}

// StopCron stops the cron scheduler
func (cm *CronJobManager) StopCron() {
	cm.stopCron(cronStopTimeout)
}

func (cm *CronJobManager) stopCron(timeout time.Duration) {
	cm.cronMutex.Lock()
	cm.scheduling = false
	cm.runCancel()
	stopped := cm.cron.Stop()
	cm.cronMutex.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-stopped.Done():
		klog.Info("cron scheduler and running callbacks stopped")
	case <-timer.C:
		klog.Warning("timed out waiting for cron callbacks to stop; backend shutdown will continue")
	}
}
