package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/common/model"
)

// GPUUsageWindow contains the GPU series with sufficient observations, keyed by Pod name.
// Absent series have unknown utilization.
type GPUUsageWindow map[string][]GPUObservation

// GPUObservation is evidence from a single device, including the sample at the start of the window.
type GPUObservation struct {
	Device string
	Since  time.Time
	Low    bool
}

type scrapeTarget struct {
	job, instance string
}

const (
	scrapeTargetsTimeout = 10 * time.Second
	minimumCoverage      = 0.9
	minimumGPUSamples    = 2
)

func targetOf(labels model.LabelSet) scrapeTarget {
	return scrapeTarget{job: string(labels["job"]), instance: string(labels["instance"])}
}

// QueryGPUUsageWindows uses two namespace queries and the active targets' actual scrape intervals.
func (p *PrometheusClient) QueryGPUUsageWindows(
	ctx context.Context, namespace string, cleanupMinutes, reminderMinutes, limit int, at time.Time,
) (cleanup, reminder GPUUsageWindow, err error) {
	intervals, err := p.scrapeIntervals(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("read GPU scrape intervals: %w", err)
	}
	cleanup, err = p.queryGPUUsageWindow(ctx, namespace, nil, cleanupMinutes, limit, at, intervals)
	if err != nil {
		return nil, nil, fmt.Errorf("query GPU utilization for cleanup: %w", err)
	}
	reminder, err = p.queryGPUUsageWindow(ctx, namespace, nil, reminderMinutes, limit, at, intervals)
	if err != nil {
		return nil, nil, fmt.Errorf("query GPU utilization for reminders: %w", err)
	}
	return cleanup, reminder, nil
}

// QueryGPUUsageWindowForPods evaluates the cleaner's window for a bounded Pod selection.
func (p *PrometheusClient) QueryGPUUsageWindowForPods(
	ctx context.Context, namespace string, pods []string, minutes, limit int, at time.Time,
) (GPUUsageWindow, error) {
	const maxCleanupPods = 16
	const maxLookbackMinutes = 30 * 24 * 60
	if namespace == "" || len(pods) == 0 || len(pods) > maxCleanupPods ||
		minutes <= 0 || minutes > maxLookbackMinutes || limit < 0 || limit > 100 {
		return nil, fmt.Errorf("unsupported GPU cleanup scope")
	}
	intervals, err := p.scrapeIntervals(ctx)
	if err != nil {
		return nil, fmt.Errorf("read GPU scrape intervals: %w", err)
	}
	return p.queryGPUUsageWindow(ctx, namespace, pods, minutes, limit, at, intervals)
}

