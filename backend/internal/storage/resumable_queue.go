package storage

import (
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/config"
)

// Active browser operations renew the lease. An abandoned reservation becomes
// available after this interval. A request still writing holds its row lock.
const uploadQueueLease = 30 * time.Second

func queueResumableUpload(c *gin.Context) {
	updateResumableQueueEntry(c, true)
}

func pauseResumableUpload(c *gin.Context) {
	updateResumableQueueEntry(c, false)
}

func updateResumableQueueEntry(c *gin.Context, start bool) {
	id, userID, err := resumableUploadIdentity(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	db := query.GetDB().WithContext(c.Request.Context())
	var session model.FileUploadSession
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := lockResumableQueue(tx); err != nil {
			return err
		}
		if err := releaseExpiredUploadLeases(tx, time.Now()); err != nil {
			return err
		}
		loaded, err := loadResumableUpload(tx, id, userID)
		if err != nil {
			return err
		}
		session = loaded
		if session.Status == model.FileUploadSessionCompleted || session.Status == model.FileUploadSessionVerifying {
			return nil
		}
		// Verification requests share the queue lock; a verifier never owns this transfer row.
		session, err = loadResumableUpload(tx.Clauses(clause.Locking{Strength: "UPDATE"}), id, userID)
		if err != nil {
			return err
		}
		now := time.Now()
		if err := setResumableQueueEntry(tx, &session, start, now); err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "save the upload queue entry")
		}
		if err := admitResumableUploads(tx, now); err != nil {
			return err
		}
		session, err = loadResumableUpload(tx, id, userID)
		return err
	})
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	writeResumableUploadResponse(c, &session)
}

func setResumableQueueEntry(tx *gorm.DB, session *model.FileUploadSession, start bool, now time.Time) error {
	if !start {
		if session.Status == model.FileUploadSessionWaiting {
			return nil
		}
		if err := tx.Model(session).Updates(map[string]any{
			"status": model.FileUploadSessionWaiting, "queued_at": nil, "lease_until": nil,
		}).Error; err != nil {
			return err
		}
		return recordResumableEvent(tx, session, model.FileUploadTransferPaused)
	}
	lease := now.Add(uploadQueueLease)
	if session.LeaseUntil != nil && session.LeaseUntil.After(now) &&
		(session.Status == model.FileUploadSessionQueued || session.Status == model.FileUploadSessionUploading) {
		return tx.Model(session).Update("lease_until", lease).Error
	}
	if err := tx.Model(session).Updates(map[string]any{
		"status": model.FileUploadSessionQueued, "queued_at": now, "lease_until": lease,
	}).Error; err != nil {
		return err
	}
	return recordResumableEvent(tx, session, model.FileUploadTransferQueued)
}

func lockResumableQueue(tx *gorm.DB) error {
	return bizerr.Internal.DatabaseError.Wrap(
		tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "large-file-upload-queue").Error,
		"lock the upload transfer queue")
}

// WakeResumableUploadQueue grants newly available capacity after a slot is released.
func WakeResumableUploadQueue(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockResumableQueue(tx); err != nil {
			return err
		}
		now := time.Now()
		if err := releaseExpiredUploadLeases(tx, now); err != nil {
			return err
		}
		return admitResumableUploads(tx, now)
	})
}

func admitResumableUploads(tx *gorm.DB, now time.Time) error {
	limits, err := GetLargeFileUploadLimits(tx)
	if err != nil {
		return err
	}
	userSlots := config.GetConfig().Storage.LargeFileUpload.MaxActivePerUser
	if userSlots <= 0 {
		userSlots = defaultUploadUserSlots
	}
	var active int64
	if err := tx.Model(&model.FileUploadSession{}).
		Where("status IN ?", []model.FileUploadSessionStatus{model.FileUploadSessionUploading, model.FileUploadSessionVerifying}).
		Count(&active).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "count active file uploads")
	}
	for free := limits.MaxActiveTotal - int(active); free > 0; free-- {
		admitted, err := admitNextResumableUpload(tx, userSlots, now)
		if err != nil || !admitted {
			return err
		}
	}
	return nil
}

func releaseExpiredUploadLeases(tx *gorm.DB, now time.Time) error {
	expired := tx.Model(&model.FileUploadSession{}).Select("id").
		Where("status IN ? AND (lease_until IS NULL OR lease_until <= ?)",
			[]model.FileUploadSessionStatus{model.FileUploadSessionQueued, model.FileUploadSessionUploading}, now).
		Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
	var released []model.FileUploadSession
	err := tx.Model(&released).Where("id IN (?)", expired).
		Clauses(clause.Returning{Columns: []clause.Column{{Name: "order_id"}, {Name: "confirmed_bytes"}}}).
		Updates(map[string]any{
			"status": model.FileUploadSessionWaiting, "queued_at": nil, "lease_until": nil,
		}).Error
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "release idle file upload slots")
	}
	if len(released) == 0 {
		return nil
	}
	events := make([]model.FileUploadEvent, 0, len(released))
	for i := range released {
		session := &released[i]
		events = append(events, model.FileUploadEvent{
			OrderID: session.OrderID, Kind: model.FileUploadSlotExpired, ConfirmedBytes: session.ConfirmedBytes,
		})
	}
	return bizerr.Internal.DatabaseError.Wrap(tx.Create(&events).Error, "record expired upload slots")
}

func admitNextResumableUpload(tx *gorm.DB, userSlots int, now time.Time) (bool, error) {
	busyOwners := tx.Model(&model.FileUploadSession{}).Select("user_id").
		Where("status IN ?", []model.FileUploadSessionStatus{model.FileUploadSessionUploading, model.FileUploadSessionVerifying}).
		Group("user_id").Having("COUNT(*) >= ?", userSlots)
	var next model.FileUploadSession
	err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
		Where("status = ? AND user_id NOT IN (?)", model.FileUploadSessionQueued, busyOwners).
		Order("queued_at").Order("id").Take(&next).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, bizerr.Internal.DatabaseError.Wrap(err, "find the next file upload")
	}
	err = tx.Model(&next).Updates(map[string]any{
		"status": model.FileUploadSessionUploading, "queued_at": nil, "lease_until": now.Add(uploadQueueLease),
	}).Error
	if err != nil {
		return false, bizerr.Internal.DatabaseError.Wrap(err, "reserve a slot for the next file upload")
	}
	kind := model.FileUploadTransferStarted
	if next.ConfirmedBytes > 0 {
		kind = model.FileUploadTransferResumed
	}
	return true, recordResumableEvent(tx, &next, kind)
}
