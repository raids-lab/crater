package reclaim

import (
	"context"
	"errors"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workloadlock"
)

const (
	deploymentKind  = "Deployment"
	instanceLabel   = "crater.raids.io/service-instance"
	serviceName     = "crater.raids.io/service-name"
	managedLabel    = "crater.raids.io/managed-by"
	serviceSelector = managedLabel + "=custom-service"
	submitWindow    = 30 * time.Second
	ambiguityGrace  = 5 * time.Minute
)

func deploymentRef(ns, name, id string) Reference {
	return Reference{Kind: deploymentKind, Namespace: ns, Name: name, InstanceID: id}
}

func BeginDeployment(ctx context.Context, d *apps.Deployment, instanceID, baseRV string) (Reservation, error) {
	if instanceID == "" || instanceID != d.Labels[instanceLabel] {
		return Reservation{}, errors.New("invalid deployment instance")
	}
	aid, _ := strconv.ParseUint(d.Labels["crater.raids.io/account-id"], 10, 64)
	uid, _ := strconv.ParseUint(d.Labels["crater.raids.io/user-id"], 10, 64)
	meta := model.DataReclaimReference{AccountID: uint(aid), UserID: uint(uid), BaseResourceVersion: baseRV, InstanceID: instanceID}
	ref := deploymentRef(d.Namespace, d.Name, instanceID)
	r, err := beginUse(ctx, nil, ref, &meta, PodPaths(&d.Spec.Template.Spec)...)
	if r.deadline.IsZero() {
		r.deadline = time.Now().Add(submitWindow)
	}
	return r, err
}

func PodPaths(spec *v1.PodSpec) []string { return podPaths(spec, configuredSharedClaim) }

// SubmissionContext is called with the owner lock held, immediately before sending.
func (r *Reservation) SubmissionContext(ctx context.Context) (context.Context, context.CancelFunc, error) {
	stale := bizerr.Conflict.ResourceStatusError.New("The submission registration expired. Retry the operation")
	if !time.Now().Before(r.deadline) {
		return nil, nil, stale
	}
	if len(r.rows) > 0 {
		var rows []model.Dataset
		err := r.database().WithContext(ctx).Unscoped().Select("id", "reclaim_info").Where("id IN ?", r.rows).Find(&rows).Error
		if err != nil {
			return nil, nil, err
		}
		if len(rows) != len(r.rows) {
			return nil, nil, stale
		}
		for i := range rows {
			found := false
			uses := rows[i].ReclaimInfo.Data().Uses
			for j := range uses {
				use := &uses[j]
				if use.ID == r.id && use.StorageKey == r.key && use.SubmitDeadline != nil && time.Now().Before(*use.SubmitDeadline) {
					found = true
					break
				}
			}
			if !found {
				return nil, nil, stale
			}
		}
	}
	if !time.Now().Before(r.deadline) {
		return nil, nil, stale
	}
	bounded, cancel := context.WithDeadline(ctx, r.deadline)
	return bounded, cancel, nil
}

func matches(use *model.DataReclaimReference, ref Reference) bool {
	return use.Kind == ref.Kind && use.Namespace == ref.Namespace && use.Name == ref.Name && use.InstanceID == ref.InstanceID
}

func decisionForDeployment(use *model.DataReclaimReference, d *apps.Deployment, needed bool, now time.Time) (release, confirm bool) {
	if use.Confirmed {
		return !needed, false
	}
	if d != nil && d.Labels[instanceLabel] == use.InstanceID && d.Annotations[registrationAnnotation] == use.ID {
		return false, true
	}
	if needed || use.SubmitDeadline == nil || !now.After(use.SubmitDeadline.Add(ambiguityGrace)) {
		return false, false
	}
	// A missing object cannot fence an ambiguous create, or prove a late write lost.
	return d != nil && use.BaseResourceVersion != "" && d.ResourceVersion != "" && d.ResourceVersion != use.BaseResourceVersion &&
		d.Annotations[registrationAnnotation] != use.ID, false
}

// SyncDeploymentUses runs under the same owner lock as submission. Paths from old
// replicas (including terminating ones) remain protected until they disappear.
func SyncDeploymentUses(ctx context.Context, d *apps.Deployment, activePodPaths []string) error {
	if !Protecting() {
		return nil
	}
	ref := deploymentRef(d.Namespace, d.Name, d.Labels[instanceLabel])
	return syncDeployment(ctx, query.GetDB(), ref, d, activePodPaths)
}

