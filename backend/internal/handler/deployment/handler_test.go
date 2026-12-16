package deployment

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/service"
	svc "github.com/raids-lab/crater/internal/service/deployment"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
)

func TestHTTPContract(t *testing.T) {
	k := fake.NewClientBuilder().Build()
	m := &svc.Manager{Store: workload.Store{Reader: k, Writer: k, Namespace: "jobs"},
		Member: func(context.Context, uint, uint) error { return nil }, Billing: func(context.Context) (bool, error) { return false, nil },
		Quota: func(context.Context, uint, uint, string) (*service.ResolvedQueueQuota, error) {
			return &service.ResolvedQueueQuota{}, nil
		}}
	h := &Handler{manager: m}
	r := gin.New()
	id := uint(1)
	r.Use(func(c *gin.Context) { util.SetJWTContext(c, util.JWTMessage{AccountID: 3, UserID: id}) })
	h.RegisterProtected(r.Group("/v1/deployments"))
	h.RegisterAdmin(r.Group("/v1/admin/deployments"))
	if len(r.Routes()) != 14 {
		t.Fatal("unexpected route count")
	}
	send := func(method, path, body string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s %s HTTP %d: %s", method, path, w.Code, w.Body.String())
		}
	}
	const base = "/v1/deployments"
	const obj = base + "/demo"
	const admin = "/v1/admin/deployments/demo"
	send(http.MethodGet, base+"/capabilities", "", 200)
	send(http.MethodPost, base, `{"name":"demo","template":{"env":[{"name":"BAD","valueFrom":{}}]}}`, 400)
	send(http.MethodPost, base, `{"name":"demo","template":{"readinessProbe":{"type":"HTTPGet","host":"external"}}}`, 400)
	send(http.MethodPost, base, `{"name":"demo","template":{"image":"test","resources":{"cpu":"1","memory":"1Gi"}}}`, 200)
	send(http.MethodPut, obj+"/scale", `{"replicas":0,"resourceVersion":"stale"}`, 409)
	send(http.MethodPut, obj+"/pause", `{}`, 400)
	send(http.MethodPut, obj+"/pause", `{"paused":true}`, 200)
	send(http.MethodPost, obj+"/restart", "", 409)
	send(http.MethodPut, obj+"/scale", `{"replicas":0}`, 200)
	id = 2
	send(http.MethodGet, obj, "", 404)
	send(http.MethodGet, admin, "", 200)
	send(http.MethodPut, admin+"/scale", `{"replicas":2}`, 404)
	send(http.MethodDelete, admin, "", 200)
}
