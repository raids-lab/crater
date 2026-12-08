// Copyright 2026 The Crater Project Team, RAIDS-Lab

package tool

import (
	"encoding/json"
	"fmt"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/constants"
)

type (
	EditPodResourceURIReq struct {
		Namespace string `uri:"namespace" binding:"required"`
		PodName   string `uri:"name"      binding:"required"`
		Container string `uri:"container"` // 可选
	}

	EditPodResourceRequest struct {
		Resources v1.ResourceList `json:"resources" binding:"required"`
	}
)

// UpdatePodResource godoc
//
//	@Summary		edit pod's resources(cpu, mem)
//	@Description	edit pod's resources(cpu, mem)
//	@Tags			Operations
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	resputil.Response[any]	"Success"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/containers/{container}/resources [put]
//
//nolint:staticcheck,nolintlint // Preserve the legacy response. Only diff lint checks deprecated calls.
func (mgr *APIServerMgr) UpdatePodResources(c *gin.Context) {
	// URI 绑定
	var uri EditPodResourceURIReq
	if err := c.ShouldBindUri(&uri); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	// Body 绑定
	var req EditPodResourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	var pod v1.Pod
	if err := mgr.client.Get(c, client.ObjectKey{
		Namespace: uri.Namespace,
		Name:      uri.PodName,
	}, &pod); err != nil {
		resputil.Error(c, fmt.Sprintf("fetch pod: %v", err), resputil.NotSpecified)
		return
	}

	if !isJobPod(&pod) {
		resputil.Error(c, fmt.Sprintf("%s is not job pod", pod.Name), resputil.NotSpecified)
		return
	}

	var containerName *string
	if uri.Container != "" {
		containerName = &uri.Container
	}

	// Capture old resources for logging
	oldResources := make(map[string]map[string]string)
	for i := range pod.Spec.Containers {
		container := &pod.Spec.Containers[i]
		if containerName != nil && container.Name != *containerName {
			continue
		}
		res := make(map[string]string)
		res["cpu"] = container.Resources.Limits.Cpu().String()
		res["memory"] = container.Resources.Limits.Memory().String()
		// Also requests if needed
		res["requests.cpu"] = container.Resources.Requests.Cpu().String()
		res["requests.memory"] = container.Resources.Requests.Memory().String()
		oldResources[container.Name] = res
	}

	if err := mgr.EditPodResource(c, &pod, containerName, req.Resources); err != nil {
		resputil.Error(c, fmt.Sprintf("Edit resources: %v", err), resputil.NotSpecified)
		handler.RecordOperationLog(c, constants.OpTypeUpdateVPA, pod.Name, constants.OpStatusFailed, err.Error(), map[string]any{
			"container": uri.Container,
			"target":    req.Resources,
		})
		return
	}

	// Prepare details for logging
	newResourceValues := make(map[string]string)
	for resourceName, quantity := range req.Resources {
		newResourceValues[string(resourceName)] = quantity.String()
	}

	cloneResourceMap := func(src map[string]string) map[string]string {
		copied := make(map[string]string, len(src))
		for k, v := range src {
			copied[k] = v
		}
		return copied
	}

	newResourcesByContainer := make(map[string]map[string]string)
	if containerName != nil {
		newResourcesByContainer[*containerName] = cloneResourceMap(newResourceValues)
	} else {
		for name := range oldResources {
			newResourcesByContainer[name] = cloneResourceMap(newResourceValues)
		}
	}

	logDetails := map[string]any{
		"container":    uri.Container, // Empty if all containers (though usually specific)
		"oldResources": oldResources,
		"newResources": newResourcesByContainer,
	}

	handler.RecordOperationLog(c, constants.OpTypeUpdateVPA, pod.Name, constants.OpStatusSuccess, "", logDetails)

	resputil.Success(c, "Successfully updated pod resource")
}

func isJobPod(pod *v1.Pod) bool {
	if len(pod.OwnerReferences) == 0 {
		return false
	}

	owner := pod.OwnerReferences[0]
	return owner.Kind == "Job" && owner.APIVersion == "batch.volcano.sh/v1alpha1"
}

// findContainerIndex finds the container index by name, returns 0 if containerName is nil
//
//nolint:forbidigo // Preserve the existing errors when moving this function.
func findContainerIndex(pod *v1.Pod, containerName *string) (int, error) {
	if containerName == nil {
		return 0, nil
	}
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == *containerName {
			return i, nil
		}
	}
	return 0, fmt.Errorf("container %q not found in pod %s/%s",
		*containerName, pod.Namespace, pod.Name)
}

