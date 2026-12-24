package reclaim

import (
	"context"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

var protectedStates = []model.DataReclaimState{
	model.DataReclaimDeleting, model.DataReclaimFailed,
}

var settings atomic.Pointer[config.Config]

func Configure(cfg *config.Config) {
	settings.Store(cfg)
}

func Enabled() bool {
	cfg := settings.Load()
	return cfg != nil && cfg.Storage.Reclaim.Enabled && storageKey() != ""
}

func Protecting() bool {
	return storageKey() != ""
}

func storageKey() string {
	cfg := settings.Load()
	if cfg == nil {
		return ""
	}
	return strings.TrimSpace(cfg.Storage.Reclaim.StorageKey)
}

func PublicPath(relative string) string {
	cfg := settings.Load()
	if cfg == nil {
		return ""
	}
	return path.Join(cfg.Storage.Prefix.Public, relative)
}

// DownloadPath translates the download record's logical root to the shared filesystem.
func DownloadPath(raw string) (string, error) {
	relative, err := StoragePath(raw)
	if err != nil {
		return "", err
	}
	public, err := StoragePath(PublicPath(""))
	if err != nil {
		return "", err
	}
	if public != "" && (relative == public || strings.HasPrefix(relative, public+"/")) {
		return relative, nil
	}
	if relative == "public" {
		return StoragePath(PublicPath(""))
	}
	if strings.HasPrefix(relative, "public/") {
		return StoragePath(PublicPath(strings.TrimPrefix(relative, "public/")))
	}
	return relative, nil
}

func inManagedTree(relative string) bool {
	cfg := settings.Load()
	if cfg == nil {
		return false
	}
	prefixes := cfg.Storage.Prefix
	for _, raw := range []string{prefixes.Public, prefixes.User, prefixes.Account} {
		if root, err := StoragePath(raw); err == nil && root != "" && overlaps(relative, root) {
			return true
		}
	}
	return false
}

// SafeResourceDirectory excludes storage roots, personal/account home directories,
// public collections, repository namespaces and configured protected directories.
func SafeResourceDirectory(relative string) bool {
	cfg := settings.Load()
	if cfg == nil || strings.TrimSpace(relative) != relative {
		return false
	}
	canonical, err := StoragePath(relative)
	if err != nil || canonical != relative || relative == "" {
		return false
	}
	prefixes := cfg.Storage.Prefix
	private, valid := privateResourceDirectory(relative, prefixes.User, prefixes.Account)
	if !valid {
		return false
	}
	public, err := StoragePath(prefixes.Public)
	if err != nil || public == "" {
		return private
	}
	if relative == public {
		return false
	}
	sub, ok := strings.CutPrefix(relative, public+"/")
	if !ok {
		return private
	}
	return publicResourceDirectory(relative, sub, cfg.Storage.BlockedPublicPaths)
}

// A private path must be below a home directory, even when storage prefixes overlap.
func privateResourceDirectory(relative, userRoot, accountRoot string) (allowed, valid bool) {
	for _, raw := range []string{userRoot, accountRoot} {
		root, err := StoragePath(raw)
		if err != nil || root == "" {
			continue
		}
		if overlaps(relative, root) {
			sub, ok := strings.CutPrefix(relative, root+"/")
			if !ok || !strings.Contains(sub, "/") {
				return false, false
			}
			allowed = true
		}
	}
	return allowed, true
}

func publicResourceDirectory(relative, sub string, blockedPaths []string) bool {
	for _, section := range []string{"Models", "Datasets"} {
		if sub == section || (strings.HasPrefix(sub, section+"/") && strings.Count(sub, "/") < 2) {
			return false
		}
	}
	for _, blocked := range blockedPaths {
		if p, err := DownloadPath(blocked); err == nil && (p == relative || strings.HasPrefix(p, relative+"/")) {
			return false
		}
	}
	return true
}

type Reference struct {
	Kind      string
	Namespace string
	Name      string
	ReadOnly  bool
}

type Reservation struct {
	db        *gorm.DB
	key       string
	id        string
	rows      []uint
	temporary bool
}

func (reservation Reservation) database() *gorm.DB {
	if reservation.db != nil {
		return reservation.db
	}
	return query.GetDB()
}

func BeginUse(ctx context.Context, ref Reference, rawPaths ...string) (Reservation, error) {
	return BeginUseWithDB(ctx, nil, ref, rawPaths...)
}

func managedMounts(rawPaths []string) (*pathIndex, error) {
	var mounts pathIndex
	for _, raw := range rawPaths {
		relative, err := DownloadPath(raw)
		if err != nil {
			return nil, bizerr.BadRequest.ParameterError.Wrap(err, "invalid managed storage path")
		}
		if inManagedTree(relative) {
			mounts.add(relative)
		}
	}
	return &mounts, nil
}

// BeginUseWithDB acquires and releases the reservation in the caller's database.
// A nil db uses the application's default database connection.
func BeginUseWithDB(ctx context.Context, db *gorm.DB, ref Reference, rawPaths ...string) (Reservation, error) {
	key := storageKey()
	if key == "" || (ref.Kind != "" && !trackedWorkloadKind(ref.Kind)) {
		return Reservation{}, nil
	}
	mounts, err := managedMounts(rawPaths)
	if err != nil {
		return Reservation{}, err
	}
	paths := mounts.roots("")
	if len(paths) == 0 {
		return Reservation{}, nil
	}
	registration := model.DataReclaimReference{
		ID: uuid.NewString(), StorageKey: key, Kind: ref.Kind, Namespace: ref.Namespace, Name: ref.Name,
		ReadOnly: ref.ReadOnly,
	}
	reservation := Reservation{db: db, key: key, id: registration.ID, temporary: ref.Kind == ""}
	if reservation.temporary {
		registration.RequestOwner = currentRequestOwner()
	}
	err = reservation.database().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		rows, err := lockDatasets(tx, paths)
		if err != nil {
			return err
		}
		registration.CreatedAt = time.Now().UTC()
		for i := range rows {
			row := &rows[i]
			info := row.ReclaimInfo.Data()
			if op := info.Operation; op != nil && mounts.overlaps(op.Path) {
				before := op.State
				if err := checkOperationBeforeUse(tx, op, &registration, paths); err != nil {
					return err
				}
				if err := logReclaimResult(tx, row, before); err != nil {
					return err
				}
			}
			if ref.Kind != "" {
				info.IdleStorageKey = key
				row.ReclaimIdleSince = nil
			}
			info.Uses = append(info.Uses, registration)
			setReclaimInfo(row, &info)
			reservation.rows = append(reservation.rows, row.ID)
		}
		return saveDatasetReclaim(tx, rows)
	})
	return reservation, err
}

