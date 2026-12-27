package reclaim

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/storagequota"
)

func (service *Service) NeedLeaderElection() bool { return true }

func reclaimStorageClient() *storagequota.Client {
	cfg := settings.Load()
	serverURL := cfg.Storage.Reclaim.StorageServerURL
	if serverURL == "" {
		serverURL = fmt.Sprintf("http://webdav-service.%s.svc:7320", cfg.Namespaces.Job)
	}
	return storagequota.NewClient(serverURL, cfg.Auth.Token.AccessTokenSecret)
}

func (service *Service) Start(ctx context.Context) error {
	if !Enabled() {
		return nil
	}
	client := reclaimStorageClient()
	ready := false
	for ctx.Err() == nil {
		var runErr error
		if !ready {
			runErr = service.initializeIdleBaseline(ctx)
			if runErr == nil {
				service.refreshTemporaryUses(ctx, nil)
				ready = true
				go service.watchLifecycle(ctx)
			}
		}
		if ready {
			runErr = service.processBatch(ctx, client)
		}
		var deadline *time.Time
		if runErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			klog.Warningf("Idle data reclaim: %v", runErr)
			retryAt := time.Now().Add(reclaimRetryDelay)
			deadline = &retryAt
		} else {
			var err error
			deadline, err = nextReclaimAttempt(query.GetDB().WithContext(ctx), storageKey())
			if err != nil {
				klog.Warningf("Could not load the next reclaim attempt: %v", err)
				retryAt := time.Now().Add(reclaimRetryDelay)
				deadline = &retryAt
			}
		}
		if !waitForReclaim(ctx, service.wake, deadline) {
			return nil
		}
	}
	return nil
}

// 队列为空时只等待通知，有待重试任务时才创建一次性定时器。
func waitForReclaim(ctx context.Context, wake <-chan struct{}, deadline *time.Time) bool {
	var timer *time.Timer
	var elapsed <-chan time.Time
	if deadline != nil {
		timer = time.NewTimer(time.Until(*deadline))
		defer timer.Stop()
		elapsed = timer.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-wake:
	case <-elapsed:
	}
	return true
}

func nextReclaimAttempt(db *gorm.DB, key string) (*time.Time, error) {
	var next struct{ At *time.Time }
	err := reclaimOperations(db, key).
		Where(operation+"->>'state' IN ?", []model.DataReclaimState{model.DataReclaimQueued, model.DataReclaimDeleting}).
		Select("MIN(CAST(" + operation + "->>'nextAttemptAt' AS timestamptz)) AS at").Scan(&next).Error
	return next.At, err
}

func (service *Service) processBatch(ctx context.Context, client *storagequota.Client) error {
	now := time.Now().UTC()
	db := query.GetDB().WithContext(ctx)
	var first model.Dataset
	err := reclaimOperations(db, storageKey()).Where(operation+"->>'state' IN ?", []model.DataReclaimState{
		model.DataReclaimQueued, model.DataReclaimDeleting,
	}).Where("CAST("+operation+"->>'nextAttemptAt' AS timestamptz) <= ?", now).
		Order(operation + "->>'batchId'").Order("id").First(&first).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	batchID := first.ReclaimInfo.Data().Operation.BatchID
	var rows []model.Dataset
	if err := reclaimOperations(db, storageKey()).Where(operation+"->>'batchId' = ?", batchID).
		Where(operation+"->>'state' IN ?", []model.DataReclaimState{model.DataReclaimQueued, model.DataReclaimDeleting}).
		Where("CAST("+operation+"->>'nextAttemptAt' AS timestamptz) <= ?", now).Order("id").Find(&rows).Error; err != nil {
		return err
	}

	service.refreshBatchTemporaryUses(ctx, rows)
	observed, scanErr := service.batchSnapshot(ctx)
	for i := range rows {
		row := &rows[i]
		retryAt, err := prepareItem(ctx, row.ID, batchID, observed, scanErr)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if retryAt.IsZero() {
			continue
		}
		if err := client.Reclaim(ctx, row.ID, batchID); err != nil && ctx.Err() == nil {
			if !errors.Is(err, storagequota.ErrReclaimBusy) {
				klog.Warningf("Idle data reclaim batch %s item %d: %v", batchID, row.ID, err)
			}
			if saveErr := rememberRequestFailure(ctx, row.ID, batchID, retryAt, err); saveErr != nil &&
				!errors.Is(saveErr, gorm.ErrRecordNotFound) {
				klog.Warningf("Could not record reclaim failure for batch %s item %d: %v", batchID, row.ID, saveErr)
			}
		}
	}
	return scanErr
}

