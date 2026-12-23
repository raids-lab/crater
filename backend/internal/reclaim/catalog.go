package reclaim

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

const (
	reclaimUserPreviewLimit = 4
	downloadLookupBatchSize = 500
	userLinkLookupBatchSize = 1000
)

type Candidate struct {
	DownloadID    uint   `json:"downloadId,omitempty"`
	Identity      string `json:"identity,omitempty"`
	State         string `json:"state,omitempty"`
	BatchID       string `json:"batchId,omitempty"`
	Reason        string `json:"reason,omitempty"`
	needsIdentity bool

	DetailDatasetID     *uint                  `json:"detailDatasetId"`
	DatasetID           uint                   `json:"datasetId"`
	Name                string                 `json:"name"`
	UserInfo            model.UserInfo         `json:"userInfo"`
	Category            model.DownloadCategory `json:"category"`
	Path                string                 `json:"path"`
	Version             string                 `json:"version"`
	SizeBytes           int64                  `json:"sizeBytes"`
	CreatedAt           time.Time              `json:"createdAt"`
	IdleSince           time.Time              `json:"idleSince"`
	DatasetIDs          []uint                 `json:"datasetIds"`
	AssociatedUsers     []model.UserInfo       `json:"associatedUsers"`
	AssociatedUserCount int                    `json:"associatedUserCount"`
	revision            time.Time
	operation           *model.DataReclaimOperation
}

type catalog struct {
	candidates map[string]*Candidate
	tasks      []Candidate
	blocked    pathIndex
	registered pathIndex
	reclaimed  map[string]time.Time
}

func managedDownloadPath(download *model.ModelDownload) (string, bool) {
	repository := strings.Split(download.Name, "/")
	if len(repository) != 2 || !validRepositorySegment(repository[0]) || !validRepositorySegment(repository[1]) ||
		strings.Contains(download.Name, "\\") {
		return "", false
	}
	var section string
	switch download.Category {
	case model.DownloadCategoryModel:
		section = "Models"
	case model.DownloadCategoryDataset:
		section = "Datasets"
	default:
		return "", false
	}
	expected, err := StoragePath(PublicPath(path.Join(section, download.Name)))
	if err != nil || !strings.HasPrefix(expected, strings.TrimSuffix(PublicPath(section), "/")+"/") {
		return "", false
	}
	relative, err := DownloadPath(download.Path)
	if err != nil || relative != expected {
		return "", false
	}
	return relative, true
}

func validRepositorySegment(segment string) bool {
	return segment != "" && segment != "." && segment != ".."
}

func loadCatalog(tx *gorm.DB) (*catalog, error) {
	var rows []model.Dataset
	if err := tx.Unscoped().Select("id", "name", "type", "url", "extra", "model_dataset_source_id", "size_bytes",
		"user_id", "created_at", "updated_at", "deleted_at", "reclaim_idle_since", "reclaim_info").
		Preload("User", func(tx *gorm.DB) *gorm.DB {
			return tx.Unscoped().Select("id", "name", "nickname")
		}).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	data, err := catalogForRows(tx, rows)
	if err != nil {
		return nil, err
	}
	if err := data.addFailedDownloads(tx); err != nil {
		return nil, err
	}
	for i := range rows {
		row := &rows[i]
		op := row.ReclaimInfo.Data().Operation
		if op == nil || op.StorageKey != storageKey() || (op.State != model.DataReclaimQueued && !slices.Contains(protectedStates, op.State)) {
			continue
		}
		data.blocked.add(op.Path)
		item := Candidate{DatasetID: row.ID, Name: row.Name, Category: model.DownloadCategory(row.Type), CreatedAt: row.CreatedAt,
			Path: op.Path, SizeBytes: op.SizeBytes, State: string(op.State), BatchID: op.BatchID, Reason: op.Reason,
			IdleSince: datasetIdleSince(row), UserInfo: model.UserInfo{Username: row.User.Name, Nickname: row.User.Nickname}}
		if !row.DeletedAt.Valid {
			item.DetailDatasetID = &row.ID
		}
		data.tasks = append(data.tasks, item)
	}
	return data, nil
}

