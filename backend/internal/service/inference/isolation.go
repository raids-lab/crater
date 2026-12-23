package inference

import (
	"context"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/raids-lab/crater/internal/kthena"

	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	RouterPolicy = "crater-inference-router"
	EnginePolicy = "crater-inference-engine"
)

// The Helm release installs ingress policies for both hops. A missing prerequisite closes the gateway.
func checkIsolation(ctx context.Context, kube kubernetes.Interface, namespace string) error {
	if kube == nil {
		return bizerr.Conflict.ResourceStatusError.New("inference network isolation is unavailable")
	}
	for _, target := range []struct{ namespace, name string }{{RouterNamespace, RouterPolicy}, {namespace, EnginePolicy}} {
		policy, err := kube.NetworkingV1().NetworkPolicies(target.namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err != nil {
			return bizerr.Conflict.ResourceStatusError.Wrap(err, "inference network policy is unavailable: "+target.name)
		}
		if !protectsInferencePort(policy, namespace) {
			return bizerr.Conflict.ResourceStatusError.New("invalid inference ingress policy: " + target.name)
		}
	}
	return nil
}

func protectsInferencePort(policy *netv1.NetworkPolicy, jobNS string) bool {
	router := policy.Name == RouterPolicy
	targetKey, targetValue := kthena.ManagedByLabel, kthena.ManagedByValue
	peerKey, peerValue := "app.kubernetes.io/component", RouterService
	if router {
		targetKey, targetValue, peerKey, peerValue = peerKey, peerValue, "app", "crater-backend"
	}
	if policy.DeletionTimestamp != nil || !slices.Contains(policy.Spec.PolicyTypes, netv1.PolicyTypeIngress) ||
		!singleLabel(&policy.Spec.PodSelector, targetKey, targetValue) {
		return false
	}
	allowed := false
	for _, rule := range policy.Spec.Ingress {
		if len(rule.Ports) == 0 {
			return false
		}
		for _, port := range rule.Ports {
			if port.Port == nil || port.Port.Type != intstr.String {
				return false
			}
			if router && (port.Port.StrVal == "webhook" || port.Port.StrVal == "metrics") {
				continue
			}
			if port.Port.StrVal != "http" || !trustedSources(rule.From, peerKey, peerValue, jobNS, router) {
				return false
			}
			allowed = true
		}
	}
	return allowed
}
func singleLabel(selector *metav1.LabelSelector, key, value string) bool {
	return selector != nil && len(selector.MatchExpressions) == 0 && len(selector.MatchLabels) == 1 && selector.MatchLabels[key] == value
}

func trustedSources(peers []netv1.NetworkPolicyPeer, key, value, jobNS string, router bool) bool {
	if len(peers) == 0 {
		return false
	}
	for i := range peers {
		p := &peers[i]
		if !singleLabel(p.PodSelector, key, value) || p.NamespaceSelector == nil {
			return false
		}
		ns := p.NamespaceSelector.MatchLabels[corev1.LabelMetadataName]
		if ns == "" || ns == jobNS || !singleLabel(p.NamespaceSelector, corev1.LabelMetadataName, ns) ||
			(!router && ns != RouterNamespace) {
			return false
		}
	}
	return true
}
