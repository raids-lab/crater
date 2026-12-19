package reclaim

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

const reclaimedDownloadMessage = "Stored files reclaimed by a platform administrator."

// ErrCleanupExecuting means the storage server still owns the cleanup operation.
var ErrCleanupExecuting = errors.New("storage cleanup is currently executing")

func tryCleanupExecutionLock(tx *gorm.DB, id uint) (bool, error) {
	if tx.Name() != postgresDialect {
		return true, nil
	}
	var acquired bool
	err := tx.Raw("SELECT pg_try_advisory_xact_lock(hashtextextended(current_schema()::text || ?, 0))",
		fmt.Sprintf(":crater:data-reclaim:%d", id)).Scan(&acquired).Error
	return acquired, err
}

// WithCleanupExecution keeps cancellation out until the storage call has
// stopped touching the directory and finished writing its result.
func WithCleanupExecution(ctx context.Context, id uint, run func()) error {
	db := query.GetDB()
	if db.Name() != postgresDialect {
		run()
		return nil
	}
	return db.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
		acquired, err := tryCleanupExecutionLock(tx.WithContext(ctx), id)
		if err != nil {
			return err
		}
		if !acquired {
			return ErrCleanupExecuting
		}
		run()
		return nil
	})
}

func markCancelled(op *model.DataReclaimOperation, reason string) {
	op.State = model.DataReclaimCancelled
	op.Reason = reason
	op.NextAttemptAt = time.Time{}
}

func cancelOperation(tx *gorm.DB, row *model.Dataset, reason string) error {
	op := row.ReclaimInfo.Data().Operation
	acquired, err := tryCleanupExecutionLock(tx, row.ID)
	if err != nil {
		return err
	}
	if !acquired {
		return ErrCleanupExecuting
	}

	if op.DirectoryIdentity != "" {
		op.State = model.DataReclaimFailed
		op.Reason = reason
	} else {
		markCancelled(op, reason)
	}
	return saveOperation(tx, row)
}
