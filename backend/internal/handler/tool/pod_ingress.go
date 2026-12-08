// Copyright 2026 The Crater Project Team, RAIDS-Lab

package tool

import (
	"fmt"
	"log"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
)

// PortMapping 结构体定义
type PortMapping struct {
	Name          string // 端口名称
	ContainerPort int32  // 容器内部端口
	ServicePort   int32  // Service 暴露的端口
	Prefix        string // Ingress 路径前缀
	ServiceName   string // 该条规则对应的 Service 名称
	IngressName   string // 该条规则对应的 Ingress 名称
}

type (
	// PodIngress represents an ingress rule for a pod
	// 获取时的结构
	PodIngress struct {
		Name   string `json:"name" binding:"required"` // Rule name
		Port   int32  `json:"port" binding:"required"` // Port to expose
		Prefix string `json:"prefix"`                  // Unique prefix for access
	}

	// 创建和删除时的结构
	PodIngressMgr struct {
		Name string `json:"name" binding:"required"` // Rule name
		Port int32  `json:"port" binding:"required"` // Port to expose
	}

	// PodIngressResp represents the response for ingress operations
	PodIngressResp struct {
		Ingresses []PodIngress `json:"ingresses"` // List of ingress rules
	}

	PodNodeport struct {
		Name          string `json:"name" binding:"required"`          // Rule name
		ContainerPort int32  `json:"containerPort" binding:"required"` // ContainPort to expose
		Address       string `json:"address"`                          // address for access
		NodePort      int32  `json:"nodePort" binding:"required"`      // NodePort to expose
		ServiceName   string
	}

	PodNodeportMgr struct {
		Name          string `json:"name" binding:"required"`          // Rule name
		ContainerPort int32  `json:"containerPort" binding:"required"` // ContatinerPort to expose
	}

	PodNodeportResp struct {
		NodePorts []PodNodeport `json:"nodeports"` // List of nodeport rules
	}
)

const (
	IngressLabelKey      = "ingress.crater.raids.io"
	NodePortLabelKey     = "nodeport.crater.raids.io"
	AnnotationKeyOpenSSH = "crater.raids.io/open-ssh"
	SSHContainerPort     = 22
)

// GetPodIngresses retrieves the ingress rules for a pod
// GetPodIngresses godoc
//
//	@Summary		获取Pod的Ingress规则
//	@Description	通过Pod注解获取相关的Ingress规则
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string								true	"命名空间"
//	@Param			name		path		string								true	"Pod名称"
//	@Success		200			{object}	resputil.Response[PodIngressResp]	"Pod Ingress规则列表"
//	@Failure		400			{object}	resputil.Response[any]				"请求参数错误"
//	@Failure		404			{object}	resputil.Response[any]				"Pod未找到"
//	@Failure		500			{object}	resputil.Response[any]				"其他错误"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/ingresses [get]
//
//nolint:staticcheck,nolintlint // Preserve the legacy response. Only diff lint checks deprecated calls.
func (mgr *APIServerMgr) GetPodIngresses(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	// Fetch the pod
	var pod v1.Pod
	if err := mgr.client.Get(c, client.ObjectKey{Namespace: req.Namespace, Name: req.PodName}, &pod); err != nil {
		if apierrors.IsNotFound(err) {
			resputil.Success(c, PodIngressResp{Ingresses: []PodIngress{}})
			return
		} else {
			resputil.Error(c, err.Error(), resputil.NotSpecified)
			return
		}
	}

	// Extract relevant labels for filtering
	selector := mgr.serviceManager.GenerateLabels(pod.Labels)

	// Fetch services matching the filtered labels
	services := &v1.ServiceList{}
	listOptions := client.MatchingLabels(selector)
	if err := mgr.client.List(c, services, listOptions, client.InNamespace(req.Namespace)); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// Filter ClusterIP services
	clusterIPServices := make([]*v1.Service, 0, len(services.Items))
	for i := range services.Items {
		if services.Items[i].Spec.Type == v1.ServiceTypeClusterIP {
			clusterIPServices = append(clusterIPServices, &services.Items[i])
		}
	}

	// Fetch ingresses in the namespace
	ingresses := &networkingv1.IngressList{}
	if err := mgr.client.List(c, ingresses, client.InNamespace(req.Namespace)); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// Match ingresses with services
	ingressRules := mgr.matchIngressesWithServices(clusterIPServices, ingresses)

	resputil.Success(c, PodIngressResp{Ingresses: ingressRules})
}

