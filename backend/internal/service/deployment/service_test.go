package deployment

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	. "github.com/smartystreets/goconvey/convey"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	policy "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
)

const (
	testNS   = "jobs"
	testName = "example"
	gpu      = "example.com/gpu"
)

var tenant = util.JWTMessage{UserID: 9, AccountID: 4, AccountName: "research"}

func validTemplate() *Template {
	return &Template{Image: "example:v1", Resources: map[string]string{"cpu": "1", "memory": "1Gi", gpu: "1"}}
}
func newManager(t *testing.T, objects ...client.Object) *Manager {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		apps.AddToScheme, v1.AddToScheme, net.AddToScheme, policy.AddToScheme, batch.AddToScheme, scheduling.AddToScheme,
	} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	k := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	return &Manager{Store: workload.Store{Reader: k, Writer: k, Namespace: testNS},
		Member: func(context.Context, uint, uint) error { return nil }, Billing: func(context.Context) (bool, error) { return false, nil },
		Quota: func(context.Context, uint, uint, string) (*service.ResolvedQueueQuota, error) {
			return &service.ResolvedQueueQuota{}, nil
		}}
}
func fixture(t *testing.T, n int32) *apps.Deployment {
	t.Helper()
	in := Input{Name: testName, Template: validTemplate(), Replicas: &n}
	d, err := newService(testNS, tenant, &in)
	if err != nil {
		t.Fatal(err)
	}
	d.UID = "original"
	d.Generation = 3
	if err := setOptions(d, &in); err != nil {
		t.Fatal(err)
	}
	d.Spec.Template, err = BuildTemplate(in.Template, d.Labels)
	if err != nil {
		t.Fatal(err)
	}
	if err := authorizeMounts(t.Context(), tenant, &d.Spec.Template); err != nil {
		t.Fatal(err)
	}
	d.Status = apps.DeploymentStatus{Replicas: n, UpdatedReplicas: n, ObservedGeneration: d.Generation}
	return d
}

func TestSafeTemplate(t *testing.T) {
	Convey("TestSafeTemplate", t, func() {
		in := validTemplate()
		in.Archs = []string{"unknown"}
		in.Env = []EnvPair{{Name: "TOKEN", Value: "do-not-copy"}}
		tpl, err := BuildTemplate(in, map[string]string{workload.Instance: "id"})
		So(err, ShouldBeNil)
		So(tpl.Annotations[templateKey], ShouldNotContainSubstring, "do-not-copy")
		So(tpl.Spec.RestartPolicy, ShouldEqual, v1.RestartPolicyAlways)
		So(*tpl.Spec.AutomountServiceAccountToken, ShouldBeFalse)
		So(tpl.Spec.SchedulerName, ShouldEqual, "volcano")
		So(tpl.Spec.NodeSelector, ShouldBeEmpty)
		c := tpl.Spec.Containers[0]
		So(c.SecurityContext, ShouldBeNil)
		So(c.Command, ShouldBeEmpty)
		So(c.EnvFrom, ShouldBeEmpty)
		So(c.ResizePolicy, ShouldBeEmpty)
		for _, p := range []Probe{{Type: "HTTPGet", Path: "//external", Port: 8080}, {Type: "TCPSocket", Port: 65536}, {Type: "exec"}} {
			_, err = buildProbe(&p)
			So(err, ShouldNotBeNil)
		}
		for _, mount := range []util.VolumeMount{{MountPath: "/tmp", Type: 99}, {MountPath: "/tmp", Type: util.FileType, SubPath: "user/../public"},
			{MountPath: "/../etc", Type: util.FileType, SubPath: "user/home"}} {
			_, err = resolveMount(t.Context(), tenant, mount)
			So(err, ShouldNotBeNil)
		}
	})
}