func checkOperationBeforeUse(tx *gorm.DB, op *model.DataReclaimOperation, use *model.DataReclaimReference, paths []string) error {
	switch op.State {
	case model.DataReclaimDeleting, model.DataReclaimFailed:
		return bizerr.Conflict.ResourceStatusError.New("Resource cleanup is in progress or awaiting retry. Try again after cleanup completes.")
	case model.DataReclaimQueued:
		if !use.ReadOnly {
			markCancelled(op, "resource used again after confirmation")
		}
	}
	if use.Kind != "" && op.StorageKey == use.StorageKey && op.ReclaimedAt != nil {
		return checkReclaimedPath(tx, op, paths)
	}
	return nil
}

func checkReclaimedPath(tx *gorm.DB, op *model.DataReclaimOperation, paths []string) error {
	for _, mounted := range paths {
		if mounted != op.Path && !strings.HasPrefix(mounted, op.Path+"/") {
			continue
		}
		var registered []model.Dataset
		if err := matchingPaths(tx.Model(&model.Dataset{}), "url", []string{op.Path}).
			Where("created_at > ?", *op.ReclaimedAt).Select("url").Find(&registered).Error; err != nil {
			return err
		}
		for i := range registered {
			if p, err := datasetStoragePath(registered[i].URL); err == nil && p == op.Path {
				return nil
			}
		}
		var updated []model.ModelDownload
		err := matchingDownloads(tx, []string{op.Path}).Where("status = ? AND updated_at > ? AND deleted_at IS NULL",
			model.ModelDownloadStatusReady, *op.ReclaimedAt).Select("path").Find(&updated).Error
		if err != nil {
			return err
		}
		for i := range updated {
			if canonical, err := DownloadPath(updated[i].Path); err == nil && canonical == op.Path {
				return nil
			}
		}
		return bizerr.Conflict.ResourceStatusError.New("The mounted resource was reclaimed. Download it again before mounting this path.")
	}
	return nil
}

const (
	registrationAnnotation   = "crater.raids-lab.github.io/data-reclaim-registration"
	reservationUpdateTimeout = 10 * time.Second
)

// BindSubmission lets the watcher correlate an ambiguous Kubernetes response
// with this specific request, even when workload names have been reused.
func (reservation Reservation) BindSubmission(object metav1.Object) {
	annotations := object.GetAnnotations()
	if len(reservation.rows) == 0 {
		if _, exists := annotations[registrationAnnotation]; exists {
			delete(annotations, registrationAnnotation)
			object.SetAnnotations(annotations)
		}
		return
	}
	if annotations == nil {
		annotations = make(map[string]string)
	}
	annotations[registrationAnnotation] = reservation.id
	object.SetAnnotations(annotations)
}

func (reservation Reservation) Release() {
	reservation.finish(false)
}

// CompleteSubmission retains unknown results until a controller confirms the outcome.
func (reservation Reservation) CompleteSubmission(err error) {
	if err == nil {
		reservation.finish(true)
	} else if apierrors.IsInvalid(err) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) ||
		apierrors.IsBadRequest(err) || apierrors.IsMethodNotSupported(err) || apierrors.IsAlreadyExists(err) {
		reservation.Release()
	}
}

