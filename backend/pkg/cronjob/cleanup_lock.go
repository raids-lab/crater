package cronjob

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

// Distinct Crater schemas in the same database have independent policy IDs.
const cleanupLockNamespace = ":crater:cleanup"

// ErrCleanupRunning indicates that a cleanup policy already holds its execution lock.
var ErrCleanupRunning = errors.New("cleanup policy is already running")

// withCleanupLock preserves the cleanup API's busy error and lock identity.
func withCleanupLock(ctx context.Context, db *gorm.DB, id uint, run func() error) error {
	err := withExecutionLock(ctx, db, cleanupLockNamespace, id, run)
	if errors.Is(err, errExecutionRunning) {
		return ErrCleanupRunning
	}
	return err
}

func loadCleanupExecutionState(ctx context.Context, db *gorm.DB, configs []*model.CronJobConfig) error {
	byKey := make(map[uint]*model.CronJobConfig)
	keys := make([]uint, 0, len(configs))
	for _, conf := range configs {
		if conf.Type == model.CronJobTypeCleanerFunc {
			byKey[conf.ID] = conf
			keys = append(keys, conf.ID)
			// A previous server version stored the transient execution status in this field.
			if conf.Status == model.CronJobConfigStatusRunning {
				conf.Status = model.CronJobConfigStatusIdle
			}
		} else {
			conf.Executing = conf.IsRunning()
		}
	}
	if len(keys) == 0 {
		return nil
	}
	var active []uint
	if err := db.WithContext(ctx).Raw(`
		SELECT objid::bigint FROM pg_locks
		WHERE locktype = 'advisory' AND granted AND objsubid = 2
		AND classid::bigint = (hashtext(current_schema()::text || ?)::bigint & 4294967295)
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		AND objid::bigint IN ?
	`, cleanupLockNamespace, keys).Scan(&active).Error; err != nil {
		return fmt.Errorf("load cleanup execution state: %w", err)
	}
	for _, key := range active {
		byKey[key].Executing = true
	}
	return nil
}
