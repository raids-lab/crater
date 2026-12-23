package deployment

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestIncompleteNetworkBindings(t *testing.T) {
	for _, field := range []string{"serviceName", "serviceUID", "ingressName", "ingressUID"} {
		t.Run(field, func(t *testing.T) {
			d := fixture(t, 1)
			d.Annotations[networkKey] = webIngressJSON
			d.Annotations[bindingsKey] = `{"ports":{"web":{"` + field + `":"only"}}}`
			m := newManager(t, d)
			w := &childWrites{Writer: m.Writer}
			m.Writer = w
			var problem childProblem
			if _, err := desired(d); !errors.As(err, &problem) || !strings.Contains(problem.Error(), field) {
				t.Fatal("missing binding diagnostic", err)
			}
			if _, err := SyncChildren(t.Context(), m.Store, d, true); !errors.As(err, &problem) {
				t.Fatal("incomplete binding accepted", err)
			}
			view, err := m.View(t.Context(), d, true)
			if err != nil || view.ReconcileHealth != Degraded || !strings.Contains(view.Reason, field) {
				t.Fatal("missing degraded status", view, err)
			}
			if w.creates+w.updates+w.deletes != 0 {
				t.Fatal("unsafe writes", w)
			}
		})
	}
}

type replaceBeforeDelete struct {
	client.Writer
	t     *testing.T
	calls int
}

// Model a name being reused after the read but before the API server
// evaluates DELETE preconditions. The fake client does not enforce UID.
func (w *replaceBeforeDelete) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	w.calls++
	pre := (&client.DeleteOptions{}).ApplyOptions(opts).Preconditions
	if pre == nil || pre.UID == nil || *pre.UID != "original-route" || pre.ResourceVersion == nil {
		w.t.Fatal("missing retirement preconditions", pre)
	}
	if err := w.Writer.Delete(ctx, obj); err != nil {
		return err
	}
	dup := obj.DeepCopyObject().(client.Object)
	dup.SetUID(replacementUID)
	dup.SetResourceVersion("")
	if err := w.Create(ctx, dup); err != nil {
		return err
	}
	return apierrors.NewConflict(schema.GroupResource{Resource: "ingresses"}, obj.GetName(), plainErr("UID changed"))
}

func TestRetirementSurvivesNameReuse(t *testing.T) {
	testDomain(t)
	ctx := t.Context()
	d := fixture(t, 1)
	d.Annotations[networkKey] = webIngressJSON
	d.Annotations[bindingsKey] = `{"ports":{"web":{"serviceName":"legacy","serviceUID":"original-service","ingressName":"legacy","ingressUID":"original-route"}}}`
	svc, route := boundNetworkChildren(t, d)
	old := d.DeepCopy()
	if err := setOptions(d, &Input{Network: &Network{Ports: []Port{}}}); err != nil {
		t.Fatal(err)
	}
	b, err := bindings(d)
	if err != nil || len(b.Retired) != 2 || b.Retired[0] != (retiredChild{serviceKind, "legacy", "original-service"}) ||
		b.Retired[1] != (retiredChild{ingressMode, "legacy", "original-route"}) {
		t.Fatal("identity pins not saved with parent", b, err)
	}
	// The Service is replaced before the first GET, the Ingress during DELETE.
	svc.UID = replacementUID
	m := newManager(t, d, svc, route)
	if err := checkRetired(ctx, m.Reader, old, d, children{}); err != nil {
		t.Fatal("unbinding a replaced child should be safe", err)
	}
	w := &replaceBeforeDelete{Writer: m.Writer, t: t}
	m.Writer = w
	live := checkReplacementProtection(t, m, d, b, w)
	detachReplacements(t, m, svc, route)
	if _, err := SyncChildren(ctx, m.Store, live, true); err != nil {
		t.Fatal(err)
	}
	if stored, err := bindings(live); err != nil || len(stored.Retired) != 0 || w.calls != 1 {
		t.Fatal("retirement did not converge after replacements detached", stored, w.calls, err)
	}
}

func detachReplacements(t *testing.T, m *Manager, objects ...client.Object) {
	t.Helper()
	ctx := t.Context()
	for _, obj := range objects {
		if err := m.Reader.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil || obj.GetUID() != replacementUID {
			t.Fatal("same-name replacement was deleted", obj, err)
		}
		obj.SetOwnerReferences(nil)
		if err := m.Writer.Update(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
}

func checkReplacementProtection(t *testing.T, m *Manager, d *apps.Deployment, b networkBindings, w *replaceBeforeDelete) *apps.Deployment {
	t.Helper()
	ctx := t.Context()
	for range 3 {
		live, err := m.Get(ctx, tenant, d.Name, false)
		if err != nil {
			t.Fatal(err)
		}
		var problem childProblem
		if _, err := SyncChildren(ctx, m.Store, live, true); !errors.As(err, &problem) || !strings.Contains(problem.Error(), "identity") {
			t.Fatal("replacement with copied ownership must be reported", err)
		}
		if v, err := m.View(ctx, live, false); err != nil || v.ReconcileHealth != Degraded {
			t.Fatal("replacement silently reported as ready", v, err)
		}
	}
	live := &apps.Deployment{}
	if err := m.Reader.Get(ctx, client.ObjectKeyFromObject(d), live); err != nil {
		t.Fatal(err)
	}
	if stored, err := bindings(live); err != nil || !slices.Equal(stored.Retired, b.Retired) || w.calls != 1 {
		t.Fatal("replacement lost original UID protection", stored, w.calls, err)
	}
	return live
}

func boundNetworkChildren(t *testing.T, d *apps.Deployment) (svc *v1.Service, route *net.Ingress) {
	t.Helper()
	plan, err := desired(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range plan.objects {
		switch o := obj.(type) {
		case *v1.Service:
			svc = o
		case *net.Ingress:
			route = o
		}
	}
	return svc, route
}

func TestRetirementWaitsForFinalizers(t *testing.T) {
	ctx := t.Context()
	d := fixture(t, 1)
	d.Annotations[networkKey] = `{"ports":[{"name":"web","port":80,"exposure":"ClusterIP"}]}`
	d.Annotations[bindingsKey] = `{"ports":{},"retired":[{"kind":"Ingress","name":"gone","uid":"old"}]}`
	plan, err := desired(d)
	if err != nil {
		t.Fatal(err)
	}
	svc := plan.objects[plan.endpoints[0].Service].(*v1.Service)
	svc.UID = "generated"
	svc.Finalizers = []string{"example.test/hold"}
	m := newManager(t, d, svc)
	_, err = updateNetwork(t, m, &Network{Ports: []Port{}})
	var saved *SavedError
	if !errors.As(err, &saved) {
		t.Fatal("pending deletion should be retried", err)
	}
	live, err := m.Get(ctx, tenant, d.Name, false)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := bindings(live); err != nil || len(b.Retired) != 1 || b.Retired[0].UID != "generated" {
		t.Fatal("lost generated sibling pin", b, err)
	}
	if err := m.Reader.Get(ctx, client.ObjectKeyFromObject(svc), svc); err != nil || svc.DeletionTimestamp == nil {
		t.Fatal("deletion was not requested", err)
	}
	svc.Finalizers = nil
	if err := m.Writer.Update(ctx, svc); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncChildren(ctx, m.Store, live, true); err != nil {
		t.Fatal(err)
	}
	if b, err := bindings(live); err != nil || len(b.Retired) != 0 {
		t.Fatal("pin remained after confirmed deletion", b, err)
	}
}
