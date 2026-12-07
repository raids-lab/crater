package observer

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// KubernetesWorkload records declared provenance, not Crater database identity.
type KubernetesWorkload struct {
	Source      string `json:"source"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	UID         string `json:"uid,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	User        string `json:"user,omitempty"`
	Evidence    string `json:"evidence"`
}

type PodMetadata struct {
	Metadata struct {
		Name, Namespace, UID string
		CreationTimestamp    time.Time
		Labels, Annotations  map[string]string
		OwnerReferences      []struct {
			APIVersion, Kind, Name, UID string
			Controller                  bool
		}
	}
	Spec   struct{ NodeName string }
	Status struct {
		ContainerStatuses, InitContainerStatuses []ContainerMetadata
	}
}

type ContainerMetadata struct{ ContainerID string }

// NodePods uses the same read-only Kubernetes access as exporter discovery.
func (c *ClusterClient) NodePods(ctx context.Context, node string) ([]PodMetadata, error) {
	q := url.Values{"fieldSelector": {"spec.nodeName=" + node}}
	var list struct{ Items []PodMetadata }
	if err := c.Request(ctx, http.MethodGet, "/api/v1/pods?"+q.Encode(), "", nil, &list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

func AnnotatePodBindings(bindings []Binding, pods []PodMetadata, node string, collectedAt time.Time) {
	byName := map[string]PodMetadata{}
	for _, p := range pods {
		if p.Spec.NodeName == node && !p.Metadata.CreationTimestamp.After(collectedAt) {
			byName[p.Metadata.Namespace+"/"+p.Metadata.Name] = p
		}
	}
	for i := range bindings {
		b := &bindings[i]
		if !strings.HasPrefix(b.Source, "kubelet") {
			continue
		}
		b.Kubernetes = &KubernetesWorkload{Source: "unknown", Kind: "Pod", Name: b.Pod, Evidence: "metadata-unavailable"}
		p, found := byName[b.Namespace+"/"+b.Pod]
		if !found || (b.PodUID != "" && b.PodUID != p.Metadata.UID) {
			continue
		}
		b.PodUID = p.Metadata.UID
		b.Kubernetes = declaredWorkload(p)
	}
}

func declaredWorkload(p PodMetadata) *KubernetesWorkload {
	m := p.Metadata
	w := &KubernetesWorkload{Source: "kubernetes", Kind: "Pod", Name: m.Name, UID: m.UID, Evidence: "pod-metadata"}
	volcano := false
	for _, o := range m.OwnerReferences {
		if o.Controller {
			w.Kind, w.Name, w.UID = o.Kind, o.Name, o.UID
			volcano = o.APIVersion == "batch.volcano.sh/v1alpha1" && o.Kind == "Job"
			break
		}
	}
	const prefix = "crater.raids.io/"
	marked := false
	for _, key := range []string{"task-type", "task-user", "task-account", "base-url"} {
		_, exists := m.Labels[prefix+key]
		marked = marked || exists
	}
	for _, key := range []string{"task-name", "user"} {
		_, exists := m.Annotations[prefix+key]
		marked = marked || exists
	}
	if marked {
		w.Source, w.Evidence = "unknown", "incomplete-crater-metadata"
		user := m.Labels[prefix+"task-user"]
		name := m.Annotations[prefix+"task-name"]
		if volcano && w.UID != "" && m.Labels[prefix+"task-type"] != "" && user != "" && name != "" &&
			(m.Annotations[prefix+"user"] == "" || m.Annotations[prefix+"user"] == user) {
			w.Source, w.Evidence = "crater", "pod-metadata"
			w.DisplayName, w.User = name, user
		}
	}
	return w
}
