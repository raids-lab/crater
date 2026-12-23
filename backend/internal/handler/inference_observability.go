package handler

import (
	"io"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	_ "github.com/raids-lab/crater/internal/service/inference" // Swag resolves response types through the imports of this file.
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

// kthenaEvents godoc
//
//	@Summary	List events for a model deployment
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Success	200	{object}	resputil.Response[[]inference.KthenaEvent]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/events [get]
//	@Router		/v1/admin/kthena/inference-services/{id}/events [get]
func (mgr *KthenaMgr) kthenaEvents(c *gin.Context, obj *unstructured.Unstructured) {
	events, err := mgr.deployments.Events(c.Request.Context(), obj)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, events)
}

// kthenaPodMetrics godoc
//
//	@Summary	Read resource monitoring for a deployment Pod
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Success	200	{object}	resputil.Response[inference.KthenaPodMetrics]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/pods/{pod}/metrics [get]
//	@Router		/v1/admin/kthena/inference-services/{id}/pods/{pod}/metrics [get]
func (mgr *KthenaMgr) kthenaPodMetrics(c *gin.Context, obj *unstructured.Unstructured) {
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

// kthenaPodLogStream godoc
//
//	@Summary	Follow logs for a deployment Pod container
//	@Tags		kthena
//	@Produce	application/octet-stream
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Param		container	path	string	true	"Container name"
//	@Param		tailLines	query	int	false	"Number of recent lines"
//	@Param		timestamps	query	bool	false	"Include timestamps"
//	@Success	200	{string}	string
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/pods/{pod}/containers/{container}/log/stream [get]
//	@Router		/v1/admin/kthena/inference-services/{id}/pods/{pod}/containers/{container}/log/stream [get]
func (mgr *KthenaMgr) kthenaPodLogStream(c *gin.Context, obj *unstructured.Unstructured) {
	mgr.readKthenaPodLog(c, obj, true)
}

// kthenaPodLog godoc
//
//	@Summary	Read logs for a deployment Pod container
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		pod	path	string	true	"Pod name"
//	@Param		uid	query	string	true	"Current Pod UID"
//	@Param		container	path	string	true	"Container name"
//	@Param		tailLines	query	int	false	"Number of recent lines"
//	@Param		timestamps	query	bool	false	"Include timestamps"
//	@Param		previous	query	bool	false	"Read the previous container incarnation"
//	@Success	200	{object}	resputil.Response[string]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/pods/{pod}/containers/{container}/log [get]
//	@Router		/v1/admin/kthena/inference-services/{id}/pods/{pod}/containers/{container}/log [get]
func (mgr *KthenaMgr) kthenaPodLog(c *gin.Context, obj *unstructured.Unstructured) {
	mgr.readKthenaPodLog(c, obj, false)
}

func (mgr *KthenaMgr) readKthenaPodLog(c *gin.Context, obj *unstructured.Unstructured, follow bool) {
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

// kthenaStatistics godoc
//
//	@Summary	Read historical resource statistics for a completed deployment Pod
//	@Tags		kthena
//	@Produce	json
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		uid	query	string	true	"Completed Pod UID"
//	@Success	200	{object}	resputil.Response[inference.KthenaPodStatistics]
//	@Failure	404	{object}	resputil.Response[any]	"Deployment or completed Pod not found"
//	@Router		/v1/kthena/inference-services/{id}/statistics [get]
//	@Router		/v1/admin/kthena/inference-services/{id}/statistics [get]
func (mgr *KthenaMgr) kthenaStatistics(c *gin.Context, obj *unstructured.Unstructured) {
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
