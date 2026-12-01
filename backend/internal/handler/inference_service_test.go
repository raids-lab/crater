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
		inferenceServiceAnnotationUsername: "  " + testServingUsername + "  ",
	})

	owner, userInfo := kthenaServiceOwner(obj)
	if owner != testServingUsername {
		t.Fatalf("owner = %q, want %q", owner, testServingUsername)
	}
	if userInfo.Username != testServingUsername {
		t.Fatalf("userInfo.username = %q, want %q", userInfo.Username, testServingUsername)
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
		t.Fatalf("response owner = %q, want "+testServingUsername+"", resp.Owner)
	}
	if resp.UserInfo.Username != testServingUsername {
		t.Fatalf("response userInfo.username = %q, want "+testServingUsername+"", resp.UserInfo.Username)
	}
}

func TestServingObservationPreservesPausedAndQueuedStateWithoutRouting(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		phase, want string
		pods        []KthenaRuntimePod
		warnRouting bool
	}{
		{phase: kthenaPhaseSuspended, want: kthenaPhaseSuspended},
		{phase: kthenaPhaseSuspended, want: kthenaPhaseStopping, pods: []KthenaRuntimePod{{Stage: runtimePodTerminating}}},
		{phase: "Prequeue", want: "Prequeue", warnRouting: true},
		{phase: kthenaPhaseReady, want: kthenaPhaseProgressing, warnRouting: true},
	} {
		t.Run(test.want, func(t *testing.T) {
			response := &KthenaServiceResp{Phase: test.phase, RuntimePods: test.pods}
			applyServingObservation(response)
			if response.Phase != test.want || (len(response.Diagnostics) > 0) != test.warnRouting {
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

func TestKthenaStopDeployment(t *testing.T) {
	for _, state := range []string{"active", "queued"} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			root := nativeTestServing(t, nativeTestRequest(t))
			if state == "queued" {
				annotations := root.GetAnnotations()
				annotations[kthena.QueuedReplicasAnnotation] = "1"
				root.SetAnnotations(annotations)
				if err := unstructured.SetNestedField(root.Object, int64(0), "spec", "replicas"); err != nil {
					t.Fatal(err)
				}
			}
			manager := &KthenaMgr{client: nativeTestClient(root), namespace: root.GetNamespace()}
			key := client.ObjectKeyFromObject(root)
			before, err := kthena.GetDeployment(ctx, manager.client, key)
			if err != nil {
				t.Fatal(err)
			}
			accountID := uint(3)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: accountID})
			})
			manager.RegisterProtected(router.Group("/v1/kthena"))
			path := "/v1/kthena/inference-services/" + root.GetName()
			request := func(method, suffix string, status int) {
				t.Helper()
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequestWithContext(ctx, method, path+suffix, http.NoBody))
				if response.Code != status {
					t.Fatalf("%s %s: got HTTP %d, want %d: %s", method, path+suffix, response.Code, status, response.Body)
				}
			}
			request(http.MethodPost, "/stop", http.StatusNotFound)
			accountID = 2
			request(http.MethodPost, "/stop", http.StatusOK)
			request(http.MethodPost, "/stop", http.StatusOK)
			request(http.MethodPost, "/openai/v1/chat/completions", http.StatusConflict)

			stopped, err := kthena.GetDeployment(ctx, manager.client, key)
			if err != nil {
				t.Fatal(err)
			}
			replicas, _, _ := unstructured.NestedInt64(stopped.Object, "spec", "replicas")
			if stopped.GetUID() != root.GetUID() || replicas != 0 || queuedServingReplicaCount(stopped) != 0 ||
				desiredServingReplicas(stopped) != 1 || kthena.Phase(stopped) != kthenaPhaseSuspended {
				t.Fatalf("stop did not retain the deployment and clear its replicas: %+v", stopped.Object)
			}
			if state == "queued" {
				// An admission write that read the queued deployment before stop must lose the race.
				if err := unstructured.SetNestedField(before.Object, int64(1), "spec", "replicas"); err != nil {
					t.Fatal(err)
				}
				if err := manager.client.Update(ctx, before); !apierrors.IsConflict(err) {
					t.Fatalf("stale admission update: got %v, want resource version conflict", err)
				}
			}
			request(http.MethodDelete, "", http.StatusOK)
			request(http.MethodGet, "", http.StatusNotFound)
		})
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
	modelEntry := &model.Dataset{Name: "Qwen demo", Type: model.DataTypeModel, URL: "users/alice/demo", UserID: 99}
	gpuType := model.ResourceTypeGPU
	for _, item := range []any{modelEntry, &model.Resource{
		ResourceName: "nvidia.com/gpu", Type: &gpuType, Amount: 8, AmountSingleMax: 2,
	}} {
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&model.UserDataset{}, &model.AccountDataset{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.AccountDataset{DatasetID: modelEntry.ID, AccountID: model.DefaultAccountID}).Error; err != nil {
		t.Fatal(err)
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
	manager := &KthenaMgr{db: query.Use(db), client: k8s, kubeClient: kube, namespace: testServingNamespace,
		withAdmission: func(_ context.Context, userID, accountID uint, submit func() error) error {
			if userID != 1 || accountID != 2 {
				t.Fatalf("unexpected admission owner %d/%d", userID, accountID)
			}
			return submit()
		},
	}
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
