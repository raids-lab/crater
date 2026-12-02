package reclaim

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	operation            = "reclaim_info->'operation'"
	batchEntry           = "batch_entries.entry"
	reclaimBatchPageSize = 5
)

type BatchHeader struct {
	ID        string          `json:"id"`
	UserID    uint            `json:"userId"`
	CreatedAt time.Time       `json:"createdAt"`
	Operator  *model.UserInfo `gorm:"-" json:"operator"`
}

type BatchPage struct {
	Items      []BatchHeader `json:"items"`
	NextCursor string        `json:"nextCursor,omitempty"`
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

type Selection struct {
	DatasetID uint   `json:"datasetId" binding:"required"`
	Path      string `json:"path" binding:"required"`
	Version   string `json:"version" binding:"required"`
}

func (service *Service) Queue(ctx context.Context, userID uint, filter Filter, selections []Selection) (*Batch, error) {
	if !Enabled() {
		return nil, bizerr.Conflict.ResourceStatusError.New("Idle data reclaim is disabled.")
	}
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	if len(selections) == 0 || len(selections) > MaxBatchSize {
		return nil, bizerr.BadRequest.ParameterError.New("Select between 1 and 5000 confirmed resources.")
	}
	confirmed := make(map[uint]Selection, len(selections))
	for _, selection := range selections {
		if _, duplicate := confirmed[selection.DatasetID]; duplicate {
			return nil, bizerr.BadRequest.ParameterError.New("Select each resource only once.")
		}
		confirmed[selection.DatasetID] = selection
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	batch := Batch{BatchHeader: BatchHeader{ID: id.String(), UserID: userID, CreatedAt: now}}
	err = query.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return queueConfirmedDatasets(tx, &batch, filter, confirmed)
	})
	if err != nil {
		return nil, err
	}
	if len(batch.Items) == 0 {
		return nil, bizerr.Conflict.NoEligibleReclaimResources.New(
			"The selected resources are no longer eligible. Refresh the candidates and try again.")
	}
	batch.SkippedCount = len(confirmed) - len(batch.Items)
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
		if queueDataset(row, candidate, &batch.BatchHeader, filter.Days) {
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
	if previous != nil {
		info.History = append(info.History, *previous)
		if previous.StorageKey == op.StorageKey && previous.Path == op.Path {
			op.ReclaimedAt = previous.ReclaimedAt
		}
	}
	info.Operation = op
	setReclaimInfo(row, &info)
	return true
}

func recordedReclaimOperations(db *gorm.DB, key, batchID string) *gorm.DB {
	match := map[string]string{"storageKey": key}
	if batchID != "" {
		match["batchId"] = batchID
	}
	current := datatypes.NewJSONType(map[string]any{"operation": match})
	history := datatypes.NewJSONType(map[string]any{"history": []map[string]string{match}})
	// Use JSONB containment to narrow the rows before reading individual batch entries.
	records := db.Unscoped().Model(&model.Dataset{}).
		Where("(reclaim_info @> CAST(? AS jsonb) OR reclaim_info @> CAST(? AS jsonb))", current, history).
		Joins("CROSS JOIN LATERAL jsonb_array_elements("+
			"COALESCE(reclaim_info->'history', '[]'::jsonb) || jsonb_build_array("+operation+")) AS batch_entries(entry)").
		Where(batchEntry+"->>'storageKey' = ?", key)
	if batchID != "" {
		records = records.Where(batchEntry+"->>'batchId' = ?", batchID)
	}
	return records
}

func Batches(ctx context.Context, before string) (BatchPage, error) {
	page := BatchPage{Items: make([]BatchHeader, 0)}
	if storageKey() == "" {
		return page, nil
	}
	db := query.GetDB().WithContext(ctx)
	records := recordedReclaimOperations(db, storageKey(), "")
	batchID := batchEntry + "->>'batchId'"
	if before != "" {
		records = records.Where(batchID+" < ?", before)
	}
	err := records.Select("DISTINCT " + batchID + " AS id, CAST(" + batchEntry + "->>'userId' AS bigint) AS user_id, " +
		"CAST(" + batchEntry + "->>'createdAt' AS timestamptz) AS created_at").
		Order("id DESC").Limit(reclaimBatchPageSize + 1).Scan(&page.Items).Error
	if err != nil || len(page.Items) == 0 {
		return page, err
	}
	if len(page.Items) > reclaimBatchPageSize {
		page.Items = page.Items[:reclaimBatchPageSize]
		page.NextCursor = page.Items[reclaimBatchPageSize-1].ID
	}
	userIDs := make([]uint, 0, len(page.Items))
	for _, batch := range page.Items {
		userIDs = append(userIDs, batch.UserID)
	}
	users, err := reclaimUsers(db, userIDs)
	if err != nil {
		return BatchPage{}, err
	}
	for i := range page.Items {
		page.Items[i].Operator = users[page.Items[i].UserID]
	}
	return page, nil
}

func BatchByID(ctx context.Context, id string) (*Batch, error) {
	db := query.GetDB().WithContext(ctx)
	var datasets []model.Dataset
	// Project the requested batch entry into the operation field read by batchItem.
	err := recordedReclaimOperations(db, storageKey(), id).
		Select("id", "name", "size_bytes", "user_id", "deleted_at", "jsonb_build_object('operation', "+batchEntry+") AS reclaim_info").
		Order("id").Find(&datasets).Error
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
