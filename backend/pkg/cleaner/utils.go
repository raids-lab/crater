package cleaner

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

func isJobScheduled(ctx context.Context, clients *Clients, job *batch.Job) (bool, error) {
	pods, err := clients.KubeClient.CoreV1().Pods(job.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("volcano.sh/job-name=%s", job.Name),
	})
	if err != nil {
		return false, fmt.Errorf("list waiting job pods: %w", err)
	}

	found := false
	for i := range pods.Items {
		pod := &pods.Items[i]
		owner := volcanoJobOwner(pod)
		if owner == nil || owner.UID != job.UID {
			continue
		}
		found = true
		scheduled := false
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodScheduled {
				scheduled = condition.Status == corev1.ConditionTrue
				break
			}
		}
		if !scheduled {
			return false, nil
		}
	}
	return found, nil
}
