package cleaner

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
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
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/monitor"
)

type gpuUsageFixture struct {
	monitor.PrometheusInterface
	cleanup, reminder monitor.GPUUsageWindow
}

func (g gpuUsageFixture) QueryGPUUsageWindows(
	context.Context, string, int, int, int, time.Time,
) (cleanup, reminder monitor.GPUUsageWindow, err error) {
	return g.cleanup, g.reminder, nil
}

func cleanupDB(t *testing.T) (db *gorm.DB, namespace string) {
	t.Helper()
	t.Setenv("CRATER_DEBUG_CONFIG_PATH", "../../etc/example-config.yaml")
	previous := gin.Mode()
	gin.SetMode(gin.DebugMode)
	t.Cleanup(func() { gin.SetMode(previous) })
	ns := config.GetConfig().Namespaces.Job
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.AutoMigrate(&model.Job{}, &model.Alert{}); err != nil {
		t.Fatal(err)
	}
	if query.Q.Available() {
		previous := query.Job.WithContext(t.Context()).UnderlyingDB()
		t.Cleanup(func() { query.SetDefault(previous) })
	}
	query.SetDefault(db)
	return db, ns
}

func makeGPUPod(namespace, name, job string, jobUID types.UID, creation time.Time, gpus int64) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace, Name: name, UID: types.UID("uid-" + name), CreationTimestamp: metav1.NewTime(creation),
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", Name: job, UID: jobUID, Controller: ptr.To(true),
			}},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: "main", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{
				"nvidia.com/gpu": *resource.NewQuantity(gpus, resource.DecimalSI),
			}},
		}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
}

func cleanupJob(namespace, name string, uid types.UID) *batch.Job {
	return &batch.Job{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, UID: uid, ResourceVersion: "42"},
		Status:     batch.JobStatus{State: batch.JobState{Phase: batch.Running}},
	}
}

func cleanupKubeClient(t *testing.T, hooks *interceptor.Funcs, jobs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := batch.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return controllerfake.NewClientBuilder().WithScheme(scheme).WithObjects(jobs...).WithInterceptorFuncs(*hooks).Build()
}

