package extender

import (
	"context"
	"errors"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	coreinformers "k8s.io/client-go/informers/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

// EventSource is the reporter name used by both the recorder and the queue warning informer.
const EventSource = "crater-volcano-extender"

const queueWarningUIDIndex = "involvedObject.uid"

// QueueWarnings watches the Extender's Warning events in the job namespace.
type QueueWarnings struct {
	informer cache.SharedIndexInformer
}

// NewQueueWarnings builds the informer independently of the manager's shared cache.
func NewQueueWarnings(kubeClient kubernetes.Interface, namespace string) *QueueWarnings {
	selector := fields.Set{
		"type":   v1.EventTypeWarning,
		"source": EventSource,
	}.AsSelector().String()
	indexers := cache.Indexers{
		queueWarningUIDIndex: func(obj any) ([]string, error) {
			return []string{string(obj.(*v1.Event).InvolvedObject.UID)}, nil
		},
	}
	informer := coreinformers.NewFilteredEventInformer(kubeClient, namespace, 0, indexers, func(options *metav1.ListOptions) {
		options.FieldSelector = selector
	})
	return &QueueWarnings{informer: informer}
}

// NeedLeaderElection lets every backend serving queue requests keep its own warning index.
func (*QueueWarnings) NeedLeaderElection() bool { return false }

// Start runs the informer until the backend manager stops.
func (w *QueueWarnings) Start(ctx context.Context) error {
	w.informer.RunWithContext(ctx)
	return nil
}

// Synced reports whether the initial list of warnings has been loaded.
func (w *QueueWarnings) Synced() bool {
	return w != nil && w.informer.HasSynced()
}

// Latest reads the current hold warning for one Job or PodGroup without contacting Kubernetes.
func (w *QueueWarnings) Latest(uid, name string, now time.Time) (*v1.Event, error) {
	if !w.Synced() {
		return nil, errors.New("queue warning informer has not synced")
	}
	objects, err := w.informer.GetIndexer().ByIndex(queueWarningUIDIndex, uid)
	if err != nil {
		return nil, err
	}
	var latest *v1.Event
	latestTime := now.Add(-2 * heldWarningRefresh)
	for _, object := range objects {
		event := object.(*v1.Event)
		if event.InvolvedObject.Name != name {
			continue
		}
		at := queueWarningTime(event)
		if at.Before(latestTime) || (latest != nil && at.Equal(latestTime) && event.Name >= latest.Name) {
			continue
		}
		latest, latestTime = event, at
	}
	if latest != nil {
		switch latest.Reason {
		case ReasonQueueQuotaExceeded, ReasonBlockedByTimedOutJob, ReasonExceedsQueueCapability:
			return latest, nil
		}
	}
	return nil, nil
}

func queueWarningTime(event *v1.Event) time.Time {
	at := event.LastTimestamp.Time
	if event.EventTime.After(at) {
		at = event.EventTime.Time
	}
	if event.Series != nil && event.Series.LastObservedTime.After(at) {
		at = event.Series.LastObservedTime.Time
	}
	if at.IsZero() {
		return event.CreationTimestamp.Time
	}
	return at
}
