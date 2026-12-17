package deployment

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/hostclaim"
)

func claimsFor(t *testing.T, m *Manager) map[string]hostclaim.Claim {
	t.Helper()
	var cm v1.ConfigMap
	err := m.Reader.Get(t.Context(), client.ObjectKey{Namespace: testNS, Name: hostclaim.Name}, &cm)
	if err != nil || cm.Labels[workload.ManagedBy] != workload.Managed {
		t.Fatal("invalid host ledger", err)
	}
	result := map[string]hostclaim.Claim{}
	for host, raw := range cm.Data {
		var claim hostclaim.Claim
		if err := json.Unmarshal([]byte(raw), &claim); err != nil {
			t.Fatal(err)
		}
		result[host] = claim
	}
	return result
}

func TestHostClusterScanAndRuleIdentity(t *testing.T) {
	testDomain(t)
	for _, host := range []string{"private.example.test", "*.example.test"} {
		d := fixture(t, 1)
		other := &net.Ingress{ObjectMeta: metav1.ObjectMeta{Name: "secret-name", Namespace: "private-ns", UID: "foreign"},
			Spec: net.IngressSpec{Rules: []net.IngressRule{{Host: "other.example.test"}, {Host: host}}}}
		m := newManager(t, d, other)
		for _, op := range []string{Create, Update, "network"} {
			change := &Change{Op: op, Input: Input{Name: "second", Template: validTemplate(), Network: ingressNetwork("PRIVATE")}}
			if op != Create {
				live, err := m.Get(t.Context(), tenant, d.Name, false)
				if err != nil {
					t.Fatal(err)
				}
				change.Name, change.ResourceVersion = d.Name, live.ResourceVersion
			}
			if op == "network" {
				change.Op, change.Template = Update, nil
			}
			_, err := m.Apply(t.Context(), tenant, change)
			assertCode(t, err, bizerr.Conflict.IngressHostConflict)
			if strings.Contains(err.Error(), other.Name) || strings.Contains(err.Error(), other.Namespace) {
				t.Fatal("tenant data leaked", err)
			}
		}
	}
	d := fixture(t, 1)
	m := newManager(t, d)
	for range 2 {
		if _, err := updateNetwork(t, m, ingressNetwork("own")); err != nil {
			t.Fatal("own automatic object rejected", err)
		}
	}
	renamed := ingressNetwork("own")
	renamed.Ports[0].Name = otherID
	_, err := updateNetwork(t, m, renamed)
	assertCode(t, err, bizerr.Conflict.IngressHostConflict)
}

// A barrier forces both tenants to see the same empty ConfigMap on attempt one.
type concurrentReader struct {
	client.Reader
	arrived chan struct{}
	proceed chan struct{}
}

func (r *concurrentReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	err := r.Reader.Get(ctx, key, obj, opts...)
	if key.Name == hostclaim.Name && apierrors.IsNotFound(err) {
		r.arrived <- struct{}{}
		<-r.proceed
	}
	return err
}

func TestHostConcurrentCAS(t *testing.T) {
	testDomain(t)
	m := newManager(t)
	r := &concurrentReader{Reader: m.Reader, arrived: make(chan struct{}, 2), proceed: make(chan struct{})}
	m.Reader = r
	results := make(chan error, 2)
	names := [...]string{"one", "two"}
	for i := uint(0); i < uint(len(names)); i++ {
		go func() {
			token := util.JWTMessage{UserID: i + 20, AccountID: i + 10}
			_, err := m.Apply(t.Context(), token, &Change{Op: Create, Input: Input{Name: names[i], Template: validTemplate(),
				Replicas: ptr.To(int32(0)), Network: ingressNetwork("race")}})
			results <- err
		}()
	}
	for range 2 {
		select {
		case <-r.arrived:
		case <-time.After(3 * time.Second):
			close(r.proceed)
			t.Fatal("did not reach CAS")
		}
	}
	close(r.proceed)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil {
		t.Fatal("no winner", a, b)
	}
	assertCode(t, b, bizerr.Conflict.IngressHostConflict)
	claims := claimsFor(t, m)
	c := claims["race.example.test"]
	if len(claims) != 1 || c.RequestID != "" || c.PortName != "web" {
		t.Fatal("invalid winning claim", claims)
	}
}

