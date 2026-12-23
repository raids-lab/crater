package deployment

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	net "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/pkg/config"
)

const bindingsKey = "crater.raids.io/network-bindings"

type Binding struct {
	ServiceName string `json:"serviceName,omitempty"`
	ServiceUID  string `json:"serviceUID,omitempty"`
	IngressName string `json:"ingressName,omitempty"`
	IngressUID  string `json:"ingressUID,omitempty"`
}

type networkBindings struct {
	Adopting bool               `json:"adopting"`
	Ports    map[string]Binding `json:"ports"`
	Retired  []retiredChild     `json:"retired,omitempty"`
}

type retiredChild struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	UID  string `json:"uid"`
}

func (b networkBindings) store(d *apps.Deployment) error {
	raw, err := json.Marshal(b)
	if err == nil {
		d.Annotations[bindingsKey] = string(raw)
	}
	return err
}

func bindings(d *apps.Deployment) (networkBindings, error) {
	var b networkBindings
	if raw, ok := d.Annotations[bindingsKey]; ok {
		var parsed *networkBindings
		if json.Unmarshal([]byte(raw), &parsed) != nil || parsed == nil {
			return b, childProblem("Invalid internal network bindings")
		}
		b = *parsed
		for _, port := range b.Ports {
			if (port.ServiceName == "") != (port.ServiceUID == "") {
				return b, childProblem("Network binding requires both serviceName and serviceUID")
			}
			if (port.IngressName == "") != (port.IngressUID == "") {
				return b, childProblem("Network binding requires both ingressName and ingressUID")
			}
		}
		for _, r := range b.Retired {
			if (r.Kind != serviceKind && r.Kind != ingressMode) || r.Name == "" || r.UID == "" {
				return b, childProblem("Invalid retired network binding")
			}
		}
	}
	return b, nil
}

// Adopting is persisted so a replacement controller also observes the freeze.
func Adopting(d *apps.Deployment) (bool, error) {
	b, err := bindings(d)
	return b.Adopting, err
}

func GuardNetwork(d *apps.Deployment) error {
	return guardNetwork(d)
}

func guardNetwork(d *apps.Deployment) error {
	active, err := Adopting(d)
	if err != nil || active {
		return bizerr.Conflict.NetworkAdopting.New("Network adoption is in progress or requires operator attention")
	}
	return nil
}

func trimBindings(d *apps.Deployment, n *Network) error {
	b, err := bindings(d)
	if err != nil || len(b.Ports) == 0 {
		return err
	}
	next := make(map[string]Binding)
	for _, p := range n.Ports {
		entry := b.Ports[p.Name]
		if p.Exposure != ingressMode {
			entry.IngressName, entry.IngressUID = "", ""
		}
		if entry != (Binding{}) {
			next[p.Name] = entry
		}
	}
	for name, previous := range b.Ports {
		if previous.ServiceName != "" && next[name].ServiceName == "" {
			b.Retired = append(b.Retired, retiredChild{serviceKind, previous.ServiceName, previous.ServiceUID})
		}
		if previous.IngressName != "" && next[name].IngressName == "" {
			b.Retired = append(b.Retired, retiredChild{ingressMode, previous.IngressName, previous.IngressUID})
		}
	}
	b.Ports = next
	return b.store(d)
}

func domain(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}

func normalizeHost(raw, held string) (string, error) {
	host, root := domain(raw), domain(config.GetConfig().Host)
	label := strings.TrimSuffix(host, "."+root)
	if root == "" || host == root || len(validation.IsDNS1123Label(label)) != 0 {
		return "", invalid("Use one DNS label under the configured domain")
	}
	host = label + "." + root
	if len(validation.IsDNS1123Subdomain(host)) != 0 {
		return "", invalid("Invalid Ingress host")
	}
	switch label {
	case "grafana-crater", "harbor-crater", "api", "www", "auth", "sso", "storage", "webdav":
		return "", invalid("This host prefix is reserved")
	}
	for _, reserved := range config.GetConfig().CustomDeployment.ReservedHostPrefixes {
		if label == domain(reserved) {
			return "", invalid("This host prefix is reserved")
		}
	}
	if strings.HasPrefix(label, "cs-") && host != held {
		return "", invalid("This host prefix is reserved for automatic assignment")
	}
	return host, nil
}

