package monitor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"time"

	prometheus "github.com/prometheus/client_golang/api/prometheus/v1"
	"github.com/prometheus/common/model"
	"golang.org/x/sync/errgroup"
)

type MetricTrend struct {
	From        time.Time      `json:"from"`
	To          time.Time      `json:"to"`
	StepSeconds int            `json:"stepSeconds"`
	Status      string         `json:"status"`
	Series      []MetricSeries `json:"series"`
}

type MetricSeries struct {
	Metric   string     `json:"metric"`
	Unit     string     `json:"unit"`
	Status   string     `json:"status"`
	Samples  []*float32 `json:"samples,omitempty"`
	Observed int        `json:"observed"`
	Min      *float32   `json:"min,omitempty"`
	Max      *float32   `json:"max,omitempty"`
	Mean     *float32   `json:"mean,omitempty"`
}

type metricExpression struct {
	name, unit, expression string
}

const (
	metricNetworkRX    = "network_rx"
	metricNetworkTX    = "network_tx"
	unitBytesPerSecond = "B/s"
	MetricTrendPartial = "partial"
)

var ErrUnknownJobMetric = errors.New("unknown workload metric")

func IsNetworkTrafficMetric(name string) bool {
	return name == metricNetworkRX || name == metricNetworkTX
}

// QueryJobMetricTrends evaluates fixed queries for the already authorized job Pods.
func (p *PrometheusClient) QueryJobMetricTrends(
	ctx context.Context, namespace string, podNames, metrics []string, from, to time.Time,
) (*MetricTrend, error) {
	labels := fmt.Sprintf("namespace=%q,pod=~%q", namespace, profilePodPattern(podNames))
	containers := labels + `,container!="POD",container!=""`
	interfaces := labels + `,interface!="lo",interface!=""`
	expressions := make([]metricExpression, 0, len(metrics))
	for _, name := range metrics {
		metric, ok := workloadMetricExpression(name, labels, containers, interfaces)
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrUnknownJobMetric, name)
		}
		expressions = append(expressions, metric)
	}
	return p.queryMetricTrend(ctx, expressions, from, to)
}

func workloadMetricExpression(name, pods, containers, interfaces string) (metricExpression, bool) {
	metric := metricExpression{name: name}
	switch name {
	case "cpu":
		metric.unit = "cores"
		metric.expression = fmt.Sprintf("sum(max by (pod,container) (rate(container_cpu_usage_seconds_total{%s}[2m])))", containers)
	case "memory":
		metric.unit = "MiB"
		metric.expression = fmt.Sprintf("sum(max by (pod,container) (%s{%s})) / %d", cpuMemoryMetric, containers, bytesPerMiB)
	case "gpu_util":
		metric.unit, metric.expression = "percent", deviceGauge("avg", gpuUtilMetric, pods)
	case "gpu_memory":
		metric.unit, metric.expression = "MiB", deviceGauge("sum", gpuFBUsed, pods)
	case "gpu_sm_active", "gpu_sm_occupancy", "gpu_tensor_active", "gpu_dram_active":
		dcgm := map[string]string{
			"gpu_sm_active": "DCGM_FI_PROF_SM_ACTIVE", "gpu_sm_occupancy": "DCGM_FI_PROF_SM_OCCUPANCY",
			"gpu_tensor_active": "DCGM_FI_PROF_PIPE_TENSOR_ACTIVE", "gpu_dram_active": "DCGM_FI_PROF_DRAM_ACTIVE",
		}
		metric.unit, metric.expression = "percent", deviceGauge("avg", dcgm[name], pods)+" * 100"
	case metricNetworkRX, metricNetworkTX:
		counter := networkCounter(name, "container_network_")
		metric.unit, metric.expression = unitBytesPerSecond, throughput(counter, interfaces, "pod,interface")
	default:
		return metricExpression{}, false
	}
	return metric, true
}

func deviceGauge(aggregation, metric, labels string) string {
	return fmt.Sprintf("%s(max by (pod,UUID,gpu) (%s{%s}))", aggregation, metric, labels)
}

func networkCounter(name, prefix string) string {
	if name == metricNetworkTX {
		return prefix + "transmit_bytes_total"
	}
	return prefix + "receive_bytes_total"
}

func throughput(counter, labels, group string) string {
	return fmt.Sprintf("sum(max by (%s) (rate(%s{%s}[2m])))", group, counter, labels)
}

