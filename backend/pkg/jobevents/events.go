package jobevents

import (
	"context"
	"fmt"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

// Evidence keeps Job and Pod events separate so each caller retains its display policy.
type Evidence struct {
	JobEvents []v1.Event
	PodEvents []v1.Event
	Truncated bool
	Errors    []error
}

func Collect(ctx context.Context, kube kubernetes.Interface, job *batch.Job, podLimit int64) Evidence {
	result := Evidence{}
	read := func(name string) []v1.Event {
		events, err := kube.CoreV1().Events(job.Namespace).List(ctx, metav1.ListOptions{
			FieldSelector: "involvedObject.name=" + name,
		})
		if err != nil {
			result.Errors = append(result.Errors, fmt.Errorf("failed to list job diagnostic events: %w", err))
			return nil
		}
		return events.Items
	}
	result.JobEvents = read(job.Name)
	selector := map[string]string{batch.JobNameKey: job.Name}
	// Older Crater jobs are located by the same base-url label as the detail page.
	if baseURL := job.Labels["crater.raids.io/base-url"]; baseURL != "" {
		selector = map[string]string{"crater.raids.io/base-url": baseURL}
	}
	pods, err := kube.CoreV1().Pods(job.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.SelectorFromSet(selector).String(), Limit: podLimit,
	})
	if err != nil {
		result.Errors = append(result.Errors, fmt.Errorf("failed to list job diagnostic pods: %w", err))
		return result
	}
	result.Truncated = pods.Continue != ""
	for index := range pods.Items {
		result.PodEvents = append(result.PodEvents, read(pods.Items[index].Name)...)
	}
	return result
}
