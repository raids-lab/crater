package deployment

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	policy "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	otherID        = "other"
	replacementUID = "replacement"
	webIngressJSON = `{"ports":[{"name":"web","port":80,"exposure":"Ingress"}]}`
)

func testDomain(t *testing.T) {
	t.Helper()
	cfg := config.GetConfig()
	old, settings := cfg.Host, cfg.CustomDeployment
	cfg.Host = "example.test"
	cfg.CustomDeployment.ReservedHostPrefixes = []string{"console"}
	t.Cleanup(func() { cfg.Host, cfg.CustomDeployment = old, settings })
}

func ingressNetwork(host string) *Network {
	return &Network{Ports: []Port{{Name: "web", Port: 8080, Exposure: ingressMode, Host: host}}}
}

func nodeNetwork(port int32) *Network {
	return &Network{Ports: []Port{{Name: "rpc", Port: 8000, Exposure: nodePortMode, NodePort: port}}}
}

func assertCode(t *testing.T, err error, code bizerr.BizCode) {
	t.Helper()
	if b, ok := bizerr.FromError(err); !ok || b.Code != code {
		t.Fatalf("expected business code %d, got %v", code, err)
	}
}

func updateNetwork(t *testing.T, m *Manager, n *Network) (*apps.Deployment, error) {
	t.Helper()
	d, err := m.Get(t.Context(), tenant, testName, false)
	if err != nil {
		t.Fatal(err)
	}
	return m.Apply(t.Context(), tenant, &Change{Op: Update, Input: Input{Name: d.Name, Network: n, ResourceVersion: d.ResourceVersion}})
}

func TestHostAndPortValidation(t *testing.T) {
	testDomain(t)
	for _, raw := range []string{" Web-1 ", " WEB-1.EXAMPLE.Test. "} {
		n := ingressNetwork(raw)
		if err := n.validate(); err != nil || n.Ports[0].Host != "web-1.example.test" {
			t.Fatal("normalization", raw, err)
		}
	}
	for _, raw := range []string{" ", ".", "example.test", "foo.example.test.evil", "fooexample.test", "x.y",
		"*.example.test", "a.b.example.test", "a..", "https://abc", "a:443", "a/b", "-a", "a_", strings.Repeat("a", 64),
		"cs-manual", "grafana-crater", "harbor-crater", "API", "www", "auth", "sso", "storage", "webdav", "console"} {
		if ingressNetwork(raw).validate() == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	n := ingressNetwork("a")
	n.Ports[0].Exposure = internalMode
	if n.validate() == nil {
		t.Fatal("host on internal rule")
	}
	for _, port := range []int32{-1, 29999, 32768} {
		if nodeNetwork(port).validate() == nil {
			t.Fatal("out of range", port)
		}
	}
	for _, port := range []int32{0, 30000, 32767} {
		if err := nodeNetwork(port).validate(); err != nil {
			t.Fatal(err)
		}
	}
	n = nodeNetwork(31000)
	n.Ports = append(n.Ports, Port{Name: "ssh", Port: 22, Exposure: nodePortMode, NodePort: 31000})
	if n.validate() == nil {
		t.Fatal("accepted duplicate NodePort")
	}
	n.Ports[1].Exposure = ingressMode
	if n.validate() == nil {
		t.Fatal("accepted NodePort on Ingress")
	}
	d := fixture(t, 1)
	d.Annotations[networkKey] = `{"ports":[{"name":"web","port":80,"exposure":"Ingress","host":"cs-legacy.example.test"}]}`
	if err := setOptions(d, &Input{Network: ingressNetwork("cs-legacy")}); err != nil {
		t.Fatal(err)
	}
	if setOptions(d, &Input{Network: ingressNetwork("cs-other")}) == nil {
		t.Fatal("reserved name transferred")
	}
}

type childWrites struct {
	client.Writer
	creates, updates, deletes int
}

func (w *childWrites) Create(ctx context.Context, o client.Object, opts ...client.CreateOption) error {
	w.creates++
	return w.Writer.Create(ctx, o, opts...)
}

func (w *childWrites) Update(ctx context.Context, o client.Object, opts ...client.UpdateOption) error {
	w.updates++
	return w.Writer.Update(ctx, o, opts...)
}

func (w *childWrites) Delete(ctx context.Context, o client.Object, opts ...client.DeleteOption) error {
	w.deletes++
	return w.Writer.Delete(ctx, o, opts...)
}

func TestAdoptionFreezeAndIdentity(t *testing.T) {
	testDomain(t)
	ctx := t.Context()
	d := fixture(t, 1)
	d.Annotations[networkKey] = webIngressJSON
	d.Annotations[bindingsKey] = `{"adopting":true,"ports":{"web":{"serviceName":"original","serviceUID":"s","ingressName":"original","ingressUID":"i"}}}`
	owner := *metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))
	meta := metav1.ObjectMeta{Name: "pending", Namespace: testNS, Labels: d.Labels, OwnerReferences: []metav1.OwnerReference{owner}}
	service := &v1.Service{ObjectMeta: meta, Spec: v1.ServiceSpec{Type: v1.ServiceTypeNodePort, Ports: []v1.ServicePort{{NodePort: 30916}}}}
	m := newManager(t, d, service, &net.Ingress{ObjectMeta: meta})
	w := &childWrites{Writer: m.Writer}
	m.Writer = w
	for range 2 {
		live, err := m.Get(ctx, tenant, d.Name, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SyncChildren(ctx, m.Store, live, true); err != nil {
			t.Fatal(err)
		}
	}
	_, err := updateNetwork(t, m, &Network{Ports: []Port{}})
	assertCode(t, err, bizerr.Conflict.NetworkAdopting)
	assertCode(t, m.Delete(ctx, tenant, d.Name, "", false), bizerr.Conflict.NetworkAdopting)
	d.Annotations[bindingsKey] = strings.Replace(d.Annotations[bindingsKey], "true", "false", 1)
	plan, err := desired(d)
	if err != nil || len(plan.objects) != 2 || plan.endpoints[0].Service != "original" {
		t.Fatal("lost binding", err)
	}
	checkBoundChildIdentity(t, m, d, plan, w.Writer)
	if w.creates+w.updates+w.deletes != 0 {
		t.Fatalf("unsafe writes: %+v", w)
	}
	assertCode(t, checkRetired(ctx, m.Reader, d, d.DeepCopy(), children{}), bizerr.Conflict.DependencyConflict)
	v, err := m.View(ctx, d, true)
	if err != nil || v.ReconcileHealth != Degraded || v.Reason == "" {
		t.Fatal("missing degradation", err)
	}
}

