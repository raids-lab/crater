package deployment

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	policy "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	ingressMode  = "Ingress"
	nodePortMode = "NodePort"
	internalMode = "ClusterIP"
	hashLength   = 8
	dnsLimit     = 63
	Ready        = "Ready"
	Degraded     = "Degraded"
)

type Port struct {
	Name     string `json:"name"`
	Port     int32  `json:"port"`
	Exposure string `json:"exposure" enums:"Ingress,NodePort,ClusterIP"`
}
type Network struct {
	Ports []Port `json:"ports"`
	PDB   bool   `json:"pdb"`
}
type Endpoint struct {
	Port
	Service  string `json:"service"`
	Host     string `json:"host,omitempty"`
	NodePort int32  `json:"nodePort,omitempty"`
}

func (n *Network) validate() error {
	names := map[string]bool{}
	for _, p := range n.Ports {
		if names[p.Name] || len(validation.IsValidPortName(p.Name)) != 0 || p.Port <= 0 || p.Port > maxPort {
			return invalid("Use unique port names and ports from 1 to 65535")
		}
		if p.Exposure != ingressMode && p.Exposure != nodePortMode && p.Exposure != internalMode {
			return invalid("Invalid port exposure type")
		}
		names[p.Name] = true
	}
	return nil
}

type children struct {
	objects   map[string]client.Object
	endpoints []Endpoint
}

func childName(prefix, name, hash string) string {
	size := dnsLimit - len(prefix) - hashLength - 2
	return prefix + "-" + strings.TrimRight(name[:min(size, len(name))], "-") + "-" + hash[:hashLength]
}

func desired(d *apps.Deployment) (children, error) {
	result := children{objects: map[string]client.Object{}, endpoints: []Endpoint{}}
	network, err := readNetwork(d)
	if err != nil {
		return result, err
	}
	selector := map[string]string{workload.Instance: d.Labels[workload.Instance]}
	metaFor := func(prefix, key string) metav1.ObjectMeta {
		hash := digest(d, key)
		owner := metav1.NewControllerRef(d, apps.SchemeGroupVersion.WithKind("Deployment"))
		return metav1.ObjectMeta{Namespace: d.Namespace, Name: childName(prefix, d.Name, hash), Labels: maps.Clone(d.Labels),
			OwnerReferences: []metav1.OwnerReference{*owner}}
	}
	for _, p := range network.Ports {
		obj := &v1.Service{ObjectMeta: metaFor("cs", p.Name)}
		obj.Spec = v1.ServiceSpec{Selector: maps.Clone(selector), Type: v1.ServiceTypeClusterIP, SessionAffinity: v1.ServiceAffinityNone,
			Ports: []v1.ServicePort{{Name: p.Name, Port: p.Port, Protocol: v1.ProtocolTCP, TargetPort: intstr.FromInt32(p.Port)}}}
		ep := Endpoint{Port: p, Service: obj.Name}
		switch p.Exposure {
		case nodePortMode:
			obj.Spec.Type = v1.ServiceTypeNodePort
			obj.Spec.ExternalTrafficPolicy = v1.ServiceExternalTrafficPolicyCluster
		case ingressMode:
			ep.Host = "cs-" + digest(d, p.Name)[:instanceLength] + "." + config.GetConfig().Host
			metadata := metaFor("ci", p.Name)
			ing := ingress(&metadata, &ep)
			result.objects[ing.Name] = ing
		}
		result.objects[obj.Name] = obj
		result.endpoints = append(result.endpoints, ep)
	}
	if network.PDB && replicas(d) >= 2 {
		pdb := &policy.PodDisruptionBudget{ObjectMeta: metaFor("cpdb", "pdb"), Spec: policy.PodDisruptionBudgetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: selector}, MinAvailable: ptr.To(intstr.FromInt32(1))}}
		result.objects[pdb.Name] = pdb
	}
	return result, nil
}

func readNetwork(d *apps.Deployment) (Network, error) {
	var n Network
	if raw := d.Annotations[networkKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			return n, err
		}
	}
	err := n.validate()
	return n, err
}
func digest(d *apps.Deployment, key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(workload.DeploymentKey(d)+"/"+key)))
}
func ingress(metadata *metav1.ObjectMeta, ep *Endpoint) *net.Ingress {
	backend := net.IngressBackend{Service: &net.IngressServiceBackend{Name: ep.Service,
		Port: net.ServiceBackendPort{Number: ep.Port.Port}}}
	rule := net.IngressRule{Host: ep.Host, IngressRuleValue: net.IngressRuleValue{HTTP: &net.HTTPIngressRuleValue{
		Paths: []net.HTTPIngressPath{{Path: "/", PathType: ptr.To(net.PathTypePrefix), Backend: backend}}}}}
	tls := net.IngressTLS{Hosts: []string{ep.Host}, SecretName: config.GetConfig().Secrets.TLSForwardSecretName}
	return &net.Ingress{ObjectMeta: *metadata, Spec: net.IngressSpec{
		IngressClassName: ptr.To("nginx"),
		Rules:            []net.IngressRule{rule},
		TLS:              []net.IngressTLS{tls},
	}}
}

