package inference

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/raids-lab/crater/internal/kthena"
)

func TestKthenaServingMeterExcludesPendingAndCapsDeletion(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Second)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{UID: "pod-id", Labels: map[string]string{
		kthena.UserIDLabel: "1", kthena.AccountIDLabel: "2", kthena.PodDeploymentLabel: "deployment"}}}
	if usage, err := servingPodUsage(pod, start); err != nil || usage != nil {
		t.Fatalf("pending Pod billed: %v %v", usage, err)
	}
	pod.Spec.NodeName = "gpu-node"
	pod.Status.StartTime = &metav1.Time{Time: start}
	pod.Spec.Containers = []corev1.Container{
		{Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}}},
	}
	pod.Spec.InitContainers = []corev1.Container{
		{Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")}}},
	}
	end := start.Add(time.Minute)
	pod.DeletionTimestamp = &metav1.Time{Time: end}
	usage, err := servingPodUsage(pod, start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if usage.EndedAt == nil || !usage.ObservedUntil.Equal(end) {
		t.Fatalf("deleting Pod overcharged: %+v", usage)
	}
	resources := usage.Resources.Data()
	if resources.Cpu().String() != "2" {
		t.Fatal("init budget was not accounted")
	}
	pod.Status.StartTime = nil
	usage, err = servingPodUsage(pod, start.Add(time.Hour))
	if err != nil || !usage.StartedAt.Equal(end) || !usage.ObservedUntil.Equal(end) {
		t.Fatalf("Pod deleted before start time observation: %+v, %v", usage, err)
	}
}

func TestKthenaMeterProtectsPodBeforeScheduling(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "metered", Namespace: "jobs"},
		Spec: corev1.PodSpec{SchedulingGates: []corev1.PodSchedulingGate{{Name: kthena.BillingGate}, {Name: "other.example/gate"}}}}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod).Build()
	r := &KthenaReconciler{mgr: &Service{client: kube}}
	if err := r.observeBillingPod(t.Context(), pod); err != nil {
		t.Fatal(err)
	}
	saved := &corev1.Pod{}
	if err := kube.Get(t.Context(), client.ObjectKeyFromObject(pod), saved); err != nil {
		t.Fatal(err)
	}
	if !controllerutil.ContainsFinalizer(saved, servingBillingFinalizer) || len(saved.Spec.SchedulingGates) != 1 ||
		saved.Spec.SchedulingGates[0].Name != "other.example/gate" {
		t.Fatalf("unsafe scheduling release: %+v", saved)
	}
	if err := r.observeBillingPod(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
}

func TestKthenaTerminatingPodWaitsForContainerExit(t *testing.T) {
	start := time.Now().UTC()
	now := start.Add(time.Minute)
	deadline := now.Add(30 * time.Second)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &metav1.Time{Time: deadline}},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "engine"}}},
		Status: corev1.PodStatus{StartTime: &metav1.Time{Time: start}, Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "engine", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
			}}}
	if end := servingPodEnd(pod, now); end != nil {
		t.Fatalf("charged termination grace until %v", end)
	}
	finished := now.Add(2 * time.Second)
	pod.Status.ContainerStatuses[0].State = corev1.ContainerState{
		Terminated: &corev1.ContainerStateTerminated{FinishedAt: metav1.Time{Time: finished}},
	}
	if end := servingPodEnd(pod, deadline); end == nil || !end.Equal(finished) {
		t.Fatalf("final cutoff = %v, want %v", end, finished)
	}
	pod.Status.ContainerStatuses = nil
	pod.Status.Phase = corev1.PodUnknown
	if end := servingPodEnd(pod, deadline.Add(time.Minute)); end == nil || !end.Equal(deadline) {
		t.Fatalf("lost node cutoff = %v", end)
	}
}
