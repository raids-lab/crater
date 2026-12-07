package reservation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestNvidiaAuxiliaryFilesDoNotInvalidatePhysicalCardBindings(t *testing.T) {
	cfg, in := fixture()
	in.External = []observer.Binding{{Source: "process", Scope: "host", ProcessName: "vllm", Resource: "device-path", Selectors: []string{"/dev/nvidia-caps/nvidia-cap2", "/dev/nvidia0", "/dev/nvidia1"}}}
	v, err := buildView(in, cfg.Namespace)
	if err != nil || len(v.Targets) != 2 || !v.Targets["GPU-0"] || !v.Targets["GPU-1"] || len(v.Warnings) != 0 {
		t.Fatalf("physical cards were lost to auxiliary paths: %+v / %v", v, err)
	}
}

func TestOptionalSourceAndUnmappedBindingDoNotBlockKnownTargets(t *testing.T) {
	cfg, in := fixture()
	in.Warnings = []string{"docker observation incomplete: connection refused"}
	in.External = []observer.Binding{
		{Source: "process", Scope: "host", Resource: "device-path", Selectors: []string{"/dev/nvidia0", "/dev/unknown-accelerator"}},
		{Source: "docker", Resource: gpuResource, Selectors: []string{"count:2"}},
	}
	v, err := buildView(in, cfg.Namespace)
	if err != nil || len(v.Targets) != 1 || !v.Targets["GPU-0"] || len(v.Warnings) < 2 {
		t.Fatalf("partial observations blocked known card: %+v / %v", v, err)
	}
	in.External = nil
	f := &fakeAPI{node: in.Node}
	c := &Controller{Config: cfg, API: f}
	if s := advance(c, f, &in, 0); s.Phase != "ready" || s.Barrier || len(s.Warnings) != 1 || f.patches != 0 {
		t.Fatalf("missing optional source stopped scheduling: %+v", s)
	}
}

func TestNoAllocatableAcceleratorSkipsHostGraphics(t *testing.T) {
	cfg, in := fixture()
	in.Pool = nil
	in.Node.Status.Allocatable = core.ResourceList{}
	in.Node.Status.Capacity = core.ResourceList{}
	in.External = []observer.Binding{{Source: "process", Scope: "host", ProcessName: "Xorg", Resource: "device-path", Selectors: []string{"/dev/dri/card1"}}}
	in.Node.Spec.Taints = []core.Taint{{Key: BarrierKey, Value: cfg.Namespace, Effect: core.TaintEffectNoSchedule}}
	f := &fakeAPI{node: in.Node}
	c := &Controller{Config: cfg, API: f}
	if s := advance(c, f, &in, 0); s.Phase != "not-applicable" || s.Barrier || len(f.node.Spec.Taints) != 0 || len(f.created) != 0 {
		t.Fatalf("non-schedulable graphics device blocked node: %+v", s)
	}
}

func TestFailedAuthoritativeSampleClearsLegacyBarrier(t *testing.T) {
	cfg, in := fixture()
	in.Node.Spec.Taints = []core.Taint{{Key: BarrierKey, Value: cfg.Namespace, Effect: core.TaintEffectNoSchedule}}
	f := &fakeAPI{node: in.Node}
	c := &Controller{Config: cfg, API: f}
	s := c.Step(context.Background(), in, errors.New("kubelet unavailable"))
	if s.Phase != "degraded" || s.Barrier || len(f.node.Spec.Taints) != 0 || len(f.created) != 0 {
		t.Fatalf("missing observations left node banned: %+v", s)
	}
}

func TestPoolRejectsAmbiguousAndPartialMappings(t *testing.T) {
	for _, name := range []string{"duplicate", "partial", "capacity"} {
		t.Run(name, func(t *testing.T) {
			cfg, in := fixture()
			switch name {
			case "duplicate":
				in.Pool[1].Selectors = in.Pool[0].Selectors
			case "partial":
				in.Pool[1].Selectors = []string{"GPU-unknown"}
			case "capacity":
				in.Node.Status.Allocatable[gpuResource] = resource.MustParse("7")
			}
			f := &fakeAPI{node: in.Node}
			c := &Controller{Config: cfg, API: f}
			if s := advance(c, f, &in, 0); s.Phase != "degraded" || s.Barrier || len(f.created) != 0 {
				t.Fatalf("unsafe mapping: %+v", s)
			}
		})
	}
}