func checkBoundChildIdentity(t *testing.T, m *Manager, d *apps.Deployment, plan children, writer client.Writer) {
	t.Helper()
	ctx := t.Context()
	for _, want := range plan.objects {
		for _, missing := range []bool{true, false} {
			if !missing {
				other := want.DeepCopyObject().(client.Object)
				other.SetUID("impostor")
				if err := writer.Create(ctx, other); err != nil {
					t.Fatal(err)
				}
			}
			_, err := syncChild(ctx, m.Store, d, want, true)
			var p childProblem
			if !errors.As(err, &p) {
				t.Fatal("missing or replaced bound child accepted", err)
			}
		}
	}
}

func TestStalePlanCannotWriteDuringAdoption(t *testing.T) {
	d := fixture(t, 1)
	d.Annotations[networkKey] = `{"ports":[{"name":"web","port":80,"exposure":"ClusterIP"}]}`
	live := d.DeepCopy()
	live.Annotations[bindingsKey] = `{"adopting":true,"ports":{}}`
	m := newManager(t, live)
	w := &childWrites{Writer: m.Writer}
	m.Writer = w
	if _, err := SyncChildren(t.Context(), m.Store, d, true); err == nil || w.creates+w.updates+w.deletes != 0 {
		t.Fatal("stale reconciliation was not fenced", err)
	}
}

