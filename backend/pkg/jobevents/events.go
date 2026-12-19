package jobevents

import (
	"context"
	"fmt"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

// ListForUID reads events for one exact object even when its name has been reused.
func ListForUID(ctx context.Context, kube kubernetes.Interface, namespace string, uid types.UID) ([]v1.Event, error) {
	if uid == "" {
		return nil, nil
	}
	events, err := listForSelector(ctx, kube, namespace, fields.OneTermEqualSelector("involvedObject.uid", string(uid)).String())
	if err != nil {
		return nil, err
	}
	var matching []v1.Event
	for i := range events {
		if events[i].InvolvedObject.UID == uid {
			matching = append(matching, events[i])
		}
	}
	return matching, nil
}

func listForSelector(ctx context.Context, kube kubernetes.Interface, namespace, selector string) ([]v1.Event, error) {
	events, err := kube.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{FieldSelector: selector})
	if err != nil {
		return nil, err
	}
	return events.Items, nil
}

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
		events, err := listForSelector(ctx, kube, job.Namespace, "involvedObject.name="+name)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Errorf("failed to list job diagnostic events: %w", err))
			return nil
		}
		return events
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
