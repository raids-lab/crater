package tool

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/podlogs"
)

// 实现流式日志函数
func (mgr *APIServerMgr) StreamPodContainerLog(c *gin.Context) {
	var req PodContainerLogURIReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	var param PodContainerLogQueryReq
	if err := c.ShouldBindQuery(&param); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	token := util.GetToken(c)
	if token.RolePlatform != model.RoleAdmin && !strings.Contains(req.PodName, token.Username) {
		resputil.Error(c, "user not allowed to visit pod log", resputil.UserNotAllowed)
		return
	}

	pod, ok := mgr.resolveJobLogPod(c, req)
	if !ok {
		return
	}

	logReq := mgr.kubeClient.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &v1.PodLogOptions{
		Container:  req.ContainerName,
		Follow:     true, // 强制为true
		Timestamps: param.Timestamps,
		TailLines:  param.TailLines,
	})

	// 使用流式方式获取日志
	ctx := c.Request.Context()
	stream, err := logReq.Stream(ctx)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to get log stream: %v", err), resputil.NotSpecified)
		return
	}
	defer stream.Close()

	if err := podlogs.Stream(ctx, c.Writer, stream); err != nil && ctx.Err() == nil {
		_ = c.Error(err)
	}
}

func (mgr *APIServerMgr) resolveJobLogPod(c *gin.Context, req PodContainerLogURIReq) (*v1.Pod, bool) {
	pods, err := mgr.kubeClient.CoreV1().Pods(req.Namespace).List(c, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("job-name=%s", req.PodName),
	})
	if err == nil && len(pods.Items) > 0 {
		pod := &pods.Items[0]
		return pod, allowJobTool(c, pod)
	}
	return getJobToolPod(c, mgr.kubeClient, req.Namespace, req.PodName)
}

// GetPodContainerLog godoc
//
//	@Summary		获取Pod容器日志
//	@Description	获取Pod容器日志
//	@Tags			Pod
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string					true	"命名空间"
//	@Param			name		path		string					true	"Pod名称"
//	@Param			container	path		string					true	"容器名称"
//	@Param			page		query		int						true	"页码"
//	@Param			size		query		int						true	"每页数量"
//	@Success		200			{object}	resputil.Response[any]	"Pod容器日志"
//	@Failure		400			{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500			{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/namespaces/{namespace}/pods/{name}/containers/{container}/log [get]
func (mgr *APIServerMgr) GetPodContainerLog(c *gin.Context) {
	// Implementation for fetching and returning the pod container log
	var req PodContainerLogURIReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	var param PodContainerLogQueryReq
	if err := c.ShouldBindQuery(&param); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	pod, ok := mgr.resolveJobLogPod(c, req)
	if !ok {
		return
	}

	// 获取指定 Pod 的日志请求
	logReq := mgr.kubeClient.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &v1.PodLogOptions{
		Container:  req.ContainerName,
		Follow:     param.Follow,
		TailLines:  param.TailLines,
		Timestamps: param.Timestamps,
		Previous:   param.Previous,
	})

	// 获取日志内容
	logData, err := logReq.DoRaw(c)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to get log: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, logData)
}
