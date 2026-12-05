package storage

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

const resumableUploadRetention = 24 * time.Hour

// StartResumableUploadCleanup reclaims staging data after a day without progress.
// Approved sessions remain available and can restart at byte zero.
func StartResumableUploadCleanup() {
	cleanup := time.NewTimer(0)
	defer cleanup.Stop()
	leases := time.NewTicker(uploadQueueLease / 3)
	defer leases.Stop()
	for {
		select {
		case <-cleanup.C:
			if err := cleanupStaleResumableStages(time.Now().Add(-resumableUploadRetention)); err != nil {
				klog.Errorf("clean up stale upload stages: %v", err)
			}
			cleanup.Reset(time.Hour)
		case <-leases.C:
			if err := WakeResumableUploadQueue(query.GetDB()); err != nil {
				klog.Errorf("reconcile upload leases: %v", err)
			}
		}
	}
}

func cleanupStaleResumableStages(cutoff time.Time) error {
	root, err := openResumableStageRoot(false)
	if err != nil {
		return ignoreMissingUploadStage(err)
	}
	defer root.Close()
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	const batchSize = 64
	for {
		entries, readErr := directory.ReadDir(batchSize)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if err == nil && info.ModTime().Before(cutoff) {
				if err := cleanStaleResumableStage(entry.Name(), cutoff); err != nil {
					klog.Errorf("reclaim upload stage: %v", err)
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func cleanStaleResumableStage(name string, cutoff time.Time) error {
	rawID, key, _ := strings.Cut(name, "-")
	id, err := strconv.ParseUint(rawID, 10, strconv.IntSize)
	if err != nil || !validStageKey(key) {
		return nil
	}
	return query.GetDB().Transaction(func(tx *gorm.DB) error {
		var session model.FileUploadSession
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("id = ? AND staging_key = ? AND updated_at < ?", id, key, cutoff).Take(&session).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if session.Status == model.FileUploadSessionVerifying {
			return nil
		}
		if session.Status != model.FileUploadSessionCompleted {
			if err := tx.Model(&session).Updates(map[string]any{
				"status": model.FileUploadSessionWaiting, "confirmed_bytes": 0, "lease_until": nil, "queued_at": nil,
			}).Error; err != nil {
				return err
			}
			if err := recordResumableEvent(tx, &session, model.FileUploadProgressExpired); err != nil {
				return err
			}
		}
		return removeResumableStage(&session)
	})
}