func TestExternalUseExcludesManagementBroadAccessAndKubernetes(t *testing.T) {
	cfg, in := fixture()
	p := core.Pod{}
	p.Name, p.Namespace, p.Spec.NodeName = "monitor", "system", cfg.Node
	p.Status.ContainerStatuses = []core.ContainerStatus{{ContainerID: "docker://kube-container"}}
	in.Pods = []core.Pod{p}
	in.External = []observer.Binding{
		{Source: "process", Scope: "host", ProcessName: "npu-smi", Resource: "device-path", Selectors: []string{"/dev/nvidia0"}},
		{Source: "process", Scope: "host", ProcessName: "nv-fabricmanage", Resource: "device-path", Selectors: []string{"/dev/nvidia6", "/dev/nvidia-nvswitch0"}},
		{Source: "process", Scope: "kubernetes", Resource: "device-path", Selectors: []string{"/dev/nvidia1"}},
		{Source: "docker", ContainerID: "kube-container", Resource: gpuResource, Selectors: []string{"GPU-2"}},
		{Source: "docker", Resource: "host-devices", Selectors: []string{"all"}},
		{Source: "docker", Resource: "device-path", Selectors: []string{"/dev/nvidiactl"}},
		{Source: "process", Scope: "host", ProcessName: "python", Resource: "device-path", Selectors: []string{"/dev/nvidia4"}},
		{Source: "docker", Resource: gpuResource, Selectors: []string{"GPU-4"}},
	}
	v, err := buildView(in, cfg.Namespace)
	if err != nil || len(v.Targets) != 1 || !v.Targets["GPU-4"] {
		t.Fatalf("targets=%v err=%v", v.Targets, err)
	}
}

func TestFabricManagerReleasesAnExistingFalseReservation(t *testing.T) {
	cfg, in := fixture()
	in.External = []observer.Binding{{Source: "process", Scope: "host", ProcessName: "nv-fabricmanage", Resource: "device-path", Selectors: []string{"/dev/nvidia6", "/dev/nvidia-nvlink"}}}
	p := newPod(cfg, in.Node, gpuResource, nil)
	p.Name, p.UID, p.Status.Phase = "fabric-false-holder", "fabric-false-uid", core.PodRunning
	in.Bindings = []observer.Binding{assign(p, "GPU-6")}
	f := &fakeAPI{node: in.Node, pods: []core.Pod{p}}
	c := &Controller{Config: cfg, API: f}
	s := advance(c, f, &in, 0)
	if s.Phase != "releasing" || s.Barrier || len(s.Targets) != 0 || len(f.pods) != 0 {
		t.Fatalf("management process retained a false reservation: %+v", s)
	}
}

func TestAscendAndSparseIndicesUsePhysicalIdentity(t *testing.T) {
	cfg, in := fixture()
	r := "huawei.com/Ascend910"
	in.Node.Status.Allocatable = core.ResourceList{core.ResourceName(r): resource.MustParse("2")}
	in.Devices = []observer.Device{
		{ID: "chip-a", Vendor: "ascend", Index: "4", DevicePath: "/dev/davinci4"},
		{ID: "chip-b", Vendor: "ascend", Index: "7", DevicePath: "/dev/davinci7"},
	}
	in.Pool = []observer.Binding{{Resource: r, Selectors: []string{"Ascend910-4"}}, {Resource: r, Selectors: []string{"Ascend910-7"}}}
	in.External = []observer.Binding{{Source: "docker", Resource: "device-path", Selectors: []string{"/dev/davinci7"}}}
	v, err := buildView(in, cfg.Namespace)
	if err != nil || len(v.Targets) != 1 || !v.Targets["chip-b"] || v.Cards["chip-b"].PluginID != "Ascend910-7" {
		t.Fatalf("view=%+v err=%v", v, err)
	}
}

