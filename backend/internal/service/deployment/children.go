package deployment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	policy "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	ingressMode  = "Ingress"
	serviceKind  = "Service"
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
	Host     string `json:"host,omitempty"`
	NodePort int32  `json:"nodePort,omitempty"`
}
type Network struct {
	Ports      []Port `json:"ports"`
	PDB        bool   `json:"pdb"`
	pdbOmitted bool
}

// Keep omission distinct from an explicit false without weakening the
// handler's unknown-field rejection for the nested network object.
func (n *Network) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Ports []Port `json:"ports"`
		PDB   *bool  `json:"pdb"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return err
	}
	*n = Network{Ports: wire.Ports, PDB: ptr.Deref(wire.PDB, false), pdbOmitted: wire.PDB == nil}
	return nil
}

type Endpoint struct {
	Name     string `json:"name"`
	Port     int32  `json:"port"`
	Exposure string `json:"exposure"`
	Service  string `json:"service"`
	Host     string `json:"host,omitempty"`
	NodePort int32  `json:"nodePort,omitempty"`
}

type children struct {
	objects   map[string]client.Object
	endpoints []Endpoint
}

func childPrefix(prefix, name string) string {
	size := dnsLimit - len(prefix) - hashLength - 2
	return prefix + "-" + strings.TrimRight(name[:min(size, len(name))], "-") + "-"
}

func childName(prefix, name, hash string) string {
	return childPrefix(prefix, name) + hash[:hashLength]
}

func desired(d *apps.Deployment) (children, error) {
	network, err := readNetwork(d)
	if err != nil {
		return children{}, childProblem("Invalid stored network configuration")
	}
	// Keep the original annotation readable for display and repair, but never
	// restore a route or allocation that violates the current policy.
	if err := network.normalize(network.hosts(d)); err != nil {
		if b, ok := bizerr.FromError(err); ok {
			return children{}, childProblem(b.Message)
		}
		return children{}, err
	}
	return planChildren(d, network)
}

func planChildren(d *apps.Deployment, network Network) (children, error) {
	result := children{objects: map[string]client.Object{}, endpoints: []Endpoint{}}
	b, err := bindings(d)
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
		bound := b.Ports[p.Name]
		if bound.ServiceName != "" {
			obj.Name = bound.ServiceName
		}
		obj.UID = types.UID(bound.ServiceUID)
		obj.Spec = v1.ServiceSpec{Selector: maps.Clone(selector), Type: v1.ServiceTypeClusterIP, SessionAffinity: v1.ServiceAffinityNone,
			Ports: []v1.ServicePort{{Name: p.Name, Port: p.Port, Protocol: v1.ProtocolTCP, TargetPort: intstr.FromInt32(p.Port)}}}
		ep := Endpoint{Name: p.Name, Port: p.Port, Exposure: p.Exposure, Service: obj.Name}
		switch p.Exposure {
		case nodePortMode:
			obj.Spec.Type = v1.ServiceTypeNodePort
			if p.NodePort > 0 {
				obj.Spec.Ports[0].NodePort = p.NodePort
			}
			obj.Spec.ExternalTrafficPolicy = v1.ServiceExternalTrafficPolicyCluster
		case ingressMode:
			ep.Host = ingressHost(d, p)
			metadata := metaFor("ci", p.Name)
			if bound.IngressName != "" {
				metadata.Name = bound.IngressName
			}
			metadata.UID = types.UID(bound.IngressUID)
			if err := result.add(ingress(&metadata, &ep)); err != nil {
				return result, err
			}
		}
		if err := result.add(obj); err != nil {
			return result, err
		}
		result.endpoints = append(result.endpoints, ep)
	}
	if network.PDB && replicas(d) >= 2 {
		pdb := &policy.PodDisruptionBudget{ObjectMeta: metaFor("cpdb", "pdb"), Spec: policy.PodDisruptionBudgetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: selector}, MinAvailable: ptr.To(intstr.FromInt32(1))}}
		if err := result.add(pdb); err != nil {
			return result, err
		}
	}
	return result, nil
}

// An adopted Service and Ingress can have the same Kubernetes name.
func (p children) add(obj client.Object) error {
	key := obj.GetName()
	if other := p.objects[key]; other != nil {
		if reflect.TypeOf(other) == reflect.TypeOf(obj) {
			return childProblem("Duplicate network binding")
		}
		key = fmt.Sprintf("%T/%s", obj, key)
		if p.objects[key] != nil {
			return childProblem("Duplicate network binding")
		}
	}
	p.objects[key] = obj
	return nil
}

func (p children) contains(obj client.Object) bool {
	return reflect.TypeOf(p.objects[obj.GetName()]) == reflect.TypeOf(obj) ||
		p.objects[fmt.Sprintf("%T/%s", obj, obj.GetName())] != nil
}

func readNetwork(d *apps.Deployment) (Network, error) {
	var n Network
	if raw := d.Annotations[networkKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			return n, err
		}
	}
	return n, nil
}
func digest(d *apps.Deployment, key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(workload.DeploymentKey(d)+"/"+key)))
}
func ingress(metadata *metav1.ObjectMeta, ep *Endpoint) *net.Ingress {
	backend := net.IngressBackend{Service: &net.IngressServiceBackend{Name: ep.Service,
		Port: net.ServiceBackendPort{Number: ep.Port}}}
	rule := net.IngressRule{Host: ep.Host, IngressRuleValue: net.IngressRuleValue{HTTP: &net.HTTPIngressRuleValue{
		Paths: []net.HTTPIngressPath{{Path: "/", PathType: ptr.To(net.PathTypePrefix), Backend: backend}}}}}
	tls := net.IngressTLS{Hosts: []string{ep.Host}, SecretName: config.GetConfig().Secrets.TLSForwardSecretName}
	metadata.Annotations = map[string]string{
		"nginx.ingress.kubernetes.io/proxy-body-size":       "20480m",
		"nginx.ingress.kubernetes.io/proxy-connect-timeout": "300",
		"nginx.ingress.kubernetes.io/proxy-send-timeout":    "300",
		"nginx.ingress.kubernetes.io/proxy-read-timeout":    "300",
		"crater.raids.io/port-name":                         ep.Name,
	}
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
	labels := current.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, want.GetLabels())
	current.SetLabels(labels)
	switch obj := current.(type) {
	case *v1.Service:
		spec := want.(*v1.Service).Spec
		spec.ClusterIP, spec.ClusterIPs = obj.Spec.ClusterIP, obj.Spec.ClusterIPs
		spec.IPFamilies, spec.IPFamilyPolicy = obj.Spec.IPFamilies, obj.Spec.IPFamilyPolicy
		spec.InternalTrafficPolicy = obj.Spec.InternalTrafficPolicy
		spec.TrafficDistribution = obj.Spec.TrafficDistribution
		if spec.Type == v1.ServiceTypeNodePort && spec.Ports[0].NodePort == 0 &&
			obj.Spec.Type == v1.ServiceTypeNodePort && len(obj.Spec.Ports) > 0 {
			spec.Ports[0].NodePort = obj.Spec.Ports[0].NodePort
		}
		obj.Spec = spec
	case *net.Ingress:
		if obj.Annotations == nil {
			obj.Annotations = map[string]string{}
		}
		maps.Copy(obj.Annotations, want.GetAnnotations())
		spec := want.(*net.Ingress).Spec.DeepCopy()
		spec.IngressClassName = obj.Spec.IngressClassName
		if want.GetUID() != "" && len(spec.TLS) == 1 {
			for _, tls := range obj.Spec.TLS {
				if tls.SecretName != "" && equality.Semantic.DeepEqual(tls.Hosts, spec.TLS[0].Hosts) {
					spec.TLS[0].SecretName = tls.SecretName
				}
			}
		}
		obj.Spec = *spec
	case *policy.PodDisruptionBudget:
		obj.Spec = want.(*policy.PodDisruptionBudget).Spec
	}
	return !equality.Semantic.DeepEqual(before, current)
}

// Only these diagnostics can be returned to a tenant. API errors stay internal.
type childProblem string

func (p childProblem) Error() string { return string(p) }

func emptyChild(want client.Object) client.Object {
	return reflect.New(reflect.TypeOf(want).Elem()).Interface().(client.Object)
}

func syncChild(ctx context.Context, s workload.Store, d *apps.Deployment, want client.Object, apply bool) (client.Object, error) {
	current := emptyChild(want)
	err := s.Reader.Get(ctx, client.ObjectKeyFromObject(want), current)
	if apierrors.IsNotFound(err) {
		if !apply || want.GetUID() != "" {
			return nil, childProblem(fmt.Sprintf("missing child %s", want.GetName()))
		}
		if err := checkParent(ctx, s.Reader, d); err != nil {
			return nil, err
		}
		return want, childWriteError(want, s.Writer.Create(ctx, want))
	}
	if err != nil {
		return nil, err
	}
	if want.GetUID() != "" && (current.GetUID() != want.GetUID() ||
		current.GetLabels()[workload.Instance] != d.Labels[workload.Instance]) {
		return nil, childProblem(fmt.Sprintf("identity mismatch for %s", want.GetName()))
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
		if err := checkParent(ctx, s.Reader, d); err != nil {
			return nil, err
		}
		return current, childWriteError(want, s.Writer.Update(ctx, current))
	}
	return current, nil
}

func childWriteError(obj client.Object, err error) error {
	var status apierrors.APIStatus
	svc, ok := obj.(*v1.Service)
	if !ok || svc.Spec.Type != v1.ServiceTypeNodePort || !errors.As(err, &status) || !apierrors.IsInvalid(err) {
		return err
	}
	st := status.Status()
	if st.Code != http.StatusUnprocessableEntity {
		return err
	}
	const allocated = "provided port is already allocated"
	if st.Details != nil && len(st.Details.Causes) != 0 {
		for _, cause := range st.Details.Causes {
			if strings.HasSuffix(cause.Field, ".nodePort") && strings.Contains(cause.Message, allocated) {
				return nodePortConflict()
			}
		}
	} else if strings.Contains(st.Message, allocated) {
		return nodePortConflict()
	}
	return err
}

func unverifiedChild(obj client.Object) childProblem {
	return childProblem(fmt.Sprintf("Cannot verify identity of obsolete network resource %s", obj.GetName()))
}

// Keep the original pin while a replacement copies our ownership markers.
// A subsequent repair must never rediscover that replacement as generated.
func checkRetiredReplacement(d *apps.Deployment, name string, current client.Object) error {
	if ownChild(d, current, name, "") {
		return unverifiedChild(current)
	}
	return nil
}

func pruneRetiredChild(ctx context.Context, s workload.Store, d *apps.Deployment, plan children, retired retiredChild, apply bool) error {
	var obj client.Object = &v1.Service{}
	if retired.Kind == ingressMode {
		obj = &net.Ingress{}
	}
	key := client.ObjectKey{Namespace: d.Namespace, Name: retired.Name}
	err := s.Reader.Get(ctx, key, obj)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	uid := types.UID(retired.UID)
	if plan.contains(obj) {
		return nil
	}
	if obj.GetUID() != uid {
		return checkRetiredReplacement(d, retired.Name, obj)
	}
	if !ownChild(d, obj, retired.Name, retired.UID) {
		return childProblem("Retired network resource has changed ownership")
	}
	if !apply || obj.GetDeletionTimestamp() != nil {
		return childProblem("Network resource retirement is pending")
	}
	if err := checkParent(ctx, s.Reader, d); err != nil {
		return err
	}
	return deleteRetiredChild(ctx, s, d, obj, retired)
}

func deleteRetiredChild(ctx context.Context, s workload.Store, d *apps.Deployment, obj client.Object, retired retiredChild) error {
	uid, rv := types.UID(retired.UID), obj.GetResourceVersion()
	err := s.Writer.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &rv})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil && !apierrors.IsConflict(err) {
		return err
	}
	// A conflict may mean the name was reused between GET and DELETE.
	// A successful DELETE may still be waiting for finalizers.
	current := emptyChild(obj)
	if err := s.Reader.Get(ctx, client.ObjectKey{Namespace: d.Namespace, Name: retired.Name}, current); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if current.GetUID() == uid {
		return childProblem("Network resource retirement is pending")
	}
	return checkRetiredReplacement(d, retired.Name, current)
}

func pruneRetired(ctx context.Context, s workload.Store, d *apps.Deployment, plan children, apply bool) error {
	b, err := bindings(d)
	if err != nil || len(b.Retired) == 0 {
		return err
	}
	var firstErr error
	pending := b.Retired[:0]
	for _, retired := range b.Retired {
		if err := pruneRetiredChild(ctx, s, d, plan, retired, apply); err != nil {
			if !apply {
				return err
			}
			if firstErr == nil {
				firstErr = err
			}
			pending = append(pending, retired)
		}
	}
	if !apply {
		return childProblem("Network resource retirement is pending")
	}
	if len(pending) == len(b.Retired) {
		return firstErr
	}
	live, err := currentParent(ctx, s.Reader, d)
	if err != nil {
		return err
	}
	patch := client.MergeFromWithOptions(live.DeepCopy(), client.MergeFromWithOptimisticLock{})
	b.Retired = pending
	if err := b.store(live); err != nil {
		return err
	}
	if err := s.Writer.Patch(ctx, live, patch); err != nil {
		return err
	}
	*d = *live
	return firstErr
}

func obsoleteChildren(
	ctx context.Context, r client.Reader, d *apps.Deployment, plan children, list client.ObjectList,
) ([]client.Object, error) {
	if err := r.List(ctx, list, client.InNamespace(d.Namespace),
		client.MatchingLabels{workload.Instance: d.Labels[workload.Instance]}); err != nil {
		return nil, err
	}
	objects, err := meta.ExtractList(list)
	if err != nil {
		return nil, err
	}
	var obsolete []client.Object
	for _, raw := range objects {
		obj := raw.(client.Object)
		if !plan.contains(obj) && metav1.IsControlledBy(obj, d) {
			obsolete = append(obsolete, obj)
		}
	}
	return obsolete, nil
}

func prune(ctx context.Context, s workload.Store, d *apps.Deployment, plan children, apply bool) error {
	_, managed := d.Annotations[bindingsKey]
	if managed {
		if err := pruneRetired(ctx, s, d, plan, apply); err != nil {
			return err
		}
	}
	for _, list := range []client.ObjectList{&policy.PodDisruptionBudgetList{}, &v1.ServiceList{}, &net.IngressList{}} {
		objects, err := obsoleteChildren(ctx, s.Reader, d, plan, list)
		if err != nil {
			return err
		}
		for _, obj := range objects {
			// A replacement can copy both labels and owner references. Only
			// pruneRetired may delete network children after adoption.
			if _, pdb := obj.(*policy.PodDisruptionBudget); managed && !pdb {
				return unverifiedChild(obj)
			}
			if obj.GetDeletionTimestamp() != nil {
				continue
			}
			if !apply {
				return childProblem(fmt.Sprintf("obsolete child %s", obj.GetName()))
			}
			// A transfer may have changed the parent or the child's ownership
			// since the list. Fence both before removing obsolete resources.
			if err := checkParent(ctx, s.Reader, d); err != nil {
				return err
			}
			uid, rv := obj.GetUID(), obj.GetResourceVersion()
			if err := s.Writer.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &rv}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}

func checkParent(ctx context.Context, r client.Reader, d *apps.Deployment) error {
	_, err := currentParent(ctx, r, d)
	return err
}

func currentParent(ctx context.Context, r client.Reader, d *apps.Deployment) (*apps.Deployment, error) {
	var live apps.Deployment
	if err := r.Get(ctx, client.ObjectKeyFromObject(d), &live); err != nil {
		return nil, err
	}
	if live.UID != d.UID || live.DeletionTimestamp != nil || workload.DeploymentKey(&live) != workload.DeploymentKey(d) ||
		live.Annotations[networkKey] != d.Annotations[networkKey] ||
		live.Annotations[bindingsKey] != d.Annotations[bindingsKey] || replicas(&live) != replicas(d) {
		return nil, childProblem("Service configuration changed during reconciliation")
	}
	return &live, nil
}

// Apply fixed allocations before automatic ones, and ensure the backends
// exist before publishing Ingress rules.
func (plan children) syncOrder() (ordered, routes []client.Object) {
	ordered = make([]client.Object, 0, len(plan.objects))
	var automatic []client.Object
	for _, obj := range plan.objects {
		switch want := obj.(type) {
		case *net.Ingress:
			routes = append(routes, obj)
		case *v1.Service:
			if want.Spec.Type == v1.ServiceTypeNodePort && want.Spec.Ports[0].NodePort == 0 {
				automatic = append(automatic, obj)
			} else {
				ordered = append(ordered, obj)
			}
		default:
			ordered = append(ordered, obj)
		}
	}
	return append(ordered, automatic...), routes
}

func (plan children) syncBackends(ctx context.Context, s workload.Store, d *apps.Deployment, ordered []client.Object, apply bool) error {
	for _, want := range ordered {
		obj, err := syncChild(ctx, s, d, want, apply)
		if err != nil {
			return err
		}
		if svc, ok := obj.(*v1.Service); ok && svc.Spec.Type == v1.ServiceTypeNodePort && !apply {
			host, err := nodeIP(ctx, s.Reader)
			if err != nil {
				return err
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
	return nil
}

func SyncChildren(ctx context.Context, s workload.Store, d *apps.Deployment, apply bool) ([]Endpoint, error) {
	adopting, err := Adopting(d)
	if err != nil {
		return nil, err
	}
	if adopting {
		if !apply {
			return []Endpoint{}, childProblem("Network adoption in progress")
		}
		return []Endpoint{}, nil
	}
	plan, err := desired(d)
	if err != nil {
		return nil, err
	}
	ordered, routes := plan.syncOrder()
	if err := plan.syncBackends(ctx, s, d, ordered, apply); err != nil {
		return nil, err
	}
	// Commit missing claims and scan for conflicts before publishing any route.
	if len(routes) > 0 {
		if err := syncIngressClaims(ctx, s, d, plan, apply); err != nil {
			return nil, err
		}
		for _, route := range routes {
			if _, err := syncChild(ctx, s, d, route, apply); err != nil {
				return nil, err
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
