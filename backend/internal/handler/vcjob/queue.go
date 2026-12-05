package vcjob

import (
	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service/jobqueue"
	"github.com/raids-lab/crater/internal/util"
)

type QueueSnapshot = jobqueue.QueueSnapshot

// GetAccountQueue godoc
//
//	@Summary	List current unscheduled jobs in the active account
//	@Tags	VolcanoJob
//	@Security	Bearer
//	@Param	mine	query	bool	false	"Limit to the signed-in user"
//	@Success	200	{object}	resputil.Response[QueueSnapshot]
//	@Router	/v1/vcjobs/queue [get]
func (mgr *VolcanojobMgr) GetAccountQueue(c *gin.Context) {
	var req struct {
		Mine bool `form:"mine"`
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid queue filter"))
		return
	}
	token := util.GetToken(c)
	scope := jobListScope{AccountID: &token.AccountID}
	if req.Mine {
		scope.UserID = &token.UserID
	}
	mgr.serveQueue(c, scope)
}

// GetAdminQueue godoc
//
//	@Summary	List current unscheduled jobs across accounts
//	@Tags	VolcanoJob
//	@Security	Bearer
//	@Success	200	{object}	resputil.Response[QueueSnapshot]
//	@Router	/v1/admin/vcjobs/queue [get]
func (mgr *VolcanojobMgr) GetAdminQueue(c *gin.Context) {
	mgr.serveQueue(c, jobListScope{})
}

func (mgr *VolcanojobMgr) serveQueue(c *gin.Context, scope jobListScope) {
	snapshot, err := jobqueue.ReadSnapshot(c.Request.Context(), query.Q, mgr.queueWarnings, scope.AccountID, scope.UserID)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list queued jobs failed"))
		return
	}
	resputil.Success(c, snapshot)
}
