//go:build agent

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/monitor"
)

func TestAgentResourceMetricsEnforcesJobScopeAndReturnsStoredProfile(t *testing.T) {
	db := newAgentDiagnosticTestDB(t)
	now := time.Now().Truncate(time.Second)
	cpu := float32(2.5)
	for _, column := range []string{"profile_data TEXT", "running_timestamp DATETIME"} {
		if err := db.Exec("ALTER TABLE jobs ADD COLUMN " + column).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`UPDATE jobs SET name = 'training', job_name = 'training', user_id = 7, account_id = 42,
		status = 'Completed', running_timestamp = ?, completed_timestamp = ?, profile_data = ?
		WHERE id = 1`, now.Add(-time.Minute), now, `{"cpu_usage_max":2.5}`).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewAgentJobDiagnosticService(db, nil)
	user := &AgentContextClaims{UserID: 7, AccountID: 42, IdentityScope: AgentIdentityUser}
	got, err := svc.GetResourceMetrics(t.Context(), user, nil, "training", AgentJobMetricOptions{})
	if err != nil || got.Status != AgentEvidenceAvailable || got.From == nil || got.Profile.CPUUsageMax == nil ||
		*got.Profile.CPUUsageMax != cpu || got.Profile.GPUUtilAvg != nil {
		t.Fatalf("unexpected stored profile: %+v, %v", got, err)
	}
	otherAccount := *user
	otherAccount.AccountID++
	if _, err := svc.GetResourceMetrics(t.Context(), &otherAccount, nil, "training", AgentJobMetricOptions{Metrics: []string{"network_rx"}}); err == nil {
		t.Fatal("cross-account user received the profile")
	}
	admin := &AgentContextClaims{UserID: 8, AccountID: 5, IdentityScope: AgentIdentityAdmin}
	if _, err := svc.GetResourceMetrics(t.Context(), admin, nil, "training", AgentJobMetricOptions{}); err != nil {
		t.Fatalf("platform administrator could not read authorized profile: %v", err)
	}
	got, err = svc.GetResourceMetrics(t.Context(), user, nil, "training", AgentJobMetricOptions{Window: time.Minute, FromStart: true})
	if err != nil || got.Status != agentEvidenceUnavailable || got.Profile != nil {
		t.Fatalf("missing monitoring must not return numeric zero: %+v, %v", got, err)
	}
}

type capturedJobTrend struct {
	monitor.PrometheusInterface
	namespace string
	pods      []string
	metrics   []string
}

func (m *capturedJobTrend) QueryJobMetricTrends(
	_ context.Context, namespace string, pods, metrics []string, from, to time.Time,
) (*monitor.MetricTrend, error) {
	m.namespace, m.pods, m.metrics = namespace, pods, metrics
	return &monitor.MetricTrend{From: from, To: to, Status: AgentEvidenceAvailable}, nil
}

func TestAgentJobTrendUsesStartWindowAndExcludesSharedNetwork(t *testing.T) {
	start := time.Unix(1_000, 0)
	job := &model.Job{RunningTimestamp: start}
	from, to := agentMetricsWindow(job, start.Add(5*time.Hour), 10*time.Minute, true)
	if !from.Equal(start) || !to.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("incorrect initial window: %v–%v", from, to)
	}
	pod := v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "job-0", Namespace: "work", CreationTimestamp: metav1.NewTime(start.Add(2 * time.Minute))},
		Spec:       v1.PodSpec{HostNetwork: true},
	}
	source := &capturedJobTrend{}
	result, err := queryAgentJobTrend(t.Context(), source, &AgentJobMetrics{Pods: []string{pod.Name}},
		[]v1.Pod{pod}, []string{"cpu", "network_rx"}, from, to)
	if err != nil || !result.NetworkShared || result.Status != "partial" {
		t.Fatalf("shared network must be excluded from the job result: %+v, %v", result, err)
	}
	if !result.Trend.From.Equal(pod.CreationTimestamp.Time) || !result.Trend.To.Equal(to) ||
		source.namespace != "work" || !slices.Equal(source.pods, []string{"job-0"}) ||
		!slices.Equal(source.metrics, []string{"cpu"}) {
		t.Fatalf("unexpected Prometheus query: %+v, %+v", result.Trend, source)
	}
}