//nolint:gocyclo // The cases change a job after classification and check the resulting guarded request.
func TestCleanupRechecksJobAndPodBeforeDelete(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name   string
		skip   string
		change func(context.Context, *gorm.DB, *Clients, *model.Job, *batch.Job, *corev1.Pod) error
	}{
		{name: "eligible job"},
		{name: "locked after classification", skip: skipJobLocked, change: func(
			_ context.Context, db *gorm.DB, _ *Clients, job *model.Job, _ *batch.Job, _ *corev1.Pod,
		) error {
			return db.Model(job).Update("locked_timestamp", time.Now().Add(time.Hour)).Error
		}},
		{name: "completed after classification", skip: skipJobChanged, change: func(
			_ context.Context, db *gorm.DB, _ *Clients, job *model.Job, _ *batch.Job, _ *corev1.Pod,
		) error {
			return db.Model(job).Update("status", batch.Completed).Error
		}},
		{name: "Volcano Job recreated", skip: skipJobChanged, change: func(
			ctx context.Context, _ *gorm.DB, clients *Clients, _ *model.Job, job *batch.Job, _ *corev1.Pod,
		) error {
			if err := clients.Client.Delete(ctx, job); err != nil {
				return err
			}
			replacement := cleanupJob(job.Namespace, job.Name, "new-job-uid")
			replacement.ResourceVersion = ""
			return clients.Client.Create(ctx, replacement)
		}},
		{name: "Pod recreated", skip: skipJobChanged, change: func(
			ctx context.Context, _ *gorm.DB, clients *Clients, _ *model.Job, _ *batch.Job, pod *corev1.Pod,
		) error {
			pods := clients.KubeClient.CoreV1().Pods(pod.Namespace)
			if err := pods.Delete(ctx, pod.Name, metav1.DeleteOptions{}); err != nil {
				return err
			}
			pod.UID = "new-pod-uid"
			_, err := pods.Create(ctx, pod, metav1.CreateOptions{})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, ns := cleanupDB(t)
			job := &model.Job{JobName: "test-job", Status: batch.Running}
			if err := db.Create(job).Error; err != nil {
				t.Fatal(err)
			}
			volcano := cleanupJob(ns, job.JobName, "volcano-uid")
			at := time.Now()
			pod := makeGPUPod(ns, "worker", job.JobName, volcano.UID, at.Add(-2*time.Hour), 1)
			deleteRequests := 0
			hooks := interceptor.Funcs{Delete: func(ctx context.Context, cli client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				if len(opts) != 0 {
					deleteRequests++
					options := (&client.DeleteOptions{}).ApplyOptions(opts)
					if options.Preconditions == nil || options.Preconditions.UID == nil || options.Preconditions.ResourceVersion == nil ||
						*options.Preconditions.UID != obj.GetUID() || *options.Preconditions.ResourceVersion != obj.GetResourceVersion() {
						return errors.New("delete request lacks matching UID and resource version preconditions")
					}
				}
				return cli.Delete(ctx, obj, opts...)
			}}
			clients := &Clients{
				Client: cleanupKubeClient(t, &hooks, volcano), KubeClient: kubefake.NewSimpleClientset(pod),
				PromClient: gpuUsageFixture{
					cleanup: monitor.GPUUsageWindow{pod.Name: {{Device: "0", Since: at.Add(-time.Hour), Low: true}}},
				},
			}
			candidates, err := classifyLowGPUUsageJobs(ctx, clients, &CleanLowGPUUsageRequest{TimeRange: 45, WaitTime: 15})
			if err != nil || len(candidates.deletions) != 1 {
				t.Fatalf("classification = %+v, error = %v", candidates, err)
			}
			if tc.change != nil {
				if err := tc.change(ctx, db, clients, job, volcano, pod); err != nil {
					t.Fatal(err)
				}
			}
			candidate := candidates.deletions[0]
			deleted, skipped, err := deleteCurrentJob(ctx, clients, candidate.job, batch.Running, func(ctx context.Context, job *batch.Job) (string, error) {
				return candidate.checkCurrentPod(ctx, clients, job)
			})
			if err != nil || skipped != tc.skip || deleted != (tc.skip == "") {
				t.Fatalf("delete returned %t, %q, %v, want skip %q", deleted, skipped, err, tc.skip)
			}
			if deleted && deleteRequests != 1 || !deleted && deleteRequests != 0 {
				t.Errorf("deleted = %t with %d guarded Kubernetes requests", deleted, deleteRequests)
			}
		})
	}
}

