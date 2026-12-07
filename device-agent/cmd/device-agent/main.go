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

	"github.com/raids-lab/crater/device-agent/internal/awareness"
)

var version = "dev"

type config struct {
	Nodes map[string]awareness.Exporter `json:"nodes"`
}

func main() {
	configPath := flag.String("config", "/etc/device-agent/config.json", "per-node exporter configuration")
	listen := flag.String("listen", ":9408", "snapshot HTTP listener")
	interval := flag.Duration("interval", 30*time.Second, "snapshot interval")
	podSocket := flag.String("pod-resources", "/host-pod-resources/kubelet.sock", "kubelet PodResources socket")
	dockerSocket := flag.String("docker", "/host-run/docker.sock", "Docker Engine socket")
	sysfs := flag.String("sysfs", "/host-sys", "host sysfs directory")
	flag.Parse()
	node := os.Getenv("NODE_NAME")
	if node == "" {
		log.Fatal("NODE_NAME is required")
	}
	if *interval <= 0 {
		log.Fatal("interval must be positive")
	}
	data, err := os.ReadFile(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	var cfg config
	if err = json.Unmarshal(data, &cfg); err != nil {
		log.Fatal(err)
	}
	exporter, ok := cfg.Nodes[node]
	if !ok {
		log.Fatalf("missing exporter configuration for %s", node)
	}
	cluster, err := awareness.NewClusterClient()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	var mu sync.RWMutex
	var snapshot *awareness.Snapshot
	collect := func() {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		s := awareness.Snapshot{SchemaVersion: "v1alpha1", Node: node, CollectedAt: time.Now().UTC(), Sources: map[string]awareness.Source{}, Devices: []awareness.Device{}, Bindings: []awareness.Binding{}}
		var wg sync.WaitGroup
		var resultMu sync.Mutex
		wg.Add(3)
		go func() {
			defer wg.Done()
			bindings, err := awareness.KubeletBindings(ctx, *podSocket)
			resultMu.Lock()
			defer resultMu.Unlock()
			s.Sources["kubelet"] = source(len(bindings), err)
			s.Bindings = append(s.Bindings, bindings...)
		}()
		go func() {
			defer wg.Done()
			bindings, containers, err := awareness.DockerBindings(ctx, *dockerSocket)
			resultMu.Lock()
			defer resultMu.Unlock()
			status := source(len(bindings), err)
			if err == nil {
				status.Containers = &containers
			}
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
				status.Status = "unavailable"
			}
			s.Sources["docker"] = status
			s.Bindings = append(s.Bindings, bindings...)
			log.Printf("docker containers=%d bindings=%d status=%s", containers, len(bindings), status.Status)
		}()
		go func() {
			defer wg.Done()
			var devices []awareness.Device
			var err, pathErr error
			if exporter.Vendor == "nvidia-tegra" {
				devices, err = awareness.ReadTegra(*sysfs)
			} else {
				var url string
				url, err = cluster.ExporterURL(ctx, node, exporter)
				if err == nil {
					devices, err = awareness.ReadExporter(ctx, url, exporter.Vendor)
				}
			}
			if exporter.Vendor == "mthreads" && err == nil {
				pathErr = awareness.EnrichMThreads(*sysfs, devices)
			}
			resultMu.Lock()
			defer resultMu.Unlock()
			s.Sources["health"] = source(len(devices), err)
			if exporter.Vendor == "mthreads" {
				if err != nil {
					pathErr = err
				}
				s.Sources["device-paths"] = source(len(devices), pathErr)
			}
			s.Devices = append(s.Devices, devices...)
		}()
		wg.Wait()
		awareness.Resolve(s.Bindings, s.Devices)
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
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		mu.RLock()
		defer mu.RUnlock()
		if snapshot == nil || time.Since(snapshot.CollectedAt) > 3*(*interval) {
			http.Error(w, "no recent snapshot", 503)
			return
		}
		fmt.Fprintln(w, "ok")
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
	log.Printf("device-agent version=%s node=%s", version, node)
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func source(n int, err error) awareness.Source {
	s := awareness.Source{Status: "ok", CollectedAt: time.Now().UTC(), Records: n}
	if err != nil {
		s.Status = "error"
		s.Error = err.Error()
		if n > 0 {
			s.Status = "partial"
		}
	}
	return s
}
