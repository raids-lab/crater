package monitor

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/histogram"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/value"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb/chunkenc"
	"github.com/prometheus/prometheus/tsdb/chunks"
	"github.com/prometheus/prometheus/util/annotations"
)

func TestGPUUsageWindowPromQL(t *testing.T) {
	unavailable := gpuPoints(0, 110, 10, 0)
	unavailable = append(unavailable, testGPUSample{at: 120_000, reading: math.Float64frombits(value.StaleNaN)})
	series := []storage.Series{
		gpuSeries("jobs", "low", "0", "a", gpuPoints(0, 120, 10, 0)),
		gpuSeries("jobs", "gap", "0", "a", gpuPoints(0, 120, 10, 0, 70, 80, 90, 100)),
		gpuSeries("jobs", "new", "0", "a", gpuPoints(70, 120, 10, 0)),
		gpuSeries("jobs", "mixed", "0", "a", gpuPoints(0, 120, 10, 65)),
		gpuSeries("jobs", "mixed", "1", "a", gpuPoints(0, 120, 10, 0)),
		gpuSeries("jobs", "high", "0", "a", gpuPoints(0, 120, 10, 65)),
		gpuSeries("jobs", "unknown-cadence", "0", "b", gpuPoints(0, 120, 10, 0)),
		gpuSeries("jobs", "unavailable", "0", "a", unavailable),
		gpuSeries("jobs", "invalid", "0", "a", gpuPoints(0, 120, 10, 200)),
		gpuSeries("jobs", "stale", "0", "a", gpuPoints(0, 95, 5, 0)),
		gpuSeries("jobs", "stale-start", "0", "a", append(gpuPoints(0, 30, 10, 0), gpuPoints(70, 120, 10, 0)...)),
		gpuSeries("other", "elsewhere", "0", "a", gpuPoints(0, 120, 10, 0)),
	}
	queryable := &storage.MockQueryable{MockQuerier: &storage.MockQuerier{
		SelectMockFunction: func(_ bool, _ *storage.SelectHints, matchers ...*labels.Matcher) storage.SeriesSet {
			return selectGPUSeries(series, matchers)
		},
	}}
	at := time.Unix(120, 0)
	engine := promql.NewEngine(promql.EngineOpts{MaxSamples: 10000, Timeout: time.Second, LookbackDelta: 5 * time.Minute})
	observe := func(pods []string) GPUUsageWindow {
		query, err := engine.NewInstantQuery(t.Context(), queryable, nil, gpuUsageWindowExpression("jobs", pods, 1), at)
		if err != nil {
			t.Fatal(err)
		}
		defer query.Close()
		vector, err := query.Exec(t.Context()).Vector()
		if err != nil {
			t.Fatal(err)
		}
		var samples model.Vector
		for _, sample := range vector {
			metric := make(model.Metric)
			sample.Metric.Range(func(label labels.Label) {
				metric[model.LabelName(label.Name)] = model.LabelValue(label.Value)
			})
			samples = append(samples, &model.Sample{Metric: metric, Value: model.SampleValue(sample.F)})
		}
		return observedGPUUsage(samples, time.Minute, 0, at,
			map[scrapeTarget]time.Duration{{job: "dcgm", instance: "a"}: 10 * time.Second})
	}
	observed := observe(nil)
	scoped := observe([]string{"low", "gap", "stale", "stale-start", "unknown-cadence"})
	if len(scoped) != 1 || !slices.Equal(scoped["low"], observed["low"]) {
		t.Fatalf("scoped evaluation differs from the cleaner: %v", scoped)
	}
	for _, tc := range []struct {
		pod            string
		wantLow, total int
	}{
		{pod: "low", wantLow: 1, total: 1},
		{pod: "high", total: 1},
		{pod: "mixed", wantLow: 1, total: 2},
		{pod: "gap"},
		{pod: "new"},
		{pod: "stale"},
		{pod: "stale-start"},
		{pod: "unavailable"},
		{pod: "unknown-cadence"},
		{pod: "invalid"},
		{pod: "elsewhere"},
	} {
		t.Run(tc.pod, func(t *testing.T) {
			got := observed[tc.pod]
			low := 0
			for _, s := range got {
				if s.Low {
					low++
				}
				if !s.Since.Equal(at.Add(-time.Minute)) {
					t.Errorf("sample at lower boundary = %v", s.Since)
				}
			}
			if len(got) != tc.total || low != tc.wantLow {
				t.Fatalf("observations = %v, want %d low of %d", got, tc.wantLow, tc.total)
			}
		})
	}
}

