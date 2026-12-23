package workload

import (
	"context"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	resourcehelper "k8s.io/component-helpers/resource"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	vc "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/pkg/utils"
)

func Max(a, b v1.ResourceList) v1.ResourceList {
	out := utils.SumResources(a)
	for k, q := range b {
		if q.Cmp(out[k]) > 0 {
			out[k] = q.DeepCopy()
		}
	}
	return out
}
func Times(a v1.ResourceList, n int32) v1.ResourceList {
	out := a.DeepCopy()
	for k, q := range out {
		q.Mul(int64(n))
		out[k] = q
	}
	return out
}
func Requests(spec *v1.PodSpec) v1.ResourceList {
	return resourcehelper.PodRequests(&v1.Pod{Spec: *spec}, resourcehelper.PodResourcesOptions{})
}

type Demand struct {
	UserID, AccountID  uint
	Queue              string
	Resources, Running v1.ResourceList
}

type Live struct {
	Active, Terminating, Running, MaxOld v1.ResourceList
	Count, Deleting                      int32
}

func (l *Live) Add(p *v1.Pod) {
	req := Requests(&p.Spec)
	if p.DeletionTimestamp != nil {
		l.Deleting++
		l.Terminating = utils.SumResources(l.Terminating, req)
	} else if p.Status.Phase != v1.PodFailed && p.Status.Phase != v1.PodSucceeded {
		l.Count++
		l.Active = utils.SumResources(l.Active, req)
		l.MaxOld = Max(l.MaxOld, req)
	} else {
		return
	}
	if p.Status.Phase == v1.PodRunning {
		l.Running = utils.SumResources(l.Running, req)
	}
}
func (l *Live) Steady(d *apps.Deployment) v1.ResourceList {
	var target v1.ResourceList
	if d != nil {
		target = Times(Requests(&d.Spec.Template.Spec), ptr.Deref(d.Spec.Replicas, 1))
	}
	return utils.SumResources(Max(target, l.Active), l.Terminating)
}

type Usage map[string]Demand

func (u Usage) Total(uid uint, queue, except string) v1.ResourceList {
	var sum v1.ResourceList
	for k, d := range u {
		if k != except && d.UserID == uid && d.Queue == queue {
			sum = utils.SumResources(sum, d.Resources)
		}
	}
	return sum
}

func (u Usage) Merge(items map[string]Reservation, now time.Time) {
	for k := range items {
		item := items[k]
		if !now.Before(item.LeaseUntil) && item.State != Unknown {
			continue
		}
		d := u[k]
		d.UserID, d.AccountID, d.Queue = item.UserID, item.AccountID, item.Queue
		d.Resources = Max(d.Resources, item.Resources)
		u[k] = d
	}
}

func (s Store) Services(ctx context.Context) (Usage, error) {
	var deps apps.DeploymentList
	var pods v1.PodList
	opts := []client.ListOption{client.InNamespace(s.Namespace), client.MatchingLabels{ManagedBy: Managed}, client.UnsafeDisableDeepCopy}
	if err := s.Reader.List(ctx, &deps, opts...); err != nil {
		return nil, err
	}
	if err := s.Reader.List(ctx, &pods, opts...); err != nil {
		return nil, err
	}
	live := make(map[string]*Live)
	objects := make(map[string]*apps.Deployment)
	usage := make(Usage)
	record := func(key string, labels map[string]string) {
		usage[key] = Demand{UserID: ID(labels[User]), AccountID: ID(labels[Account]), Queue: labels[Queue]}
		if live[key] == nil {
			live[key] = &Live{}
		}
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		key := "deployment/" + p.Namespace + "/" + p.Labels[Name] + "/" + p.Labels[Instance]
		record(key, p.Labels)
		live[key].Add(p)
	}
	for i := range deps.Items {
		d := &deps.Items[i]
		key := DeploymentKey(d)
		record(key, d.Labels)
		objects[key] = d
	}
	for k, l := range live {
		d := usage[k]
		d.Resources, d.Running = l.Steady(objects[k]), l.Running
		usage[k] = d
	}
	return usage, nil
}

func JobKey(ns, name string, uid types.UID) string {
	return "vcjob/" + ns + "/" + name + "/" + string(uid)
}

func (s Store) Authoritative(ctx context.Context) (Usage, error) {
	usage, err := s.Services(ctx)
	if err != nil {
		return nil, err
	}
	var jobs batch.JobList
	var groups scheduling.PodGroupList
	ns := client.InNamespace(s.Namespace)
	if err := s.Reader.List(ctx, &jobs, ns); err != nil {
		return nil, err
	}
	if err := s.Reader.List(ctx, &groups, ns); err != nil {
		return nil, err
	}
	admitted := make(map[types.UID]bool)
	for i := range groups.Items {
		g := &groups.Items[i]
		if owner := metav1.GetControllerOf(g); owner != nil && owner.Kind == "Job" &&
			owner.APIVersion == batch.SchemeGroupVersion.String() {
			admitted[owner.UID] = utils.IsPodGroupAdmitted(g.Status.Phase)
		}
	}
	for i := range jobs.Items {
		j := &jobs.Items[i]
		if admitted[j.UID] && !utils.IsJobPhaseTerminal(j.Status.State.Phase) {
			usage[JobKey(j.Namespace, j.Name, j.UID)] = Demand{UserID: ID(j.Annotations[User]), Queue: j.Spec.Queue,
				Resources: vc.CalculateJobResources(j)}
		}
	}
	items, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	usage.Merge(items, time.Now())
	return usage, nil
}

func (s Store) ExtraUsage(ctx context.Context, uid, aid uint, queue string) (running, pending v1.ResourceList, err error) {
	items, err := s.Services(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, d := range items {
		if d.UserID != uid || d.AccountID != aid || d.Queue != queue {
			continue
		}
		running = utils.SumResources(running, d.Running)
		remaining := d.Resources.DeepCopy()
		for k, q := range remaining {
			q.Sub(d.Running[k])
			remaining[k] = q
		}
		pending = utils.SumResources(pending, remaining)
	}
	return running, pending, nil
}