// Extracted helper function to reduce cyclomatic complexity
func (mgr *APIServerMgr) matchIngressesWithServices(
	clusterIPServices []*v1.Service,
	ingresses *networkingv1.IngressList,
) []PodIngress {
	var ingressRules []PodIngress
	for i := range ingresses.Items {
		ingress := &ingresses.Items[i]
		for j := range clusterIPServices {
			svc := clusterIPServices[j]
			if isIngressServiceMatch(ingress, svc) {
				for _, rule := range ingress.Spec.Rules {
					host := rule.Host // Extract the host from the ingress rule
					for _, httpPath := range rule.HTTP.Paths {
						if httpPath.Backend.Service.Name != svc.Name {
							continue
						}
						var containerPort int32
						for _, svcPort := range svc.Spec.Ports {
							if svcPort.Port == httpPath.Backend.Service.Port.Number {
								if svcPort.TargetPort.Type == intstr.Int {
									containerPort = svcPort.TargetPort.IntVal
								}
								break
							}
						}
						// Retrieve port.Name from the ingress annotation
						portName, ok := ingress.Annotations[crclient.AnnotationKeyPortName] // Use the constant
						if !ok {
							continue
						}

						// Construct the full ingress path
						ingressPath := fmt.Sprintf("https://%s%s", host, httpPath.Path)
						ingressRules = append(ingressRules, PodIngress{
							Name:   portName,
							Port:   containerPort,
							Prefix: ingressPath,
						})
					}
				}
			}
		}
	}
	return ingressRules
}

// 检查 Ingress 是否与指定的 Service 匹配
func isIngressServiceMatch(ingress *networkingv1.Ingress, svc *v1.Service) bool {
	for _, rule := range ingress.Spec.Rules {
		for _, httpPath := range rule.HTTP.Paths {
			if httpPath.Backend.Service.Name == svc.Name {
				return true
			}
		}
	}
	return false
}

// CreatePodIngress creates a new ingress rule for a pod
// CreatePodIngress godoc
//
//	@Summary		创建新的Pod Ingress规则
//	@Description	为指定Pod创建新的Ingress规则，规则名称和端口号必须唯一
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string							true	"命名空间"
//	@Param			name		path		string							true	"Pod名称"
//	@Param			body		body		PodIngressMgr					true	"Ingress规则内容"
//	@Success		200			{object}	resputil.Response[PodIngress]	"成功创建的Ingress规则"
//	@Failure		400			{object}	resputil.Response[any]			"请求参数错误或规则冲突"
//	@Failure		404			{object}	resputil.Response[any]			"Pod未找到"
//	@Failure		500			{object}	resputil.Response[any]			"其他错误"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/ingresses [post]
//
//nolint:staticcheck,nolintlint // Preserve the legacy response. Only diff lint checks deprecated calls.
func (mgr *APIServerMgr) CreatePodIngress(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	var ingressMgr PodIngressMgr
	if err := c.ShouldBindJSON(&ingressMgr); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	// Fetch the pod
	var pod v1.Pod
	if err := mgr.client.Get(c, client.ObjectKey{Namespace: req.Namespace, Name: req.PodName}, &pod); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// Use CreateIngress to create ingress and service
	podSelector := pod.Labels
	port := &v1.ServicePort{
		Name:       ingressMgr.Name,
		Port:       ingressMgr.Port,
		TargetPort: intstr.FromInt(int(ingressMgr.Port)),
		Protocol:   v1.ProtocolTCP,
	}

	username := pod.Labels[crclient.LabelKeyTaskUser]

	ingressPath, err := mgr.serviceManager.CreateIngress(
		c,
		[]metav1.OwnerReference{
			*metav1.NewControllerRef(&pod, v1.SchemeGroupVersion.WithKind("Pod")),
		},
		podSelector,
		port,
		config.GetConfig().Host,
		username,
	)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to create ingress: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, map[string]string{"ingressPath": ingressPath})
}

