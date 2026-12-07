package operations

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	controllerfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/testpostgres"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/cronjob"
	"github.com/raids-lab/crater/pkg/monitor"
)

const savedCleanupPath = "/api/v1/admin/operations/cronjob/" + cleaner.CLEAN_LOW_GPU_USAGE_JOB + "/run"
const cleanupHistoryPath = "/api/v1/admin/operations/cronjob/record/list"

type cleanupMonitor struct {
	monitor.PrometheusInterface
	cleanup, reminder monitor.GPUUsageWindow
	limits            [3]int
	err               error
}

func (m *cleanupMonitor) QueryGPUUsageWindows(
	_ context.Context, _ string, cleanup, reminder, threshold int, _ time.Time,
) (cleanupWindow, reminderWindow monitor.GPUUsageWindow, err error) {
	m.limits = [3]int{cleanup, reminder, threshold}
	return m.cleanup, m.reminder, m.err
}

func cleanupRouter(
	t *testing.T, metrics *cleanupMonitor, hooks *interceptor.Funcs, jobs ...*model.Job,
) (*gin.Engine, *gorm.DB, client.Client, string) {
	t.Helper()
	t.Setenv("CRATER_DEBUG_CONFIG_PATH", "../../../etc/example-config.yaml")
	previousMode := gin.Mode()
	gin.SetMode(gin.DebugMode)
	t.Cleanup(func() { gin.SetMode(previousMode) })
	namespace := config.GetConfig().Namespaces.Job
	db := testpostgres.Open(t, &model.CronJobConfig{}, &model.CronJobRecord{}, &model.Job{}, &model.Alert{})
	if query.Q.Available() {
		previousDB := query.Job.WithContext(t.Context()).UnderlyingDB()
		t.Cleanup(func() { query.SetDefault(previousDB) })
	}
	query.SetDefault(db)
	policy := model.CronJobConfig{
		Name: cleaner.CLEAN_LOW_GPU_USAGE_JOB, Type: model.CronJobTypeCleanerFunc,
		Spec: "*/5 * * * *", Config: datatypes.JSON(`{"timeRange":60,"waitTime":30,"util":10}`),
		Status: model.CronJobConfigStatusSuspended,
	}
	if err := db.Create(&policy).Error; err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := batch.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	var kubeJobs []client.Object
	var pods []runtime.Object
	for _, job := range jobs {
		job.Status = batch.Running
		if err := db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
		uid := types.UID("uid-" + job.JobName)
		kubeJobs = append(kubeJobs, &batch.Job{
			ObjectMeta: metav1.ObjectMeta{Name: job.JobName, Namespace: namespace, UID: uid, ResourceVersion: "1"},
			Status:     batch.JobStatus{State: batch.JobState{Phase: batch.Running}},
		})
		pods = append(pods, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: job.JobName + "-0", Namespace: namespace, UID: types.UID("pod-" + job.JobName),
				CreationTimestamp: metav1.NewTime(time.Now().Add(-3 * time.Hour)),
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", Name: job.JobName, UID: uid, Controller: ptr.To(true),
				}},
			},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		})
	}
	cr := controllerfake.NewClientBuilder().WithScheme(scheme).WithObjects(kubeJobs...).WithInterceptorFuncs(*hooks).Build()
	kube := kubefake.NewSimpleClientset(pods...)
	mgr := &OperationsMgr{cronJobManager: cronjob.NewCronJobManager(cr, kube, metrics, nil, nil, nil)}
	router := gin.New()
	admin := router.Group("/api/v1/admin/operations", func(c *gin.Context) {
		c.Set(util.UserIDKey, uint(42))
		c.Set(util.UsernameKey, "test-admin")
	})
	mgr.RegisterAdmin(admin)
	return router, db, cr, namespace
}

