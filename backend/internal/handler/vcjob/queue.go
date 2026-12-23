package vcjob

import (
	"cmp"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service/jobqueue"
	"github.com/raids-lab/crater/internal/util"
)

type QueueEntry struct {
	jobqueue.QueueJob
	Deployment *DeploymentRow `json:"deployment,omitempty"`
}

type QueueSnapshot struct {
	DeploymentsUnavailable bool         `json:"deploymentsUnavailable,omitempty"`
	ObservedAt             time.Time    `json:"observedAt"`
	Jobs                   []QueueEntry `json:"jobs"`
	ReasonsAvailable       bool         `json:"reasonsAvailable"`
}

// GetAccountQueue godoc
//
//	@Summary	List current unscheduled jobs in the active account
//	@Tags	VolcanoJob
//	@Security	Bearer
//	@Param	mine	query	bool	false	"Limit to the signed-in user"
//	@Param	include_deployments	query	bool	false	"Include waiting model deployments"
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
//	@Param	include_deployments	query	bool	false	"Include waiting model deployments"
//	@Tags	VolcanoJob
//	@Security	Bearer
//	@Success	200	{object}	resputil.Response[QueueSnapshot]
//	@Router	/v1/admin/vcjobs/queue [get]
func (mgr *VolcanojobMgr) GetAdminQueue(c *gin.Context) {
	mgr.serveQueue(c, jobListScope{})
}

func (mgr *VolcanojobMgr) serveQueue(c *gin.Context, scope jobListScope) {
	training, err := jobqueue.ReadSnapshot(c.Request.Context(), query.Q, mgr.queueWarnings, scope.AccountID, scope.UserID)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list queued jobs failed"))
		return
	}
	if c.Query("include_deployments") != "true" {
		resputil.Success(c, training)
		return
	}

	deployments, available := mgr.visibleDeployments(c, scope)
	rows := make([]QueueEntry, 0, len(training.Jobs)+len(deployments))
	for i := range training.Jobs {
		rows = append(rows, QueueEntry{QueueJob: training.Jobs[i]})
	}
	token := util.GetToken(c)
	for i := range deployments {
		d := &deployments[i]
		_, phase, _ := deploymentStatus(d)
		if d.ID == "" || (phase != string(batch.Pending) && phase != string(scheduling.PodGroupInqueue)) {
			continue
		}
		var reason string
		for _, diagnosis := range d.Diagnostics {
			if diagnosis.Reason != "RoutingResourcesMissing" && diagnosis.Reason != "" {
				reason = diagnosis.Reason
				break
			}
		}
		rows = append(rows, QueueEntry{
			QueueJob: jobqueue.QueueJob{
				Name: d.Name, JobName: d.ID, JobType: deploymentJobType, AccountID: d.AccountID,
				Account: d.Account, UserInfo: d.UserInfo, Resources: datatypes.NewJSONType(d.TotalResources),
				CreatedAt: d.CreationTimestamp, Phase: phase, Reason: reason,
			},
			Deployment: visibleDeployment(d, token),
		})
	}
	slices.SortStableFunc(rows, func(a, b QueueEntry) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.JobName, b.JobName))
	})
	resputil.Success(c, QueueSnapshot{
		ObservedAt: training.ObservedAt, Jobs: rows, DeploymentsUnavailable: !available,
		ReasonsAvailable: training.ReasonsAvailable && mgr.queueWarnings.Synced(),
	})
}
