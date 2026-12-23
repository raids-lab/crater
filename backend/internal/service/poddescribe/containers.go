// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package poddescribe

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	maxPath         = 256
	maxProbePath    = 128
	maxPort         = 65535
	protectedSource = "<from secretRef>"
	configRef       = "<from configMapRef>"
)

var imagePattern = regexp.MustCompile(`^[A-Za-z0-9_:[\]./-]+(?:@[A-Za-z0-9._-]+:[A-Fa-f0-9]+)?$`)
var mountPattern = regexp.MustCompile(`^/[a-zA-Z0-9/_.-]*$`)
var pathPattern = regexp.MustCompile(`^/[a-zA-Z0-9/_.~-]*$`)
var envPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,252}$`)

func imageName(image string) string {
	if _, rest, found := strings.Cut(image, "://"); found {
		image = rest
		if at := strings.LastIndex(strings.SplitN(rest, "/", 2)[0], "@"); at >= 0 {
			image = rest[at+1:]
		}
	}
	return safe(image, len(image) <= maxPath && imagePattern.MatchString(image))
}

func projectContainers(diag *PodDiagnostic, title string, containers []v1.Container,
	statuses []v1.ContainerStatus, aliases map[string]string) {
	byName := make(map[string]*v1.ContainerStatus, len(statuses))
	for index := range statuses {
		byName[statuses[index].Name] = &statuses[index]
	}
	for index := range containers {
		container := &containers[index]
		name := safe(container.Name, len(validation.IsDNS1123Label(container.Name)) == 0)
		part := diag.section(title + " / " + name)
		part.add("Image", imageName(container.Image))
		part.add("ImagePullPolicy", enum(string(container.ImagePullPolicy), "Always", "Never", "IfNotPresent"))
		for _, port := range container.Ports {
			if validPort(port.ContainerPort) {
				part.add("Port", fmt.Sprintf("%d/%s", port.ContainerPort, enum(string(port.Protocol), "TCP", "UDP", "SCTP")))
			}
		}
		if len(container.Command) > 0 {
			part.add("Command", configured(len(container.Command)))
		}
		if len(container.Args) > 0 {
			part.add("Args", configured(len(container.Args)))
		}
		if status := byName[container.Name]; status != nil {
			part.add("Ready", strconv.FormatBool(status.Ready))
			part.add("Restart Count", fmt.Sprint(status.RestartCount))
			projectState(part, "State", &status.State)
			projectState(part, "Last State", &status.LastTerminationState)
		}
		resources(part, "Limits", container.Resources.Limits)
		resources(part, "Requests", container.Resources.Requests)
		probe(part, "Liveness", container.LivenessProbe)
		probe(part, "Readiness", container.ReadinessProbe)
		probe(part, "Startup", container.StartupProbe)
		environment(part, container)
		for index := range container.VolumeMounts {
			mount(part, &container.VolumeMounts[index], aliases)
		}
	}
}

func configured(count int) string { return fmt.Sprintf("<configured (%d items)>", count) }

func resources(part *section, label string, values v1.ResourceList) {
	for _, key := range slices.Sorted(maps.Keys(values)) {
		quantity := values[key]
		part.add(label+" / "+safe(string(key), len(validation.IsQualifiedName(string(key))) == 0), quantity.String())
	}
}

func mount(part *section, item *v1.VolumeMount, aliases map[string]string) {
	mode := "rw"
	if item.ReadOnly {
		mode = "ro"
	}
	path := item.MountPath
	alias, ok := aliases[item.Name]
	path = safe(path, len(path) <= maxPath && !strings.Contains(path, "..") && mountPattern.MatchString(path))
	part.add("Mounts", fmt.Sprintf("%s %s (%s)", safe(alias, ok), path, mode))
}

func environment(part *section, container *v1.Container) {
	for index := range container.Env {
		variable := &container.Env[index]
		name := safe(variable.Name, envPattern.MatchString(variable.Name))
		part.add("Environment / "+name, envSource(variable.ValueFrom))
	}
	var secrets, configs int
	for _, source := range container.EnvFrom {
		if source.SecretRef != nil {
			secrets++
		}
		if source.ConfigMapRef != nil {
			configs++
		}
	}
	if secrets > 0 {
		part.add("EnvFrom", fmt.Sprintf("%s x%d", protectedSource, secrets))
	}
	if configs > 0 {
		part.add("EnvFrom", fmt.Sprintf("%s x%d", configRef, configs))
	}
}

func envSource(source *v1.EnvVarSource) string {
	if source == nil {
		return redacted
	}
	switch {
	case source.SecretKeyRef != nil:
		return protectedSource
	case source.ConfigMapKeyRef != nil:
		return configRef
	case source.FieldRef != nil:
		return "<from fieldRef>"
	case source.ResourceFieldRef != nil:
		return "<from resourceFieldRef>"
	}
	return redacted
}

var waitingSummary = map[string]string{
	"ImagePullBackOff": imageBackoff, "CrashLoopBackOff": restartBackoff, "CreateContainerConfigError": "Container configuration error",
	"ErrImagePull": "Image pull failed", "ContainerCreating": "Creating container", "CreateContainerError": "Container creation failed",
}

func projectState(part *section, label string, state *v1.ContainerState) {
	switch {
	case state.Waiting != nil:
		part.add(label, "Waiting")
		if reason := state.Waiting.Reason; reason != "" {
			part.add("  Reason", identifier(reason))
			if text, ok := waitingSummary[reason]; ok {
				part.add("  Summary", text)
			}
		}
	case state.Running != nil:
		part.add(label, "Running")
		part.add("  Started", timestamp(state.Running.StartedAt.Time))
	case state.Terminated != nil:
		term := state.Terminated
		part.add(label, "Terminated")
		if term.Reason != "" {
			part.add("  Reason", identifier(term.Reason))
		}
		part.add("  Exit Code", fmt.Sprint(term.ExitCode))
		part.add("  Signal", fmt.Sprint(term.Signal))
		part.add("  Started", timestamp(term.StartedAt.Time))
		part.add("  Finished", timestamp(term.FinishedAt.Time))
	}
}

func validPort(port int32) bool { return port > 0 && port <= maxPort }
func probePort(port intstr.IntOrString) string {
	if port.Type == intstr.String {
		return safe(port.StrVal, len(validation.IsValidPortName(port.StrVal)) == 0)
	}
	return safe(fmt.Sprint(port.IntVal), validPort(port.IntVal))
}

func probe(part *section, label string, item *v1.Probe) {
	if item == nil {
		return
	}
	var text string
	switch {
	case item.HTTPGet != nil:
		path, _, _ := strings.Cut(item.HTTPGet.Path, "?")
		path, _, _ = strings.Cut(path, "#")
		text = "http-get " + probePort(item.HTTPGet.Port) + " " + safe(path, len(path) <= maxProbePath && pathPattern.MatchString(path))
	case item.TCPSocket != nil:
		text = "tcp-socket " + probePort(item.TCPSocket.Port)
	case item.GRPC != nil:
		text = "grpc " + safe(fmt.Sprint(item.GRPC.Port), validPort(item.GRPC.Port))
	case item.Exec != nil:
		text = "exec"
	default:
		return
	}
	part.add(label, fmt.Sprintf("%s delay=%ds timeout=%ds period=%ds success=%d failure=%d", text, item.InitialDelaySeconds,
		item.TimeoutSeconds, item.PeriodSeconds, item.SuccessThreshold, item.FailureThreshold))
}