func ingressHost(d *apps.Deployment, p Port) string {
	if p.Host != "" {
		return p.Host
	}
	return "cs-" + digest(d, p.Name)[:instanceLength] + "." + domain(config.GetConfig().Host)
}

func (n *Network) validate() error {
	return n.normalize(nil)
}

func nodePortRange() (low, high int32) {
	cfg := config.GetConfig().CustomDeployment
	low, high = cfg.NodePortMin, cfg.NodePortMax
	if low == 0 {
		low = 30000
	}
	if high == 0 {
		high = 32767
	}
	return low, high
}

func (n *Network) normalize(held map[string]string) error {
	names, hosts, ports := map[string]bool{}, map[string]bool{}, map[int32]bool{}
	low, high := nodePortRange()
	for i := range n.Ports {
		p := &n.Ports[i]
		if names[p.Name] || len(validation.IsValidPortName(p.Name)) != 0 || p.Port <= 0 || p.Port > maxPort {
			return invalid("Use unique port names and ports from 1 to 65535")
		}
		names[p.Name] = true
		if p.Exposure != ingressMode && p.Exposure != nodePortMode && p.Exposure != internalMode {
			return invalid("Invalid port exposure type")
		}
		if err := p.normalizeHost(held, hosts); err != nil {
			return err
		}
		if err := p.checkNodePort(low, high, ports); err != nil {
			return err
		}
	}
	return nil
}

func (p *Port) checkNodePort(low, high int32, ports map[int32]bool) error {
	if p.NodePort == 0 {
		return nil
	}
	if p.Exposure != nodePortMode || p.NodePort < 1 || p.NodePort > maxPort ||
		p.NodePort < low || p.NodePort > high || ports[p.NodePort] {
		return invalid(fmt.Sprintf("Use unique NodePorts between %d and %d only on NodePort rules", low, high))
	}
	ports[p.NodePort] = true
	return nil
}

func (p *Port) normalizeHost(held map[string]string, hosts map[string]bool) error {
	if p.Host == "" {
		return nil
	}
	if p.Exposure != ingressMode {
		return invalid("Only Ingress rules accept a host")
	}
	host, err := normalizeHost(p.Host, held[p.Name])
	if err != nil {
		return err
	}
	if hosts[host] {
		return invalid("Ingress hosts must be unique")
	}
	hosts[host], p.Host = true, host
	return nil
}

func (n *Network) hosts(d *apps.Deployment) map[string]string {
	held := make(map[string]string)
	for _, p := range n.Ports {
		if p.Exposure == ingressMode {
			held[p.Name] = ingressHost(d, p)
		}
	}
	return held
}

// Never exempt a name alone. The live object must belong to this instance,
// and a pinned identity must still match even when the name was reused.
func ownChild(d *apps.Deployment, obj client.Object, name, uid string) bool {
	return obj.GetNamespace() == d.Namespace && obj.GetName() == name &&
		metav1.IsControlledBy(obj, d) && obj.GetLabels()[workload.Instance] == d.Labels[workload.Instance] &&
		(uid == "" || uid == string(obj.GetUID()))
}