func runCleanupRequest(
	t *testing.T, ctx context.Context, router http.Handler, path, body string, wantStatus int,
) cronjob.CleanupExecution {
	t.Helper()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != wantStatus {
		t.Fatalf("HTTP status %d, want %d: %s", response.Code, wantStatus, response.Body)
	}
	var wire resputil.Response[cronjob.CleanupExecution]
	if err := json.Unmarshal(response.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	return wire.Data
}

func cleanupHistory(t *testing.T, router http.Handler, status model.CronJobRecordStatus) []model.CronJobRecord {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, cleanupHistoryPath+"?status="+string(status), nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("execution history HTTP %d: %s", w.Code, w.Body)
	}
	var history resputil.Response[resputil.Page[model.CronJobRecord]]
	if err := json.Unmarshal(w.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	return history.Data.Items
}

func lowObservation(at time.Time) []monitor.GPUObservation {
	return []monitor.GPUObservation{{Device: "gpu:0", Since: at, Low: true}}
}

//nolint:gocyclo // This follows one policy from monitoring failure through successful retry and history.
func TestSavedCleanupPolicyUsesSavedParametersAndPersistsHistory(t *testing.T) {
	since := time.Now().Add(-2 * time.Hour)
	metrics := &cleanupMonitor{
		err:     io.ErrUnexpectedEOF,
		cleanup: monitor.GPUUsageWindow{"idle-0": lowObservation(since), "locked-0": lowObservation(since)},
	}
	router, db, cr, namespace := cleanupRouter(t, metrics, &interceptor.Funcs{},
		&model.Job{JobName: "idle"}, &model.Job{JobName: "locked", LockedTimestamp: time.Now().Add(time.Hour)})
	failed := runCleanupRequest(t, t.Context(), router, savedCleanupPath, "", http.StatusOK)
	if failed.Status != model.CronJobRecordStatusFailed {
		t.Fatalf("monitor failure produced %+v", failed)
	}
	if err := cr.Get(t.Context(), client.ObjectKey{Name: "idle", Namespace: namespace}, &batch.Job{}); err != nil {
		t.Fatalf("monitor failure changed the job: %v", err)
	}
	metrics.err = nil
	success := runCleanupRequest(t, t.Context(), router, savedCleanupPath,
		`{"timeRange":1,"waitTime":1,"util":100}`, http.StatusOK)
	if metrics.limits != [3]int{90, 60, 10} || success.Status != model.CronJobRecordStatusSuccess ||
		!slices.Equal(success.Deleted, []string{"idle"}) ||
		len(success.Skipped) != 1 || success.Skipped[0].Reason != "job_locked" {
		t.Fatalf("saved execution result = %+v, monitoring limits = %v", success, metrics.limits)
	}
	if err := cr.Get(t.Context(), client.ObjectKey{Name: "idle", Namespace: namespace}, &batch.Job{}); !kubeerrors.IsNotFound(err) {
		t.Errorf("idle job must be deleted, got %v", err)
	}
	if err := cr.Get(t.Context(), client.ObjectKey{Name: "locked", Namespace: namespace}, &batch.Job{}); err != nil {
		t.Errorf("locked job must remain: %v", err)
	}
	history := cleanupHistory(t, router, model.CronJobRecordStatusSuccess)
	if len(history) != 1 || history[0].ID != success.ExecutionID || history[0].ExecuteTime.IsZero() {
		t.Fatalf("success history = %+v, execution = %+v", history, success)
	}
	var audit struct {
		Trigger    string                  `json:"trigger"`
		Operator   cronjob.CleanupOperator `json:"operator"`
		Parameters map[string]int          `json:"parameters"`
		FinishedAt time.Time               `json:"finishedAt"`
		Paused     bool                    `json:"paused"`
		cleaner.CleanupResult
	}
	if err := json.Unmarshal(history[0].JobData, &audit); err != nil {
		t.Fatal(err)
	}
	if audit.Trigger != "manual" || audit.Operator.UserID != 42 || audit.Operator.Username != "test-admin" ||
		audit.Parameters["util"] != 10 || audit.FinishedAt.Before(history[0].ExecuteTime) ||
		!audit.Paused || !slices.Equal(audit.Deleted, success.Deleted) {
		t.Fatalf("invalid audit data: %s", history[0].JobData)
	}
	if bad := cleanupHistory(t, router, model.CronJobRecordStatusFailed); len(bad) != 1 || bad[0].ID != failed.ExecutionID {
		t.Fatalf("failed run missing from history: %+v", bad)
	}

	const legacyRoute = "/api/v1/admin/operations/clean/clean-low-gpu-usage-job"
	runCleanupRequest(t, t.Context(), router, legacyRoute, `{"timeRange":0,"waitTime":2,"util":25}`, http.StatusBadRequest)
	response := runCleanupRequest(t, t.Context(), router, legacyRoute, `{"timeRange":7,"waitTime":2,"util":25}`, http.StatusOK)
	if response.Status != model.CronJobRecordStatusSuccess || metrics.limits != [3]int{9, 7, 25} {
		t.Fatalf("the existing CLI route must honor explicit parameters, result = %+v, limits = %v", response, metrics.limits)
	}
	var policy model.CronJobConfig
	if err := db.Take(&policy).Error; err != nil || !policy.IsSuspended() {
		t.Fatalf("manual executions changed the pause state: %+v, %v", policy, err)
	}
}

func TestCleanupPartialFailureAndCancellationKeepConfirmedResults(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  model.CronJobRecordStatus
		deleted int
	}{
		{"all failed", model.CronJobRecordStatusFailed, 0},
		{"partial failure", model.CronJobRecordStatusPartial, 1},
		{"request canceled", model.CronJobRecordStatusCanceled, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			at := time.Now().Add(-2 * time.Hour)
			metrics := &cleanupMonitor{cleanup: monitor.GPUUsageWindow{"job-a-0": lowObservation(at), "job-b-0": lowObservation(at)}}
			attempts := 0
			hooks := interceptor.Funcs{Delete: func(ctx context.Context, cli client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				attempts++
				if tc.status == model.CronJobRecordStatusCanceled && attempts == 2 {
					cancel()
					return ctx.Err()
				}
				if tc.deleted == 0 || attempts == 2 {
					return kubeerrors.NewServiceUnavailable("test Kubernetes delete failure")
				}
				return cli.Delete(ctx, obj, opts...)
			}}
			router, _, _, _ := cleanupRouter(t, metrics, &hooks, &model.Job{JobName: "job-a"}, &model.Job{JobName: "job-b"})
			result := runCleanupRequest(t, ctx, router, savedCleanupPath, "", http.StatusOK)
			if result.Status != tc.status || len(result.Deleted) != tc.deleted || len(result.Failed) != 2-tc.deleted {
				t.Fatalf("cleanup result = %+v, want status %q with %d confirmed deletes", result, tc.status, tc.deleted)
			}
			history := cleanupHistory(t, router, tc.status)
			if len(history) != 1 || history[0].ID != result.ExecutionID || history[0].Message == "" {
				t.Fatalf("history = %+v for result %+v", history, result)
			}
			var saved cleaner.CleanupResult
			if err := json.Unmarshal(history[0].JobData, &saved); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(saved.Deleted, result.Deleted) || !slices.Equal(saved.Failed, result.Failed) {
				t.Fatalf("persisted result = %+v, response = %+v", saved, result)
			}
		})
	}
}