func syncDeployment(ctx context.Context, db *gorm.DB, ref Reference, d *apps.Deployment, paths []string) error {
	if activeService(d, ref) {
		paths = append(paths, PodPaths(&d.Spec.Template.Spec)...)
	}
	var index pathIndex
	for _, raw := range paths {
		p, err := DownloadPath(raw)
		if err != nil {
			return err
		}
		index.add(p)
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []model.Dataset
		if err := registeredWorkload(tx, ref).Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		for i := range rows {
			path, err := datasetStoragePath(rows[i].URL)
			if err != nil {
				return err
			}
			needed := index.overlaps(path)
			kept := false
			if err := updateUses(tx, rows[i:i+1], storageKey(), func(use model.DataReclaimReference) (bool, bool) {
				if !matches(&use, ref) {
					return false, false
				}
				if use.Confirmed && kept {
					return true, false
				}
				release, confirm := decisionForDeployment(&use, d, needed, time.Now())
				if use.Confirmed && !release {
					kept = true
				}
				return release, confirm
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (service *Service) reconcileDeployment(ctx context.Context, ref Reference) error {
	db := query.GetDB().WithContext(ctx)
	var rows []model.Dataset
	if err := registeredWorkload(db, ref).Select("reclaim_info").Find(&rows).Error; err != nil {
		return err
	}
	aid, uid := registeredOwner(rows, ref)
	return workloadlock.With(ctx, aid, uid, func() error {
		dep, err := service.kube.AppsV1().Deployments(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			dep = nil
		} else if err != nil {
			return err
		}
		pods, err := service.kube.CoreV1().Pods(ref.Namespace).List(ctx, metav1.ListOptions{LabelSelector: instanceLabel +
			"=" + ref.InstanceID})
		if err != nil {
			return err
		}
		var paths []string
		for i := range pods.Items {
			p := &pods.Items[i]
			if !workloadPodStopped(p) && podBelongsToWorkload(p, ref) {
				paths = append(paths, PodPaths(&p.Spec)...)
			}
		}
		if activeService(dep, ref) &&
			(dep.Status.ObservedGeneration != dep.Generation || dep.Status.UpdatedReplicas != ptr.Deref(dep.Spec.Replicas, 1) ||
				dep.Status.Replicas != dep.Status.UpdatedReplicas) {
			return nil
		}
		return syncDeployment(ctx, db, ref, dep, paths)
	})
}

// Periodic recovery also covers a lost response without any Kubernetes watch event.
func recheckDeployments(ctx context.Context, q workqueue.TypedRateLimitingInterface[Reference]) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var rows []model.Dataset
			err := query.GetDB().WithContext(ctx).Unscoped().Select("reclaim_info").
				Where("reclaim_info @> CAST(? AS jsonb)", `{"uses":[{"kind":"Deployment"}]}`).Find(&rows).Error
			if err != nil {
				klog.Warningf("Could not recover service registrations: %v", err)
				continue
			}
			for i := range rows {
				uses := rows[i].ReclaimInfo.Data().Uses
				for j := range uses {
					u := &uses[j]
					if u.StorageKey == storageKey() && u.Kind == deploymentKind {
						q.Add(deploymentRef(u.Namespace, u.Name, u.InstanceID))
					}
				}
			}
		}
	}
}

func (result *snapshot) scanDeployments(ctx context.Context, kube kubernetes.Interface, ns string,
	managed map[string]claimProjection) error {
	list, err := kube.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{LabelSelector: serviceSelector})
	if err != nil {
		return err
	}
	for i := range list.Items {
		d := &list.Items[i]
		if d.DeletionTimestamp == nil && ptr.Deref(d.Spec.Replicas, 1) > 0 {
			result.addFor(deploymentRef(ns, d.Name, d.Labels[instanceLabel]), &d.Spec.Template.Spec, ns, managed)
		}
	}
	return nil
}
func (result *snapshot) scanDeploymentPods(ctx context.Context, kube kubernetes.Interface, ns string,
	managed map[string]claimProjection) error {
	list, err := kube.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: serviceSelector})
	if err != nil {
		return err
	}
	for i := range list.Items {
		p := &list.Items[i]
		if !workloadPodStopped(p) {
			result.addFor(deploymentRef(ns, p.Labels[serviceName], p.Labels[instanceLabel]), &p.Spec, ns, managed)
		}
	}
	return nil
}
func activeService(d *apps.Deployment, ref Reference) bool {
	return d != nil && d.Labels[instanceLabel] == ref.InstanceID && d.DeletionTimestamp == nil && ptr.Deref(d.Spec.Replicas, 1) > 0
}
func registeredOwner(rows []model.Dataset, ref Reference) (accountID, userID uint) {
	for i := range rows {
		uses := rows[i].ReclaimInfo.Data().Uses
		for j := range uses {
			u := &uses[j]
			if matches(u, ref) && u.AccountID != 0 && u.UserID != 0 {
				return u.AccountID, u.UserID
			}
		}
	}
	return 0, 0
}