func TestIluvatarReplicasPreservePluginIDsAndRejectSharedPools(t *testing.T) {
	cfg, in := fixture()
	const r = "iluvatar.com/gpu"
	in.Node.Status.Capacity = core.ResourceList{r: resource.MustParse("8")}
	in.Node.Status.Allocatable = in.Node.Status.Capacity.DeepCopy()
	for i := range in.Devices {
		d := &in.Devices[i]
		d.Vendor, d.DevicePath = "iluvatar", "/dev/iluvatar"+d.Index
		in.Pool[i] = observer.Binding{Resource: r, Selectors: []string{d.ID + "::0"}}
	}
	in.External = []observer.Binding{{Source: "docker", Resource: "device-path", Selectors: []string{"/dev/iluvatar4"}}}
	v, err := buildView(in, cfg.Namespace)
	if err != nil || len(v.Cards) != 8 || len(v.Targets) != 1 || !v.Targets["GPU-4"] {
		t.Fatalf("single replica per physical device failed: %+v / %v", v, err)
	}
	for id, card := range v.Cards {
		if card.PluginID != id+"::0" {
			t.Fatalf("lost plugin ID: %+v", card)
		}
	}
	// PodResources keeps the suffixed ID when a holder receives its device.
	p := newPod(cfg, in.Node, r, nil)
	p.Name, p.UID, p.Status.Phase = "hold-iluvatar", "holder-uid", core.PodRunning
	in.Pods = []core.Pod{p}
	in.Bindings = []observer.Binding{{Namespace: p.Namespace, Pod: p.Name, Container: "hold", Resource: r, Selectors: []string{"GPU-4::0"}}}
	v, err = buildView(in, cfg.Namespace)
	if err != nil || v.Held["GPU-4"] != p.Name {
		t.Fatalf("holder was not matched to its physical device: %+v / %v", v, err)
	}
	in.Node.Status.Allocatable[r] = resource.MustParse("16")
	for _, d := range in.Devices {
		in.Pool = append(in.Pool, observer.Binding{Resource: r, Selectors: []string{d.ID + "::1"}})
	}
	if _, err := buildView(in, cfg.Namespace); err == nil || !strings.Contains(err.Error(), "sharing is unsupported") {
		t.Fatalf("shared replicas were accepted as separate physical devices: %v", err)
	}
}

func TestBarrierPreservesOtherTaintsAndDetectsConcurrentEdit(t *testing.T) {
	cfg, in := fixture()
	other := core.Taint{Key: "operator.example/maintenance", Effect: core.TaintEffectNoSchedule}
	in.Node.Spec.Unschedulable = true
	in.Node.Spec.Taints = []core.Taint{other}
	f := &fakeAPI{node: in.Node}
	if err := setBarrier(context.Background(), f, in.Node, cfg.Namespace, true); err != nil {
		t.Fatal(err)
	}
	if !f.node.Spec.Unschedulable || len(f.node.Spec.Taints) != 2 || f.node.Spec.Taints[0] != other {
		t.Fatal("overwrote operator settings")
	}
	stale := *f.node.DeepCopy()
	f.node.ResourceVersion = "concurrent-update"
	if err := setBarrier(context.Background(), f, stale, cfg.Namespace, false); err == nil {
		t.Fatal("stale patch accepted")
	}
	if err := setBarrier(context.Background(), f, f.node, cfg.Namespace, false); err != nil {
		t.Fatal(err)
	}
	if len(f.node.Spec.Taints) != 1 || f.node.Spec.Taints[0] != other || !f.node.Spec.Unschedulable {
		t.Fatal("removed unrelated settings")
	}
	f.node.Spec.Taints = append(f.node.Spec.Taints, core.Taint{Key: BarrierKey, Value: "another-namespace", Effect: core.TaintEffectNoSchedule})
	if err := setBarrier(context.Background(), f, f.node, cfg.Namespace, false); err == nil {
		t.Fatal("removed another controller's barrier")
	}
}

func TestDeleteRejectsForeignNamespaceOrNodeUID(t *testing.T) {
	cfg, in := fixture()
	p := newPod(cfg, in.Node, gpuResource, nil)
	p.Name, p.UID = "foreign", "uid"
	for _, mutate := range []func(*core.Pod){func(p *core.Pod) { p.Namespace = "other" }, func(p *core.Pod) { p.Labels[NodeLabel] = "old-node" }} {
		foreign := *p.DeepCopy()
		mutate(&foreign)
		f := &fakeAPI{node: in.Node, pods: []core.Pod{foreign}}
		if err := deleteBatch(context.Background(), f, cfg, in.Node, []core.Pod{foreign}); err == nil || len(f.deleted) != 0 {
			t.Fatal("foreign Pod was deleted")
		}
	}
}
