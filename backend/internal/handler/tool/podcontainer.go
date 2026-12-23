package tool

import (
	"encoding/json"
	"fmt"

	"github.com/raids-lab/crater/internal/service/podauth"
	"github.com/raids-lab/crater/internal/service/workload"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/constants"
	"github.com/raids-lab/crater/pkg/crclient"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	handler.Registers = append(handler.Registers, NewAPIServerMgr)
}

type APIServerMgr struct {
	reader         client.Reader
	name           string
	config         *rest.Config
	client         client.Client
	kubeClient     kubernetes.Interface
	serviceManager crclient.ServiceManagerInterface // Add serviceManager field
}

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

func NewAPIServerMgr(conf *handler.RegisterConfig) handler.Manager {
	return &APIServerMgr{
		reader:         conf.APIReader,
		name:           "namespaces",
		config:         conf.KubeConfig,
		client:         conf.Client,
		kubeClient:     conf.KubeClient,
		serviceManager: conf.ServiceManager,
	}
}

func (mgr *APIServerMgr) GetName() string { return mgr.name }

func (mgr *APIServerMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *APIServerMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET(podDescribePath, mgr.UserGetPodDescribe)
	g.DELETE(podDeletePath, mgr.UserDeletePod)
	g.GET(":namespace/pods/:name/events", mgr.GetPodEvents)

	g.GET(":namespace/pods/:name/containers", mgr.GetPodContainers)
	g.GET(":namespace/pods/:name/containers/:container/log", mgr.GetPodContainerLog)
	g.GET(":namespace/pods/:name/containers/:container/log/stream", mgr.StreamPodContainerLog)

	// New ingress routes
	g.GET(":namespace/pods/:name/ingresses", mgr.GetPodIngresses)
	g.POST(":namespace/pods/:name/ingresses", mgr.CreatePodIngress)
	g.DELETE(":namespace/pods/:name/ingresses", mgr.DeletePodIngress)

	// New nodeport routes
	g.GET(":namespace/pods/:name/nodeports", mgr.GetPodNodeports)
	g.POST(":namespace/pods/:name/nodeports", mgr.CreatePodNodeport)
	g.DELETE(":namespace/pods/:name/nodeports", mgr.DeletePodNodeport)
}

func invalidPodRequest(c *gin.Context, err error) {
	resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "Check the Pod name, namespace and request parameters"))
}

func podOperationError(c *gin.Context, err error, msg string) {
	resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, msg))
}