func catalogForRows(tx *gorm.DB, rows []model.Dataset) (*catalog, error) {
	output := &catalog{candidates: make(map[string]*Candidate), reclaimed: make(map[string]time.Time)}
	groups, paths := groupDatasetPaths(rows, &output.blocked)
	downloads, err := lookupCatalogDownloads(tx, paths)
	if err != nil {
		return nil, err
	}
	// Resolve downloads and cleanup history before deciding which paths still
	// need protection. A failed download can be represented by a soft-deleted row.
	for relative, group := range groups {
		candidate := candidateForPath(relative, group, downloads[relative], &output.blocked)
		if candidate.DatasetID != 0 {
			output.candidates[relative] = candidate
		} else if !slices.ContainsFunc(group, protectsDatasetPath) {
			reclaimedAt := lastReclaimedAt(relative, group)
			if !hasStoredDownload(downloads[relative], reclaimedAt) {
				output.reclaimed[relative] = reclaimedAt
				delete(groups, relative)
				continue
			}
		}
		output.registered.add(relative)
	}
	// Registered parent/child paths must never be removed through one another.
	for relative := range groups {
		for parent := path.Dir(relative); parent != "."; parent = path.Dir(parent) {
			if _, ok := groups[parent]; ok {
				output.blocked.add(parent)
				break
			}
		}
	}
	return output, nil
}

func protectsDatasetPath(row *model.Dataset) bool {
	info := row.ReclaimInfo.Data()
	op := info.Operation
	return !row.DeletedAt.Valid || len(info.Uses) != 0 ||
		(op != nil && (op.State == model.DataReclaimQueued || slices.Contains(protectedStates, op.State)))
}

// A download can still own the directory even if the old registration no
// longer matches its name or category.
func hasStoredDownload(downloads []*model.ModelDownload, reclaimedAt time.Time) bool {
	for _, d := range downloads {
		if d.DeletedAt.Valid || !d.UpdatedAt.After(reclaimedAt) {
			continue
		}
		if d.Status == model.ModelDownloadStatusReady ||
			(d.Status == model.ModelDownloadStatusFailed && d.Message != reclaimedDownloadMessage) {
			return true
		}
	}
	return false
}

// Overlapping active downloads can exist before they have a Dataset row.
func (data *catalog) addOverlappingDownloads(tx *gorm.DB, paths []string) error {
	var downloads []string
	if err := matchingActiveDownloads(tx, paths).Distinct().Pluck("path", &downloads).Error; err != nil {
		return err
	}
	for _, raw := range downloads {
		if relative, err := DownloadPath(raw); err == nil {
			data.blocked.add(relative)
		}
	}
	return nil
}

func groupDatasetPaths(rows []model.Dataset, blocked *pathIndex) (groups map[string][]*model.Dataset, lookupPaths []string) {
	groups = make(map[string][]*model.Dataset)
	exact := make(map[string]struct{})
	for i := range rows {
		row := &rows[i]
		relative, err := datasetStoragePath(row.URL)
		if err != nil {
			if !row.DeletedAt.Valid && !errors.Is(err, errEmptyDatasetPath) {
				blocked.add("")
			}
			continue
		}
		if !inManagedTree(relative) {
			continue
		}
		groups[relative] = append(groups[relative], row)
		if _, ok := datasetRepositoryPath(row); ok || row.DeletedAt.Valid {
			exact[relative] = struct{}{}
			if sub, ok := strings.CutPrefix(relative, PublicPath("")+"/"); ok {
				exact["public/"+sub] = struct{}{}
			}
		}
	}

	return groups, slices.Sorted(maps.Keys(exact))
}

func lookupCatalogDownloads(tx *gorm.DB, paths []string) (map[string][]*model.ModelDownload, error) {
	downloadRows := make(map[string][]*model.ModelDownload)
	column := "path"
	if tx.Name() == postgresDialect {
		column = databasePath(column)
	}
	for batch := range slices.Chunk(paths, downloadLookupBatchSize) {
		var downloads []model.ModelDownload
		err := tx.Unscoped().Where(column+" IN ? AND status IN ?", batch,
			[]model.ModelDownloadStatus{
				model.ModelDownloadStatusReady, model.ModelDownloadStatusPending, model.ModelDownloadStatusDownloading,
				model.ModelDownloadStatusPaused, model.ModelDownloadStatusFailed,
			}).
			Select("id", "name", "status", "category", "path", "size_bytes", "deleted_at", "updated_at", "model_dataset_source_id", "message").
			Order("updated_at DESC, id DESC").Find(&downloads).Error
		if err != nil {
			return nil, err
		}
		for i := range downloads {
			download := &downloads[i]
			canonical, err := DownloadPath(download.Path)
			if err == nil {
				downloadRows[canonical] = append(downloadRows[canonical], download)
			}
		}
	}

	return downloadRows, nil
}

