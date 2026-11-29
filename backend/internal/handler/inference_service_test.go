package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	kubetest "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	controllerfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

const (
	kthenaInferenceTestServiceName = "qwen-demo"
	kthenaInferenceTestImage       = "example.com/vllm:latest"
)

func TestKthenaServiceOwnerUsesCreatorAnnotation(t *testing.T) {
	t.Parallel()

	obj := &unstructured.Unstructured{}
	obj.SetAnnotations(map[string]string{
		inferenceServiceAnnotationUsername: "  alice  ",
	})

	owner, userInfo := kthenaServiceOwner(obj)
	if owner != "alice" {
		t.Fatalf("owner = %q, want alice", owner)
	}
	if userInfo.Username != "alice" {
		t.Fatalf("userInfo.username = %q, want alice", userInfo.Username)
	}
	if userInfo.Nickname != "" {
		t.Fatalf("userInfo.nickname = %q, want empty", userInfo.Nickname)
	}
}

func TestKthenaServiceToRespIncludesOwnerUserInfo(t *testing.T) {
	t.Parallel()

	req := nativeTestRequest(t)
	obj, err := buildModelServing(
		req,
		util.JWTMessage{Username: testServingUsername},
		"crater-workspace",
	)
	if err != nil {
		t.Fatal(err)
	}
	mgr := &KthenaMgr{client: controllerfake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build()}

	resp, err := mgr.inferenceServiceToResp(context.Background(), obj)
	if err != nil {
		t.Fatalf("inferenceServiceToResp() error = %v", err)
	}
	if resp.Owner != testServingUsername {
		t.Fatalf("response owner = %q, want alice", resp.Owner)
	}
	if resp.UserInfo.Username != testServingUsername {
		t.Fatalf("response userInfo.username = %q, want alice", resp.UserInfo.Username)
	}
}

func TestServingObservationPreservesPausedAndQueuedStateWithoutRouting(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ phase, want string }{
		{"Suspended", "Suspended"},
		{"Prequeue", "Prequeue"},
		{kthenaPhaseReady, kthenaPhaseProgressing},
	} {
		t.Run(test.phase, func(t *testing.T) {
			response := &KthenaServiceResp{Phase: test.phase}
			applyServingObservation(response)
			if response.Phase != test.want || len(response.Diagnostics) != 1 ||
				response.Diagnostics[0].Reason != "RoutingResourcesMissing" {
				t.Fatalf("phase = %q, diagnostics = %v", response.Phase, response.Diagnostics)
			}
		})
	}
}

func TestKthenaCreationPreservesBusinessErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want int
	}{
		{"quota", bizerr.BadRequest.ParameterError.New("request exceeds quota"), http.StatusBadRequest},
		{"banned user", bizerr.Forbidden.PermissionDenied.New("submission is disabled"), http.StatusForbidden},
		{"workload limit", bizerr.Conflict.ResourceStatusError.New("submission limit reached"), http.StatusConflict},
		{"name collision", apierrors.NewAlreadyExists(kthena.ServingGVK.GroupVersion().WithResource("modelservings").GroupResource(), "model"), http.StatusConflict},
		{"API unavailable", apierrors.NewServiceUnavailable("unavailable"), http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			resputil.HandleError(ctx, kthenaCreationError("model", test.err))
			if recorder.Code != test.want {
				t.Fatalf("HTTP status=%d, want %d; response=%s", recorder.Code, test.want, recorder.Body.String())
			}
		})
	}
}

func TestKthenaDisabledOnlyRestrictsCreation(t *testing.T) {
	req := nativeTestRequest(t)
	root := nativeTestServing(t, req)
	manager := &KthenaMgr{client: nativeTestClient(root), namespace: root.GetNamespace()}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: 2})
	})
	manager.RegisterProtected(router.Group("/v1/kthena"))
	for _, tc := range []struct {
		method, path string
		status       int
		fragment     string
	}{
		{http.MethodGet, "/status", http.StatusOK, "hasDeployments\":true"},
		{http.MethodPost, "/inference-services", http.StatusConflict, "feature is disabled"},
		{http.MethodGet, "/inference-services", http.StatusOK, req.Name},
		{http.MethodGet, "/inference-services/" + req.Name, http.StatusOK, req.Name},
		{http.MethodPost, "/inference-services/" + req.Name + "/openai/v1/chat/completions", http.StatusConflict, "route is not ready"},
		{http.MethodDelete, "/inference-services/" + req.Name, http.StatusOK, "deletion requested"},
		{http.MethodGet, "/status", http.StatusOK, "hasDeployments\":false"},
	} {
		record := httptest.NewRecorder()
		router.ServeHTTP(record, httptest.NewRequestWithContext(t.Context(), tc.method, "/v1/kthena"+tc.path, http.NoBody))
		if record.Code != tc.status || !strings.Contains(record.Body.String(), tc.fragment) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, record.Code, record.Body.String())
		}
	}
}

func TestKthenaSingleNodeCreationReturnsStableAcknowledgement(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:kthena-create-ack?mode=memory&cache=shared"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Resource{}, &model.Dataset{}); err != nil {
		t.Fatal(err)
	}
	modelEntry := &model.Dataset{Name: "Qwen demo", Type: model.DataTypeModel, URL: "users/alice/demo", UserID: 1}
	gpuType := model.ResourceTypeGPU
	for _, item := range []any{modelEntry, &model.Resource{
		ResourceName: "nvidia.com/gpu", Type: &gpuType, Amount: 8, AmountSingleMax: 2,
	}} {
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	rootCreates := 0
	k8s := interceptor.NewClient(nativeTestClient(), interceptor.Funcs{
		Create: func(ctx context.Context, writer client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if obj.GetObjectKind().GroupVersionKind() == kthena.ServingGVK {
				rootCreates++
				obj.SetUID("deployed-uid")
			}
			return writer.Create(ctx, obj, opts...)
		},
	})
	kube := kubefake.NewClientset(servingRouterFixture())
	kube.PrependReactor("list", "pods", func(_ kubetest.Action) (bool, runtime.Object, error) {
		return true, nil, bizerr.Internal.K8sServiceError.New("status observation unavailable")
	})
	manager := &KthenaMgr{db: query.Use(db), client: k8s, kubeClient: kube, namespace: testServingNamespace}
	body := fmt.Sprintf(`{"name":"ack-demo","platformModelId":%d,"cpu":4,"memoryGiB":16,"gpuCount":2,"gpuModel":"nvidia.com/gpu"}`, modelEntry.ID)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: 2})
	})
	router.POST("/deployments", manager.UserCreateKthenaService)

	for range 2 {
		record := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/deployments", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(record, request)
		if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"data":{"name":"ack-demo"}`) {
			t.Fatalf("create returned %d %s", record.Code, record.Body.String())
		}
	}
	if rootCreates != 1 {
		t.Fatalf("create was submitted %d times", rootCreates)
	}
}
