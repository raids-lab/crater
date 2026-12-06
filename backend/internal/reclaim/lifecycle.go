package reclaim

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/raids-lab/crater/internal/kthena"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func snapshotUse(ref Reference, at time.Time) model.DataReclaimReference {
	return model.DataReclaimReference{
		ID: uuid.NewString(), StorageKey: storageKey(), Kind: ref.Kind,
		Namespace: ref.Namespace, Name: ref.Name, CreatedAt: at, Confirmed: true,
	}
}

func addSnapshotUse(uses []model.DataReclaimReference, ref Reference, at time.Time) []model.DataReclaimReference {
	for _, use := range uses {
		if use.StorageKey == storageKey() && use.Kind == ref.Kind && use.Namespace == ref.Namespace && use.Name == ref.Name {
			return uses
		}
	}
	return append(uses, snapshotUse(ref, at))
}

// 监听作业和镜像构建状态变化，及时释放占用。
func (service *Service) watchLifecycle(ctx context.Context) {
	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[Reference]())
	defer queue.ShutDown()
	go func() {
		<-ctx.Done()
		queue.ShutDown()
	}()

	factory := dynamicinformer.NewDynamicSharedInformerFactory(service.dynamic, 0)
	enqueue := func(raw any) {
		if wrapped, ok := raw.(cache.DeletedFinalStateUnknown); ok {
			raw = wrapped.Obj
		}
		if obj, ok := raw.(*unstructured.Unstructured); ok {
			queue.Add(Reference{Kind: volcanoJobKind, Namespace: obj.GetNamespace(), Name: obj.GetName()})
		}
	}
	_, err := factory.ForResource(volcanoJobResource).Informer().AddEventHandler(cache.ResourceEventHandlerDetailedFuncs{
		AddFunc: func(raw any, initial bool) {
			if !initial {
				enqueue(raw)
			}
		},
		UpdateFunc: func(old, current any) {
			before, beforeOK := old.(*unstructured.Unstructured)
			after, afterOK := current.(*unstructured.Unstructured)
			if beforeOK && afterOK && volcanoJobFinished(before) != volcanoJobFinished(after) {
				enqueue(current)
			}
		},
		DeleteFunc: enqueue,
	})
	if err != nil {
		klog.Warningf("Idle data reclaim Volcano Job watch: %v", err)
	}
	go service.watchModelServings(ctx, queue)
	factory.Start(ctx.Done())
	go service.watchImageBuilds(ctx, queue)
	go service.recheckWorkloadsAtMidnight(ctx, queue)
	// Restart recovery also checks releases missed while the backend was stopped.
	if err := enqueueStoredWorkloads(ctx, queue); err != nil {
		klog.Warningf("Could not recover idle data reclaim workload registrations: %v", err)
	}
	for {
		ref, stopped := queue.Get()
		if stopped {
			return
		}
		if err := service.reconcileWorkload(ctx, ref); err != nil {
			klog.V(workloadReconcileLogLevel).Infof("Idle data reclaim lifecycle %v: %v", ref, err)
			queue.AddRateLimited(ref)
		} else {
			queue.Forget(ref)
		}
		queue.Done(ref)
	}
}

func enqueueStoredWorkloads(ctx context.Context, queue workqueue.TypedRateLimitingInterface[Reference]) error {
	var rows []model.Dataset
	err := query.GetDB().WithContext(ctx).Unscoped().Select("reclaim_info").
		Where("reclaim_info->'uses' IS NOT NULL").Find(&rows).Error
	if err != nil {
		return err
	}
	for i := range rows {
		for _, use := range rows[i].ReclaimInfo.Data().Uses {
			if use.StorageKey == storageKey() && trackedWorkloadKind(use.Kind) {
				queue.Add(Reference{Kind: use.Kind, Namespace: use.Namespace, Name: use.Name})
			}
		}
	}
	return nil
}

func registeredWorkload(tx *gorm.DB, ref Reference) *gorm.DB {
	selector, _ := json.Marshal(map[string]any{"uses": []map[string]string{{
		"storageKey": storageKey(), "kind": ref.Kind, "namespace": ref.Namespace, "name": ref.Name,
	}}})
	return tx.Unscoped().Model(&model.Dataset{}).Where("reclaim_info @> CAST(? AS jsonb)", string(selector))
}

