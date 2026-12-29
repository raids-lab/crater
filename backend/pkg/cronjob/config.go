package cronjob

import (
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

const cronStopTimeout = 10 * time.Second

// buildEntry validates the spec and builds the callback without touching the scheduler
func (cm *CronJobManager) buildEntry(
	jobName string,
	jobSpec string,
	jobType model.CronJobType,
	jobConfig datatypes.JSON,
) (cron.Schedule, cron.FuncJob, error) {
	schedule, err := cron.ParseStandard(jobSpec)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid cron spec %q for job %s: %w", jobSpec, jobName, err)
	}
	f, err := cm.newCronJobFunc(jobName, jobType, jobConfig)
	if err != nil {
		return nil, nil, err
	}
	return schedule, f, nil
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

// newCronJobFunc creates the appropriate cron job function based on job name
func (cm *CronJobManager) newCronJobFunc(jobName string, jobType model.CronJobType, jobConfig datatypes.JSON) (cron.FuncJob, error) {
	switch jobType {
	case model.CronJobTypeCleanerFunc:
		_, err := cleaner.GetCleanerFunc(jobName, cm.cleanerClients, jobConfig, false)
		if err != nil {
			err := fmt.Errorf("newCronJobFunc failed to get cleaner func: %w", err)
			klog.Error(err)
			return nil, err
		}
		return func() { cm.runScheduledCleanup(jobName) }, nil
	case model.CronJobTypePatrolFunc:
		f, err := patrol.GetPatrolFunc(jobName, cm.patrolClients, jobConfig)
		if err != nil {
			err := fmt.Errorf("newCronJobFunc failed to get patrol func: %w", err)
			klog.Error(err)
			return nil, err
		}
		return func() { cm.runScheduledPatrol(jobName, f) }, nil
	default:
		return nil, fmt.Errorf("unsupported cron job type: %s", jobType)
	}
}

// UpdateJobConfig updates the configuration of an existing cron job
func (cm *CronJobManager) UpdateJobConfig(
	_ *gin.Context,
	name string,
	jobType *model.CronJobType,
	spec *string,
	status *model.CronJobConfigStatus,
	config *string,
) error {
	cm.cronMutex.Lock()
	defer cm.cronMutex.Unlock()

	var (
		schedule cron.Schedule
		f        cron.FuncJob
		suspend  bool
	)

	err := query.GetDB().Transaction(func(tx *gorm.DB) error {
		cur, err := cm.getCurrentJobConfigFromDB(tx, name)
		if err != nil {
			return err
		}

		update := cm.prepareUpdateConfig(cur, jobType, spec, status, config)
		suspend = update.IsSuspended()
		if !suspend {
			if schedule, f, err = cm.buildEntry(name, update.Spec, update.Type, update.Config); err != nil {
				klog.Error(err)
				return err
			}
			if status != nil || update.Status == model.CronJobConfigStatusUnknown {
				update.Status = model.CronJobConfigStatusIdle
			}
		}
		return cm.saveJobConfig(tx, cur, update)
	})
	if err != nil {
		return err
	}
	// A replica without leadership only writes the database; the leader picks the change up when it syncs
	if !cm.scheduling {
		return nil
	}

	// The scheduler is only touched after the commit, and neither call can fail, so it cannot diverge from the database
	if suspend {
		cm.removeEntry(name)
	} else {
		cm.replaceEntry(name, schedule, f)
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
	cm.cronMutex.Lock()
	defer cm.cronMutex.Unlock()
	db := query.Q.DB().WithContext(cm.runContext)
	cm.scheduling = true
	// Start only after all saved schedules have been registered. Execution status
	// belongs to the worker holding the task lock, including during handoff.
	defer cm.cron.Start()

	var configs []*model.CronJobConfig
	if err := db.Where(query.CronJobConfig.Status.Neq(string(model.CronJobConfigStatusSuspended))).Find(&configs).Error; err != nil {
		klog.Errorf("CronJobManager.SyncCronJob: failed to load cron job configs: %v", err)
		return
	}
	klog.Infof("CronJobManager.SyncCronJob: loaded %d non-suspended cron jobs from database", len(configs))

	// Cleanup uses execution locks instead of this legacy execution status.
	// Preserve its startup normalization without resetting an active patrol.
	if err := db.Model(&model.CronJobConfig{}).
		Where("type = ? AND status = ?", model.CronJobTypeCleanerFunc, model.CronJobConfigStatusRunning).
		Update("status", model.CronJobConfigStatusIdle).Error; err != nil {
		klog.ErrorS(err, "Could not normalize legacy cleanup status")
	}

	scheduled := 0
	for _, conf := range configs {
		schedule, f, err := cm.buildEntry(conf.Name, conf.Spec, conf.Type, conf.Config)
		if err != nil {
			klog.Errorf("CronJobManager.SyncCronJob: failed to add cron job %s with spec %s: %v", conf.Name, conf.Spec, err)
			continue
		}
		cm.replaceEntry(conf.Name, schedule, f)
		scheduled++
	}

	klog.Infof("CronJobManager.SyncCronJob: scheduled %d cron jobs", scheduled)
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
