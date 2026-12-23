package monitor

import (
	"context"
	"time"
)

// PrometheusClient is a client for Prometheus
type PrometheusInterface interface {
	///////////// Node Related //////////////

	// QueryNodeCPUUsageRatio queries the CPU usage ratio of a node
	QueryNodeCPUUsageRatio() map[string]float32

	// QueryNodeMemoryUsageRatio queries the memory usage ratio of a node
	QueryNodeMemoryUsageRatio() map[string]float32

	// QueryNodeGPUUtil queries the GPU utilization of a node
	QueryNodeGPUUtil() []NodeGPUUtil

	// QueryNodeGPUUtil queries the GPU utilization of a node in namespace
	QueryNodeGPUUtilInNS(namespace string) []NodeGPUUtil

	QueryGPUReadings(ctx context.Context, nodes []string, device string, since time.Duration, at time.Time) ([]GPUReading, error)

	QueryNodeNetworkTrends(ctx context.Context, addresses []string, from, to time.Time) (*MetricTrend, error)

	// QueryNodeGPUPodMapping queries the GPU-Pod mapping for a specific node
	// Returns a map where key is GPU ID and value is NodeGPUUtil containing pod info
	QueryNodeGPUPodMapping(nodeName string) map[string]NodeGPUUtil

	// QueryNodeAllocatedCPU queries the allocated CPU of each node
	QueryNodeAllocatedCPU() map[string]float32

	// QueryNodeAllocatedMemory queries the allocated memory of each node
	QueryNodeAllocatedMemory() map[string]int

	// QueryNodeRunningCount queries the running pod of each node
	QueryNodeRunningPodCount() map[string]int

	// QueryNodeAllocatedGPU queries the allocated GPU of each node
	QueryNodeAllocatedGPU() map[string]int

	///////////// Pod Related //////////////

	// QueryPodCPURatio queries the CPU ratio of a pod
	QueryPodCPUUsage(podName string) float32

	// QueryPodCPUAllocate queries the CPU allocate of a pod
	QueryPodCPUAllocate(podName string, namespace string) int

	// QueryPodMemoryRatio queries the memory ratio of a pod
	QueryPodMemoryUsage(podName string) int

	// QueryPodMemoryAllocate queries the memory allocate of a pod
	QueryPodMemoryAllocate(podName string, namespace string) int

	// QueryPodGPUAllocate queries the GPU allocate of a pod
	QueryPodGPUAllocate(podName string, namespace string) map[string]int

	// QueryPodProfileMetric queries the profile metric of a pod (used for AiJob)
	QueryPodProfileMetric(namespace, podname string) (PodUtil, error)

	// QueryProfileDataContext returns nil, nil when no samples are available.
	QueryProfileDataContext(ctx context.Context, namespace string, podNames []string, from, to time.Time) (*ProfileData, error)

	// QueryPodProfileByUID resolves a historical Pod using its UID and recorded lifetime.
	QueryPodProfileByUID(ctx context.Context, namespace, podUID string, from, to time.Time) (string, *ProfileData, error)

	QueryJobMetricTrends(ctx context.Context, namespace string, podNames, metrics []string, from, to time.Time) (*MetricTrend, error)

	GetPodOwner(podName string) string

	///////////// Job Related //////////////

	// GetJobPodsList returns the job pods list
	GetJobPodsList() map[string][]string

	// GetLeastUsedGPUJobList returns the least used GPU job list
	GetLeastUsedGPUJobList(podName, _time, util string) int

	// QueryGPUUsageWindows evaluates the cleanup and reminder windows at the same instant.
	QueryGPUUsageWindows(ctx context.Context, namespace string, cleanupMinutes, reminderMinutes, limit int, at time.Time) (
		cleanup, reminder GPUUsageWindow, err error,
	)
}
