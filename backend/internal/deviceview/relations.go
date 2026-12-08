package deviceview

import (
	"context"
	"strings"

	"github.com/raids-lab/crater/dao/model"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
)

func loadJobs(ctx context.Context, db *gorm.DB, pods *corev1.PodList) (map[string]model.Job, error) {
	out := map[string]model.Job{}
	if pods == nil {
		return out, nil
	}
	names := []string{}
	for i := range pods.Items {
		for _, o := range pods.Items[i].OwnerReferences {
			if o.APIVersion == "batch.volcano.sh/v1alpha1" && o.Kind == "Job" {
				names = append(names, o.Name)
			}
		}
	}
	if len(names) == 0 {
		return out, nil
	}
	var rows []model.Job
	err := db.WithContext(ctx).Preload("User").Preload("Account").Where("job_name IN ?", names).Find(&rows).Error
	for i := range rows {
		out[rows[i].JobName] = rows[i]
	}
	return out, err
}

func enrich(n *Node, pods []corev1.Pod, jobs map[string]model.Job) {
	runtimeNames := map[string]string{}
	for i := range n.Bindings {
		b := &n.Bindings[i]
		if b.Source == sourceDocker || b.Source == sourcePodman {
			runtimeNames[b.Source+"/"+b.ContainerID] = b.Container
		}
	}
	lookup := indexNodePods(n.Node, pods)
	for i := range n.Bindings {
		b := &n.Bindings[i]
		b.Job = nil
		b.Crater = false
		classifyLayer(b, runtimeNames)
		p := lookup.find(b)
		if p == nil || p.CreationTimestamp.After(n.CollectedAt) {
			continue
		}
		b.Layer = layerKubernetes
		b.Pod = p.Name
		b.Namespace = p.Namespace
		b.PodUID = string(p.UID)
		verifyJob(b, p, jobs)
	}
}

func classifyLayer(b *Binding, runtimeNames map[string]string) {
	switch {
	case strings.HasPrefix(b.Source, "kubelet"):
		b.Layer = layerKubernetes
	case b.Source != sourceProcess:
		b.Layer = layerContainer
	case b.Scope == scopeHost:
		b.Layer = layerHost
	case b.Scope == sourceDocker || b.Scope == sourcePodman:
		b.Layer = layerContainer
		b.Container = runtimeNames[b.Scope+"/"+b.ContainerID]
	case b.Scope == sourceKubernetes:
		b.Layer = layerKubernetes
	default:
		b.Layer = 0
	}
}

type podIndex struct {
	byName      map[string]*corev1.Pod
	byUID       map[string]*corev1.Pod
	byContainer map[string]*corev1.Pod
}

func indexNodePods(node string, pods []corev1.Pod) podIndex {
	idx := podIndex{map[string]*corev1.Pod{}, map[string]*corev1.Pod{}, map[string]*corev1.Pod{}}
	for i := range pods {
		p := &pods[i]
		if p.Spec.NodeName != node {
			continue
		}
		idx.byName[p.Namespace+"/"+p.Name] = p
		idx.byUID[string(p.UID)] = p
		for _, statuses := range [][]corev1.ContainerStatus{
			p.Status.ContainerStatuses, p.Status.InitContainerStatuses, p.Status.EphemeralContainerStatuses,
		} {
			for j := range statuses {
				if _, id, ok := strings.Cut(statuses[j].ContainerID, "://"); ok {
					idx.byContainer[id] = p
				}
			}
		}
	}
	return idx
}

func (idx podIndex) find(b *Binding) *corev1.Pod {
	if b.PodUID != "" {
		return idx.byUID[b.PodUID]
	}
	if b.ContainerID != "" {
		if p := idx.byContainer[b.ContainerID]; p != nil {
			return p
		}
	}
	return idx.byName[b.Namespace+"/"+b.Pod]
}

func verifyJob(b *Binding, p *corev1.Pod, jobs map[string]model.Job) {
	for _, o := range p.OwnerReferences {
		if o.Controller == nil || !*o.Controller {
			continue
		}
		b.Workload = o.Kind + "/" + o.Name
		j, found := jobs[o.Name]
		if !found || o.APIVersion != "batch.volcano.sh/v1alpha1" || o.Kind != "Job" {
			continue
		}
		a := j.Attributes.Data()
		if a == nil || a.UID != o.UID || a.Namespace != p.Namespace {
			continue
		}
		b.Job = &Job{
			ID: j.ID, Name: j.Name, JobName: j.JobName, UserID: j.UserID, UserName: j.User.Name,
			AccountID: j.AccountID, AccountName: j.Account.Name, Queue: j.Queue, Status: string(j.Status), Type: string(j.JobType),
		}
		b.Crater = true
	}
}