func TestLowGPUAnyDeviceAnyPodAndConfirmedRecovery(t *testing.T) {
	db, ns := cleanupDB(t)
	at := time.Now()
	since := at.Add(-time.Hour)
	mixed := cleanupJob(ns, "mixed", "mixed-job-uid")
	unknown := cleanupJob(ns, "unknown", "unknown-job-uid")
	recovered := cleanupJob(ns, "recovered", "recovered-job-uid")
	newWorker := cleanupJob(ns, "recreated", "recreated-job-uid")
	objects := []*batch.Job{mixed, unknown, recovered, newWorker}
	for _, job := range objects {
		if err := db.Create(&model.Job{JobName: job.Name, Status: batch.Running}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.Alert{JobName: job.Name, AlertType: model.LowGPUJobRemindedAlert.String()}).Error; err != nil {
			t.Fatal(err)
		}
	}
	pod := func(job *batch.Job, suffix string, gpus int64, createdAt time.Time) *corev1.Pod {
		return makeGPUPod(ns, job.Name+"-"+suffix, job.Name, job.UID, createdAt, gpus)
	}
	before := since.Add(-time.Hour)
	kube := kubefake.NewSimpleClientset(
		pod(mixed, "worker0", 2, before),
		pod(mixed, "worker1", 1, before),
		pod(unknown, "worker0", 2, before),
		pod(recovered, "worker0", 2, before),
		pod(newWorker, "worker0", 1, at.Add(-time.Minute)),
	)
	high0 := monitor.GPUObservation{Device: "0", Since: since}
	high1 := monitor.GPUObservation{Device: "1", Since: since}
	low0 := monitor.GPUObservation{Device: "0", Since: since, Low: true}
	low1 := monitor.GPUObservation{Device: "1", Since: since, Low: true}
	windows := monitor.GPUUsageWindow{
		"mixed-worker0": {high0, low1}, "mixed-worker1": {low0},
		"unknown-worker0": {high0}, "recovered-worker0": {high0, high1}, "recreated-worker0": {low0},
	}
	observedPods, err := kube.CoreV1().Pods(ns).List(t.Context(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wantEvidence := map[string]string{
		"mixed": "matched", "unknown": "insufficient", "recovered": "not_matched", "recreated": "insufficient",
	}
	for _, job := range objects {
		evidence := ObserveJobGPUWindow(job, observedPods.Items, windows, false)
		if evidence.Match != wantEvidence[job.Name] {
			t.Errorf("job %s window evidence = %+v, want %s", job.Name, evidence, wantEvidence[job.Name])
		}
	}
	clients := &Clients{
		Client:     cleanupKubeClient(t, &interceptor.Funcs{}, mixed, unknown, recovered, newWorker),
		KubeClient: kube, PromClient: gpuUsageFixture{cleanup: windows, reminder: windows},
	}
	result, err := CleanLowGPUUsageJobs(t.Context(), clients, &CleanLowGPUUsageRequest{TimeRange: 45, WaitTime: 15}, true)
	if err != nil || !slices.Equal(result.Deleted, []string{"mixed"}) || len(result.Skipped) != 2 {
		t.Fatalf("mixed GPU and Pod cleanup result = %+v, error = %v", result, err)
	}
	for _, name := range []string{"unknown", "recreated", "recovered"} {
		if err := clients.Client.Get(t.Context(), client.ObjectKey{Namespace: ns, Name: name}, &batch.Job{}); err != nil {
			t.Errorf("job %s should remain: %v", name, err)
		}
		var record model.Alert
		if err := db.Where("job_name = ?", name).Take(&record).Error; err != nil {
			t.Fatal(err)
		}
		if record.AllowRepeat != (name == "recovered") {
			t.Errorf("reminder allow-repeat for %s is %t, want %t", name, record.AllowRepeat, name == "recovered")
		}
	}
}

func TestKubernetesPreconditionConflictKeepsReplacement(t *testing.T) {
	db, ns := cleanupDB(t)
	job := &model.Job{JobName: "replaced", Status: batch.Running}
	if err := db.Create(job).Error; err != nil {
		t.Fatal(err)
	}
	old := cleanupJob(ns, job.JobName, "old")
	hooks := interceptor.Funcs{Delete: func(ctx context.Context, cli client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
		options := (&client.DeleteOptions{}).ApplyOptions(opts)
		if options.Preconditions == nil || options.Preconditions.UID == nil || *options.Preconditions.UID != "old" {
			return errors.New("expected a UID precondition")
		}
		if err := cli.Delete(ctx, obj); err != nil {
			return err
		}
		replacement := cleanupJob(ns, obj.GetName(), "replacement")
		replacement.ResourceVersion = ""
		if err := cli.Create(ctx, replacement); err != nil {
			return err
		}
		return apierrors.NewConflict(batch.SchemeGroupVersion.WithResource("jobs").GroupResource(), obj.GetName(), errors.New("UID changed"))
	}}
	clients := &Clients{Client: cleanupKubeClient(t, &hooks, old)}
	if deleted, skipped, err := deleteCurrentJob(t.Context(), clients, job, batch.Running, nil); deleted || skipped != skipJobChanged || err != nil {
		t.Fatalf("delete returned %t, %q, %v with a replacement", deleted, skipped, err)
	}
	current := &batch.Job{}
	if err := clients.Client.Get(t.Context(), client.ObjectKey{Namespace: ns, Name: job.JobName}, current); err != nil || current.UID != "replacement" {
		t.Fatalf("replacement lost: %v, %v", current.UID, err)
	}
}
