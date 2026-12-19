package kthenatest

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/kthena"
)

func Request(t *testing.T) *kthena.CreateSpec {
	t.Helper()
	return &kthena.CreateSpec{
		Name: "native-qwen", ServedModel: "Qwen2.5-0.5B-Instruct",
		ModelPVC: "models", ModelSubPath: "users/user/qwen",
		Image: "example.com/vllm:v0.10.0", CPU: "2", Memory: "4Gi", GPU: "1", GPUModel: "nvidia.com/gpu",
	}
}

func Client(objects ...client.Object) client.WithWatch {
	scheme := runtime.NewScheme()
	_ = scheduling.AddToScheme(scheme)
	for _, gvk := range []schema.GroupVersionKind{kthena.ServingGVK, kthena.ServerGVK, kthena.RouteGVK} {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		scheme.AddKnownTypeWithName(gvk.GroupVersion().WithKind(gvk.Kind+"List"), &unstructured.UnstructuredList{})
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}

func Root(t *testing.T, req *kthena.CreateSpec) *unstructured.Unstructured {
	t.Helper()
	obj, err := kthena.BuildModelServing(req, &kthena.Placement{UserID: 1, AccountID: 2, Username: "user"}, "jobs")
	if err != nil {
		t.Fatal(err)
	}
	obj.SetUID(types.UID("native-uid"))
	return obj
}
