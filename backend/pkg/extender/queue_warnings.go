package extender

import (
	"context"
	"errors"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	coreinformers "k8s.io/client-go/informers/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

// EventSource is the reporter name used by both the recorder and the queue warning informer.
const EventSource = "crater-volcano-extender"

const queueWarningJobUIDIndex = "involvedObject.uid"

// QueueWarnings watches the Extender's Warning events in the job namespace.
type QueueWarnings struct {
	informer cache.SharedIndexInformer
}

// NewQueueWarnings builds the informer independently of the manager's shared cache.
func NewQueueWarnings(kubeClient kubernetes.Interface, namespace string) *QueueWarnings {
	selector := fields.Set{
		"involvedObject.kind":       vcJobKind,
		"involvedObject.apiVersion": batch.SchemeGroupVersion.String(),
		"type":                      v1.EventTypeWarning,
		"source":                    EventSource,
	}.AsSelector().String()
	indexers := cache.Indexers{
		queueWarningJobUIDIndex: func(obj any) ([]string, error) {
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

// ByJobUID reads observed warnings without contacting Kubernetes. The returned events are read-only.
func (w *QueueWarnings) ByJobUID(uid string) ([]*v1.Event, error) {
	if !w.informer.HasSynced() {
		return nil, errors.New("queue warning informer has not synced")
	}
	objects, err := w.informer.GetIndexer().ByIndex(queueWarningJobUIDIndex, uid)
	if err != nil {
		return nil, err
	}
	events := make([]*v1.Event, len(objects))
	for i, object := range objects {
		events[i] = object.(*v1.Event)
	}
	return events, nil
}
