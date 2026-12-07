package reservation

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestBatchReservesActualCardsAndReleasesOthers(t *testing.T) {
	cfg, in := fixture()
	f := &fakeAPI{node: in.Node}
	c := startBatch(t, cfg, &in, f)
	if len(f.created) != 8 {
		t.Fatalf("created %d, want 8 together", len(f.created))
	}
	for _, p := range f.created {
		quantity := p.Spec.Containers[0].Resources.Limits[gpuResource]
		if p.Namespace != cfg.Namespace || p.Spec.NodeName != cfg.Node || quantity.String() != "1" {
			t.Fatalf("invalid reservation: %+v", p)
		}
		if *p.Spec.AutomountServiceAccountToken || p.Annotations[APIsAnnotation] != "docker" {
			t.Fatal("credential or recovery settings missing")
		}
	}
	if s := advance(c, f, &in, 2); !s.Barrier || len(f.deleted) != 0 {
		t.Fatalf("released before allocation: %+v", s)
	}
	// Deliberately scramble assignment order: Pod order is not physical card order.
	for i, p := range f.pods {
		f.pods[i].Status.Phase = core.PodRunning
		in.Bindings = append(in.Bindings, assign(p, fmt.Sprintf("GPU-%d", (i+3)%8)))
	}
	if s := advance(c, f, &in, 2); s.Phase != "releasing" || len(f.deleted) != 6 {
		t.Fatalf("prune: %+v, deleted %d", s, len(f.deleted))
	}
	if s := advance(c, f, &in, 2); !s.Barrier {
		t.Fatal("barrier cleared before kubelet released deleted Pods")
	}
	in.Bindings = nil
	for _, p := range f.pods {
		for i, old := range f.created {
			if p.Name == old.Name {
				in.Bindings = append(in.Bindings, assign(p, fmt.Sprintf("GPU-%d", (i+3)%8)))
			}
		}
	}
	advance(c, f, &in, 2)
	s := advance(c, f, &in, 6)
	if s.Phase != "ready" || s.Barrier || len(f.pods) != 2 || fmt.Sprint(s.Held) != "[GPU-4 GPU-5]" {
		t.Fatalf("final: %+v", s)
	}
	q := f.node.Status.Allocatable[gpuResource]
	if q.String() != "8" {
		t.Fatal("allocatable changed")
	}
	q = f.node.Status.Capacity[gpuResource]
	if q.String() != "8" {
		t.Fatal("capacity changed")
	}
	// A fresh process takes over without creating replacements or opening a gap.
	c = &Controller{Config: cfg, API: f}
	if s := advance(c, f, &in, 1); s.Phase != "ready" || len(f.created) != 8 {
		t.Fatalf("restart: %+v", s)
	}
	// One of two external occupants exits: the remaining occupant retains both cards.
	in.External = append(in.External, in.External[0])
	advance(c, f, &in, 2)
	in.External = in.External[:1]
	if s := advance(c, f, &in, 2); len(f.pods) != 2 || s.Phase != "ready" {
		t.Fatalf("shared occupant: %+v", s)
	}
	// Loss of authoritative allocation data retains holders without banning scheduling.
	in.Node, in.Pods = f.node, f.pods
	s = c.Step(context.Background(), in, errors.New("kubelet unavailable"))
	if s.Phase != "degraded" || s.Barrier || len(f.pods) != 2 {
		t.Fatalf("source failure: %+v", s)
	}
	// Without current occupancy evidence, an optional source warning must not
	// retain old reservations or create a new node-wide barrier.
	in.External = nil
	in.Warnings = []string{"docker observation incomplete: connection refused"}
	if s := advance(c, f, &in, 2); s.Phase != "releasing" || s.Barrier || len(f.pods) != 0 {
		t.Fatalf("release all: %+v", s)
	}
	in.Bindings = nil
	advance(c, f, &in, 2)
	if s := advance(c, f, &in, 6); s.Barrier || s.Phase != "ready" {
		t.Fatalf("cleanup: %+v", s)
	}
}

func TestBoundBusinessMustFinishAllocationBeforeBatch(t *testing.T) {
	cfg, in := fixture()
	business := newPod(cfg, in.Node, gpuResource, nil)
	business.Name, business.UID, business.Labels = "business", "business-uid", nil
	f := &fakeAPI{node: in.Node, pods: []core.Pod{business}}
	c := &Controller{Config: cfg, API: f}
	advance(c, f, &in, 0)
	if s := advance(c, f, &in, 20); s.Phase != "waiting-for-allocation" || len(f.created) != 0 {
		t.Fatalf("in-flight: %+v", s)
	}
	in.Bindings = []observer.Binding{assign(business, "GPU-7")}
	advance(c, f, &in, 2)
	if s := advance(c, f, &in, 6); s.Phase != "acquiring" || len(f.created) != 7 {
		t.Fatalf("remaining cards: %+v / %d", s, len(f.created))
	}
}

