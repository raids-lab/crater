package storage

import (
	"strconv"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	uploadPendingLimitKey     = "LARGE_FILE_UPLOAD_MAX_PENDING_PER_USER"
	uploadConcurrencyLimitKey = "LARGE_FILE_UPLOAD_MAX_ACTIVE_TOTAL"
	defaultUploadPendingLimit = 1
)

// LargeFileUploadLimits controls outstanding submissions and concurrent transfer work.
type LargeFileUploadLimits struct {
	MaxPendingPerUser int `json:"maxPendingPerUser"`
	MaxActiveTotal    int `json:"maxActiveTotal"`
}

// GetLargeFileUploadLimits reads the administrator's saved limits, with deployment defaults.
func GetLargeFileUploadLimits(db *gorm.DB) (LargeFileUploadLimits, error) {
	limits := LargeFileUploadLimits{
		MaxPendingPerUser: defaultUploadPendingLimit,
		MaxActiveTotal:    config.GetConfig().Storage.LargeFileUpload.MaxActiveTotal,
	}
	if limits.MaxActiveTotal <= 0 {
		limits.MaxActiveTotal = defaultUploadTotalSlots
	}
	var rows []model.SystemConfig
	if err := db.Where("key IN ?", []string{uploadPendingLimitKey, uploadConcurrencyLimitKey}).Find(&rows).Error; err != nil {
		return limits, bizerr.Internal.DatabaseError.Wrap(err, "load large-file upload limits")
	}
	for _, row := range rows {
		value, err := strconv.Atoi(row.Value)
		if err != nil || value <= 0 {
			return limits, bizerr.Internal.DatabaseError.New("stored large-file upload limits are invalid")
		}
		if row.Key == uploadPendingLimitKey {
			limits.MaxPendingPerUser = value
		} else {
			limits.MaxActiveTotal = value
		}
	}
	return limits, nil
}

// UpdateLargeFileUploadLimits saves both limits together in system configuration.
func UpdateLargeFileUploadLimits(db *gorm.DB, limits LargeFileUploadLimits) error {
	if limits.MaxPendingPerUser <= 0 || limits.MaxActiveTotal <= 0 {
		return bizerr.BadRequest.ParameterError.New("large-file upload limits must be positive integers")
	}
	rows := []model.SystemConfig{
		{Key: uploadPendingLimitKey, Value: strconv.Itoa(limits.MaxPendingPerUser)},
		{Key: uploadConcurrencyLimitKey, Value: strconv.Itoa(limits.MaxActiveTotal)},
	}
	return bizerr.Internal.DatabaseError.Wrap(db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&rows).Error, "save large-file upload limits")
}
