// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package poddescribe

import (
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/raids-lab/crater/internal/service/workload"
)

const (
	unknown       = "Unknown"
	redacted      = "<redacted>"
	queueKey      = "scheduling.volcano.sh/queue-name"
	restartKey    = "crater.raids.io/restarted-at"
	unschedulable = "Unschedulable"
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func safe(value string, allowed bool) string {
	if !allowed {
		return redacted
	}
	return value
}
func identifier(value string) string { return safe(value, idPattern.MatchString(value)) }
func enum(value string, options ...string) string {
	return safe(value, slices.Contains(options, value))
}
func dns(value string) string { return safe(value, len(validation.IsDNS1123Subdomain(value)) == 0) }
func timestamp(value time.Time) string {
	if value.IsZero() {
		return unknown
	}
	return value.UTC().Format(time.RFC3339)
}

func Project(pod *v1.Pod, events EventsResult, fetchedAt time.Time) PodDiagnostic {
	var diag PodDiagnostic
	projectHeader(diag.section(""), pod)
	projectMetadata(&diag, pod)
	aliases := projectVolumes(diag.section("Volumes"), pod.Spec.Volumes)
	projectContainers(&diag, "Init Containers", pod.Spec.InitContainers, pod.Status.InitContainerStatuses, aliases)
	projectContainers(&diag, "Containers", pod.Spec.Containers, pod.Status.ContainerStatuses, aliases)
	projectScheduling(&diag, pod)
	diag.eventsUnavailable = events.Unavailable
	for index := range events.Items {
		diag.events = append(diag.events, projectEvent(&events.Items[index], fetchedAt))
	}
	return diag
}

func projectHeader(header *section, pod *v1.Pod) {
	header.add("Name", dns(pod.Name))
	header.add("Namespace", safe(pod.Namespace, len(validation.IsDNS1123Label(pod.Namespace)) == 0))
	header.add("Pod UID", identifier(string(pod.UID)))
	phase := enum(string(pod.Status.Phase), "Pending", "Running", "Succeeded", "Failed", unknown)
	if pod.DeletionTimestamp != nil {
		phase += " (Terminating)"
		header.add("Deletion Timestamp", timestamp(pod.DeletionTimestamp.Time))
	}
	header.add("Status", phase)
	if pod.Status.Reason != "" {
		header.add("Status Reason", identifier(pod.Status.Reason))
	}
	if pod.Status.Reason == unschedulable {
		header.add("Summary", schedulingSummary(pod.Status.Message, false))
	}
	if pod.Spec.NodeName != "" {
		header.add("Node", dns(pod.Spec.NodeName))
	}
	if addr, err := netip.ParseAddr(pod.Status.PodIP); err == nil && addr.Zone() == "" {
		header.add("Pod IP", addr.String())
	}
	if pod.Status.StartTime != nil {
		header.add("Start Time", timestamp(pod.Status.StartTime.Time))
	}
	if pod.Status.QOSClass != "" {
		header.add("QoS Class", enum(string(pod.Status.QOSClass), "Guaranteed", "Burstable", "BestEffort"))
	}
	owner := metav1.GetControllerOf(pod)
	if owner != nil && owner.Kind == "ReplicaSet" && owner.APIVersion == apps.SchemeGroupVersion.String() {
		header.add("Controlled By", "ReplicaSet/"+dns(owner.Name))
	}
}

func projectMetadata(diag *PodDiagnostic, pod *v1.Pod) {
	labels := diag.section("Labels")
	for _, key := range []string{workload.ManagedBy, workload.Name, workload.Instance, workload.Queue, apps.DefaultDeploymentUniqueLabelKey} {
		if value, ok := pod.Labels[key]; ok {
			labels.add(key, safe(value, len(validation.IsValidLabelValue(value)) == 0))
		}
	}
	annotations := diag.section("Annotations")
	if value, ok := pod.Annotations[queueKey]; ok {
		annotations.add(queueKey, safe(value, value != "" && len(validation.IsValidLabelValue(value)) == 0))
	}
	if value, ok := pod.Annotations[restartKey]; ok {
		at, err := time.Parse(time.RFC3339Nano, value)
		annotations.add(restartKey, safe(timestamp(at), err == nil))
	}
}

func projectScheduling(diag *PodDiagnostic, pod *v1.Pod) {
	conditions := diag.section("Conditions")
	for index := range pod.Status.Conditions {
		condition := &pod.Status.Conditions[index]
		text := enum(string(condition.Status), "True", "False", unknown) + "  " + timestamp(condition.LastTransitionTime.Time)
		if condition.Reason != "" {
			text += "  " + identifier(condition.Reason)
		}
		if condition.Type == v1.PodScheduled && condition.Status == v1.ConditionFalse && condition.Reason == unschedulable {
			text += "  " + schedulingSummary(condition.Message, false)
		}
		conditions.add(identifier(string(condition.Type)), text)
	}
	selectors := diag.section("Node-Selectors")
	for _, key := range slices.Sorted(maps.Keys(pod.Spec.NodeSelector)) {
		value := "<configured>"
		if key == v1.LabelArchStable {
			value = enum(pod.Spec.NodeSelector[key], "amd64", "arm64")
		}
		selectors.add(safe(key, len(validation.IsQualifiedName(key)) == 0), value)
	}
	tolerations := diag.section("Tolerations")
	for _, item := range pod.Spec.Tolerations {
		key := safe(item.Key, len(validation.IsQualifiedName(item.Key)) == 0)
		tolerations.add("Toleration", key+":"+enum(string(item.Effect), "NoSchedule", "PreferNoSchedule", "NoExecute", ""))
	}
}

func projectVolumes(part *section, volumes []v1.Volume) map[string]string {
	sources := make(map[string]*v1.VolumeSource, len(volumes))
	for index := range volumes {
		sources[volumes[index].Name] = &volumes[index].VolumeSource
	}
	aliases := make(map[string]string, len(sources))
	for index, name := range slices.Sorted(maps.Keys(sources)) {
		alias := fmt.Sprintf("volume-%d", index+1)
		aliases[name] = alias
		part.add(alias, volumeType(sources[name]))
	}
	return aliases
}

func volumeType(source *v1.VolumeSource) string {
	switch {
	case source.EmptyDir != nil:
		text := "EmptyDir"
		if medium := source.EmptyDir.Medium; medium != "" {
			text += " medium=" + enum(string(medium), "Memory", "HugePages")
		}
		if size := source.EmptyDir.SizeLimit; size != nil {
			text += " sizeLimit=" + size.String()
		}
		return text
	case source.PersistentVolumeClaim != nil:
		return "PersistentVolumeClaim"
	case source.ConfigMap != nil:
		return "ConfigMap"
	case source.Secret != nil:
		return "Secret"
	case source.Projected != nil:
		return "Projected"
	case source.DownwardAPI != nil:
		return "DownwardAPI"
	case source.HostPath != nil:
		return "HostPath"
	case source.CSI != nil:
		return "CSI"
	default:
		return "Other"
	}
}
