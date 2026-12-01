package storage

import (
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

func requestUploadVerification(db *gorm.DB, id, userID uint) (session model.FileUploadSession, err error) {
	err = db.Transaction(func(tx *gorm.DB) error {
		if lockErr := lockResumableQueue(tx); lockErr != nil {
			return lockErr
		}
		// A repeated request skips the row a worker is verifying and reads its committed state.
		update := tx.Model(&model.FileUploadSession{}).
			Where("id = ? AND user_id = ? AND status = ? AND confirmed_bytes = size_bytes AND lease_until > ?",
				id, userID, model.FileUploadSessionUploading, time.Now()).
			Updates(map[string]any{"status": model.FileUploadSessionVerifying, "lease_until": nil})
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

// RunUploadVerifications resumes committed requests on startup, independently of the browser connection.
func RunUploadVerifications() {
	db := query.GetDB()
	for {
		processed, err := verifyNextUpload(db)
		if err != nil {
			klog.Errorf("process upload verification: %v", err)
		}
		if !processed || err != nil {
			time.Sleep(2 * time.Second)
		}
	}
}

func verifyNextUpload(db *gorm.DB) (bool, error) {
	var session model.FileUploadSession
	err := db.Transaction(func(tx *gorm.DB) error {
		// Other storage replicas skip work already claimed. A restart releases the lock for retry.
		result := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ?", model.FileUploadSessionVerifying).Order("updated_at, id").Limit(1).Find(&session)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		kind := model.FileUploadTransferComplete
		session.Status = model.FileUploadSessionCompleted
		if verifyErr := verifyAndPublishResumableUpload(tx, &session); verifyErr != nil {
			session.Status = model.FileUploadSessionWaiting
			if errors.Is(verifyErr, errResumableIntegrity) {
				session.ConfirmedBytes = 0
				kind = model.FileUploadIntegrityFailed
			} else {
				kind = model.FileUploadPublishFailed
				klog.Errorf("publish upload session %d: %v", session.ID, verifyErr)
			}
		}
		if err := recordResumableEvent(tx, &session, kind); err != nil {
			return err
		}
		return tx.Model(&session).Select("status", "confirmed_bytes", "updated_at").Updates(&session).Error
	})
	if err != nil || session.ID == 0 {
		return false, err
	}
	if session.Status == model.FileUploadSessionCompleted {
		if err := removeResumableStage(&session); err != nil {
			klog.Errorf("remove staging files for upload session %d: %v", session.ID, err)
		}
	}
	return true, WakeResumableUploadQueue(db)
}
