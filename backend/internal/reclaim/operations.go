package reclaim

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

const operation = "reclaim_info->'operation'"

type BatchHeader struct {
	ID        string    `json:"id"`
	UserID    uint      `json:"userId"`
	CreatedAt time.Time `json:"createdAt"`
}

type Batch struct {
	BatchHeader
	Items        []BatchItem `json:"items"`
	SkippedCount int         `json:"skippedCount,omitempty"`
}

type BatchItem struct {
	DetailDatasetID uint                   `json:"detailDatasetId,omitempty"`
	ID              uint                   `json:"id"`
	Name            string                 `json:"name"`
	Category        model.DataType         `json:"category"`
	CreatedAt       time.Time              `json:"createdAt"`
	SizeBytes       int64                  `json:"sizeBytes"`
	OwnerID         uint                   `json:"ownerId,omitempty"`
	Owner           *model.UserInfo        `json:"owner"`
	Path            string                 `json:"path"`
	State           model.DataReclaimState `json:"state"`
	Reason          string                 `json:"reason,omitempty"`
	Attempts        int                    `json:"attempts"`
	NextAttemptAt   *time.Time             `json:"nextAttemptAt,omitempty"`
}

func batchItem(dataset *model.Dataset) BatchItem {
	op := dataset.ReclaimInfo.Data().Operation
	item := BatchItem{
		ID: dataset.ID, Name: dataset.Name, Category: dataset.Type, CreatedAt: dataset.CreatedAt,
		SizeBytes: op.SizeBytes, OwnerID: dataset.UserID,
		Path: op.Path, State: op.State, Reason: op.Reason, Attempts: op.Attempts,
	}
	if item.SizeBytes == 0 {
		item.SizeBytes = dataset.SizeBytes
	}
	if (op.State == model.DataReclaimQueued || op.State == model.DataReclaimDeleting) && !op.NextAttemptAt.IsZero() {
		item.NextAttemptAt = &op.NextAttemptAt
	}
	if !dataset.DeletedAt.Valid && op.State != model.DataReclaimDeleted {
		item.DetailDatasetID = dataset.ID
	}
	return item
}

func reclaimOperations(tx *gorm.DB, key string) *gorm.DB {
	return tx.Unscoped().Model(&model.Dataset{}).Where(operation+"->>'storageKey' = ?", key)
}

func findOperation(tx *gorm.DB, key, batchID string, id uint, states ...model.DataReclaimState) (model.Dataset, error) {
	var download model.Dataset
	err := reclaimOperations(tx, key).Where(operation+"->>'batchId' = ?", batchID).
		Where(operation+"->>'state' IN ?", states).
		Select("id", "name", "type", "url", "reclaim_info", "reclaim_idle_since", "updated_at").First(&download, id).Error
	return download, err
}

func saveOperation(tx *gorm.DB, dataset *model.Dataset) error {
	return saveDatasetReclaim(tx, []model.Dataset{*dataset})
}

type Selection struct {
	DatasetID  uint   `json:"datasetId"`
	DownloadID uint   `json:"downloadId,omitempty"`
	Identity   string `json:"identity,omitempty" binding:"max=128"`
	Path       string `json:"path" binding:"required"`
	Version    string `json:"version" binding:"required"`
}

func splitSelections(selections []Selection) (confirmed map[uint]Selection, failed []Selection, err error) {
	if len(selections) == 0 || len(selections) > MaxBatchSize {
		return nil, nil, bizerr.BadRequest.ParameterError.New("Select between 1 and 5000 confirmed resources.")
	}
	confirmed = make(map[uint]Selection, len(selections))
	seen := make(map[string]bool)
	for _, selection := range selections {
		if (selection.DatasetID == 0) == (selection.DownloadID == 0) || seen[selection.Path] || !SafeResourceDirectory(selection.Path) {
			return nil, nil, bizerr.BadRequest.ParameterError.New("Select each resource only once using its current path.")
		}
		seen[selection.Path] = true
		if selection.DownloadID != 0 {
			failed = append(failed, selection)
			continue
		}
		if _, duplicate := confirmed[selection.DatasetID]; duplicate {
			return nil, nil, bizerr.BadRequest.ParameterError.New("Select each resource only once.")
		}
		confirmed[selection.DatasetID] = selection
	}
	return confirmed, failed, nil
}

