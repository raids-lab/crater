package deployment

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	svc "github.com/raids-lab/crater/internal/service/deployment"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

type allocationWriter struct{ client.Writer }

func (w allocationWriter) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	if service, ok := obj.(*v1.Service); ok && service.Spec.Type == v1.ServiceTypeNodePort {
		p := &service.Spec.Ports[0]
		if p.NodePort == 31001 {
			return apierrors.NewInvalid(schema.GroupKind{Kind: "Service"}, obj.GetName(), field.ErrorList{
				field.Invalid(field.NewPath("spec", "ports").Index(0).Child("nodePort"), p.NodePort, "provided port is already allocated")})
		}
		if p.NodePort == 0 {
			p.NodePort = 32001
		}
	}
	return w.Writer.Create(ctx, obj, opts...)
}

type networkPUT func(rv, ports string, status int) resputil.Response[svc.View]

func TestNetworkHTTPContract(t *testing.T) {
	cfg := config.GetConfig()
	old, oldPolicy := cfg.Host, cfg.CustomDeployment
	cfg.Host = "example.test"
	t.Cleanup(func() { cfg.Host, cfg.CustomDeployment = old, oldPolicy })
	node := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "ready"}, Status: v1.NodeStatus{
		Conditions: []v1.NodeCondition{{Type: v1.NodeReady, Status: v1.ConditionTrue}},
		Addresses:  []v1.NodeAddress{{Type: v1.NodeInternalIP, Address: "10.0.0.1"}}}}
	foreign := &net.Ingress{ObjectMeta: metav1.ObjectMeta{Name: "private", Namespace: "private-ns"},
		Spec: net.IngressSpec{Rules: []net.IngressRule{{Host: "taken.example.test"}}}}
	k := fake.NewClientBuilder().WithObjects(node, foreign).Build()
	m := &svc.Manager{Store: workload.Store{Reader: k, Writer: allocationWriter{k}, Namespace: "jobs"},
		Member: func(context.Context, uint, uint) error { return nil }}
	h := &Handler{manager: m}
	r := gin.New()
	r.Use(func(c *gin.Context) { util.SetJWTContext(c, util.JWTMessage{AccountID: 3, UserID: 1}) })
	const base = "/api/v1/deployments"
	h.RegisterProtected(r.Group(base))
	call := func(method, body string, status int) resputil.Response[svc.View] {
		t.Helper()
		path := base + "/demo"
		if method == http.MethodPost {
			path = base
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		var reply resputil.Response[svc.View]
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
			t.Fatalf("got %d %s for %s", w.Code, w.Body.String(), body)
		}
		return reply
	}
	const create = `{"name":"demo","replicas":0,"template":{"image":"test","resources":{"cpu":"1","memory":"4Gi"},"shmSize":"4096Mi"}}`
	call(http.MethodPost, strings.TrimSuffix(create, "}")+`,"networkBindings":{"adopting":true}}`, 400)
	first := call(http.MethodPost, create, 200).Data
	if first.Template.ShmSize != "4Gi" {
		t.Fatal("missing shared memory")
	}
	for _, body := range []string{`{}`, `{"resourceVersion":"123"}`, `{"network":{"ports":[]}}`,
		`{"resourceVersion":"1","network":{}}`, `{"resourceVersion":"1","network":{"ports":null}}`,
		`{"resourceVersion":"1","network":{"ports":[],"bindings":{}}}`,
		`{"resourceVersion":"1","network":{"ports":[]},"crater.raids.io/network-bindings":{}}`} {
		call(http.MethodPut, body, 400)
	}
	put := func(rv, ports string, status int) resputil.Response[svc.View] {
		t.Helper()
		return call(http.MethodPut, fmt.Sprintf(`{"resourceVersion":%q,"network":{"ports":%s}}`, rv, ports), status)
	}
	rv := checkNetworkConflicts(t, k, put, first.ResourceVersion)
	ok := put(rv, `[{"name":"ssh","port":22,"exposure":"NodePort"},{"name":"http","port":80,"exposure":"Ingress"}]`, 200).Data
	checkEffectiveNetwork(t, &ok)
	cleared := put(ok.ResourceVersion, "[]", 200).Data
	if cleared.Network.Ports == nil || len(cleared.Network.Ports)+len(cleared.Endpoints) != 0 {
		t.Fatal("explicit removal failed", cleared)
	}
	cfg.CustomDeployment.NodePortMin, cfg.CustomDeployment.NodePortMax = 20000, 21000
	custom := put(cleared.ResourceVersion, `[{"name":"ssh","port":22,"exposure":"NodePort","nodePort":20500}]`, 200).Data
	cfg.CustomDeployment = oldPolicy
	checkNetworkListAfterPolicyChange(t, r, base)
	if fixed := put(custom.ResourceVersion, "[]", 200).Data; fixed.ReconcileHealth != svc.Ready {
		t.Fatal("could not repair the old allocation", fixed)
	}
}

func checkNetworkListAfterPolicyChange(t *testing.T, r http.Handler, base string) {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, base, http.NoBody))
	var list resputil.Response[[]svc.View]
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Data) != 1 ||
		list.Data[0].ReconcileHealth != svc.Degraded || list.Data[0].Network.Ports[0].NodePort != 20500 {
		t.Fatal("policy change broke list or hid the original port", w.Code, w.Body.String())
	}
}

func checkEffectiveNetwork(t *testing.T, ok *svc.View) {
	t.Helper()
	if ok.ReconcileHealth != svc.Ready || len(ok.Endpoints) != 2 || ok.Network.Ports[0].NodePort != 0 ||
		ok.Endpoints[0].NodePort != 32001 || ok.Endpoints[0].Host != "10.0.0.1" || ok.Network.Ports[1].Host != "" ||
		!strings.HasPrefix(ok.Endpoints[1].Host, "cs-") || ok.Endpoints[1].Name != "http" || ok.Endpoints[1].Port != 80 ||
		ok.Endpoints[1].Exposure != "Ingress" || ok.Endpoints[1].Service == "" {
		t.Fatal("desired and effective network fields were not separated", *ok)
	}
}

func checkNetworkConflicts(t *testing.T, k client.Reader, put networkPUT, rv string) string {
	t.Helper()
	if r := put("stale", "[]", 409); r.Code != bizerr.Conflict.ResourceStatusError {
		t.Fatal("wrong version error", r)
	}
	taken := put(rv, `[{"name":"http","port":80,"exposure":"Ingress","host":"taken"}]`, 409)
	if taken.Code != bizerr.Conflict.IngressHostConflict || strings.Contains(taken.Message, "private") {
		t.Fatal("wrong host error", taken)
	}
	failed := put(rv, `[{"name":"ssh","port":22,"exposure":"NodePort","nodePort":31001}]`, 409)
	if failed.Code != bizerr.Conflict.NodePortConflict || failed.Data.ReconcileHealth != svc.Degraded ||
		failed.Data.Reason == "" || failed.Data.ResourceVersion == rv || failed.Data.Network.Ports[0].NodePort != 31001 {
		t.Fatal("missing persisted state on allocation race", failed)
	}
	var live apps.Deployment
	if err := k.Get(t.Context(), client.ObjectKey{Namespace: "jobs", Name: "demo"}, &live); err != nil ||
		live.ResourceVersion != failed.Data.ResourceVersion {
		t.Fatal("wrong version after partial failure", err)
	}
	return live.ResourceVersion
}
