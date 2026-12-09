package reservation

import (
	"fmt"
	"strings"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func ownedPod(p core.Pod, n core.Node, namespace string) bool {
	if p.Namespace != namespace || p.Spec.NodeName != n.Name || p.Labels[NodeLabel] != string(n.UID) ||
		p.Labels["app.kubernetes.io/managed-by"] != ManagedBy || p.Labels["app.kubernetes.io/component"] != Component {
		return false
	}
	for _, o := range p.OwnerReferences {
		if o.APIVersion == "v1" && o.Kind == "Node" && o.Name == n.Name && o.UID == n.UID {
			return true
		}
	}
	return false
}

func newPod(cfg Config, n core.Node, deviceResource string, runtimeAPIs []string) core.Pod {
	no, yes, zero, uid := false, true, int64(0), int64(65535)
	return core.Pod{
		TypeMeta: meta.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: meta.ObjectMeta{
			GenerateName: "crater-device-reservation-", Namespace: cfg.Namespace,
			Labels:          map[string]string{"app.kubernetes.io/managed-by": ManagedBy, "app.kubernetes.io/component": Component, NodeLabel: string(n.UID)},
			Annotations:     map[string]string{ResourceAnnotation: deviceResource, APIsAnnotation: strings.Join(runtimeAPIs, ",")},
			OwnerReferences: []meta.OwnerReference{{APIVersion: "v1", Kind: "Node", Name: n.Name, UID: n.UID}},
		},
		Spec: core.PodSpec{
			NodeName: n.Name, RestartPolicy: core.RestartPolicyAlways, DNSPolicy: core.DNSDefault,
			AutomountServiceAccountToken: &no, EnableServiceLinks: &no, TerminationGracePeriodSeconds: &zero,
			ImagePullSecrets: cfg.ImagePullSecrets,
			Tolerations:      []core.Toleration{{Key: BarrierKey, Operator: core.TolerationOpEqual, Value: cfg.Namespace, Effect: core.TaintEffectNoSchedule}},
			Containers: []core.Container{{
				Name: "hold", Image: cfg.Image, ImagePullPolicy: core.PullIfNotPresent,
				Resources: core.ResourceRequirements{
					Requests: core.ResourceList{core.ResourceName(deviceResource): resource.MustParse("1"), core.ResourceCPU: resource.MustParse("1m"), core.ResourceMemory: resource.MustParse("2Mi")},
					Limits:   core.ResourceList{core.ResourceName(deviceResource): resource.MustParse("1"), core.ResourceMemory: resource.MustParse("8Mi")},
				},
				SecurityContext: &core.SecurityContext{
					AllowPrivilegeEscalation: &no, ReadOnlyRootFilesystem: &yes, RunAsNonRoot: &yes, RunAsUser: &uid,
					Capabilities:   &core.Capabilities{Drop: []core.Capability{"ALL"}},
					SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault},
				},
			}},
		},
	}
}

func validateOwned(p core.Pod) error {
	r := core.ResourceName(p.Annotations[ResourceAnnotation])
	if r == "" || len(p.Spec.Containers) != 1 || p.Spec.Containers[0].Name != "hold" || len(p.Spec.InitContainers) != 0 {
		return fmt.Errorf("reservation Pod %s has an unexpected specification", p.Name)
	}
	c := p.Spec.Containers[0]
	for _, resources := range []core.ResourceList{c.Resources.Requests, c.Resources.Limits} {
		q := resources[r]
		if q.Cmp(resource.MustParse("1")) != 0 {
			return fmt.Errorf("reservation Pod %s does not request one %s", p.Name, r)
		}
	}
	return nil
}

func podKey(p core.Pod) string { return p.Namespace + "/" + p.Name }

func terminated(p core.Pod) bool {
	return p.Status.Phase == core.PodFailed || p.Status.Phase == core.PodSucceeded
}