type plainErr string

func (e plainErr) Error() string { return string(e) }

type faultWriter struct {
	client.Writer
	mode string
}

func (w *faultWriter) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	switch obj.(type) {
	case *apps.Deployment:
		switch w.mode {
		case "reject":
			return apierrors.NewConflict(schema.GroupResource{Resource: "deployments"}, obj.GetName(), plainErr("version"))
		case "lost":
			if err := w.Writer.Update(ctx, obj, opts...); err != nil {
				return err
			}
			return context.DeadlineExceeded
		case "timeout":
			return context.DeadlineExceeded
		}
	case *net.Ingress:
		if w.mode == "ingress" {
			return plainErr("injected failure")
		}
	}
	return w.Writer.Update(ctx, obj, opts...)
}

func TestHostCompensationAndRecovery(t *testing.T) {
	testDomain(t)
	d := fixture(t, 1)
	m := newManager(t, d)
	w := &faultWriter{Writer: m.Writer, mode: "reject"}
	m.Writer = w
	ctx := t.Context()
	checkHostWriteFailures(t, m, w)
	w.mode = "ingress"
	got, err := updateNetwork(t, m, ingressNetwork("second"))
	var saved *SavedError
	if !errors.As(err, &saved) || len(claimsFor(t, m)) != 2 {
		t.Fatal("old host freed while still routed", err)
	}
	w.mode = ""
	if _, err := SyncChildren(ctx, m.Store, got, true); err != nil {
		t.Fatal(err)
	}
	if err := SweepHostClaims(ctx, m.Store, d.Name, time.Now()); err != nil {
		t.Fatal(err)
	}
	if claims := claimsFor(t, m); len(claims) != 1 || claims["second.example.test"].OwnerUID != string(d.UID) {
		t.Fatal("old claim not released", claims)
	}
	checkOrphanClaimCleanup(t, m, d.Name)
}

func checkOrphanClaimCleanup(t *testing.T, m *Manager, name string) {
	t.Helper()
	ctx := t.Context()
	if err := m.Delete(ctx, tenant, name, "", false); err != nil {
		t.Fatal(err)
	}
	if err := SweepHostClaims(ctx, m.Store, name, time.Now()); err != nil || len(claimsFor(t, m)) != 1 {
		t.Fatal("deleted parent freed a live ingress", err)
	}
	var routes net.IngressList
	if err := m.Reader.List(ctx, &routes); err != nil || len(routes.Items) != 1 {
		t.Fatal(err)
	}
	if err := m.Writer.Delete(ctx, &routes.Items[0]); err != nil {
		t.Fatal(err)
	}
	if err := SweepHostClaims(ctx, m.Store, "", time.Now()); err != nil || len(claimsFor(t, m)) != 0 {
		t.Fatal("orphan not collected", err)
	}
}

func checkHostWriteFailures(t *testing.T, m *Manager, w *faultWriter) {
	t.Helper()
	ctx := t.Context()
	if _, err := updateNetwork(t, m, ingressNetwork("first")); !apierrors.IsConflict(err) || len(claimsFor(t, m)) != 0 {
		t.Fatal("definite failure kept a reservation", err)
	}
	w.mode = "timeout"
	if _, err := updateNetwork(t, m, ingressNetwork("first")); err == nil || len(claimsFor(t, m)) != 1 {
		t.Fatal("lost pending protection", err)
	}
	if err := SweepHostClaims(ctx, m.Store, "", time.Now().Add(time.Hour)); err != nil || len(claimsFor(t, m)) != 0 {
		t.Fatal("pending claim did not expire", err)
	}
	w.mode = "lost"
	got, err := updateNetwork(t, m, ingressNetwork("first"))
	if err != nil || claimsFor(t, m)["first.example.test"].OwnerUID != string(got.UID) {
		t.Fatal("did not confirm saved update", err)
	}
}
