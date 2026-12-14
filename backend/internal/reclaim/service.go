package reclaim

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	v1 "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	reclaimRetryDelay  = 30 * time.Second
	MaxBatchSize       = 5000
	maxCleanupAttempts = 3
	storageScanTimeout = 12 * time.Second
)

type Service struct {
	kube    kubernetes.Interface
	dynamic dynamic.Interface
	wake    chan struct{}
}

func NewService(kube kubernetes.Interface, client dynamic.Interface) *Service {
	return &Service{kube: kube, dynamic: client, wake: make(chan struct{}, 1)}
}

// signalWorker 在当前后端进程内唤醒回收执行者。
func (service *Service) signalWorker() {
	select {
	case service.wake <- struct{}{}:
	default:
	}
}

type Filter struct {
	Days     int                    `json:"days" form:"days"`
	Category model.DownloadCategory `json:"category" form:"category"`
}

func (filter Filter) Validate() error {
	switch filter.Days {
	case 0, 7, 15, 30, 90, 365: //nolint:mnd // These are the supported idle-day filter choices.
	default:
		return bizerr.BadRequest.ParameterError.New("Choose all idle resources or 7, 15, 30, 90, or 365 idle days.")
	}
	if filter.Category != "" && filter.Category != model.DownloadCategoryModel && filter.Category != model.DownloadCategoryDataset {
		return bizerr.BadRequest.ParameterError.New("Unsupported resource type.")
	}
	return nil
}

func addDatabaseWorkloads(tx *gorm.DB, scanned *snapshot) error {
	cfg := settings.Load()
	managedClaim := func(claim string) bool {
		return claim == cfg.Storage.PVC.ReadWriteMany || (cfg.Storage.PVC.ReadOnlyMany != nil && claim == *cfg.Storage.PVC.ReadOnlyMany)
	}
	add := func(spec *v1.PodSpec) {
		for _, raw := range podPaths(spec, managedClaim) {
			relative, err := StoragePath(raw)
			if err != nil {
				scanned.paths.add("")
				return
			}
			scanned.paths.add(relative)
		}
	}
	var jobs []model.Job
	if err := tx.Select("attributes").Where("status = ?", model.Prequeue).Find(&jobs).Error; err != nil {
		return err
	}
	for i := range jobs {
		if job := jobs[i].Attributes.Data(); job != nil {
			for task := range job.Spec.Tasks {
				add(&job.Spec.Tasks[task].Template.Spec)
			}
		} else {
			scanned.paths.add("")
		}
	}
	return nil
}

type candidateTree struct {
	children map[string]*candidateTree
	value    *Candidate
}

func (tree *candidateTree) add(candidate *Candidate) {
	node := tree
	for _, part := range segments(candidate.Path) {
		if node.children == nil {
			node.children = make(map[string]*candidateTree)
		}
		if node.children[part] == nil {
			node.children[part] = &candidateTree{}
		}
		node = node.children[part]
	}
	node.value = candidate
}

func (tree *candidateTree) collect(occupied *pathIndex, result *[]Candidate) {
	if occupied != nil && occupied.covered {
		return
	}
	if tree.value != nil && (occupied == nil || len(occupied.children) == 0) {
		*result = append(*result, *tree.value)
	}
	for part, child := range tree.children {
		child.collect(occupied.below(part), result)
	}
}

func (filter Filter) matchesCandidate(candidate *Candidate, idleCutoff time.Time) bool {
	if candidate.IdleSince.IsZero() || candidate.IdleSince.After(idleCutoff) ||
		filter.Category != "" && candidate.Category != filter.Category {
		return false
	}
	return candidate.operation == nil || candidate.operation.State != model.DataReclaimQueued
}

func (data *catalog) matchingCandidates(filter Filter, now time.Time) []Candidate {
	cutoff := now.AddDate(0, 0, -filter.Days)
	var tree candidateTree
	for _, candidate := range data.candidates {
		if filter.matchesCandidate(candidate, cutoff) {
			tree.add(candidate)
		}
	}
	result := make([]Candidate, 0)
	tree.collect(&data.blocked, &result)
	for i := range data.tasks {
		task := &data.tasks[i]
		if filter.Category != "" && task.Category != filter.Category {
			continue
		}
		if filter.Days != 0 && (task.IdleSince.IsZero() || task.IdleSince.After(cutoff)) {
			continue
		}
		result = append(result, *task)
	}
	sort.Slice(result, func(first, second int) bool { return result[first].Path < result[second].Path })
	return result
}