// After adoption, prune only deletes network children by durable UID. Pin
// generated siblings here too, so a later sync cannot mistake a replacement
// with copied labels and owner references for an obsolete managed resource.
func checkRetired(ctx context.Context, r client.Reader, old, d *apps.Deployment, next children) error {
	if old == nil || old.Annotations[bindingsKey] == "" {
		return nil
	}
	b, err := bindings(d)
	if err != nil {
		return err
	}
	network, err := readNetwork(old)
	if err != nil || network.Ports == nil {
		return recoverRetired(ctx, r, d, next, b)
	}
	before, err := planChildren(old, network)
	if err != nil {
		return err
	}
	added := false
	for _, obj := range before.objects {
		if next.contains(obj) {
			continue
		}
		pinned, err := b.pinRetiredChild(ctx, r, old, obj)
		if err != nil {
			return err
		}
		if pinned {
			added = true
		}
	}
	if added {
		return b.store(d)
	}
	return nil
}

func (b *networkBindings) pinRetiredChild(ctx context.Context, r client.Reader, old *apps.Deployment, obj client.Object) (bool, error) {
	var kind string
	switch obj.(type) {
	case *v1.Service:
		kind = serviceKind
	case *net.Ingress:
		kind = ingressMode
	default:
		return false, nil
	}
	if obj.GetUID() != "" {
		// A bound child must already be pinned by trimBindings.
		if !slices.Contains(b.Retired, retiredChild{kind, obj.GetName(), string(obj.GetUID())}) {
			return false, bizerr.Conflict.DependencyConflict.New("Missing identity for retired network resource")
		}
		return false, nil
	}
	live := emptyChild(obj)
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), live)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !ownChild(old, live, obj.GetName(), "") {
		return false, bizerr.Conflict.DependencyConflict.New("The bound network resource has changed identity")
	}
	return b.pinGenerated(kind, live), nil
}

func (b *networkBindings) pinGenerated(kind string, obj client.Object) bool {
	if obj.GetUID() == "" || slices.ContainsFunc(b.Retired, func(pin retiredChild) bool {
		return pin.Kind == kind && pin.Name == obj.GetName()
	}) {
		return false
	}
	b.Retired = append(b.Retired, retiredChild{kind, obj.GetName(), string(obj.GetUID())})
	return true
}

// When the old plan is unreadable, pin generated siblings in the same parent
// write as the repair. Never replace an adopted UID with a new occupant's UID.
func recoverRetired(ctx context.Context, r client.Reader, d *apps.Deployment, next children, b networkBindings) error {
	for _, list := range []client.ObjectList{&v1.ServiceList{}, &net.IngressList{}} {
		objects, err := obsoleteChildren(ctx, r, d, next, list)
		if err != nil {
			return err
		}
		for _, obj := range objects {
			kind, prefix := serviceKind, "cs"
			if _, ok := obj.(*net.Ingress); ok {
				kind, prefix = ingressMode, "ci"
			}
			if strings.HasPrefix(obj.GetName(), childPrefix(prefix, d.Name)) {
				b.pinGenerated(kind, obj)
			}
		}
	}
	return b.store(d)
}

func checkNodePorts(ctx context.Context, r client.Reader, d *apps.Deployment, plan children) error {
	wanted := make(map[int32]*v1.Service)
	for _, obj := range plan.objects {
		if svc, ok := obj.(*v1.Service); ok && svc.Spec.Ports[0].NodePort != 0 {
			wanted[svc.Spec.Ports[0].NodePort] = svc
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	var list v1.ServiceList
	if err := r.List(ctx, &list); err != nil {
		return err
	}
	for i := range list.Items {
		svc := &list.Items[i]
		if svc.Spec.Type != v1.ServiceTypeNodePort && svc.Spec.Type != v1.ServiceTypeLoadBalancer {
			continue
		}
		conflicts := func(port int32) bool {
			want := wanted[port]
			return want != nil && !ownChild(d, svc, want.Name, string(want.UID))
		}
		if conflicts(svc.Spec.HealthCheckNodePort) {
			return nodePortConflict()
		}
		for _, p := range svc.Spec.Ports {
			if conflicts(p.NodePort) {
				return nodePortConflict()
			}
		}
	}
	return nil
}

func nodePortConflict() error {
	return bizerr.Conflict.NodePortConflict.New("This NodePort is already allocated")
}
