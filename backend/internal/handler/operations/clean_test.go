package operations

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	kubeerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	controllerfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/monitor"
)

const lockedGPUJob = "locked"

func lowGPUCleanupTestClients(t *testing.T) (string, *kubefake.Clientset, client.Client) {
	t.Helper()
	t.Setenv("CRATER_DEBUG_CONFIG_PATH", "../../../etc/example-config.yaml")
	previousMode := gin.Mode()
	gin.SetMode(gin.DebugMode)
	namespace := config.GetConfig().Namespaces.Job
	gin.SetMode(previousMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Job{}, &model.Alert{}); err != nil {
		t.Fatal(err)
	}
	if query.Q.Available() {
		previousDB := query.Job.WithContext(t.Context()).UnderlyingDB()
		t.Cleanup(func() { query.SetDefault(previousDB) })
	}
	query.SetDefault(db)

	makePod := func(name, job string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: namespace,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", Name: job, Controller: ptr.To(true),
			}},
		}}
	}
	kube := kubefake.NewSimpleClientset(
		makePod("idle-0", "idle"),
		makePod("idle-1", "idle"),
		makePod("recent-0", "recent"),
		makePod("locked-0", lockedGPUJob),
	)
	scheme := runtime.NewScheme()
	if err := batch.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	jobs := make([]client.Object, 0, 3)
	for _, name := range []string{"idle", "recent", lockedGPUJob} {
		job := &model.Job{JobName: name, Status: batch.Running}
		if name == lockedGPUJob {
			job.LockedTimestamp = time.Now().Add(time.Hour)
		}
		if err := db.Create(job).Error; err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, &batch.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}})
	}
	cr := controllerfake.NewClientBuilder().WithScheme(scheme).WithObjects(jobs...).Build()
	return namespace, kube, cr
}

type lowGPUMetrics struct {
	mu           sync.Mutex
	t            *testing.T
	namespace    string
	failReminder bool
	windows      []string
}

func (p *lowGPUMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	expr := r.FormValue("query")
	w.Header().Set("Content-Type", "application/json")
	if !strings.Contains(expr, fmt.Sprintf(`namespace=%q,pod!=""`, p.namespace)) ||
		!strings.Contains(expr, "<= 0") {
		p.t.Errorf("unexpected GPU query: %s", expr)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	pods := []string{"idle-0", "idle-1", "locked-0"}
	switch {
	case strings.Contains(expr, "[90m]") && strings.Contains(expr, "offset 90m"):
		p.windows = append(p.windows, "90m")
	case strings.Contains(expr, "[60m]") && strings.Contains(expr, "offset 60m"):
		p.windows = append(p.windows, "60m")
		if p.failReminder {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		pods = append(pods, "recent-0")
	default:
		p.t.Errorf("unexpected GPU lookback: %s", expr)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[`)
	for i, pod := range pods {
		if i > 0 {
			fmt.Fprint(w, ",")
		}
		fmt.Fprintf(w, `{"metric":{"pod":%q},"value":[100,"0"]}`, pod)
	}
	fmt.Fprint(w, "]}}")
}

func TestManualLowGPUCleanup(t *testing.T) {
	namespace, kube, cr := lowGPUCleanupTestClients(t)
	metrics := &lowGPUMetrics{t: t, namespace: namespace, failReminder: true}
	prom := httptest.NewServer(metrics)
	defer prom.Close()

	router := gin.New()
	mgr := &OperationsMgr{client: cr, kubeClient: kube, promClient: monitor.NewPrometheusClient(prom.URL)}
	mgr.RegisterAdmin(router.Group("/api/v1/admin/operations"))
	run := func() *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/admin/operations/clean/clean-low-gpu-usage-job",
			strings.NewReader(`{"timeRange":60,"waitTime":30,"util":0}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	key := func(name string) client.ObjectKey { return client.ObjectKey{Namespace: namespace, Name: name} }

	failed := run()
	if failed.Code != http.StatusInternalServerError || !strings.Contains(failed.Body.String(), "query GPU utilization for reminders") {
		t.Fatalf("expected a monitoring failure, status %d: %s", failed.Code, failed.Body)
	}
	if err := cr.Get(t.Context(), key("idle"), &batch.Job{}); err != nil {
		t.Fatalf("a failed check must leave the job in place: %v", err)
	}

	metrics.mu.Lock()
	metrics.failReminder = false
	metrics.windows = nil
	metrics.mu.Unlock()
	success := run()
	var body struct {
		Data struct {
			Deleted  []string
			Reminded []string
		}
	}
	if success.Code != http.StatusOK {
		t.Fatalf("status %d: %s", success.Code, success.Body)
	}
	if err := json.Unmarshal(success.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	metrics.mu.Lock()
	observed := slices.Clone(metrics.windows)
	metrics.mu.Unlock()
	if !slices.Equal(observed, []string{"90m", "60m"}) {
		t.Errorf("expected two namespace queries, got %v", observed)
	}
	if !slices.Equal(body.Data.Deleted, []string{"idle"}) || len(body.Data.Reminded) > 0 {
		t.Errorf("expected one deletion and no reminders, got %s", success.Body)
	}
	if err := cr.Get(t.Context(), key("idle"), &batch.Job{}); !kubeerrors.IsNotFound(err) {
		t.Errorf("expected idle job to be deleted, got %v", err)
	}
	for _, name := range []string{"recent", lockedGPUJob} {
		if err := cr.Get(t.Context(), key(name), &batch.Job{}); err != nil {
			t.Errorf("expected %s job to be kept, got %v", name, err)
		}
	}
}
