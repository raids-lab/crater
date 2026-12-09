package reservation

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func setFault(in *Input, index int, xid float64) {
	at := in.ObservedAt
	in.Devices[index].HealthObservedAt = &at
	in.Devices[index].Evidence = []observer.Metric{{Name: "DCGM_FI_DEV_XID_ERRORS", Value: xid}}
}

func TestConfirmedFaultAcquiresExactReservationWithoutExternalUse(t *testing.T) {
	cfg, in := fixture()
	in.External = nil
	setFault(&in, 4, 79)
	f := &fakeAPI{node: in.Node}
	c := startBatch(t, cfg, &in, f)
	if len(f.created) != 8 {
		t.Fatalf("created %d", len(f.created))
	}
	for i, p := range f.pods {
		f.pods[i].Status.Phase = core.PodRunning
		in.Bindings = append(in.Bindings, assign(p, fmt.Sprintf("GPU-%d", i)))
	}
	if s := advance(c, f, &in, 2); s.Phase != "releasing" || len(f.pods) != 1 {
		t.Fatalf("prune: %+v / %d", s, len(f.pods))
	}
	in.Bindings = []observer.Binding{assign(f.pods[0], "GPU-4")}
	advance(c, f, &in, 2)
	s := advance(c, f, &in, 6)
	if s.Phase != "ready" || s.Barrier || len(s.Faults) != 1 || s.Faults[0].State != "reserved" {
		t.Fatalf("fault not reserved: %+v", s)
	}
}

func TestBusinessUnhealthyCardDoesNotBlockHealthyReservations(t *testing.T) {
	cfg, in := fixture()
	p := newPod(cfg, in.Node, gpuResource, nil)
	p.Name, p.UID, p.Labels = "business", "business-uid", nil
	p.Status.Phase = core.PodRunning
	in.Pool = in.Pool[:7]
	in.Node.Status.Allocatable[gpuResource] = resource.MustParse("7")
	in.Bindings = []observer.Binding{assign(p, "GPU-7")}
	f := &fakeAPI{node: in.Node, pods: []core.Pod{p}}
	c := startBatch(t, cfg, &in, f)
	if len(f.created) != 7 {
		t.Fatalf("created %d", len(f.created))
	}
	s := c.Status()
	if fmt.Sprint(s.Unavailable) != "[GPU-7]" {
		t.Fatalf("lost unavailable assignment: %+v", s)
	}
}

func TestUnhealthyDuringSweepReleasesSurplusHealthyReservations(t *testing.T) {
	cfg, in := fixture()
	f := &fakeAPI{node: in.Node}
	c := startBatch(t, cfg, &in, f)
	for i, p := range f.pods {
		f.pods[i].Status.Phase = core.PodRunning
		in.Bindings = append(in.Bindings, assign(p, fmt.Sprintf("GPU-%d", i)))
	}
	in.Pool = in.Pool[:7]
	f.node.Status.Allocatable[gpuResource] = resource.MustParse("7")
	s := advance(c, f, &in, 2)
	if s.Phase != "releasing" || len(f.deleted) != 6 || len(f.pods) != 2 {
		t.Fatalf("surplus retained: %+v / remaining %d", s, len(f.pods))
	}
	in.Bindings = nil
	for _, p := range f.pods {
		for i, old := range f.created {
			if p.Name == old.Name {
				in.Bindings = append(in.Bindings, assign(p, fmt.Sprintf("GPU-%d", i)))
			}
		}
	}
	advance(c, f, &in, 2)
	if s = advance(c, f, &in, 6); s.Barrier || s.Phase != "ready" {
		t.Fatalf("did not recover healthy pool: %+v", s)
	}
}

func TestAcquisitionTimeoutSurvivesRestartAndRequiresExplicitRetry(t *testing.T) {
	cfg, in := fixture()
	cfg.StatePath = filepath.Join(t.TempDir(), "reservations.json")
	cfg.Timeout = 30 * time.Second
	f := &fakeAPI{node: in.Node}
	c := startBatch(t, cfg, &in, f)
	c = &Controller{Config: cfg, API: f} // Losing memory must not reset the deadline.
	s := advance(c, f, &in, 3600)
	if s.Phase != "reservation-failed" || s.Barrier || !s.RetryRequired || len(f.pods) != 0 {
		t.Fatalf("timeout: %+v / %d", s, len(f.pods))
	}
	c = &Controller{Config: cfg, API: f}
	if s = advance(c, f, &in, 5); s.Barrier || len(f.created) != 8 || !s.RetryRequired {
		t.Fatalf("restarted failed attempt: %+v", s)
	}
	f.node.Annotations = map[string]string{RetryAnnotation: "operator-retry-1"}
	advance(c, f, &in, 2)
	advance(c, f, &in, 2)
	if s = advance(c, f, &in, 6); s.Phase != "acquiring" || len(f.created) != 16 {
		t.Fatalf("explicit retry failed: %+v / %d", s, len(f.created))
	}
}

