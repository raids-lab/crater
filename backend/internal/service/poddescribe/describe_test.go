// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package poddescribe

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	core "k8s.io/client-go/kubernetes/typed/core/v1"

	"github.com/raids-lab/crater/internal/service/workload"
)

const canary = "canary-42"

func sensitivePod() *v1.Pod {
	ref := v1.LocalObjectReference{Name: canary}
	containers := []v1.Container{{
		Name: "web", Image: "https://user:" + canary + "@registry/image:tag", Command: []string{canary}, Args: []string{canary},
		Env: []v1.EnvVar{{Name: "TOKEN", Value: canary}, {Name: "KEY", ValueFrom: &v1.EnvVarSource{
			SecretKeyRef: &v1.SecretKeySelector{LocalObjectReference: ref, Key: canary},
		}}},
		EnvFrom: []v1.EnvFromSource{{Prefix: canary, ConfigMapRef: &v1.ConfigMapEnvSource{LocalObjectReference: ref}}},
		ReadinessProbe: &v1.Probe{ProbeHandler: v1.ProbeHandler{HTTPGet: &v1.HTTPGetAction{
			Path: "/ready?secret=" + canary, Host: canary, Port: intstr.FromInt32(8080), HTTPHeaders: []v1.HTTPHeader{{Name: canary, Value: canary}},
		}}},
		LivenessProbe: &v1.Probe{ProbeHandler: v1.ProbeHandler{Exec: &v1.ExecAction{Command: []string{canary}}}},
		VolumeMounts:  []v1.VolumeMount{{Name: canary, MountPath: "/safe", SubPath: canary}, {Name: canary, MountPath: "/../" + canary}},
	}}
	statuses := []v1.ContainerStatus{{Name: "web",
		State:                v1.ContainerState{Waiting: &v1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: canary}},
		LastTerminationState: v1.ContainerState{Terminated: &v1.ContainerStateTerminated{Message: canary}},
	}}
	return &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: "jobs", UID: "pod-uid",
			Labels:      map[string]string{"private": canary, workload.Name: "!" + canary},
			Annotations: map[string]string{"private": canary, queueKey: "!" + canary, restartKey: canary}},
		Spec: v1.PodSpec{Containers: containers, InitContainers: containers, NodeSelector: map[string]string{"owner": canary},
			Tolerations: []v1.Toleration{{Key: workload.Account, Value: canary, Effect: v1.TaintEffectNoSchedule}},
			Volumes: []v1.Volume{
				{Name: "secret", VolumeSource: v1.VolumeSource{Secret: &v1.SecretVolumeSource{SecretName: canary}}},
				{Name: canary, VolumeSource: v1.VolumeSource{PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{ClaimName: canary}}},
				{Name: "host", VolumeSource: v1.VolumeSource{HostPath: &v1.HostPathVolumeSource{Path: canary}}},
			}},
		Status: v1.PodStatus{HostIP: canary, Message: canary, ContainerStatuses: statuses, InitContainerStatuses: statuses,
			Conditions: []v1.PodCondition{{Type: v1.PodScheduled, Status: v1.ConditionFalse, Reason: unschedulable, Message: "0/6 nodes are available: Insufficient cpu " + canary}}},
	}
}

func TestProjection(t *testing.T) {
	pod := sensitivePod()
	events := EventsResult{Items: []v1.Event{
		{Reason: "Unhealthy", Message: "Readiness probe failed: HTTP 503 " + canary},
		{Reason: "UnknownReason", Message: canary, Source: v1.EventSource{Component: "!" + canary}},
		{Reason: "FailedScheduling", Message: "Insufficient memory " + canary},
	}}
	now := time.Now()
	text := Format(Project(pod, events, now))
	if strings.Contains(text, canary) || text != Format(Project(pod, events, now)) {
		t.Fatal("unsafe or unstable output")
	}
	for _, expected := range []string{"0/6 nodes available", "Scheduling failed (memory)", "Readiness probe failed (HTTP 503)",
		"<details omitted by security policy>", "PersistentVolumeClaim", "volume-1 /safe (rw)", "http-get 8080 /ready",
		"registry/image:tag", imageBackoff, protectedSource, configRef, redacted} {
		if !strings.Contains(text, expected) {
			t.Errorf("missing %s", expected)
		}
	}
	if strings.Count(text, imageBackoff) != 2 {
		t.Error("init container projection missing")
	}
	if !strings.Contains(Format(Project(pod, EventsResult{}, now)), "<none>") {
		t.Error("missing empty events placeholder")
	}
	if !strings.Contains(Format(Project(pod, EventsResult{Unavailable: true}, now)), "<events unavailable>") {
		t.Error("missing unavailable events placeholder")
	}
}

type eventPages struct {
	core.EventInterface
	pages    []*v1.EventList
	calls    int
	deadline time.Time
	t        *testing.T
}

