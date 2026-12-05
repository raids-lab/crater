//nolint:lll // Promtheus Query is too long
package monitor

import (
	"context"
	"fmt"
	"time"

	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/pkg/config"
)

func (p *PrometheusClient) QueryPodProfileMetric(namespace, podname string) (PodUtil, error) {
	podUtil := PodUtil{}
	var err error
	podUtil.CPUMemMax, err = p.queryMetric(fmt.Sprintf("max_over_time(container_memory_usage_bytes{namespace=%q,pod=%q,container!=\"POD\",container!=\"\"}[60s])/1048576", namespace, podname))
	if err != nil {
		return podUtil, err
	}
	podUtil.GPUUtilAvg, err = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_DEV_GPU_UTIL{namespace=%q,pod=%q}[60s])/100", namespace, podname))
	podUtil.GPUUtilMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_DEV_GPU_UTIL{namespace=%q,pod=%q}[60s])/100", namespace, podname))
	podUtil.GPUUtilStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_DEV_GPU_UTIL{namespace=%q,pod=%q}[60s])/100", namespace, podname))
	podUtil.SMActiveAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_SM_ACTIVE{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.SMActiveMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_SM_ACTIVE{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.SMActiveStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_PROF_SM_ACTIVE{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.SMOccupancyAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_SM_OCCUPANCY{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.SMOccupancyMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_SM_OCCUPANCY{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.SMOccupancyStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_PROF_SM_OCCUPANCY{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.DramUtilAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_DRAM_ACTIVE{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.DramUtilMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_DRAM_ACTIVE{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.DramUtilStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_PROF_DRAM_ACTIVE{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.MemCopyUtilAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_DEV_MEM_COPY_UTIL{namespace=%q,pod=%q}[60s])/100", namespace, podname))
	podUtil.MemCopyUtilMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_DEV_MEM_COPY_UTIL{namespace=%q,pod=%q}[60s])/100", namespace, podname))
	podUtil.MemCopyUtilStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_DEV_MEM_COPY_UTIL{namespace=%q,pod=%q}[60s])/100", namespace, podname))
	podUtil.PCIETxAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_PCIE_TX_BYTES{namespace=%q,pod=%q}[60s])/1048576", namespace, podname))
	podUtil.PCIETxMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_PCIE_TX_BYTES{namespace=%q,pod=%q}[60s])/1048576", namespace, podname))
	podUtil.PCIERxAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_PCIE_RX_BYTES{namespace=%q,pod=%q}[60s])/1048576", namespace, podname))
	podUtil.PCIERxMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_PCIE_RX_BYTES{namespace=%q,pod=%q}[60s])/1048576", namespace, podname))
	podUtil.CPUUsageAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(irate(container_cpu_usage_seconds_total{namespace=%q,pod=%q,container!=\"POD\",container!=\"\"}[30s])[2m:])", namespace, podname))
	podUtil.GPUMemMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_DEV_FB_USED{namespace=%q,pod=%q}[60s])", namespace, podname))
	podUtil.CPUMemMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(container_memory_usage_bytes{namespace=%q,pod=%q,container!=\"POD\",container!=\"\"}[60s])/1048576", namespace, podname))

	if err != nil || podUtil.GPUUtilAvg == 0 {
		// TODO(liyilong): 为了中期兼容，先使用默认值
		nodeName := "cn-beijing.10.168.205.227"
		podUtil.GPUUtilAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_DEV_GPU_UTIL{node=%q}[60s])/100", nodeName))
		podUtil.GPUUtilMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_DEV_GPU_UTIL{node=%q}[60s])/100", nodeName))
		podUtil.GPUUtilStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_DEV_GPU_UTIL{node=%q}[60s])/100", nodeName))
		podUtil.SMActiveAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_SM_ACTIVE{node=%q}[60s])", nodeName))
		podUtil.SMActiveMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_SM_ACTIVE{node=%q}[60s])", nodeName))
		podUtil.SMActiveStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_PROF_SM_ACTIVE{node=%q}[60s])", nodeName))
		podUtil.SMOccupancyAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_SM_OCCUPANCY{node=%q}[60s])", nodeName))
		podUtil.SMOccupancyMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_SM_OCCUPANCY{node=%q}[60s])", nodeName))
		podUtil.SMOccupancyStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_PROF_SM_OCCUPANCY{node=%q}[60s])", nodeName))
		podUtil.DramUtilAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_DRAM_ACTIVE{node=%q}[60s])", nodeName))
		podUtil.DramUtilMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_DRAM_ACTIVE{node=%q}[60s])", nodeName))
		podUtil.DramUtilStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_PROF_DRAM_ACTIVE{node=%q}[60s])", nodeName))
		podUtil.MemCopyUtilAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_DEV_MEM_COPY_UTIL{node=%q}[60s])/100", nodeName))
		podUtil.MemCopyUtilMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_DEV_MEM_COPY_UTIL{node=%q}[60s])/100", nodeName))
		podUtil.MemCopyUtilStd, _ = p.queryMetric(fmt.Sprintf("stddev_over_time(DCGM_FI_DEV_MEM_COPY_UTIL{node=%q}[60s])/100", nodeName))
		podUtil.PCIETxAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_PCIE_TX_BYTES{node=%q}[60s])/1048576", nodeName))
		podUtil.PCIETxMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_PCIE_TX_BYTES{node=%q}[60s])/1048576", nodeName))
		podUtil.PCIERxAvg, _ = p.queryMetric(fmt.Sprintf("avg_over_time(DCGM_FI_PROF_PCIE_RX_BYTES{node=%q}[60s])/1048576", nodeName))
		podUtil.PCIERxMax, _ = p.queryMetric(fmt.Sprintf("max_over_time(DCGM_FI_PROF_PCIE_RX_BYTES{node=%q}[60s])/1048576", nodeName))
	}

	return podUtil, nil
}

