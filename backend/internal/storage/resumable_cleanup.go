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

const (
	resumableUploadRetention = 24 * time.Hour
	cleanupBatchSize         = 64
)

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
			if err := cleanupStaleResumableStages(query.GetDB(), time.Now().Add(-resumableUploadRetention)); err != nil {
				klog.Errorf("clean up stale upload stages: %v", err)
			}
			cleanup.Reset(time.Hour)
		case <-leases.C:
			db := query.GetDB()
			if err := releaseVerificationClaims(db.Where("verify_until <= ?", time.Now()), model.FileUploadVerificationTimedOut); err != nil {
				klog.Errorf("recover abandoned upload verification: %v", err)
			}
			if err := WakeResumableUploadQueue(query.GetDB()); err != nil {
				klog.Errorf("reconcile upload leases: %v", err)
			}
		}
	}
}

const uploadRetentionClock = "COALESCE(last_progress_at, stage_reserved_at, created_at)"

func cleanupStaleResumableStages(db *gorm.DB, cutoff time.Time) error {
	// A disconnect can leave a committed reservation before the first file is created.
	var reservations []model.FileUploadSession
	const abandoned = "stage_reserved_bytes > 0 AND (status = ? OR (confirmed_bytes = 0 AND " + uploadRetentionClock + " < ?))"
	err := db.Select("id", "staging_key").Where(abandoned, model.FileUploadSessionCompleted, cutoff).
		FindInBatches(&reservations, cleanupBatchSize, func(_ *gorm.DB, _ int) error {
			for i := range reservations {
				if err := cleanStaleResumableStage(db, resumableStageName(&reservations[i]), cutoff); err != nil {
					return err
				}
			}
			return nil
		}).Error
	if err != nil {
		return err
	}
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
	for {
		entries, readErr := directory.ReadDir(cleanupBatchSize)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if err == nil && info.ModTime().Before(cutoff) {
				if err := cleanStaleResumableStage(db, entry.Name(), cutoff); err != nil {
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

func cleanStaleResumableStage(db *gorm.DB, name string, cutoff time.Time) error {
	rawID, key, _ := strings.Cut(name, "-")
	id, err := strconv.ParseUint(rawID, 10, strconv.IntSize)
	if err != nil || !validStageKey(key) {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var session model.FileUploadSession
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("id = ? AND staging_key = ? AND (status = ? OR "+uploadRetentionClock+" < ?)", id, key, model.FileUploadSessionCompleted, cutoff).
			Take(&session).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if session.Status == model.FileUploadSessionVerifying {
			return nil
		}
		if session.Status != model.FileUploadSessionCompleted && session.ConfirmedBytes > 0 && session.ConfirmedBytes == session.SizeBytes {
			if err := reclaimResumablePublishStage(tx, &session); err != nil {
				return err
			}
		}
		if err := removeResumableStage(&session); err != nil {
			return err
		}
		if session.Status != model.FileUploadSessionCompleted {
			if err := tx.Model(&session).Updates(map[string]any{
				"status": model.FileUploadSessionWaiting, "confirmed_bytes": 0, "lease_until": nil, "queued_at": nil,
				"last_progress_at": nil, "stage_reserved_bytes": 0, "stage_reserved_at": nil, "failure_reason": "",
			}).Error; err != nil {
				return err
			}
			return recordResumableEvent(tx, &session, model.FileUploadProgressExpired)
		}
		return clearPublishedReservation(tx, &session)
	})
}
