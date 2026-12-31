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
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/datatypes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/testpostgres"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/cronjob"
	"github.com/raids-lab/crater/pkg/patrol"
)

type electionPatrolFunc func(context.Context) (any, error)

func (f electionPatrolFunc) RunDailyAggregation(ctx context.Context) (any, error) { return f(ctx) }

// The old callback deliberately stays alive in this test process after its
// manager returns. This verifies that the task guard, independently of process
// exit, protects a real Lease handoff beyond the ten-second shutdown wait.
//
//nolint:gocyclo // Verifies a real Lease handoff while an old callback survives manager shutdown.
func TestLeaderElectionPatrolIntegration(t *testing.T) {
	if os.Getenv("CRATER_TEST_LEADER_ELECTION") != "1" || os.Getenv("CRATER_TEST_POSTGRES_DSN") == "" {
		t.Skip("requires in-cluster Lease and isolated PostgreSQL fixtures")
	}
	raw, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "crater-election-test-") {
		t.Fatal("dedicated election test namespace required")
	}
	kube, err := rest.InClusterConfig()
	if err != nil {
		t.Fatal(err)
	}
	db := testpostgres.Open(t, &model.CronJobConfig{}, &model.CronJobRecord{})
	if query.Q.Available() {
		previous := query.Q.DB()
		t.Cleanup(func() { query.SetDefault(previous) })
	}
	query.SetDefault(db)
	job := &model.CronJobConfig{Name: patrol.TRIGGER_RESOURCE_USAGE_DAILY, Type: model.CronJobTypePatrolFunc, Spec: "@every 1s", Status: model.CronJobConfigStatusIdle}
	if err := db.Create(job).Error; err != nil {
		t.Fatal(err)
	}
	policy := &model.CronJobConfig{Name: cleaner.CLEAN_WAITING_JUPYTER_JOB, Type: model.CronJobTypeCleanerFunc, Spec: "0 0 1 1 *", Status: model.CronJobConfigStatusIdle, Config: datatypes.JSON(`{"waitMinitues":5}`)}
	if err := db.Create(policy).Error; err != nil {
		t.Fatal(err)
	}
	ctrl.SetLogger(klog.NewKlogr())
	ctx, cancel := context.WithTimeout(t.Context(), 85*time.Second)
	defer cancel()
	leaders := make(chan string, 4)
	executions := make(chan string, 8)
	canceled, release, oldFinished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls, active atomic.Int32
	var overlap atomic.Bool
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	type candidate struct {
		runner *ServerRunner
		cancel context.CancelFunc
		cron   *cronjob.CronJobManager
	}
	candidates := map[string]*candidate{}
	t.Cleanup(func() {
		unblock()
		cancel()
		for name, c := range candidates {
			c.cancel()
			select {
			case <-c.runner.managerDone:
			case <-time.After(12 * time.Second):
				t.Errorf("candidate %s did not stop", name)
			}
		}
	})
	launch := func(name string) {
		stats := electionPatrolFunc(func(ctx context.Context) (any, error) {
			if active.Add(1) > 1 {
				overlap.Store(true)
			}
			defer active.Add(-1)
			executions <- name
			if calls.Add(1) == 1 {
				<-ctx.Done()
				close(canceled)
				<-release
				close(oldFinished)
				return nil, ctx.Err()
			}
			return nil, nil
		})
		managerConfig := &config.Config{EnableLeaderElection: true}
		mgr, err := NewManagerSetup(kube, managerConfig).CreateCRDManager()
		if err != nil {
			t.Fatal(err)
		}
		scheduler := cronjob.NewCronJobManager(nil, nil, nil, nil, nil, stats)
		if err := mgr.Add(scheduler); err != nil {
			t.Fatal(err)
		}
		if err := mgr.Add(&electionProbe{name: name, started: leaders, stopped: make(chan struct{})}); err != nil {
			t.Fatal(err)
		}
		runCtx, stop := context.WithCancel(ctx)
		runner := NewServerRunner(managerConfig)
		candidates[name] = &candidate{runner: runner, cancel: stop, cron: scheduler}
		if err := runner.StartManager(runCtx, mgr); err != nil {
			t.Fatal(err)
		}
	}
	next := func(events <-chan string) string {
		select {
		case name := <-events:
			return name
		case <-ctx.Done():
			t.Fatal("integration deadline exceeded")
			return ""
		}
	}
	launch("a")
	launch("b")
	first := next(leaders)
	if worker := next(executions); worker != first {
		t.Fatalf("worker %s differs from Lease holder %s", worker, first)
	}
	follower := "a"
	if first == follower {
		follower = "b"
	}
	verifyFollowerCronConfig(t, candidates[first].cron, candidates[follower].cron, policy)
	candidates[first].cancel()
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("old patrol did not receive cancellation")
	}
	select {
	case <-candidates[first].runner.managerDone:
	case <-ctx.Done():
		t.Fatal("old manager did not finish bounded shutdown")
	}
	select {
	case <-oldFinished:
		t.Fatal("callback did not outlive its manager")
	default:
	}
	second := next(leaders)
	if second == first {
		t.Fatal("stopped manager was elected again")
	}
	deadline := time.NewTimer(3 * time.Second)
	select {
	case worker := <-executions:
		deadline.Stop()
		t.Fatalf("worker %s entered while the old patrol was alive", worker)
	case <-deadline.C:
	case <-ctx.Done():
		deadline.Stop()
		t.Fatal("deadline before replacement scheduling")
	}
	states, scheduling := candidates[second].cron.ScheduleStates()
	if !scheduling || !states[job.Name].Scheduled {
		t.Fatal("replacement scheduler did not load the patrol")
	}
	if states[policy.Name].Scheduled {
		t.Fatal("replacement scheduler ignored saved suspension")
	}
	var stored model.CronJobConfig
	if err := db.First(&stored, job.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.CronJobConfigStatusRunning {
		t.Fatalf("replacement reset old patrol status to %s", stored.Status)
	}
	if calls.Load() != 1 || overlap.Load() {
		t.Fatal("patrol callbacks overlapped during handoff")
	}
	unblock()
	if worker := next(executions); worker != second {
		t.Fatalf("unexpected worker after old callback finished: %s", worker)
	}
	if overlap.Load() {
		t.Fatal("replacement overlapped old callback cleanup")
	}
	t.Log("real Lease handoff: leader reconciled follower's config; replacement loaded saved suspension, skipped old active patrol, then executed after lock release")
}

func verifyFollowerCronConfig(t *testing.T, leader, follower *cronjob.CronJobManager, policy *model.CronJobConfig) {
	t.Helper()
	states, _ := leader.ScheduleStates()
	original := states[policy.Name].EntryID
	newSpec := "0 1 1 1 *"
	if err := follower.UpdateJobConfig(nil, policy.Name, nil, &newSpec, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, active := follower.ScheduleStates(); active {
		t.Fatal("follower started scheduling while saving configuration")
	}
	synced := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		states, _ = leader.ScheduleStates()
		if states[policy.Name].Scheduled && states[policy.Name].EntryID != original {
			synced = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !synced {
		t.Fatal("Lease holder did not reconcile follower's saved configuration")
	}
	paused := model.CronJobConfigStatusSuspended
	if err := follower.UpdateJobConfig(nil, policy.Name, nil, nil, &paused, nil); err != nil {
		t.Fatal(err)
	}
}
