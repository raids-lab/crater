package handler

import (
	"github.com/gin-gonic/gin"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/storage"
)

// GetAdminLargeFileUploadLimits returns the configured submission and transfer limits.
//
//	@Summary		Get large-file upload limits
//	@Tags			SystemConfig
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[storage.LargeFileUploadLimits]
//	@Router			/v1/admin/system-config/large-file-upload-limits [get]
func (mgr *SystemConfigMgr) GetAdminLargeFileUploadLimits(c *gin.Context) {
	limits, err := storage.GetLargeFileUploadLimits(query.GetDB().WithContext(c.Request.Context()))
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, limits)
}

// UpdateAdminLargeFileUploadLimits updates the submission and transfer limits.
//
//	@Summary		Update large-file upload limits
//	@Tags			SystemConfig
//	@Security		Bearer
//	@Accept			json
//	@Param			data	body		storage.LargeFileUploadLimits	true	"Upload limits"
//	@Success		200	{object}	resputil.Response[storage.LargeFileUploadLimits]
//	@Router			/v1/admin/system-config/large-file-upload-limits [put]
func (mgr *SystemConfigMgr) UpdateAdminLargeFileUploadLimits(c *gin.Context) {
	var limits storage.LargeFileUploadLimits
	if err := c.ShouldBindJSON(&limits); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid large-file upload limits"))
		return
	}
	if err := storage.UpdateLargeFileUploadLimits(query.GetDB().WithContext(c.Request.Context()), limits); err != nil {
		resputil.HandleError(c, err)
		return
	}
	if err := reconcileUploadApprovalQueues(c.Request.Context()); err != nil {
		klog.Errorf("advance upload approval queues after updating limits: %v", err)
	}
	if err := storage.WakeResumableUploadQueue(query.GetDB().WithContext(c.Request.Context())); err != nil {
		klog.Errorf("advance the upload transfer queue after updating limits: %v", err)
	}
	resputil.Success(c, limits)
}
