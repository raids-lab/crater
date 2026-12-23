package deployment

import (
	"context"
	"errors"
	"strings"
	"testing"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/hostclaim"
)

type ingressDuringCAS struct{ client.Writer }

func (w ingressDuringCAS) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	if cm, ok := obj.(*v1.ConfigMap); ok && cm.Name == hostclaim.Name {
		// A competing writer wins the initial ledger creation. Its Ingress
		// only becomes visible after our first cluster-wide scan.
		other := cm.DeepCopy()
		other.Data = nil
		if err := w.Writer.Create(ctx, other); err != nil {
			return err
		}
		route := &net.Ingress{ObjectMeta: metav1.ObjectMeta{Name: otherID, Namespace: "another-namespace"},
			Spec: net.IngressSpec{Rules: []net.IngressRule{{Host: "demo.example.test"}}}}
		if err := w.Writer.Create(ctx, route); err != nil {
			return err
		}
	}
	return w.Writer.Create(ctx, obj, opts...)
}

func TestReconcileRescansOnClaimRace(t *testing.T) {
	testDomain(t)
	d := fixture(t, 1)
	if err := setOptions(d, &Input{Network: ingressNetwork("demo")}); err != nil {
		t.Fatal(err)
	}
	m := newManager(t, d)
	m.Writer = ingressDuringCAS{m.Writer}
	var problem childProblem
	if _, err := SyncChildren(t.Context(), m.Store, d, true); !errors.As(err, &problem) ||
		!strings.Contains(problem.Error(), "host") {
		t.Fatal("missed competing ingress on CAS retry", err)
	}
	var routes net.IngressList
	if err := m.Reader.List(t.Context(), &routes); err != nil || len(routes.Items) != 1 ||
		routes.Items[0].Namespace == testNS || len(claimsFor(t, m)) != 0 {
		t.Fatal("published or claimed a conflicting host", err)
	}
}

const conflictHost = "demo.example.test"

