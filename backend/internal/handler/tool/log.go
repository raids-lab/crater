package tool

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
)

type podContainerLogQuery struct {
	TailLines  *int64 `form:"tailLines" binding:"omitempty,min=0"`
	Timestamps bool   `form:"timestamps"`
	Follow     bool   `form:"follow"`
	Previous   bool   `form:"previous"`
}

func (mgr *APIServerMgr) preparePodLog(c *gin.Context, stream bool) (*rest.Request, error) {
	var uri podContainerURI
	if err := c.ShouldBindUri(&uri); err != nil {
		return nil, bizerr.BadRequest.InvalidRequest.Wrap(err, "Provide a namespace, Pod and container")
	}
	var params podContainerLogQuery
	if err := c.ShouldBindQuery(&params); err != nil {
		return nil, bizerr.BadRequest.ParameterError.Wrap(err, "Provide valid log options and a nonnegative tailLines count")
	}
	pod, err := readAuthorizedPod(c, mgr.client, mgr.kubeClient, uri.Namespace, uri.PodName, false)
	if err != nil {
		return nil, err
	}
	if !podHasContainer(pod, uri.ContainerName) {
		return nil, bizerr.BadRequest.ParameterError.New("Select a container in this Pod")
	}
	options := v1.PodLogOptions{
		Container: uri.ContainerName, Follow: stream || params.Follow,
		Timestamps: params.Timestamps, TailLines: params.TailLines, Previous: params.Previous,
	}
	return mgr.kubeClient.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &options), nil
}

func podLogError(err error) error {
	if apierrors.IsBadRequest(err) {
		// The Pod, container name and log options were validated before the kubelet request.
		return bizerr.Conflict.ResourceStatusError.Wrap(err, "Logs are unavailable for the current container state. Refresh to retry")
	}
	return service.PodReadError(err)
}

// StreamPodContainerLog godoc
//
//	@Summary		Follow the logs of an authorized Pod container
//	@Tags			Pod
//	@Produce		application/octet-stream
//	@Security		Bearer
//	@Param			namespace	path		string	true	"Pod namespace"
//	@Param			name		path		string	true	"Pod name, or a legacy Job name with one Pod"
//	@Param			container	path		string	true	"Container name"
//	@Param			tailLines	query		int		false	"Number of trailing log lines"
//	@Param			timestamps	query		bool	false	"Include timestamps"
//	@Param			previous	query		bool	false	"Read the previous container instance"
//	@Success		200			{string}	string	"Base64 frames separated by newlines"
//	@Failure		400,403,404,409,429,500,503,504	{object}	resputil.Response[any]
//	@Router			/v1/namespaces/{namespace}/pods/{name}/containers/{container}/log/stream [get]
func (mgr *APIServerMgr) StreamPodContainerLog(c *gin.Context) {
	request, err := mgr.preparePodLog(c, true)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	ctx := c.Request.Context()
	stream, err := request.Stream(ctx)
	if err != nil {
		resputil.HandleError(c, podLogError(err))
		return
	}
	defer func() { _ = stream.Close() }()

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Cache-Control", "no-cache")
	if err := writeLogFrames(ctx, stream, c.Writer); err != nil && ctx.Err() == nil {
		if !c.Writer.Written() {
			c.Writer.Header().Del("Content-Type")
			resputil.HandleError(c, podLogError(err))
			return
		}
		klog.ErrorS(err, "Pod log stream ended before completion")
	}
}

func writeLogFrames(ctx context.Context, stream io.Reader, writer interface {
	io.StringWriter
	Flush()
}) error {
	reader := bufio.NewReader(stream)
	for ctx.Err() == nil {
		line, readErr := reader.ReadBytes('\n')
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(line) > 0 {
			if _, err := writer.WriteString(base64.StdEncoding.EncodeToString(line) + "\n"); err != nil {
				return err
			}
			writer.Flush()
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
	return ctx.Err()
}

// GetPodContainerLog godoc
//
//	@Summary		Get the logs of an authorized Pod container
//	@Tags			Pod
//	@Produce		json
//	@Security		Bearer
//	@Param			namespace	path		string	true	"Pod namespace"
//	@Param			name		path		string	true	"Pod name, or a legacy Job name with one Pod"
//	@Param			container	path		string	true	"Container name"
//	@Param			tailLines	query		int		false	"Number of trailing log lines"
//	@Param			timestamps	query		bool	false	"Include timestamps"
//	@Param			follow		query		bool	false	"Follow logs"
//	@Param			previous	query		bool	false	"Read the previous container instance"
//	@Success		200			{object}	resputil.Response[string]	"Base64-encoded log content"
//	@Failure		400,403,404,409,429,500,503,504	{object}	resputil.Response[any]
//	@Router			/v1/namespaces/{namespace}/pods/{name}/containers/{container}/log [get]
func (mgr *APIServerMgr) GetPodContainerLog(c *gin.Context) {
	request, err := mgr.preparePodLog(c, false)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	data, err := request.DoRaw(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, podLogError(err))
		return
	}
	resputil.Success(c, data)
}