func (service *Service) Queue(ctx context.Context, userID uint, filter Filter, selections []Selection) (*Batch, error) {
	if !Enabled() {
		return nil, bizerr.Conflict.ResourceStatusError.New("Idle data reclaim is disabled.")
	}
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	confirmed, failed, err := splitSelections(selections)
	if err != nil {
		return nil, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	batch := Batch{BatchHeader: BatchHeader{ID: id.String(), UserID: userID, CreatedAt: now}}
	err = query.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := includeFailedDownloads(tx, failed, confirmed); err != nil {
			return err
		}
		if err := queueConfirmedDatasets(tx, &batch, filter, confirmed); err != nil {
			return err
		}
		// Do not leave a placeholder behind for a skipped download in a mixed batch.
		for id, sel := range confirmed {
			if sel.DownloadID == 0 {
				continue
			}
			if !slices.ContainsFunc(batch.Items, func(item BatchItem) bool { return item.ID == id }) {
				if err := tx.Unscoped().Where("id = ? AND deleted_at IS NOT NULL", id).Delete(&model.Dataset{}).Error; err != nil {
					return err
				}
			}
		}
		if len(batch.Items) == 0 {
			return bizerr.Conflict.NoEligibleReclaimResources.New(
				"The selected resources are no longer eligible. Refresh the candidates and try again.")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	batch.SkippedCount = len(selections) - len(batch.Items)
	service.signalWorker()
	return &batch, nil
}

func confirmedDatasetPaths(tx *gorm.DB, confirmed map[uint]Selection) ([]string, error) {
	ids := slices.Collect(maps.Keys(confirmed))
	var selected []model.Dataset
	if err := tx.Unscoped().Select("id", "name", "type", "url").Where("id IN ?", ids).Find(&selected).Error; err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(selected))
	for i := range selected {
		row := &selected[i]
		if relative, ok := datasetRepositoryPath(row); ok && relative == confirmed[row.ID].Path {
			paths = append(paths, relative)
		}
	}
	return paths, nil
}

func queueConfirmedDatasets(tx *gorm.DB, batch *Batch, filter Filter, confirmed map[uint]Selection) error {
	paths, err := confirmedDatasetPaths(tx, confirmed)
	if err != nil || len(paths) == 0 {
		return err
	}
	rows, err := lockDatasets(tx, paths)
	if err != nil {
		return err
	}
	data, err := catalogForRows(tx, rows)
	if err != nil {
		return err
	}
	if err := data.addOverlappingDownloads(tx, paths); err != nil {
		return err
	}

	cutoff := batch.CreatedAt.AddDate(0, 0, -filter.Days)
	var changed []model.Dataset
	for i := range rows {
		row := &rows[i]
		selection := confirmed[row.ID]
		candidate := data.candidates[selection.Path]
		if candidate == nil || candidate.DatasetID != row.ID || candidate.Version != selection.Version ||
			!filter.matchesCandidate(candidate, cutoff) || data.blocked.overlaps(selection.Path) {
			continue
		}
		if candidate.needsIdentity && selection.Identity == "" {
			continue
		}
		if queueDataset(row, candidate, &batch.BatchHeader, filter.Days) {
			row.ReclaimInfo.Data().Operation.ExpectedIdentity = selection.Identity
			changed = append(changed, *row)
			batch.Items = append(batch.Items, batchItem(row))
		}
	}
	return saveDatasetReclaim(tx, changed)
}

func queueDataset(row *model.Dataset, candidate *Candidate, batch *BatchHeader, idleDays int) bool {
	if candidate == nil || !row.UpdatedAt.Equal(candidate.revision) {
		return false
	}
	idle := datasetIdleSince(row)
	if idle.IsZero() || idle.After(batch.CreatedAt.AddDate(0, 0, -idleDays)) {
		return false
	}
	info := row.ReclaimInfo.Data()
	previous := info.Operation
	if previous != nil {
		switch previous.State {
		case model.DataReclaimQueued, model.DataReclaimDeleting, model.DataReclaimFailed:
			return false
		}
	}
	op := &model.DataReclaimOperation{
		BatchID: batch.ID, StorageKey: storageKey(), UserID: batch.UserID, Path: candidate.Path,
		RevisionTime: candidate.revision, ResourceVersion: candidate.Version, IdleDays: idleDays, SizeBytes: candidate.SizeBytes,
		State: model.DataReclaimQueued, CreatedAt: batch.CreatedAt, NextAttemptAt: batch.CreatedAt,
	}
	if previous != nil && previous.StorageKey == op.StorageKey && previous.Path == op.Path {
		op.ReclaimedAt = previous.ReclaimedAt
	}
	info.Operation = op
	setReclaimInfo(row, &info)
	return true
}
