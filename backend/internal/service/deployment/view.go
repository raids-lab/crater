package deployment

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/utils"
)

type View struct {
	Input
	Image             string            `json:"image"`
	CurrentRevision   int64             `json:"currentRevision,omitempty"`
	Revisions         []Revision        `json:"revisions,omitempty"`
	PodPhases         map[string]string `json:"podPhases,omitempty"`
	Events            []ServiceEvent    `json:"events,omitempty"`
	EventsUnavailable bool              `json:"eventsUnavailable,omitempty"`
	Namespace         string            `json:"namespace"`
	UID               string            `json:"uid"`
	InstanceID        string            `json:"instanceId"`
	UserID            uint              `json:"userID"`
	AccountID         uint              `json:"accountID"`
	Queue             string            `json:"queue"`
	Paused            bool              `json:"paused"`
	Rolling           bool              `json:"rolling"`
	ActualReplicas    int32             `json:"actualReplicas"`
	ReadyReplicas     int32             `json:"readyReplicas"`
	UpdatedReplicas   int32             `json:"updatedReplicas"`
	ReconcileHealth   string            `json:"reconcileHealth"`
	Reason            string            `json:"reason,omitempty"`
	Endpoints         []Endpoint        `json:"endpoints"`
	Pods              []string          `json:"pods"`

	PodInfo map[string]PodInfo `json:"podInfo,omitempty"`
}

type PodInfo struct {
	UID         string    `json:"uid"`
	Describable bool      `json:"describable"`
	Deletable   bool      `json:"deletable"`
	CreatedAt   time.Time `json:"createdAt"`
	Ready       bool      `json:"ready"`
	Deleting    bool      `json:"deleting"`
	IsCurrent   *bool     `json:"isCurrent,omitempty"`
}

func podInfo(d *apps.Deployment, st *state) map[string]PodInfo {
	target := cleanTemplate(&d.Spec.Template)
	current := make(map[types.UID]*bool, len(st.Sets))
	owned := make(map[types.UID]*apps.ReplicaSet, len(st.Sets))
	writable := d.DeletionTimestamp == nil && GuardNetwork(d) == nil
	for _, rs := range st.Sets {
		if rs.UID != "" {
			current[rs.UID] = ptr.To(equality.Semantic.DeepEqual(cleanTemplate(&rs.Spec.Template), target))
			if exactController(rs, d, "Deployment") {
				owned[rs.UID] = rs
			}
		}
	}
	result := make(map[string]PodInfo, len(st.Pods))
	for _, p := range st.Pods {
		info := PodInfo{UID: string(p.UID), CreatedAt: p.CreationTimestamp.UTC(), Deleting: p.DeletionTimestamp != nil}
		for _, condition := range p.Status.Conditions {
			if condition.Type == v1.PodReady {
				info.Ready = condition.Status == v1.ConditionTrue
				break
			}
		}
		if owner := metav1.GetControllerOf(p); owner != nil {
			info.IsCurrent = current[owner.UID]
			if set := owned[owner.UID]; set != nil && exactController(p, set, "ReplicaSet") {
				info.Describable = p.UID != ""
				info.Deletable = info.Describable && writable && !info.Deleting && set.DeletionTimestamp == nil
			}
		}
		result[p.Name] = info
	}
	return result
}

func exactController(child, parent metav1.Object, kind string) bool {
	owner := metav1.GetControllerOf(child)
	return owner != nil && owner.UID != "" && owner.UID == parent.GetUID() && owner.Name == parent.GetName() &&
		owner.Kind == kind && owner.APIVersion == apps.SchemeGroupVersion.String() && child.GetNamespace() == parent.GetNamespace()
}

// Only expose event metadata. Controller messages can contain internal errors.
type ServiceEvent struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
	Count  int32  `json:"count"`
	Time   string `json:"time"`
}

func (m *Manager) LoadEvents(ctx context.Context, v *View) {
	var list v1.EventList
	if v.UID == "" || m.Reader.List(ctx, &list, client.InNamespace(v.Namespace),
		client.MatchingFields{"involvedObject.uid": v.UID}) != nil {
		v.EventsUnavailable = true
		return
	}
	for i := range list.Items {
		e := &list.Items[i]
		if string(e.InvolvedObject.UID) != v.UID || e.InvolvedObject.Kind != "Deployment" {
			continue
		}
		at := e.LastTimestamp
		if at.IsZero() {
			at = e.CreationTimestamp
		}
		v.Events = append(v.Events, ServiceEvent{Type: e.Type, Reason: e.Reason, Count: e.Count, Time: at.UTC().Format(time.RFC3339)})
	}
}

