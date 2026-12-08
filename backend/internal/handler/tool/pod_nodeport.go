// Copyright 2026 The Crater Project Team, RAIDS-Lab

package tool

import (
	"fmt"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/crclient"
)

// GetPodNodeports retrieves the NodePort rules for a pod
// GetPodNodeports godoc
//
//	@Summary		获取Pod的NodePort规则
//	@Description	通过Pod的labels选择相关的Service并获取NodePort规则
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string								true	"命名空间"
//	@Param			name		path		string								true	"Pod名称"
//	@Success		200			{object}	resputil.Response[PodNodeportResp]	"Pod NodePort规则列表"
//	@Failure		400			{object}	resputil.Response[any]				"请求参数错误"
//	@Failure		404			{object}	resputil.Response[any]				"Pod未找到"
//	@Failure		500			{object}	resputil.Response[any]				"其他错误"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/nodeports [get]
//
//nolint:staticcheck,nolintlint // Preserve the legacy response. Only diff lint checks deprecated calls.
func (mgr *APIServerMgr) GetPodNodeports(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	var pod v1.Pod
	if err := mgr.client.Get(c, client.ObjectKey{Namespace: req.Namespace, Name: req.PodName}, &pod); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// Determine selector based on job type
	selector := mgr.serviceManager.GenerateLabels(pod.Labels) // Use serviceManager from APIServerMgr

	// Fetch services matching the filtered labels
	services := &v1.ServiceList{}
	listOptions := client.MatchingLabels(selector)
	if err := mgr.client.List(c, services, listOptions, client.InNamespace(req.Namespace)); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	var nodeportRules []PodNodeport
	for i := range services.Items {
		svc := &services.Items[i]
		if svc.Spec.Type == v1.ServiceTypeNodePort {
			for _, port := range svc.Spec.Ports {
				if port.NodePort != 0 {
					// Retrieve port.Name from the service annotation
					portName, ok := svc.Annotations[crclient.AnnotationKeyPortName]
					if !ok {
						portName = svc.Name // Fallback to service name if annotation is missing
					}

					nodeportRules = append(nodeportRules, PodNodeport{
						Name:          portName,
						NodePort:      port.NodePort,
						Address:       pod.Status.HostIP,
						ContainerPort: port.TargetPort.IntVal,
					})
				}
			}
		}
	}

	resputil.Success(c, PodNodeportResp{NodePorts: nodeportRules})
}

// CreatePodNodeport creates a new NodePort rule for a pod
// CreatePodNodeport godoc
//
//	@Summary		创建新的Pod NodePort规则
//	@Description	为指定Pod创建新的NodePort规则，规则名称和端口号必须唯一
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string							true	"命名空间"
//	@Param			name		path		string							true	"Pod名称"
//	@Param			body		body		PodNodeportMgr					true	"NodePort规则内容"
//	@Success		200			{object}	resputil.Response[PodNodeport]	"成功创建的NodePort规则"
//	@Failure		400			{object}	resputil.Response[any]			"请求参数错误或规则冲突"
//	@Failure		404			{object}	resputil.Response[any]			"Pod未找到"
//	@Failure		500			{object}	resputil.Response[any]			"其他错误"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/nodeports [post]
//
//nolint:staticcheck,nolintlint // Preserve the legacy response. Only diff lint checks deprecated calls.
func (mgr *APIServerMgr) CreatePodNodeport(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	var nodeportMgr PodNodeportMgr
	if err := c.ShouldBindJSON(&nodeportMgr); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	// Fetch the pod
	var pod v1.Pod
	if err := mgr.client.Get(c, client.ObjectKey{Namespace: req.Namespace, Name: req.PodName}, &pod); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// Use CreateNodePort to create a NodePort service
	podSelector := pod.Labels
	port := &v1.ServicePort{
		Name:       nodeportMgr.Name,
		Port:       nodeportMgr.ContainerPort,
		TargetPort: intstr.FromInt(int(nodeportMgr.ContainerPort)),
		Protocol:   v1.ProtocolTCP,
	}

	host, nodePort, err := mgr.serviceManager.CreateNodePort(
		c,
		[]metav1.OwnerReference{
			*metav1.NewControllerRef(&pod, v1.SchemeGroupVersion.WithKind("Pod")),
		},
		podSelector,
		port,
		pod.Labels[crclient.LabelKeyTaskUser],
	)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to create nodeport service: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, map[string]any{
		"host":     host,
		"nodePort": nodePort,
	})
}

// DeletePodNodeport deletes a NodePort rule for a pod
// DeletePodNodeport godoc
//
//	@Summary		删除Pod的NodePort规则
//	@Description	根据规则名称删除指定的NodePort规则，同时删除关联的Service
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string						true	"命名空间"
//	@Param			name		path		string						true	"Pod名称"
//	@Param			body		body		PodNodeportMgr				true	"要删除的NodePort规则"
//	@Success		200			{object}	resputil.Response[string]	"NodePort规则删除成功"
//	@Failure		400			{object}	resputil.Response[any]		"请求参数错误或NodePort规则未找到"
//	@Failure		404			{object}	resputil.Response[any]		"Pod未找到"
//	@Failure		500			{object}	resputil.Response[any]		"其他错误"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/nodeports [delete]
//
//nolint:staticcheck,nolintlint // Preserve the legacy response. Only diff lint checks deprecated calls.
func (mgr *APIServerMgr) DeletePodNodeport(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	var nodeportMgr PodNodeportMgr
	if err := c.ShouldBindJSON(&nodeportMgr); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	// Fetch the pod
	var pod v1.Pod
	if err := mgr.client.Get(c, client.ObjectKey{Namespace: req.Namespace, Name: req.PodName}, &pod); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to fetch pod: %v", err), resputil.NotSpecified)
		return
	}

	// Determine selector based on job type
	selector := mgr.serviceManager.GenerateLabels(pod.Labels)

	// Fetch services matching the filtered labels
	services := &v1.ServiceList{}
	listOptions := client.MatchingLabels(selector)
	if err := mgr.client.List(c, services, listOptions, client.InNamespace(req.Namespace)); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to list services: %v", err), resputil.NotSpecified)
		return
	}

	// Find the service matching the specified container port
	var serviceToDelete *v1.Service
	for i := range services.Items {
		svc := &services.Items[i]
		if svc.Spec.Type == v1.ServiceTypeNodePort {
			for _, port := range svc.Spec.Ports {
				if port.TargetPort.IntVal == nodeportMgr.ContainerPort {
					serviceToDelete = svc
					break
				}
			}
		}
		if serviceToDelete != nil {
			break
		}
	}

	if serviceToDelete == nil {
		resputil.Error(c, fmt.Sprintf("No matching service found for container port: %d", nodeportMgr.ContainerPort), resputil.NotSpecified)
		return
	}

	// Delete the Service
	if err := mgr.deleteService(c, req.Namespace, serviceToDelete.Name); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to delete service: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, "NodePort rule and associated service deleted successfully")
}
