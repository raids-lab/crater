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
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/raids-lab/crater/pkg/config"
)

type electionProbe struct {
	name    string
	started chan<- string
	stopped chan struct{}
}

func (*electionProbe) NeedLeaderElection() bool { return true }
func (p *electionProbe) Start(ctx context.Context) error {
	defer close(p.stopped)
	p.started <- p.name
	<-ctx.Done()
	return nil
}

type failedRenewalTransport struct {
	base      http.RoundTripper
	namespace string
	deny      *atomic.Bool
}

func (r *failedRenewalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.deny.Load() && req.Method == http.MethodPut && strings.Contains(req.URL.Path, "/namespaces/"+r.namespace+"/leases/") {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Header: http.Header{"Content-Type": []string{"application/json"}}, Request: req,
			Body: io.NopCloser(strings.NewReader(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","message":"test fixture denies renewal","code":403}`))}, nil
	}
	return r.base.RoundTrip(req)
}

// TestLeaderElectionIntegration runs inside a dedicated test Pod so the actual
// production manager factory discovers its namespace from the service account.
//
//nolint:gocyclo // Exercises normal expiry, rejoin, and failed renewal against a real API.
func TestLeaderElectionIntegration(t *testing.T) {
	if os.Getenv("CRATER_TEST_LEADER_ELECTION") != "1" {
		t.Skip("run make test-leader-election with CRATER_TEST_KUBECONFIG")
	}
	raw, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		t.Fatal(err)
	}
	namespace := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(namespace, "crater-election-test-") {
		t.Fatal("integration test requires a dedicated crater-election-test-* namespace")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		t.Fatal(err)
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctrl.SetLogger(klog.NewKlogr())
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	started := make(chan string, 4)
	type candidate struct {
		runner *ServerRunner
		cancel context.CancelFunc
		deny   *atomic.Bool
		probe  *electionProbe
	}
	candidates := map[string]*candidate{}
	t.Cleanup(func() {
		cancel()
		for name, c := range candidates {
			c.cancel()
			select {
			case <-c.runner.managerDone:
			case <-time.After(5 * time.Second):
				t.Errorf("candidate %s did not stop", name)
			}
		}
	})
	launch := func(name string) {
		candidateCtx, stop := context.WithCancel(ctx)
		deny := &atomic.Bool{}
		candidateConfig := rest.CopyConfig(cfg)
		candidateConfig.Wrap(func(base http.RoundTripper) http.RoundTripper {
			return &failedRenewalTransport{base: base, namespace: namespace, deny: deny}
		})
		backendConfig := &config.Config{EnableLeaderElection: true}
		mgr, err := NewManagerSetup(candidateConfig, backendConfig).CreateCRDManager()
		if err != nil {
			stop()
			t.Fatal(err)
		}
		probe := &electionProbe{name: name, started: started, stopped: make(chan struct{})}
		if err := mgr.Add(probe); err != nil {
			stop()
			t.Fatal(err)
		}
		runner := NewServerRunner(backendConfig)
		candidates[name] = &candidate{runner: runner, cancel: stop, deny: deny, probe: probe}
		if err := runner.StartManager(candidateCtx, mgr); err != nil {
			t.Fatal(err)
		}
	}
	nextLeader := func() string {
		select {
		case name := <-started:
			return name
		case <-ctx.Done():
			t.Fatal("no leader before test deadline")
			return ""
		}
	}
	waitStopped := func(c *candidate) {
		select {
		case <-c.probe.stopped:
		case <-ctx.Done():
			t.Fatal("leader runnable did not receive cancellation")
		}
		select {
		case <-c.runner.managerDone:
		case <-ctx.Done():
			t.Fatal("manager did not stop")
		}
	}
	launch("a")
	launch("b")
	first := nextLeader()
	select {
	case duplicate := <-started:
		t.Fatalf("two leaders started: %s and %s", first, duplicate)
	case <-time.After(time.Second):
	}
	const leaseName = "0566f233.crater.raids-lab.github.io"
	lease, err := kube.CoordinationV1().Leases(namespace).Get(ctx, leaseName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if lease.Spec.HolderIdentity == nil {
		t.Fatal("lease has no holder")
	}
	holder := *lease.Spec.HolderIdentity
	candidates[first].cancel()
	waitStopped(candidates[first])
	if err := candidates[first].runner.managerErr; err != nil {
		t.Fatalf("normal manager shutdown failed: %v", err)
	}
	lease, err = kube.CoordinationV1().Leases(namespace).Get(ctx, leaseName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != holder {
		t.Fatal("manager released its lease before the normal expiry window")
	}
	second := nextLeader()
	if second == first {
		t.Fatal("stopped candidate started again")
	}
	t.Logf("normal cancellation: %s stopped and %s acquired the existing Lease", first, second)
	launch("rejoined")
	select {
	case name := <-started:
		t.Fatalf("rejoining candidate preempted a healthy leader: %s", name)
	case <-time.After(3 * time.Second):
	}
	candidates[second].deny.Store(true)
	waitStopped(candidates[second])
	if err := candidates[second].runner.managerErr; err == nil || !strings.Contains(err.Error(), "leader election lost") {
		t.Fatalf("renewal failure was not returned: %v", err)
	}
	if third := nextLeader(); third != "rejoined" {
		t.Fatalf("unexpected takeover candidate %s", third)
	}
	t.Log("failed renewal stopped the former manager and runnable; the waiting candidate took over")
}
