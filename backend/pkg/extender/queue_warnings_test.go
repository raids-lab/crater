package extender

import (
	"context"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/fake"
	kubetesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

func TestQueueWarningsIndexObservesEventUpdates(t *testing.T) {
	const namespace = "crater-jobs"
	const uid = "job-uid"
	initial := &v1.Event{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "queue-warning", ResourceVersion: "1"},
		InvolvedObject: v1.ObjectReference{
			APIVersion: batch.SchemeGroupVersion.String(), Kind: vcJobKind, Namespace: namespace, Name: "job", UID: uid,
		},
		Source: v1.EventSource{Component: EventSource}, Type: v1.EventTypeWarning, Reason: ReasonQueueQuotaExceeded,
		Count: 1, LastTimestamp: metav1.Now(),
	}
	kube := fake.NewSimpleClientset(initial)
	changes := watch.NewRaceFreeFake()
	kube.PrependWatchReactor("events", func(kubetesting.Action) (bool, watch.Interface, error) {
		return true, changes, nil
	})
	warnings := NewQueueWarnings(kube, namespace)
	if _, err := warnings.ByJobUID(uid); err == nil {
		t.Fatal("lookup before initial sync succeeded")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan error, 1)
	go func() {
		done <- warnings.Start(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("start queue warning informer: %v", err)
		}
	})
	if !cache.WaitForCacheSync(ctx.Done(), warnings.informer.HasSynced) {
		t.Fatal("queue warnings did not sync")
	}
	if events, err := warnings.ByJobUID(uid); err != nil || len(events) != 1 || events[0].Count != 1 {
		t.Fatalf("initial warning lookup returned %v, %v", events, err)
	}

	updated := initial.DeepCopy()
	updated.ResourceVersion = "2"
	updated.Count++
	updated.LastTimestamp = metav1.NewTime(initial.LastTimestamp.Add(time.Minute))
	changes.Modify(updated)
	if err := wait.PollUntilContextCancel(ctx, time.Millisecond, true, func(context.Context) (bool, error) {
		events, err := warnings.ByJobUID(uid)
		return len(events) == 1 && events[0].LastTimestamp.Equal(&updated.LastTimestamp), err
	}); err != nil {
		t.Fatalf("index did not observe the updated warning: %v", err)
	}
	if events, err := warnings.ByJobUID("another-job"); err != nil || len(events) != 0 {
		t.Fatalf("another job lookup returned %v, %v", events, err)
	}
	assertQueueWarningListAndWatch(t, namespace, kube.Actions())
}

func assertQueueWarningListAndWatch(t *testing.T, namespace string, actions []kubetesting.Action) {
	t.Helper()
	const selector = "involvedObject.apiVersion=batch.volcano.sh/v1alpha1,involvedObject.kind=Job," +
		"source=crater-volcano-extender,type=Warning"
	if len(actions) != 2 {
		t.Fatalf("expected only initial list and watch, got %v", actions)
	}
	list, listed := actions[0].(kubetesting.ListAction)
	if !listed || list.GetNamespace() != namespace || list.GetListRestrictions().Fields.String() != selector {
		t.Fatalf("unexpected initial list: %v", actions[0])
	}
	watchAction, watched := actions[1].(kubetesting.WatchAction)
	if !watched || watchAction.GetNamespace() != namespace || watchAction.GetWatchRestrictions().Fields.String() != selector {
		t.Fatalf("unexpected watch: %v", actions[1])
	}
}