// DeletePodIngress deletes an ingress rule for a pod
// DeletePodIngress godoc
//
//	@Summary		删除Pod的Ingress规则
//	@Description	根据规则名称删除指定的Ingress规则，同时删除关联的Service和Ingress
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string						true	"命名空间"
//	@Param			name		path		string						true	"Pod名称"
//	@Param			body		body		PodIngressMgr				true	"要删除的Ingress规则"
//	@Success		200			{object}	resputil.Response[string]	"Ingress规则删除成功"
//	@Failure		400			{object}	resputil.Response[any]		"请求参数错误或Ingress规则未找到"
//	@Failure		404			{object}	resputil.Response[any]		"Pod未找到"
//	@Failure		500			{object}	resputil.Response[any]		"其他错误"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/ingresses [delete]
//
//nolint:staticcheck,nolintlint // Preserve the legacy response. Only diff lint checks deprecated calls.
func (mgr *APIServerMgr) DeletePodIngress(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	var ingressMgr PodIngressMgr
	if err := c.ShouldBindJSON(&ingressMgr); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	// Fetch the pod
	var pod v1.Pod
	if err := mgr.client.Get(c, client.ObjectKey{Namespace: req.Namespace, Name: req.PodName}, &pod); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to fetch pod: %v", err), resputil.NotSpecified)
		return
	}

	// Retrieve the service to delete
	serviceToDelete, err := mgr.getServiceForPort(c, req.Namespace, pod.Labels, ingressMgr.Port)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// Retrieve the ingress associated with the service
	ingressToDelete, err := mgr.getIngressForService(c, req.Namespace, serviceToDelete.Name)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// Delete the Service
	if err := mgr.deleteService(c, req.Namespace, serviceToDelete.Name); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to delete service: %v", err), resputil.NotSpecified)
		return
	}

	// Delete the Ingress
	if err := mgr.deleteIngress(c, req.Namespace, ingressToDelete.Name); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to delete ingress: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, "Ingress rule and associated resources deleted successfully")
}

//nolint:forbidigo // Preserve the existing errors when moving this function.
func (mgr *APIServerMgr) getServiceForPort(c *gin.Context, namespace string, labels map[string]string, port int32) (*v1.Service, error) {
	selector := mgr.serviceManager.GenerateLabels(labels)

	// Fetch services matching the filtered labels
	services := &v1.ServiceList{}
	listOptions := client.MatchingLabels(selector)
	if err := mgr.client.List(c, services, listOptions, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}

	// Find the service matching the specified port
	for i := range services.Items {
		svc := &services.Items[i]
		if svc.Spec.Type == v1.ServiceTypeClusterIP {
			for _, svcPort := range svc.Spec.Ports {
				if svcPort.Port == port {
					return svc, nil
				}
			}
		}
	}

	return nil, fmt.Errorf("no matching service found for port: %d", port)
}

//nolint:forbidigo // Preserve the existing errors when moving this function.
func (mgr *APIServerMgr) getIngressForService(c *gin.Context, namespace, serviceName string) (*networkingv1.Ingress, error) {
	// Fetch ingresses in the namespace
	ingresses := &networkingv1.IngressList{}
	if err := mgr.client.List(c, ingresses, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("failed to list ingresses: %w", err)
	}

	// Find the ingress associated with the service
	for i := range ingresses.Items {
		ing := &ingresses.Items[i]
		for _, rule := range ing.Spec.Rules {
			for _, path := range rule.HTTP.Paths {
				if path.Backend.Service != nil && path.Backend.Service.Name == serviceName {
					return ing, nil
				}
			}
		}
	}

	return nil, fmt.Errorf("no matching ingress found for service: %s", serviceName)
}

//nolint:forbidigo // Preserve the existing errors when moving this function.
func (mgr *APIServerMgr) deleteResource(c *gin.Context, namespace, name, resourceType string, obj client.Object) error {
	if err := mgr.client.Get(c, client.ObjectKey{Namespace: namespace, Name: name}, obj); err != nil {
		if apierrors.IsNotFound(err) {
			log.Printf("%s %s in namespace %s not found, nothing to delete", resourceType, name, namespace)
			return nil
		}
		return fmt.Errorf("failed to fetch %s: %w", resourceType, err)
	}

	if err := mgr.client.Delete(c, obj); err != nil {
		return fmt.Errorf("failed to delete %s: %w", resourceType, err)
	}

	log.Printf("%s %s in namespace %s successfully deleted", resourceType, name, namespace)
	return nil
}

func (mgr *APIServerMgr) deleteService(c *gin.Context, namespace, serviceName string) error {
	return mgr.deleteResource(c, namespace, serviceName, "Service", &v1.Service{})
}

func (mgr *APIServerMgr) deleteIngress(c *gin.Context, namespace, ingressName string) error {
	return mgr.deleteResource(c, namespace, ingressName, "Ingress", &networkingv1.Ingress{})
}
