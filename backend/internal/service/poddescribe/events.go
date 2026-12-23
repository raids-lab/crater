// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package poddescribe

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
)

const (
	eventTimeout   = 3 * time.Second
	pageLimit      = 100
	maxPages       = 5
	maxEvents      = 50
	imageBackoff   = "Back-off pulling container image"
	restartBackoff = "Back-off restarting failed container"
)

type EventsResult struct {
	Items                              []v1.Event
	Unavailable, Incomplete, Truncated bool
}

func LoadEvents(ctx context.Context, events core.EventInterface, pod *v1.Pod) EventsResult {
	eventsCtx, cancel := context.WithTimeout(ctx, eventTimeout)
	defer cancel()
	options := metav1.ListOptions{Limit: pageLimit, FieldSelector: fields.OneTermEqualSelector("involvedObject.uid", string(pod.UID)).String()}
	var result EventsResult
	for page := 0; page < maxPages; page++ {
		list, err := events.List(eventsCtx, options)
		if err != nil {
			result.Unavailable = page == 0
			break
		}
		for index := range list.Items {
			event := &list.Items[index]
			obj := &event.InvolvedObject
			if obj.UID == pod.UID && obj.Kind == "Pod" && obj.Name == pod.Name && obj.Namespace == pod.Namespace {
				result.Items = append(result.Items, *event)
			}
		}
		options.Continue = list.Continue
		if options.Continue == "" {
			break
		}
	}
	result.Incomplete = options.Continue != ""
	sort.SliceStable(result.Items, func(left, right int) bool {
		return compareEvents(&result.Items[left], &result.Items[right]) < 0
	})
	if len(result.Items) > maxEvents {
		result.Truncated = !result.Incomplete
		result.Items = result.Items[len(result.Items)-maxEvents:]
	}
	return result
}

func compareEvents(left, right *v1.Event) int {
	if order := eventTime(left).Compare(eventTime(right)); order != 0 {
		return order
	}
	if left.UID != right.UID {
		return strings.Compare(string(left.UID), string(right.UID))
	}
	return strings.Compare(left.Name, right.Name)
}

func eventTime(event *v1.Event) time.Time {
	if event.Series != nil && !event.Series.LastObservedTime.IsZero() {
		return event.Series.LastObservedTime.Time
	}
	for _, stamp := range []time.Time{event.LastTimestamp.Time, event.EventTime.Time,
		event.FirstTimestamp.Time, event.CreationTimestamp.Time} {
		if !stamp.IsZero() {
			return stamp
		}
	}
	return time.Time{}
}

func projectEvent(event *v1.Event, now time.Time) eventRow {
	count := max(event.Count, 1)
	if event.Series != nil && event.Series.Count > 0 {
		count = event.Series.Count
	}
	from := event.Source.Component
	if from == "" {
		from = event.ReportingController
	}
	age := unknown
	if stamp := eventTime(event); !stamp.IsZero() {
		age = max(now.Sub(stamp), 0).Truncate(time.Second).String()
	}
	return eventRow{identifier(event.Type), identifier(event.Reason), age, identifier(from), count, summary(event.Reason, event.Message)}
}

var eventSummaries = map[string]string{
	"Scheduled": "Pod assigned to scheduled node", "Pulling": "Pulling container image", "Pulled": "Container image pulled",
	"Created": "Container created", "Started": "Container started", "Killing": "Stopping container",
	"FailedMount": "Volume mount or attach failed", "FailedAttachVolume": "Volume mount or attach failed",
	"OOMKilling": "Container killed due to out-of-memory (OOM)", "Evicted": "Pod evicted", "Preempted": "Pod preempted",
	"FailedCreatePodSandBox": "Pod sandbox or network setup failed", "NetworkNotReady": "Pod sandbox or network setup failed",
	"NodeNotReady": "Node is not ready",
}

func summary(reason, raw string) string {
	if text, ok := eventSummaries[reason]; ok {
		return text
	}
	message := strings.ToLower(raw)
	switch reason {
	case "FailedScheduling":
		return schedulingSummary(message, true)
	case "Unhealthy", "ProbeWarning":
		return probeSummary(message)
	case "BackOff":
		switch {
		case strings.Contains(message, "pulling image"), strings.Contains(message, "pulling container image"):
			return imageBackoff
		case strings.Contains(message, "restarting failed container"):
			return restartBackoff
		}
		return "Container or image back-off"
	case "Failed":
		switch {
		case strings.Contains(message, "pull image"), strings.Contains(message, "imagepull"):
			return "Image pull failed"
		case strings.Contains(message, "start container"):
			return "Container start failed"
		}
		return "Container operation failed"
	}
	return "<details omitted by security policy>"
}

var nodeCount = regexp.MustCompile(`^0/([1-9]\d{0,5}) nodes (?:are )?available`)
var probeCode = regexp.MustCompile(`\b(?:statuscode:|status code:|http)\s*([1-5]\d{2})\b`)
var gpuResource = regexp.MustCompile(`\b(?:[a-z0-9.-]+/)?gpu\b`)

func schedulingSummary(message string, event bool) string {
	message = strings.ToLower(message)
	var reasons []string
	for _, category := range []string{"cpu", "memory", "vgpu", "taint", "affinity", "node selector", "volume"} {
		if strings.Contains(message, category) {
			reasons = append(reasons, category)
		}
	}
	if gpuResource.MatchString(message) {
		reasons = append(reasons, "gpu")
	}
	if len(reasons) == 0 {
		if event {
			return "Scheduling failed: insufficient resources or scheduling constraints"
		}
		return "Unschedulable: pod scheduling constraints not satisfied"
	}
	prefix := "Unschedulable"
	if event {
		prefix = "Scheduling failed"
	}
	if match := nodeCount.FindStringSubmatch(message); match != nil {
		prefix += ": 0/" + match[1] + " nodes available"
	}
	return fmt.Sprintf("%s (%s)", prefix, strings.Join(reasons, ", "))
}

func probeSummary(message string) string {
	title := "Container"
	for _, kind := range []string{"Readiness", "Liveness", "Startup"} {
		if strings.Contains(message, strings.ToLower(kind)+" probe") {
			title = kind
			break
		}
	}
	text := title + " probe failed"
	switch {
	case probeCode.MatchString(message):
		return text + " (HTTP " + probeCode.FindStringSubmatch(message)[1] + ")"
	case strings.Contains(message, "timeout"), strings.Contains(message, "timed out"), strings.Contains(message, "deadline exceeded"):
		return text + " (timeout)"
	case strings.Contains(message, "connection refused"):
		return text + " (connection refused)"
	}
	return text
}