func candidateForPath(relative string, group []*model.Dataset, downloads []*model.ModelDownload, blocked *pathIndex) *Candidate {
	candidate := &Candidate{Path: relative}
	for _, download := range downloads {
		if activeDownload(download) {
			blocked.add(relative)
		}
	}
	reclaimedAt := lastReclaimedAt(relative, group)
	for _, row := range group {
		candidate.considerDataset(row, downloads, reclaimedAt, blocked)
	}
	return candidate
}

func lastReclaimedAt(relative string, group []*model.Dataset) time.Time {
	// A successful cleanup covers every registration of the same physical path.
	var reclaimedAt time.Time
	for _, row := range group {
		op := row.ReclaimInfo.Data().Operation
		if op != nil && op.Path == relative && op.StorageKey == storageKey() && op.ReclaimedAt != nil && op.ReclaimedAt.After(reclaimedAt) {
			reclaimedAt = *op.ReclaimedAt
		}
	}
	return reclaimedAt
}

func (candidate *Candidate) considerDataset(
	row *model.Dataset, downloads []*model.ModelDownload, reclaimedAt time.Time, blocked *pathIndex,
) {
	relative := candidate.Path
	info := row.ReclaimInfo.Data()
	if len(info.Uses) != 0 || (info.Operation != nil && slices.Contains(protectedStates, info.Operation.State)) {
		blocked.add(relative)
	}
	if _, ok := datasetRepositoryPath(row); !ok {
		if !row.DeletedAt.Valid {
			blocked.add(relative)
		}
		return
	}
	download := matchingReclaimableDownload(row, downloads)
	if !hasReclaimableData(row, download, relative, reclaimedAt) {
		return
	}
	if candidate.DatasetID != 0 && row.Type != model.DataType(candidate.Category) {
		blocked.add(relative)
		return
	}
	idle := datasetIdleSinceWithDownload(row, download)
	if idle.IsZero() {
		blocked.add(relative)
	}
	candidate.addDataset(row, download, info.Operation, idle)
}

func hasReclaimableData(row *model.Dataset, download *model.ModelDownload, relative string, reclaimedAt time.Time) bool {
	if row.DeletedAt.Valid && (download == nil || !isRepository(row, download)) {
		return false
	}
	if !reclaimedAt.IsZero() && !row.CreatedAt.After(reclaimedAt) && (download == nil || !download.UpdatedAt.After(reclaimedAt)) {
		return false
	}
	op := row.ReclaimInfo.Data().Operation
	if op != nil && op.StorageKey == storageKey() && op.Path == relative &&
		op.State == model.DataReclaimDeleted && op.ReclaimedAt == nil {
		return false
	}
	return true
}

func datasetIdleSinceWithDownload(row *model.Dataset, download *model.ModelDownload) time.Time {
	idle := datasetIdleSince(row)
	// A newer download can restore the Dataset row as a new generation.
	if download != nil && !idle.IsZero() && download.UpdatedAt.After(idle) {
		idle = download.UpdatedAt
	}
	return idle
}

func (candidate *Candidate) addDataset(row *model.Dataset, download *model.ModelDownload, op *model.DataReclaimOperation, idle time.Time) {
	if download == nil || download.Status == model.ModelDownloadStatusFailed || !isRepository(row, download) {
		candidate.needsIdentity = true
	}
	if download != nil && download.Status == model.ModelDownloadStatusFailed {
		candidate.State = "DownloadFailed"
	}
	if candidate.DatasetID == 0 {
		candidate.DatasetID = row.ID
		candidate.Name = row.Name
		candidate.Category = model.DownloadCategory(row.Type)
		candidate.SizeBytes = row.SizeBytes
		if candidate.SizeBytes == 0 && download != nil {
			candidate.SizeBytes = download.SizeBytes
		}
		candidate.CreatedAt = row.CreatedAt
		candidate.IdleSince = idle
		candidate.revision = row.UpdatedAt
		candidate.Version = resourceVersion(row, download)
		candidate.operation = op
		candidate.UserInfo = model.UserInfo{Username: row.User.Name, Nickname: row.User.Nickname}
	} else if idle.After(candidate.IdleSince) {
		candidate.IdleSince = idle
	}
	if candidate.DatasetID != row.ID {
		candidate.Version += fmt.Sprintf(":%d:%d", row.ID, row.UpdatedAt.UnixNano())
	}
	if candidate.DetailDatasetID == nil && !row.DeletedAt.Valid {
		id := row.ID
		candidate.DetailDatasetID = &id
	}
	candidate.DatasetIDs = append(candidate.DatasetIDs, row.ID)
}

