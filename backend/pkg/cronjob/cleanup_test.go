package cronjob

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	kubefake "k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/testpostgres"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/monitor"
)

type blockedCleanupMonitor struct {
	monitor.PrometheusInterface
	calls   atomic.Int32
	started chan struct{}
	expired chan struct{}
	release chan struct{}
}

func (m *blockedCleanupMonitor) QueryGPUUsageWindows(
	ctx context.Context, _ string, _, _, _ int, _ time.Time,
) (cleanup, reminder monitor.GPUUsageWindow, err error) {
	if m.calls.Add(1) == 1 {
		close(m.started)
		<-ctx.Done()
		close(m.expired)
		<-m.release
		return nil, nil, ctx.Err()
	}
	return nil, nil, nil
}

func waitForCleanup(t *testing.T, ch <-chan struct{}, event string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", event)
	}
}

//nolint:gocyclo // The state assertions follow the same execution across its deadline and a successful retry.
func TestCleanupLockAcrossManagersAndTimeoutRetry(t *testing.T) {
	db := testpostgres.Open(t, &model.CronJobConfig{}, &model.CronJobRecord{}, &model.Job{})
	if query.Q.Available() {
		previous := query.Q.DB()
		t.Cleanup(func() { query.SetDefault(previous) })
	}
	query.SetDefault(db)
	t.Setenv("CRATER_DEBUG_CONFIG_PATH", "../../etc/example-config.yaml")
	previousMode := gin.Mode()
	gin.SetMode(gin.DebugMode)
	t.Cleanup(func() { gin.SetMode(previousMode) })
	conf := &model.CronJobConfig{
		Name: cleaner.CLEAN_LOW_GPU_USAGE_JOB, Type: model.CronJobTypeCleanerFunc, Spec: "*/5 * * * *",
		Status: model.CronJobConfigStatusIdle, Config: datatypes.JSON(`{"timeRange":60,"waitTime":30,"util":10}`),
	}
	if err := db.Create(conf).Error; err != nil {
		t.Fatal(err)
	}
	stale := &model.CronJobRecord{
		Name: conf.Name, Status: model.CronJobRecordStatusRunning, ExecuteTime: time.Now().Add(-time.Hour),
	}
	if err := db.Create(stale).Error; err != nil {
		t.Fatal(err)
	}
	prom := &blockedCleanupMonitor{started: make(chan struct{}), expired: make(chan struct{}), release: make(chan struct{})}
	first := NewCronJobManager(nil, kubefake.NewSimpleClientset(), prom, nil, nil, nil)
	second := NewCronJobManager(nil, kubefake.NewSimpleClientset(), prom, nil, nil, nil)
	actor := CleanupOperator{UserID: 1, Username: "test-admin"}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	var result *CleanupExecution
	var runErr error
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		result, runErr = first.RunCleanupPolicy(ctx, conf.Name, actor)
	}()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(prom.release) }) }
	defer func() {
		cancel()
		release()
		waitForCleanup(t, finished, "worker exit")
	}()

	waitForCleanup(t, prom.started, "initial execution")
	if _, err := second.RunCleanupPolicy(t.Context(), conf.Name, actor); !errors.Is(err, ErrCleanupRunning) {
		t.Fatalf("concurrent manual run returned %v, want busy", err)
	}
	_, tick, err := second.buildEntry(conf.Name, conf.Spec, conf.Type, conf.Config)
	if err != nil {
		t.Fatal(err)
	}
	tick.Run()
	if prom.calls.Load() != 1 {
		t.Fatalf("a cron tick overlapped the manual run, calls = %d", prom.calls.Load())
	}
	active, err := second.GetCronjobConfigs(t.Context(), []string{conf.Name}, nil, nil, nil)
	if err != nil || len(active) != 1 || active[0].Status != model.CronJobConfigStatusIdle || !active[0].Executing {
		t.Fatalf("running policy state = %+v, error = %v", active, err)
	}

	waitForCleanup(t, prom.expired, "request deadline")
	if _, err := second.RunCleanupPolicy(t.Context(), conf.Name, actor); !errors.Is(err, ErrCleanupRunning) {
		t.Fatalf("retry overlapped the terminating worker: %v", err)
	}
	release()
	waitForCleanup(t, finished, "canceled result")
	if runErr != nil || result == nil || result.Status != model.CronJobRecordStatusCanceled {
		t.Fatalf("timed out run = %+v, error = %v", result, runErr)
	}
	var record model.CronJobRecord
	if err := db.First(&record, result.ExecutionID).Error; err != nil || record.Status != model.CronJobRecordStatusCanceled {
		t.Fatalf("canceled run was not recorded: %+v, error = %v", record, err)
	}
	if err := db.First(stale, stale.ID).Error; err != nil || stale.Status != model.CronJobRecordStatusCanceled {
		t.Fatalf("abandoned execution was not closed: %+v, error = %v", stale, err)
	}
	tick.Run()
	if prom.calls.Load() != 2 {
		t.Fatalf("scheduled retry was not executed after the worker exited, calls = %d", prom.calls.Load())
	}
	var scheduled model.CronJobRecord
	if err := db.Order("id DESC").First(&scheduled).Error; err != nil {
		t.Fatal(err)
	}
	var data cleanupRecordData
	if err := json.Unmarshal(scheduled.JobData, &data); err != nil || data.Trigger != triggerScheduled || data.FinishedAt == nil {
		t.Fatalf("scheduled history = %s, error = %v", scheduled.JobData, err)
	}
	if err := db.Model(conf).Update("status", model.CronJobConfigStatusSuspended).Error; err != nil {
		t.Fatal(err)
	}
	tick.Run()
	if prom.calls.Load() != 2 {
		t.Fatal("a scheduled tick ran a paused policy")
	}
	retry, err := second.RunCleanupPolicy(t.Context(), conf.Name, actor)
	if err != nil || retry == nil || retry.Status != model.CronJobRecordStatusSuccess {
		t.Fatalf("paused manual retry = %+v, error = %v", retry, err)
	}
	inactive, err := second.GetCronjobConfigs(t.Context(), []string{conf.Name}, nil, nil, nil)
	if err != nil || len(inactive) != 1 || !inactive[0].IsSuspended() || inactive[0].Executing {
		t.Fatalf("paused policy state = %+v, error = %v", inactive, err)
	}
}