func TestReconcileHostConflicts(t *testing.T) {
	testDomain(t)
	ctx := t.Context()
	for _, scenario := range []string{"missing", "drift", "other port", "other UID", "pending", "replaced binding"} {
		t.Run(scenario, func(t *testing.T) {
			d := fixture(t, 1)
			if err := setOptions(d, &Input{Network: ingressNetwork(conflictHost)}); err != nil {
				t.Fatal(err)
			}
			if scenario == "replaced binding" {
				d.Annotations[bindingsKey] = `{"ports":{"web":{"ingressName":"legacy","ingressUID":"original"}}}`
			}
			m := hostConflictManager(t, d, scenario)
			claim := hostclaim.Claim{DeploymentKey: workload.DeploymentKey(d), PortName: "web", OwnerUID: string(d.UID)}
			switch scenario {
			case "other port":
				claim.PortName = otherID
			case "other UID":
				claim.OwnerUID = otherID
			case "pending":
				claim.RequestID = "unconfirmed"
			}
			if err := ledger(m.Store).Change(ctx, func(entries map[string]hostclaim.Claim) error {
				entries[conflictHost] = claim
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			w := &childWrites{Writer: m.Writer}
			m.Writer = w
			var problem childProblem
			if _, err := SyncChildren(ctx, m.Store, d, true); !errors.As(err, &problem) ||
				!strings.Contains(problem.Error(), "host") {
				t.Fatal("expected tenant-safe host conflict", err)
			}
			v, err := m.View(ctx, d, false)
			if err != nil || v.ReconcileHealth != Degraded || v.Reason != problem.Error() {
				t.Fatal("missing conflict in view", v, err)
			}
			if w.creates+w.updates+w.deletes != 0 || claimsFor(t, m)[conflictHost] != claim {
				t.Fatal("conflict changed a route or claim", w)
			}
		})
	}
}

func hostConflictManager(t *testing.T, d *apps.Deployment, scenario string) *Manager {
	t.Helper()
	plan, err := desired(d)
	if err != nil {
		t.Fatal(err)
	}
	var route *net.Ingress
	objects := []client.Object{d}
	for _, obj := range plan.objects {
		if ing, ok := obj.(*net.Ingress); ok {
			route = ing
		} else {
			objects = append(objects, obj)
		}
	}
	switch scenario {
	case "missing", "drift":
		other := &net.Ingress{ObjectMeta: metav1.ObjectMeta{Name: route.Name, Namespace: "another-namespace", UID: otherID},
			Spec: net.IngressSpec{Rules: []net.IngressRule{{Host: conflictHost}}}}
		if scenario == "drift" {
			other.Spec.Rules[0].Host = "*.example.test"
			route.Spec.Rules[0].Host = "old.example.test"
			objects = append(objects, route)
		}
		objects = append(objects, other)
	case "replaced binding":
		route.UID = replacementUID
		objects = append(objects, route)
	}
	return newManager(t, objects...)
}

func TestReconcileRestoresHostClaim(t *testing.T) {
	testDomain(t)
	ctx := t.Context()
	d := fixture(t, 1)
	m := newManager(t, d)
	d, err := updateNetwork(t, m, ingressNetwork("demo"))
	if err != nil {
		t.Fatal(err)
	}
	key := client.ObjectKey{Namespace: testNS, Name: hostclaim.Name}
	var cm v1.ConfigMap
	if err := m.Reader.Get(ctx, key, &cm); err != nil {
		t.Fatal(err)
	}
	if err := m.Writer.Delete(ctx, &cm); err != nil {
		t.Fatal(err)
	}
	v, err := m.View(ctx, d, true)
	if err != nil || v.ReconcileHealth != Degraded || !apierrors.IsNotFound(m.Reader.Get(ctx, key, &cm)) {
		t.Fatal("read-only projection must not restore the claim", v, err)
	}
	w := &childWrites{Writer: m.Writer}
	m.Writer = w
	for range 2 {
		if _, err := SyncChildren(ctx, m.Store, d, true); err != nil {
			t.Fatal(err)
		}
	}
	want := hostclaim.Claim{DeploymentKey: workload.DeploymentKey(d), PortName: "web", OwnerUID: string(d.UID)}
	if claimsFor(t, m)["demo.example.test"] != want || w.creates != 1 || w.updates+w.deletes != 0 {
		t.Fatal("expected one committed claim with no route churn", w)
	}
}

func TestStoredNetworksRemainRepairable(t *testing.T) {
	for _, scenario := range []string{"reserved prefix", "narrower range", "malformed JSON"} {
		t.Run(scenario, func(t *testing.T) {
			testDomain(t)
			ctx := t.Context()
			d, other := fixture(t, 1), fixture(t, 1)
			other.Name, other.UID = "healthy", otherID
			n := ingressNetwork("demo")
			if scenario == "narrower range" {
				n = nodeNetwork(31000)
			}
			if err := setOptions(d, &Input{Network: n}); err != nil {
				t.Fatal(err)
			}
			cfg := &config.GetConfig().CustomDeployment
			switch scenario {
			case "reserved prefix":
				cfg.ReservedHostPrefixes = []string{"demo"}
			case "narrower range":
				cfg.NodePortMin, cfg.NodePortMax = 20000, 21000
			case "malformed JSON":
				d.Annotations[networkKey] = "{"
				d.Annotations[bindingsKey] = `{"ports":{"web":{"serviceName":"old","serviceUID":"original"}}}`
			}
			m := newManager(t, d, other)
			checkStoredNetworkViews(t, m, d, n, scenario)
			repaired, err := updateNetwork(t, m, &Network{Ports: []Port{}})
			if err != nil {
				t.Fatal("could not clear obsolete network", err)
			}
			v, err := m.View(ctx, repaired, true)
			if err != nil || v.ReconcileHealth != Ready || len(v.Network.Ports) != 0 {
				t.Fatal("repair did not converge", v, err)
			}
		})
	}
}

func checkStoredNetworkViews(t *testing.T, m *Manager, d *apps.Deployment, n *Network, scenario string) {
	t.Helper()
	ctx := t.Context()
	views, err := m.Views(ctx, tenant, false)
	if err != nil || len(views) != 2 || views[0].ReconcileHealth != Degraded ||
		views[0].Reason == "" || views[1].ReconcileHealth != Ready {
		t.Fatal("bad network affected the list", views, err)
	}
	if scenario != "malformed JSON" {
		stored, err := readNetwork(d)
		if err != nil || len(stored.Ports) != 1 || stored.Ports[0] != n.Ports[0] ||
			views[0].Network.Ports[0] != n.Ports[0] {
			t.Fatal("stored network is not readable", err)
		}
		_, err = updateNetwork(t, m, n)
		assertCode(t, err, bizerr.BadRequest.ParameterError)
	}
}

func TestRepairMalformedMixedNetwork(t *testing.T) {
	for _, raw := range []string{"{", `{}`, `{"ports":null}`} {
		t.Run(raw, func(t *testing.T) {
			testRepairMalformedMixedNetwork(t, raw)
		})
	}
}

func testRepairMalformedMixedNetwork(t *testing.T, raw string) {
	testDomain(t)
	ctx := t.Context()
	d := fixture(t, 1)
	d.Annotations[networkKey] = `{"ports":[{"name":"web","port":80,"exposure":"Ingress","host":"web.example.test"},{"name":"api","port":8080,"exposure":"Ingress"}]}`
	d.Annotations[bindingsKey] = `{"ports":{"web":{"serviceName":"legacy","serviceUID":"original-service","ingressName":"legacy","ingressUID":"original-route"}}}`
	plan, err := desired(d)
	if err != nil {
		t.Fatal(err)
	}
	objects := []client.Object{d}
	for _, obj := range plan.objects {
		if obj.GetUID() == "" {
			obj.SetUID(types.UID(obj.GetName()))
		}
		objects = append(objects, obj)
	}
	m := newManager(t, objects...)
	if _, err := SyncChildren(ctx, m.Store, d, true); err != nil || len(claimsFor(t, m)) != 2 {
		t.Fatal("mixed ingress setup failed", err)
	}
	live, err := m.Get(ctx, tenant, d.Name, false)
	if err != nil {
		t.Fatal(err)
	}
	live.Annotations[networkKey] = raw
	if err := m.Writer.Update(ctx, live); err != nil {
		t.Fatal(err)
	}
	if _, err := updateNetwork(t, m, &Network{Ports: []Port{}}); err != nil {
		t.Fatal(err)
	}
	// The adopted name can be reused immediately after deletion.
	external := &v1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: d.Namespace, Name: "legacy", UID: replacementUID, Labels: d.Labels}}
	if err := m.Writer.Create(ctx, external); err != nil {
		t.Fatal(err)
	}
	checkMixedNetworkRepair(t, m, d, external)
}

