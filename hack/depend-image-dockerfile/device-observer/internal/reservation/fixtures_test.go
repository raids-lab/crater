package reservation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const gpuResource = "nvidia.com/gpu"

func fixture() (Config, Input) {
	cfg := Config{Node: "node-a", Namespace: "observer-ns", Image: "registry.k8s.io/pause:3.10", Interval: 2 * time.Second, Settle: 5 * time.Second}
	in := Input{ObservedAt: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), Node: core.Node{
		ObjectMeta: meta.ObjectMeta{Name: cfg.Node, UID: "node-uid", ResourceVersion: "1"},
		Status:     core.NodeStatus{Capacity: core.ResourceList{gpuResource: resource.MustParse("8")}, Allocatable: core.ResourceList{gpuResource: resource.MustParse("8")}},
	}, RuntimeAPIs: []string{"docker"}}
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("GPU-%d", i)
		in.Devices = append(in.Devices, observer.Device{ID: id, Vendor: "nvidia", Index: strconv.Itoa(i), DevicePath: fmt.Sprintf("/dev/nvidia%d", i), Observation: "reporting"})
		in.Pool = append(in.Pool, observer.Binding{Resource: gpuResource, Selectors: []string{id}})
	}
	in.External = []observer.Binding{{Source: "docker", ContainerID: "external", Resource: gpuResource, Selectors: []string{"GPU-4", "GPU-5"}}}
	return cfg, in
}

type fakeAPI struct {
	mu               sync.Mutex
	node             core.Node
	pods             []core.Pod
	created, deleted []core.Pod
	patches          int
	createAttempts   int
	failCreates      int
}

func (f *fakeAPI) Request(_ context.Context, method, path, contentType string, body, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch method {
	case http.MethodPatch:
		f.patches++
		data, _ := json.Marshal(body)
		var ops []struct {
			Op, Path string
			Value    json.RawMessage
		}
		if err := json.Unmarshal(data, &ops); err != nil {
			return err
		}
		if contentType != "application/json-patch+json" || len(ops) != 3 || ops[0].Path != "/metadata/uid" || ops[1].Path != "/metadata/resourceVersion" {
			return fmt.Errorf("unsafe node patch")
		}
		var uid types.UID
		var version string
		_ = json.Unmarshal(ops[0].Value, &uid)
		_ = json.Unmarshal(ops[1].Value, &version)
		if uid != f.node.UID || version != f.node.ResourceVersion {
			return fmt.Errorf("node changed concurrently")
		}
		if err := json.Unmarshal(ops[2].Value, &f.node.Spec.Taints); err != nil {
			return err
		}
		f.node.ResourceVersion += "1"
	case http.MethodPost:
		f.createAttempts++
		if f.failCreates > 0 {
			f.failCreates--
			return fmt.Errorf("injected create failure")
		}
		p := body.(core.Pod)
		p.Name, p.UID = fmt.Sprintf("hold-%d", f.createAttempts), types.UID(fmt.Sprintf("pod-%d", f.createAttempts))
		p.Status.Phase = core.PodPending
		f.pods = append(f.pods, p)
		f.created = append(f.created, p)
	case http.MethodDelete:
		options := body.(meta.DeleteOptions)
		if options.Preconditions == nil || options.Preconditions.UID == nil {
			return fmt.Errorf("delete missing UID")
		}
		for i, p := range f.pods {
			if strings.HasSuffix(path, "/"+p.Name) && *options.Preconditions.UID == p.UID {
				f.deleted = append(f.deleted, p)
				f.pods = append(f.pods[:i], f.pods[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("delete unknown Pod")
	default:
		return fmt.Errorf("unexpected API method %s", method)
	}
	return nil
}

func advance(c *Controller, f *fakeAPI, in *Input, seconds int) Status {
	in.ObservedAt = in.ObservedAt.Add(time.Duration(seconds) * time.Second)
	in.Node, in.Pods = *f.node.DeepCopy(), append([]core.Pod{}, f.pods...)
	return c.Step(context.Background(), *in, nil)
}

func assign(p core.Pod, id string) observer.Binding {
	return observer.Binding{Source: "kubelet", Namespace: p.Namespace, Pod: p.Name, Container: "hold", Resource: gpuResource, Selectors: []string{id}}
}

func startBatch(t *testing.T, cfg Config, in *Input, f *fakeAPI) *Controller {
	t.Helper()
	c := &Controller{Config: cfg, API: f}
	if s := advance(c, f, in, 0); s.Phase != "settling" {
		t.Fatalf("initial barrier: %+v", s)
	}
	advance(c, f, in, 2)
	if s := advance(c, f, in, 6); s.Phase != "acquiring" {
		t.Fatalf("batch: %+v", s)
	}
	return c
}
