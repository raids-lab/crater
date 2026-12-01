package jobevents

import (
	"context"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

func TestCollectUsesLegacyAndVolcanoLabels(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		job := &batch.Job{ObjectMeta: metav1.ObjectMeta{Name: "job", Namespace: "test"}}
		podLabels := map[string]string{batch.JobNameKey: "job"}
		if legacy {
			job.Labels = map[string]string{"crater.raids.io/base-url": "old-job"}
			podLabels = job.Labels
		}
		kube := fake.NewSimpleClientset(
			&v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "worker", Namespace: "test", Labels: podLabels}},
			&v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: "test", Labels: map[string]string{batch.JobNameKey: "other"}}},
		)
		result := Collect(context.Background(), kube, job, 20)
		if len(result.Errors) != 0 {
			t.Fatalf("unexpected collection errors: %v", result.Errors)
		}
		actions := kube.Actions()
		if len(actions) != 3 {
			t.Fatalf("expected Job, selected Pod, and its events only; got %d actions", len(actions))
		}
	}
}
