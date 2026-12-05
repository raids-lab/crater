package jobqueue

import (
	"context"
	"database/sql"
	"time"

	"gorm.io/gen/field"
	"gorm.io/gorm"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/pkg/extender"
)

const maxAgentQueueDetails = 20

type AgentQueueOptions struct {
	Mine    bool
	Limit   int
	JobName string
}

type AgentQueueJob struct {
	Name      string    `json:"name"`
	JobName   string    `json:"jobName"`
	Phase     string    `json:"phase"`
	CreatedAt time.Time `json:"createdAt"`
	Reason    string    `json:"reason,omitempty"`
}

type AgentQueueSnapshot struct {
	AccountID        uint            `json:"accountId"`
	Mine             bool            `json:"mine"`
	ObservedAt       time.Time       `json:"observedAt"`
	Pending          int64           `json:"pending"`
	Admitted         int64           `json:"admitted"`
	Jobs             []AgentQueueJob `json:"jobs"`
	DetailsLimited   bool            `json:"detailsLimited"`
	ReasonsAvailable bool            `json:"reasonsAvailable"`
}

// ReadAgentSnapshot counts the full authorized queue and reads at most a bounded set of job details.
func ReadAgentSnapshot(
	ctx context.Context, db *gorm.DB, warnings *extender.QueueWarnings,
	accountID, userID uint, options AgentQueueOptions,
) (AgentQueueSnapshot, error) {
	if accountID == 0 || userID == 0 {
		return AgentQueueSnapshot{}, bizerr.Forbidden.PermissionDenied.New("an active account is required to query the queue")
	}
	var owner *uint
	if options.Mine {
		owner = &userID
	}
	limit := min(max(options.Limit, 0), maxAgentQueueDetails)
	if options.JobName != "" {
		limit = 1
	}
	snapshot := AgentQueueSnapshot{AccountID: accountID, Mine: options.Mine, Jobs: make([]AgentQueueJob, 0, limit)}
	var rows []QueueJob
	// Counts and optional details must describe the same queue, even when jobs change phase during the request.
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		queries := query.Use(tx)
		snapshot.ObservedAt = time.Now()
		if err := countQueueStages(ctx, queries, &accountID, owner, &snapshot); err != nil {
			return err
		}
		if limit == 0 {
			return nil
		}
		j := &queries.Job
		q := queuedJobs(ctx, queries, &accountID, owner)
		if options.JobName != "" {
			q = q.Where(j.JobName.Eq(options.JobName))
		}
		return q.Select(j.Name, j.JobName, j.CreationTimestamp.As("created_at"),
			vcjobservice.JobFilterPhaseExpr().As("phase"), queueJobUID().As("job_uid")).
			Order(j.CreationTimestamp.Asc(), j.ID.Asc()).Limit(limit).Scan(&rows)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return AgentQueueSnapshot{}, bizerr.Internal.DatabaseError.Wrap(err, "failed to read the active account queue")
	}
	snapshot.ReasonsAvailable = addQueueReasons(warnings, rows, snapshot.ObservedAt)
	snapshot.DetailsLimited = limit > 0 && options.JobName == "" && int64(len(rows)) < snapshot.Pending+snapshot.Admitted
	for i := range rows {
		row := &rows[i]
		snapshot.Jobs = append(snapshot.Jobs, AgentQueueJob{
			Name: row.Name, JobName: row.JobName, Phase: row.Phase, CreatedAt: row.CreatedAt, Reason: row.Reason,
		})
	}
	return snapshot, nil
}

func countQueueStages(ctx context.Context, queries *query.Query, accountID, userID *uint, snapshot *AgentQueueSnapshot) error {
	var counts []struct {
		Phase string
		Count int64
	}
	err := queuedJobs(ctx, queries, accountID, userID).
		Select(vcjobservice.JobFilterPhaseExpr().As("phase"), queries.Job.ID.Count().As("count")).
		Group(field.NewString("", "phase")).Scan(&counts)
	if err != nil {
		return err
	}
	for _, count := range counts {
		if count.Phase == string(scheduling.PodGroupInqueue) {
			snapshot.Admitted += count.Count
		} else {
			snapshot.Pending += count.Count
		}
	}
	return nil
}
