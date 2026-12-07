package operations

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/cronjob"
)

// AdminRunCleanupPolicy runs the actual saved policy, including when its schedule is paused.
//
//	@Summary	Run a saved cleanup policy once
//	@Tags		Operations
//	@Produce	json
//	@Security	Bearer
//	@Param		name	path	string	true	"Saved cleanup policy name"
//	@Success	200	{object}	resputil.Response[cronjob.CleanupExecution]
//	@Failure	404	{object}	resputil.Response[any]	"Cleanup policy not found"
//	@Failure	409	{object}	resputil.Response[any]	"Policy is already running"
//	@Failure	500	{object}	resputil.Response[any]	"Could not start or record the execution"
//	@Router		/v1/admin/operations/cronjob/{name}/run [post]
func (mgr *OperationsMgr) AdminRunCleanupPolicy(c *gin.Context) {
	execution, err := mgr.cronJobManager.RunCleanupPolicy(c.Request.Context(), c.Param("name"), cleanupOperator(c))
	if err != nil {
		handleCleanupError(c, execution, err)
		return
	}
	resputil.Success(c, execution)
}

func cleanupOperator(c *gin.Context) cronjob.CleanupOperator {
	return cronjob.CleanupOperator{UserID: c.GetUint(util.UserIDKey), Username: c.GetString(util.UsernameKey)}
}

func handleCleanupError(c *gin.Context, execution *cronjob.CleanupExecution, err error) {
	switch {
	case errors.Is(err, cronjob.ErrCleanupRunning):
		resputil.HandleError(c, bizerr.Conflict.DuplicateOperation.New("This cleanup policy is already running. Check the execution history."))
	case errors.Is(err, cronjob.ErrCleanupParameters):
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, err.Error()))
	case errors.Is(err, gorm.ErrRecordNotFound):
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.New("The saved cleanup policy was not found."))
	case execution != nil:
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err,
			fmt.Sprintf("Cleanup execution %d started, but its final record could not be confirmed.", execution.ExecutionID)))
	default:
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "The cleanup execution could not be started."))
	}
}

func (mgr *OperationsMgr) handleAdHocCleanup(c *gin.Context, name string, req any) {
	if err := c.ShouldBindJSON(req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "Invalid cleanup parameters."))
		return
	}
	params, err := json.Marshal(req)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, "The cleanup parameters could not be encoded."))
		return
	}
	execution, err := mgr.cronJobManager.RunAdHocCleanup(c.Request.Context(), name, cleanupOperator(c), params)
	if err != nil {
		handleCleanupError(c, execution, err)
		return
	}
	// Older CLI versions only inspect the deleted and reminded arrays in a success response.
	if execution.Status != model.CronJobRecordStatusSuccess {
		resputil.HandleError(c, bizerr.Internal.ServiceError.New(
			fmt.Sprintf("%s Execution %d confirmed %d deletions and %d reminders. See the execution history.",
				execution.Message, execution.ExecutionID, len(execution.Deleted), len(execution.Reminded))))
		return
	}
	resputil.Success(c, execution)
}

func (mgr *OperationsMgr) HandleLowGPUUsageJobs(c *gin.Context) {
	mgr.handleAdHocCleanup(c, cleaner.CLEAN_LOW_GPU_USAGE_JOB, &cleaner.CleanLowGPUUsageRequest{})
}

func (mgr *OperationsMgr) HandleLongTimeRunningJobs(c *gin.Context) {
	mgr.handleAdHocCleanup(c, cleaner.CLEAN_LONG_TIME_RUNNING_JOB, &cleaner.CleanLongTimeRunningJobsRequest{})
}

func (mgr *OperationsMgr) HandleWaitingJupyterJobs(c *gin.Context) {
	mgr.handleAdHocCleanup(c, cleaner.CLEAN_WAITING_JUPYTER_JOB, &cleaner.CancelWaitingJobsRequest{})
}

func (mgr *OperationsMgr) HandleWaitingCustomJobs(c *gin.Context) {
	mgr.handleAdHocCleanup(c, cleaner.CLEAN_WAITING_CUSTOM_JOB, &cleaner.CancelWaitingJobsRequest{})
}
