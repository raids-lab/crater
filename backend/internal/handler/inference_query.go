package handler

import (
	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

func (mgr *KthenaMgr) getKthenaService(c *gin.Context, admin bool) {
	obj, ok := mgr.loadKthenaService(c, admin)
	if !ok {
		return
	}
	resp, err := mgr.deployments.Detail(c.Request.Context(), obj)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, "failed to parse inference service"))
		return
	}
	resputil.Success(c, resp)
}

func (mgr *KthenaMgr) deleteKthenaService(c *gin.Context, admin bool) {
	obj, ok := mgr.loadKthenaService(c, admin)
	if !ok {
		return
	}
	if err := mgr.deployments.Delete(c.Request.Context(), obj); err != nil {
		klog.Errorf("delete inference service failed: %v", err)
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "delete inference service failed"))
		return
	}
	resputil.Success(c, "inference service deletion requested")
}

func (mgr *KthenaMgr) loadKthenaService(c *gin.Context, admin bool) (*unstructured.Unstructured, bool) {
	var owner *util.JWTMessage
	if !admin {
		token := util.GetToken(c)
		owner = &token
	}
	obj, err := mgr.deployments.Lookup(c.Request.Context(), c.Param("id"), owner)
	if err != nil {
		resputil.HandleError(c, err)
		return nil, false
	}
	return obj, true
}

type KthenaSharingRequest struct {
	Shared *bool `json:"shared" binding:"required"`
}

// AdminSetKthenaSharing godoc
//
//	@Summary	Set public account call access for a deployment
//	@Tags		kthena
//	@Security	Bearer
//	@Param		id	path	string	true	"Deployment UUID"
//	@Param		sharing	body	KthenaSharingRequest	true	"Public account call access"
//	@Success	200	{object}	resputil.Response[string]
//	@Router		/v1/admin/kthena/inference-services/{id}/sharing [put]
func (mgr *KthenaMgr) AdminSetKthenaSharing(c *gin.Context) {
	var request KthenaSharingRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "invalid sharing request"))
		return
	}
	obj, ok := mgr.loadKthenaService(c, true)
	if !ok {
		return
	}
	if err := mgr.deployments.SetShared(c.Request.Context(), obj, *request.Shared); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "deployment sharing updated")
}