func TestDeploymentFormFields(t *testing.T) {
	in := validTemplate()
	in.TerminationGracePeriodSeconds = ptr.To(int64(45))
	in.Readiness = &Probe{Type: "HTTPGet", Path: "/ready", Port: 80, InitialDelaySeconds: 2,
		PeriodSeconds: ptr.To(int32(7)), TimeoutSeconds: ptr.To(int32(3)), FailureThreshold: ptr.To(int32(4)), SuccessThreshold: ptr.To(int32(2))}
	tpl, err := BuildTemplate(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := tpl.Spec.Containers[0].ReadinessProbe
	if p.PeriodSeconds != 7 || p.TimeoutSeconds != 3 || p.InitialDelaySeconds != 2 || p.SuccessThreshold != 2 ||
		p.FailureThreshold != 4 || *tpl.Spec.TerminationGracePeriodSeconds != 45 || !sameTemplate(in, &tpl) {
		t.Fatal("lost probe or shutdown options")
	}
	in.Liveness = in.Readiness
	if _, err = BuildTemplate(in, nil); err == nil {
		t.Fatal("accepted liveness success threshold above one")
	}
	in.Liveness = nil
	in.Readiness.PeriodSeconds = ptr.To(int32(0))
	if _, err = BuildTemplate(in, nil); err == nil {
		t.Fatal("accepted zero period")
	}
}

func TestDeploymentReadFields(t *testing.T) {
	d := fixture(t, 1)
	d.Annotations[revisionKey] = "10"
	e := &v1.Event{ObjectMeta: metav1.ObjectMeta{Name: "warning", Namespace: testNS},
		InvolvedObject: v1.ObjectReference{Kind: "Deployment", UID: d.UID}, Reason: "Failed"}
	other := e.DeepCopy()
	other.Name, other.InvolvedObject.UID = "previous", "another-uid"
	k := fake.NewClientBuilder().WithObjects(e, other).WithIndex(&v1.Event{}, "involvedObject.uid", func(o client.Object) []string {
		return []string{string(o.(*v1.Event).InvolvedObject.UID)}
	}).Build()
	m := &Manager{Store: workload.Store{Reader: k, Namespace: testNS}}
	list, err := m.View(t.Context(), d, false)
	if err != nil || list.Template != nil || list.Image != "example:v1" {
		t.Fatal("unexpected list projection", err)
	}
	v, err := m.View(t.Context(), d, true)
	if err != nil {
		t.Fatal(err)
	}
	m.LoadEvents(t.Context(), v)
	if v.CurrentRevision != 10 || len(v.Events) != 1 || v.Events[0].Reason != e.Reason || v.EventsUnavailable {
		t.Fatal("unexpected deployment detail")
	}
}

func TestCreateIdentityQuotaAndExit(t *testing.T) {
	Convey("TestCreateIdentityQuotaAndExit", t, func() {
		m := newManager(t)
		ctx := t.Context()
		in := Input{Name: testName, Template: validTemplate()}
		create := &Change{Op: Create, Input: in}
		m.Billing = func(context.Context) (bool, error) { return true, nil }
		_, err := m.Apply(ctx, tenant, create)
		So(err, ShouldNotBeNil)
		m.Billing = func(context.Context) (bool, error) { return false, bizerr.Internal.ServiceError.New("unavailable") }
		_, err = m.Apply(ctx, tenant, create)
		So(err, ShouldNotBeNil)
		m.Billing = func(context.Context) (bool, error) { return false, nil }
		m.Quota = func(context.Context, uint, uint, string) (*service.ResolvedQueueQuota, error) {
			return &service.ResolvedQueueQuota{Enabled: true, Quota: map[string]string{gpu: "1"}}, nil
		}
		d, err := m.Apply(ctx, tenant, create)
		So(err, ShouldBeNil)
		id := d.Labels[workload.Instance]
		So(regexp.MustCompile("^[a-f0-9]{12}$").MatchString(id), ShouldBeTrue)
		So(d.Spec.Selector.MatchLabels[workload.Instance], ShouldEqual, id)
		So(d.Spec.Template.Labels[workload.Instance], ShouldEqual, id)
		So(*d.Spec.ProgressDeadlineSeconds, ShouldEqual, 600)
		So(*d.Spec.RevisionHistoryLimit, ShouldEqual, 10)
		create.Name = "second"
		_, err = m.Apply(ctx, tenant, create)
		So(err.Error(), ShouldContainSubstring, "peak")
		_, err = m.Get(ctx, util.JWTMessage{UserID: tenant.UserID, AccountID: 2}, d.Name, false)
		So(err, ShouldNotBeNil)
		_, err = m.Get(ctx, util.JWTMessage{}, d.Name, true)
		So(err, ShouldBeNil)
		m.Billing = func(context.Context) (bool, error) { return true, nil }
		_, err = m.Apply(ctx, tenant, &Change{Op: Pause, Input: Input{Name: d.Name}})
		So(err, ShouldBeNil)
		for _, op := range []string{Restart, Resume, Rollback, Scale, Update} {
			_, err = m.Apply(ctx, tenant, &Change{Op: op, Input: Input{Name: d.Name, Replicas: ptr.To(int32(2))}})
			So(err, ShouldNotBeNil)
		}
		start := time.Now()
		zero, err := m.Apply(ctx, tenant, &Change{Op: Scale, Input: Input{Name: d.Name, Replicas: ptr.To(int32(0))}})
		So(err, ShouldBeNil)
		So(replicas(zero), ShouldBeZeroValue)
		items, err := m.List(ctx)
		So(err, ShouldBeNil)
		So(items[workload.DeploymentKey(d)].CooldownUntil.Before(start.Add(65*time.Second)), ShouldBeFalse)
		So(m.Delete(ctx, tenant, d.Name, "", false), ShouldBeNil)
	})
}

func TestUpdateRestartAndRollback(t *testing.T) {
	Convey("TestUpdateRestartAndRollback", t, func() {
		d := fixture(t, 1)
		rs := func(rev string) *apps.ReplicaSet {
			x := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: d.Namespace, Name: "revision-" + rev, Annotations: map[string]string{revisionKey: rev},
				OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))}}}
			x.Spec.Template = *d.Spec.Template.DeepCopy()
			x.Spec.Template.Labels[apps.DefaultDeploymentUniqueLabelKey] = "hash"
			x.Spec.Template.Annotations[revisionKey] = rev
			x.Spec.Template.Spec.Containers[0].Image = "old:" + rev
			x.Spec.Replicas = ptr.To(int32(0))
			return x
		}
		foreign := rs("30")
		foreign.OwnerReferences[0].UID = "different"
		m := newManager(t, d, rs("2"), rs("10"), foreign)
		ctx := t.Context()
		history, err := m.Revisions(ctx, tenant, d.Name)
		So(err, ShouldBeNil)
		So(history, ShouldHaveLength, 2)
		So(history[0].Revision, ShouldEqual, 10)
		change := &Change{Op: Rollback, Input: Input{Name: d.Name, ResourceVersion: "old"}, Revision: 10}
		_, err = m.Apply(ctx, tenant, change)
		So(err, ShouldNotBeNil)
		change.ResourceVersion = ""
		got, err := m.Apply(ctx, tenant, change)
		So(err, ShouldBeNil)
		So(got.Spec.Template.Spec.Containers[0].Image, ShouldEqual, "old:10")
		So(got.Spec.Template.Labels, ShouldNotContainKey, apps.DefaultDeploymentUniqueLabelKey)
		So(got.Spec.Template.Annotations, ShouldNotContainKey, revisionKey)
		update := &Change{Op: Update, Input: Input{Name: d.Name, Template: validTemplate(), Replicas: ptr.To(int32(3))}}
		_, err = m.Apply(ctx, tenant, update)
		So(err, ShouldNotBeNil)
		update.Replicas = nil
		_, err = m.Apply(ctx, tenant, update)
		So(err, ShouldBeNil)
		got, err = m.Apply(ctx, tenant, &Change{Op: Restart, Input: Input{Name: d.Name}})
		So(err, ShouldBeNil)
		So(got.Spec.Template.Annotations[restartKey], ShouldNotBeEmpty)
		_, err = m.Apply(ctx, tenant, &Change{Op: Pause, Input: Input{Name: d.Name}})
		So(err, ShouldBeNil)
		got, err = m.Apply(ctx, tenant, &Change{Op: Resume, Input: Input{Name: d.Name}})
		So(err, ShouldBeNil)
		So(got.Spec.Paused, ShouldBeFalse)
	})
}

