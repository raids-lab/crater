package monitor

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	prom "github.com/prometheus/common/model"
	"golang.org/x/sync/errgroup"
)

type GPUReading struct {
	Node, Device, Model, Namespace, Pod string
	UtilPercent                         *float32
	UtilSampledAt                       *time.Time
	MemoryUsedMiB                       *float32
	MemorySampledAt                     *time.Time
	AssociationSampledAt                *time.Time
}

// GPUCleanupObservation counts series with the same lookback evidence used by the cleaner.
type GPUCleanupObservation struct {
	CoveredSeries  int `json:"coveredSeries"`
	MatchingSeries int `json:"matchingSeries"`
}

// QueryGPUCleanupObservation includes above-threshold series so zero matches can be
// distinguished from missing observations.
func (p *PrometheusClient) QueryGPUCleanupObservation(
	ctx context.Context, namespace string, pods []string, minutes, threshold int, at time.Time,
) (GPUCleanupObservation, error) {
	const maxLookbackMinutes = 30 * 24 * 60
	const maxCleanupPods = 16
	if namespace == "" || len(pods) == 0 || len(pods) > maxCleanupPods ||
		minutes <= 0 || minutes > maxLookbackMinutes || threshold < 0 || threshold > 100 {
		return GPUCleanupObservation{}, fmt.Errorf("unsupported GPU cleanup scope")
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	selector := fmt.Sprintf("namespace=%q,pod=~%q", namespace, profilePodPattern(pods))
	expression := lowGPUUsagePredicate(selector, strconv.Itoa(minutes), strconv.Itoa(threshold), "<= bool")
	vector, err := p.queryVectorAt(ctx, expression, at)
	if err != nil {
		return GPUCleanupObservation{}, err
	}
	result := GPUCleanupObservation{CoveredSeries: len(vector)}
	for _, sample := range vector {
		if sample.Value == 1 {
			result.MatchingSeries++
		}
	}
	return result, nil
}

// QueryGPUReadings retrieves only the last raw samples in a bounded interval.
// Use raw matrix timestamps so a stale scrape cannot appear to be current.
func (p *PrometheusClient) QueryGPUReadings(
	ctx context.Context, nodes []string, device string, since time.Duration, at time.Time,
) ([]GPUReading, error) {
	if len(nodes) < 1 || len(nodes) > 8 || since < time.Minute || since > 15*time.Minute {
		return nil, fmt.Errorf("invalid GPU monitoring range")
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	selector := fmt.Sprintf("Hostname=~%q", profilePodPattern(nodes))
	if device != "" {
		selector += fmt.Sprintf(",gpu=%q", device)
	}
	var data [2]prom.Matrix
	group, ctx := errgroup.WithContext(ctx)
	for i, metric := range []string{"DCGM_FI_DEV_GPU_UTIL", "DCGM_FI_DEV_FB_USED"} {
		group.Go(func() error {
			query := fmt.Sprintf("%s{%s}[%ds]", metric, selector, int(since.Seconds()))
			value, _, err := p.v1api.Query(ctx, query, at)
			if err != nil {
				return err
			}
			matrix, ok := value.(prom.Matrix)
			if !ok {
				return fmt.Errorf("unexpected GPU monitoring result")
			}
			data[i] = matrix
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return mergeGPUReadings(data), nil
}

type gpuReadingKey struct{ node, device string }

func mergeGPUReadings(data [2]prom.Matrix) []GPUReading {
	mapped := make(map[gpuReadingKey]GPUReading)
	for metric, entries := range data {
		for _, entry := range entries {
			label := entry.Metric
			key := gpuReadingKey{string(label["Hostname"]), string(label["gpu"])}
			if key.node == "" || key.device == "" {
				continue
			}
			result := mapped[key]
			for i := len(entry.Values) - 1; i >= 0; i-- {
				sample := entry.Values[i]
				value := finiteFloat32(float64(sample.Value))
				if value == nil || *value < 0 || (metric == 0 && *value > 100) {
					continue
				}
				result.Node, result.Device = key.node, key.device
				updateGPUReading(&result, label, metric, value, sample.Timestamp.Time())
				mapped[key] = result
				break
			}
		}
	}
	results := make([]GPUReading, 0, len(mapped))
	for _, row := range mapped {
		results = append(results, row)
	}
	slices.SortFunc(results, func(a, b GPUReading) int {
		return strings.Compare(a.Node+"/"+a.Device, b.Node+"/"+b.Device)
	})
	return results
}

func updateGPUReading(result *GPUReading, labels prom.Metric, metric int, value *float32, sampled time.Time) {
	if metric == 0 && (result.UtilSampledAt == nil || sampled.After(*result.UtilSampledAt)) {
		result.UtilPercent, result.UtilSampledAt = value, &sampled
	}
	if metric == 1 && (result.MemorySampledAt == nil || sampled.After(*result.MemorySampledAt)) {
		result.MemoryUsedMiB, result.MemorySampledAt = value, &sampled
	}
	namespace, pod := string(labels["namespace"]), string(labels["pod"])
	if result.AssociationSampledAt == nil || sampled.After(*result.AssociationSampledAt) {
		result.Namespace, result.Pod, result.AssociationSampledAt = namespace, pod, &sampled
		if model := string(labels["modelName"]); model != "" {
			result.Model = model
		}
	} else if sampled.Equal(*result.AssociationSampledAt) && (result.Namespace != namespace || result.Pod != pod) {
		// Scrapes can disagree during a reassignment. Keep the metric but no association.
		result.Namespace, result.Pod = "", ""
	}
}
