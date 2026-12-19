package jobqueue

import (
	"context"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/pkg/extender"
)

func TestQueueReasonsUseLatestFreshEventForWaitingUID(t *testing.T) {
	const ns = "jobs"
	now := time.Now()
	event := func(uid, reason string, when time.Time) *v1.Event {
		return &v1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: uid + reason, Namespace: ns},
			InvolvedObject: v1.ObjectReference{Name: "held", UID: types.UID(uid), Kind: "Job", APIVersion: "batch.volcano.sh/v1alpha1"},
			Source:         v1.EventSource{Component: extender.EventSource}, Type: v1.EventTypeWarning, Reason: reason, LastTimestamp: metav1.NewTime(when),
		}
	}
	stale := event("stale", extender.ReasonQueueQuotaExceeded, now.Add(-time.Hour))
	latest := event("current", extender.ReasonQueueQuotaExceeded, now.Add(-9*time.Minute))
	latest.Series = &v1.EventSeries{LastObservedTime: metav1.NewMicroTime(now)}
	wrongName := event("current", extender.ReasonExceedsQueueCapability, now)
	wrongName.InvolvedObject.Name = "different"
	kubeClient := fake.NewSimpleClientset(stale, latest, wrongName, event("current", extender.ReasonBlockedByTimedOutJob, now.Add(-time.Minute)), event("previous", extender.ReasonExceedsQueueCapability, now))
	warnings := extender.NewQueueWarnings(kubeClient, ns)
	startQueueWarnings(t, warnings)
	rows := []QueueJob{
		{JobUID: "current", JobName: "held", Phase: "Pending"},
		{JobUID: "stale", JobName: "held", Phase: "Init"},
		{JobUID: "previous", JobName: "held", Phase: "Inqueue"},
		{JobUID: "unrelated", JobName: "held", Phase: "Pending"},
	}
	if !addQueueReasons(warnings, rows, now) {
		t.Fatal("queue reasons unavailable after informer sync")
	}
	for i, j := range rows {
		if (i == 0 && j.Reason != extender.ReasonQueueQuotaExceeded) || (i != 0 && j.Reason != "") {
			t.Fatalf("unexpected reason on row %d: %q", i, j.Reason)
		}
	}
}

func TestQueueReasonsKeepStableOrderForTiedWarnings(t *testing.T) {
	const namespace, uid = "jobs", "held-uid"
	now := time.Now().Truncate(time.Second)
	event := func(name, reason string) *v1.Event {
		return &v1.Event{
			ObjectMeta:     metav1.ObjectMeta{Name: name, Namespace: namespace},
			InvolvedObject: v1.ObjectReference{Name: "held", UID: uid, Kind: "Job", APIVersion: "batch.volcano.sh/v1alpha1"},
			Source:         v1.EventSource{Component: extender.EventSource},
			Type:           v1.EventTypeWarning,
			Reason:         reason,
			LastTimestamp:  metav1.NewTime(now),
		}
	}
	first := event("held.1", extender.ReasonQueueQuotaExceeded)
	second := event("held.2", extender.ReasonBlockedByTimedOutJob)
	warnings := extender.NewQueueWarnings(fake.NewSimpleClientset(second, first), namespace)
	startQueueWarnings(t, warnings)
	warning, err := warnings.Latest(uid, "held", now)
	if err != nil || warning == nil || warning.Reason != first.Reason {
		t.Fatalf("latest tied warning = %+v, err %v, want %q", warning, err, first.Reason)
	}
}

func startQueueWarnings(t *testing.T, warnings *extender.QueueWarnings) {
	t.Helper()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := warnings.Start(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { <-stopped })
	if err := wait.PollUntilContextTimeout(t.Context(), time.Millisecond, 3*time.Second, true, func(context.Context) (bool, error) {
		return warnings.Synced(), nil
	}); err != nil {
		t.Fatalf("queue warnings informer did not sync: %v", err)
	}
}
