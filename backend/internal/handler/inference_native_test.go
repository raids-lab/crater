package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

const testServingUsername = "user"
const testServingNamespace = "jobs"

func nativeTestRequest(t *testing.T) *CreateKthenaReq {
	t.Helper()
	req := &CreateKthenaReq{
		Name:         "native-qwen",
		ModelSource:  inferenceModelSourcePlatform,
		ModelURI:     "pvc:///models/users/user/qwen",
		ServedModel:  "Qwen2.5-0.5B-Instruct",
		ModelPVC:     "models",
		ModelSubPath: "users/user/qwen",
		BackendType:  "vLLM",
		Layout:       "combined",
		Replicas:     1,
		Port:         9000,
		Roles: []kthena.RoleSpec{
			{
				Name:             "server",
				Instances:        1,
				Execution:        "single",
				NodesPerInstance: 1,
				TensorParallel:   1,
				PipelineParallel: 1,
				EngineOptions:    map[string]string{},
				Entry: kthena.PodProfile{
					Image:    kthenaInferenceTestImage,
					CPU:      "2",
					Memory:   "4Gi",
					GPU:      "1",
					GPUModel: "nvidia.com/gpu",
				},
			},
		},
	}
	return req
}

func nativeTestClient(objects ...client.Object) client.WithWatch {
	scheme := runtime.NewScheme()
	for _, gvk := range []schema.GroupVersionKind{kthena.ServingGVK, kthena.ServerGVK, kthena.RouteGVK} {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		scheme.AddKnownTypeWithName(gvk.GroupVersion().WithKind(gvk.Kind+"List"), &unstructured.UnstructuredList{})
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}

func nativeTestServing(t *testing.T, req *CreateKthenaReq) *unstructured.Unstructured {
	t.Helper()
	obj, err := buildModelServing(req, util.JWTMessage{UserID: 1, AccountID: 2, Username: testServingUsername}, "jobs")
	if err != nil {
		t.Fatal(err)
	}
	obj.SetUID(types.UID("native-uid"))
	return obj
}

//nolint:gocyclo // Check the cross-resource contract together, including pod/route/probe consistency.
func TestKthenaNativeResourceContract(t *testing.T) {
	req := nativeTestRequest(t)
	req.Roles[0].Entry.Selectors = []corev1.NodeSelectorRequirement{{Key: "gpu", Operator: corev1.NodeSelectorOpExists}}
	req.Roles[0].Entry.Tolerations = []corev1.Toleration{{Key: "gpu", Operator: corev1.TolerationOpExists}}
	serving := nativeTestServing(t, req).DeepCopy()
	backend, err := kthena.ReadDeployment(serving)
	if err != nil {
		t.Fatal(err)
	}
	if backend.Replicas != int64(1) {
		t.Fatalf("backend = %v", backend)
	}
	roles, _, _ := unstructured.NestedSlice(serving.Object, "spec", "template", "roles")
	role := roles[0].(map[string]any)
	spec, _, _ := unstructured.NestedMap(role, "entryTemplate", "spec")
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var pod corev1.PodSpec
	if err := json.Unmarshal(raw, &pod); err != nil {
		t.Fatal(err)
	}
	if len(pod.SchedulingGates) != 0 {
		t.Fatal("disabled billing must not block scheduling")
	}
	engine := pod.Containers[0]
	if role["replicas"] != int64(1) || role["workerReplicas"] != int64(0) {
		t.Fatalf("role replicas = %v", role)
	}
	if engine.ReadinessProbe.HTTPGet.Port.IntVal != 9000 || engine.StartupProbe.HTTPGet.Port.IntVal != 9000 {
		t.Fatal("engine probes do not follow configured port")
	}
	if pod.Affinity == nil || len(pod.Tolerations) != 1 || len(pod.InitContainers) != 0 {
		t.Fatalf("pod = %+v", pod)
	}
	children := buildKthenaNetworking(serving, req)
	for _, child := range children {
		child = child.DeepCopy()
		if !isRelatedKthenaObject(child, serving) {
			t.Fatalf("%s missing exact ownership", child.GetKind())
		}
	}
	modelName, _, _ := unstructured.NestedString(children[1].Object, "spec", "modelName")
	other := nativeTestServing(t, req)
	if modelName == req.Name || modelName == kthenaRouterModel(other) {
		t.Fatalf("route uses a shared model name %q", modelName)
	}

	port, _, _ := unstructured.NestedInt64(children[0].Object, "spec", "workloadPort", "port")
	if port != 9000 {
		t.Fatalf("ModelServer port = %d", port)
	}
	selectors, _, _ := unstructured.NestedStringMap(children[0].Object, "spec", "workloadSelector", "matchLabels")
	labels, _, _ := unstructured.NestedStringMap(role, "entryTemplate", "metadata", "labels")
	if selectors[kthena.PodDeploymentLabel] == "" || selectors[kthena.PodDeploymentLabel] != labels[kthena.PodDeploymentLabel] {
		t.Fatal("pod selection mismatch")
	}
	// An optional export supports checking these exact objects against the pinned upstream CRDs.
	if dir := os.Getenv("CRATER_KTHENA_MANIFEST_DIR"); dir != "" {
		for _, obj := range append([]*unstructured.Unstructured{serving}, children...) {
			data, err := json.MarshalIndent(obj.Object, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			// #nosec G703 -- Opt-in test export, fixed resource kinds and a local test-runner directory.
			if err := os.WriteFile(filepath.Join(dir, obj.GetKind()+".json"), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestKthenaNativePVCModelUsesMountedSource(t *testing.T) {
	req := nativeTestRequest(t)
	req.ModelSource = inferenceModelSourcePlatform
	req.ModelPVC = "models"
	req.ModelSubPath = "users/alice/qwen"
	req.CacheURI = "pvc://models"
	req.ModelURI = "pvc:///models/users/alice/qwen"
	serving := nativeTestServing(t, req)
	roles, _, _ := unstructured.NestedSlice(serving.Object, "spec", "template", "roles")
	spec, _, _ := unstructured.NestedMap(roles[0].(map[string]any), "entryTemplate", "spec")
	init, _, _ := unstructured.NestedSlice(spec, "initContainers")
	if len(init) != 0 {
		t.Fatal("existing PVC model was downloaded again")
	}
	containers, _, _ := unstructured.NestedSlice(spec, "containers")
	command, _, _ := unstructured.NestedSlice(containers[0].(map[string]any), "command")
	mounts, _, _ := unstructured.NestedSlice(containers[0].(map[string]any), "volumeMounts")
	modelMount := mounts[0].(map[string]any)
	if modelMount["subPath"] != req.ModelSubPath || modelMount["readOnly"] != true {
		t.Fatalf("model mount must isolate its read-only directory: %v", modelMount)
	}
	if len(command) < 5 || command[4] != servingModelMountPath {
		t.Fatalf("command = %v", command)
	}
	req.ModelSubPath = "../other/qwen"
	if _, err := buildModelServing(req, util.JWTMessage{}, "jobs"); err == nil {
		t.Fatal("unmounted PVC path accepted")
	}
}

func TestKthenaNativeCreationConflictRollsBackOnlyNewRoot(t *testing.T) {
	for _, gvk := range []schema.GroupVersionKind{kthena.ServerGVK, kthena.RouteGVK} {
		t.Run(gvk.Kind, func(t *testing.T) {
			req := nativeTestRequest(t)
			foreign := &unstructured.Unstructured{}
			foreign.SetGroupVersionKind(gvk)
			foreign.SetName(req.Name)
			foreign.SetNamespace("jobs")
			foreign.SetUID(types.UID("foreign-uid"))
			c := nativeTestClient(foreign)
			mgr := &KthenaMgr{client: c, namespace: "jobs"}
			if _, err := mgr.createNativeKthenaServiceLocked(t.Context(), req, util.JWTMessage{}); !apierrors.IsAlreadyExists(err) {
				t.Fatalf("create error = %v", err)
			}
			root := &unstructured.Unstructured{}
			root.SetGroupVersionKind(kthena.ServingGVK)
			if err := c.Get(t.Context(), client.ObjectKeyFromObject(foreign), root); !apierrors.IsNotFound(err) {
				t.Fatalf("new root not rolled back: %v", err)
			}
			preserved := &unstructured.Unstructured{}
			preserved.SetGroupVersionKind(gvk)
			if err := c.Get(t.Context(),
				client.ObjectKeyFromObject(foreign),
				preserved); err != nil ||
				preserved.GetUID() != foreign.GetUID() {
				t.Fatal("foreign resource changed")
			}
		})
	}
}

func TestKthenaDoesNotOverwriteExistingDeployment(t *testing.T) {
	req := nativeTestRequest(t)
	old := nativeTestServing(t, req)
	c := nativeTestClient(old)
	mgr := &KthenaMgr{client: c, namespace: "jobs"}
	if _,
		err := mgr.createNativeKthenaServiceLocked(t.Context(),
		req,
		util.JWTMessage{UserID: 1,
			AccountID: 2}); !apierrors.IsAlreadyExists(err) {
		t.Fatalf("deployment conflict = %v", err)
	}
	loaded, err := kthena.GetDeployment(t.Context(), c, client.ObjectKeyFromObject(old))
	if err != nil || !reflect.DeepEqual(loaded.Object["spec"], old.Object["spec"]) {
		t.Fatal("existing deployment changed")
	}
}

func TestKthenaNativeOwnerUIDMustMatch(t *testing.T) {
	req := nativeTestRequest(t)
	serving := nativeTestServing(t, req)
	route := buildKthenaNetworking(serving, req)[1]
	route.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: serving.GetAPIVersion(),
		Kind: serving.GetKind(),
		Name: serving.GetName(),
		UID:  types.UID("old-uid")}})
	if isRelatedKthenaObject(route, serving) {
		t.Fatal("stale owner matched")
	}
}

func TestKthenaNativeDeletionUsesRootIdentity(t *testing.T) {
	req := nativeTestRequest(t)
	serving := nativeTestServing(t, req)
	c := nativeTestClient(serving)
	mgr := &KthenaMgr{client: c, namespace: "jobs"}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/", http.NoBody)
	ctx.Params = gin.Params{{Key: "name", Value: req.Name}}
	util.SetJWTContext(ctx, util.JWTMessage{UserID: 1, AccountID: 2})
	mgr.deleteKthenaService(ctx, false)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete returned %d: %s", recorder.Code, recorder.Body.String())
	}
	if _, err := kthena.GetDeployment(t.Context(), c, client.ObjectKeyFromObject(serving)); !apierrors.IsNotFound(err) {
		t.Fatalf("root still exists: %v", err)
	}
}

func TestKthenaNativeMissingRouteCannotReportReady(t *testing.T) {
	req := nativeTestRequest(t)
	serving := nativeTestServing(t, req)
	serving.Object["status"] = map[string]any{"availableReplicas": req.Replicas}
	mgr := &KthenaMgr{client: nativeTestClient(serving)}
	response, err := mgr.inferenceServiceToResp(t.Context(), serving)
	if err != nil {
		t.Fatal(err)
	}
	if response.Phase != kthenaPhaseProgressing {
		t.Fatalf("phase without routing = %s", response.Phase)
	}
}

func TestKthenaDefaultedRoutingIsNotUpdated(t *testing.T) {
	req := nativeTestRequest(t)
	serving := nativeTestServing(t, req)
	children := buildKthenaNetworking(serving, req)
	if err := unstructured.SetNestedField(children[0].Object, "http", "spec", "workloadPort", "protocol"); err != nil {
		t.Fatal(err)
	}
	rules, _, _ := unstructured.NestedSlice(children[1].Object, "spec", "rules")
	target := rules[0].(map[string]any)["targetModels"].([]any)[0].(map[string]any)
	target["weight"] = int64(100)
	if err := unstructured.SetNestedSlice(children[1].Object, rules, "spec", "rules"); err != nil {
		t.Fatal(err)
	}
	c := nativeTestClient(serving, children[0], children[1])
	mgr := &KthenaMgr{client: c}
	before := make([]string, len(children))
	for i, obj := range children {
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(obj), obj); err != nil {
			t.Fatal(err)
		}
		before[i] = obj.GetResourceVersion()
	}
	if err := mgr.reconcileKthenaNetworking(t.Context(), serving); err != nil {
		t.Fatal(err)
	}
	for i, obj := range children {
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(obj), obj); err != nil {
			t.Fatal(err)
		}
		if obj.GetResourceVersion() != before[i] {
			t.Fatalf("healthy %s was updated", obj.GetKind())
		}
	}
}
