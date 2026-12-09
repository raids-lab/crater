package observer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func podFixture(t *testing.T, crater bool) PodMetadata {
	t.Helper()
	var p PodMetadata
	err := json.Unmarshal([]byte(`{"metadata":{"namespace":"jobs","name":"worker-0","uid":"pod-uid","creationTimestamp":"2026-12-07T01:00:00Z","ownerReferences":[{"apiVersion":"batch.volcano.sh/v1alpha1","kind":"Job","name":"training","uid":"job-uid","controller":true}]},"spec":{"nodeName":"node-a"}}`), &p)
	if err != nil {
		t.Fatal(err)
	}
	if crater {
		p.Metadata.Labels = map[string]string{"crater.raids.io/task-type": "custom", "crater.raids.io/task-user": "alice"}
		p.Metadata.Annotations = map[string]string{"crater.raids.io/task-name": "训练任务", "crater.raids.io/user": "alice"}
	}
	return p
}

func TestPodProvenanceRequiresCompleteCraterDeclaration(t *testing.T) {
	for _, test := range []struct {
		name, want string
		change     func(*PodMetadata)
	}{
		{"crater", "crater", func(*PodMetadata) {}},
		{"ordinary volcano", "kubernetes", func(p *PodMetadata) { p.Metadata.Labels = nil; p.Metadata.Annotations = nil }},
		{"missing task name", "unknown", func(p *PodMetadata) { delete(p.Metadata.Annotations, "crater.raids.io/task-name") }},
		{"conflicting user", "unknown", func(p *PodMetadata) { p.Metadata.Annotations["crater.raids.io/user"] = "bob" }},
		{"different owner kind", "unknown", func(p *PodMetadata) { p.Metadata.OwnerReferences[0].Kind = "ReplicaSet" }},
		{"non controlling owner", "unknown", func(p *PodMetadata) { p.Metadata.OwnerReferences[0].Controller = false }},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := podFixture(t, true)
			test.change(&p)
			w := declaredWorkload(p)
			if w.Source != test.want {
				t.Fatalf("got %+v, want %s", w, test.want)
			}
			if test.want == "crater" && (w.UID != "job-uid" || w.DisplayName != "训练任务" || w.User != "alice") {
				t.Fatalf("missing workload identity: %+v", w)
			}
		})
	}
	p := podFixture(t, false)
	p.Metadata.OwnerReferences = nil
	w := declaredWorkload(p)
	if w.Kind != "Pod" || w.Name != p.Metadata.Name || w.UID != p.Metadata.UID {
		t.Fatalf("standalone Pod is not a Job: %+v", w)
	}
}

func TestPodAssociationRejectsOtherNamespacesNodesAndRecreatedPods(t *testing.T) {
	p := podFixture(t, true)
	collected := p.Metadata.CreationTimestamp.Add(time.Minute)
	for _, test := range []struct {
		name   string
		change func(*PodMetadata)
	}{
		{"namespace", func(p *PodMetadata) { p.Metadata.Namespace = "other" }},
		{"node", func(p *PodMetadata) { p.Spec.NodeName = "other" }},
		{"recreated", func(p *PodMetadata) { p.Metadata.CreationTimestamp = collected.Add(time.Second) }},
		{"uid", func(p *PodMetadata) { p.Metadata.UID = "replacement" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			other := p
			test.change(&other)
			bindings := []Binding{{Source: "kubelet", Namespace: "jobs", Pod: "worker-0", PodUID: "pod-uid"}}
			AnnotatePodBindings(bindings, []PodMetadata{other}, "node-a", collected)
			if bindings[0].Kubernetes.Source != "unknown" {
				t.Fatalf("associated wrong Pod: %+v", bindings[0])
			}
		})
	}
	bindings := []Binding{{Source: "kubelet", Namespace: "jobs", Pod: "worker-0"}, {Source: "docker"}}
	AnnotatePodBindings(bindings, []PodMetadata{p}, "node-a", collected)
	if bindings[0].PodUID != "pod-uid" || bindings[0].Kubernetes.Source != "crater" || bindings[1].Kubernetes != nil {
		t.Fatalf("unexpected association: %+v", bindings)
	}
	AnnotatePodBindings(bindings, nil, "node-a", collected)
	if bindings[0].Kubernetes.Source != "unknown" {
		t.Fatal("metadata failure retained an old provenance claim")
	}
}

