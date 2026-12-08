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
	"github.com/raids-lab/crater/pkg/utils"
)

const maxAgentQueueDetails = 20

type AgentQueueOptions struct {
	Mine    bool
	Limit   int
	Page    int
	JobName string
}

type AgentQueueJob struct {
	Name        string            `json:"name"`
	JobName     string            `json:"jobName"`
	Phase       string            `json:"phase"`
	CreatedAt   time.Time         `json:"createdAt"`
	Reason      string            `json:"reason"`
	WaitSeconds int64             `json:"waitSeconds"`
	Resources   map[string]string `json:"requests"`
}

type AgentQueueSnapshot struct {
	Source           string          `json:"source"`
	Page             int             `json:"page"`
	PageSize         int             `json:"pageSize"`
	HasMore          bool            `json:"hasMore"`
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
	page := max(options.Page, 1)
	if options.JobName != "" {
		limit = 1
		page = 1
	}
	snapshot := AgentQueueSnapshot{
		Source: "Crater account queue", AccountID: accountID, Mine: options.Mine,
		Page: page, PageSize: limit, Jobs: make([]AgentQueueJob, 0, limit),
	}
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
		return q.Select(j.Name, j.JobName, j.CreationTimestamp.As("created_at"), j.Resources,
			vcjobservice.JobFilterPhaseExpr().As("phase"), queueJobUID().As("job_uid")).
			Order(j.CreationTimestamp.Asc(), j.ID.Asc()).Offset((page - 1) * limit).Limit(limit).Scan(&rows)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return AgentQueueSnapshot{}, bizerr.Internal.DatabaseError.Wrap(err, "failed to read the active account queue")
	}
	snapshot.ReasonsAvailable = addQueueReasons(warnings, rows, snapshot.ObservedAt)
	snapshot.HasMore = limit > 0 && options.JobName == "" && int64(page*limit) < snapshot.Pending+snapshot.Admitted
	snapshot.DetailsLimited = limit > 0 && options.JobName == "" && (page > 1 || snapshot.HasMore)
	snapshot.Jobs = agentQueueJobs(rows, snapshot.ObservedAt)
	return snapshot, nil
}

func agentQueueJobs(rows []QueueJob, observedAt time.Time) []AgentQueueJob {
	results := make([]AgentQueueJob, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		reason := row.Reason
		if reason == "" {
			reason = "unknown"
		}
		results = append(results, AgentQueueJob{
			Name: row.Name, JobName: row.JobName, Phase: row.Phase, CreatedAt: row.CreatedAt, Reason: reason,
			WaitSeconds: int64(max(0, observedAt.Sub(row.CreatedAt)) / time.Second),
			Resources:   utils.ToStringMap(row.Resources.Data()),
		})
	}
	return results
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
