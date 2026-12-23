package reconciler

import (
	"testing"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/service/workload"
)

func TestReconcileDuringAdoptionAndRestart(t *testing.T) {
	const key = "crater.raids.io/network-bindings"
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "demo", Namespace: "jobs", UID: "d",
		Labels: map[string]string{workload.ManagedBy: workload.Managed, workload.Instance: "instance"},
		Annotations: map[string]string{
			key:                       `{"adopting":true,"ports":{"web":{"ingressName":"old","ingressUID":"i"},"np":{"serviceName":"np","serviceUID":"s"}}}`,
			"crater.raids.io/network": `{"ports":[{"name":"web","port":80,"exposure":"ClusterIP"}]}`,
		}}}
	controller := *metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))
	meta := metav1.ObjectMeta{Name: "old", Namespace: d.Namespace, UID: "i", Labels: d.Labels,
		OwnerReferences: []metav1.OwnerReference{controller}}
	route := &net.Ingress{ObjectMeta: meta}
	meta.Name, meta.UID = "np", "s"
	service := &v1.Service{ObjectMeta: meta, Spec: v1.ServiceSpec{Type: v1.ServiceTypeNodePort,
		Ports: []v1.ServicePort{{NodePort: 32528}}}}
	k := fake.NewClientBuilder().WithObjects(d, route, service).Build()
	ctx := t.Context()
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(d)}
	for range 2 {
		r := &DeploymentReconciler{Store: workload.Store{Reader: k, Writer: k, Namespace: d.Namespace},
			Recorder: record.NewFakeRecorder(1)}
		if _, err := r.Reconcile(ctx, req); err != nil {
			t.Fatal(err)
		}
		var services v1.ServiceList
		var routes net.IngressList
		if err := k.List(ctx, &services); err != nil || len(services.Items) != 1 ||
			services.Items[0].UID != "s" || services.Items[0].Spec.Ports[0].NodePort != 32528 {
			t.Fatal("original NodePort changed during adoption", err)
		}
		if err := k.List(ctx, &routes); err != nil || len(routes.Items) != 1 || routes.Items[0].UID != "i" {
			t.Fatal("original ingress changed during adoption", err)
		}
	}
}