func describe(t *v1.PodTemplateSpec) *Template {
	l, err := metadata(t)
	if err != nil || len(t.Spec.Containers) != 1 {
		return nil
	}
	c := &t.Spec.Containers[0]
	result := &Template{Logical: l, Image: c.Image, Resources: utils.ToStringMap(c.Resources.Requests), NodeSelector: t.Spec.NodeSelector,
		Command: c.Command, Args: c.Args}
	if l.UseCraterStartScript {
		result.Command = c.Args
		result.Args = nil
	}
	for i := range c.Env {
		result.Env = append(result.Env, EnvPair{Name: c.Env[i].Name, Value: c.Env[i].Value})
	}
	return result
}
func sameTemplate(input *Template, t *v1.PodTemplateSpec) bool {
	a, _ := json.Marshal(input)
	b, _ := json.Marshal(describe(t))
	return reflect.DeepEqual(a, b)
}
func (m *Manager) View(ctx context.Context, d *apps.Deployment, detail bool) (*View, error) {
	st, err := observe(ctx, m.Reader, d)
	if err != nil {
		return nil, err
	}
	network, parseErr := readNetwork(d)
	if parseErr != nil {
		// SyncChildren reports the per-service diagnostic below.
		network = Network{Ports: []Port{}}
	}
	strategy := &Strategy{Type: string(d.Spec.Strategy.Type)}
	if ru := d.Spec.Strategy.RollingUpdate; ru != nil {
		strategy.MaxSurge = ru.MaxSurge.String()
		strategy.MaxUnavailable = ru.MaxUnavailable.String()
	}
	v := &View{Input: Input{Name: d.Name, ResourceVersion: d.ResourceVersion, Replicas: d.Spec.Replicas,
		Network: &network, Strategy: strategy},
		Namespace: d.Namespace, UID: string(d.UID), UserID: workload.ID(d.Labels[workload.User]),
		AccountID:  workload.ID(d.Labels[workload.Account]),
		InstanceID: d.Labels[workload.Instance], Queue: d.Labels[workload.Queue], Paused: d.Spec.Paused, Rolling: st.rolling(d),
		ActualReplicas: d.Status.Replicas, ReadyReplicas: d.Status.ReadyReplicas, UpdatedReplicas: d.Status.UpdatedReplicas,
		ReconcileHealth: Ready, Pods: []string{}}
	if len(d.Spec.Template.Spec.Containers) == 1 {
		v.Image = d.Spec.Template.Spec.Containers[0].Image
	}
	if detail {
		v.Template = describe(&d.Spec.Template)
		v.CurrentRevision, _ = strconv.ParseInt(d.Annotations[revisionKey], 10, 64)
		v.Revisions = revisions(&st)
		v.PodPhases = make(map[string]string, len(st.Pods))
		v.PodInfo = podInfo(d, &st)
	}
	for _, p := range st.Pods {
		v.Pods = append(v.Pods, p.Name)
		if detail {
			v.PodPhases[p.Name] = string(p.Status.Phase)
		}
	}
	v.Endpoints, err = SyncChildren(ctx, m.Store, d, false)
	if err != nil {
		v.Endpoints = []Endpoint{}
		v.ReconcileHealth = Degraded
		v.Reason = "Could not verify dependent resources. Check service events"
		if problem, ok := err.(childProblem); ok {
			v.Reason = problem.Error()
		}
	}
	return v, nil
}

// Share one cluster-wide Ingress snapshot across the rows of a single GET.
// Scoped child lists and all reconciliation reads still go to the API server.
type viewReader struct {
	client.Reader
	ingresses *net.IngressList
	err       error
}

func (r *viewReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	routes, ok := list.(*net.IngressList)
	if !ok || len(opts) != 0 {
		return r.Reader.List(ctx, list, opts...)
	}
	if r.ingresses == nil {
		r.ingresses = &net.IngressList{}
		r.err = r.Reader.List(ctx, r.ingresses)
	}
	*routes = *r.ingresses
	return r.err
}

func (m *Manager) Views(ctx context.Context, t util.JWTMessage, admin bool) ([]View, error) {
	var list apps.DeploymentList
	if err := m.Reader.List(ctx, &list, client.InNamespace(m.Namespace),
		client.MatchingLabels{workload.ManagedBy: workload.Managed}); err != nil {
		return nil, err
	}
	projection := *m
	projection.Reader = &viewReader{Reader: m.Reader}
	result := []View{}
	for i := range list.Items {
		d := &list.Items[i]
		if !managed(d, t, admin) {
			continue
		}
		v, err := projection.View(ctx, d, false)
		if err != nil {
			return nil, err
		}
		result = append(result, *v)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

func SyncUses(ctx context.Context, r client.Reader, d *apps.Deployment) error {
	if !reclaim.Protecting() {
		return nil
	}
	st, err := observe(ctx, r, d)
	if err != nil || st.rolling(d) {
		return err
	}
	var paths []string
	for _, p := range st.Pods {
		paths = append(paths, reclaim.PodPaths(&p.Spec)...)
	}
	return reclaim.SyncDeploymentUses(ctx, d, paths)
}
