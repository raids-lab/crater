package storagequota

import (
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

// PersonalUsage adds committed upload bytes held outside the user's filesystem quota domain.
func PersonalUsage(db *gorm.DB, userID uint, published int64) (int64, error) {
	var staged int64
	err := db.Model(&model.FileUploadSession{}).
		Where("user_id = ? AND confirmed_bytes > 0 AND status <> ?", userID, model.FileUploadSessionCompleted).
		Select("COALESCE(SUM(confirmed_bytes), 0)").Scan(&staged).Error
	return published + staged, err
}
