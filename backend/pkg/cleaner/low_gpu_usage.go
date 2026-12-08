package cleaner

import (
	"context"
	"errors"
	"math"
	"time"

	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/alert"
)

type CleanLowGPUUsageRequest struct {
	TimeRange int `json:"timeRange" form:"timeRange" binding:"required"`
	WaitTime  int `json:"waitTime" form:"waitTime"`
	Util      int `json:"util" form:"util"`
}

func (req *CleanLowGPUUsageRequest) Validate() error {
	if req == nil {
		return errors.New("invalid request")
	}
	if req.TimeRange <= 0 || req.WaitTime <= 0 {
		return errors.New("timeRange and waitTime must be greater than 0")
	}
	if int64(req.TimeRange) > math.MaxInt64/int64(time.Minute)-int64(req.WaitTime) {
		return errors.New("timeRange and waitTime are too large")
	}
	if req.Util < 0 || req.Util > 100 {
		return errors.New("util must be between 0 and 100")
	}
	return nil
}

// DeletionLookbackMinutes includes monitoring and the wait after a reminder.
func (req *CleanLowGPUUsageRequest) DeletionLookbackMinutes() int {
	return req.TimeRange + req.WaitTime
}

// CleanLowGPUUsageJobs applies the persisted GPU cleanup and reminder windows.
func CleanLowGPUUsageJobs(
	ctx context.Context, clients *Clients, req *CleanLowGPUUsageRequest, paused bool,
) (CleanupResult, error) {
	var result CleanupResult
	if err := req.Validate(); err != nil {
		return result, err
	}
	candidates, err := classifyLowGPUUsageJobs(ctx, clients, req)
	if err != nil {
		return result, err
	}
	for _, name := range candidates.locked {
		result.skip(name, "policy", skipJobLocked)
	}
	for _, name := range candidates.unknown {
		result.skip(name, "policy", "insufficient_gpu_data")
	}
	for _, candidate := range candidates.deletions {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		check := func(ctx context.Context, job *batch.Job) (string, error) {
			return candidate.checkCurrentPod(ctx, clients, job)
		}
		result.deleteRunningJob(ctx, clients, candidate.job, check, alert.AlertInterface.DeleteJob)
	}

	for _, job := range candidates.reminders {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if !job.AlertEnabled {
			result.skip(job.JobName, "remind", "notification_disabled")
			continue
		}
		status, err := clients.notifications().RemindLowUsageJob(ctx, job.JobName, paused)
		result.notification(job.JobName, "remind", status, err)
	}

	if err := ctx.Err(); err != nil {
		return result, err
	}
	if len(candidates.recovered) > 0 {
		alerts := query.Alert
		if _, err := alerts.WithContext(ctx).Where(
			alerts.JobName.In(candidates.recovered...),
			alerts.AlertType.Eq(model.LowGPUJobRemindedAlert.String()),
			alerts.AllowRepeat.Is(false),
		).Update(alerts.AllowRepeat, true); err != nil {
			result.fail("", "reminder_reset", "reminder_reset_failed", err)
		}
	}
	return result, ctx.Err()
}
