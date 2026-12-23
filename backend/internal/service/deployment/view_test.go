package deployment

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

func viewJSON(t *testing.T, m *Manager, d *apps.Deployment, detail bool) map[string]any {
	t.Helper()
	view, err := m.View(t.Context(), d, detail)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(view.Pods)
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestRolloutView(t *testing.T) {
	d := fixture(t, 1)
	d.Status.Replicas, d.Status.ReadyReplicas = 2, 1
	d.Annotations[revisionKey] = "7"
	current := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Name: "current", Namespace: testNS, UID: "set-a",
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))},
	}}
	current.Spec.Template = *d.Spec.Template.DeepCopy()
	current.Spec.Template.Labels[apps.DefaultDeploymentUniqueLabelKey] = "hash"
	current.Spec.Template.Annotations[revisionKey] = "7"
	previous := current.DeepCopy()
	previous.Name, previous.UID = "previous", "set-b"
	// The image is unchanged. Only the restart annotation distinguishes these versions.
	previous.Spec.Template.Annotations[restartKey] = "earlier"
	d.Spec.Template.Annotations[revisionKey] = "ignored"

	created := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	pod := func(name string, rs *apps.ReplicaSet) *v1.Pod {
		return &v1.Pod{ObjectMeta: metav1.ObjectMeta{
			Name: name, UID: types.UID(name), Namespace: testNS, CreationTimestamp: metav1.NewTime(created),
			Labels:          rs.Spec.Template.Labels,
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet"))},
		}, Status: v1.PodStatus{Phase: v1.PodRunning}}
	}
	a := pod("a", current)
	a.Status.Conditions = []v1.PodCondition{
		{Type: v1.ContainersReady, Status: v1.ConditionTrue},
		{Type: v1.PodReady, Status: v1.ConditionFalse},
	}
	b := pod("b", previous)
	b.Status.Conditions = []v1.PodCondition{{Type: v1.PodReady, Status: v1.ConditionTrue}}
	b.DeletionTimestamp, b.Finalizers = ptr.To(metav1.NewTime(created.Add(time.Minute))), []string{"example.com/cleanup"}
	c := pod("c", current)
	c.Status.Phase = v1.PodPending
	c.OwnerReferences[0].UID = "missing"
	other := a.OwnerReferences[0]
	other.Controller = ptr.To(false)
	c.OwnerReferences = append([]metav1.OwnerReference{other}, c.OwnerReferences...)
	orphan := pod("orphan", current)
	orphan.OwnerReferences = []metav1.OwnerReference{other}
	orphan.Status.Conditions = []v1.PodCondition{{Type: v1.PodReady, Status: v1.ConditionUnknown}}
	done := pod("done", previous)
	done.Status.Phase = v1.PodSucceeded
	m := newManager(t, current, previous, a, b, c, orphan, done)

	for _, detail := range []bool{false, true} {
		fields := viewJSON(t, m, d, detail)
		if fields["replicas"] != float64(1) || fields["actualReplicas"] != float64(2) ||
			fields["readyReplicas"] != float64(1) || fields["updatedReplicas"] != float64(1) ||
			fields["rolling"] != true || !reflect.DeepEqual(fields["pods"], []any{"a", "b", "c", "orphan"}) {
			t.Fatalf("unexpected replica or pod summary: %v", fields)
		}
		if !detail {
			for _, key := range []string{"podInfo", "podPhases", "currentRevision"} {
				if _, ok := fields[key]; ok {
					t.Errorf("list includes detail field %s", key)
				}
			}
			continue
		}
		phases := map[string]any{"a": "Running", "b": "Running", "c": "Pending", "orphan": "Running"}
		if fields["currentRevision"] != float64(7) || !reflect.DeepEqual(fields["podPhases"], phases) {
			t.Fatalf("unexpected revision or pod phases: %v", fields)
		}
		stamp := created.Format(time.RFC3339)
		want := map[string]any{
			"a":      map[string]any{"createdAt": stamp, "ready": false, "deleting": false, "isCurrent": true},
			"b":      map[string]any{"createdAt": stamp, "ready": true, "deleting": true, "isCurrent": false},
			"c":      map[string]any{"createdAt": stamp, "ready": false, "deleting": false},
			"orphan": map[string]any{"createdAt": stamp, "ready": false, "deleting": false},
		}
		for name, value := range want {
			entry := value.(map[string]any)
			entry["uid"], entry["describable"], entry["deletable"] = name, entry["isCurrent"] != nil, name == "a"
		}
		if !reflect.DeepEqual(fields["podInfo"], want) {
			t.Errorf("podInfo = %v, want %v", fields["podInfo"], want)
		}
	}
	checkOldReplica(t, d, previous, b)
}

func checkOldReplica(t *testing.T, d *apps.Deployment, previous *apps.ReplicaSet, pod *v1.Pod) {
	t.Helper()
	check := func(describable, deletable bool) {
		t.Helper()
		info := podInfo(d, &state{Sets: []*apps.ReplicaSet{previous}, Pods: []*v1.Pod{pod}})[pod.Name]
		if info.Describable != describable || info.Deletable != deletable {
			t.Fatalf("unexpected old replica eligibility: %+v", info)
		}
	}
	pod.DeletionTimestamp = nil
	check(true, true)
	d.Annotations[bindingsKey] = `{"adopting":true}`
	check(true, false)
	delete(d.Annotations, bindingsKey)
	previous.DeletionTimestamp = ptr.To(metav1.Now())
	check(true, false)
	previous.DeletionTimestamp, d.DeletionTimestamp = nil, ptr.To(metav1.Now())
	check(true, false)
	pod.UID = ""
	check(false, false)
}

func TestStoppedView(t *testing.T) {
	d := fixture(t, 0)
	m := newManager(t)
	for _, detail := range []bool{false, true} {
		fields := viewJSON(t, m, d, detail)
		if fields["actualReplicas"] != float64(0) || fields["rolling"] != false ||
			!reflect.DeepEqual(fields["pods"], []any{}) {
			t.Fatalf("unexpected stopped service summary: %v", fields)
		}
		if _, ok := fields["podInfo"]; ok {
			t.Error("empty podInfo must be omitted")
		}
	}
}
