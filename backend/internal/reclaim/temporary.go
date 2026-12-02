package reclaim

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func currentRequestOwner() *model.DataReclaimRequestOwner {
	owner := &model.DataReclaimRequestOwner{
		Namespace: os.Getenv("CRATER_RECLAIM_POD_NAMESPACE"),
		Pod:       os.Getenv("CRATER_RECLAIM_POD_NAME"),
		PodUID:    os.Getenv("CRATER_RECLAIM_POD_UID"),
		Container: os.Getenv("CRATER_RECLAIM_CONTAINER"),
	}
	if owner.Namespace == "" || owner.Pod == "" || owner.PodUID == "" || owner.Container == "" {
		return nil
	}
	return owner
}

func requestOwnerExited(use *model.DataReclaimReference, pod *v1.Pod) bool {
	owner := use.RequestOwner
	if owner == nil || pod == nil || owner.PodUID == "" || string(pod.UID) != owner.PodUID || use.CreatedAt.IsZero() {
		return false
	}
	for i := range pod.Status.ContainerStatuses {
		status := &pod.Status.ContainerStatuses[i]
		if status.Name != owner.Container {
			continue
		}
		// 如果新容器也可能是登记来源，保留占用。
		if running := status.State.Running; running != nil && !use.CreatedAt.Before(running.StartedAt.Time) {
			return false
		}
		return terminationCoversUse(status.State.Terminated, use.CreatedAt) ||
			terminationCoversUse(status.LastTerminationState.Terminated, use.CreatedAt)
	}
	return false
}

func terminationCoversUse(terminated *v1.ContainerStateTerminated, registeredAt time.Time) bool {
	return terminated != nil && terminated.ContainerID != "" && !terminated.StartedAt.IsZero() &&
		!terminated.FinishedAt.IsZero() && !registeredAt.Before(terminated.StartedAt.Time) &&
		registeredAt.Before(terminated.FinishedAt.Time)
}

// refreshTemporaryUses 只释放能核实容器已退出的请求占用。nil 表示核对本存储的全部登记。
func (service *Service) refreshTemporaryUses(ctx context.Context, paths []string) {
	key := storageKey()
	if key == "" || service.kube == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, storageScanTimeout)
	defer cancel()
	if err := service.recoverTemporaryUses(ctx, query.GetDB(), key, paths); err != nil {
		klog.Warningf("Could not recover temporary data reclaim registrations: %v", err)
	}
}

func (service *Service) recoverTemporaryUses(ctx context.Context, db *gorm.DB, key string, paths []string) error {
	db = db.WithContext(ctx)
	matching := resourceDatasets(db)
	if paths != nil {
		matching = matchingPaths(matching, "url", paths)
	}
	if db.Name() == postgresDialect {
		filter := map[string][]map[string]any{"uses": {{"storageKey": key, "requestOwner": struct{}{}}}}
		encoded, err := json.Marshal(filter)
		if err != nil {
			return err
		}
		matching = matching.Where("reclaim_info @> CAST(? AS jsonb)", string(encoded))
	}

	var rows []model.Dataset
	if err := matching.Select("id", "reclaim_info").Find(&rows).Error; err != nil {
		return err
	}

	rowIDs, released := service.exitedTemporaryUses(ctx, key, rows)
	if len(rowIDs) == 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var fresh []model.Dataset
		if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ?", rowIDs).Order("id").Find(&fresh).Error; err != nil {
			return err
		}
		return updateUses(tx, fresh, key, func(use model.DataReclaimReference) (bool, bool) {
			_, exited := released[use.ID]
			return exited && use.Kind == "", false
		})
	})
}

func (service *Service) exitedTemporaryUses(
	ctx context.Context, key string, rows []model.Dataset,
) (rowIDs []uint, released map[string]struct{}) {
	pods := make(map[types.NamespacedName]*v1.Pod)
	released = make(map[string]struct{})
	for i := range rows {
		row := &rows[i]
		changed := false
		uses := row.ReclaimInfo.Data().Uses
		for i := range uses {
			use := &uses[i]
			owner := use.RequestOwner
			if use.Kind != "" || use.StorageKey != key || owner == nil {
				continue
			}
			name := types.NamespacedName{Namespace: owner.Namespace, Name: owner.Pod}
			pod, checked := pods[name]
			if !checked {
				var err error
				pod, err = service.kube.CoreV1().Pods(name.Namespace).Get(ctx, name.Name, metav1.GetOptions{})
				if err != nil {
					pod = nil
				}
				pods[name] = pod
			}
			if requestOwnerExited(use, pod) {
				released[use.ID] = struct{}{}
				changed = true
			}
		}
		if changed {
			rowIDs = append(rowIDs, row.ID)
		}
	}
	return rowIDs, released
}

func (service *Service) refreshBatchTemporaryUses(ctx context.Context, rows []model.Dataset) {
	paths := make([]string, 0, len(rows))
	for i := range rows {
		paths = append(paths, rows[i].ReclaimInfo.Data().Operation.Path)
	}
	service.refreshTemporaryUses(ctx, paths)
}
