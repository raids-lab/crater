package inference

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/kthena/kthenatest"
	"github.com/raids-lab/crater/internal/util"
)

type routerTransport func(*http.Request) (*http.Response, error)

func (f routerTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestKthenaSharedCallUsesCallerAndLiveGrant(t *testing.T) {
	req := kthenatest.Request(t)
	root := kthenatest.Root(t, req)
	labels := root.GetLabels()
	labels[kthena.AccountIDLabel] = strconv.Itoa(model.DefaultAccountID)
	root.SetLabels(labels)
	root.Object["status"] = map[string]any{"availableReplicas": int64(1)}
	children := kthena.BuildNetworking(root, kthena.EngineVLLM, req.ServedModel, kthena.EnginePort)
	kube := kthenatest.Client(root, children[0], children[1])
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ready-pod", Namespace: root.GetNamespace(),
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(root, kthena.ServingGVK)},
			Labels: map[string]string{
				kthena.PodDeploymentLabel: labels[kthena.PodDeploymentLabel], kthena.ServingNameLabel: root.GetName(),
				kthena.EntryLabel: kthena.EntryValue, kthena.RoleLabel: "server", kthena.GroupLabel: "group",
				"modelserving.volcano.sh/role-id": "0",
			},
		},
		Spec: corev1.PodSpec{NodeName: "assigned"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
	policy := func(ns, name, k, v, srcNS, srcK, srcV string) *netv1.NetworkPolicy {
		return &netv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec: netv1.NetworkPolicySpec{PolicyTypes: []netv1.PolicyType{netv1.PolicyTypeIngress},
				PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{k: v}},
				Ingress: []netv1.NetworkPolicyIngressRule{{
					Ports: []netv1.NetworkPolicyPort{{Port: ptr.To(intstr.FromString("http"))}},
					From: []netv1.NetworkPolicyPeer{{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: srcNS}},
						PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{srcK: srcV}},
					}},
				}},
			},
		}
	}
	clientset := kubefake.NewClientset(pod,
		policy(RouterNamespace, RouterPolicy, "app.kubernetes.io/component", RouterService, "crater", "app", "crater-backend"),
		policy(root.GetNamespace(), EnginePolicy, kthena.ManagedByLabel, kthena.ManagedByValue, RouterNamespace, "app.kubernetes.io/component", RouterService))
	svc := New(&Options{Client: kube, APIReader: kube, Namespace: root.GetNamespace(), KubeClient: clientset})
	caller := util.JWTMessage{UserID: 50, AccountID: model.DefaultAccountID}
	id := labels[kthena.PodDeploymentLabel]
	svc.gateway.client.Transport = routerTransport(func(request *http.Request) (*http.Response, error) {
		t.Helper()
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["model"] != kthena.RouterModel(root) || request.Header.Get("Authorization") != "" {
			t.Fatalf("invalid Router request model=%v", payload["model"])
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("fixture"))}, nil
	})
	var meteredUser uint
	svc.gateway.finish = func(usage *RequestUsage) { meteredUser = usage.UserID }
	call := func(token util.JWTMessage) (int, error) {
		recorder := httptest.NewRecorder()
		payload, _ := json.Marshal(map[string]any{"model": kthena.DisplayName(root)})
		err := svc.Chat(t.Context(), id, token, strings.NewReader(string(payload)), "", recorder)
		return recorder.Code, err
	}
	assertNotFound := func(err error) {
		t.Helper()
		if b, ok := bizerr.FromError(err); !ok || b.Code != bizerr.NotFound.K8sResourceNotFound {
			t.Fatalf("expected concealed deployment, got %v", err)
		}
	}
	_, err := call(caller)
	assertNotFound(err)
	if err := svc.SetShared(t.Context(), root, true); err != nil {
		t.Fatal(err)
	}
	shared, err := svc.ListShared(t.Context(), caller)
	if err != nil || len(shared) != 1 || shared[0].Endpoint == "" {
		t.Fatalf("shared list = %+v, err = %v", shared, err)
	}
	_, err = svc.Lookup(t.Context(), id, &caller)
	assertNotFound(err)
	outsider := caller
	outsider.AccountID++
	_, err = call(outsider)
	assertNotFound(err)
	if code, err := call(caller); err != nil || code != http.StatusOK || meteredUser != caller.UserID {
		t.Fatalf("shared call code=%d user=%d err=%v", code, meteredUser, err)
	}
	if err := svc.SetShared(t.Context(), root, false); err != nil {
		t.Fatal(err)
	}
	_, err = call(caller)
	assertNotFound(err)
}