// A nonzero result identifies the storage request attempt reserved by this transaction.
func prepareItem(ctx context.Context, id uint, batchID string, observed *snapshot, scanErr error) (time.Time, error) {
	var retryAt time.Time
	err := withItem(ctx, id, batchID, []model.DataReclaimState{model.DataReclaimQueued, model.DataReclaimDeleting},
		func(tx *gorm.DB, row *model.Dataset, related []model.Dataset) error {
			op := row.ReclaimInfo.Data().Operation
			now := time.Now().UTC()
			if op.NextAttemptAt.After(now) {
				return nil
			}
			if scanErr != nil {
				op.Attempts++
				op.Reason = "Could not verify workload mounts."
				if op.Attempts >= maxCleanupAttempts {
					op.State = model.DataReclaimFailed
				}
				op.NextAttemptAt = now.Add(reclaimRetryDelay)
				return saveOperation(tx, row)
			}
			if op.State == model.DataReclaimQueued {
				if err := beginDeletion(tx, row, related, observed, now); err != nil {
					return err
				}
				if op.State != model.DataReclaimDeleting {
					return nil
				}
			} else {
				blocked, err := hasActiveDownloads(tx, op.Path)
				if err != nil {
					return err
				}
				if observed.paths.overlaps(op.Path) {
					recordObservedMounts(row, op.Path, observed, now)
					return cancelOperation(tx, row, "overlapping storage use is still active")
				}
				if blocked || hasStorageUses(related) {
					return cancelOperation(tx, row, "overlapping storage use is still active")
				}
			}
			if op.Attempts >= maxCleanupAttempts {
				op.State = model.DataReclaimFailed
				if op.Reason == "" {
					op.Reason = "storage service did not confirm cleanup; retry to verify or continue"
				}
				return saveOperation(tx, row)
			}
			op.Attempts++
			op.NextAttemptAt = now.Add(time.Minute)
			op.Reason = ""
			retryAt = op.NextAttemptAt
			return saveOperation(tx, row)
		},
	)
	return retryAt, err
}

func rememberRequestFailure(ctx context.Context, id uint, batchID string, retryAt time.Time, failure error) error {
	return withItem(ctx, id, batchID, []model.DataReclaimState{model.DataReclaimDeleting},
		func(tx *gorm.DB, row *model.Dataset, _ []model.Dataset) error {
			op := row.ReclaimInfo.Data().Operation
			if !recordRequestFailure(op, retryAt, failure, time.Now().UTC()) {
				return nil
			}
			return saveOperation(tx, row)
		},
	)
}

func recordRequestFailure(op *model.DataReclaimOperation, retryAt time.Time, failure error, now time.Time) bool {
	// Keep a more specific removal error already recorded by storage-server.
	if !op.NextAttemptAt.Equal(retryAt) || op.Reason != "" {
		return false
	}
	if errors.Is(failure, storagequota.ErrReclaimBusy) {
		op.Attempts--
		op.NextAttemptAt = now.Add(reclaimRetryDelay)
		op.Reason = "Waiting for the storage cleanup lock."
	} else {
		op.Reason = storagequota.ReclaimFailureReason(failure)
	}
	return true
}

func hasActiveDownloads(tx *gorm.DB, relative string) (bool, error) {
	var count int64
	err := matchingActiveDownloads(tx, []string{relative}).Count(&count).Error
	return count != 0, err
}