// QueryNodeNetworkTrends reads interface counters for a resolved Kubernetes node.
func (p *PrometheusClient) QueryNodeNetworkTrends(
	ctx context.Context, addresses []string, from, to time.Time,
) (*MetricTrend, error) {
	targets := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if ip := net.ParseIP(address); ip != nil && ip.To4() == nil {
			address = "[" + address + "]"
		}
		targets = append(targets, address)
	}
	target := fmt.Sprintf("instance=~%q", "("+profilePodPattern(targets)+")(:[0-9]+)?")
	ethernet := target + `,device!="lo",device!=""`
	return p.queryMetricTrend(ctx, []metricExpression{
		{metricNetworkRX, unitBytesPerSecond, throughput(networkCounter(metricNetworkRX, "node_network_"), ethernet, "device")},
		{metricNetworkTX, unitBytesPerSecond, throughput(networkCounter(metricNetworkTX, "node_network_"), ethernet, "device")},
		{"rdma_rx", unitBytesPerSecond, throughput("node_infiniband_port_data_received_bytes_total", target, "device,port")},
		{"rdma_tx", unitBytesPerSecond, throughput("node_infiniband_port_data_transmitted_bytes_total", target, "device,port")},
	}, from, to)
}

func (p *PrometheusClient) queryMetricTrend(
	ctx context.Context, expressions []metricExpression, from, to time.Time,
) (*MetricTrend, error) {
	const (
		maxPoints          = 80
		minimumStepSeconds = 15
	)
	start := newProfileWindow("", "", from, to).start
	from = time.UnixMilli(start).In(from.Location())
	stepSeconds := max(minimumStepSeconds, int(math.Ceil(to.Sub(from).Seconds()/float64(maxPoints-1))))
	r := prometheus.Range{Start: from, End: to, Step: time.Duration(stepSeconds) * time.Second}
	trend := &MetricTrend{
		From: from, To: to, StepSeconds: stepSeconds, Status: "unavailable",
		Series: make([]MetricSeries, len(expressions)),
	}
	if !to.After(from) {
		return trend, nil
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	failures := make([]error, len(expressions))
	var group errgroup.Group
	group.SetLimit(profileQueryConcurrency)
	for index, expression := range expressions {
		group.Go(func() error {
			trend.Series[index], failures[index] = p.queryMetricSeries(ctx, expression, r)
			return nil
		})
	}
	_ = group.Wait()
	if slices.Index(failures, nil) < 0 {
		return nil, errors.Join(failures...)
	}
	observed := 0
	for _, series := range trend.Series {
		if series.Observed > 0 {
			observed++
		}
	}
	switch {
	case observed == len(trend.Series):
		trend.Status = "available"
	case observed > 0:
		trend.Status = MetricTrendPartial
	}
	return trend, nil
}

func (p *PrometheusClient) queryMetricSeries(
	ctx context.Context, expression metricExpression, r prometheus.Range,
) (MetricSeries, error) {
	series := MetricSeries{Metric: expression.name, Unit: expression.unit, Status: "failed"}
	value, _, err := p.v1api.QueryRange(ctx, expression.expression, r, prometheus.WithLookbackDelta(time.Minute))
	if err != nil {
		return series, err
	}
	matrix, ok := value.(model.Matrix)
	if !ok || len(matrix) > 1 {
		return series, errors.New("expected at most one metric series")
	}
	series.Status = "no_samples"
	if len(matrix) == 0 {
		return series, nil
	}
	samples := make([]*float32, int(r.End.Sub(r.Start)/r.Step)+1)
	var moments metricMoments
	for _, sample := range matrix[0].Values {
		offset := int64(sample.Timestamp) - r.Start.UnixMilli()
		index := offset / r.Step.Milliseconds()
		if offset < 0 || index >= int64(len(samples)) || offset%r.Step.Milliseconds() != 0 {
			continue
		}
		if point := finiteFloat32(float64(sample.Value)); point != nil && samples[index] == nil {
			samples[index] = point
			moments.add(float64(*point), 1)
			if series.Min == nil || *point < *series.Min {
				series.Min = point
			}
			series.Observed++
		}
	}
	if summary := moments.summary(); summary != nil {
		series.Status, series.Samples = "available", samples
		series.Mean, series.Max = finiteFloat32(summary.avg), finiteFloat32(summary.max)
	}
	return series, nil
}
