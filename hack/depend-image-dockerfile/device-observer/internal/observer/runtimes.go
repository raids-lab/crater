package observer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ContainerBindings discovers optional Docker and rootful/rootless Podman APIs.
// Matching paths that refer to the same socket are queried only once.
func ContainerBindings(ctx context.Context, dockerSocket, podmanPatterns string) ([]Binding, map[string]Source) {
	type endpoint struct{ path, runtime string }
	type report struct {
		count, successes int
		errors           []error
	}
	reports := map[string]*report{"docker": {}, "podman": {}}
	candidates := []endpoint{{dockerSocket, "docker"}}
	for _, pattern := range strings.Split(podmanPatterns, ",") {
		matches, err := filepath.Glob(strings.TrimSpace(pattern))
		if err != nil {
			reports["podman"].errors = append(reports["podman"].errors, err)
		}
		for _, path := range matches {
			candidates = append(candidates, endpoint{path, "podman"})
		}
	}
	var sockets []os.FileInfo
	var endpoints []endpoint
	for _, candidate := range candidates {
		info, err := os.Stat(candidate.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			reports[candidate.runtime].errors = append(reports[candidate.runtime].errors, err)
			continue
		}
		duplicate := false
		for _, seen := range sockets {
			if os.SameFile(seen, info) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			sockets = append(sockets, info)
			endpoints = append(endpoints, candidate)
		}
	}
	bindings := []Binding{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, e := range endpoints {
		wg.Add(1)
		go func() {
			defer wg.Done()
			found, count, runtime, err := runtimeBindings(ctx, e.path, e.runtime)
			mu.Lock()
			defer mu.Unlock()
			r := reports[runtime]
			bindings = append(bindings, found...)
			r.count += count
			if err == nil {
				r.successes++
			} else {
				r.errors = append(r.errors, fmt.Errorf("%s: %w", e.path, err))
			}
		}()
	}
	wg.Wait()
	sources := map[string]Source{}
	for runtime, report := range reports {
		s := Source{Status: "ok", CollectedAt: time.Now().UTC()}
		for _, b := range bindings {
			if b.Source == runtime {
				s.Records++
			}
		}
		switch {
		case len(report.errors) > 0:
			err := errors.Join(report.errors...)
			s.Status, s.Error = "error", err.Error()
			if report.successes > 0 || s.Records > 0 {
				s.Status = "partial"
			} else if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
				s.Status, s.Message, s.Error = "unavailable", err.Error(), ""
			}
		case report.successes == 0:
			s.Status, s.Message = "unavailable", "No optional "+runtime+" API socket is available"
		default:
			s.Containers = &report.count
		}
		sources[runtime] = s
	}
	sort.SliceStable(bindings, func(i, j int) bool {
		a, b := bindings[i], bindings[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.ContainerID < b.ContainerID
	})
	return bindings, sources
}
