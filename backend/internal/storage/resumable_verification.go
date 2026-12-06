package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

func requestUploadVerification(db *gorm.DB, id, userID uint) (session model.FileUploadSession, err error) {
	err = db.Transaction(func(tx *gorm.DB) error {
		// A repeated request skips the row a worker is verifying and reads its committed state.
		update := tx.Model(&model.FileUploadSession{}).
			Where("id = ? AND user_id = ? AND status = ? AND confirmed_bytes = size_bytes AND lease_until > ?",
				id, userID, model.FileUploadSessionUploading, time.Now()).
			Updates(map[string]any{"status": model.FileUploadSessionVerifying, "lease_until": nil, "failure_reason": ""})
		if update.Error != nil {
			return bizerr.Internal.DatabaseError.Wrap(update.Error, "queue upload verification")
		}
		var loadErr error
		session, loadErr = loadResumableUpload(tx, id, userID)
		if loadErr != nil {
			return loadErr
		}
		if update.RowsAffected == 1 {
			return recordResumableEvent(tx, &session, model.FileUploadVerifying)
		}
		if session.Status == model.FileUploadSessionCompleted || session.Status == model.FileUploadSessionVerifying {
			return nil
		}
		if err := requireResumableUploadSlot(&session); err != nil {
			return err
		}
		return bizerr.Conflict.ResourceStatusError.New("upload the remaining bytes before checking the file")
	})
	return session, err
}

// RunUploadVerifications runs one file at a time per storage replica. A child
// process bounds blocking filesystem calls that cannot be interrupted by Context.
func RunUploadVerifications() {
	db := query.GetDB()
	for {
		processed, err := verifyNextUpload(db, runVerificationProcess)
		if err != nil {
			klog.Errorf("process upload verification: %v", err)
		}
		if !processed || err != nil {
			time.Sleep(2 * time.Second)
		}
	}
}

const verifyStartupLease = 2 * time.Minute

func verifyNextUpload(db *gorm.DB, run func(*gorm.DB, uint, string) error) (bool, error) {
	var session model.FileUploadSession
	err := db.Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ? AND verification_attempt = ''", model.FileUploadSessionVerifying).
			Order("updated_at, id").Limit(1).Find(&session)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		session.VerificationAttempt = rand.Text()
		return tx.Model(&session).Updates(map[string]any{"verification_attempt": session.VerificationAttempt,
			"verify_until": time.Now().Add(verifyStartupLease)}).Error
	})
	if err != nil || session.ID == 0 {
		return false, err
	}
	start := time.Now()
	if err := run(db, session.ID, session.VerificationAttempt); err != nil {
		kind := model.FileUploadPublishFailed
		if errors.Is(err, context.DeadlineExceeded) {
			kind = model.FileUploadVerificationTimedOut
		}
		klog.Errorf("upload verification %d ended after %s: %v", session.ID, time.Since(start), err)
		claim := db.Where("id = ? AND verification_attempt = ?", session.ID, session.VerificationAttempt)
		if err := releaseVerificationClaims(claim, kind); err != nil {
			return true, err
		}
	}
	klog.Infof("upload verification %d returned after %s", session.ID, time.Since(start))
	return true, WakeResumableUploadQueue(db)
}

func runVerificationProcess(_ *gorm.DB, id uint, attempt string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), config.GetConfig().UploadVerificationTimeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "verify-upload", strconv.FormatUint(uint64(id), 10), attempt)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		// CommandContext kills the child. If the kernel hasn't returned from IO
		// yet, its row remains locked and recovery skips it. Other jobs can run.
		return ctx.Err()
	case err := <-done:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
}

// Recover workers lost during startup or a pod restart. An active child holds
// only its own session row; it cannot publish after another attempt claims it.
func releaseVerificationClaims(db *gorm.DB, kind model.FileUploadEventKind) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var sessions []model.FileUploadSession
		if err := tx.Where("status = ? AND verification_attempt <> ''", model.FileUploadSessionVerifying).
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Find(&sessions).Error; err != nil {
			return err
		}
		for i := range sessions {
			s := &sessions[i]
			if err := tx.Session(&gorm.Session{NewDB: true}).Model(s).Updates(map[string]any{
				"status": model.FileUploadSessionWaiting, "verification_attempt": "", "verify_until": nil, "failure_reason": kind,
			}).Error; err != nil {
				return err
			}
			if err := recordResumableEvent(tx.Session(&gorm.Session{NewDB: true}), s, kind); err != nil {
				return err
			}
		}
		return nil
	})
}

// VerifyUploadClaim is the one-shot storage-server worker entry point.
func VerifyUploadClaim(db *gorm.DB, id uint, attempt string) error {
	if !validStageKey(attempt) {
		return errors.New("invalid verification attempt")
	}
	ctx, cancel := context.WithTimeout(context.Background(), config.GetConfig().UploadVerificationTimeout())
	defer cancel()
	var session model.FileUploadSession
	// Keep the ownership lock until the file operation actually returns or the process exits.
	err := db.Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND verification_attempt = ? AND status = ?", id, attempt, model.FileUploadSessionVerifying).Limit(1).Find(&session)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		kind := model.FileUploadTransferComplete
		session.Status = model.FileUploadSessionCompleted
		if verifyErr := verifyAndPublishResumableUpload(ctx, tx, &session); verifyErr != nil {
			session.Status = model.FileUploadSessionWaiting
			kind = model.FileUploadPublishFailed
			if ctx.Err() != nil {
				kind = model.FileUploadVerificationTimedOut
			}
			if errors.Is(verifyErr, errResumableIntegrity) {
				if err := reclaimResumablePublishStage(tx, &session); err != nil {
					return err
				}
				if err := removeResumableStage(&session); err != nil {
					return err
				}
				session.ConfirmedBytes, session.StageReservedBytes = 0, 0
				session.LastProgressAt, session.StageReservedAt = nil, nil
				kind = model.FileUploadIntegrityFailed
			}
			session.FailureReason = kind
			klog.Errorf("verify or publish upload session %d: %v", id, verifyErr)
		}
		session.VerificationAttempt, session.VerifyUntil = "", nil
		if err := recordResumableEvent(tx, &session, kind); err != nil {
			return err
		}
		return tx.Model(&session).Select("status", "confirmed_bytes", "updated_at", "verification_attempt", "verify_until", "failure_reason",
			"last_progress_at", "stage_reserved_bytes", "stage_reserved_at").Updates(&session).Error
	})
	if err != nil || session.ID == 0 || session.Status != model.FileUploadSessionCompleted {
		return err
	}
	// Keep the source available for an idempotent retry if the publishing
	// transaction rolls back. Release its reservation only after unlink succeeds.
	if err := removeResumableStage(&session); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&session, id).Error; err != nil {
			return err
		}
		return clearPublishedReservation(tx, &session)
	})
}
