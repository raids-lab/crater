package tool

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service/podauth"
)

const (
	maxStreamLinesPerFlush = 64
	// Bound unterminated lines and stay below the CLI's 16 MiB Base64 scanner limit.
	maxLogFrameBytes = 6 * 1024 * 1024
)

// StreamPodContainerLog follows a container after resolving and authorizing its Pod.
func (mgr *APIServerMgr) StreamPodContainerLog(c *gin.Context) {
	var req PodContainerLogURIReq
	if err := c.ShouldBindUri(&req); err != nil {
		invalidPodRequest(c, err)
		return
	}

	var param PodContainerLogQueryReq
	if err := c.ShouldBindQuery(&param); err != nil {
		invalidPodRequest(c, err)
		return
	}

	pod := mgr.authorized(c, req.Namespace, req.PodName, podauth.Read, true)
	if pod == nil {
		return
	}
	logReq := mgr.kubeClient.CoreV1().Pods(req.Namespace).GetLogs(pod.Name, &v1.PodLogOptions{
		Container:  req.ContainerName,
		Follow:     true,
		Timestamps: param.Timestamps,
		TailLines:  param.TailLines,
	})

	// The HTTP transport cancels both the handshake and pending reads on disconnect.
	ctx := c.Request.Context()
	stream, err := logReq.Stream(ctx)
	if err != nil {
		if ctx.Err() == nil {
			podOperationError(c, err, "Could not read container logs")
		}
		return
	}
	defer stream.Close()

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.Flush()
	writeLogFrames(c.Writer, stream)
}

func writeLogFrames(w gin.ResponseWriter, stream io.Reader) {
	reader := bufio.NewReader(stream)
	var partial []byte
	pendingLines := 0
	for {
		line, err := reader.ReadSlice('\n')
		full := errors.Is(err, bufio.ErrBufferFull)
		if len(partial) > 0 || full {
			partial = append(partial, line...)
			if full && len(partial)+reader.Size() <= maxLogFrameBytes {
				continue
			}
			line, partial = partial, nil
			if full {
				line, partial = splitLogFrame(line)
				err = nil
			}
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return
		}
		if len(line) > 0 {
			encoded := base64.StdEncoding.EncodeToString(line)
			if _, writeErr := w.WriteString(encoded + "\n"); writeErr != nil {
				return
			}
			pendingLines++
			// Do not wait for a partial next line before delivering a complete one.
			buffered, _ := reader.Peek(reader.Buffered())
			if pendingLines >= maxStreamLinesPerFlush || bytes.IndexByte(buffered, '\n') < 0 {
				w.Flush()
				pendingLines = 0
			}
		}
		if err != nil {
			return
		}
	}
}

// Carry a potentially incomplete UTF-8 rune into the next frame without
// retaining the entire previous buffer.
func splitLogFrame(line []byte) (frame, remainder []byte) {
	end := len(line) - 1
	for end > len(line)-utf8.UTFMax && !utf8.RuneStart(line[end]) {
		end--
	}
	return line[:end], bytes.Clone(line[end:])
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
		invalidPodRequest(c, err)
		return
	}
	var param PodContainerLogQueryReq
	if err := c.ShouldBindQuery(&param); err != nil {
		invalidPodRequest(c, err)
		return
	}

	pod := mgr.authorized(c, req.Namespace, req.PodName, podauth.Read, true)
	if pod == nil {
		return
	}
	actualPodName := pod.Name

	// 获取指定 Pod 的日志请求
	logReq := mgr.kubeClient.CoreV1().Pods(req.Namespace).GetLogs(actualPodName, &v1.PodLogOptions{
		Container:  req.ContainerName,
		Follow:     param.Follow,
		TailLines:  param.TailLines,
		Timestamps: param.Timestamps,
		Previous:   param.Previous,
	})

	// 获取日志内容
	logData, err := logReq.DoRaw(c)
	if err != nil {
		podOperationError(c, err, "Could not read container logs")
		return
	}

	resputil.Success(c, logData)
}
