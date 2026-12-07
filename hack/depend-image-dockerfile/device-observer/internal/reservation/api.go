package reservation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func barrierPresent(n core.Node, namespace string) (bool, error) {
	for _, t := range n.Spec.Taints {
		if t.Key == BarrierKey {
			if t.Value != namespace || t.Effect != core.TaintEffectNoSchedule {
				return false, fmt.Errorf("reservation barrier is owned by another configuration")
			}
			return true, nil
		}
	}
	return false, nil
}

// setBarrier replaces only the taint list, guarded by UID and resourceVersion.
// It never changes node capacity, health, spec.unschedulable or other taints.
func setBarrier(ctx context.Context, api Kubernetes, n core.Node, namespace string, want bool) error {
	present, err := barrierPresent(n, namespace)
	if err != nil || present == want {
		return err
	}
	taints := []core.Taint{}
	for _, t := range n.Spec.Taints {
		if t.Key != BarrierKey {
			taints = append(taints, t)
		}
	}
	if want {
		taints = append(taints, core.Taint{Key: BarrierKey, Value: namespace, Effect: core.TaintEffectNoSchedule})
	}
	patch := []map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": n.UID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": n.ResourceVersion},
		{"op": "add", "path": "/spec/taints", "value": taints},
	}
	return api.Request(ctx, http.MethodPatch, "/api/v1/nodes/"+url.PathEscape(n.Name), "application/json-patch+json", patch, nil)
}

func readNodePods(ctx context.Context, api Kubernetes, node string) (core.Node, []core.Pod, error) {
	var n core.Node
	if err := api.Request(ctx, http.MethodGet, "/api/v1/nodes/"+url.PathEscape(node), "", nil, &n); err != nil {
		return n, nil, err
	}
	q := url.Values{"fieldSelector": {"spec.nodeName=" + node + ",status.phase!=Succeeded,status.phase!=Failed"}}
	var pods core.PodList
	err := api.Request(ctx, http.MethodGet, "/api/v1/pods?"+q.Encode(), "", nil, &pods)
	return n, pods.Items, err
}

func createBatch(ctx context.Context, api Kubernetes, cfg Config, n core.Node, resources, runtimeAPIs []string) error {
	var wg sync.WaitGroup
	errs := make([]error, len(resources))
	for i, r := range resources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := newPod(cfg, n, r, runtimeAPIs)
			errs[i] = api.Request(ctx, http.MethodPost, "/api/v1/namespaces/"+url.PathEscape(cfg.Namespace)+"/pods", "application/json", p, nil)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

func deleteBatch(ctx context.Context, api Kubernetes, cfg Config, n core.Node, pods []core.Pod) error {
	for _, p := range pods {
		if !ownedPod(p, n, cfg.Namespace) {
			return fmt.Errorf("refusing to delete unowned Pod %s", podKey(p))
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, len(pods))
	for i, p := range pods {
		wg.Add(1)
		go func() {
			defer wg.Done()
			zero := int64(0)
			options := meta.DeleteOptions{GracePeriodSeconds: &zero, Preconditions: &meta.Preconditions{UID: &p.UID}}
			err := api.Request(ctx, http.MethodDelete, "/api/v1/namespaces/"+url.PathEscape(p.Namespace)+"/pods/"+url.PathEscape(p.Name), "application/json", options, nil)
			var response *observer.APIError
			if errors.As(err, &response) && response.StatusCode == http.StatusNotFound {
				err = nil
			}
			errs[i] = err
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}