func (p *PrometheusClient) QueryNodeCPUUsageRatio() map[string]float32 {
	query := `100 - (avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])) * 100)`
	data, err := p.float32MapQuery(query, "instance")
	if err != nil {
		klog.Errorf("QueryNodeCPUUsageRatio error: %v", err)
		return nil
	}
	return data
}

func (p *PrometheusClient) QueryNodeMemoryUsageRatio() map[string]float32 {
	query := "(1 - (avg by (instance) (node_memory_MemAvailable_bytes) / avg by (instance) (node_memory_MemTotal_bytes))) * 100"
	data, err := p.float32MapQuery(query, "instance")
	if err != nil {
		klog.Errorf("QueryNodeMemoryUsageRatio error: %v", err)
		return nil
	}
	return data
}

// QueryNodeAllocatedMemory returns the allocated memory of each node
func (p *PrometheusClient) QueryNodeAllocatedMemory() map[string]int {
	query := `sum by (node) (
		kube_pod_container_resource_requests{resource="memory"} * 
		on(pod, namespace) group_left() 
		(kube_pod_status_phase{phase="Running"})
	  )`
	data, err := p.intMapQuery(query, "node")
	if err != nil {
		klog.Errorf("QueryNodeAllocatedMemory error: %v", err)
		return nil
	}
	return data
}

// QueryNodeAllocatedCPU returns the allocated CPU of each node
func (p *PrometheusClient) QueryNodeAllocatedCPU() map[string]float32 {
	query := `sum by (node) (
		kube_pod_container_resource_requests{resource="cpu"} * 
		on(pod, namespace) group_left() 
		(kube_pod_status_phase{phase="Running"})
	  )`
	data, err := p.float32MapQuery(query, "node")
	if err != nil {
		klog.Errorf("QueryNodeAllocatedCPU error: %v", err)
		return nil
	}
	return data
}

// QueryNodeAllocatedGPU returns the allocated GPU of each node
func (p *PrometheusClient) QueryNodeAllocatedGPU() map[string]int {
	query := `sum by (node) (
		kube_pod_container_resource_requests{resource=~"nvidia_.*"} * 
		on(pod, namespace) group_left() 
		(kube_pod_status_phase{phase="Running"})
	  )`
	data, err := p.intMapQuery(query, "node")
	if err != nil {
		klog.Errorf("QueryNodeAllocatedGPU error: %v", err)
		return nil
	}
	return data
}

// QueryNodeRunningPodCount returns the running pod of each node
func (p *PrometheusClient) QueryNodeRunningPodCount() map[string]int {
	query := fmt.Sprintf(`count by (node) (
	    kube_pod_status_phase{phase="Running"} * 
		on(pod) group_left(node, created_by_kind) kube_pod_info{namespace=%q, created_by_kind=~".*Job.*"} == 1
	)`, config.GetConfig().Namespaces.Job)
	data, err := p.intMapQuery(query, "node")
	if err != nil {
		klog.Errorf("QueryNodeRunningPodCount error: %v", err)
		return nil
	}
	return data
}

func (p *PrometheusClient) QueryPodCPUUsage(podName string) float32 {
	query := fmt.Sprintf("sum(rate(container_cpu_usage_seconds_total{pod=%q}[5m]))", podName)
	data, err := p.float32MapQuery(query, "")
	if err != nil {
		klog.Errorf("QueryPodCPURatio error: %v", err)
		return 0.0
	}
	var sum float32
	for _, v := range data {
		sum += v
	}
	return sum
}

func (p *PrometheusClient) QueryPodCPUAllocate(podName, namespace string) int {
	query := fmt.Sprintf("kube_pod_container_resource_requests{pod=%q, namespace=%q, resource=\"cpu\"}", podName, namespace)
	data, err := p.intMapQuery(query, "")
	if err != nil {
		klog.Errorf("QueryPodCPUAllocate error: %v", err)
		return -1
	}
	var sum int
	for _, v := range data {
		sum += v
	}
	return sum
}

func (p *PrometheusClient) QueryPodMemoryUsage(podName string) int {
	query := fmt.Sprintf("container_memory_usage_bytes{pod=%q}", podName)
	data, err := p.intMapQuery(query, "")
	if err != nil {
		klog.Errorf("QueryPodMemory error: %v", err)
		return 0
	}
	var sum int
	for _, v := range data {
		sum += v
	}
	return sum
}