func TestPeakAndConvergence(t *testing.T) {
	Convey("TestPeakAndConvergence", t, func() {
		d := fixture(t, 2)
		next := d.DeepCopy()
		next.Spec.Template.Spec.Containers[0].Resources.Requests[gpu] = resource.MustParse("3")
		res := func(n string) v1.ResourceList { return v1.ResourceList{gpu: resource.MustParse(n)} }
		l := workload.Live{Active: res("2"), Terminating: res("1"), Count: 2}
		check := func(expected string, actual v1.ResourceList) {
			t.Helper()
			q := actual[gpu]
			So(q.String(), ShouldEqual, expected)
		}
		check("6", peak(nil, next, &l, false))
		check("9", peak(d, next, &l, true))
		next.Spec.Strategy.Type = apps.RecreateDeploymentStrategyType
		check("7", peak(d, next, &l, true))
		next.Spec.Replicas = ptr.To(int32(4))
		check("5", peak(d, next, &l, false))
		next.Spec.Replicas = ptr.To(int32(0))
		check("3", peak(d, next, &l, false))
		check("3", l.Steady(d))
		rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Generation: 1}, Spec: apps.ReplicaSetSpec{Replicas: ptr.To(int32(2))},
			Status: apps.ReplicaSetStatus{ObservedGeneration: 1, Replicas: 2}}
		st := state{Live: l, Sets: []*apps.ReplicaSet{rs}}
		now := time.Now()
		So(st.canGrow(d, now, now), ShouldBeNil)
		So(st.canGrow(d, now.Add(time.Second), now), ShouldNotBeNil)
		for _, v := range []*int32{&st.Count, &st.Deleting, &rs.Status.Replicas, &d.Status.Replicas} {
			*v++
			So(st.canGrow(d, now, now), ShouldNotBeNil)
			*v--
		}
		rs.Generation++
		So(st.canGrow(d, now, now), ShouldNotBeNil)
		rs.Generation--
		d.Generation++
		So(st.canGrow(d, now, now), ShouldNotBeNil)
	})
}

