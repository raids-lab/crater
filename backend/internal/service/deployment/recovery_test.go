package deployment

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	apps "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/service/workload"
)

func TestNoTransparentWriteRetries(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	k, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	m := newManager(t)
	m.REST = k.AppsV1().RESTClient()
	for _, create := range []bool{true, false} {
		if err := m.write(t.Context(), fixture(t, 1), create); err == nil {
			t.Fatal("write unexpectedly succeeded")
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("unexpected retry count %d", calls.Load())
	}
}

type deleteCheck struct {
	client.Writer
	bound bool
}

func (w *deleteCheck) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	options := (&client.DeleteOptions{}).ApplyOptions(opts)
	w.bound = options.Preconditions != nil && options.Preconditions.UID != nil && *options.Preconditions.UID == obj.GetUID()
	return w.Writer.Delete(ctx, obj, opts...)
}

func TestScaleFromZeroRecoveryAndDelete(t *testing.T) {
	ctx := t.Context()
	d := fixture(t, 0)
	m := newManager(t, d)
	now := time.Now()
	key := workload.DeploymentKey(d)
	e := &workload.Reservation{Key: key, AccountID: tenant.AccountID, UserID: tenant.UserID, State: workload.Cooldown,
		Generation: d.Generation, CooldownUntil: now.Add(workload.CooldownPeriod)}
	if err := m.Put(ctx, e); err != nil {
		t.Fatal(err)
	}
	scale := &Change{Op: Scale, Input: Input{Name: d.Name, Replicas: ptr.To(int32(1))}}
	if _, err := m.Apply(ctx, tenant, scale); err == nil {
		t.Fatal("cooldown bypassed")
	}
	w := Reservations{Store: m.Store}
	if err := w.Sweep(ctx, now.Add(workload.CooldownPeriod)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Apply(ctx, tenant, scale); err != nil {
		t.Fatal(err)
	}
	items, err := m.List(ctx)
	if err != nil || items[key].State != workload.Pending {
		t.Fatal("missing scale reservation", err)
	}
	writer := &deleteCheck{Writer: m.Writer}
	m.Writer = writer
	if err := m.Delete(ctx, tenant, d.Name, "", false); err != nil || !writer.bound {
		t.Fatal("unfenced deletion", err)
	}
}

func TestForeignRevisionAndRollingGate(t *testing.T) {
	d := fixture(t, 1)
	d.Status.UpdatedReplicas = 0
	st := &state{}
	if !st.rolling(d) {
		t.Fatal("rolling update was not detected")
	}
	rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{revisionKey: "12"}}}
	rs.Spec.Template = d.Spec.Template
	st.Sets = []*apps.ReplicaSet{rs}
	if err := restore(d, st, 12); err == nil {
		t.Fatal("foreign revision accepted")
	}
	m := newManager(t, d)
	for _, op := range []string{Restart, Scale, Update} {
		next := validTemplate()
		next.Image = "replacement"
		in := Input{Name: d.Name}
		if op == Update {
			in.Template = next
		}
		if op == Scale {
			in.Replicas = ptr.To(int32(2))
		}
		if _, err := m.Apply(t.Context(), tenant, &Change{Op: op, Input: in}); err == nil {
			t.Fatalf("rolling %s allowed", op)
		}
	}
}
