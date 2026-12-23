package reclaim

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
)

func failedVersion(d *model.ModelDownload) string {
	return fmt.Sprintf("failed:%d:%d", d.ID, d.UpdatedAt.UnixNano())
}

// A first failed download has no registered Dataset. Offer only the latest
// terminal attempt at a managed repository path, never a shared Ready directory.
func (data *catalog) addFailedDownloads(tx *gorm.DB) error {
	var downloads []model.ModelDownload
	if err := tx.Select("id", "path", "name", "status", "category", "message", "creator_id", "size_bytes", "created_at", "updated_at").
		Preload("Creator", func(q *gorm.DB) *gorm.DB { return q.Unscoped().Select("id", "name", "nickname") }).
		Order("updated_at DESC, id DESC").Find(&downloads).Error; err != nil {
		return err
	}
	for i := range downloads {
		d := &downloads[i]
		p, err := DownloadPath(d.Path)
		if err != nil || p == "" {
			continue
		}
		if activeDownload(d) {
			data.blocked.add(p)
			continue
		}
		if data.registered.overlaps(p) || !d.UpdatedAt.After(data.reclaimed[p]) {
			continue
		}
		if d.Status == model.ModelDownloadStatusReady {
			data.blocked.add(p)
			continue
		}
		if _, ok := managedDownloadPath(d); !ok || !SafeResourceDirectory(p) ||
			d.Status != model.ModelDownloadStatusFailed || d.Message == reclaimedDownloadMessage || data.candidates[p] != nil {
			continue
		}
		data.candidates[p] = &Candidate{
			DownloadID: d.ID, Name: d.Name, Category: d.Category, Path: p, Version: failedVersion(d), SizeBytes: d.SizeBytes,
			CreatedAt: d.CreatedAt, IdleSince: d.UpdatedAt, UserInfo: model.UserInfo{Username: d.Creator.Name, Nickname: d.Creator.Nickname},
			State: "DownloadFailed", needsIdentity: true,
		}
	}
	return nil
}

// Only after confirmation, give an unregistered download a soft-deleted row
// for the existing usage locks and durable worker. Never create user links.
func includeFailedDownloads(tx *gorm.DB, selections []Selection, confirmed map[uint]Selection) error {
	if len(selections) == 0 {
		return nil
	}
	byID := make(map[uint]Selection)
	var ids []uint
	for _, s := range selections {
		byID[s.DownloadID] = s
		ids = append(ids, s.DownloadID)
	}
	var downloads []model.ModelDownload
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&downloads, ids).Error; err != nil {
		return err
	}
	for i := range downloads {
		d := &downloads[i]
		s := byID[d.ID]
		p, ok := managedDownloadPath(d)
		if !ok || !matchesFailedDownload(d, s, p) {
			continue
		}
		var related []model.Dataset
		if err := matchingPaths(tx.Unscoped().Model(&model.Dataset{}), "url", []string{p}).Find(&related).Error; err != nil {
			return err
		}
		data, err := catalogForRows(tx, related)
		if err != nil {
			return err
		}
		if data.registered.overlaps(p) || !d.UpdatedAt.After(data.reclaimed[p]) {
			continue
		}
		var count int64
		if err := matchingDownloads(tx, []string{p}).
			Where("id <> ? AND (status <> ? OR updated_at > ? OR (updated_at = ? AND id > ?))",
				d.ID, model.ModelDownloadStatusFailed, d.UpdatedAt, d.UpdatedAt, d.ID).
			Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			continue
		}
		row := model.Dataset{
			Model: gorm.Model{CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, DeletedAt: gorm.DeletedAt{Valid: true, Time: time.Now().UTC()}},
			Name:  d.Name, URL: p, Type: model.DataType(d.Category), UserID: d.CreatorID, SizeBytes: d.SizeBytes, ReclaimIdleSince: &d.UpdatedAt,
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		s.DatasetID = row.ID
		s.Version = resourceVersion(&row, d)
		confirmed[row.ID] = s
	}
	return nil
}

func matchesFailedDownload(d *model.ModelDownload, selection Selection, relative string) bool {
	return relative == selection.Path && selection.Identity != "" &&
		d.Status == model.ModelDownloadStatusFailed && d.Message != reclaimedDownloadMessage &&
		selection.Version == failedVersion(d)
}
