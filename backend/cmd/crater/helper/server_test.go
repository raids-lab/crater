// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helper

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

type startupCache struct {
	cache.Cache
	wait func(context.Context) bool
}

func (c startupCache) WaitForCacheSync(ctx context.Context) bool { return c.wait(ctx) }

type startupManager struct {
	manager.Manager
	cache cache.Cache
	start func(context.Context) error
}

func (m startupManager) GetCache() cache.Cache           { return m.cache }
func (m startupManager) Start(ctx context.Context) error { return m.start(ctx) }

func TestStartManagerRejectsUnsynchronizedCache(t *testing.T) {
	stopped := make(chan struct{})
	mgr := startupManager{
		cache: startupCache{wait: func(context.Context) bool { return false }},
		start: func(ctx context.Context) error { <-ctx.Done(); close(stopped); return nil },
	}
	runner := NewServerRunner(nil)
	err := runner.StartManager(context.Background(), mgr)
	if err == nil || !strings.Contains(err.Error(), "cache failed to synchronize") {
		t.Fatalf("unexpected startup result: %v", err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("cache failure left the manager running")
	}
}

func TestStartManagerReturnsEarlyFailure(t *testing.T) {
	failure := errors.New("manager cannot start")
	mgr := startupManager{
		cache: startupCache{wait: func(ctx context.Context) bool { <-ctx.Done(); return false }},
		start: func(context.Context) error { return failure },
	}
	if err := NewServerRunner(nil).StartManager(context.Background(), mgr); !errors.Is(err, failure) {
		t.Fatalf("manager failure was lost: %v", err)
	}
}

func TestHTTPListenerFailureStopsManager(t *testing.T) {
	var lc net.ListenConfig
	listener, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	stopped := make(chan struct{})
	runner := NewServerRunner(nil)
	mgr := startupManager{
		cache: startupCache{wait: func(context.Context) bool { return true }},
		start: func(ctx context.Context) error { <-ctx.Done(); close(stopped); return nil },
	}
	if err := runner.StartManager(context.Background(), mgr); err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Addr: listener.Addr().String(), ReadHeaderTimeout: time.Second}
	if err := runner.runHTTPServer(context.Background(), server); err == nil {
		t.Fatal("occupied listener reported success")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("listener failure left the manager running")
	}
}

func TestHTTPServerReturnsManagerFailure(t *testing.T) {
	failure := errors.New("leader election lost")
	fail := make(chan struct{})
	runner := NewServerRunner(nil)
	mgr := startupManager{
		cache: startupCache{wait: func(context.Context) bool { return true }},
		start: func(context.Context) error { <-fail; return failure },
	}
	if err := runner.StartManager(context.Background(), mgr); err != nil {
		t.Fatal(err)
	}
	close(fail)
	server := &http.Server{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second}
	if err := runner.runHTTPServer(context.Background(), server); !errors.Is(err, failure) {
		t.Fatalf("HTTP lifecycle hid the manager failure: %v", err)
	}
}

func TestHTTPShutdownWaitsForManager(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan struct{})
	runner := NewServerRunner(nil)
	mgr := startupManager{
		cache: startupCache{wait: func(context.Context) bool { return true }},
		start: func(ctx context.Context) error { <-ctx.Done(); close(stopped); return nil },
	}
	if err := runner.StartManager(ctx, mgr); err != nil {
		t.Fatal(err)
	}
	cancel()
	server := &http.Server{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second}
	if err := runner.runHTTPServer(ctx, server); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("HTTP shutdown returned before manager exit")
	}
}