func (p *PrometheusClient) QueryPodMemoryAllocate(podName, namespace string) int {
	query := fmt.Sprintf("kube_pod_container_resource_requests{pod=%q, namespace=%q, resource=\"memory\"}", podName, namespace)
	data, err := p.intMapQuery(query, "")
	if err != nil {
		klog.Errorf("QueryPodCPUAllocate error: %v", err)
		return -1
	}
	var sum int
	for _, v := range data {
		sum += v
	}
	return sum
}

func (p *PrometheusClient) QueryPodGPUAllocate(podName, namespace string) map[string]int {
	query := fmt.Sprintf("kube_pod_container_resource_requests{pod=%q, namespace=%q, resource!=\"cpu\", resource!=\"memory\"}", podName, namespace)
	data, err := p.intMapQuery(query, "resource")
	if err != nil {
		klog.Errorf("QueryPodCPUAllocate error: %v", err)
		return nil
	}
	return data
}

func (p *PrometheusClient) QueryNodeGPUUtil() []NodeGPUUtil {
	expression := "DCGM_FI_DEV_GPU_UTIL"
	data, err := p.getNodeGPUUtil(expression)
	if err != nil {
		klog.Errorf("QueryNodeGPUUtil error: %v", err)
		return nil
	}
	return data
}

func (p *PrometheusClient) QueryNodeGPUUtilInNS(namespace string) []NodeGPUUtil {
	expression := fmt.Sprintf("DCGM_FI_DEV_GPU_UTIL{namespace=%q}", namespace)
	data, err := p.getNodeGPUUtil(expression)
	if err != nil {
		klog.Errorf("QueryNodeGPUUtil error: %v", err)
		return nil
	}
	return data
}

// QueryNodeGPUPodMapping queries the GPU-Pod mapping for a specific node
// Returns a map where key is GPU ID and value is NodeGPUUtil containing pod info
func (p *PrometheusClient) QueryNodeGPUPodMapping(nodeName string) map[string]NodeGPUUtil {
	// Query DCGM metrics for the specific node using Hostname label
	expression := fmt.Sprintf("DCGM_FI_DEV_GPU_UTIL{Hostname=%q}", nodeName)
	data, err := p.getNodeGPUUtil(expression)
	if err != nil {
		klog.Infof("QueryNodeGPUPodMapping error for node %s: %v", nodeName, err)
		return nil
	}

	// Build GPU ID -> NodeGPUUtil mapping
	gpuPodMapping := make(map[string]NodeGPUUtil)
	for i := range data {
		gpuUtil := &data[i]
		if gpuUtil.Gpu != "" {
			gpuPodMapping[gpuUtil.Gpu] = *gpuUtil
		}
	}

	return gpuPodMapping
}

func (p *PrometheusClient) GetJobPodsList() map[string][]string {
	query := fmt.Sprintf(`kube_pod_info{namespace=%q,created_by_kind="Job"}`, config.GetConfig().Namespaces.Job)
	data, err := p.getJobPods(query)
	if err != nil {
		klog.Errorf("GetJobPodsList error: %v", err)
		return nil
	}
	return data
}

func (p *PrometheusClient) GetPodOwner(podName string) string {
	query := fmt.Sprintf("kube_pod_owner{pod=%q}", podName)
	data, err := p.intMapQuery(query, "owner_name")
	if err != nil {
		klog.Errorf("GetJobPodsList error: %v", err)
		return ""
	}
	if len(data) == 0 {
		return ""
	}
	for key := range data {
		return key
	}
	return ""
}

func (p *PrometheusClient) GetLeastUsedGPUJobList(podName, _time, util string) int {
	query := fmt.Sprintf("max_over_time(DCGM_FI_DEV_GPU_UTIL{pod=%q}[%vm]) <= %v and DCGM_FI_DEV_GPU_UTIL{pod=%q} offset %vm", podName, _time, util, podName, _time)
	data, err := p.checkGPUUsed(query)
	if err != nil {
		klog.Errorf("GetLeastUsedGPUJobList error: %v", err)
		return 0
	}
	return data
}

func (p *PrometheusClient) QueryLowGPUUsagePods(
	ctx context.Context, namespace string, minutes, limit int, at time.Time,
) (map[string]struct{}, error) {
	selector := fmt.Sprintf(`DCGM_FI_DEV_GPU_UTIL{namespace=%q,pod!=""}`, namespace)
	// Require the GPU series to exist both now and at the start of the window.
	expression := fmt.Sprintf(`(max_over_time(%s[%dm]) <= %d) and (%s offset %dm) and %s`,
		selector, minutes, limit, selector, minutes, selector)
	samples, err := p.queryVectorAt(ctx, expression, at)
	if err != nil {
		return nil, err
	}
	pods := make(map[string]struct{}, len(samples))
	for _, sample := range samples {
		if pod := string(sample.Metric["pod"]); pod != "" {
			pods[pod] = struct{}{}
		}
	}
	return pods, nil
}