// Ready 记录可能先于 Dataset 更新，版本必须涵盖两者。
func resourceVersion(row *model.Dataset, download *model.ModelDownload) string {
	if download == nil {
		return fmt.Sprintf("dataset:%d:%d", row.ID, row.UpdatedAt.UnixNano())
	}
	return fmt.Sprintf("%d:%d:%d", row.UpdatedAt.UnixNano(), download.ID, download.UpdatedAt.UnixNano())
}

func datasetRepositoryPath(row *model.Dataset) (string, bool) {
	relative, err := datasetStoragePath(row.URL)
	return relative, err == nil && strings.TrimSpace(row.URL) == row.URL &&
		(row.Type == model.DataTypeDataset || row.Type == model.DataTypeModel) && SafeResourceDirectory(relative)
}

func activeDownload(download *model.ModelDownload) bool {
	return !download.DeletedAt.Valid && (download.Status == model.ModelDownloadStatusPending ||
		download.Status == model.ModelDownloadStatusDownloading || download.Status == model.ModelDownloadStatusPaused)
}

func isRepository(row *model.Dataset, download *model.ModelDownload) bool {
	p, ok := managedDownloadPath(download)
	return ok && p != "" && download.Name == row.Name && !row.Extra.Data().Editable
}

func matchingReclaimableDownload(row *model.Dataset, downloads []*model.ModelDownload) *model.ModelDownload {
	for _, download := range downloads {
		if string(download.Category) != string(row.Type) {
			continue
		}
		if download.Status == model.ModelDownloadStatusReady ||
			(download.Status == model.ModelDownloadStatusFailed && !download.DeletedAt.Valid) {
			return download
		}
	}
	return nil
}

func datasetIdleSince(row *model.Dataset) time.Time {
	info := row.ReclaimInfo.Data()
	if info.NeedsBaseline || len(info.Uses) != 0 {
		return time.Time{}
	}
	if row.ReclaimIdleSince != nil && (info.IdleStorageKey == "" || info.IdleStorageKey == storageKey()) {
		return *row.ReclaimIdleSince
	}
	if info.IdleStorageKey == "" {
		return row.CreatedAt
	}
	return time.Time{}
}

func attachAssociatedUsers(tx *gorm.DB, candidates []Candidate) error {
	positions := make(map[uint]int)
	var ids []uint
	for i := range candidates {
		for _, id := range candidates[i].DatasetIDs {
			positions[id] = i
			ids = append(ids, id)
		}
	}

	users := make([]map[uint]model.UserInfo, len(candidates))
	for group := range slices.Chunk(ids, userLinkLookupBatchSize) {
		var links []struct {
			DatasetID uint
			UserID    uint
			model.UserInfo
		}
		err := tx.Model(&model.UserDataset{}).
			Select("user_datasets.dataset_id, users.id AS user_id, users.name AS username, users.nickname").
			Joins("JOIN users ON users.id = user_datasets.user_id AND users.deleted_at IS NULL").
			Where("user_datasets.dataset_id IN ?", group).Scan(&links).Error
		if err != nil {
			return err
		}
		for _, link := range links {
			i := positions[link.DatasetID]
			if users[i] == nil {
				users[i] = make(map[uint]model.UserInfo)
			}
			users[i][link.UserID] = link.UserInfo
		}
	}
	for i := range candidates {
		// 同一路径可能有多个资源入口，每位用户只统计一次。
		candidates[i].AssociatedUserCount = len(users[i])
		previewSize := min(len(users[i]), reclaimUserPreviewLimit)
		candidates[i].AssociatedUsers = make([]model.UserInfo, 0, previewSize)
		for _, id := range slices.Sorted(maps.Keys(users[i]))[:previewSize] {
			candidates[i].AssociatedUsers = append(candidates[i].AssociatedUsers, users[i][id])
		}
	}
	return nil
}