// Compare only desired labels and specs. Preserve resourceVersion, status,
// server allocations and metadata unrelated to the service controller.
func merge(current, want client.Object) bool {
	before := current.DeepCopyObject()
	current.SetLabels(want.GetLabels())
	switch obj := current.(type) {
	case *v1.Service:
		spec := want.(*v1.Service).Spec
		spec.ClusterIP, spec.ClusterIPs = obj.Spec.ClusterIP, obj.Spec.ClusterIPs
		spec.IPFamilies, spec.IPFamilyPolicy = obj.Spec.IPFamilies, obj.Spec.IPFamilyPolicy
		spec.InternalTrafficPolicy = obj.Spec.InternalTrafficPolicy
		spec.TrafficDistribution = obj.Spec.TrafficDistribution
		if spec.Type == v1.ServiceTypeNodePort && len(obj.Spec.Ports) > 0 {
			spec.Ports[0].NodePort = obj.Spec.Ports[0].NodePort
		}
		obj.Spec = spec
	case *net.Ingress:
		spec := want.(*net.Ingress).Spec
		spec.IngressClassName = obj.Spec.IngressClassName
		obj.Spec = spec
	case *policy.PodDisruptionBudget:
		obj.Spec = want.(*policy.PodDisruptionBudget).Spec
	}
	return !equality.Semantic.DeepEqual(before, current)
}

// Only these diagnostics can be returned to a tenant. API errors stay internal.
type childProblem string

func (p childProblem) Error() string { return string(p) }

func syncChild(ctx context.Context, s workload.Store, d *apps.Deployment, want client.Object, apply bool) (client.Object, error) {
	current := want.DeepCopyObject().(client.Object)
	err := s.Reader.Get(ctx, client.ObjectKeyFromObject(want), current)
	if apierrors.IsNotFound(err) {
		if !apply {
			return nil, childProblem(fmt.Sprintf("missing child %s", want.GetName()))
		}
		return want, s.Writer.Create(ctx, want)
	}
	if err != nil {
		return nil, err
	}
	if !metav1.IsControlledBy(current, d) {
		return nil, childProblem(fmt.Sprintf("owner mismatch for %s", want.GetName()))
	}
	if current.GetDeletionTimestamp() != nil {
		return nil, childProblem(fmt.Sprintf("child %s is being deleted", want.GetName()))
	}
	if merge(current, want) {
		if !apply {
			return nil, childProblem(fmt.Sprintf("configuration drift on %s", want.GetName()))
		}
		return current, s.Writer.Update(ctx, current)
	}
	return current, nil
}

func prune(ctx context.Context, s workload.Store, d *apps.Deployment, plan children, apply bool) error {
	lists := []client.ObjectList{&v1.ServiceList{}, &net.IngressList{}, &policy.PodDisruptionBudgetList{}}
	for _, list := range lists {
		if err := s.Reader.List(ctx, list, client.InNamespace(d.Namespace),
			client.MatchingLabels{workload.Instance: d.Labels[workload.Instance]}); err != nil {
			return err
		}
		objects, err := meta.ExtractList(list)
		if err != nil {
			return err
		}
		for _, raw := range objects {
			obj := raw.(client.Object)
			if plan.objects[obj.GetName()] != nil || !metav1.IsControlledBy(obj, d) || obj.GetDeletionTimestamp() != nil {
				continue
			}
			if !apply {
				return childProblem(fmt.Sprintf("obsolete child %s", obj.GetName()))
			}
			uid := obj.GetUID()
			if err := s.Writer.Delete(ctx, obj, client.Preconditions{UID: &uid}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}

func SyncChildren(ctx context.Context, s workload.Store, d *apps.Deployment, apply bool) ([]Endpoint, error) {
	plan, err := desired(d)
	if err != nil {
		return nil, err
	}
	for _, want := range plan.objects {
		obj, err := syncChild(ctx, s, d, want, apply)
		if err != nil {
			return nil, err
		}
		if svc, ok := obj.(*v1.Service); ok && svc.Spec.Type == v1.ServiceTypeNodePort && !apply {
			host, err := nodeIP(ctx, s.Reader)
			if err != nil {
				return nil, err
			}
			for i := range plan.endpoints {
				ep := &plan.endpoints[i]
				if ep.Service == svc.Name {
					ep.NodePort = svc.Spec.Ports[0].NodePort
					ep.Host = host
				}
			}
		}
	}
	return plan.endpoints, prune(ctx, s, d, plan, apply)
}

func nodeIP(ctx context.Context, r client.Reader) (string, error) {
	var nodes v1.NodeList
	if err := r.List(ctx, &nodes); err != nil {
		return "", err
	}
	for i := range nodes.Items {
		n := &nodes.Items[i]
		for _, c := range n.Status.Conditions {
			if c.Type != v1.NodeReady || c.Status != v1.ConditionTrue {
				continue
			}
			for _, addr := range n.Status.Addresses {
				if addr.Type == v1.NodeInternalIP || addr.Type == v1.NodeExternalIP {
					return addr.Address, nil
				}
			}
		}
	}
	return "", childProblem("No Ready node address is available")
}