func (mgr *APIServerMgr) authorized(c *gin.Context, ns, name string, a podauth.Action, alias bool) *v1.Pod {
	p, err := podauth.Authorize(c.Request.Context(), mgr.reader, util.GetToken(c), ns, name, a, alias)
	if err != nil {
		resputil.HandleError(c, err)
		return nil
	}
	return p
}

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
func (mgr *APIServerMgr) GetPodIngresses(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	// Fetch the pod
	authorized := mgr.authorized(c, req.Namespace, req.PodName, podauth.Read, false)
	if authorized == nil {
		return
	}
	pod := *authorized

	// Extract relevant labels for filtering
	selector := mgr.serviceManager.GenerateLabels(pod.Labels)
	if id := pod.Labels[workload.Instance]; id != "" {
		selector = map[string]string{workload.Instance: id}
	}

	// Fetch services matching the filtered labels
	services := &v1.ServiceList{}
	listOptions := client.MatchingLabels(selector)
	if err := mgr.reader.List(c, services, listOptions, client.InNamespace(req.Namespace)); err != nil {
		podOperationError(c, err, "Could not list services")
		return
	}

	// Filter ClusterIP services
	clusterIPServices := make([]*v1.Service, 0, len(services.Items))
	for i := range services.Items {
		if services.Items[i].Spec.Type == v1.ServiceTypeClusterIP &&
			podauth.VisibleForward(c.Request.Context(), mgr.reader, &pod, &services.Items[i]) {
			clusterIPServices = append(clusterIPServices, &services.Items[i])
		}
	}

	// Fetch ingresses in the namespace
	ingresses := &networkingv1.IngressList{}
	if err := mgr.reader.List(c, ingresses, client.InNamespace(req.Namespace)); err != nil {
		podOperationError(c, err, "Could not list ingress rules")
		return
	}

	// Match ingresses with services
	visible := &networkingv1.IngressList{}
	for i := range ingresses.Items {
		ing := &ingresses.Items[i]
		if podauth.VisibleForward(c.Request.Context(), mgr.reader, &pod, ing) {
			visible.Items = append(visible.Items, *ing)
		}
	}
	ingressRules := mgr.matchIngressesWithServices(clusterIPServices, visible)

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
					if rule.HTTP == nil {
						continue
					}
					for _, httpPath := range rule.HTTP.Paths {
						if httpPath.Backend.Service == nil || httpPath.Backend.Service.Name != svc.Name {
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
		if rule.HTTP == nil {
			continue
		}
		for _, httpPath := range rule.HTTP.Paths {
			if httpPath.Backend.Service != nil && httpPath.Backend.Service.Name == svc.Name {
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
func (mgr *APIServerMgr) CreatePodIngress(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	var ingressMgr PodIngressMgr
	if err := c.ShouldBindJSON(&ingressMgr); err != nil {
		invalidPodRequest(c, err)
		return
	}

	// Fetch the pod
	authorized := mgr.authorized(c, req.Namespace, req.PodName, podauth.Forward, false)
	if authorized == nil {
		return
	}
	pod := *authorized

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
		podOperationError(c, err, "Could not create the ingress rule")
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
func (mgr *APIServerMgr) DeletePodIngress(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	var ingressMgr PodIngressMgr
	if err := c.ShouldBindJSON(&ingressMgr); err != nil {
		invalidPodRequest(c, err)
		return
	}

	// Fetch the pod
	authorized := mgr.authorized(c, req.Namespace, req.PodName, podauth.Forward, false)
	if authorized == nil {
		return
	}
	pod := *authorized

	// Retrieve the service to delete
	serviceToDelete, err := mgr.getServiceForPort(c, req.Namespace, pod.Labels, ingressMgr.Port)
	if err != nil {
		podOperationError(c, err, "Could not find the service for this port")
		return
	}

	// Retrieve the ingress associated with the service
	ingressToDelete, err := mgr.getIngressForService(c, req.Namespace, serviceToDelete.Name)
	if err != nil {
		podOperationError(c, err, "Could not find the ingress rule")
		return
	}

	// Delete the Service
	if err := podauth.DeleteForwards(c.Request.Context(), mgr.reader, mgr.client, &pod, serviceToDelete, ingressToDelete); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "Ingress rule and associated resources deleted successfully")
}

func (mgr *APIServerMgr) getServiceForPort(c *gin.Context, namespace string, labels map[string]string, port int32) (*v1.Service, error) {
	selector := mgr.serviceManager.GenerateLabels(labels)

	// Fetch services matching the filtered labels
	services := &v1.ServiceList{}
	listOptions := client.MatchingLabels(selector)
	if err := mgr.reader.List(c, services, listOptions, client.InNamespace(namespace)); err != nil {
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

func (mgr *APIServerMgr) getIngressForService(c *gin.Context, namespace, serviceName string) (*networkingv1.Ingress, error) {
	// Fetch ingresses in the namespace
	ingresses := &networkingv1.IngressList{}
	if err := mgr.reader.List(c, ingresses, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("failed to list ingresses: %w", err)
	}

	// Find the ingress associated with the service
	for i := range ingresses.Items {
		ing := &ingresses.Items[i]
		for _, rule := range ing.Spec.Rules {
			if rule.HTTP == nil {
				continue
			}
			for _, path := range rule.HTTP.Paths {
				if path.Backend.Service != nil && path.Backend.Service.Name == serviceName {
					return ing, nil
				}
			}
		}
	}

	return nil, fmt.Errorf("no matching ingress found for service: %s", serviceName)
}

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
func (mgr *APIServerMgr) GetPodNodeports(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	authorized := mgr.authorized(c, req.Namespace, req.PodName, podauth.Read, false)
	if authorized == nil {
		return
	}
	pod := *authorized

	// Determine selector based on job type
	selector := mgr.serviceManager.GenerateLabels(pod.Labels)
	if id := pod.Labels[workload.Instance]; id != "" {
		selector = map[string]string{workload.Instance: id}
	} // Use serviceManager from APIServerMgr

	// Fetch services matching the filtered labels
	services := &v1.ServiceList{}
	listOptions := client.MatchingLabels(selector)
	if err := mgr.reader.List(c, services, listOptions, client.InNamespace(req.Namespace)); err != nil {
		podOperationError(c, err, "Could not list services")
		return
	}

	var nodeportRules []PodNodeport
	for i := range services.Items {
		svc := &services.Items[i]
		if svc.Spec.Type == v1.ServiceTypeNodePort && podauth.VisibleForward(c.Request.Context(), mgr.reader, &pod, svc) {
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
func (mgr *APIServerMgr) CreatePodNodeport(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	var nodeportMgr PodNodeportMgr
	if err := c.ShouldBindJSON(&nodeportMgr); err != nil {
		invalidPodRequest(c, err)
		return
	}

	// Fetch the pod
	authorized := mgr.authorized(c, req.Namespace, req.PodName, podauth.Forward, false)
	if authorized == nil {
		return
	}
	pod := *authorized

	// Use CreateNodePort to create a NodePort service
	podSelector := pod.Labels
	port := &v1.ServicePort{
		Name:       nodeportMgr.Name,
		Port:       nodeportMgr.ContainerPort,
		TargetPort: intstr.FromInt(int(nodeportMgr.ContainerPort)),
		Protocol:   v1.ProtocolTCP,
	}

	owner, err := crclient.NodePortOwner(c, mgr.reader, &pod,
		metav1.NewControllerRef(&pod, v1.SchemeGroupVersion.WithKind("Pod")))
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "could not look up the pod group"))
		return
	}

	host, nodePort, err := mgr.serviceManager.CreateNodePort(
		c,
		[]metav1.OwnerReference{owner},
		podSelector,
		port,
		pod.Labels[crclient.LabelKeyTaskUser],
	)
	if err != nil {
		podOperationError(c, err, "Could not create the NodePort service")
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
func (mgr *APIServerMgr) DeletePodNodeport(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	var nodeportMgr PodNodeportMgr
	if err := c.ShouldBindJSON(&nodeportMgr); err != nil {
		invalidPodRequest(c, err)
		return
	}

	// Fetch the pod
	authorized := mgr.authorized(c, req.Namespace, req.PodName, podauth.Forward, false)
	if authorized == nil {
		return
	}
	pod := *authorized

	// Determine selector based on job type
	selector := mgr.serviceManager.GenerateLabels(pod.Labels)
	if id := pod.Labels[workload.Instance]; id != "" {
		selector = map[string]string{workload.Instance: id}
	}

	// Fetch services matching the filtered labels
	services := &v1.ServiceList{}
	listOptions := client.MatchingLabels(selector)
	if err := mgr.reader.List(c, services, listOptions, client.InNamespace(req.Namespace)); err != nil {
		podOperationError(c, err, "Could not list services")
		return
	}

	// Find the service matching the specified container port
	var serviceToDelete *v1.Service
	for i := range services.Items {
		svc := &services.Items[i]
		if svc.Spec.Type == v1.ServiceTypeNodePort && podauth.VisibleForward(c.Request.Context(), mgr.reader, &pod, svc) {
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
		resputil.HandleError(c, bizerr.NotFound.K8sResourceNotFound.New("No matching service for this container port"))
		return
	}

	// Delete the Service
	if err := podauth.DeleteForwards(c.Request.Context(), mgr.reader, mgr.client, &pod, serviceToDelete); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "NodePort rule and associated service deleted successfully")
}

func (mgr *APIServerMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET(podDescribePath, mgr.AdminGetPodDescribe)
	g.DELETE(podDeletePath, mgr.AdminDeletePod)
	g.PUT(":namespace/pods/:name/resources", mgr.UpdatePodResources)
	g.PUT(":namespace/pods/:name/containers/:container/resources", mgr.UpdatePodResources)
}

type (
	PodContainerReq struct {
		Namespace string `uri:"namespace" binding:"required"`
		PodName   string `uri:"name" binding:"required"`
	}

	ContainerStatus struct {
		Name            string            `json:"name"`
		Image           string            `json:"image"`
		State           v1.ContainerState `json:"state"`
		Resources       v1.ResourceList   `json:"resources,omitempty"`
		RestartCount    int32             `json:"restartCount"`
		IsInitContainer bool              `json:"isInitContainer"`
		Node            string            `json:"node"`
	}

	PodContainersResp struct {
		Containers []ContainerStatus `json:"containers"`
	}
)

// GetPodContainers godoc
//
//	@Summary		获取Pod的容器列表
//	@Description	获取Pod的容器列表
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string					true	"命名空间"
//	@Param			name		path		string					true	"Pod名称"
//	@Success		200			{object}	resputil.Response[any]	"Pod容器列表"
//	@Failure		400			{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500			{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/containers [get]
func (mgr *APIServerMgr) GetPodContainers(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	authorized := mgr.authorized(c, req.Namespace, req.PodName, podauth.Read, true)
	if authorized == nil {
		return
	}
	pod := *authorized

	var resourceRequestMap = make(map[string]v1.ResourceList)
	for i := range pod.Spec.InitContainers {
		container := &pod.Spec.InitContainers[i]
		resourceRequestMap[container.Name] = container.Resources.Requests
	}
	for i := range pod.Spec.Containers {
		container := &pod.Spec.Containers[i]
		resourceRequestMap[container.Name] = container.Resources.Requests
	}

	containers := make([]ContainerStatus, len(pod.Spec.Containers)+len(pod.Spec.InitContainers))
	for i := range pod.Status.InitContainerStatuses {
		cs := &pod.Status.InitContainerStatuses[i]
		containers[i] = ContainerStatus{
			Name:            cs.Name,
			Image:           cs.Image,
			State:           cs.State,
			Resources:       resourceRequestMap[cs.Name],
			RestartCount:    cs.RestartCount,
			IsInitContainer: true,
			Node:            pod.Spec.NodeName,
		}
	}
	for i := range pod.Status.ContainerStatuses {
		cs := &pod.Status.ContainerStatuses[i]
		containers[len(pod.Spec.InitContainers)+i] = ContainerStatus{
			Name:            cs.Name,
			Image:           cs.Image,
			State:           cs.State,
			Resources:       resourceRequestMap[cs.Name],
			RestartCount:    cs.RestartCount,
			IsInitContainer: false,
			Node:            pod.Spec.NodeName,
		}
	}
	resputil.Success(c, PodContainersResp{Containers: containers})
}

type (
	PodContainerLogURIReq struct {
		// from uri
		Namespace     string `uri:"namespace" binding:"required"`
		PodName       string `uri:"name" binding:"required"`
		ContainerName string `uri:"container" binding:"required"`
	}

	PodContainerLogQueryReq struct {
		// from query
		TailLines  *int64 `form:"tailLines"`
		Timestamps bool   `form:"timestamps"`
		Follow     bool   `form:"follow"`
		Previous   bool   `form:"previous"`
	}
)

// GetPodEvents godoc
//
//	@Summary		获取Pod的事件
//	@Description	获取Pod的事件
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string					true	"命名空间"
//	@Param			name		path		string					true	"任务名称"
//	@Success		200			{object}	resputil.Response[any]	"Pod事件列表"
//	@Failure		400			{object}	resputil.Response[any]	"请求参数错误"
//	@Failure		404			{object}	resputil.Response[any]	"任务未找到"
//	@Failure		500			{object}	resputil.Response[any]	"其他错误"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/events [get]
func (mgr *APIServerMgr) GetPodEvents(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	// get events
	pod := mgr.authorized(c, req.Namespace, req.PodName, podauth.Read, true)
	if pod == nil {
		return
	}
	events, err := mgr.kubeClient.CoreV1().Events(req.Namespace).List(c, metav1.ListOptions{
		FieldSelector: fmt.Sprintf("involvedObject.uid=%s", pod.UID),
		TypeMeta:      metav1.TypeMeta{Kind: "Pod"},
	})
	if err != nil {
		podOperationError(c, err, "Could not load Pod events")
		return
	}

	items := events.Items[:0]
	for i := range events.Items {
		if events.Items[i].InvolvedObject.UID == pod.UID {
			items = append(items, events.Items[i])
		}
	}
	resputil.Success(c, items)
}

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
func (mgr *APIServerMgr) UpdatePodResources(c *gin.Context) {
	// URI 绑定
	var uri EditPodResourceURIReq
	if err := c.ShouldBindUri(&uri); err != nil {
		invalidPodRequest(c, err)
		return
	}

	// Body 绑定
	var req EditPodResourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	authorized := mgr.authorized(c, uri.Namespace, uri.PodName, podauth.Resize, false)
	if authorized == nil {
		return
	}
	pod := *authorized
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
		podOperationError(c, err, "Could not update Pod resources")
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

// findContainerIndex finds the container index by name, returns 0 if containerName is nil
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
		"metadata": map[string]any{"uid": pod.UID, "resourceVersion": pod.ResourceVersion},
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
