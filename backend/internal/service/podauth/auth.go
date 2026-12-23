package podauth

import (
	"context"
	"fmt"

	apps "k8s.io/api/apps/v1"
	batch "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	vc "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/packer"
)

type Action int

const (
	Read Action = iota
	Exec
	Forward
	Resize
	jobKind = "Job"
)

func denied() error {
	return bizerr.Forbidden.PermissionDenied.New("You do not have permission to access this Pod")
}

// Resolve an image build alias before checking the real object's controller chain.
func Authorize(ctx context.Context, r client.Reader, t util.JWTMessage, ns, name string, action Action, alias bool) (*v1.Pod, error) {
	p, err := resolve(ctx, r, ns, name, alias)
	if err != nil {
		return nil, err
	}
	owner := metav1.GetControllerOf(p)
	if owner == nil || owner.UID == "" || p.UID == "" {
		return nil, denied()
	}
	admin := t.RolePlatform == model.RoleAdmin && action != Exec

	switch {
	case owner.Kind == "ReplicaSet" && owner.APIVersion == apps.SchemeGroupVersion.String():
		err = checkService(ctx, r, t, p, owner, action, admin)
	case owner.Kind == jobKind && owner.APIVersion == vc.SchemeGroupVersion.String():
		err = checkJob(ctx, r, t, ns, owner, admin)
	case owner.Kind == jobKind && owner.APIVersion == batch.SchemeGroupVersion.String():
		err = checkBuild(ctx, r, ns, owner, action, t.UserID, admin)
	default:
		err = denied()
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func linked(ctx context.Context, r client.Reader, ns string, owner *metav1.OwnerReference, obj client.Object) bool {
	return owner != nil && owner.UID != "" && r.Get(ctx, client.ObjectKey{Namespace: ns, Name: owner.Name},
		obj) == nil && obj.GetUID() == owner.UID
}

func checkService(ctx context.Context, r client.Reader, t util.JWTMessage, p *v1.Pod, owner *metav1.OwnerReference,
	a Action, admin bool) error {
	var rs apps.ReplicaSet
	if !linked(ctx, r, p.Namespace, owner, &rs) {
		return denied()
	}
	ref := metav1.GetControllerOf(&rs)
	var d apps.Deployment
	if ref == nil || ref.Kind != "Deployment" || ref.APIVersion != apps.SchemeGroupVersion.String() || !linked(ctx, r,
		p.Namespace, ref, &d) {
		return denied()
	}
	uid, aid := workload.ID(d.Labels[workload.User]), workload.ID(d.Labels[workload.Account])
	if d.Labels[workload.ManagedBy] != workload.Managed || uid == 0 || aid == 0 || (!admin && (uid != t.UserID || aid != t.AccountID)) {
		return denied()
	}
	if a == Forward || a == Resize {
		return bizerr.Conflict.ResourceStatusError.New("Edit ports and resources on the online service")
	}
	return nil
}

func checkJob(ctx context.Context, r client.Reader, t util.JWTMessage, ns string, owner *metav1.OwnerReference, admin bool) error {
	var j vc.Job
	if !linked(ctx, r, ns, owner, &j) {
		return denied()
	}
	return checkJobOwner(ctx, t, &j, admin)
}

func checkJobOwner(ctx context.Context, t util.JWTMessage, j *vc.Job, admin bool) error {
	uid := workload.ID(j.Annotations[workload.User])
	account := j.Labels[crclient.LalbeKeyTaskAccount]
	if uid != 0 && account != "" {
		if admin || (uid == t.UserID && account == t.AccountName) {
			return nil
		}
		return denied()
	}
	return storedOwner(ctx, t, j.Name, uid, account, admin)
}
func storedOwner(ctx context.Context, t util.JWTMessage, name string, uid uint, account string, admin bool) error {
	var row model.Job
	db := query.Q.DB()
	if db == nil || db.WithContext(ctx).Where("job_name = ?", name).First(&row).Error != nil {
		return denied()
	}
	if uid != 0 && uid != row.UserID {
		return denied()
	}
	if admin || (t.UserID == row.UserID && t.AccountID == row.AccountID && (account == "" || account == t.AccountName)) {
		return nil
	}
	return denied()
}

func AuthorizeExec(ctx context.Context, r client.Reader, t util.JWTMessage, ns, name, container string) error {
	p, err := Authorize(ctx, r, t, ns, name, Exec, false)
	if err != nil {
		return err
	}
	for i := range p.Spec.Containers {
		if p.Spec.Containers[i].Name == container {
			return nil
		}
	}
	return bizerr.BadRequest.ParameterError.New("Select an existing application container")
}

func sameJob(ref, job *metav1.OwnerReference) bool {
	return ref != nil && ref.Kind == jobKind && ref.APIVersion == job.APIVersion && ref.UID == job.UID && ref.Name == job.Name
}
func ForwardOwner(ctx context.Context, r client.Reader, p *v1.Pod, obj client.Object) bool {
	job := metav1.GetControllerOf(p)
	if job == nil || job.Kind != jobKind || job.APIVersion != vc.SchemeGroupVersion.String() || job.UID == "" ||
		obj.GetNamespace() != p.Namespace {
		return false
	}
	for _, ref := range obj.GetOwnerReferences() {
		if ref.UID == "" {
			continue
		}
		if forwardRef(ctx, r, p, job, &ref) {
			return true
		}
	}
	return false
}

// VisibleForward checks ownership after label selection. Labels alone are
// insufficient for reused job names and Pods without legacy task labels.
func VisibleForward(ctx context.Context, r client.Reader, p *v1.Pod, obj client.Object) bool {
	owner := metav1.GetControllerOf(p)
	if owner == nil || obj.GetNamespace() != p.Namespace {
		return false
	}
	if owner.Kind != "ReplicaSet" || owner.APIVersion != apps.SchemeGroupVersion.String() {
		return ForwardOwner(ctx, r, p, obj)
	}
	child := metav1.GetControllerOf(obj)
	if child == nil || child.Kind != "Deployment" || child.APIVersion != apps.SchemeGroupVersion.String() ||
		child.UID == "" || p.Labels[workload.Instance] == "" || p.Labels[workload.Instance] != obj.GetLabels()[workload.Instance] {
		return false
	}
	var rs apps.ReplicaSet
	if !linked(ctx, r, p.Namespace, owner, &rs) {
		return false
	}
	parent := metav1.GetControllerOf(&rs)
	return parent != nil && parent.UID == child.UID && parent.Kind == child.Kind && parent.APIVersion == child.APIVersion
}

func DeleteForwards(ctx context.Context, r client.Reader, w client.Writer, p *v1.Pod, objects ...client.Object) error {
	for _, obj := range objects {
		if obj.GetUID() == "" || !ForwardOwner(ctx, r, p, obj) {
			return denied()
		}
	}
	for _, obj := range objects {
		uid := obj.GetUID()
		if err := w.Delete(ctx, obj, client.Preconditions{UID: &uid}); err != nil && !apierrors.IsNotFound(err) {
			return bizerr.Conflict.DependencyConflict.Wrap(err,
				fmt.Sprintf("Could not delete forwarding rule %s. Refresh and retry", obj.GetName()))
		}
	}
	return nil
}

func resolve(ctx context.Context, r client.Reader, ns, name string, alias bool) (*v1.Pod, error) {
	if ns == "" || ns != config.GetConfig().Namespaces.Job || len(validation.IsDNS1123Subdomain(name)) != 0 {
		return nil, denied()
	}
	if alias && len(validation.IsValidLabelValue(name)) == 0 {
		var list v1.PodList
		if err := r.List(ctx, &list, client.InNamespace(ns), client.MatchingLabels{"job-name": name}); err != nil {
			return nil, bizerr.Internal.K8sServiceError.Wrap(err, "Could not resolve the Pod name")
		}
		if len(list.Items) > 0 {
			name = list.Items[0].Name
		}
	}
	p := &v1.Pod{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, p); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, bizerr.NotFound.K8sResourceNotFound.New("Pod not found")
		}
		return nil, APIError(err)
	}
	return p, nil
}
func checkBuild(ctx context.Context, r client.Reader, ns string, owner *metav1.OwnerReference, action Action, uid uint, admin bool) error {
	var j batch.Job
	if action != Read || !linked(ctx, r, ns, owner, &j) || j.Labels["app"] != "image-create" {
		return denied()
	}
	id := workload.ID(j.Annotations[packer.AnnotationKeyUserID])
	if id == 0 || (!admin && id != uid) {
		return denied()
	}
	return nil
}
func forwardRef(ctx context.Context, r client.Reader, p *v1.Pod, job, ref *metav1.OwnerReference) bool {
	controlled := ref.Controller != nil && *ref.Controller
	switch {
	case sameJob(ref, job):
		return true
	case controlled && ref.Kind == "Pod" && ref.APIVersion == "v1" && ref.UID == p.UID && ref.Name == p.Name:
		return true
	case !controlled && ref.Kind == "PodGroup" && ref.APIVersion == scheduling.SchemeGroupVersion.String():
		var group scheduling.PodGroup
		if !linked(ctx, r, p.Namespace, ref, &group) {
			return false
		}
		parent := metav1.GetControllerOf(&group)
		if sameJob(parent, job) {
			return true
		}
	}
	return false
}