func TestExistingAllocationsAreExcludedWhileOtherExternalCardsAreReserved(t *testing.T) {
	cfg, in := fixture()
	p := newPod(cfg, in.Node, gpuResource, nil)
	p.Name, p.UID, p.Labels = "business", "business-uid", nil
	p.Spec.Containers[0].Resources.Requests[gpuResource] = resource.MustParse("2")
	p.Spec.Containers[0].Resources.Limits[gpuResource] = resource.MustParse("2")
	f := &fakeAPI{node: in.Node, pods: []core.Pod{p}}
	in.Bindings = []observer.Binding{assign(p, "GPU-4"), assign(p, "GPU-5")}
	in.External[0].Selectors = []string{"all"}
	in.External = append(in.External, in.External[0])
	c := startBatch(t, cfg, &in, f)
	if len(f.created) != 6 {
		t.Fatalf("reserved %d cards; existing two-card allocation must be excluded", len(f.created))
	}
	ids := []string{"GPU-7", "GPU-0", "GPU-6", "GPU-2", "GPU-1", "GPU-3"}
	for i, held := range f.created {
		in.Bindings = append(in.Bindings, assign(held, ids[i]))
	}
	advance(c, f, &in, 2)
	s := advance(c, f, &in, 6)
	if s.Phase != "ready" || s.Barrier || len(s.Held) != 6 || len(s.Conflicts) != 2 || len(f.deleted) != 0 {
		t.Fatalf("did not converge alongside existing allocation: %+v", s)
	}
	// If only already-allocated cards overlap, there is no acquisition or barrier.
	in.External[0].Selectors = []string{"GPU-4", "GPU-5"}
	in.External = in.External[:1]
	f = &fakeAPI{node: in.Node, pods: []core.Pod{p}}
	f.node.Spec.Taints = nil
	in.Bindings = in.Bindings[:2]
	c = &Controller{Config: cfg, API: f}
	s = advance(c, f, &in, 0)
	if s.Phase != "ready" || s.Barrier || len(s.Conflicts) != 2 || f.patches != 0 || len(f.created) != 0 {
		t.Fatalf("existing conflict changed node scheduling: %+v", s)
	}
}

func TestPartialCreateFailureAdoptsSuccessfulPods(t *testing.T) {
	cfg, in := fixture()
	f := &fakeAPI{node: in.Node, failCreates: 3}
	c := &Controller{Config: cfg, API: f}
	advance(c, f, &in, 0)
	advance(c, f, &in, 2)
	if s := advance(c, f, &in, 6); s.Phase != "blocked" || len(f.created) != 5 {
		t.Fatalf("partial batch: %+v", s)
	}
	advance(c, f, &in, 2)
	if s := advance(c, f, &in, 6); s.Phase != "acquiring" || len(f.created) != 8 || len(f.deleted) != 0 {
		t.Fatalf("retry: %+v", s)
	}
}

func TestMissingPluginPoolDoesNotReleaseExistingHolders(t *testing.T) {
	cfg, in := fixture()
	p := newPod(cfg, in.Node, gpuResource, nil)
	p.Name, p.UID = "held", "held-uid"
	in.External, in.Pool = nil, nil
	f := &fakeAPI{node: in.Node, pods: []core.Pod{p}}
	c := &Controller{Config: cfg, API: f}
	if s := advance(c, f, &in, 0); s.Phase != "degraded" || s.Barrier || len(f.deleted) != 0 {
		t.Fatalf("pool failure lost protection: %+v", s)
	}
}

func TestLateBusinessAllocationCancelsOnlyUnallocatedSurplus(t *testing.T) {
	cfg, in := fixture()
	f := &fakeAPI{node: in.Node}
	c := startBatch(t, cfg, &in, f)
	p := newPod(cfg, in.Node, gpuResource, nil)
	p.Name, p.UID, p.Labels = "late-business", "business-uid", nil
	f.pods = append(f.pods, p)
	in.Bindings = []observer.Binding{assign(p, "GPU-7")}
	advance(c, f, &in, 2)
	s := advance(c, f, &in, 6)
	if s.Phase != "releasing" || !s.Barrier || len(f.deleted) != 1 || f.deleted[0].Name == p.Name {
		t.Fatalf("late allocation: %+v / %+v", s, f.deleted)
	}
}