func TestHardAntiAffinity(t *testing.T) {
	Convey("TestHardAntiAffinity", t, func() {
		d := fixture(t, 1)
		in := validTemplate()
		in.HA = Required
		tpl, err := BuildTemplate(in, d.Labels)
		So(err, ShouldBeNil)
		d.Spec.Template = tpl
		node := func(id int, host string, capable bool) *v1.Node {
			n := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("node-%d", id), Labels: map[string]string{v1.LabelHostname: host}}}
			n.Status.Conditions = []v1.NodeCondition{{Type: v1.NodeReady, Status: v1.ConditionTrue}}
			n.Status.Allocatable = workload.Requests(&tpl.Spec)
			if !capable {
				delete(n.Status.Allocatable, gpu)
			}
			return n
		}
		m := newManager(t, node(1, "first", true), node(2, "first", true), node(3, "other", false))
		So(checkHA(t.Context(), m.Reader, d), ShouldNotBeNil)
		d.Spec.Strategy, err = strategy(Strategy{MaxSurge: "25%", MaxUnavailable: "25%"})
		So(err, ShouldBeNil)
		So(checkHA(t.Context(), m.Reader, d), ShouldNotBeNil)
		So(m.Writer.Create(t.Context(), node(4, "second", true)), ShouldBeNil)
		So(checkHA(t.Context(), m.Reader, d), ShouldBeNil)
		_, err = strategy(Strategy{MaxSurge: "0", MaxUnavailable: "0%"})
		So(err, ShouldNotBeNil)
		s, err := strategy(Strategy{Type: "Recreate"})
		So(err, ShouldBeNil)
		So(s.RollingUpdate, ShouldBeNil)
	})
}

func TestNamesAndIsolation(t *testing.T) {
	Convey("TestNamesAndIsolation", t, func() {
		d := fixture(t, 1)
		d.Name = strings.Repeat("a", 63)
		d.Annotations[networkKey] = `{"ports":[{"name":"web","port":80,"exposure":"Ingress"}],"pdb":true}`
		singlePlan, err := desired(d)
		So(err, ShouldBeNil)
		So(singlePlan.objects, ShouldHaveLength, 2)
		d.Spec.Replicas = ptr.To(int32(2))
		plan, err := desired(d)
		So(err, ShouldBeNil)
		So(plan.objects, ShouldHaveLength, 3)
		for name, obj := range plan.objects {
			So(len(name), ShouldBeLessThanOrEqualTo, 63)
			So(metav1.GetControllerOf(obj).UID, ShouldEqual, types.UID("original"))
		}
		other := d.DeepCopy()
		other.Labels[workload.Instance] = "abcdefghijkl"
		otherPlan, err := desired(other)
		So(err, ShouldBeNil)
		for name := range otherPlan.objects {
			So(plan.objects, ShouldNotContainKey, name)
		}
	})
}