type testGPUSample struct {
	at      int64
	reading float64
}

func (s testGPUSample) T() int64                    { return s.at }
func (s testGPUSample) F() float64                  { return s.reading }
func (testGPUSample) H() *histogram.Histogram       { return nil }
func (testGPUSample) FH() *histogram.FloatHistogram { return nil }
func (testGPUSample) Type() chunkenc.ValueType      { return chunkenc.ValFloat }

func gpuPoints(start, end, step int, reading float64, holes ...int) []chunks.Sample {
	var samples []chunks.Sample
	for second := start; second <= end; second += step {
		if !slices.Contains(holes, second) {
			samples = append(samples, testGPUSample{at: int64(second) * 1000, reading: reading})
		}
	}
	return samples
}

func gpuSeries(namespace, pod, gpu, instance string, points []chunks.Sample) storage.Series {
	return storage.NewListSeries(
		labels.FromStrings("__name__", gpuUtilMetric, "namespace", namespace, "pod", pod, "gpu", gpu, "job", "dcgm", "instance", instance),
		points,
	)
}

type testGPUSeriesSet struct {
	series []storage.Series
	pos    int
}

func (s *testGPUSeriesSet) Next() bool {
	s.pos++
	return s.pos < len(s.series)
}
func (s *testGPUSeriesSet) At() storage.Series              { return s.series[s.pos] }
func (*testGPUSeriesSet) Err() error                        { return nil }
func (*testGPUSeriesSet) Warnings() annotations.Annotations { return nil }

func selectGPUSeries(series []storage.Series, matchers []*labels.Matcher) storage.SeriesSet {
	matching := make([]storage.Series, 0, len(series))
	for _, s := range series {
		if !slices.ContainsFunc(matchers, func(m *labels.Matcher) bool {
			return !m.Matches(s.Labels().Get(m.Name))
		}) {
			matching = append(matching, s)
		}
	}
	slices.SortFunc(matching, func(a, b storage.Series) int { return labels.Compare(a.Labels(), b.Labels()) })
	return &testGPUSeriesSet{series: matching, pos: -1}
}

func TestGPUUsageWindowsUseOneEvaluationTimeAndPropagateErrors(t *testing.T) {
	var mu sync.Mutex
	var windows, evaluationTimes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/targets" {
			fmt.Fprint(w, `{"status":"success","data":{"activeTargets":[{"labels":{"job":"dcgm","instance":"a"},"scrapeInterval":"1s","health":"up"}]}}`)
			return
		}
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("unexpected monitoring path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		evaluationTimes = append(evaluationTimes, r.FormValue("time"))
		if strings.Contains(r.FormValue("query"), "[90m]") {
			windows = append(windows, "90m")
			fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
			return
		}
		if strings.Contains(r.FormValue("query"), "[60m]") {
			windows = append(windows, "60m")
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	client := NewPrometheusClient(server.URL)
	cleanup, reminder, err := client.QueryGPUUsageWindows(t.Context(), "jobs", 90, 60, 0, time.Unix(12000, 0))
	if err == nil || cleanup != nil || reminder != nil {
		t.Fatalf("window failure returned %v, %v, %v", cleanup, reminder, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(windows, []string{"90m", "60m"}) || !slices.Equal(evaluationTimes, []string{"12000", "12000"}) {
		t.Fatalf("windows = %v, times = %v", windows, evaluationTimes)
	}
}
