package monitor

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/prompb"
)

func TestHistoricalPodProfileSharesTrainingAggregation(t *testing.T) {
	const (
		namespace = "workloads"
		uid       = "completed-uid"
		pod       = "serving-qwen-0"
	)
	from, to := time.Unix(100, 0), time.Unix(140, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == profileReadPath {
			writeHistoricalPodSamples(t, w, r, namespace, pod, from, to)
			return
		}
		writeHistoricalPodLookup(t, w, r)
	}))
	defer server.Close()
	name, profile, err := NewPrometheusClient(server.URL).QueryPodProfileByUID(t.Context(), namespace, uid, from, to)
	if err != nil || name != pod || profile == nil || profile.CPUMemAvg == nil || *profile.CPUMemAvg != 6 ||
		profile.CPUMemMax == nil || *profile.CPUMemMax != 8 || profile.GPUUtilAvg != nil {
		t.Fatalf("historical profile = %q, %+v, %v", name, profile, err)
	}
}

func writeHistoricalPodSamples(t *testing.T, w http.ResponseWriter, r *http.Request, namespace, pod string, from, to time.Time) {
	t.Helper()
	query, matchers, err := readProfileTestRequest(t, r)
	if err != nil {
		t.Error(err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if matchers["namespace"] != namespace || matchers["pod"] != pod ||
		query.StartTimestampMs != from.UnixMilli() || query.EndTimestampMs != to.UnixMilli() {
		t.Errorf("unexpected historical read: %+v, %v", query, matchers)
	}
	var series []*prompb.TimeSeries
	if matchers["__name__"] == cpuMemoryMetric {
		series = append(series, profileSeries(cpuMemoryMetric, pod, "container", "engine",
			float64(from.Add(5*time.Second).UnixMilli()), 4*bytesPerMiB,
			float64(from.Add(20*time.Second).UnixMilli()), 8*bytesPerMiB))
	}
	writeProfileReadResponse(t, w, series)
}

func writeHistoricalPodLookup(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	if err := r.ParseForm(); err != nil {
		t.Error(err)
	}
	expression := r.Form.Get("query")
	if !strings.Contains(expression, "kube_pod_info") {
		writeProfileVector(t, w)
		return
	}
	want := `max by (pod) (last_over_time(kube_pod_info{namespace="workloads",uid="completed-uid"}[40000ms]))`
	if expression != want || r.Form.Get("time") != "140" {
		t.Errorf("Pod UID lookup at %s: %s", r.Form.Get("time"), expression)
	}
	w.Header().Set("Content-Type", "application/json")
	payload := `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"pod":"serving-qwen-0"},"value":[140,"1"]}]}}`
	if _, err := io.WriteString(w, payload); err != nil {
		t.Error(err)
	}
}

func TestHistoricalPodProfileWithoutRecordedIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("queried resource samples without a verified Pod: %s", r.URL.Path)
		}
		writeProfileVector(t, w)
	}))
	defer server.Close()
	name, profile, err := NewPrometheusClient(server.URL).QueryPodProfileByUID(t.Context(), "workloads", "expired", time.Unix(100, 0), time.Unix(140, 0))
	if err != nil || name != "" || profile != nil {
		t.Fatalf("historical profile = %q, %+v, %v", name, profile, err)
	}
}
