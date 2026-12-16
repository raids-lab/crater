package deployment

import (
	"context"
	"strings"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/pkg/utils"
	"github.com/raids-lab/crater/pkg/vcjob/admission"
)

type Strategy struct {
	Type           string `json:"type" enums:"RollingUpdate,Recreate"`
	MaxSurge       string `json:"maxSurge,omitempty"`
	MaxUnavailable string `json:"maxUnavailable,omitempty"`
}

const percentBase = 100

func strategy(s Strategy) (apps.DeploymentStrategy, error) {
	out := apps.DeploymentStrategy{Type: apps.DeploymentStrategyType(s.Type)}
	if out.Type == apps.RecreateDeploymentStrategyType {
		return out, nil
	}
	if out.Type == "" {
		out.Type = apps.RollingUpdateDeploymentStrategyType
	}
	if out.Type != apps.RollingUpdateDeploymentStrategyType {
		return out, invalid("Unknown deployment strategy")
	}
	if s.MaxSurge == "" {
		s.MaxSurge = "1"
	}
	if s.MaxUnavailable == "" {
		s.MaxUnavailable = "0"
	}
	surge, down := intstr.Parse(s.MaxSurge), intstr.Parse(s.MaxUnavailable)
	out.RollingUpdate = &apps.RollingUpdateDeployment{MaxSurge: &surge, MaxUnavailable: &down}
	for _, v := range []*intstr.IntOrString{&surge, &down} {
		if v.IntVal < 0 || (v.Type == intstr.String && len(validation.IsValidPercent(v.StrVal)) != 0) {
			return out, invalid("Use a non-negative integer or percentage")
		}
	}
	a, b := scaled(&out, percentBase)
	if (a == 0 && b == 0) || (strings.HasSuffix(s.MaxUnavailable, "%") && b > percentBase) {
		return out, invalid("Specify a valid rollout with nonzero surge or unavailability")
	}
	return out, nil
}

func scaled(s *apps.DeploymentStrategy, r int32) (surge, down int) {
	ru := s.RollingUpdate
	if ru == nil {
		return 0, 0
	}
	surge, _ = intstr.GetScaledValueFromIntOrPercent(ru.MaxSurge, int(r), true)
	down, _ = intstr.GetScaledValueFromIntOrPercent(ru.MaxUnavailable, int(r), false)
	return surge, down
}

func checkHA(ctx context.Context, r client.Reader, d *apps.Deployment) error {
	l, err := metadata(&d.Spec.Template)
	if err != nil || l.HA != Required {
		return err
	}
	count := replicas(d)
	surge, down := scaled(&d.Spec.Strategy, count)
	// ResolveFenceposts rounds surge up and unavailable down, falling back to one unavailable.
	if surge == 0 && down == 0 {
		down = 1
	}
	need := int(count)
	if down == 0 && surge > 0 {
		need += surge
	}
	var nodes v1.NodeList
	if err := r.List(ctx, &nodes); err != nil {
		return err
	}
	hosts := map[string]bool{}
	spec := &d.Spec.Template.Spec
	req := workload.Requests(spec)
	for i := range nodes.Items {
		node := &nodes.Items[i]
		host := node.Labels[v1.LabelHostname]
		if host != "" && admission.NodeMatchesPodSchedulingConstraints(node, spec) && fits(req, node.Status.Allocatable) {
			hosts[host] = true
		}
	}
	if len(hosts) < need {
		return conflict("Insufficient eligible hosts. Use maxSurge=0, maxUnavailable=1 or preferred anti-affinity")
	}
	return nil
}
func fits(req, capacity v1.ResourceList) bool {
	for k, q := range req {
		if q.Cmp(capacity[k]) > 0 {
			return false
		}
	}
	return true
}

type state struct {
	workload.Live
	Sets []*apps.ReplicaSet
	Pods []*v1.Pod
}

func observe(ctx context.Context, r client.Reader, d *apps.Deployment) (state, error) {
	var st state
	var sets apps.ReplicaSetList
	var pods v1.PodList
	ns := client.InNamespace(d.Namespace)
	if err := r.List(ctx, &sets, ns); err != nil {
		return st, err
	}
	for i := range sets.Items {
		rs := &sets.Items[i]
		if metav1.IsControlledBy(rs, d) {
			st.Sets = append(st.Sets, rs)
		}
	}
	if err := r.List(ctx, &pods, ns, client.MatchingLabels{workload.Instance: d.Labels[workload.Instance]}); err != nil {
		return st, err
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		st.Add(p)
		if p.DeletionTimestamp != nil || (p.Status.Phase != v1.PodSucceeded && p.Status.Phase != v1.PodFailed) {
			st.Pods = append(st.Pods, p)
		}
	}
	return st, nil
}

func replicas(d *apps.Deployment) int32 { return ptr.Deref(d.Spec.Replicas, 1) }
func (s *state) rolling(d *apps.Deployment) bool {
	active := 0
	for _, rs := range s.Sets {
		if ptr.Deref(rs.Spec.Replicas, 1) > 0 || rs.Status.Replicas > 0 {
			active++
		}
	}
	return active > 1 || d.Status.ObservedGeneration < d.Generation || d.Status.UpdatedReplicas < replicas(d)
}

// This is a pre-submit fence. Later eviction/replacement (Volcano 1.10
// excludes Releasing pods from capacity) and controller-manager failover
// can still cause transient overlap outside the application's control.
func (s *state) converged(d *apps.Deployment) bool {
	for _, rs := range s.Sets {
		if rs.Status.ObservedGeneration != rs.Generation || rs.Status.Replicas != ptr.Deref(rs.Spec.Replicas, 1) {
			return false
		}
	}
	return d.Status.ObservedGeneration == d.Generation && d.Status.Replicas == replicas(d) && s.Count == replicas(d) && s.Deleting == 0
}
func (s *state) canGrow(d *apps.Deployment, until, now time.Time) error {
	if now.Before(until) || !s.converged(d) || s.rolling(d) {
		return conflict("Wait for scale-down cooldown and all replicas to converge")
	}
	return nil
}

func peak(old, next *apps.Deployment, l *workload.Live, rollout bool) v1.ResourceList {
	n := replicas(next)
	req := workload.Requests(&next.Spec.Template.Spec)
	desired := workload.Times(req, n)
	if old == nil {
		return desired
	}
	if n == 0 {
		return utils.SumResources(l.Active, l.Terminating)
	}
	current := workload.Requests(&old.Spec.Template.Spec)
	if !rollout {
		extra := max(0, n-min(replicas(old), l.Count))
		return utils.SumResources(l.Terminating, l.Active, workload.Times(current, extra))
	}
	if next.Spec.Strategy.Type == apps.RecreateDeploymentStrategyType {
		return utils.SumResources(l.Terminating, workload.Max(l.Active, desired))
	}
	oldReq := workload.Max(current, l.MaxOld)
	return utils.SumResources(l.Terminating, workload.Times(oldReq, max(n, l.Count)), desired)
}
