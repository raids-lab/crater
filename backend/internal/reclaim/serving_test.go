package reclaim

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/kthena/kthenatest"
)

func TestServingStorageThroughQueueAndPodTermination(t *testing.T) {
	configureSnapshotTest(t)
	ctx := t.Context()
	spec := kthenatest.Request(t)
	spec.ModelSubPath = "shared/Models/model"
	obj := kthenatest.Root(t, spec)
	labels := obj.GetLabels()
	labels[kthena.ServingNameLabel] = obj.GetName()
	ref := Reference{Kind: kthena.ServingKind, Namespace: obj.GetNamespace(), Name: obj.GetName()}
	d, err := kthena.ReadDeployment(obj)
	if err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "engine", Namespace: ref.Namespace, Labels: labels}, Spec: d.Roles[0].Entry}
	if err := unstructured.SetNestedField(obj.Object, int64(0), "spec", "replicas"); err != nil {
		t.Fatal(err)
	}
	annotations := obj.GetAnnotations()
	annotations[kthena.QueuedReplicasAnnotation] = "1"
	obj.SetAnnotations(annotations)
	native := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{modelServingResource: "ModelServingList"},
		obj,
	)
	s := &Service{dynamic: native, kube: kubefake.NewClientset()}
	scan := func(want bool) {
		t.Helper()
		state := &snapshot{}
		err := state.scanModelServings(
			ctx,
			s,
			map[string]claimProjection{ref.Namespace + "/" + spec.ModelPVC: {storageRoot: "base", claimRoot: "base"}},
		)
		if err != nil || state.paths.overlaps(spec.ModelSubPath) != want {
			t.Fatalf("protected=%t error=%v, want %t", state.paths.overlaps(spec.ModelSubPath), err, want)
		}
	}
	scan(true)
	if _, released, err := s.getWorkload(ctx, ref); err != nil || released {
		t.Fatalf("queued root released: %v", err)
	}
	if err := native.Resource(modelServingResource).Namespace(ref.Namespace).Delete(ctx, ref.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	pod.DeletionTimestamp = &now
	pod.Finalizers = []string{"test"}
	s.kube = kubefake.NewClientset(pod)
	scan(true)
	if err := s.verifyWorkloadPodsStopped(ctx, ref); err == nil {
		t.Fatal("terminating workload released storage")
	}
	s.kube = kubefake.NewClientset()
	scan(false)
	if err := s.verifyWorkloadPodsStopped(ctx, ref); err != nil {
		t.Fatal(err)
	}
}
