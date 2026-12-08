package vcjob

import (
	"context"

	"gorm.io/gen/field"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

const (
	FilterPhaseInit     = "Init" // Nonempty wire encoding of the existing empty job phase.
	FilterPhaseStarting = "Starting"
)

// ListableJobs applies the visibility and ownership filters shared by list and queue queries.
func ListableJobs(ctx context.Context, queries *query.Query, accountID, userID *uint) query.IJobDo {
	j, u, a := &queries.Job, &queries.User, &queries.Account
	q := j.WithContext(ctx).Select(j.ALL).Where(j.JobType.Neq(string(model.JobTypeTensorboard))).
		LeftJoin(u, j.UserID.EqCol(u.ID)).
		LeftJoin(a, j.AccountID.EqCol(a.ID))
	if userID != nil {
		q = q.Where(j.UserID.Eq(*userID))
	}
	if accountID != nil {
		q = q.Where(j.AccountID.Eq(*accountID))
	}
	return q
}

// Filter the indexed jobs.status column before deriving the display phase from the PodGroup.
func PendingJobStatuses() []string {
	return []string{"", string(batch.Pending), string(model.Prequeue)}
}

// This is the sole database-stage expression, shared by filtering, facets, and sorting.
// Fixed identifiers are never derived from input; every stage value is bound.
// Keep the existing getJobDisplayPhase semantics, merging legacy Prequeue into Pending.
func JobFilterPhaseExpr() field.Field {
	return field.NewUnsafeFieldRaw(`CASE
 WHEN jobs.status = ? THEN ?
 WHEN jobs.status NOT IN (?, ?) THEN jobs.status
 WHEN COALESCE(jobs.pod_group_phase, '') IN (?, ?) THEN ?
 WHEN COALESCE(jobs.pod_group_phase, '') NOT IN (?, ?) THEN ?
 WHEN jobs.status = ? THEN ?
 ELSE ? END`,
		model.Prequeue, batch.Pending,
		"", batch.Pending,
		scheduling.PodGroupRunning, scheduling.PodGroupCompleted, FilterPhaseStarting,
		"", scheduling.PodGroupPending, scheduling.PodGroupInqueue,
		"", FilterPhaseInit,
		batch.Pending)
}