func (service *Service) Candidates(ctx context.Context, filter Filter) ([]Candidate, bool, error) {
	if err := filter.Validate(); err != nil {
		return nil, false, err
	}
	service.refreshTemporaryUses(ctx, nil)
	tx := query.GetDB().WithContext(ctx)
	data, err := loadCatalog(tx)
	if err != nil {
		return nil, false, err
	}
	items := data.matchingCandidates(filter, time.Now().UTC())
	items, unavailable := verifyCandidateDirectories(ctx, items)
	return items, unavailable, attachAssociatedUsers(tx, items)
}

func (service *Service) batchSnapshot(ctx context.Context) (*snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, storageScanTimeout)
	defer cancel()
	scanned, err := service.scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("verify storage occupancy: %w", err)
	}
	if err := addDatabaseWorkloads(query.GetDB().WithContext(ctx), scanned); err != nil {
		return nil, err
	}
	return scanned, nil
}

// initializeIdleBaseline records current mounts and rechecks previously stored
// references when their mount scope can now be verified more precisely.
func (service *Service) initializeIdleBaseline(ctx context.Context) error {
	db := query.GetDB().WithContext(ctx)
	var count int64
	if err := resourceDatasets(db).Count(&count).Error; err != nil || count == 0 {
		return err
	}
	scanCtx, cancel := context.WithTimeout(ctx, storageScanTimeout)
	defer cancel()
	scanned, err := service.scan(scanCtx)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []model.Dataset
		if err := resourceDatasets(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		var changed []model.Dataset
		for i := range rows {
			if reconcileBaselineDataset(&rows[i], scanned, now) {
				changed = append(changed, rows[i])
			}
		}
		return saveDatasetReclaim(tx, changed)
	})
}

func reconcileBaselineDataset(row *model.Dataset, scanned *snapshot, now time.Time) bool {
	relative, pathErr := datasetStoragePath(row.URL)
	if errors.Is(pathErr, errEmptyDatasetPath) {
		return clearEmptyDatasetBaseline(row)
	}
	info := row.ReclaimInfo.Data()
	havePath := pathErr == nil && inManagedTree(relative)
	changed := info.NeedsBaseline
	uses := info.Uses[:0]
	for _, use := range info.Uses {
		// 清除旧版登记的其他工作负载占用，保留请求和其他存储的登记。
		if use.StorageKey == storageKey() && use.Kind != "" && !trackedWorkloadKind(use.Kind) {
			changed = true
			continue
		}
		uses = append(uses, use)
	}
	info.Uses = uses
	if havePath {
		for ref, paths := range scanned.mounts {
			if paths.overlaps(relative) {
				before := len(info.Uses)
				info.Uses = addSnapshotUse(info.Uses, ref, now)
				changed = changed || len(info.Uses) != before
			}
		}
	}
	if !changed {
		return false
	}
	info.IdleStorageKey = storageKey()
	info.NeedsBaseline = false
	if workloadUseCount(info.Uses) == 0 {
		row.ReclaimIdleSince = &now
	} else {
		row.ReclaimIdleSince = nil
	}
	setReclaimInfo(row, &info)
	return true
}

// 空地址没有可登记的目录，清除旧扫描误记的占用并保留软删除状态。
func clearEmptyDatasetBaseline(row *model.Dataset) bool {
	info := row.ReclaimInfo.Data()
	if len(info.Uses) == 0 && !info.NeedsBaseline && row.ReclaimIdleSince == nil {
		return false
	}
	info.Uses = nil
	info.NeedsBaseline = false
	row.ReclaimIdleSince = nil
	setReclaimInfo(row, &info)
	return true
}

// Storage checks are batched. Keep retryable tasks visible during storage outages.
func verifyCandidateDirectories(ctx context.Context, items []Candidate) ([]Candidate, bool) {
	var paths []string
	for i := range items {
		if items[i].needsIdentity {
			paths = append(paths, items[i].Path)
		}
	}
	if len(paths) == 0 {
		return items, false
	}
	client := reclaimStorageClient()
	unavailable := false
	identities := make(map[string]string)
	for batch := range slices.Chunk(paths, downloadLookupBatchSize) {
		found, err := client.ReclaimDirectories(ctx, batch)
		if err != nil {
			unavailable = true
			klog.Warningf("Could not check reclaim directories: %v", err)
			break
		}
		for p, id := range found {
			identities[p] = id
		}
	}
	result := items[:0]
	for i := range items {
		item := &items[i]
		if item.needsIdentity {
			item.Identity = identities[item.Path]
			if item.Identity == "" {
				continue
			}
		}
		result = append(result, *item)
	}
	return result, unavailable
}
