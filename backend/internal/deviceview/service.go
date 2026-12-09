package deviceview

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/raids-lab/crater/dao/model"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	observerRequestTimeout = 5 * time.Second
	refreshInterval        = 15 * time.Second
	refreshTimeout         = 14 * time.Second
	observerReadWorkers    = 8
	maxSnapshotBytes       = 8 << 20
)

type Service struct {
	kube kubernetes.Interface
	db   *gorm.DB
	http *http.Client
	mu   sync.RWMutex
	view *View
}

func New(kube kubernetes.Interface, db *gorm.DB) *Service {
	return &Service{kube: kube, db: db, http: &http.Client{Timeout: observerRequestTimeout}}
}

func UnavailableView(message string) *View {
	return &View{CollectedAt: time.Now().UTC(), Nodes: []Node{}, Sources: map[string]Source{
		"observer": {Status: statusUnavailable, Message: message, CollectedAt: time.Now().UTC()},
	}}
}

func (s *Service) NeedLeaderElection() bool { return false }

func (s *Service) Start(ctx context.Context) error {
	s.refresh(ctx)
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			s.refresh(ctx)
		}
	}
}

func (s *Service) refresh(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, refreshTimeout)
	defer cancel()
	v := &View{CollectedAt: time.Now().UTC(), Nodes: []Node{}, Sources: map[string]Source{}}
	observers, err := s.kube.CoreV1().Pods("").List(ctx, metav1.ListOptions{LabelSelector: "app=crater-device-observer"})
	v.Sources["discovery"] = source(err)
	if err != nil {
		s.failed(v)
		return
	}
	selected := selectObservers(observers.Items)
	if len(selected) == 0 {
		v.Sources["observer"] = Source{Status: statusUnavailable, Message: "No device observers are deployed", CollectedAt: time.Now().UTC()}
	}
	nodes, nodeErr := s.kube.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	v.Sources["nodes"] = source(nodeErr)
	pods, podErr := s.kube.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	v.Sources["kubernetes"] = source(podErr)
	jobs, jobErr := loadJobs(ctx, s.db, pods)
	v.Sources["crater"] = source(jobErr)
	var workloadPods []corev1.Pod
	if podErr == nil {
		workloadPods = pods.Items
	}
	v.Nodes = s.readObservers(ctx, selected, workloadPods, jobs)
	if nodeErr == nil {
		s.restoreMissingNodes(v, nodes.Items)
	} else {
		s.restoreMissingNodes(v, nil)
	}
	sort.Slice(v.Nodes, func(i, j int) bool { return v.Nodes[i].Node < v.Nodes[j].Node })
	finalizeView(v)
	s.mu.Lock()
	s.view = v
	s.mu.Unlock()
}

func selectObservers(pods []corev1.Pod) map[string]*corev1.Pod {
	selected := map[string]*corev1.Pod{}
	for i := range pods {
		p := &pods[i]
		if p.Spec.NodeName == "" || p.DeletionTimestamp != nil {
			continue
		}
		old := selected[p.Spec.NodeName]
		if old == nil || (ready(p) && !ready(old)) || (ready(p) == ready(old) && p.CreationTimestamp.After(old.CreationTimestamp.Time)) {
			selected[p.Spec.NodeName] = p
		}
	}
	return selected
}

func (s *Service) readObservers(
	ctx context.Context, selected map[string]*corev1.Pod, pods []corev1.Pod, jobs map[string]model.Job,
) []Node {
	results := make([]Node, 0, len(selected))
	var mu sync.Mutex
	var wg sync.WaitGroup
	limit := make(chan struct{}, observerReadWorkers)
	for name, pod := range selected {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case limit <- struct{}{}:
				defer func() { <-limit }()
			case <-ctx.Done():
				return
			}
			n, err := s.read(ctx, pod)
			if err != nil {
				n = s.previousNode(name)
				n.Sources["observer"] = source(err)
				n.Stale = true
			} else {
				n.Sources["observer"] = source(nil)
			}
			enrich(&n, pods, jobs)
			assemble(&n, time.Now())
			mu.Lock()
			results = append(results, n)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}

func (s *Service) restoreMissingNodes(v *View, nodes []corev1.Node) {
	seen := map[string]bool{}
	for i := range v.Nodes {
		seen[v.Nodes[i].Node] = true
	}
	for i := range nodes {
		name := nodes[i].Name
		if seen[name] {
			continue
		}
		n := s.previousNode(name)
		n.Stale = true
		n.Sources["observer"] = Source{Status: statusUnavailable, Message: "No ready device observer on this node"}
		assemble(&n, time.Now())
		v.Nodes = append(v.Nodes, n)
		seen[name] = true
	}
	// A disappearing observer must not erase its devices from the view.
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.view == nil {
		return
	}
	for i := range s.view.Nodes {
		old := &s.view.Nodes[i]
		if seen[old.Node] {
			continue
		}
		n := copyNode(old)
		n.Stale = true
		n.Sources["observer"] = source(fmt.Errorf("no observer Pod on node"))
		assemble(&n, time.Now())
		v.Nodes = append(v.Nodes, n)
	}
}

func (s *Service) read(ctx context.Context, p *corev1.Pod) (Node, error) {
	var n Node
	if !ready(p) || net.ParseIP(p.Status.PodIP) == nil {
		return n, fmt.Errorf("observer Pod is not ready")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(p.Status.PodIP, "9408")+"/v1/snapshot", http.NoBody)
	if err != nil {
		return n, err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return n, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return n, fmt.Errorf("observer returned HTTP %d", resp.StatusCode)
	}
	snapshot := struct {
		*Node
		Reservations []struct {
			Source    string   `json:"source"`
			DeviceIDs []string `json:"deviceIds"`
		} `json:"reservations"`
	}{Node: &n}
	err = json.NewDecoder(io.LimitReader(resp.Body, maxSnapshotBytes)).Decode(&snapshot)
	if err != nil {
		return n, err
	}
	if n.Node != p.Spec.NodeName || n.Sources == nil || n.CollectedAt.IsZero() {
		return n, fmt.Errorf("invalid observer identity or snapshot")
	}
	reserved := make(map[string]bool)
	for _, binding := range snapshot.Reservations {
		if binding.Source == "kubelet" {
			for _, id := range binding.DeviceIDs {
				reserved[id] = true
			}
		}
	}
	for i := range n.Devices {
		n.Devices[i].Reserved = reserved[n.Devices[i].ID]
	}
	return n, nil
}

func copyNode(n *Node) Node {
	data, _ := json.Marshal(n)
	var out Node
	_ = json.Unmarshal(data, &out)
	return out
}

func (s *Service) previousNode(name string) Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.view != nil {
		for i := range s.view.Nodes {
			if s.view.Nodes[i].Node == name {
				return copyNode(&s.view.Nodes[i])
			}
		}
	}
	return Node{Node: name, Sources: map[string]Source{}, Devices: []Device{}, Bindings: []Binding{}, Events: []Event{}}
}

func (s *Service) failed(v *View) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view != nil {
		data, _ := json.Marshal(s.view)
		_ = json.Unmarshal(data, v)
		v.Sources["discovery"] = source(fmt.Errorf("observer discovery unavailable"))
		for i := range v.Nodes {
			v.Nodes[i].Stale = true
			assemble(&v.Nodes[i], time.Now())
		}
		finalizeView(v)
	}
	s.view = v
}

func ready(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}
func source(err error) Source {
	s := Source{Status: "ok", CollectedAt: time.Now().UTC()}
	if err != nil {
		s.Status = "error"
		s.Error = err.Error()
	}
	return s
}
