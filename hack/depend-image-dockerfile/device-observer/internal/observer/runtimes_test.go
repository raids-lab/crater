package observer

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func servePodman(t *testing.T, socket, id, inspect string) *atomic.Int32 {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(socket), 0755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := &atomic.Int32{}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("runtime API write attempted: %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"ApiVersion":"1.40","Components":[{"Name":"Podman Engine","Version":"5.7.1"}]}`)
		case "/v1.40/containers/json":
			fmt.Fprintf(w, `[{"Id":%q}]`, id)
		case "/v1.40/containers/" + id + "/json":
			if inspect == "" {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, inspect)
		default:
			t.Errorf("unexpected API endpoint: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})}
	go server.Serve(l)
	t.Cleanup(func() { _ = server.Close() })
	return requests
}

func TestPodmanRootfulRootlessAndDockerSocketAlias(t *testing.T) {
	root := t.TempDir()
	rootful := filepath.Join(root, "podman/podman.sock")
	rootless := filepath.Join(root, "user/1001/podman/podman.sock")
	a := servePodman(t, rootful, "rootful", `{"Id":"rootful","Name":"rootful-gpu","State":{"Running":true},"Config":{"User":"1000","Env":["SECRET_TOKEN=never-export"]},"HostConfig":{"Devices":[{"PathOnHost":"/dev/nvidia0","PathInContainer":"/dev/nvidia0"}]}}`)
	b := servePodman(t, rootless, "rootless", `{"Id":"rootless","Name":"rootless-npu","State":{"Running":true},"Config":{"User":"0"},"HostConfig":{"Runtime":"crun"},"Mounts":[{"Source":"/dev/davinci0","Destination":"/dev/davinci0"}]}`)
	alias := filepath.Join(root, "docker.sock")
	if err := os.Symlink(rootless, alias); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	bindings, sources := ContainerBindings(ctx, alias, rootful+","+filepath.Join(root, "user/*/podman/podman.sock"))
	if sources["podman"].Status != "ok" || sources["podman"].Containers == nil || *sources["podman"].Containers != 2 || sources["docker"].Status != "unavailable" {
		t.Fatalf("incorrect runtime counts: %+v", sources)
	}
	if a.Load() != 3 || b.Load() != 3 {
		t.Fatalf("duplicate socket was queried: rootful=%d rootless=%d", a.Load(), b.Load())
	}
	if len(bindings) != 2 || bindings[0].Source != "podman" || bindings[1].Source != "podman" {
		t.Fatalf("incorrect runtime association: %+v", bindings)
	}
	Resolve(bindings, []Device{{ID: "gpu-a", Vendor: "nvidia", DevicePath: "/dev/nvidia0"}, {ID: "npu-a", Vendor: "ascend", DevicePath: "/dev/davinci0"}})
	for _, binding := range bindings {
		if binding.Resolution != "resolved" || binding.Kind != "device-binding" {
			t.Fatalf("device path was not resolved: %+v", binding)
		}
	}
	data, _ := json.Marshal(bindings)
	if strings.Contains(string(data), "SECRET_TOKEN") {
		t.Fatal("container environment was exposed")
	}
}

func TestOnePodmanServiceFailurePreservesOtherUsersBindings(t *testing.T) {
	root := t.TempDir()
	servePodman(t, filepath.Join(root, "user/1001/podman/podman.sock"), "failed", "")
	servePodman(t, filepath.Join(root, "user/1002/podman/podman.sock"), "running", `{"Id":"running","Name":"gpu","State":{"Running":true},"HostConfig":{"Privileged":true}}`)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	bindings, sources := ContainerBindings(ctx, filepath.Join(root, "docker.sock"), filepath.Join(root, "user/*/podman/podman.sock"))
	if len(bindings) != 1 || sources["podman"].Status != "partial" || sources["podman"].Containers != nil {
		t.Fatalf("partial runtime result lost: %+v %+v", bindings, sources)
	}
	Resolve(bindings, nil)
	if bindings[0].Kind != "broad-device-access" {
		t.Fatalf("privileged access classified as a device allocation: %+v", bindings)
	}
}

func TestRuntimeSocketsAreOptional(t *testing.T) {
	root := t.TempDir()
	bindings, sources := ContainerBindings(context.Background(), filepath.Join(root, "docker.sock"), filepath.Join(root, "podman/podman.sock"))
	if len(bindings) != 0 {
		t.Fatal("unexpected bindings")
	}
	for _, runtime := range []string{"docker", "podman"} {
		s := sources[runtime]
		if s.Status != "unavailable" || s.Message == "" || s.Error != "" || s.Containers != nil {
			t.Fatalf("absent runtime is not an informational result: %+v", s)
		}
	}
}