func TestBoundIngressConvergenceAndSwitch(t *testing.T) {
	testDomain(t)
	ctx := t.Context()
	d := fixture(t, 1)
	d.Annotations[networkKey] = `{"ports":[{"name":"web","port":80,"exposure":"Ingress","host":"demo.example.test"}]}`
	d.Annotations[bindingsKey] = `{"ports":{"web":{"serviceName":"legacy","serviceUID":"s","ingressName":"route","ingressUID":"i"}}}`
	plan, err := desired(d)
	if err != nil {
		t.Fatal(err)
	}
	ing := plan.objects["route"].(*net.Ingress)
	if len(ing.Annotations) != 5 || ing.Spec.Rules[0].HTTP.Paths[0].Backend.Service.Name != "legacy" {
		t.Fatal("incorrect target or annotation count")
	}
	ing.Annotations = map[string]string{"nginx.ingress.kubernetes.io/force-ssl-redirect": "true", "external": "keep"}
	ing.Labels["external"] = "keep"
	ing.Spec.TLS[0].SecretName = "original-tls"
	class := "existing"
	ing.Spec.IngressClassName = &class
	m := newManager(t, d, ing, plan.objects["legacy"])
	w := &childWrites{Writer: m.Writer}
	m.Writer = w
	checkIngressConvergence(t, m, d, ing, w, class)
	n := nodeNetwork(30916)
	n.Ports[0].Name = "web"
	updated, err := updateNetwork(t, m, n)
	if err != nil {
		t.Fatal(err)
	}
	b, err := bindings(updated)
	if err != nil || b.Ports["web"] != (Binding{ServiceName: "legacy", ServiceUID: "s"}) {
		t.Fatal("wrong surviving binding", b, err)
	}
	if !apierrors.IsNotFound(m.Reader.Get(ctx, client.ObjectKeyFromObject(ing), &net.Ingress{})) {
		t.Fatal("obsolete ingress retained")
	}
	updated, err = updateNetwork(t, m, &Network{Ports: []Port{}})
	if err != nil {
		t.Fatal(err)
	}
	if b, err = bindings(updated); err != nil || len(b.Ports) != 0 {
		t.Fatal("stale bindings", b, err)
	}
}

func checkIngressConvergence(t *testing.T, m *Manager, d *apps.Deployment, ing *net.Ingress, w *childWrites, class string) {
	t.Helper()
	ctx := t.Context()
	for range 3 {
		// The first pass restores the missing host ledger and repairs the route.
		if _, err := SyncChildren(ctx, m.Store, d, true); err != nil || w.updates != 1 || w.creates != 1 || w.deletes != 0 {
			t.Fatal("unexpected writes", err, w)
		}
	}
	var live net.Ingress
	if err := m.Reader.Get(ctx, client.ObjectKeyFromObject(ing), &live); err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"crater.raids.io/port-name": "web", "external": "keep",
		"nginx.ingress.kubernetes.io/force-ssl-redirect": "true", "nginx.ingress.kubernetes.io/proxy-body-size": "20480m",
		"nginx.ingress.kubernetes.io/proxy-connect-timeout": "300", "nginx.ingress.kubernetes.io/proxy-send-timeout": "300",
		"nginx.ingress.kubernetes.io/proxy-read-timeout": "300"}
	if !reflect.DeepEqual(live.Annotations, expected) || live.Labels["external"] != "keep" ||
		*live.Spec.IngressClassName != class || live.Spec.TLS[0].SecretName != "original-tls" {
		t.Fatal("lost metadata", live)
	}
}

func TestNodePortMergeAndConflicts(t *testing.T) {
	d := fixture(t, 1)
	d.Annotations[networkKey] = `{"ports":[{"name":"rpc","port":8000,"exposure":"NodePort"}]}`
	plan, err := desired(d)
	if err != nil {
		t.Fatal(err)
	}
	svc := plan.objects[plan.endpoints[0].Service].(*v1.Service)
	svc.UID = "service"
	svc.Spec.ClusterIP = "10.1.2.3"
	svc.Spec.Ports[0].NodePort = 31001
	for _, port := range []int32{0, 31002} {
		if err := setOptions(d, &Input{Network: nodeNetwork(port)}); err != nil {
			t.Fatal(err)
		}
		next, err := desired(d)
		if err != nil {
			t.Fatal(err)
		}
		merge(svc, next.objects[svc.Name])
		if svc.Spec.Ports[0].NodePort != max(port, 31001) || svc.Spec.ClusterIP != "10.1.2.3" {
			t.Fatal("lost allocation or explicit change", svc)
		}
	}
	m := newManager(t, d, svc)
	if _, err := updateNetwork(t, m, nodeNetwork(31002)); err != nil {
		t.Fatal("own port rejected", err)
	}
	rename := nodeNetwork(31002)
	rename.Ports[0].Name = "renamed"
	_, err = updateNetwork(t, m, rename)
	assertCode(t, err, bizerr.Conflict.NodePortConflict)
	for _, kind := range []v1.ServiceType{v1.ServiceTypeNodePort, v1.ServiceTypeLoadBalancer} {
		other := &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: "private", Namespace: otherID, UID: otherID},
			Spec: v1.ServiceSpec{Type: kind, Ports: []v1.ServicePort{{}, {NodePort: 31003}}, HealthCheckNodePort: 31004}}
		for _, port := range []int32{31003, 31004} {
			_, err := updateNetwork(t, newManager(t, d, svc, other), nodeNetwork(port))
			assertCode(t, err, bizerr.Conflict.NodePortConflict)
		}
	}
	checkNodePortRemoval(t, d, svc)
	bad := func(reason string) error {
		return apierrors.NewInvalid(schema.GroupKind{Kind: serviceKind}, "demo", field.ErrorList{
			field.Invalid(field.NewPath("spec", "ports").Index(0).Child("nodePort"), 31001, reason)})
	}
	assertCode(t, childWriteError(svc, bad("provided port is already allocated")), bizerr.Conflict.NodePortConflict)
	unrelated := bad("port out of range")
	plain := plainErr("provided port is already allocated")
	if !errors.Is(childWriteError(svc, unrelated), unrelated) || !errors.Is(childWriteError(svc, plain), plain) {
		t.Fatal("misclassified validation failure")
	}
}

