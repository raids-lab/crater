package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestJobMetricTrendsKeepGapsAndScope(t *testing.T) {
	from := time.Unix(1_000, 0)
	to := from.Add(10 * time.Minute)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expression := r.FormValue("query")
		if r.URL.Path != "/api/v1/query_range" || !strings.Contains(expression, `namespace="work",pod=~"job-0"`) ||
			r.FormValue("start") != "1000" || r.FormValue("end") != "1600" || r.FormValue("step") != "15" {
			t.Errorf("unexpected range query: %v", r.Form)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		result := []any{}
		if strings.Contains(expression, "container_network_receive_bytes_total") {
			if !strings.Contains(expression, `interface!="lo"`) || !strings.Contains(expression, "rate(") {
				t.Error("expected the Pod receive counter rate without loopback")
			}
			result = append(result, map[string]any{
				"metric": map[string]string{},
				"values": [][]any{{1000, "0"}, {1015, "NaN"}, {1030, "128"}},
			})
		}
		if err := json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   map[string]any{"resultType": "matrix", "result": result},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	trend, err := NewPrometheusClient(server.URL).
		QueryJobMetricTrends(t.Context(), "work", []string{"job-0"}, []string{"network_rx", "gpu_util"}, from, to)
	if err != nil || trend.Status != "partial" || len(trend.Series) != 2 {
		t.Fatalf("unexpected trend: %+v, %v", trend, err)
	}
	assertTrendSamples(t, &trend.Series[0], &trend.Series[1])
}

func assertTrendSamples(t *testing.T, rx, gpu *MetricSeries) {
	t.Helper()
	if rx.Observed != 2 || len(rx.Samples) != 41 || rx.Samples[0] == nil || *rx.Samples[0] != 0 ||
		rx.Samples[1] != nil || rx.Samples[2] == nil || *rx.Samples[2] != 128 {
		t.Fatalf("zero and absent samples were conflated: %+v", rx)
	}
	if gpu.Status != "no_samples" || gpu.Samples != nil || gpu.Mean != nil {
		t.Fatalf("uncollected GPU metrics became measurements: %+v", gpu)
	}
}

func TestNodeNetworkTrendUsesResolvedExporterAndKeepsItsQueryBounded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := strconv.ParseFloat(r.FormValue("step"), 64); err != nil ||
			!strings.Contains(r.FormValue("query"), `instance=~"(dell-68|192\\.0\\.2\\.1)(:[0-9]+)?"`) {
			t.Errorf("exporter was not restricted to the resolved node: %v", r.Form)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}))
	defer server.Close()
	from := time.Unix(1_000, 0)
	to := from.Add(4 * time.Hour)
	trend, err := NewPrometheusClient(server.URL).
		QueryNodeNetworkTrends(t.Context(), []string{"dell-68", "192.0.2.1"}, from, to)
	if err != nil || trend.Status != "unavailable" || len(trend.Series) != 4 ||
		int(to.Sub(from).Seconds())/trend.StepSeconds+1 > 80 {
		t.Fatalf("unexpected node trend: %+v, %v", trend, err)
	}
}
