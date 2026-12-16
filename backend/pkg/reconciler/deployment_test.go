package reconciler

import (
	"context"
	"strings"
	"testing"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/service/workload"
)

type countUpdates struct {
	client.Client
	writes int
	parent bool
}

func (c *countUpdates) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	c.writes++
	if _, ok := obj.(*apps.Deployment); ok {
		c.parent = true
	}
	return c.Client.Update(ctx, obj, opts...)
}

func TestDeploymentReconciler(t *testing.T) {
	const network = "crater.raids.io/network"
	d := &apps.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "jobs", UID: "parent",
			Labels:      map[string]string{workload.ManagedBy: workload.Managed, workload.Instance: "fedcba654321", workload.Account: "4", workload.User: "7"},
			Annotations: map[string]string{network: `{"ports":[{"name":"rpc","port":9000,"exposure":"NodePort"}],"pdb":true}`}},
		Spec: apps.DeploymentSpec{Replicas: ptr.To(int32(2))},
	}
	k := fake.NewClientBuilder().WithObjects(d).Build()
	counter := &countUpdates{Client: k}
	r := &DeploymentReconciler{Store: workload.Store{Reader: k, Writer: counter, Namespace: d.Namespace}, Recorder: record.NewFakeRecorder(10)}
	ctx := t.Context()
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(d)}
	run := func() {
		t.Helper()
		if _, err := r.Reconcile(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	run()
	services := &v1.ServiceList{}
	budgets := &policy.PodDisruptionBudgetList{}
	if err := k.List(ctx, services); err != nil || len(services.Items) != 1 {
		t.Fatal("service missing", err)
	}
	if err := k.List(ctx, budgets); err != nil || len(budgets.Items) != 1 {
		t.Fatal("PDB missing", err)
	}
	svc := &services.Items[0]
	svc.Spec.ClusterIP = "192.0.2.5"
	svc.Spec.ClusterIPs = []string{svc.Spec.ClusterIP}
	svc.Spec.IPFamilies = []v1.IPFamily{v1.IPv4Protocol}
	svc.Spec.Ports[0].NodePort = 31020
	svc.Spec.Selector = nil
	if err := k.Update(ctx, svc); err != nil {
		t.Fatal(err)
	}
	run()
	run()
	if err := k.Get(ctx, client.ObjectKeyFromObject(svc), svc); err != nil {
		t.Fatal(err)
	}
	if svc.Spec.Ports[0].NodePort != 31020 || svc.Spec.ClusterIP != "192.0.2.5" || svc.Spec.Selector[workload.Instance] == "" {
		t.Fatal("lost allocations or selector")
	}
	if counter.parent || counter.writes != 1 {
		t.Fatalf("non-idempotent reconciler, updates=%d", counter.writes)
	}
	d.Annotations[network] = "{}"
	if err := k.Update(ctx, d); err != nil {
		t.Fatal(err)
	}
	run()
	assertPruned(t, k)
}

func assertPruned(t *testing.T, k client.Reader) {
	t.Helper()
	ctx := t.Context()
	services := &v1.ServiceList{}
	budgets := &policy.PodDisruptionBudgetList{}
	if err := k.List(ctx, services); err != nil || len(services.Items) != 0 {
		t.Fatal("obsolete service not pruned", err)
	}
	if err := k.List(ctx, budgets); err != nil || len(budgets.Items) != 0 {
		t.Fatal("obsolete PDB not pruned", err)
	}
}

func TestDeploymentReconciliationFailure(t *testing.T) {
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "broken", Namespace: "jobs", UID: "parent",
		Labels:      map[string]string{workload.ManagedBy: workload.Managed, workload.Instance: "abc"},
		Annotations: map[string]string{"crater.raids.io/network": "invalid"}}}
	k := fake.NewClientBuilder().WithObjects(d).Build()
	recorder := record.NewFakeRecorder(3)
	r := &DeploymentReconciler{Store: workload.Store{Reader: k, Writer: k, Namespace: d.Namespace},
		Recorder: recorder}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(d)}
	if _, err := r.Reconcile(t.Context(), req); err == nil {
		t.Fatal("failure must be returned for retry")
	}
	select {
	case event := <-recorder.Events:
		if !strings.HasPrefix(event, "Warning ReconciliationFailed ") {
			t.Fatalf("unexpected event: %s", event)
		}
	default:
		t.Fatal("missing reconciliation warning")
	}
}
