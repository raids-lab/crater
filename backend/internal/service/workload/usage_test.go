package workload

import (
	"testing"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/pkg/config"
)

func TestUsageAndDeletionFence(t *testing.T) {
	ctx := t.Context()
	ns := config.GetConfig().Namespaces.Job
	labels := map[string]string{ManagedBy: Managed, Instance: "abcd", Name: "web", Account: "4", User: "7", Queue: "queue"}
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns, Labels: labels}}
	d.Spec.Replicas = ptr.To(int32(3))
	d.Spec.Template.Spec.Containers = []v1.Container{{Resources: v1.ResourceRequirements{Requests: v1.ResourceList{v1.ResourceCPU: resource.MustParse("1")}}}}
	p := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: ns, Labels: labels}, Spec: d.Spec.Template.Spec, Status: v1.PodStatus{Phase: v1.PodRunning}}
	k := fake.NewClientBuilder().WithObjects(d, p).Build()
	store := Store{Reader: k, Writer: k, Namespace: ns}
	running, pending, err := store.ExtraUsage(ctx, 7, 4, "queue")
	if err != nil || running.Cpu().String() != "1" || pending.Cpu().String() != "2" {
		t.Fatalf("running %v pending %v %v", running, pending, err)
	}
	for _, scope := range [][2]uint{{4, 0}, {0, 7}, {4, 7}} {
		if err := GuardDelete(ctx, k, scope[0], scope[1], func() error { return nil }); err == nil {
			t.Fatal("managed service did not block deletion")
		}
	}
	item := Reservation{Key: DeploymentKey(d), AccountID: 4, UserID: 7, Queue: "queue", State: Pending, LeaseUntil: time.Now().Add(Lease),
		Resources: v1.ResourceList{v1.ResourceCPU: resource.MustParse("4")}}
	if err := store.Put(ctx, &item); err != nil {
		t.Fatal(err)
	}
	usage, err := store.Services(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	usage.Merge(entries, time.Now())
	total := usage.Total(7, "queue", "")
	if total.Cpu().String() != "4" {
		t.Fatal("instance counted twice")
	}
	if err := k.Delete(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, scope := range [][2]uint{{4, 0}, {0, 7}, {4, 7}} {
		if err := GuardDelete(ctx, k, scope[0], scope[1], func() error { return nil }); err == nil {
			t.Fatal("reservation did not block deletion")
		}
	}
	if err := GuardDelete(ctx, k, 5, 7, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}