func (reservation Reservation) finish(confirm bool) {
	if len(reservation.rows) == 0 {
		return
	}
	if err := reservation.update(confirm); err != nil {
		klog.Warningf("Could not update data reclaim registration %s: %v", reservation.id, err)
		if reservation.temporary && !confirm {
			reservation.retryRelease()
		}
	}
}

func (reservation Reservation) retryRelease() {
	time.AfterFunc(reclaimRetryDelay, func() {
		if err := reservation.update(false); err != nil {
			reservation.retryRelease()
		}
	})
}

func (reservation Reservation) update(confirm bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), reservationUpdateTimeout)
	defer cancel()
	return reservation.database().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []model.Dataset
		if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", reservation.rows).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		return updateUses(tx, rows, reservation.key, func(use model.DataReclaimReference) (bool, bool) {
			return !confirm && use.ID == reservation.id, confirm && use.ID == reservation.id
		})
	})
}

func updateUses(tx *gorm.DB, rows []model.Dataset, key string, decide func(model.DataReclaimReference) (release, confirm bool)) error {
	var changed []model.Dataset
	now := time.Now().UTC()
	for i := range rows {
		row := &rows[i]
		info := row.ReclaimInfo.Data()
		previous := workloadUseCount(info.Uses)
		dirty := false
		uses := info.Uses[:0]
		for _, use := range info.Uses {
			release, confirm := false, false
			if use.StorageKey == key {
				release, confirm = decide(use)
			}
			if release {
				dirty = true
				continue
			}
			if confirm && !use.Confirmed {
				use.Confirmed = true
				dirty = true
			}
			uses = append(uses, use)
		}
		if !dirty {
			continue
		}
		info.Uses = uses
		if previous > 0 && workloadUseCount(info.Uses) == 0 {
			row.ReclaimIdleSince = &now
			info.IdleStorageKey = key
		}
		setReclaimInfo(row, &info)
		changed = append(changed, *row)
	}
	return saveDatasetReclaim(tx, changed)
}

func trackedWorkloadKind(kind string) bool {
	return kind == volcanoJobKind || kind == imageBuildJobKind
}

// 作业和镜像构建的挂载参与空闲计时，文件请求等临时保护只阻止并发回收。
func workloadUseCount(uses []model.DataReclaimReference) int {
	count := 0
	for _, use := range uses {
		if trackedWorkloadKind(use.Kind) {
			count++
		}
	}
	return count
}

func BeginDownloadUse(ctx context.Context, raw string) (Reservation, error) {
	return BeginUse(ctx, Reference{}, raw)
}

// BeginVolcanoJob 在提交前登记最终挂载路径，作业结束后由生命周期监听解除占用。
func BeginVolcanoJob(ctx context.Context, job *batch.Job) (Reservation, error) {
	if storageKey() == "" {
		return Reservation{}, nil
	}
	var paths []string
	for i := range job.Spec.Tasks {
		paths = append(paths, podPaths(&job.Spec.Tasks[i].Template.Spec, configuredSharedClaim)...)
	}
	return BeginUse(ctx, Reference{Kind: volcanoJobKind, Namespace: job.Namespace, Name: job.Name}, paths...)
}

func configuredSharedClaim(claim string) bool {
	cfg := settings.Load().Storage.PVC
	return claim == cfg.ReadWriteMany || (cfg.ReadOnlyMany != nil && claim == *cfg.ReadOnlyMany)
}

func podPaths(spec *v1.PodSpec, managedClaim func(string) bool) []string {
	return mapPodPaths(spec, func(claim, subPath string) (string, bool) {
		return subPath, managedClaim(claim)
	})
}

func mapPodPaths(spec *v1.PodSpec, project func(string, string) (string, bool)) []string {
	volumes := make(map[string]string)
	for i := range spec.Volumes {
		volume := &spec.Volumes[i]
		if claim := volume.PersistentVolumeClaim; claim != nil {
			volumes[volume.Name] = claim.ClaimName
		}
	}
	var paths []string
	add := func(mount v1.VolumeMount, subPath string) {
		if claim, exists := volumes[mount.Name]; exists {
			if relative, applies := project(claim, subPath); applies {
				paths = append(paths, relative)
			}
		}
	}
	for _, containers := range [][]v1.Container{spec.InitContainers, spec.Containers} {
		for i := range containers {
			for _, mount := range containers[i].VolumeMounts {
				subPath := mount.SubPath
				if mount.SubPathExpr != "" {
					subPath = ""
				}
				add(mount, subPath)
			}
		}
	}
	for i := range spec.EphemeralContainers {
		for _, mount := range spec.EphemeralContainers[i].VolumeMounts {
			add(mount, "")
		}
	}
	return paths
}
