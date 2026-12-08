package cleaner

import (
	"context"
	"fmt"
	"math"
	"time"

	"gorm.io/gen/field"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/utils"
)

type CancelWaitingJobsRequest struct {
	WaitMinitues int             `json:"waitMinitues" form:"waitMinitues"`
	JobTypes     []model.JobType `json:"jobTypes" form:"jobTypes"`
	jobType      model.JobType
}

// EffectiveJobType returns the job type of the decoded waiting policy.
func (req CancelWaitingJobsRequest) EffectiveJobType() model.JobType {
	return req.jobType
}

func (req CancelWaitingJobsRequest) Validate() error {
	if req.jobType == "" {
		return fmt.Errorf("waiting policy job type is required")
	}
	return req.validate(req.jobType)
}

// WaitingCutoff returns the exclusive creation time limit for cleanup candidates.
func (req CancelWaitingJobsRequest) WaitingCutoff(now time.Time) time.Time {
	return now.Add(-time.Duration(req.WaitMinitues) * time.Minute)
}

func (req CancelWaitingJobsRequest) validate(jobType model.JobType) error {
	if req.WaitMinitues <= 0 || int64(req.WaitMinitues) > math.MaxInt64/int64(time.Minute) {
		return fmt.Errorf("waitMinitues is outside the supported minute range")
	}
	for _, requested := range req.JobTypes {
		if requested != jobType {
			return fmt.Errorf("jobTypes must match the waiting policy's job type")
		}
	}
	return nil
}

// CleanWaitingJobs deletes only jobs of this policy's type that still have unscheduled Pods.
func CleanWaitingJobs(
	ctx context.Context, clients *Clients, req CancelWaitingJobsRequest, jobType model.JobType,
) (CleanupResult, error) {
	var result CleanupResult
	if err := req.validate(jobType); err != nil {
		return result, err
	}
	now := utils.GetLocalTime()
	j := query.Job
	jobs, err := j.WithContext(ctx).Where(
		field.Or(j.LockedTimestamp.IsNull(), j.LockedTimestamp.Lte(now)),
		j.Status.Eq(string(batch.Pending)),
		j.JobType.Eq(string(jobType)),
		j.CreationTimestamp.Lt(req.WaitingCutoff(now)),
	).Find()
	if err != nil {
		return result, fmt.Errorf("list waiting jobs: %w", err)
	}
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		deleted, skipped, err := deleteCurrentJob(ctx, clients, job, batch.Pending, func(ctx context.Context, vcJob *batch.Job) (string, error) {
			scheduled, err := isJobScheduled(ctx, clients, vcJob)
			if err != nil {
				return "", err
			}
			if scheduled {
				return "already_scheduled", nil
			}
			return "", nil
		})
		result.deletion(ctx, job.JobName, deleted, skipped, err)
	}
	return result, ctx.Err()
}
