package monitor

import (
	"context"
	"fmt"
	"slices"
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

type gpuReadingKey struct{ node, device, model, namespace, pod string }

func mergeGPUReadings(data [2]prom.Matrix) []GPUReading {
	mapped := make(map[gpuReadingKey]GPUReading)
	for metric, entries := range data {
		for _, entry := range entries {
			if len(entry.Values) == 0 {
				continue
			}
			label := entry.Metric
			key := gpuReadingKey{
				string(label["Hostname"]), string(label["gpu"]), string(label["modelName"]),
				string(label["namespace"]), string(label["pod"]),
			}
			if key.node == "" || key.device == "" {
				continue
			}
			result := mapped[key]
			updateGPUReading(&result, &key, metric, entry.Values[len(entry.Values)-1])
			mapped[key] = result
		}
	}
	results := make([]GPUReading, 0, len(mapped))
	for _, row := range mapped {
		results = append(results, row)
	}
	slices.SortFunc(results, func(a, b GPUReading) int {
		return strings.Compare(a.Node+"/"+a.Device+"/"+a.Model+"/"+a.Namespace+"/"+a.Pod,
			b.Node+"/"+b.Device+"/"+b.Model+"/"+b.Namespace+"/"+b.Pod)
	})
	return results
}

func updateGPUReading(result *GPUReading, key *gpuReadingKey, metric int, sample prom.SamplePair) {
	value, sampled := finiteFloat32(float64(sample.Value)), sample.Timestamp.Time()
	if value == nil || *value < 0 || (metric == 0 && *value > 100) {
		return
	}
	result.Node, result.Device, result.Model, result.Namespace, result.Pod = key.node, key.device, key.model, key.namespace, key.pod
	if metric == 0 && (result.UtilSampledAt == nil || sampled.After(*result.UtilSampledAt)) {
		result.UtilPercent, result.UtilSampledAt = value, &sampled
	}
	if metric == 1 && (result.MemorySampledAt == nil || sampled.After(*result.MemorySampledAt)) {
		result.MemoryUsedMiB, result.MemorySampledAt = value, &sampled
	}
}