func hasStorageUses(rows []model.Dataset) bool {
	for i := range rows {
		if len(rows[i].ReclaimInfo.Data().Uses) != 0 {
			return true
		}
	}
	return false
}

func beginDeletion(tx *gorm.DB, item *model.Dataset, related []model.Dataset, observed *snapshot, now time.Time) error {
	op := item.ReclaimInfo.Data().Operation
	skip := func(reason string) error {
		op.State = model.DataReclaimSkipped
		op.Reason = reason
		return saveOperation(tx, item)
	}
	path, err := datasetStoragePath(item.URL)
	if err != nil || path != op.Path || !item.UpdatedAt.Equal(op.RevisionTime) {
		return skip("resource changed after confirmation")
	}
	if observed.paths.overlaps(op.Path) {
		recordObservedMounts(item, op.Path, observed, now)
		return cancelOperation(tx, item, "resource is in use")
	}
	if hasStorageUses(related) {
		return cancelOperation(tx, item, "resource is in use")
	}
	active, err := hasActiveDownloads(tx, op.Path)
	if err != nil {
		return err
	}
	if active {
		return cancelOperation(tx, item, "an overlapping download is active")
	}
	data, err := catalogForRows(tx, related)
	if err != nil {
		return err
	}
	candidate := data.candidates[op.Path]
	if !candidate.matchesOperation(item.ID, op, now) || data.blocked.overlaps(op.Path) {
		return skip("resource changed or is in use")
	}

	op.State = model.DataReclaimDeleting
	return nil
}

func invalidateReclaimDownloads(tx *gorm.DB, relative string) error {
	return matchingDownloads(tx, []string{relative}).Where("status = ?", model.ModelDownloadStatusReady).
		Updates(map[string]any{
			"status":   model.ModelDownloadStatusFailed,
			"job_name": "", // Detach the completed Job so stale events cannot restore Ready.
			"message":  reclaimedDownloadMessage,
		}).Error
}

func (candidate *Candidate) matchesOperation(id uint, op *model.DataReclaimOperation, now time.Time) bool {
	return candidate != nil && candidate.DatasetID == id &&
		(op.ResourceVersion == "" || candidate.Version == op.ResourceVersion) &&
		!candidate.IdleSince.IsZero() && !candidate.IdleSince.After(now.AddDate(0, 0, -op.IdleDays))
}

func recordObservedMounts(item *model.Dataset, relative string, observed *snapshot, now time.Time) {
	info := item.ReclaimInfo.Data()
	for ref, paths := range observed.mounts {
		if paths.overlaps(relative) {
			info.Uses = addSnapshotUse(info.Uses, ref, now)
		}
	}
	item.ReclaimIdleSince = nil
	if len(info.Uses) == 0 {
		item.ReclaimIdleSince = &now
	}
	setReclaimInfo(item, &info)
}

func (service *Service) Retry(ctx context.Context, batchID string, id, userID uint) error {
	if !Enabled() {
		return bizerr.Conflict.ResourceStatusError.New("Idle data reclaim is disabled.")
	}
	err := withItem(ctx, id, batchID, []model.DataReclaimState{model.DataReclaimFailed},
		func(tx *gorm.DB, row *model.Dataset, _ []model.Dataset) error {
			op := row.ReclaimInfo.Data().Operation
			op.State = model.DataReclaimDeleting
			if op.DirectoryIdentity == "" {
				op.State = model.DataReclaimQueued
			}
			op.UserID = userID
			op.Attempts = 0
			op.NextAttemptAt = time.Now().UTC()
			op.Reason = ""
			return saveOperation(tx, row)
		},
	)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return bizerr.Conflict.ResourceStatusError.New("This item is not awaiting retry.")
	}
	if err == nil {
		service.signalWorker()
	}
	return err
}

