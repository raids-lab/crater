package inference

import (
	"testing"

	"github.com/raids-lab/crater/internal/kthena/kthenatest"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/kthena"
)

func TestServingReadinessRequiresCompleteTopology(t *testing.T) {
	roles := []kthena.Role{
		{Name: "prefill", Instances: 1, NodesPerInstance: 2},
		{Name: "decode", Instances: 1, NodesPerInstance: 1},
	}
	complete := []KthenaRuntimePod{
		{Group: "g", Role: "prefill", Instance: "0", Entry: true, Ready: true},
		{Group: "g", Role: "prefill", Instance: "0", Ready: true},
		{Group: "g", Role: "decode", Instance: "0", Entry: true, Ready: true},
	}
	for _, test := range []struct {
		name     string
		pods     []KthenaRuntimePod
		replicas int64
		want     string
	}{
		{"complete", complete, 1, kthenaPhaseReady},
		{"missing decode", complete[:2], 1, kthenaPhaseDegraded},
		{"missing entry", complete[1:], 1, kthenaPhaseDegraded},
		{"missing group", complete, 2, kthenaPhaseDegraded},
		{"missing worker", []KthenaRuntimePod{complete[0], complete[2]}, 1, kthenaPhaseDegraded},
		{"terminating old worker", append(append([]KthenaRuntimePod{}, complete...),
			KthenaRuntimePod{Group: "g", Role: "prefill", Instance: "0", Stage: runtimePodTerminating}), 1, kthenaPhaseReady},
		{"extra active group", append(append([]KthenaRuntimePod{}, complete...),
			KthenaRuntimePod{Group: "old", Role: "prefill", Instance: "0"}), 1, kthenaPhaseDegraded},
	} {
		t.Run(test.name, func(t *testing.T) {
			resp := &KthenaServiceResp{
				Phase: kthenaPhaseReady, Roles: roles, Replicas: test.replicas, RuntimePods: test.pods,
				Access: KthenaAccess{RouteName: "route", ServerName: "server"},
			}
			applyServingObservation(resp)
			if resp.Phase != test.want {
				t.Fatalf("phase=%s, want %s", resp.Phase, test.want)
			}
		})
	}
	complete[2].Ready = false
	groups, ready, _ := servingRuntimeGroups(roles, complete, true)
	if ready != 0 || groups[0].Roles[0].ReadyInstances != 1 || groups[0].Roles[1].ReadyInstances != 0 {
		t.Fatalf("unready decode was counted as available: %+v", groups)
	}
	now := metav1.Now()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &now},
		Status:     corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
	if got, podReady := kthenaRuntimePodFromPod(pod); !podReady || got.Ready || got.Stage != runtimePodTerminating {
		t.Fatalf("terminating Pod readiness: condition %t, runtime %+v", podReady, got)
	}
}

