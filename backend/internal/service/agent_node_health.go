package service

import (
	"context"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/monitor"
)

type AgentNodeHealth struct {
	NodeName          string               `json:"nodeName"`
	Source            string               `json:"source"`
	ObservedAt        time.Time            `json:"observedAt"`
	Ready             bool                 `json:"ready"`
	Schedulable       bool                 `json:"schedulable"`
	AcceleratorHealth string               `json:"acceleratorHealth"`
	Conditions        []AgentNodeCondition `json:"conditions"`
	Warnings          []AgentNodeWarning   `json:"warnings,omitempty"`
	WarningsStatus    string               `json:"warningsStatus"`
	Truncated         bool                 `json:"truncated"`
}

type AgentNodeCondition struct {
	Type           string    `json:"type"`
	Status         string    `json:"status"`
	LastTransition time.Time `json:"lastTransition"`
}

type AgentNodeWarning struct {
	Reason string `json:"reason"`
	Count  int32  `json:"count"`
}

func (s *AgentPlatformReadService) GetNodeHealth(ctx context.Context, identity AgentIdentity, name string) (*AgentNodeHealth, error) {
	node, err := s.kubeClient.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "node health data unavailable")
	}
	result := &AgentNodeHealth{
		NodeName: node.Name, Source: "Kubernetes Node and warning events", ObservedAt: time.Now(),
		Ready: agentNodeReady(node), Schedulable: !node.Spec.Unschedulable, AcceleratorHealth: "unknown",
		Conditions: make([]AgentNodeCondition, 0, len(node.Status.Conditions)), WarningsStatus: "restricted",
	}
	for _, c := range node.Status.Conditions {
		result.Conditions = append(result.Conditions, AgentNodeCondition{
			Type: string(c.Type), Status: string(c.Status), LastTransition: c.LastTransitionTime.Time,
		})
	}
	if identity != AgentIdentityAdmin {
		return result, nil
	}
	const maxWarnings = 10
	events, err := s.kubeClient.CoreV1().Events("").List(ctx, metav1.ListOptions{
		FieldSelector: fields.Set{"involvedObject.kind": "Node", "involvedObject.uid": string(node.UID), "type": "Warning"}.AsSelector().String(),
		Limit:         10,
	})
	if err != nil {
		result.WarningsStatus = agentEvidenceUnavailable
		return result, nil
	}
	result.WarningsStatus = AgentEvidenceAvailable
	result.Truncated = events.Continue != "" || len(events.Items) > maxWarnings
	for i := range events.Items[:min(maxWarnings, len(events.Items))] {
		event := &events.Items[i]
		result.Warnings = append(result.Warnings, AgentNodeWarning{Reason: event.Reason, Count: event.Count})
	}
	return result, nil
}

type AgentNodeNetworkMetrics struct {
	NodeName string               `json:"nodeName"`
	Source   string               `json:"source"`
	Status   string               `json:"status"`
	Trend    *monitor.MetricTrend `json:"trend,omitempty"`
}

func (s *AgentPlatformReadService) GetNodeNetworkMetrics(
	ctx context.Context, source monitor.PrometheusInterface, name string, window time.Duration,
) (*AgentNodeNetworkMetrics, error) {
	result := &AgentNodeNetworkMetrics{NodeName: name, Source: "Prometheus", Status: agentEvidenceUnavailable}
	if source == nil || s.kubeClient == nil {
		return result, nil
	}
	node, err := s.kubeClient.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "node monitoring data unavailable")
	}
	addresses := []string{node.Name}
	for _, address := range node.Status.Addresses {
		if address.Type == v1.NodeInternalIP || address.Type == v1.NodeHostName {
			addresses = append(addresses, address.Address)
		}
	}
	to := time.Now()
	from := to.Add(-window)
	if node.CreationTimestamp.After(from) {
		from = node.CreationTimestamp.Time
	}
	trend, err := source.QueryNodeNetworkTrends(ctx, addresses, from, to)
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "node monitoring query failed")
	}
	result.Trend, result.Status = trend, trend.Status
	return result, nil
}