func TestNodePodMetadataUsesReadOnlyNodeScopedRequest(t *testing.T) {
	p := podFixture(t, true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/pods" || r.URL.Query().Get("fieldSelector") != "spec.nodeName=node-a" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing service-account authentication")
		}
		json.NewEncoder(w).Encode(struct{ Items []PodMetadata }{[]PodMetadata{p}})
	}))
	defer server.Close()
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &ClusterClient{client: server.Client(), base: server.URL, tokenPath: token}
	pods, err := c.NodePods(context.Background(), "node-a")
	if err != nil || len(pods) != 1 || pods[0].Metadata.UID != "pod-uid" {
		t.Fatalf("node metadata: %+v, %v", pods, err)
	}
}

func TestHostSummaryTextUsesRealDevicesAcrossVendors(t *testing.T) {
	p := podFixture(t, true)
	s := Snapshot{
		Node: "node-a", CollectedAt: p.Metadata.CreationTimestamp,
		Sources: map[string]Source{"kubelet": {Status: "ok"}, "kubernetes-metadata": {Status: "ok"}},
		Devices: []Device{
			{ID: "card-4", Vendor: "ascend", Index: "4", DevicePath: "/dev/davinci4"},
			{ID: "GPU-uuid-5", Vendor: "nvidia", Index: "5", DevicePath: "/dev/nvidia5"},
		},
		Bindings: []Binding{
			{Source: "kubelet", Namespace: "jobs", Pod: "worker-0", DeviceIDs: []string{"card-4", "GPU-uuid-5"}, Resolution: "resolved", Kubernetes: declaredWorkload(p)},
			{Source: "process", PID: 1234, ProcessName: "private-process"},
			{Source: "docker", Container: "private-container"},
		},
		Reservations: []Binding{{Source: "kubelet", Pod: "holder", DeviceIDs: []string{"card-4"}}},
	}
	// Repeated containers for one job merge, while another job on the same card remains visible.
	s.Bindings = append(s.Bindings, s.Bindings[0], Binding{
		Source: "kubelet", Namespace: "jobs", Pod: "other", DeviceIDs: []string{"card-4"}, Resolution: "resolved",
		Kubernetes: &KubernetesWorkload{Source: "kubernetes", Kind: "Job", Name: "other", UID: "other-uid"},
	})
	path := filepath.Join(t.TempDir(), "allocations.txt")
	if err := WriteHostSummary(path, &s); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	want := "Job | Source | Devices\n训练任务 | Crater | /dev/davinci4, /dev/nvidia5\nother | Kubernetes | /dev/davinci4\n\n" +
		"The devices listed above are already in use. Do not use them. If you need access, contact the corresponding job owner.\n"
	if text != want {
		t.Fatalf("unexpected summary:\n%s\nwant:\n%s", text, want)
	}
	stat, err := os.Stat(path)
	if err != nil || stat.Mode().Perm() != 0644 {
		t.Fatalf("node users cannot read summary: %v, %v", stat, err)
	}
	// Refresh replaces old job rows instead of appending or retaining them.
	s.Bindings = nil
	if err := WriteHostSummary(path, &s); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || len(data) != 0 {
		t.Fatalf("summary refresh: %s, %v", data, err)
	}
}

func TestHostSummaryTextKeepsUnknownAllocationsAndSanitizesMetadata(t *testing.T) {
	s := Snapshot{
		Node: "node-a", CollectedAt: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
		Sources:  map[string]Source{"kubelet": {Status: "error"}},
		Bindings: []Binding{{Source: "kubelet", Namespace: "jobs", Pod: "unknown", Resolution: "unresolved", Selectors: []string{"4", "5"}}},
	}
	text := hostSummaryText(&s)
	if want := "Job | Source | Devices\nunknown | Unknown | Unresolved\n"; !strings.HasPrefix(text, want) {
		t.Fatalf("unexpected summary: %q, want prefix %q", text, want)
	}
	s.Bindings[0].Kubernetes = &KubernetesWorkload{Source: "crater", Kind: "Job", Name: "safe", DisplayName: "name\x1b[2J\nforged row\u2028another row"}
	text = hostSummaryText(&s)
	if strings.ContainsAny(text, "\x1b\u2028") || strings.Contains(text, "\nforged row") {
		t.Fatalf("unsafe terminal output: %q", text)
	}
}