func (service *Service) reconcileWorkload(ctx context.Context, ref Reference) error {
	ctx, cancel := context.WithTimeout(ctx, workloadReconcileTimeout)
	defer cancel()
	db := query.GetDB().WithContext(ctx)
	var ids []uint
	if err := registeredWorkload(db, ref).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return err
	}
	started := time.Now().UTC()
	obj, finished, err := service.getWorkload(ctx, ref)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	missing := obj == nil
	if missing || finished {
		if err := service.verifyWorkloadPodsStopped(ctx, ref); err != nil {
			return err
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []model.Dataset
		if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", ids).
			Order("id").Find(&rows).Error; err != nil {
			return err
		}
		return updateUses(tx, rows, storageKey(), func(use model.DataReclaimReference) (bool, bool) {
			useRef := Reference{Kind: use.Kind, Namespace: use.Namespace, Name: use.Name}
			if useRef != ref || !use.CreatedAt.Before(started) {
				return false, false
			}
			if missing {
				return use.Confirmed, false
			}
			if !use.Confirmed && obj.GetAnnotations()[registrationAnnotation] != use.ID {
				return false, false
			}
			return finished, true
		})
	})
}

func (service *Service) getWorkload(ctx context.Context, ref Reference) (obj metav1.Object, finished bool, err error) {
	if ref.Kind == kthena.ServingKind {
		obj, err := service.dynamic.Resource(modelServingResource).Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil || !kthena.IsNative(obj) {
			return nil, false, err
		}
		return obj, servingStorageReleased(obj), nil
	}
	if ref.Kind == imageBuildJobKind {
		job, err := service.kube.BatchV1().Jobs(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if err != nil || !isDockerfileBuild(job) {
			return nil, false, err
		}
		return job, imageBuildFinished(job), nil
	}
	job, err := service.dynamic.Resource(volcanoJobResource).Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	if err != nil {
		return nil, false, err
	}
	return job, volcanoJobFinished(job), nil
}

func (service *Service) verifyWorkloadPodsStopped(ctx context.Context, ref Reference) error {
	label := volcanoJobNameLabel
	if ref.Kind == kthena.ServingKind {
		label = kthena.ServingNameLabel
	}
	if ref.Kind == imageBuildJobKind {
		label = nativeJobNameLabel
	}
	selector := labels.Set{label: ref.Name}.AsSelector().String()
	pods, err := service.kube.CoreV1().Pods(ref.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return err
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if !workloadPodStopped(pod) && podBelongsToWorkload(pod, ref) {
			return fmt.Errorf("job %s/%s still has an active Pod", ref.Namespace, ref.Name)
		}
	}
	return nil
}

func podBelongsToWorkload(pod *v1.Pod, ref Reference) bool {
	if ref.Kind == kthena.ServingKind {
		return pod.Labels[kthena.ManagedByLabel] == kthena.ManagedByValue && pod.Labels[kthena.ServingNameLabel] == ref.Name
	}
	if ref.Kind == imageBuildJobKind {
		owner := imageBuildPodOwner(pod)
		return owner != nil && owner.Name == ref.Name
	}
	owner := metav1.GetControllerOfNoCopy(pod)
	return owner != nil && volcanoPodOwner(pod.Namespace, owner) == ref
}

func volcanoPodOwner(namespace string, owner *metav1.OwnerReference) Reference {
	if owner.Kind == "Job" && owner.APIVersion == "batch.volcano.sh/v1alpha1" &&
		owner.Controller != nil && *owner.Controller {
		return Reference{Kind: volcanoJobKind, Namespace: namespace, Name: owner.Name}
	}
	return Reference{}
}

const (
	workloadReconcileLogLevel = 4
	workloadReconcileTimeout  = 10 * time.Second
	midnightCheckTimeout      = 15 * time.Second
	shanghaiOffsetSeconds     = 8 * 60 * 60
)

var reclaimTimeZone = time.FixedZone("Asia/Shanghai", shanghaiOffsetSeconds)

func nextMidnight(now time.Time) time.Time {
	local := now.In(reclaimTimeZone)
	return time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, reclaimTimeZone)
}

// 每天北京时间零点复查已有作业占用，补上丢失的结束事件。
// 复用生命周期队列，按作业去重后检查 Kubernetes 状态并释放已确认结束的占用。
func (service *Service) recheckWorkloadsAtMidnight(ctx context.Context, queue workqueue.TypedRateLimitingInterface[Reference]) {
	due := nextMidnight(time.Now())
	for waitForReclaim(ctx, nil, &due) {
		checkCtx, cancel := context.WithTimeout(ctx, midnightCheckTimeout)
		err := enqueueStoredWorkloads(checkCtx, queue)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			klog.Warningf("Could not enqueue the midnight reclaim occupancy check: %v", err)
			due = time.Now().Add(reclaimRetryDelay)
			continue
		}
		due = nextMidnight(time.Now())
	}
}