//nolint:gocritic // The client-go EventInterface requires ListOptions by value.
func (pages *eventPages) List(ctx context.Context, options metav1.ListOptions) (*v1.EventList, error) {
	deadline, ok := ctx.Deadline()
	if pages.calls == 0 {
		pages.deadline = deadline
	}
	if !ok || deadline != pages.deadline || time.Until(deadline) > 3*time.Second || options.Limit != 100 ||
		options.FieldSelector != "involvedObject.uid=pod-uid" || (pages.calls > 0 && options.Continue != "next") {
		pages.t.Error("invalid pagination")
	}
	pages.calls++
	if pages.calls > len(pages.pages) {
		return nil, context.DeadlineExceeded
	}
	return pages.pages[pages.calls-1], nil
}

func TestEventPages(t *testing.T) {
	pod := sensitivePod()
	obj := v1.ObjectReference{Kind: "Pod", UID: pod.UID, Name: pod.Name, Namespace: pod.Namespace}
	next := &v1.EventList{ListMeta: metav1.ListMeta{Continue: "next"}}
	for index := 0; index < 4; index++ {
		wrong := obj
		switch index {
		case 0:
			wrong.UID = ""
		case 1:
			wrong.Name = ""
		case 2:
			wrong.Kind = ""
		case 3:
			wrong.Namespace = ""
		}
		next.Items = append(next.Items, v1.Event{InvolvedObject: wrong, LastTimestamp: metav1.Now()})
	}
	for index := 0; index < maxEvents; index++ {
		next.Items = append(next.Items, v1.Event{InvolvedObject: obj})
	}
	latest := &v1.EventList{Items: []v1.Event{{InvolvedObject: obj, ObjectMeta: metav1.ObjectMeta{Name: "latest"}, LastTimestamp: metav1.NewTime(time.Unix(1, 0))}}}
	for _, entry := range []struct {
		pages                              []*v1.EventList
		calls                              int
		unavailable, incomplete, truncated bool
	}{
		{nil, 1, true, false, false},
		{[]*v1.EventList{next}, 2, false, true, false},
		{[]*v1.EventList{next, next, next, next, next, latest}, 5, false, true, false},
		{[]*v1.EventList{next, latest}, 2, false, false, true},
	} {
		pages := &eventPages{pages: entry.pages, t: t}
		result := LoadEvents(t.Context(), pages, pod)
		if pages.calls != entry.calls || result.Unavailable != entry.unavailable || result.Incomplete != entry.incomplete || result.Truncated != entry.truncated {
			t.Errorf("unexpected flags after %d calls", pages.calls)
		}
		if entry.truncated && (len(result.Items) != maxEvents || result.Items[maxEvents-1].Name != "latest") {
			t.Error("lost newest event")
		}
	}
}

func TestEventOrdering(t *testing.T) {
	stamp := func(index int64) metav1.Time { return metav1.NewTime(time.Unix(index, 0)) }
	event := &v1.Event{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: stamp(1)}, FirstTimestamp: stamp(2), EventTime: metav1.NewMicroTime(stamp(3).Time),
		LastTimestamp: stamp(4), Series: &v1.EventSeries{LastObservedTime: metav1.NewMicroTime(stamp(5).Time), Count: 7}, Count: 4}
	for index, clear := range []func(){
		func() { event.Series = nil }, func() { event.LastTimestamp = metav1.Time{} }, func() { event.EventTime = metav1.MicroTime{} },
		func() { event.FirstTimestamp = metav1.Time{} }, func() { event.CreationTimestamp = metav1.Time{} },
	} {
		row := projectEvent(event, time.Now())
		if !eventTime(event).Equal(stamp(int64(5-index)).Time) || (index == 0 && row.count != 7) || (index != 0 && row.count != 4) {
			t.Error("event precedence")
		}
		clear()
	}
	event.Count = 0
	if row := projectEvent(event, time.Now()); row.age != unknown || row.count != 1 {
		t.Error("missing timestamp")
	}
	event.UID = "b"
	second := &v1.Event{ObjectMeta: metav1.ObjectMeta{UID: "a", Name: "z"}}
	if compareEvents(event, second) <= 0 {
		t.Error("UID order")
	}
	event.UID = second.UID
	if compareEvents(event, second) >= 0 {
		t.Error("name order")
	}
}

func TestIndependentBudgets(t *testing.T) {
	var diag PodDiagnostic
	diag.section("Containers").add("Environment", strings.Repeat("界", bodyBudget))
	diag.events = []eventRow{{summary: "important " + strings.Repeat("界", eventBudget)}}
	text := Format(diag)
	split := strings.Index(text, "\nEvents:")
	if split < 0 || split > 48<<10 || len(text)-split > 16<<10 || !utf8.ValidString(text) ||
		!strings.Contains(text, "important") || strings.Count(text, truncation) != 2 {
		t.Fatal("unsafe truncation or event starvation")
	}
	for budget := 0; budget < 100; budget++ {
		result := truncate(strings.Repeat("界", 100), budget)
		if len(result) > budget || !utf8.ValidString(result) {
			t.Errorf("budget %d", budget)
		}
	}
}