func ItemForDeletion(ctx context.Context, id uint, batchID string) (model.Dataset, error) {
	if storageKey() == "" {
		return model.Dataset{}, fmt.Errorf("idle data reclaim storage is not configured")
	}
	return findOperation(query.Q.DB().WithContext(ctx), storageKey(), batchID, id, model.DataReclaimDeleting)
}

func withItem(ctx context.Context, id uint, batchID string, states []model.DataReclaimState,
	apply func(*gorm.DB, *model.Dataset, []model.Dataset) error,
) error {
	return query.Q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := findOperation(tx, storageKey(), batchID, id, states...)
		if err != nil {
			return err
		}
		relative := current.ReclaimInfo.Data().Operation.Path
		rows, err := lockDatasets(tx, []string{relative})
		if err != nil {
			return err
		}
		current, err = findOperation(tx, storageKey(), batchID, id, states...)
		if err != nil {
			return err
		}
		for i := range rows {
			if rows[i].ID == id {
				// Use the same JSON value for validation, mutation, and the write.
				row := &rows[i]
				before := row.ReclaimInfo.Data().Operation.State
				if err := apply(tx, row, rows); err != nil {
					return err
				}
				return logReclaimResult(tx, row, before)
			}
		}
		return fmt.Errorf("dataset path changed during the reclaim operation")
	})
}

func SaveDirectoryIdentity(ctx context.Context, item *model.Dataset, identity string) error {
	op := item.ReclaimInfo.Data().Operation
	return withItem(ctx, item.ID, op.BatchID, protectedStates,
		func(tx *gorm.DB, current *model.Dataset, _ []model.Dataset) error {
			info := current.ReclaimInfo.Data().Operation
			if info.DirectoryIdentity != "" {
				return fmt.Errorf("reclaim item changed before directory validation")
			}
			if err := invalidateReclaimDownloads(tx, info.Path); err != nil {
				return err
			}
			info.DirectoryIdentity = identity
			return saveOperation(tx, current)
		},
	)
}

func FailDeletion(ctx context.Context, item *model.Dataset, reason string, targetChanged bool) error {
	op := item.ReclaimInfo.Data().Operation
	return withItem(ctx, item.ID, op.BatchID, protectedStates,
		func(tx *gorm.DB, current *model.Dataset, _ []model.Dataset) error {
			info := current.ReclaimInfo.Data().Operation
			// Storage already holds the execution lock. Only the locked row knows
			// whether SaveDirectoryIdentity committed before this failure.
			if targetChanged && info.DirectoryIdentity == "" {
				markCancelled(info, reason)
				return saveOperation(tx, current)
			}
			info.Reason = reason
			if targetChanged || info.Attempts >= maxCleanupAttempts {
				info.State = model.DataReclaimFailed
			}
			return saveOperation(tx, current)
		},
	)
}

func FinishDeletion(ctx context.Context, item *model.Dataset) error {
	op := item.ReclaimInfo.Data().Operation
	return withItem(ctx, item.ID, op.BatchID, protectedStates,
		func(tx *gorm.DB, current *model.Dataset, rows []model.Dataset) error {
			if err := invalidateReclaimDownloads(tx, op.Path); err != nil {
				return err
			}
			var ids []uint
			for i := range rows {
				row := &rows[i]
				relative, err := datasetStoragePath(row.URL)
				if err == nil && relative == op.Path && row.Type == current.Type {
					ids = append(ids, row.ID)
				}
			}
			if len(ids) != 0 {
				for _, record := range []any{&model.UserDataset{}, &model.AccountDataset{}} {
					if err := tx.Where("dataset_id IN ?", ids).Delete(record).Error; err != nil {
						return err
					}
				}
				if err := tx.Where("id IN ?", ids).Delete(&model.Dataset{}).Error; err != nil {
					return err
				}
			}
			info := current.ReclaimInfo.Data().Operation
			info.State = model.DataReclaimDeleted
			info.Reason = ""
			now := time.Now().UTC()
			info.ReclaimedAt = &now
			return saveOperation(tx, current)
		},
	)
}
