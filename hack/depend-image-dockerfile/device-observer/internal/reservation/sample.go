package reservation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
)

type Sampler struct {
	API                                                  Kubernetes
	Config                                               Config
	PodSocket, DockerSocket, PodmanSockets, Proc, Passwd string
	Inventory                                            func() *observer.Snapshot
	InventoryMaxAge                                      time.Duration
}

// Sample refreshes allocation and external use independently of slow health
// exporters. Optional source failures remain warnings; allocation decisions use
// the available positive evidence and the authoritative kubelet allocation pool.
func (s *Sampler) Sample(ctx context.Context) (Input, error) {
	in := Input{ObservedAt: time.Now().UTC()}
	var wg sync.WaitGroup
	var process, runtime []observer.Binding
	var sources map[string]observer.Source
	errs := make([]error, 2)
	var processErr error
	wg.Add(4)
	go func() {
		defer wg.Done()
		in.Node, in.Pods, errs[0] = readNodePods(ctx, s.API, s.Config.Node)
		if errs[0] != nil {
			return
		}
		// Terminal reservations must also be recovered, without reading unrelated
		// completed jobs. A separate list keeps the regular node query bounded.
		q := url.Values{"fieldSelector": {"spec.nodeName=" + s.Config.Node}, "labelSelector": {"app.kubernetes.io/managed-by=" + ManagedBy + ",app.kubernetes.io/component=" + Component}}
		var owned core.PodList
		errs[0] = s.API.Request(ctx, http.MethodGet, "/api/v1/namespaces/"+url.PathEscape(s.Config.Namespace)+"/pods?"+q.Encode(), "", nil, &owned)
		byUID := map[string]core.Pod{}
		for _, p := range in.Pods {
			byUID[string(p.UID)] = p
		}
		for _, p := range owned.Items {
			byUID[string(p.UID)] = p
		}
		in.Pods = nil
		for _, p := range byUID {
			in.Pods = append(in.Pods, p)
		}
	}()
	go func() {
		defer wg.Done()
		in.Bindings, in.Pool, errs[1] = observer.KubeletAllocationState(ctx, s.PodSocket)
	}()
	go func() {
		defer wg.Done()
		process, processErr = observer.ProcessBindings(ctx, s.Proc, s.Passwd)
	}()
	go func() {
		defer wg.Done()
		runtime, sources = observer.ContainerBindings(ctx, s.DockerSocket, s.PodmanSockets)
	}()
	wg.Wait()
	if processErr != nil {
		in.Warnings = append(in.Warnings, "process observation incomplete: "+processErr.Error())
	}
	for _, name := range []string{"docker", "podman"} {
		source := sources[name]
		if source.Status == "ok" {
			in.RuntimeAPIs = append(in.RuntimeAPIs, name)
		}
		absent := source.Status == "unavailable" && source.Message == "No optional "+name+" API socket is available"
		if source.Status != "ok" && !absent {
			in.Warnings = append(in.Warnings, fmt.Sprintf("%s observation incomplete: %s %s", name, source.Message, source.Error))
		}
	}
	in.External = append(process, runtime...)
	snapshot := s.Inventory()
	if snapshot == nil || in.ObservedAt.Sub(snapshot.CollectedAt) > s.InventoryMaxAge {
		return in, errors.Join(append(errs, fmt.Errorf("device inventory is unavailable or stale"))...)
	}
	in.Devices = snapshot.Devices
	return in, errors.Join(errs...)
}