func TestKthenaRuntimeDeadlineSurvivesPodReplacementAndRepeatedStop(t *testing.T) {
	req := kthenatest.Request(t)
	req.MaxRuntimeMinutes = 30
	root := kthenatest.Root(t, req)
	kube := kthenatest.Client(root)
	svc := New(&Options{Client: kube, APIReader: kube, Namespace: root.GetNamespace()})
	reconciler := NewReconciler(svc)
	start := time.Now().UTC().Truncate(time.Second)
	pod := &corev1.Pod{Status: corev1.PodStatus{StartTime: &metav1.Time{Time: start}}}
	read := func() *unstructured.Unstructured {
		t.Helper()
		found, err := kthena.GetDeployment(t.Context(), kube, client.ObjectKeyFromObject(root))
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	check := func(pod *corev1.Pod, now time.Time, wantStop bool) {
		t.Helper()
		stopped, err := reconciler.reconcileRuntime(t.Context(), read(), []*corev1.Pod{pod}, now)
		if err != nil || stopped != wantStop {
			t.Fatalf("expiry action = %t, err=%v; want %t", stopped, err, wantStop)
		}
	}
	check(pod, start.Add(-time.Minute), false)
	if read().GetAnnotations()[kthena.RuntimeStartedAnnotation] != "" {
		t.Fatal("unassigned Pod armed expiry")
	}
	pod.Spec.NodeName = "gpu-node"
	check(pod, start.Add(time.Minute), false)
	replacement := pod.DeepCopy()
	replacement.Status.StartTime = &metav1.Time{Time: start.Add(5 * time.Minute)}
	check(replacement, start.Add(30*time.Minute), true)
	if err := svc.Stop(t.Context(), root, "42", StopByAdmin); err != nil {
		t.Fatal(err)
	}
	stopped := read()
	replicas, _, _ := unstructured.NestedInt64(stopped.Object, "spec", "replicas")
	ann := stopped.GetAnnotations()
	if replicas != 0 || ann[kthena.StopReasonAnnotation] != string(StopExpired) ||
		ann[kthena.StopActorAnnotation] != "system" || ann[kthena.RuntimeStartedAnnotation] != start.Format(time.RFC3339Nano) {
		t.Fatalf("stop record = %+v, replicas=%d", ann, replicas)
	}
}

func TestKthenaUncappedDeploymentRecordsAllocationTime(t *testing.T) {
	root := kthenatest.Root(t, kthenatest.Request(t))
	started := metav1.NewTime(time.Now().UTC().Truncate(time.Second).Add(-time.Minute))
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: root.GetNamespace(), Name: "assigned-pod",
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(root, kthena.ServingGVK)},
			Labels: map[string]string{
				kthena.ServingNameLabel:   root.GetName(),
				kthena.PodDeploymentLabel: root.GetLabels()[kthena.PodDeploymentLabel],
			},
		},
		Spec: corev1.PodSpec{NodeName: "gpu-node"},
		Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionTrue, LastTransitionTime: started,
		}}},
	}
	kube := kthenatest.Client(root)
	svc := New(&Options{Client: kube, APIReader: kube, Namespace: root.GetNamespace(), KubeClient: kubefake.NewClientset(pod)})
	if err := NewReconciler(svc).reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	deployment, err := kthena.GetDeployment(t.Context(), kube, client.ObjectKeyFromObject(root))
	if err != nil {
		t.Fatal(err)
	}
	ann := deployment.GetAnnotations()
	if ann[kthena.RuntimeStartedAnnotation] != started.Format(time.RFC3339Nano) || ann[kthena.RuntimeDeadlineAnnotation] != "" {
		t.Fatalf("start = %q, deadline = %q", ann[kthena.RuntimeStartedAnnotation], ann[kthena.RuntimeDeadlineAnnotation])
	}
}
