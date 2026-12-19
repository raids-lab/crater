package inference

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/kthena/kthenatest"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/monitor"
)

func observedPod(root *unstructured.Unstructured) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "engine-0", UID: "pod-uid", Namespace: root.GetNamespace(), CreationTimestamp: metav1.NewTime(time.Now().Add(-time.Minute)),
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(root, kthena.ServingGVK)},
			Labels:          map[string]string{kthena.PodDeploymentLabel: root.GetLabels()[kthena.PodDeploymentLabel], kthena.ServingNameLabel: root.GetName()},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: kthena.EngineContainer}}},
	}
}

func TestDeploymentObservabilityScope(t *testing.T) {
	root := kthenatest.Root(t, kthenatest.Request(t))
	pod := observedPod(root)
	wrongOwner := pod.DeepCopy()
	wrongOwner.Name, wrongOwner.UID = "unrelated", "unrelated-uid"
	wrongOwner.OwnerReferences[0].UID = "previous-controller"
	oldPod := pod.DeepCopy()
	oldPod.UID = "previous-pod"
	event := func(name string, uid types.UID) *corev1.Event {
		return &corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: pod.Namespace, UID: types.UID(name)},
			InvolvedObject: corev1.ObjectReference{Name: pod.Name, UID: uid}}
	}
	kube := kubefake.NewClientset(pod, wrongOwner, event("pod", pod.UID), event("old-pod", oldPod.UID),
		event("root", root.GetUID()), event("unrelated", wrongOwner.UID))
	mgr := &Service{client: kthenatest.Client(root), namespace: root.GetNamespace(), kubeClient: kube}
	for _, tc := range []struct {
		name  string
		actor *util.JWTMessage
		allow bool
	}{
		{"owner", &util.JWTMessage{UserID: 1, AccountID: 2}, true},
		{"other user", &util.JWTMessage{UserID: 3, AccountID: 2}, false},
		{"other account", &util.JWTMessage{UserID: 1, AccountID: 3}, false},
		{"admin route", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deployment, err := mgr.Lookup(t.Context(), root.GetLabels()[kthena.PodDeploymentLabel], tc.actor)
			if !tc.allow {
				if err == nil {
					t.Fatal("foreign principal resolved deployment")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			events, err := mgr.Events(t.Context(), deployment)
			if err != nil || len(events) != 2 || events[0].ID != "root" || events[1].ID != "pod" {
				t.Fatalf("events = %+v, %v", events, err)
			}
			if _, err := mgr.ownedPod(t.Context(), deployment, wrongOwner.Name, wrongOwner.UID); err == nil {
				t.Fatal("matching labels permitted an unrelated controller")
			}
			if _, err := mgr.OpenPodLog(t.Context(), deployment, oldPod.Name, oldPod.UID, &corev1.PodLogOptions{Container: kthena.EngineContainer}); err == nil {
				t.Fatal("old Pod identity opened logs from a replacement")
			}
			if _, err := mgr.OpenPodLog(t.Context(), deployment, pod.Name, pod.UID, &corev1.PodLogOptions{Container: "foreign"}); err == nil {
				t.Fatal("unknown container opened logs")
			}
		})
	}
}

type deploymentMetricProbe struct {
	monitor.PrometheusInterface
	query func(string, []string, time.Time, time.Time) *monitor.ProfileData
}

func (p deploymentMetricProbe) QueryProfileDataContext(_ context.Context, ns string, pods []string, from, to time.Time) (*monitor.ProfileData, error) {
	return p.query(ns, pods, from, to), nil
}

func TestDeploymentMetricsUseCurrentPodWindow(t *testing.T) {
	root := kthenatest.Root(t, kthenatest.Request(t))
	pod := observedPod(root)
	zero := float32(0)
	mgr := &Service{kubeClient: kubefake.NewClientset(pod)}
	mgr.metrics = deploymentMetricProbe{query: func(ns string, pods []string, from, to time.Time) *monitor.ProfileData {
		if ns != pod.Namespace || len(pods) != 1 || pods[0] != pod.Name || !from.Equal(pod.CreationTimestamp.Time) || !to.After(from) {
			t.Fatalf("unexpected sample range: %s %v %s %s", ns, pods, from, to)
		}
		return &monitor.ProfileData{GPUUtilAvg: &zero}
	}}
	data, err := mgr.PodMetrics(t.Context(), root, pod.Name, pod.UID)
	if err != nil || data.GPUUtil == nil || *data.GPUUtil != 0 || data.CPUCores != nil {
		t.Fatalf("metrics = %+v, %v", data, err)
	}
}