func (p *PrometheusClient) scrapeIntervals(ctx context.Context) (map[scrapeTarget]time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, scrapeTargetsTimeout)
	defer cancel()
	url := p.client.URL("/api/v1/targets", nil)
	url.RawQuery = "state=active"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	// The Prometheus API client reads and closes the body. Its public Target type omits scrapeInterval.
	resp, body, err := p.client.Do(ctx, req) //nolint:bodyclose // api.Client.Do closes the response body.
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("target discovery returned HTTP %d", resp.StatusCode)
	}
	var envelope struct {
		Status string `json:"status"`
		Data   struct {
			ActiveTargets []struct {
				Labels   model.LabelSet `json:"labels"`
				Interval string         `json:"scrapeInterval"`
				Health   string         `json:"health"`
			} `json:"activeTargets"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	if envelope.Status != "success" {
		return nil, fmt.Errorf("target discovery did not return active targets")
	}
	intervals := make(map[scrapeTarget]time.Duration, len(envelope.Data.ActiveTargets))
	for _, target := range envelope.Data.ActiveTargets {
		key := targetOf(target.Labels)
		if key.job == "" || key.instance == "" {
			continue
		}
		interval, err := model.ParseDuration(target.Interval)
		if err != nil || interval <= 0 || target.Health != "up" {
			interval = 0
		}
		// Conflicting target metadata does not establish a known cadence.
		if previous, found := intervals[key]; found && previous != time.Duration(interval) {
			interval = 0
		}
		intervals[key] = time.Duration(interval)
	}
	return intervals, nil
}

const windowStatistic = "crater_gpu_window_stat"

func gpuUsageWindowExpression(namespace string, pods []string, minutes int) string {
	selector := fmt.Sprintf(`%s{namespace=%q,pod!=""}`, gpuUtilMetric, namespace)
	if len(pods) > 0 {
		selector = fmt.Sprintf(`%s{namespace=%q,pod=~%q}`, gpuUtilMetric, namespace, profilePodPattern(pods))
	}
	window := fmt.Sprintf("%s[%dm]", selector, minutes)
	return strings.Join([]string{
		gpuWindowStatistic("count_over_time("+window+")", "count"),
		gpuWindowStatistic("min_over_time("+window+")", "min"),
		gpuWindowStatistic("max_over_time("+window+")", "max"),
		gpuWindowStatistic(fmt.Sprintf("timestamp(%s offset %dm)", selector, minutes), "start"),
		gpuWindowStatistic("timestamp("+selector+")", "latest"),
	}, " or ")
}

func gpuWindowStatistic(expression, statistic string) string {
	return fmt.Sprintf(`label_replace(%s, %q, %q, "pod", ".+")`, expression, windowStatistic, statistic)
}

func (p *PrometheusClient) queryGPUUsageWindow(
	ctx context.Context, namespace string, pods []string, minutes, limit int, at time.Time, intervals map[scrapeTarget]time.Duration,
) (GPUUsageWindow, error) {
	samples, err := p.queryVectorAt(ctx, gpuUsageWindowExpression(namespace, pods, minutes), at)
	if err != nil {
		return nil, err
	}
	return observedGPUUsage(samples, time.Duration(minutes)*time.Minute, limit, at, intervals), nil
}

func observedGPUUsage(
	samples model.Vector, window time.Duration, limit int, at time.Time, intervals map[scrapeTarget]time.Duration,
) GPUUsageWindow {
	type statistics struct {
		labels model.Metric
		values map[model.LabelValue]float64
	}
	series := make(map[string]statistics)
	for _, sample := range samples {
		kind, found := sample.Metric[windowStatistic]
		if !found {
			continue
		}
		labels := sample.Metric.Clone()
		delete(labels, windowStatistic)
		delete(labels, model.MetricNameLabel)
		key := labels.String()
		stats, exists := series[key]
		if !exists {
			stats = statistics{labels: labels, values: make(map[model.LabelValue]float64)}
			series[key] = stats
		}
		stats.values[kind] = float64(sample.Value)
	}

	observed := make(GPUUsageWindow)
	for _, stats := range series {
		labelSet := model.LabelSet(stats.labels)
		pod := string(labelSet["pod"])
		device := string(labelSet["UUID"])
		if device == "" && labelSet["gpu"] != "" {
			device = "gpu:" + string(labelSet["gpu"])
		}
		interval := intervals[targetOf(labelSet)]
		if pod == "" || device == "" || interval <= 0 || interval >= window {
			continue
		}
		if since, ok := coveredGPUWindow(stats.values, interval, window, at); ok {
			observed[pod] = append(observed[pod], GPUObservation{Device: device, Since: since, Low: stats.values["max"] <= float64(limit)})
		}
	}
	return observed
}

func coveredGPUWindow(
	values map[model.LabelValue]float64, interval, window time.Duration, at time.Time,
) (time.Time, bool) {
	count, hasCount := values["count"]
	minimum, hasMin := values["min"]
	maximum, hasMax := values["max"]
	start, hasStart := values["start"]
	latest, hasLatest := values["latest"]
	if !hasCount || !hasMin || !hasMax || !hasStart || !hasLatest || minimum < 0 || maximum > 100 {
		return time.Time{}, false
	}
	// Require 90% of the expected scrapes, at least two samples, and a fresh sample at each boundary.
	expected := float64(window) / float64(interval)
	if count < max(minimumGPUSamples, math.Ceil(minimumCoverage*expected)) {
		return time.Time{}, false
	}
	startTime, latestTime := promTimestamp(start), promTimestamp(latest)
	windowStart := at.Add(-window)
	boundaryTolerance := min(window, interval+min(interval, window-interval))
	if startTime.After(windowStart) || windowStart.Sub(startTime) > boundaryTolerance ||
		latestTime.After(at) || at.Sub(latestTime) > boundaryTolerance || !latestTime.After(windowStart) {
		return time.Time{}, false
	}
	return startTime, true
}

func promTimestamp(timestamp float64) time.Time {
	seconds, fraction := math.Modf(timestamp)
	return time.Unix(int64(seconds), int64(math.Round(fraction*float64(time.Second))))
}
