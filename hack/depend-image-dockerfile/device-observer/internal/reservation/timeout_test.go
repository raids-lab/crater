package reservation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestTimeoutKeepsOnlyConfirmedTargetReservations(t *testing.T) {
	cfg, in := fixture()
	cfg.Timeout = 20 * time.Second
	f := &fakeAPI{node: in.Node}
	c := startBatch(t, cfg, &in, f)
	p := f.pods[0]
	f.pods[0].Status.Phase = core.PodRunning
	in.Bindings = []observer.Binding{assign(p, "GPU-4")}
	s := advance(c, f, &in, 30)
	if s.Barrier || s.Phase != "reservation-failed" || len(f.pods) != 1 || f.pods[0].Name != p.Name || len(f.deleted) != 7 {
		t.Fatalf("timeout lost targets or retained unknown holders: %+v", s)
	}
}

func TestFaultAllocationFailureReleasesOtherCardsAndReportsUnprotected(t *testing.T) {
	cfg, in := fixture()
	cfg.Timeout = 20 * time.Second
	in.External = nil
	setFault(&in, 4, 79)
	f := &fakeAPI{node: in.Node}
	c := startBatch(t, cfg, &in, f)
	// Seven healthy cards allocate normally; the faulty target cannot allocate.
	ids := []string{"GPU-0", "GPU-1", "GPU-2", "GPU-3", "GPU-5", "GPU-6", "GPU-7"}
	for i, id := range ids {
		f.pods[i].Status.Phase = core.PodRunning
		in.Bindings = append(in.Bindings, assign(f.pods[i], id))
	}
	s := advance(c, f, &in, 30)
	if s.Barrier || s.Phase != "reservation-failed" || len(f.pods) != 0 || len(s.Faults) != 1 || s.Faults[0].State != "unprotected" {
		t.Fatalf("fault allocation failure stranded healthy cards or hid the fault: %+v", s)
	}
	if len(c.state.Faults) != 1 {
		t.Fatal("failed allocation cleared the fault record")
	}
}

func TestDeletionCannotKeepTemporaryBarrierForever(t *testing.T) {
	cfg, in := fixture()
	cfg.Timeout = 20 * time.Second
	f := &fakeAPI{node: in.Node}
	c := startBatch(t, cfg, &in, f)
	for i := range f.pods {
		at := meta.NewTime(in.ObservedAt)
		f.pods[i].DeletionTimestamp = &at
	}
	in.External = nil
	s := advance(c, f, &in, 30)
	if s.Barrier || s.Phase != "reservation-failed" {
		t.Fatalf("terminating reservations held barrier forever: %+v", s)
	}
}

func TestSourceFailureReportsPersistedFaultAsUnknown(t *testing.T) {
	cfg, in := fixture()
	cfg.StatePath = filepath.Join(t.TempDir(), "state.json")
	in.External = nil
	setFault(&in, 4, 79)
	f := &fakeAPI{node: in.Node}
	c := &Controller{Config: cfg, API: f}
	advance(c, f, &in, 0)
	c = &Controller{Config: cfg, API: f}
	in.Node = f.node
	s := c.Step(context.Background(), in, errors.New("kubelet unavailable"))
	if s.Phase != "degraded" || len(s.Faults) != 1 || s.Faults[0].State != "unknown" || s.Barrier {
		t.Fatalf("fault disappeared with source failure: %+v", s)
	}
}

func TestForeignNodeStateIsRejectedBeforePublishingFaults(t *testing.T) {
	cfg, in := fixture()
	cfg.StatePath = filepath.Join(t.TempDir(), "state.json")
	foreign := controlState{Version: 1, Node: in.Node.Name, NodeUID: "previous-node-uid", Faults: map[string]FaultStatus{"GPU-4": {DeviceID: "GPU-4", Token: "old-token"}}}
	if err := observer.WriteState(cfg.StatePath, foreign, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeAPI{node: in.Node}
	c := &Controller{Config: cfg, API: f}
	s := advance(c, f, &in, 0)
	if s.Phase != "degraded" || len(s.Faults) != 0 || len(f.created) != 0 || s.Barrier {
		t.Fatalf("foreign state used: %+v", s)
	}
	after, err := os.ReadFile(cfg.StatePath)
	if err != nil || string(before) != string(after) {
		t.Fatal("foreign state was overwritten")
	}
}
