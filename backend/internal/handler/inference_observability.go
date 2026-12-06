package handler

import (
	"io"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/podlogs"
)

type servingPodQuery struct {
	UID string `form:"uid" binding:"required"`
}

type servingLogQuery struct {
	servingPodQuery
	TailLines  *int64 `form:"tailLines" binding:"omitempty,min=1"`
	Timestamps bool   `form:"timestamps"`
	Previous   bool   `form:"previous"`
}

func (mgr *KthenaMgr) kthenaEvents(c *gin.Context, admin bool) {
	obj, ok := mgr.loadKthenaService(c, admin)
	if !ok {
		return
	}
	events, err := mgr.deployments.Events(c.Request.Context(), obj)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, events)
}

func (mgr *KthenaMgr) kthenaPodMetrics(c *gin.Context, admin bool) {
	obj, ok := mgr.loadKthenaService(c, admin)
	if !ok {
		return
	}
	var req servingPodQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "Pod UID is required"))
		return
	}
	metrics, err := mgr.deployments.PodMetrics(c.Request.Context(), obj, c.Param("pod"), types.UID(req.UID))
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, metrics)
}

func (mgr *KthenaMgr) kthenaPodLog(c *gin.Context, admin, follow bool) {
	obj, ok := mgr.loadKthenaService(c, admin)
	if !ok {
		return
	}
	var req servingLogQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "invalid Pod log options"))
		return
	}
	options := &corev1.PodLogOptions{
		Container: c.Param("container"), Follow: follow, TailLines: req.TailLines,
		Timestamps: req.Timestamps, Previous: req.Previous && !follow,
	}
	if !follow {
		const maxSnapshotBytes int64 = 8 << 20
		limit := maxSnapshotBytes
		options.LimitBytes = &limit
	}
	ctx := c.Request.Context()
	logs, err := mgr.deployments.OpenPodLog(ctx, obj, c.Param("pod"), types.UID(req.UID), options)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	defer logs.Close()
	if follow {
		if err := podlogs.Stream(ctx, c.Writer, logs); err != nil && ctx.Err() == nil {
			_ = c.Error(err)
		}
		return
	}
	data, err := io.ReadAll(logs)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "read deployment Pod logs failed"))
		return
	}
	resputil.Success(c, data)
}

func (mgr *KthenaMgr) kthenaStatistics(c *gin.Context, admin bool) {
	obj, ok := mgr.loadKthenaService(c, admin)
	if !ok {
		return
	}
	var req servingPodQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("completed Pod UID is required"))
		return
	}
	stats, err := mgr.deployments.PodStatistics(c.Request.Context(), obj, req.UID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, stats)
}