func checkNodePortRemoval(t *testing.T, d *apps.Deployment, svc *v1.Service) {
	t.Helper()
	for _, mode := range []string{internalMode, ingressMode} {
		n := nodeNetwork(0)
		n.Ports[0].Exposure = mode
		if err := setOptions(d, &Input{Network: n}); err != nil {
			t.Fatal(err)
		}
		next, err := desired(d)
		if err != nil {
			t.Fatal(err)
		}
		old := svc.DeepCopy()
		merge(old, next.objects[svc.Name])
		if old.Spec.Type != v1.ServiceTypeClusterIP || old.Spec.Ports[0].NodePort != 0 || old.Spec.ExternalTrafficPolicy != "" {
			t.Fatal("retained node settings", old)
		}
	}
}

func TestNetworkOnlyDoesNotRollPods(t *testing.T) {
	testDomain(t)
	for _, mode := range []string{"paused", "rolling", "zero"} {
		t.Run(mode, func(t *testing.T) {
			d := fixture(t, 2)
			d.Annotations[networkKey] = `{"ports":[],"pdb":true}`
			switch mode {
			case "paused":
				d.Spec.Paused = true
			case "rolling":
				d.Status.UpdatedReplicas = 0
			case "zero":
				d = fixture(t, 0)
			}
			m := newManager(t, d)
			member := false
			m.Member = func(_ context.Context, account, user uint) error {
				member = account == tenant.AccountID && user == tenant.UserID
				return nil
			}
			var n Network
			if err := json.Unmarshal([]byte(webIngressJSON), &n); err != nil {
				t.Fatal(err)
			}
			got, err := updateNetwork(t, m, &n)
			if err != nil || !member || !equality.Semantic.DeepEqual(got.Spec, d.Spec) {
				t.Fatal("network update changed deployment spec or skipped membership", err)
			}
			checkNetworkProjection(t, m, got, mode)
			m.Member = func(context.Context, uint, uint) error { return bizerr.Forbidden.NoProjectAccess.New("denied") }
			_, err = updateNetwork(t, m, &Network{Ports: []Port{}})
			assertCode(t, err, bizerr.Forbidden.NoProjectAccess)
		})
	}
}

func checkNetworkProjection(t *testing.T, m *Manager, got *apps.Deployment, mode string) {
	t.Helper()
	v, err := m.View(t.Context(), got, true)
	if err != nil || v.ReconcileHealth != Ready || len(v.Endpoints) != 1 || v.Network.Ports[0].Host != "" ||
		!strings.HasPrefix(v.Endpoints[0].Host, "cs-") || v.Endpoints[0].Port != 80 || v.Endpoints[0].Service == "" {
		t.Fatal("incorrect network projection", err, v)
	}
	var list policy.PodDisruptionBudgetList
	if err := m.Reader.List(t.Context(), &list); err != nil || mode != "zero" && len(list.Items) != 1 {
		t.Fatal("PDB lost", err)
	}
}