func TestKthenaListUsesLivePodsForReadyCount(t *testing.T) {
	req := kthenatest.Request(t)
	serving := kthenatest.Root(t, req)
	serving.SetGeneration(1)
	serving.Object["status"] = map[string]any{"observedGeneration": int64(1), "availableReplicas": int64(1)}

	for _, tc := range []struct {
		name      string
		podPhase  corev1.PodPhase
		wantReady int64
		wantPhase string
		routing   bool
	}{
		{name: "failed Pod with stale ready status", podPhase: corev1.PodFailed, routing: true, wantPhase: kthenaPhaseDegraded},
		{name: "ready Pod", podPhase: corev1.PodRunning, routing: true, wantReady: 1, wantPhase: kthenaPhaseReady},
		{name: "ready Pod without owned route", podPhase: corev1.PodRunning, wantReady: 1, wantPhase: kthenaPhaseProgressing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "current-pod", Namespace: serving.GetNamespace(),
					OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(serving, kthena.ServingGVK)},
					Labels: map[string]string{
						kthena.ServingNameLabel:           serving.GetName(),
						kthena.PodDeploymentLabel:         serving.GetLabels()[kthena.PodDeploymentLabel],
						kthena.GroupLabel:                 "group-0",
						kthena.RoleLabel:                  "server",
						kthena.EntryLabel:                 kthena.EntryValue,
						"modelserving.volcano.sh/role-id": "server-0",
					},
				},
				Status: corev1.PodStatus{Phase: tc.podPhase, Conditions: []corev1.PodCondition{{
					Type: corev1.PodReady, Status: corev1.ConditionTrue,
				}}},
			}
			oldPod := pod.DeepCopy()
			oldPod.Name = "old-pod"
			oldPod.Labels[kthena.PodDeploymentLabel] = "previous-deployment"
			oldPod.Labels[kthena.GroupLabel] = "old-group"
			oldPod.Status.Phase = corev1.PodRunning
			objects := []client.Object{serving}
			children := kthena.BuildNetworking(serving, kthena.EngineVLLM, req.ServedModel, kthena.EnginePort)
			if !tc.routing {
				children[1].SetOwnerReferences(nil)
			}
			objects = append(objects, children[0], children[1])
			mgr := &Service{client: kthenatest.Client(objects...), namespace: serving.GetNamespace(),
				kubeClient: kubefake.NewClientset(pod, oldPod)}
			services, err := mgr.ListForScope(t.Context(), nil, nil)
			if err != nil || len(services) != 1 {
				t.Fatalf("list returned %d services, error = %v", len(services), err)
			}
			got := services[0]
			if got.ReadyReplicas == nil || *got.ReadyReplicas != tc.wantReady || got.Phase != tc.wantPhase {
				t.Fatalf("list returned ready=%v, phase=%s, want ready=%d, phase=%s",
					got.ReadyReplicas, got.Phase, tc.wantReady, tc.wantPhase)
			}
			detail, err := mgr.Detail(t.Context(), serving)
			if err != nil || len(got.Pods) != 0 || len(detail.Pods) != 1 || detail.Phase != got.Phase || detail.Access.RouteName != got.Access.RouteName ||
				detail.ReadyReplicas == nil || *detail.ReadyReplicas != tc.wantReady {
				t.Fatalf("detail returned %+v, %v; want the same phase, ready count and route as list", detail, err)
			}
		})
	}
}

func TestServingRuntimeDistinguishesSchedulingStartingAndBlockedPods(t *testing.T) {
	pod := &corev1.Pod{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
		Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "no free GPU",
	}}}}
	if got, _ := kthenaRuntimePodFromPod(pod); got.Stage != runtimePodScheduling || got.Reason != "Unschedulable" ||
		got.Message != "no free GPU" {
		t.Fatalf("unscheduled pod = %+v", got)
	}
	pod.Spec.NodeName = "gpu-worker"
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
		Name: kthena.EngineContainer, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}
	if got, _ := kthenaRuntimePodFromPod(pod); got.Stage != "starting" {
		t.Fatalf("starting pod stage = %q", got.Stage)
	}
	pod.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}
	if got, _ := kthenaRuntimePodFromPod(pod); got.Stage != runtimePodBlocked || got.Reason != "ImagePullBackOff" {
		t.Fatalf("blocked pod = %+v", got)
	}
}

func TestKthenaInvalidDeploymentKeepsResourceMapInList(t *testing.T) {
	healthy := kthenatest.Root(t, kthenatest.Request(t))
	invalid := healthy.DeepCopy()
	invalid.SetName("invalid-deployment")
	annotations := invalid.GetAnnotations()
	annotations[kthena.DisplayNameAnnotation] = invalid.GetName()
	invalid.SetAnnotations(annotations)
	delete(invalid.Object, "spec")
	mgr := &Service{client: kthenatest.Client(healthy, invalid), namespace: healthy.GetNamespace()}
	rows, err := mgr.ListForScope(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d deployments", len(rows))
	}
	for i := range rows {
		row := &rows[i]
		if (row.Phase == kthenaPhaseInvalid) != (row.Name == invalid.GetName()) || row.TotalResources == nil {
			t.Fatalf("unexpected deployment summary: %+v", row)
		}
	}
	detail, err := mgr.Detail(t.Context(), invalid)
	if err != nil || detail.Phase != kthenaPhaseInvalid || detail.Configuration != nil || len(detail.Diagnostics) == 0 {
		t.Fatalf("invalid deployment should have diagnostics without a configuration: %+v, err=%v", detail, err)
	}
	detail, err = mgr.Detail(t.Context(), healthy)
	if err != nil || detail.Configuration == nil || len(detail.Configuration.Roles) == 0 {
		t.Fatalf("healthy deployment should retain its configuration: %+v, err=%v", detail, err)
	}
}
