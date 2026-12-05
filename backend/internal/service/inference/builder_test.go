package inference

import (
	"testing"

	"github.com/raids-lab/crater/internal/kthena/kthenatest"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestKthenaSchedulingObjectIsJSONCompatible(t *testing.T) {
	seconds := int64(30)
	req := kthenatest.Request(t)
	req.Topology.Roles[0].Entry.GPU = "2"
	req.Topology.Roles[0].TensorParallel = 2
	req.Topology.Roles[0].Entry.Selectors = []corev1.NodeSelectorRequirement{
		{Key: "accelerator", Operator: corev1.NodeSelectorOpIn, Values: []string{"a100"}},
	}
	req.Topology.Roles[0].Entry.Tolerations = []corev1.Toleration{
		{Key: "gpu", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoExecute, TolerationSeconds: &seconds},
	}
	// Kubernetes clients/cache copy unstructured objects; typed slices panic here.
	obj := kthenatest.Root(t, req).DeepCopy()
	roles, _, err := unstructured.NestedSlice(obj.Object, "spec", "template", "roles")
	if err != nil {
		t.Fatal(err)
	}
	pod, _, err := unstructured.NestedMap(roles[0].(map[string]any), "entryTemplate", "spec")
	if err != nil {
		t.Fatal(err)
	}
	worker := pod["containers"].([]any)[0].(map[string]any)
	for _, kind := range []string{"requests", "limits"} {
		gpu, _, err := unstructured.NestedString(worker, "resources", kind, "nvidia.com/gpu")
		if err != nil || gpu != "2" {
			t.Fatalf("%s GPU = %q, %v", kind, gpu, err)
		}
	}
	tolerations, _, err := unstructured.NestedSlice(pod, "tolerations")
	if err != nil || tolerations[0].(map[string]any)["tolerationSeconds"] != seconds {
		t.Fatalf("tolerations = %v, %v", tolerations, err)
	}
	terms,
		_,
		err := unstructured.NestedSlice(pod,
		"affinity",
		"nodeAffinity",
		"requiredDuringSchedulingIgnoredDuringExecution",
		"nodeSelectorTerms")
	if err != nil {
		t.Fatal(err)
	}
	expressions := terms[0].(map[string]any)["matchExpressions"].([]any)
	if expressions[0].(map[string]any)["values"].([]any)[0] != "a100" {
		t.Fatalf("expressions = %v", expressions)
	}
}