// isPinningMode checks if the container is in pinning mode (requests == limits)
func isPinningMode(ctr *v1.Container) bool {
	cpuPinned := false
	memPinned := false

	if cpuReq, ok := ctr.Resources.Requests[v1.ResourceCPU]; ok {
		if cpuLim, ok := ctr.Resources.Limits[v1.ResourceCPU]; ok {
			cpuPinned = cpuReq.Equal(cpuLim)
		}
	}

	if memReq, ok := ctr.Resources.Requests[v1.ResourceMemory]; ok {
		if memLim, ok := ctr.Resources.Limits[v1.ResourceMemory]; ok {
			memPinned = memReq.Equal(memLim)
		}
	}

	return cpuPinned && memPinned
}

// updateCPUResources updates CPU requests and limits
func updateCPUResources(resources, newRequests, newLimits v1.ResourceList) {
	if cpuQty, ok := resources[v1.ResourceCPU]; ok {
		cpuMillis := cpuQty.MilliValue()
		newRequests[v1.ResourceCPU] = cpuQty
		newLimits[v1.ResourceCPU] = *resource.NewMilliQuantity(cpuMillis+1, resource.DecimalSI)
	}
}

// updateMemoryResources updates Memory requests and optionally limits
// If memory is decreased, only requests are updated to avoid k8s restart requirement
func updateMemoryResources(pod *v1.Pod, ctr *v1.Container, resources, newRequests, newLimits v1.ResourceList) {
	memQty, ok := resources[v1.ResourceMemory]
	if !ok {
		return
	}

	newMemBytes := memQty.Value()
	newRequests[v1.ResourceMemory] = memQty

	// 检查是否调小内存
	currentMemReq, hasCurrentMem := ctr.Resources.Requests[v1.ResourceMemory]
	if hasCurrentMem && newMemBytes < currentMemReq.Value() {
		// 调小内存：保持 limits 不变，只修改 requests
		klog.Infof("Decreasing memory for pod %s/%s: only adjusting requests, keeping limits unchanged",
			pod.Namespace, pod.Name)
	} else {
		// 调大内存或首次设置：requests 和 limits 都设置
		newLimits[v1.ResourceMemory] = *resource.NewQuantity(newMemBytes+1024*1024, resource.BinarySI)
	}
}

//nolint:forbidigo // Preserve the existing errors when moving this function.
func (mgr *APIServerMgr) EditPodResource(
	c *gin.Context,
	pod *v1.Pod,
	containerName *string,
	resources v1.ResourceList,
) error {
	ctx := c.Request.Context()

	// 确定要修改的 container 索引
	idx, err := findContainerIndex(pod, containerName)
	if err != nil {
		return err
	}

	ctr := &pod.Spec.Containers[idx]

	// 如果是绑核模式，拒绝调整
	if isPinningMode(ctr) {
		return fmt.Errorf("pod %s/%s is in CPU pinning mode (requests == limits), cannot adjust resources dynamically",
			pod.Namespace, pod.Name)
	}

	// 准备新的资源值
	newRequests := ctr.Resources.Requests.DeepCopy()
	newLimits := ctr.Resources.Limits.DeepCopy()

	// 更新资源
	updateCPUResources(resources, newRequests, newLimits)
	updateMemoryResources(pod, ctr, resources, newRequests, newLimits)

	// 使用 Patch 的 resize subresource 方式调整资源
	patchData := map[string]any{
		"spec": map[string]any{
			"containers": []map[string]any{
				{
					"name": ctr.Name,
					"resources": map[string]any{
						"requests": newRequests,
						"limits":   newLimits,
					},
				},
			},
		},
	}

	patchBytes, err := json.Marshal(patchData)
	if err != nil {
		return fmt.Errorf("marshal patch data: %w", err)
	}

	// 使用 resize subresource
	_, err = mgr.kubeClient.CoreV1().Pods(pod.Namespace).
		Patch(ctx, pod.Name, types.StrategicMergePatchType, patchBytes, metav1.PatchOptions{}, "resize")
	if err != nil {
		return fmt.Errorf("patch pod %s/%s with resize subresource: %w",
			pod.Namespace, pod.Name, err)
	}

	klog.Infof("Resized pod %s/%s container[%d]=%q resources: requests=%+v limits=%+v",
		pod.Namespace, pod.Name, idx, ctr.Name, newRequests, newLimits)

	return nil
}
