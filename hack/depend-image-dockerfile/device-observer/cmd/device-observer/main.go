package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/reservation"
)

var version = "dev"

func main() {
	configPath := flag.String("config", "", "optional shared exporter overrides JSON; reloaded each collection")
	listen := flag.String("listen", ":9408", "snapshot HTTP listener")
	interval := flag.Duration("interval", 30*time.Second, "snapshot interval")
	podSocket := flag.String("pod-resources", "/host-pod-resources/kubelet.sock", "kubelet PodResources socket")
	dockerSocket := flag.String("docker", "/host-run/docker.sock", "Docker Engine socket")
	podmanSockets := flag.String("podman", "/host-run/podman/podman.sock,/host-run/user/*/podman/podman.sock", "comma-separated Podman socket paths or glob patterns")
	sysfs := flag.String("sysfs", "/host-sys", "host sysfs directory")
	proc := flag.String("proc", "/host-proc", "host proc directory for device file access observations")
	passwd := flag.String("passwd", "/host-etc/passwd", "host local account names")
	statePath := flag.String("state", "/var/lib/crater-device-observer/inventory.json", "persistent inventory and event history")
	hostSummary := flag.String("host-summary", "", "optional atomic text summary for host commands to print")
	reservations := registerReservationFlags()
	flag.Parse()
	node := os.Getenv("NODE_NAME")
	if node == "" {
		log.Fatal("NODE_NAME is required")
	}
	if *interval <= 0 {
		log.Fatal("interval must be positive")
	}
	if _, err := observer.ExporterConfig(*configPath); err != nil {
		log.Fatal(err)
	}
	inventory, err := observer.OpenInventory(*statePath, node)
	if err != nil {
		log.Fatal(err)
	}
	cluster, discoveryErr := observer.NewClusterClient()
	if *reservations.enabled && discoveryErr != nil {
		log.Fatalf("reservations require Kubernetes access: %v", discoveryErr)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	var mu sync.RWMutex
	var snapshot *observer.Snapshot
	collect := func() {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		s := observer.Snapshot{SchemaVersion: "v1alpha2", Node: node, CollectedAt: time.Now().UTC(), Sources: map[string]observer.Source{}, Devices: []observer.Device{}, Bindings: []observer.Binding{}}
		var wg sync.WaitGroup
		var resultMu sync.Mutex
		var pods []observer.PodMetadata
		wg.Add(5)
		go func() {
			defer wg.Done()
			var err error
			if discoveryErr != nil {
				err = discoveryErr
			} else {
				pods, err = cluster.NodePods(ctx, node)
			}
			resultMu.Lock()
			defer resultMu.Unlock()
			s.Sources["kubernetes-metadata"] = source(len(pods), err)
		}()
		go func() {
			defer wg.Done()
			bindings, err := observer.ProcessBindings(ctx, *proc, *passwd)
			resultMu.Lock()
			defer resultMu.Unlock()
			s.Sources["processes"] = source(len(bindings), err)
			s.Bindings = append(s.Bindings, bindings...)
		}()
		go func() {
			defer wg.Done()
			bindings, err := observer.KubeletBindings(ctx, *podSocket)
			resultMu.Lock()
			defer resultMu.Unlock()
			s.Sources["kubelet"] = source(len(bindings), err)
			s.Bindings = append(s.Bindings, bindings...)
		}()
		go func() {
			defer wg.Done()
			bindings, sources := observer.ContainerBindings(ctx, *dockerSocket, *podmanSockets)
			resultMu.Lock()
			defer resultMu.Unlock()
			for name, status := range sources {
				s.Sources[name] = status
			}
			s.Bindings = append(s.Bindings, bindings...)
		}()
		go func() {
			defer wg.Done()
			devices, sources := collectDevices(ctx, cluster, discoveryErr, node, *configPath, *sysfs, *proc)
			resultMu.Lock()
			defer resultMu.Unlock()
			for name, status := range sources {
				s.Sources[name] = status
			}
			s.Devices = append(s.Devices, devices...)
		}()
		wg.Wait()
		observer.AnnotatePodBindings(s.Bindings, pods, node, s.CollectedAt)
		observer.SplitReservations(&s, pods, os.Getenv("POD_NAMESPACE"))
		err := inventory.Reconcile(&s, *sysfs)
		s.Sources["persistence"] = source(len(s.Devices), err)
		if *hostSummary != "" {
			err := observer.WriteHostSummary(*hostSummary, &s)
			s.Sources["host-summary"] = source(len(s.Bindings), err)
		}
		mu.Lock()
		snapshot = &s
		mu.Unlock()
		log.Printf("snapshot node=%s devices=%d bindings=%d sources=%v", node, len(s.Devices), len(s.Bindings), s.Sources)
	}
	go func() {
		collect()
		ticker := time.NewTicker(*interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				collect()
			}
		}
	}()
	mux := http.NewServeMux()
	if err := reservations.start(ctx, reservation.Sampler{
		API: cluster, Config: reservation.Config{Node: node},
		PodSocket: *podSocket, DockerSocket: *dockerSocket, PodmanSockets: *podmanSockets, Proc: *proc, Passwd: *passwd,
		InventoryMaxAge: 3 * (*interval),
		Inventory: func() *observer.Snapshot {
			mu.RLock()
			defer mu.RUnlock()
			return snapshot
		},
	}, *statePath, mux); err != nil {
		log.Fatal(err)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		defer mu.RUnlock()
		if snapshot == nil || time.Since(snapshot.CollectedAt) > 3*(*interval) {
			http.Error(w, "no recent snapshot", 503)
			return
		}
		if snapshot.Sources["persistence"].Status != "ok" {
			http.Error(w, "inventory persistence failed", 503)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /v1/events", func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		defer mu.RUnlock()
		if snapshot == nil {
			http.Error(w, "collecting", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err := json.NewEncoder(w).Encode(snapshot.Events); err != nil {
			log.Print(err)
		}
	})
	mux.HandleFunc("GET /v1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		defer mu.RUnlock()
		if snapshot == nil {
			http.Error(w, "collecting", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err := json.NewEncoder(w).Encode(snapshot); err != nil {
			log.Print(err)
		}
	})
	server := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	log.Printf("device-observer version=%s node=%s", version, node)
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func source(n int, err error) observer.Source {
	s := observer.Source{Status: "ok", CollectedAt: time.Now().UTC(), Records: n}
	if err != nil {
		s.Status = "error"
		s.Error = err.Error()
		if n > 0 {
			s.Status = "partial"
		}
	}
	return s
}
