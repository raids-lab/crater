package tool

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func TestAuthorizeBeforeUpgradeAndAfterAlias(t *testing.T) {
	ns := config.GetConfig().Namespaces.Job
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "service", UID: "d", Labels: map[string]string{
		workload.ManagedBy: workload.Managed, workload.User: "12", workload.Account: "5"}}}
	rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "rs", UID: "r",
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))}}}
	pod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "authorized", UID: "p",
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet"))}}}
	other := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "actual", UID: "untrusted", Labels: map[string]string{"job-name": pod.Name}}}
	k := fake.NewClientBuilder().WithObjects(d, rs, pod, other).Build()
	api := &APIServerMgr{reader: k}
	ws := &WebsocketMgr{reader: k}
	for _, tc := range []struct {
		fn   gin.HandlerFunc
		id   uint
		code int
		body string
	}{
		{api.GetPodContainerLog, 12, http.StatusForbidden, ""}, {api.StreamPodContainerLog, 12, http.StatusForbidden, ""},
		{ws.GetPodContainerTerminal, 10, http.StatusForbidden, ""}, {ws.GetPodContainerTerminal, 12, http.StatusBadRequest, ""},
		{api.CreatePodIngress, 12, http.StatusConflict, `{"name":"web","port":80}`},
		{api.DeletePodIngress, 12, http.StatusConflict, `{"name":"web","port":80}`},
		{api.CreatePodNodeport, 12, http.StatusConflict, `{"name":"web","containerPort":80}`},
		{api.DeletePodNodeport, 12, http.StatusConflict, `{"name":"web","containerPort":80}`},
		{api.UpdatePodResources, 12, http.StatusConflict, `{"resources":{"cpu":"1"}}`},
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/", strings.NewReader(tc.body))
		c.Params = gin.Params{{Key: "namespace", Value: ns}, {Key: "name", Value: pod.Name}, {Key: "container", Value: "absent"}}
		util.SetJWTContext(c, util.JWTMessage{UserID: tc.id, AccountID: 5, Username: "authorized"})
		tc.fn(c)
		if rec.Code != tc.code || rec.Header().Get("Upgrade") != "" {
			t.Fatalf("HTTP %d, wanted %d: %s", rec.Code, tc.code, rec.Body.String())
		}
	}
}
