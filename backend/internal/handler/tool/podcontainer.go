package tool

import (
	"fmt"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/crclient"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	handler.Registers = append(handler.Registers, NewAPIServerMgr)
}

type APIServerMgr struct {
	name           string
	config         *rest.Config
	client         client.Client
	kubeClient     kubernetes.Interface
	serviceManager crclient.ServiceManagerInterface // Add serviceManager field
}

func NewAPIServerMgr(conf *handler.RegisterConfig) handler.Manager {
	return &APIServerMgr{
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

func (mgr *APIServerMgr) RegisterAdmin(g *gin.RouterGroup) {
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

	podContainerURI struct {
		PodContainerReq
		ContainerName string `uri:"container" binding:"required"`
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
		resputil.BadRequestError(c, err.Error())
		return
	}

	// get events
	events, err := mgr.kubeClient.CoreV1().Events(req.Namespace).List(c, metav1.ListOptions{
		FieldSelector: fmt.Sprintf("involvedObject.name=%s", req.PodName),
		TypeMeta:      metav1.TypeMeta{Kind: "Pod"},
	})
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	resputil.Success(c, events.Items)
}

// GetPodContainers godoc
//
//	@Summary		List observed containers in an authorized Pod
//	@Tags			Pod
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string	true	"Pod namespace"
//	@Param			name		path		string	true	"Pod name, or a legacy Job name with one Pod"
//	@Success		200			{object}	resputil.Response[PodContainersResp]
//	@Failure		400,403,404,429,500,503,504	{object}	resputil.Response[any]
//	@Router			/v1/namespaces/{namespace}/pods/{name}/containers [get]
func (mgr *APIServerMgr) GetPodContainers(c *gin.Context) {
	var req PodContainerReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "Provide a namespace and Pod"))
		return
	}
	pod, err := readAuthorizedPod(c, mgr.client, mgr.kubeClient, req.Namespace, req.PodName, false)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, PodContainersResp{Containers: podContainerStatuses(pod)})
}

func podContainerStatuses(pod *v1.Pod) []ContainerStatus {
	containers := make([]ContainerStatus, 0, len(pod.Status.InitContainerStatuses)+len(pod.Status.ContainerStatuses))
	for _, group := range []struct {
		spec     []v1.Container
		statuses []v1.ContainerStatus
		init     bool
	}{
		{spec: pod.Spec.InitContainers, statuses: pod.Status.InitContainerStatuses, init: true},
		{spec: pod.Spec.Containers, statuses: pod.Status.ContainerStatuses},
	} {
		requests := make(map[string]v1.ResourceList, len(group.spec))
		for i := range group.spec {
			spec := &group.spec[i]
			requests[spec.Name] = spec.Resources.Requests
		}
		for i := range group.statuses {
			status := &group.statuses[i]
			if status.Name == "" {
				continue
			}
			containers = append(containers, ContainerStatus{
				Name: status.Name, Image: status.Image, State: status.State,
				Resources: requests[status.Name], RestartCount: status.RestartCount,
				IsInitContainer: group.init, Node: pod.Spec.NodeName,
			})
		}
	}
	return containers
}
