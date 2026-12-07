package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/vcqueue"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/kthena/kthenatest"
	"github.com/raids-lab/crater/internal/service/inference"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	kubetest "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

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
	req := kthenatest.Request(t)
	root := kthenatest.Root(t, req)
	kube := kthenatest.Client(root)
	manager := testInferenceHandler(&inference.Options{Client: kube, Namespace: root.GetNamespace()})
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
		{http.MethodPost, "/inference-services", http.StatusConflict, "new model deployments are paused"},
		{http.MethodGet, "/inference-services", http.StatusOK, req.Name},
		{http.MethodGet, "/inference-services/" + root.GetLabels()[kthena.PodDeploymentLabel], http.StatusOK, req.Name},
		{http.MethodPost, "/inference-services/" + root.GetLabels()[kthena.PodDeploymentLabel] + "/openai/v1/chat/completions", http.StatusConflict, "deployment is not accepting inference requests"},
		{http.MethodDelete, "/inference-services/" + root.GetLabels()[kthena.PodDeploymentLabel], http.StatusOK, "deletion requested"},
		{http.MethodGet, "/status", http.StatusOK, "hasDeployments\":false"},
	} {
		record := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), tc.method, "/v1/kthena"+tc.path, http.NoBody)
		if tc.method == http.MethodPost && tc.path == "/inference-services" {
			request = httptest.NewRequestWithContext(t.Context(), tc.method, "/v1/kthena"+tc.path, strings.NewReader(
				`{"name":"paused","platformModelId":1,"cpu":1,"memoryGiB":1,"gpuCount":1,"gpuModel":"nvidia.com/gpu"}`))
			request.Header.Set("Content-Type", "application/json")
		}
		router.ServeHTTP(record, request)
		if record.Code != tc.status || !strings.Contains(record.Body.String(), tc.fragment) {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, record.Code, record.Body.String())
		}
	}
}

func TestKthenaStopDeployment(t *testing.T) {
	for _, state := range []string{"active", "queued"} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			root := kthenatest.Root(t, kthenatest.Request(t))
			if state == "queued" {
				annotations := root.GetAnnotations()
				annotations[kthena.QueuedReplicasAnnotation] = "1"
				root.SetAnnotations(annotations)
				if err := unstructured.SetNestedField(root.Object, int64(0), "spec", "replicas"); err != nil {
					t.Fatal(err)
				}
			}
			kube := kthenatest.Client(root)
			manager := testInferenceHandler(&inference.Options{Client: kube, Namespace: root.GetNamespace()})
			key := client.ObjectKeyFromObject(root)
			before, err := kthena.GetDeployment(ctx, kube, key)
			if err != nil {
				t.Fatal(err)
			}
			accountID := uint(3)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				util.SetJWTContext(c, util.JWTMessage{UserID: 1, AccountID: accountID})
			})
			manager.RegisterProtected(router.Group("/v1/kthena"))
			path := "/v1/kthena/inference-services/" + root.GetLabels()[kthena.PodDeploymentLabel]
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

			stopped, err := kthena.GetDeployment(ctx, kube, key)
			if err != nil {
				t.Fatal(err)
			}
			replicas, _, _ := unstructured.NestedInt64(stopped.Object, "spec", "replicas")
			if stopped.GetUID() != root.GetUID() || replicas != 0 || stopped.GetAnnotations()[kthena.QueuedReplicasAnnotation] != "" ||
				stopped.GetAnnotations()[kthena.PausedReplicasAnnotation] != "1" || kthena.Phase(stopped) != "Suspended" {
				t.Fatalf("stop did not retain the deployment and clear its replicas: %+v", stopped.Object)
			}
			if state == "queued" {
				// An admission write that read the queued deployment before stop must lose the race.
				if err := unstructured.SetNestedField(before.Object, int64(1), "spec", "replicas"); err != nil {
					t.Fatal(err)
				}
				if err := kube.Update(ctx, before); !apierrors.IsConflict(err) {
					t.Fatalf("stale admission update: got %v, want resource version conflict", err)
				}
			}
			request(http.MethodDelete, "", http.StatusOK)
			request(http.MethodGet, "", http.StatusNotFound)
		})
	}
}

func TestKthenaSingleNodeCreationReturnsStableAcknowledgement(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := gorm.Open(sqlite.Open("file:kthena-create-ack?mode=memory&cache=shared"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	must(err)
	must(db.AutoMigrate(&model.Resource{}, &model.Dataset{}, &model.User{}, &model.SystemConfig{}))
	must(db.Exec("CREATE TABLE jobs (id integer primary key, user_id integer, account_id integer, status text, deleted_at datetime)").Error)
	must(db.Create(&model.User{Name: "owner", Space: "/owner", Role: model.RoleUser, Status: model.StatusActive, ModelDeploymentEnabled: true}).Error)
	configService := service.NewConfigService(query.Use(db))
	must(configService.SetKthenaInferencePolicy(t.Context(), ptr.To(true), nil))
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
	accountQueue := vcqueue.GetAccountLogicQueueName(2)
	k8s := interceptor.NewClient(kthenatest.Client(
		&scheduling.Queue{ObjectMeta: metav1.ObjectMeta{Name: accountQueue}},
		&scheduling.Queue{ObjectMeta: metav1.ObjectMeta{Name: vcqueue.GetUserQueueName(2, 1)}, Spec: scheduling.QueueSpec{Parent: accountQueue}},
	), interceptor.Funcs{
		Create: func(ctx context.Context, writer client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if obj.GetObjectKind().GroupVersionKind() == kthena.ServingGVK {
				rootCreates++
				obj.SetUID("deployed-uid")
			}
			return writer.Create(ctx, obj, opts...)
		},
	})
	kube := kubefake.NewClientset(servingPrerequisites("jobs")...)
	kube.PrependReactor("list", "pods", func(_ kubetest.Action) (bool, runtime.Object, error) {
		return true, nil, bizerr.Internal.K8sServiceError.New("status observation unavailable")
	})
	manager := testInferenceHandler(&inference.Options{DB: query.Use(db), ConfigService: configService, Client: k8s, KubeClient: kube, Namespace: "jobs",
		WithAdmission: func(_ context.Context, userID, accountID uint, submit func() error) error {
			if userID != 1 || accountID != 2 {
				t.Fatalf("unexpected admission owner %d/%d", userID, accountID)
			}
			return submit()
		},
	})
	body := fmt.Sprintf(
		`{"name":"部署 Alpha","platformModelId":%d,"cpu":4,"memoryGiB":16,"gpuCount":2,"gpuModel":"nvidia.com/gpu"}`,
		modelEntry.ID,
	)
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
		if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"name":"部署 Alpha"`) {
			t.Fatalf("create returned %d %s", record.Code, record.Body.String())
		}
	}
	if rootCreates != 1 {
		t.Fatalf("create was submitted %d times", rootCreates)
	}
}

func testInferenceHandler(options *inference.Options) *KthenaMgr {
	return &KthenaMgr{deployments: inference.New(options)}
}
