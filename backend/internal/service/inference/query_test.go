package inference

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/raids-lab/crater/internal/kthena/kthenatest"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	controllerfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/kthena"
)

func TestKthenaServiceOwnerUsesCreatorAnnotation(t *testing.T) {
	t.Parallel()

	obj := kthenatest.Root(t, kthenatest.Request(t))
	annotations := obj.GetAnnotations()
	annotations[kthena.UsernameAnnotation] = "  " + testServingUsername + "  "
	obj.SetAnnotations(annotations)

	response, err := inferenceServiceSummary(obj)
	if err != nil {
		t.Fatal(err)
	}
	owner, userInfo := response.Owner, response.UserInfo
	if owner != testServingUsername {
		t.Fatalf("owner = %q, want %q", owner, testServingUsername)
	}
	if userInfo.Username != testServingUsername {
		t.Fatalf("userInfo.username = %q, want %q", userInfo.Username, testServingUsername)
	}
	if userInfo.Nickname != "" {
		t.Fatalf("userInfo.nickname = %q, want empty", userInfo.Nickname)
	}
}

func TestKthenaServiceToRespIncludesOwnerUserInfo(t *testing.T) {
	t.Parallel()

	req := kthenatest.Request(t)
	obj, err := kthena.BuildModelServing(
		req,
		&kthena.Placement{Username: testServingUsername},
		"crater-workspace",
	)
	if err != nil {
		t.Fatal(err)
	}
	mgr := &Service{client: controllerfake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build()}

	resp, err := mgr.Detail(context.Background(), obj)
	if err != nil {
		t.Fatalf("Detail() error = %v", err)
	}
	if resp.Owner != testServingUsername {
		t.Fatalf("response owner = %q, want "+testServingUsername+"", resp.Owner)
	}
	if resp.UserInfo.Username != testServingUsername {
		t.Fatalf("response userInfo.username = %q, want "+testServingUsername+"", resp.UserInfo.Username)
	}
}

func TestServingPausedDeploymentPreservesInstanceResources(t *testing.T) {
	t.Parallel()
	root := kthenatest.Root(t, kthenatest.Request(t))
	if err := unstructured.SetNestedField(root.Object, int64(0), "spec", "replicas"); err != nil {
		t.Fatal(err)
	}
	resp, err := inferenceServiceSummary(root)
	if err != nil {
		t.Fatal(err)
	}
	if resp.TotalResources.Cpu().Value() != 0 || resp.InstanceResources.Cpu().Value() != 2 ||
		resp.InstanceResources.Memory().Value() != 4<<30 ||
		resp.InstanceResources.Name(corev1.ResourceName("nvidia.com/gpu"), "").Value() != 1 {
		t.Fatalf("stopped deployment has total %v and per-instance requests %v", resp.TotalResources, resp.InstanceResources)
	}
}

func TestServingObservationPreservesPausedAndQueuedStateWithoutRouting(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		phase, want string
		pods        []KthenaRuntimePod
		warnRouting bool
	}{
		{phase: kthenaPhaseSuspended, want: kthenaPhaseSuspended},
		{phase: kthenaPhaseSuspended, want: kthenaPhaseStopping, pods: []KthenaRuntimePod{{Stage: runtimePodTerminating}}},
		{phase: "Prequeue", want: "Prequeue", warnRouting: true},
		{phase: kthenaPhaseReady, want: kthenaPhasePending, warnRouting: true},
	} {
		t.Run(test.want, func(t *testing.T) {
			response := &KthenaServiceResp{Phase: test.phase, RuntimePods: test.pods}
			if len(test.pods) != 0 {
				response.AllocatedResources = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}
			}
			applyServingObservation(response)
			if response.Phase != test.want || (len(response.Diagnostics) > 0) != test.warnRouting {
				t.Fatalf("phase = %q, diagnostics = %v", response.Phase, response.Diagnostics)
			}
		})
	}
}
