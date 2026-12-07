package reservation

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	"google.golang.org/grpc"
	core "k8s.io/api/core/v1"
	podresources "k8s.io/kubelet/pkg/apis/podresources/v1"
)

type resourceServer struct {
	podresources.UnimplementedPodResourcesListerServer
}

func (resourceServer) List(context.Context, *podresources.ListPodResourcesRequest) (*podresources.ListPodResourcesResponse, error) {
	return &podresources.ListPodResourcesResponse{}, nil
}
func (resourceServer) GetAllocatableResources(context.Context, *podresources.AllocatableResourcesRequest) (*podresources.AllocatableResourcesResponse, error) {
	return &podresources.AllocatableResourcesResponse{Devices: []*podresources.ContainerDevices{{ResourceName: gpuResource, DeviceIds: []string{"GPU-4", "GPU-5"}}}}, nil
}

type readAPI struct {
	node core.Node
	pods []core.Pod
}

func (a readAPI) Request(_ context.Context, method, path, _ string, _ any, out any) error {
	if method != "GET" {
		return fmt.Errorf("read-only API received %s", method)
	}
	var value any = core.PodList{Items: a.pods}
	if strings.HasPrefix(path, "/api/v1/nodes/") {
		value = a.node
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func TestSampleRuntimeFailureIsOnlyAWarningEvenAfterRestart(t *testing.T) {
	cfg, in := fixture()
	dir := t.TempDir()
	// Unix sockets have a short platform path limit; keep the temporary basename short.
	socketDir, err := os.MkdirTemp("", "reserve-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(socketDir)
	socket := filepath.Join(socketDir, "p.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	podresources.RegisterPodResourcesListerServer(server, resourceServer{})
	go server.Serve(listener)
	defer server.Stop()
	passwd := filepath.Join(dir, "passwd")
	if err := os.WriteFile(passwd, nil, 0600); err != nil {
		t.Fatal(err)
	}
	snapshot := &observer.Snapshot{CollectedAt: time.Now(), Devices: in.Devices}
	sampler := &Sampler{
		API: readAPI{node: in.Node}, Config: cfg, PodSocket: socket,
		DockerSocket: filepath.Join(dir, "missing.sock"), PodmanSockets: filepath.Join(dir, "missing-*.sock"),
		Proc: dir, Passwd: passwd, Inventory: func() *observer.Snapshot { return snapshot }, InventoryMaxAge: time.Minute,
	}
	got, err := sampler.Sample(context.Background())
	if err != nil || len(got.Pool) != 2 {
		t.Fatalf("optional absent runtime: %v / %+v", err, got.Pool)
	}
	p := newPod(cfg, in.Node, gpuResource, []string{"docker"})
	p.Name, p.UID = "existing-holder", "holder-uid"
	sampler.API = readAPI{node: in.Node, pods: []core.Pod{p}}
	if _, err := sampler.Sample(context.Background()); err != nil {
		t.Fatalf("previously observed optional API blocked control: %v", err)
	}
	// A stale socket from a stopped daemon must not cause a scheduling barrier.
	stale := filepath.Join(socketDir, "docker.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
	sampler.DockerSocket = stale
	got, err = sampler.Sample(context.Background())
	if err != nil || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "docker observation incomplete") {
		t.Fatalf("stopped Docker should only warn: %+v / %v", got.Warnings, err)
	}
}

func TestOverlappingObserverCannotAcquireNodeControl(t *testing.T) {
	cfg, in := fixture()
	cfg.Interval = 5 * time.Millisecond
	cfg.LockPath = filepath.Join(t.TempDir(), "reservation.lock")
	lock, err := os.OpenFile(cfg.LockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	f := &fakeAPI{node: in.Node}
	c := &Controller{Config: cfg, API: f}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	c.Run(ctx, &Sampler{}) // Would panic if sampling were attempted without ownership.
	if c.Status().Phase != "waiting-for-owner" || len(f.created)+f.patches != 0 {
		t.Fatal("second process performed node control")
	}
}