func checkMixedNetworkRepair(t *testing.T, m *Manager, d *apps.Deployment, external *v1.Service) {
	t.Helper()
	ctx := t.Context()
	for range 3 {
		live, err := m.Get(ctx, tenant, d.Name, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SyncChildren(ctx, m.Store, live, true); err != nil {
			t.Fatal(err)
		}
		var routes net.IngressList
		if err := m.Reader.List(ctx, &routes); err != nil || len(routes.Items) != 0 || len(claimsFor(t, m)) != 0 {
			t.Fatal("public ingress or host claim survived repair", routes.Items, err)
		}
		var services v1.ServiceList
		if err := m.Reader.List(ctx, &services); err != nil || len(services.Items) != 1 || services.Items[0].UID != external.UID {
			t.Fatal("incorrect service retirement", services.Items, err)
		}
		v, err := m.View(ctx, live, true)
		if err != nil || v.ReconcileHealth != Ready || len(v.Network.Ports) != 0 {
			t.Fatal("repair did not converge", v, err)
		}
	}
}

func TestRepairRejectsUnverifiedIngress(t *testing.T) {
	for _, scenario := range []string{"unknown name", "reused managed name"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			d := fixture(t, 1)
			plan, err := planChildren(d, *ingressNetwork("demo.example.test"))
			if err != nil {
				t.Fatal(err)
			}
			route := plan.objects[childName("ci", d.Name, digest(d, "web"))].(*net.Ingress)
			route.UID = replacementUID
			d.Annotations[networkKey] = "{"
			b := networkBindings{Ports: map[string]Binding{}}
			if scenario == "reused managed name" {
				b.Ports["web"] = Binding{IngressName: route.Name, IngressUID: "original"}
			} else {
				route.Name = "unknown"
			}
			if err := b.store(d); err != nil {
				t.Fatal(err)
			}
			m := newManager(t, d, route)
			var saved *SavedError
			if _, err := updateNetwork(t, m, &Network{Ports: []Port{}}); !errors.As(err, &saved) {
				t.Fatal("unverified ingress was not reported after saving", err)
			}
			for range 3 {
				live, err := m.Get(ctx, tenant, d.Name, false)
				if err != nil {
					t.Fatal(err)
				}
				var problem childProblem
				if _, err := SyncChildren(ctx, m.Store, live, true); !errors.As(err, &problem) || !strings.Contains(problem.Error(), route.Name) {
					t.Fatal("missing identity diagnostic", err)
				}
				v, err := m.View(ctx, live, false)
				if err != nil || v.ReconcileHealth != Degraded || v.Reason != problem.Error() {
					t.Fatal("unverified ingress silently reported as ready", v, err)
				}
				var current net.Ingress
				if err := m.Reader.Get(ctx, client.ObjectKeyFromObject(route), &current); err != nil || current.UID != route.UID {
					t.Fatal("unverified ingress was deleted", err)
				}
			}
		})
	}
}

func TestCapabilitiesMatchNodePortAdmission(t *testing.T) {
	testDomain(t)
	m := newManager(t)
	cfg := &config.GetConfig().CustomDeployment
	for _, tc := range []struct{ low, high, minPort, maxPort int32 }{
		{0, 0, 30000, 32767}, {20000, 21000, 20000, 21000}, {20000, 0, 20000, 32767}, {0, 32000, 30000, 32000},
	} {
		cfg.NodePortMin, cfg.NodePortMax = tc.low, tc.high
		c, err := m.Capabilities(t.Context())
		if err != nil || c.NodePortMin != tc.minPort || c.NodePortMax != tc.maxPort {
			t.Fatal("wrong effective range", c, err)
		}
		for _, port := range []int32{tc.minPort - 1, tc.minPort, 20500, tc.maxPort, tc.maxPort + 1} {
			if (nodeNetwork(port).validate() == nil) != (tc.minPort <= port && port <= tc.maxPort) {
				t.Fatal("capability and admission disagree", port, c)
			}
		}
	}
}
