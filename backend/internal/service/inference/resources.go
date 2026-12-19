package inference

import (
	"context"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/service"
)

func (s *Service) observeServingGroups(ctx context.Context, hasDeployments bool) map[types.UID][]*scheduling.PodGroup {
	var groups scheduling.PodGroupList
	if hasDeployments {
		if err := s.reader().List(ctx, &groups, client.InNamespace(s.namespace)); err != nil && !kthena.APIAbsent(err) {
			klog.ErrorS(err, "read deployment scheduling groups")
			return nil
		}
	}
	return kthena.ServingPodGroups(groups.Items)
}

// observeResourcesAndDiagnostics uses the same admitted and allocated resource
// accounting as the scheduler and quota service.
func (s *Service) observeResourcesAndDiagnostics(
	response *KthenaServiceResp, obj *unstructured.Unstructured, pods []*corev1.Pod, groups []*scheduling.PodGroup, available bool,
) {
	var admitted corev1.ResourceList
	if available {
		admitted = service.ServingAdmittedResources(obj, response.InstanceResources, groups)
		response.Admitted = len(admitted) != 0
	}
	response.QuotaResources, response.AllocatedResources = service.ServingResources(admitted, pods)
	if !available {
		response.QuotaResources = nil
	} else if !response.Admitted && len(response.AllocatedResources) == 0 {
		s.addSchedulingDiagnostics(response, obj, groups)
	}

	for _, pod := range response.RuntimePods {
		level := kthenaDiagnosticLevelWarning
		if pod.Stage == runtimePodFailed {
			level = "error"
		}
		response.addDiagnostic(level, pod.Reason, pod.Message)
	}
}

func (s *Service) addSchedulingDiagnostics(
	response *KthenaServiceResp, obj *unstructured.Unstructured, groups []*scheduling.PodGroup,
) {
	now := time.Now()
	for _, group := range groups {
		if !kthena.IsDesiredPodGroup(obj, group) {
			continue
		}
		if group.UID != "" {
			warning, err := s.queueWarnings.Latest(string(group.UID), group.Name, now)
			if err == nil && warning != nil {
				response.addDiagnostic(kthenaDiagnosticLevelWarning, warning.Reason, warning.Message)
				continue
			}
		}
		for _, condition := range group.Status.Conditions {
			if condition.Status == corev1.ConditionTrue && condition.Type == scheduling.PodGroupUnschedulableType {
				response.addDiagnostic(kthenaDiagnosticLevelWarning, condition.Reason, condition.Message)
			}
		}
	}
}

func (response *KthenaServiceResp) addDiagnostic(level, reason, message string) {
	const maxDiagnostics, maxMessageRunes = 8, 400
	if reason == "" || len(response.Diagnostics) >= maxDiagnostics {
		return
	}
	message = strings.TrimSpace(message)
	if runes := []rune(message); len(runes) > maxMessageRunes {
		message = string(runes[:maxMessageRunes]) + "…"
	}
	item := KthenaDiagnostic{Level: level, Reason: reason, Message: message}
	if !slices.Contains(response.Diagnostics, item) {
		response.Diagnostics = append(response.Diagnostics, item)
	}
}
