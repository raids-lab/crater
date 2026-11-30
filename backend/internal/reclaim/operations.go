package reclaim

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	operation            = "reclaim_info->'operation'"
	reclaimBatchPageSize = 25
)

type BatchHeader struct {
	ID        string          `json:"id"`
	UserID    uint            `json:"userId"`
	CreatedAt time.Time       `json:"createdAt"`
	Operator  *model.UserInfo `gorm:"-" json:"operator"`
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
		ID: dataset.ID, Name: dataset.Name, SizeBytes: op.SizeBytes, OwnerID: dataset.UserID,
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

func (service *Service) Queue(ctx context.Context, userID uint, filter Filter, confirmedIDs []uint) (*Batch, error) {
	if !Enabled() {
		return nil, bizerr.Conflict.ResourceStatusError.New("Idle data reclaim is disabled.")
	}
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	if len(confirmedIDs) == 0 || len(confirmedIDs) > MaxBatchSize {
		return nil, bizerr.BadRequest.ParameterError.New("Select between 1 and 5000 confirmed resources.")
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	batch := Batch{BatchHeader: BatchHeader{ID: id.String(), UserID: userID, CreatedAt: now}}
	err = query.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		data, err := loadCatalog(tx)
		if err != nil {
			return err
		}
		candidates := data.matchingCandidates(filter, now)
		eligible := make(map[uint]*Candidate, len(candidates))
		for i := range candidates {
			eligible[candidates[i].DatasetID] = &candidates[i]
		}
		var rows, changed []model.Dataset
		if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", confirmedIDs).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		for i := range rows {
			row := &rows[i]
			if queueDataset(row, eligible[row.ID], &batch.BatchHeader, filter.Days) {
				changed = append(changed, *row)
				batch.Items = append(batch.Items, batchItem(row))
			}
		}
		seen := make(map[uint]struct{})
		for _, id := range confirmedIDs {
			seen[id] = struct{}{}
		}
		batch.SkippedCount = len(seen) - len(batch.Items)
		return saveDatasetReclaim(tx, changed)
	})
	if err != nil {
		return nil, err
	}
	if len(batch.Items) == 0 {
		return nil, bizerr.Conflict.ResourceStatusError.New(
			"The selected resources are no longer eligible. Refresh the candidates and try again.")
	}
	service.signalWorker()
	return &batch, nil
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
		RevisionTime: candidate.revision, IdleDays: idleDays, SizeBytes: candidate.SizeBytes,
		State: model.DataReclaimQueued, CreatedAt: batch.CreatedAt, NextAttemptAt: batch.CreatedAt,
	}
	if previous != nil && previous.StorageKey == op.StorageKey && previous.Path == op.Path {
		op.ReclaimedAt = previous.ReclaimedAt
	}
	info.Operation = op
	setReclaimInfo(row, info)
	return true
}

func latestReclaimOperations(tx *gorm.DB, key string) *gorm.DB {
	path := operation + "->>'path'"
	batchID := operation + "->>'batchId'"
	latest := reclaimOperations(tx, key).Select("DISTINCT ON (" + path + ") id").
		Order(path).Order(batchID + " DESC").Order("id DESC")
	return reclaimOperations(tx, key).Where("id IN (?)", latest)
}

func Batches(ctx context.Context, before string) ([]BatchHeader, error) {
	batches := make([]BatchHeader, 0)
	if storageKey() == "" {
		return batches, nil
	}
	db := query.GetDB().WithContext(ctx)
	records := latestReclaimOperations(db, storageKey())
	batchID := operation + "->>'batchId'"
	if before != "" {
		records = records.Where(batchID+" < ?", before)
	}
	err := records.Select("DISTINCT " + batchID + " AS id, CAST(" + operation + "->>'userId' AS bigint) AS user_id, " +
		"CAST(" + operation + "->>'createdAt' AS timestamptz) AS created_at").
		Order("id DESC").Limit(reclaimBatchPageSize).Scan(&batches).Error
	if err != nil || len(batches) == 0 {
		return batches, err
	}
	userIDs := make([]uint, 0, len(batches))
	for _, batch := range batches {
		userIDs = append(userIDs, batch.UserID)
	}
	users, err := reclaimUsers(db, userIDs)
	if err != nil {
		return nil, err
	}
	for i := range batches {
		batches[i].Operator = users[batches[i].UserID]
	}
	return batches, nil
}

func BatchByID(ctx context.Context, id string) (*Batch, error) {
	db := query.GetDB().WithContext(ctx)
	var datasets []model.Dataset
	err := latestReclaimOperations(db, storageKey()).
		Where(operation+"->>'batchId' = ?", id).
		Select("id", "name", "size_bytes", "user_id", "deleted_at", "reclaim_info").Order("id").Find(&datasets).Error
	if err != nil {
		return nil, err
	}
	if len(datasets) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	first := datasets[0].ReclaimInfo.Data().Operation
	userIDs := make([]uint, 0, len(datasets)+1)
	userIDs = append(userIDs, first.UserID)
	for i := range datasets {
		userIDs = append(userIDs, datasets[i].UserID)
	}
	users, err := reclaimUsers(db, userIDs)
	if err != nil {
		return nil, err
	}
	batch := Batch{BatchHeader: BatchHeader{
		ID: id, UserID: first.UserID, CreatedAt: first.CreatedAt, Operator: users[first.UserID],
	}}
	for i := range datasets {
		item := batchItem(&datasets[i])
		item.Owner = users[item.OwnerID]
		batch.Items = append(batch.Items, item)
	}
	return &batch, nil
}

func reclaimUsers(db *gorm.DB, ids []uint) (map[uint]*model.UserInfo, error) {
	var users []model.User
	if err := db.Select("id", "name", "nickname").Where("id IN ?", ids).Find(&users).Error; err != nil {
		return nil, err
	}
	index := make(map[uint]*model.UserInfo, len(users))
	for i := range users {
		user := &users[i]
		index[user.ID] = &model.UserInfo{Username: user.Name, Nickname: user.Nickname}
	}
	return index, nil
}
