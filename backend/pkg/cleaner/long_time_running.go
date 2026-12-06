package cleaner

import (
	"context"
	"fmt"
	"math"
	"time"

	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/alert"
)

type CleanLongTimeRunningJobsRequest struct {
	BatchDays       *int `json:"batchDays,omitempty" form:"batchDays"`
	InteractiveDays *int `json:"interactiveDays,omitempty" form:"interactiveDays"`
}

const (
	policyDay = 24 * time.Hour
	// LongRunningReminderLead is the interval before the runtime threshold.
	LongRunningReminderLead = policyDay
)

func (req CleanLongTimeRunningJobsRequest) Validate() error {
	if _, err := runningTimeout(req.BatchDays, "batchDays"); err != nil {
		return err
	}
	if _, err := runningTimeout(req.InteractiveDays, "interactiveDays"); err != nil {
		return err
	}
	if req.BatchDays == nil && req.InteractiveDays == nil {
		return fmt.Errorf("batchDays or interactiveDays is required")
	}
	return nil
}

// ExceedsRuntime applies the configured threshold for the job type, when enabled.
func (req CleanLongTimeRunningJobsRequest) ExceedsRuntime(jobType model.JobType, age, reminderLead time.Duration) bool {
	days := req.BatchDays
	if jobType == model.JobTypeJupyter || jobType == model.JobTypeWebIDE {
		days = req.InteractiveDays
	}
	timeout, err := runningTimeout(days, "runtime limit")
	return err == nil && timeout > 0 && age > timeout-reminderLead
}

func runningTimeout(days *int, field string) (time.Duration, error) {
	if days == nil {
		return 0, nil
	}
	if *days <= 0 || int64(*days) > math.MaxInt64/int64(policyDay) {
		return 0, fmt.Errorf("%s is outside the supported day range", field)
	}
	return time.Duration(*days) * policyDay, nil
}

// CleanLongTimeRunningJobs cleans and reminds jobs whose running time meets the configured limits.
func CleanLongTimeRunningJobs(
	ctx context.Context, clients *Clients, req CleanLongTimeRunningJobsRequest, paused bool,
) (CleanupResult, error) {
	var result CleanupResult
	if err := req.Validate(); err != nil {
		return result, err
	}
	j := query.Job
	running, err := j.WithContext(ctx).Where(j.Status.Eq(string(batch.Running))).Find()
	if err != nil {
		return result, fmt.Errorf("list running jobs: %w", err)
	}
	now := time.Now()
	for _, job := range running {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		age := now.Sub(job.RunningTimestamp)
		if job.RunningTimestamp.IsZero() || !req.ExceedsRuntime(job.JobType, age, LongRunningReminderLead) {
			continue
		}
		if job.LockedTimestamp.After(now) {
			result.skip(job.JobName, "policy", skipJobLocked)
			continue
		}
		if req.ExceedsRuntime(job.JobType, age, 0) {
			result.deleteRunningJob(ctx, clients, job, nil, alert.AlertInterface.CleanJob)
			continue
		}
		if !job.AlertEnabled {
			result.skip(job.JobName, "remind", "notification_disabled")
			continue
		}
		status, err := clients.notifications().RemindLongTimeRunningJob(ctx, job.JobName, paused)
		result.notification(job.JobName, "remind", status, err)
	}
	return result, ctx.Err()
}
