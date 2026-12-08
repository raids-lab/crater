package jobqueue

import (
	"context"
	"database/sql"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gen/field"
	v1 "k8s.io/api/core/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/pkg/extender"
)

// QueueJob contains only the information visible on the queue board.
type QueueJob struct {
	Name      string                              `json:"name"`
	JobName   string                              `json:"jobName"`
	JobType   string                              `json:"jobType"`
	AccountID uint                                `json:"accountId"`
	Account   string                              `json:"account"`
	UserInfo  model.UserInfo                      `json:"userInfo" gorm:"embedded"`
	Resources datatypes.JSONType[v1.ResourceList] `json:"resources" swaggertype:"object,string"`
	CreatedAt time.Time                           `json:"createdAt"`
	Phase     string                              `json:"phase"`
	Reason    string                              `json:"reason,omitempty"`
	JobUID    string                              `json:"-" gorm:"column:job_uid"`
} // @name internal_handler_vcjob.QueueJob

type QueueSnapshot struct {
	ObservedAt       time.Time  `json:"observedAt"`
	Jobs             []QueueJob `json:"jobs"`
	ReasonsAvailable bool       `json:"reasonsAvailable"`
}

// ReadSnapshot returns the ordered jobs displayed on the Portal and admin queue boards.
func ReadSnapshot(
	ctx context.Context, queries *query.Query, warnings *extender.QueueWarnings, accountID, userID *uint,
) (QueueSnapshot, error) {
	j, u := &queries.Job, &queries.User
	rows := make([]QueueJob, 0)
	err := queuedJobs(ctx, queries, accountID, userID).
		Select(j.Name, j.JobName, j.JobType, j.AccountID, j.Resources,
			j.CreationTimestamp.As("created_at"), vcjobservice.JobFilterPhaseExpr().As("phase"),
			u.Name.As("username"), u.Nickname.As("nickname"),
			field.NewUnsafeFieldRaw("COALESCE(NULLIF(accounts.nickname, ''), accounts.name, '')").As("account"),
			queueJobUID().As("job_uid")).
		Order(j.CreationTimestamp.Asc(), j.ID.Asc()).Scan(&rows)
	if err != nil {
		return QueueSnapshot{}, err
	}
	observedAt := time.Now()
	return QueueSnapshot{Jobs: rows, ObservedAt: observedAt, ReasonsAvailable: addQueueReasons(warnings, rows, observedAt)}, nil
}

func queuedJobs(ctx context.Context, queries *query.Query, accountID, userID *uint) query.IJobDo {
	return vcjobservice.ListableJobs(ctx, queries, accountID, userID).
		Where(queries.Job.Status.In(vcjobservice.PendingJobStatuses()...),
			vcjobservice.JobFilterPhaseExpr().In(
				sql.NullString{String: vcjobservice.FilterPhaseInit, Valid: true},
				sql.NullString{String: string(batch.Pending), Valid: true},
				sql.NullString{String: string(scheduling.PodGroupInqueue), Valid: true},
			))
}

func queueJobUID() field.Field {
	return field.NewUnsafeFieldRaw("jobs.attributes -> 'metadata' ->> 'uid'")
}

func addQueueReasons(warnings *extender.QueueWarnings, jobs []QueueJob, observedAt time.Time) bool {
	// The extender refreshes an active hold every five minutes. Ignore old
	// warnings after two refresh periods instead of attributing a past hold.
	cutoff := observedAt.Add(-10 * time.Minute)
	for i := range jobs {
		row := &jobs[i]
		if row.Phase == string(scheduling.PodGroupInqueue) || row.JobUID == "" {
			continue
		}
		if warnings == nil {
			return false
		}
		events, err := warnings.ByJobUID(row.JobUID)
		if err != nil {
			return false
		}
		row.Reason = latestQueueReason(events, row.JobName, cutoff)
	}
	return true
}

func latestQueueReason(events []*v1.Event, jobName string, cutoff time.Time) string {
	var latest *v1.Event
	var latestTime time.Time
	for _, event := range events {
		if event.InvolvedObject.Name != jobName {
			continue
		}
		at := queueWarningTime(event)
		if at.Before(cutoff) || at.Before(latestTime) {
			continue
		}
		// Core Event timestamps can tie, so keep the API list's name order.
		if latest != nil && at.Equal(latestTime) && event.Name >= latest.Name {
			continue
		}
		latest = event
		latestTime = at
	}
	if latest == nil {
		return ""
	}
	switch latest.Reason {
	case extender.ReasonQueueQuotaExceeded, extender.ReasonBlockedByTimedOutJob, extender.ReasonExceedsQueueCapability:
		return latest.Reason
	default:
		return ""
	}
}

func queueWarningTime(event *v1.Event) time.Time {
	at := event.LastTimestamp.Time
	if event.EventTime.After(at) {
		at = event.EventTime.Time
	}
	if event.Series != nil && event.Series.LastObservedTime.After(at) {
		at = event.Series.LastObservedTime.Time
	}
	if at.IsZero() {
		return event.CreationTimestamp.Time
	}
	return at
}