func TestFaultRecoversAutomaticallyAndKeepsHistory(t *testing.T) {
	cfg, in := fixture()
	cfg.StatePath = filepath.Join(t.TempDir(), "reservations.json")
	in.External = nil
	setFault(&in, 4, 79)
	p := newPod(cfg, in.Node, gpuResource, nil)
	p.Name, p.UID, p.Status.Phase = "held", "held-uid", core.PodRunning
	in.Bindings = []observer.Binding{assign(p, "GPU-4")}
	f := &fakeAPI{node: in.Node, pods: []core.Pod{p}}
	c := &Controller{Config: cfg, API: f}
	s := advance(c, f, &in, 0)
	if len(s.Faults) != 1 {
		t.Fatalf("fault missing: %+v", s)
	}
	since := s.Faults[0].Since
	// Lost health metrics and a process restart cannot release the reservation.
	in.Devices[4].Evidence = nil
	in.Devices[4].HealthObservedAt = nil
	c = &Controller{Config: cfg, API: f}
	s = advance(c, f, &in, 300)
	if len(s.Faults) != 1 || len(f.pods) != 1 || !s.Faults[0].Since.Equal(since) {
		t.Fatalf("lost durable fault: %+v", s)
	}
	setFault(&in, 4, 0)
	firstHealthy := in.ObservedAt
	s = advance(c, f, &in, 2)
	if len(s.Faults) != 1 || len(f.pods) != 1 {
		t.Fatal("released on the first healthy sample")
	}
	advance(c, f, &in, 60)
	setFault(&in, 4, 0)
	in.Devices[4].Evidence[0].SampleTime = &firstHealthy
	s = advance(c, f, &in, 2)
	if len(s.Faults) != 1 || len(f.pods) != 1 {
		t.Fatal("repeated cached sample accepted as recovery")
	}
	in.Devices[4].Evidence = nil
	advance(c, f, &in, 2)
	setFault(&in, 4, 0)
	s = advance(c, f, &in, 60)
	if len(s.Faults) != 1 || len(f.pods) != 1 {
		t.Fatal("missing metrics did not restart recovery confirmation")
	}
	setFault(&in, 4, 0)
	s = advance(c, f, &in, 2)
	if len(s.Faults) != 0 || len(f.pods) != 0 || s.Phase != "releasing" || len(s.Recovered) != 1 {
		t.Fatalf("automatic recovery failed: %+v", s)
	}
	recovered := s.Recovered[0]
	if recovered.DeviceID != "GPU-4" || !recovered.Since.Equal(since) || !recovered.RecoveredAt.Equal(s.ObservedAt) ||
		len(recovered.Evidence) != 1 || *recovered.Evidence[0].Value != 79 {
		t.Fatalf("incomplete fault history: %+v", recovered)
	}
	// A new fault starts a separate incident, even after a restart.
	in.Bindings = nil
	c = &Controller{Config: cfg, API: f}
	advance(c, f, &in, 2)
	setFault(&in, 4, 79)
	s = advance(c, f, &in, 2)
	if len(s.Faults) != 1 || !s.Faults[0].Since.After(recovered.RecoveredAt) || len(s.Recovered) != 1 {
		t.Fatalf("recurrence or persisted history lost: %+v", s)
	}
}

func TestEmptyAndUnresolvedPoolsAreNotNoAcceleratorNodes(t *testing.T) {
	for _, mode := range []string{"empty", "unresolved"} {
		t.Run(mode, func(t *testing.T) {
			cfg, in := fixture()
			if mode == "empty" {
				in.Pool = nil
			} else {
				in.Devices = nil
			}
			f := &fakeAPI{node: in.Node}
			c := &Controller{Config: cfg, API: f}
			s := advance(c, f, &in, 0)
			if s.Phase != "degraded" || s.Barrier || len(f.created) != 0 {
				t.Fatalf("pool error hidden: %+v", s)
			}
		})
	}
}

func TestAllUnhealthyPoolDoesNotAcquireFaultPlaceholders(t *testing.T) {
	cfg, in := fixture()
	in.External = nil
	in.Pool = nil
	in.Node.Status.Allocatable[gpuResource] = resource.MustParse("0")
	setFault(&in, 4, 79)
	f := &fakeAPI{node: in.Node}
	c := &Controller{Config: cfg, API: f}
	s := advance(c, f, &in, 0)
	if s.Phase != "ready" || s.Barrier || len(f.created) != 0 || len(s.Faults) != 1 || s.Faults[0].State != "not-allocatable" {
		t.Fatalf("already unavailable fault should not be reserved: %+v", s)
	}
}