//nolint:gocyclo // Exercise the authorized request and a realistic Kubernetes log response.
func TestAgentJobLogsCheckPodOwnerAndNeverReturnRawLines(t *testing.T) {
	db := newAgentDiagnosticTestDB(t)
	jobObject := &batch.Job{ObjectMeta: metav1.ObjectMeta{Name: "training", Namespace: "workspace", UID: "training-uid"}}
	attributes, err := json.Marshal(jobObject)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE jobs SET name = 'training', job_name = 'training', user_id = 7, account_id = 42,
		status = 'Running', attributes = ? WHERE id = 1`, string(attributes)).Error; err != nil {
		t.Fatal(err)
	}
	logReads := make(chan url.Values, 3)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/log") {
			logReads <- req.URL.Query()
			_, _ = fmt.Fprint(w, "Traceback (most recent call last):\n"+
				"  File \"/untrusted-test-secret/train.py\", line 42, in <module>\n"+
				"    import trainer.utils # untrusted-test-secret\n"+
				"ModuleNotFoundError: No module named 'trainer.utils'\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		controller := true
		pod := v1.Pod{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
			ObjectMeta: metav1.ObjectMeta{
				Name: req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:], Namespace: "workspace",
				OwnerReferences: []metav1.OwnerReference{{Controller: &controller, APIVersion: "batch.volcano.sh/v1alpha1", Kind: "Job", Name: "training", UID: "training-uid"}},
			},
			Spec: v1.PodSpec{Containers: []v1.Container{{Name: "worker"}}},
		}
		if pod.Name == "unowned" {
			pod.OwnerReferences[0].UID = "older-job-uid"
		}
		_ = json.NewEncoder(w).Encode(pod)
	}))
	t.Cleanup(api.Close)
	kube, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewAgentJobDiagnosticService(db, kube)
	claims := &AgentContextClaims{UserID: 7, AccountID: 42, IdentityScope: AgentIdentityUser}
	options := AgentJobLogOptions{Pod: "worker-0", Container: "worker", TailLines: 4, SinceSeconds: 90, Previous: true}
	logs, err := svc.GetLogs(t.Context(), claims, "training", &options)
	if err != nil || logs.Lines != 4 || !logs.Truncated || logs.Findings["module_not_found"] != 1 || len(logs.Excerpts) != 3 {
		t.Fatalf("unexpected bounded log findings: %+v, %v", logs, err)
	}
	b, err := json.Marshal(logs)
	if err != nil || strings.Contains(string(b), "untrusted-test-secret") ||
		!strings.Contains(string(b), "trainer.utils") || !strings.Contains(string(b), "line 42") {
		t.Fatal("diagnostic details or redaction are incorrect")
	}
	select {
	case values := <-logReads:
		if values.Get("tailLines") != "4" || values.Get("previous") != strconv.FormatBool(true) || values.Get("sinceSeconds") != "90" ||
			values.Get("limitBytes") == "" {
			t.Fatalf("incorrect Kubernetes log bounds: %v", values)
		}
	default:
		t.Fatal("no Kubernetes log request was made")
	}
	options.Keyword = "untrusted-test-secret"
	if filtered, err := svc.GetLogs(t.Context(), claims, "training", &options); err != nil || filtered.Matched != 0 || len(filtered.Excerpts) != 0 {
		t.Fatalf("the filter exposed hidden log contents: %+v, %v", filtered, err)
	}
	<-logReads
	options.Pod = "unowned"
	if _, err := svc.GetLogs(t.Context(), claims, "training", &options); err == nil || len(logReads) != 0 {
		t.Fatal("read logs for a Pod with a different owner UID")
	}
}
