package inference

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/raids-lab/crater/internal/kthena/kthenatest"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

const testServingUsername = "user"
const testServingNamespace = "jobs"

//nolint:gocyclo // Check the cross-resource contract together, including pod/route/probe consistency.
func TestKthenaNativeResourceContract(t *testing.T) {
	req := kthenatest.Request(t)
	req.Selectors = []corev1.NodeSelectorRequirement{{Key: "gpu", Operator: corev1.NodeSelectorOpExists}}
	req.Tolerations = []corev1.Toleration{{Key: "gpu", Operator: corev1.TolerationOpExists}}
	serving := kthenatest.Root(t, req).DeepCopy()
	backend, err := kthena.ReadDeployment(serving)
	if err != nil {
		t.Fatal(err)
	}
	if backend.Replicas != int64(1) {
		t.Fatalf("backend = %v", backend)
	}
	roles, _, _ := unstructured.NestedSlice(serving.Object, "spec", "template", "roles")
	role := roles[0].(map[string]any)
	if _, found, _ := unstructured.NestedFieldNoCopy(role, "entryTemplate", "metadata", "creationTimestamp"); found {
		t.Fatal("Kthena entryTemplate metadata rejects creationTimestamp")
	}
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
	if engine.ReadinessProbe.HTTPGet.Port.IntVal != kthena.EnginePort || engine.StartupProbe.HTTPGet.Port.IntVal != kthena.EnginePort {
		t.Fatal("engine probes do not use the phase-one serving port")
	}
	if pod.Affinity == nil || len(pod.Tolerations) != 1 || len(pod.InitContainers) != 0 {
		t.Fatalf("pod = %+v", pod)
	}
	children := kthena.BuildNetworking(serving, kthena.EngineVLLM, req.ServedModel, kthena.EnginePort)
	for _, child := range children {
		child = child.DeepCopy()
		if !kthena.OwnedBy(child, serving) {
			t.Fatalf("%s missing exact ownership", child.GetKind())
		}
	}
	modelName, _, _ := unstructured.NestedString(children[1].Object, "spec", "modelName")
	other := kthenatest.Root(t, req)
	if modelName == req.Name || modelName == kthena.RouterModel(other) {
		t.Fatalf("route uses a shared model name %q", modelName)
	}

	port, _, _ := unstructured.NestedInt64(children[0].Object, "spec", "workloadPort", "port")
	if port != kthena.EnginePort {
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
	req := kthenatest.Request(t)
	req.ModelPVC = "models"
	req.ModelSubPath = "users/alice/qwen"
	serving := kthenatest.Root(t, req)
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
	if len(command) < 5 || command[4] != kthena.ModelMountPath {
		t.Fatalf("command = %v", command)
	}
	req.ModelSubPath = "../other/qwen"
	if _, err := kthena.BuildModelServing(req, &kthena.Placement{}, "jobs"); err == nil {
		t.Fatal("unmounted PVC path accepted")
	}
}

func TestKthenaNativeCreationConflictRollsBackOnlyNewRoot(t *testing.T) {
	for _, gvk := range []schema.GroupVersionKind{kthena.ServerGVK, kthena.RouteGVK} {
		t.Run(gvk.Kind, func(t *testing.T) {
			req := kthenatest.Request(t)
			foreign := &unstructured.Unstructured{}
			foreign.SetGroupVersionKind(gvk)
			foreign.SetName(kthena.NativeName(req.Name, 0, 0))
			foreign.SetNamespace("jobs")
			foreign.SetUID(types.UID("foreign-uid"))
			c := kthenatest.Client(foreign)
			mgr := &Service{client: c, namespace: "jobs"}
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

func TestKthenaCreateAndReconcileReuseConcurrentlyCreatedChildren(t *testing.T) {
	bindingField := map[schema.GroupVersionKind]string{kthena.ServerGVK: "model", kthena.RouteGVK: "modelName"}
	for _, action := range []string{"create", "reconcile"} {
		t.Run(action, func(t *testing.T) {
			req := kthenatest.Request(t)
			c := kthenatest.Client()
			root := kthenatest.Root(t, req)
			if action == "reconcile" {
				if err := c.Create(t.Context(), root); err != nil {
					t.Fatal(err)
				}
			}
			raced := 0
			mgr := &Service{namespace: root.GetNamespace(), apiReader: c, client: interceptor.NewClient(c, interceptor.Funcs{
				// Existing installations allow update but not patch for Kthena resources.
				Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
					return apierrors.NewForbidden(schema.GroupResource{Resource: "networking"}, root.GetName(), nil)
				},
				Create: func(ctx context.Context, raw client.WithWatch, object client.Object, opts ...client.CreateOption) error {
					child := object.(*unstructured.Unstructured)
					if child.GroupVersionKind() == kthena.ServingGVK {
						child.SetUID(root.GetUID())
						return raw.Create(ctx, child, opts...)
					}
					// A second writer creates this child after the first Get miss.
					other := child.DeepCopy()
					if err := unstructured.SetNestedField(other.Object, "competing-write", "spec", bindingField[child.GroupVersionKind()]); err != nil {
						return err
					}
					if err := raw.Create(ctx, other); err != nil {
						return err
					}
					raced++
					return raw.Create(ctx, child, opts...)
				},
			})}
			var err error
			if action == "create" {
				root, err = mgr.createNativeKthenaServiceLocked(t.Context(), req, util.JWTMessage{UserID: 1, AccountID: 2})
			} else {
				err = mgr.reconcileKthenaNetworking(t.Context(), root)
			}
			if err != nil || raced != 2 {
				t.Fatalf("action %s: raced on %d children, error %v", action, raced, err)
			}
			if err := c.Get(t.Context(), client.ObjectKeyFromObject(root), root); err != nil {
				t.Fatalf("deployment disappeared: %v", err)
			}
			for _, expected := range kthena.BuildNetworking(root, kthena.EngineVLLM, req.ServedModel, kthena.EnginePort) {
				current := expected.DeepCopy()
				if err := c.Get(t.Context(), client.ObjectKeyFromObject(expected), current); err != nil {
					t.Fatal(err)
				}
				if !kthena.OwnedBy(current, root) {
					t.Fatalf("wrong owner for %s", current.GetKind())
				}
				key := bindingField[expected.GroupVersionKind()]
				want, _, _ := unstructured.NestedString(expected.Object, "spec", key)
				got, _, _ := unstructured.NestedString(current.Object, "spec", key)
				if got != want {
					t.Fatalf("%s model binding = %q, want %q", current.GetKind(), got, want)
				}
			}
		})
	}
}

func TestKthenaStopRetriesConcurrentUpdate(t *testing.T) {
	root := kthenatest.Root(t, kthenatest.Request(t))
	kube := kthenatest.Client(root)
	key := client.ObjectKeyFromObject(root)
	attempts := 0
	svc := &Service{apiReader: kube, client: interceptor.NewClient(kube, interceptor.Funcs{
		Update: func(ctx context.Context, raw client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			attempts++
			if attempts == 1 {
				other, err := kthena.GetDeployment(ctx, raw, key)
				if err != nil {
					return err
				}
				annotations := other.GetAnnotations()
				annotations["controller"] = "concurrent"
				other.SetAnnotations(annotations)
				if err := raw.Update(ctx, other); err != nil {
					return err
				}
			}
			return raw.Update(ctx, obj, opts...)
		},
	})}
	if err := svc.Stop(t.Context(), root, testServingUsername, StopByOwner); err != nil {
		t.Fatal(err)
	}
	current, err := kthena.GetDeployment(t.Context(), kube, key)
	if err != nil {
		t.Fatal(err)
	}
	replicas, found, err := unstructured.NestedInt64(current.Object, "spec", "replicas")
	if err != nil || !found || replicas != 0 || current.GetAnnotations()["controller"] != "concurrent" || attempts != 2 {
		t.Fatalf("stop lost concurrent change: attempts=%d, replicas=%d, annotations=%v", attempts, replicas, current.GetAnnotations())
	}
}

func TestKthenaSubmissionRetryAfterStop(t *testing.T) {
	req := kthenatest.Request(t)
	root := kthenatest.Root(t, req)
	hash, err := kthenaRequestHash(req)
	if err != nil {
		t.Fatal(err)
	}
	annotations := root.GetAnnotations()
	annotations[kthenaRequestHashAnnotation] = hash
	root.SetAnnotations(annotations)
	mgr := &Service{client: kthenatest.Client(root), namespace: root.GetNamespace()}
	token := util.JWTMessage{UserID: 1, AccountID: 2}
	existing, err := mgr.createNativeKthenaServiceLocked(t.Context(), req, token)
	if err != nil || existing.GetUID() != root.GetUID() {
		t.Fatalf("retry did not reuse the active deployment: %v", err)
	}
	if err := mgr.Stop(t.Context(), root, "1", StopByOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.createNativeKthenaServiceLocked(t.Context(), req, token); !apierrors.IsAlreadyExists(err) {
		t.Fatalf("expected a name conflict after stop, got %v", err)
	}
}

func TestKthenaDoesNotOverwriteExistingDeployment(t *testing.T) {
	req := kthenatest.Request(t)
	old := kthenatest.Root(t, req)
	c := kthenatest.Client(old)
	mgr := &Service{client: c, namespace: "jobs"}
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

func TestKthenaDisplayNamePreservesLegacyCollisionChecks(t *testing.T) {
	req := kthenatest.Request(t)
	legacy := kthenatest.Root(t, req)
	legacy.SetName(req.Name)
	annotations := legacy.GetAnnotations()
	delete(annotations, kthena.DisplayNameAnnotation)
	legacy.SetAnnotations(annotations)
	c := interceptor.NewClient(kthenatest.Client(legacy), interceptor.Funcs{
		Get: func(ctx context.Context, raw client.WithWatch, key client.ObjectKey, obj client.Object,
			opts ...client.GetOption,
		) error {
			if reasons := rest.IsValidPathSegmentName(key.Name); len(reasons) != 0 {
				return apierrors.NewBadRequest(reasons[0])
			}
			return raw.Get(ctx, key, obj, opts...)
		},
	})
	mgr := &Service{client: c, namespace: testServingNamespace}
	owner := util.JWTMessage{UserID: 1, AccountID: 2}
	if _, err := mgr.createNativeKthenaServiceLocked(t.Context(), req, owner); !apierrors.IsAlreadyExists(err) {
		t.Fatalf("expected a legacy name conflict, got %v", err)
	}
	req.Name = "组/模型 50%"
	created, err := mgr.createNativeKthenaServiceLocked(t.Context(), req, owner)
	if err != nil {
		t.Fatal(err)
	}
	wantName := kthena.NativeName(req.Name, owner.UserID, owner.AccountID)
	if kthena.DisplayName(created) != req.Name || created.GetName() != wantName {
		t.Fatalf("deployment name = %q, display name = %q", created.GetName(), kthena.DisplayName(created))
	}
}

func TestKthenaNativeOwnerUIDMustMatch(t *testing.T) {
	req := kthenatest.Request(t)
	serving := kthenatest.Root(t, req)
	route := kthena.BuildNetworking(serving, kthena.EngineVLLM, req.ServedModel, kthena.EnginePort)[1]
	route.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: serving.GetAPIVersion(),
		Kind: serving.GetKind(),
		Name: serving.GetName(),
		UID:  types.UID("old-uid")}})
	if kthena.OwnedBy(route, serving) {
		t.Fatal("stale owner matched")
	}
}

func TestKthenaNativeMissingRouteCannotReportReady(t *testing.T) {
	req := kthenatest.Request(t)
	serving := kthenatest.Root(t, req)
	serving.Object["status"] = map[string]any{"availableReplicas": int64(1)}
	mgr := &Service{client: kthenatest.Client(serving)}
	response, err := mgr.Detail(t.Context(), serving)
	if err != nil {
		t.Fatal(err)
	}
	if response.Phase != kthenaPhasePending || len(response.Diagnostics) == 0 {
		t.Fatalf("phase without routing = %s", response.Phase)
	}
}

func TestKthenaDefaultedRoutingIsNotUpdated(t *testing.T) {
	req := kthenatest.Request(t)
	serving := kthenatest.Root(t, req)
	// An existing deployment may have a template port different from the creation default.
	const storedPort int64 = 9000
	roles, _, _ := unstructured.NestedSlice(serving.Object, "spec", "template", "roles")
	role := roles[0].(map[string]any)
	containers, _, _ := unstructured.NestedSlice(role, "entryTemplate", "spec", "containers")
	ports := containers[0].(map[string]any)["ports"].([]any)
	ports[0].(map[string]any)["containerPort"] = storedPort
	if err := unstructured.SetNestedSlice(role, containers, "entryTemplate", "spec", "containers"); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedSlice(serving.Object, roles, "spec", "template", "roles"); err != nil {
		t.Fatal(err)
	}
	children := kthena.BuildNetworking(serving, kthena.EngineVLLM, req.ServedModel, storedPort)
	if err := unstructured.SetNestedField(children[0].Object, "http", "spec", "workloadPort", "protocol"); err != nil {
		t.Fatal(err)
	}
	rules, _, _ := unstructured.NestedSlice(children[1].Object, "spec", "rules")
	target := rules[0].(map[string]any)["targetModels"].([]any)[0].(map[string]any)
	target["weight"] = int64(100)
	if err := unstructured.SetNestedSlice(children[1].Object, rules, "spec", "rules"); err != nil {
		t.Fatal(err)
	}
	c := kthenatest.Client(serving, children[0], children[1])
	mgr := &Service{client: c}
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

func TestServingNameReuseKeepsDeploymentAuthorization(t *testing.T) {
	ctx := t.Context()
	spec := kthenatest.Request(t)
	owner := util.JWTMessage{UserID: 1, AccountID: 2}
	other := util.JWTMessage{UserID: 1, AccountID: 3}
	first := kthenatest.Root(t, spec)
	second, err := kthena.BuildModelServing(spec, placement(other), "jobs")
	if err != nil {
		t.Fatal(err)
	}
	if first.GetName() == second.GetName() || kthena.DisplayName(first) != kthena.DisplayName(second) {
		t.Fatal("same display name collided across accounts")
	}
	c := kthenatest.Client(first, second)
	s := &Service{client: c, namespace: "jobs"}
	id := first.GetLabels()[kthena.PodDeploymentLabel]
	if _, err := s.Lookup(ctx, id, &other); err == nil {
		t.Fatal("foreign account could use a deployment id")
	}
	if err := s.Delete(ctx, first); err != nil {
		t.Fatal(err)
	}
	replacement := kthenatest.Root(t, spec)
	replacement.SetUID("replacement-uid")
	if err := c.Create(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, id, &owner); err == nil {
		t.Fatal("old deployment ID still resolves")
	}
	got, err := s.Lookup(ctx, replacement.GetLabels()[kthena.PodDeploymentLabel], &owner)
	if err != nil || got.GetUID() != replacement.GetUID() {
		t.Fatalf("replacement lookup: %v", err)
	}
}
func TestServingReconcilePreservesRoutingPolicy(t *testing.T) {
	spec := kthenatest.Request(t)
	root := kthenatest.Root(t, spec)
	children := kthena.BuildNetworking(root, kthena.EngineVLLM, spec.ServedModel, kthena.EnginePort)
	server, route := children[0], children[1]
	rules, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	rule := rules[0].(map[string]any)
	rule["targetModels"] = []any{
		map[string]any{"modelServerName": server.GetName(), "weight": int64(25)},
		map[string]any{"modelServerName": "canary", "weight": int64(75)},
	}
	rules = append(
		rules,
		map[string]any{"name": "custom", "targetModels": []any{map[string]any{"modelServerName": "canary", "weight": int64(100)}}},
	)
	if err := unstructured.SetNestedSlice(route.Object, rules, "spec", "rules"); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(route.Object, "obsolete", "spec", "modelName"); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedField(server.Object, "blue", "spec", "workloadSelector", "matchLabels", "tier"); err != nil {
		t.Fatal(err)
	}
	c := kthenatest.Client(root, server, route)
	s := &Service{client: c}
	for range 2 {
		if err := s.reconcileKthenaNetworking(t.Context(), root); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(route), route); err != nil {
		t.Fatal(err)
	}
	got, _, _ := unstructured.NestedSlice(route.Object, "spec", "rules")
	binding, _, _ := unstructured.NestedString(route.Object, "spec", "modelName")
	if !reflect.DeepEqual(got, rules) || binding != kthena.RouterModel(root) {
		t.Fatal("route policy lost or owned binding not repaired")
	}
	if err := c.Get(t.Context(), client.ObjectKeyFromObject(server), server); err != nil {
		t.Fatal(err)
	}
	tier, _, _ := unstructured.NestedString(server.Object, "spec", "workloadSelector", "matchLabels", "tier")
	if tier != "blue" {
		t.Fatal("external selector lost")
	}
}
