package storage

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	defaultUserStagingGiB        = 100
	defaultTotalStagingGiB       = 1024
	bytesPerGiB            int64 = 1 << 30
)

// Reserve the whole approved file once. The reservation commits before disk IO
// and survives a disconnect or a failed chunk commit. Pausing only releases a slot.
func reserveUploadCapacity(db *gorm.DB, id, userID uint, offset int64) error {
	var capacityErr error
	err := db.Transaction(func(tx *gorm.DB) error {
		current, err := loadResumableUpload(tx.Clauses(clause.Locking{Strength: "UPDATE"}), id, userID)
		if err != nil {
			return err
		}
		if err := requireResumableUploadSlot(&current); err != nil {
			return err
		}
		if current.ConfirmedBytes != offset || offset >= current.SizeBytes {
			return bizerr.Conflict.ResourceStatusError.New("upload offset changed, reload the upload progress")
		}
		err = reserveCurrentUploadCapacity(tx, &current)
		var rejected *bizerr.BizError
		if !errors.As(err, &rejected) || rejected.Code != bizerr.Conflict.UploadStagingFull {
			return err
		}
		// Commit the pause on the same locked row before returning the capacity error.
		capacityErr = err
		return bizerr.Internal.DatabaseError.Wrap(setResumableQueueEntry(tx, &current, false, time.Now()), "release upload slot")
	})
	if err != nil {
		return err
	}
	if capacityErr != nil {
		wakeResumableUploadQueueAfterRelease(db, id)
	}
	return capacityErr
}

func reserveCurrentUploadCapacity(tx *gorm.DB, current *model.FileUploadSession) error {
	cfg := config.GetConfig().Storage.LargeFileUpload
	userLimit := stagingByteLimit(cfg.MaxStagingGiBPerUser, defaultUserStagingGiB)
	totalLimit := stagingByteLimit(cfg.MaxStagingGiBTotal, defaultTotalStagingGiB)
	// A personal reservation is released only after publication. Serialize the
	// mount reading with that release so a file cannot disappear from both totals.
	if err := lockUploadOwnerCapacity(tx, current.UserID); err != nil {
		return err
	}
	remaining, err := uploadQuotaAvailable(tx, current.UserID)
	if err != nil {
		return err
	}
	if remaining >= 0 {
		userLimit = min(userLimit, remaining)
	}
	if current.StageReservedBytes < current.SizeBytes {
		return assignUploadReservation(tx, current, userLimit, totalLimit)
	}
	if remaining < 0 {
		return nil
	}
	// Other workloads and quota changes can reduce the space available between chunks.
	var reserved int64
	if err := tx.Model(&model.FileUploadSession{}).Select("COALESCE(SUM(stage_reserved_bytes),0)").
		Where("user_id = ? AND stage_reserved_bytes > 0", current.UserID).Scan(&reserved).Error; err != nil {
		return err
	}
	if reserved > userLimit {
		return stagingCapacityError()
	}
	return nil
}

func stagingByteLimit(gib, fallback int) int64 {
	if gib <= 0 {
		gib = fallback
	}
	const maxGiB = (1<<63 - 1) / bytesPerGiB
	return min(int64(gib), maxGiB) * bytesPerGiB
}

func uploadQuotaAvailable(tx *gorm.DB, userID uint) (int64, error) {
	var user model.User
	if err := tx.Select("space").First(&user, userID).Error; err != nil {
		return 0, err
	}
	cfg := config.GetConfig()
	relative := filepath.Join(strings.Trim(cfg.Storage.Prefix.User, "/"), user.Space)
	dir, _, err := resolveStorageDirectory(relative)
	if err != nil {
		return 0, bizerr.Internal.FileSystemError.Wrap(err, "resolve personal storage quota")
	}
	quota, err := readXattrInt64(dir, cephQuotaMaxBytesXattr)
	if err != nil {
		enabled := cfg.Storage.Quota.Enabled != nil && *cfg.Storage.Quota.Enabled
		if !enabled && (errors.Is(err, syscall.ENOTSUP) || errors.Is(err, errors.ErrUnsupported)) {
			return -1, nil
		}
		return 0, bizerr.Internal.FileSystemError.Wrap(err, "read personal upload quota")
	}
	if quota == 0 {
		return -1, nil
	}
	usage, err := readXattrInt64(dir, cephDirectoryBytesXattr)
	if err != nil {
		return 0, bizerr.Internal.FileSystemError.Wrap(err, "read personal space usage")
	}
	return max(int64(0), quota-usage), nil
}

func lockUploadOwnerCapacity(tx *gorm.DB, userID uint) error {
	return bizerr.Internal.DatabaseError.Wrap(tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))",
		fmt.Sprintf("large-file-upload-owner:%d", userID)).Error, "lock personal staging capacity")
}

// The caller owns this completed session row.
func clearPublishedReservation(tx *gorm.DB, session *model.FileUploadSession) error {
	if err := lockUploadOwnerCapacity(tx, session.UserID); err != nil {
		return err
	}
	return tx.Model(session).UpdateColumns(map[string]any{"stage_reserved_bytes": 0, "stage_reserved_at": nil}).Error
}

func stagingCapacityError() error {
	return bizerr.Conflict.UploadStagingFull.New("insufficient personal or shared staging capacity for the approved file")
}

func assignUploadReservation(tx *gorm.DB, session *model.FileUploadSession, userAvailable, globalLimit int64) error {
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "large-file-upload-capacity").Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "lock upload capacity")
	}
	var used struct{ Personal, Total int64 }
	err := tx.Model(&model.FileUploadSession{}).
		Select("COALESCE(SUM(CASE WHEN user_id = ? THEN stage_reserved_bytes ELSE 0 END), 0) AS personal, "+
			"COALESCE(SUM(stage_reserved_bytes), 0) AS total", session.UserID).
		Where("stage_reserved_bytes > 0 AND id <> ?", session.ID).Scan(&used).Error
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "read staging reservations")
	}
	if session.SizeBytes > userAvailable-used.Personal || session.SizeBytes > globalLimit-used.Total {
		return stagingCapacityError()
	}
	return bizerr.Internal.DatabaseError.Wrap(tx.Model(session).Updates(map[string]any{
		"stage_reserved_bytes": session.SizeBytes, "stage_reserved_at": time.Now(),
	}).Error, "reserve upload capacity")
}
