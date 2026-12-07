package vcjob

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gen/field"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service/inference"
	"github.com/raids-lab/crater/internal/util"
)

const deploymentJobType = "inference"
const jobPhaseFacet = "phase"

// DeploymentRow is the deployment-specific part of a workload summary.
type DeploymentRow struct {
	ID                 string              `json:"id"`
	Phase              string              `json:"phase"`
	CanManage          bool                `json:"canManage"`
	QuotaResources     corev1.ResourceList `json:"quotaResources"`
	AllocatedResources corev1.ResourceList `json:"allocatedResources"`
}

func (mgr *VolcanojobMgr) visibleDeployments(c *gin.Context, scope jobListScope) ([]inference.KthenaServiceResp, bool) {
	if mgr.deployments == nil {
		return nil, true
	}
	token := util.GetToken(c)
	if scope.AccountID == nil && token.RolePlatform != model.RoleAdmin {
		scope.AccountID = &token.AccountID
	}
	rows, err := mgr.deployments.ListForScope(c.Request.Context(), scope.UserID, scope.AccountID)
	if err != nil {
		klog.ErrorS(err, "list inference deployments for mixed workload views")
		return nil, false
	}
	// The deployment page can show live allocation without PodGroups. The mixed
	// view needs both sources to claim complete queue and quota figures.
	if slices.ContainsFunc(rows, func(row inference.KthenaServiceResp) bool { return row.QuotaResources == nil }) {
		return nil, false
	}
	return rows, true
}

func deploymentStatus(d *inference.KthenaServiceResp) (status, phase, group string) {
	switch d.Phase {
	case string(model.Prequeue), string(batch.Pending):
		if d.Admitted {
			return string(batch.Pending), string(scheduling.PodGroupInqueue), string(scheduling.PodGroupInqueue)
		}
		return string(batch.Pending), string(batch.Pending), ""
	case "Progressing":
		return string(batch.Pending), filterPhaseStarting, string(batch.Running)
	case "Ready", "Active":
		return string(batch.Running), string(batch.Running), ""
	case "Stopping", "Deleting":
		return string(batch.Terminating), string(batch.Terminating), ""
	case "Suspended":
		return string(batch.Aborted), string(batch.Aborted), ""
	default:
		return string(batch.Failed), string(batch.Failed), ""
	}
}

func matchDeployment(d *inference.KthenaServiceResp, req *jobListQuery, since time.Time) bool {
	if (len(req.JobTypes) > 0 && !slices.Contains(req.JobTypes, deploymentJobType)) ||
		(req.Node != nil && !slices.Contains(d.Nodes, *req.Node)) ||
		!deploymentMatchesLifecycle(d, req, since) {
		return false
	}
	needle := strings.ToLower(req.Search)
	return needle == "" || slices.ContainsFunc(
		[]string{d.Name, d.Owner, d.Queue, d.Account, d.ServedModel, d.ID},
		func(v string) bool { return strings.Contains(strings.ToLower(v), needle) },
	)
}

func deploymentMatchesLifecycle(d *inference.KthenaServiceResp, req *jobListQuery, since time.Time) bool {
	status, phase, _ := deploymentStatus(d)
	if len(req.Statuses) > 0 && !slices.Contains(req.Statuses, status) {
		return false
	}
	occupied := len(d.QuotaResources) != 0 || len(d.AllocatedResources) != 0
	if occupied && req.IncludeOccupiedDeployments {
		return true
	}
	if len(req.Phases) > 0 && !slices.Contains(req.Phases, phase) {
		return false
	}
	historical := d.Phase == "Suspended" || status == string(batch.Failed)
	return occupied || !historical || !d.CreationTimestamp.Before(since)
}

func workloadSince(request *jobListQuery, days int) time.Time {
	if days = request.days(days); days > 0 {
		return time.Now().AddDate(0, 0, -days)
	}
	return time.Time{}
}

func visibleDeployment(d *inference.KthenaServiceResp, token util.JWTMessage) *DeploymentRow {
	return &DeploymentRow{
		ID: d.ID, Phase: d.Phase, QuotaResources: d.QuotaResources, AllocatedResources: d.AllocatedResources,
		CanManage: token.RolePlatform == model.RoleAdmin || (d.UserID == token.UserID && d.AccountID == token.AccountID),
	}
}

func deploymentJobRow(d *inference.KthenaServiceResp, token util.JWTMessage) JobResp {
	status, _, group := deploymentStatus(d)
	started, _ := time.Parse(time.RFC3339Nano, d.RuntimeStartedAt)
	return JobResp{
		Deployment: visibleDeployment(d, token), Name: d.Name, JobType: deploymentJobType,
		Owner: d.Owner, UserInfo: d.UserInfo, Queue: d.Queue, AccountName: d.Account,
		Resources: d.TotalResources, Nodes: d.Nodes,
		Status: status, PodGroupPhase: group,
		CreationTimestamp: metav1.NewTime(d.CreationTimestamp), RunningTimestamp: metav1.NewTime(started),
	}
}

func (mgr *VolcanojobMgr) findWorkloads(
	c *gin.Context, scope jobListScope, req *jobListQuery, days int,
) (rows []JobResp, total int64, available bool, err error) {
	ctx := c.Request.Context()
	available = true
	var deployments []inference.KthenaServiceResp
	if req.IncludeDeployments && (len(req.JobTypes) == 0 || slices.Contains(req.JobTypes, deploymentJobType)) {
		deployments, available = mgr.visibleDeployments(c, scope)
	}
	since := workloadSince(req, days)
	deployments = slices.DeleteFunc(deployments, func(d inference.KthenaServiceResp) bool {
		return d.ID == "" || !matchDeployment(&d, req, since)
	})
	if len(deployments) == 0 {
		jobs, total, err := findJobs(ctx, scope, req, days)
		return convertJobResp(jobs), total, available, err
	}
	rows, total, err = pageWorkloads(ctx, scope, req, days, deployments, util.GetToken(c))
	return rows, total, true, err
}

type workloadOrderRow struct {
	ID        string     `json:"deployment_id"`
	Name      string     `json:"name"`
	Owner     string     `json:"owner"`
	Queue     string     `json:"queue"`
	Status    string     `json:"status"`
	PhaseRank int        `json:"phase_rank"`
	CreatedAt time.Time  `json:"created_at"`
	StartedAt *time.Time `json:"started_at"`
}

func pageWorkloads(
	ctx context.Context, scope jobListScope, req *jobListQuery, days int,
	deployments []inference.KthenaServiceResp, token util.JWTMessage,
) ([]JobResp, int64, error) {
	values := make([]workloadOrderRow, 0, len(deployments))
	byID := make(map[string]*inference.KthenaServiceResp, len(deployments))
	for i := range deployments {
		d := &deployments[i]
		status, phase, _ := deploymentStatus(d)
		rank := slices.Index(jobPhaseSortOrder, phase)
		value := workloadOrderRow{ID: d.ID, Name: d.Name, Owner: d.Owner, Queue: d.Queue,
			Status: status, PhaseRank: rank, CreatedAt: d.CreationTimestamp}
		if started, err := time.Parse(time.RFC3339Nano, d.RuntimeStartedAt); err == nil {
			value.StartedAt = &started
		}
		values = append(values, value)
		byID[d.ID] = d
	}
	data, err := json.Marshal(values)
	if err != nil {
		return nil, 0, err
	}
	j := query.Job
	training := applyJobFilters(ctx, scope, req, days)
	total, err := training.Count()
	if err != nil {
		return nil, 0, err
	}
	projection := training.Select(j.ID.As("job_id"), field.NewUnsafeFieldRaw("NULL::text").As("deployment_id"),
		j.Name, j.JobName, query.User.Nickname.As("owner"), query.Account.Nickname.As("queue"), j.JobType,
		j.Status, jobFilterPhaseRank(false).As("phase_rank"),
		j.BilledPointsTotal.As("billed_points"), j.CreationTimestamp.As("created_at"),
		j.RunningTimestamp.As("started_at"), j.CompletedTimestamp.As("completed_at")).UnderlyingDB()
	// Both kinds are ordered together before applying the requested page.
	const union = `SELECT job_id, deployment_id FROM (? UNION ALL
		SELECT NULL::bigint, deployment_id, name, name, owner, queue, 'inference', status, phase_rank,
			NULL::bigint, created_at, started_at, NULL::timestamptz
		FROM jsonb_to_recordset(CAST(? AS jsonb)) AS deployments(deployment_id text, name text,
			owner text, queue text, status text, phase_rank integer, created_at timestamptz, started_at timestamptz)
	) AS workloads ORDER BY `
	var keys []struct {
		JobID        uint
		DeploymentID string
	}
	db := query.Q.DB().WithContext(ctx)
	if err := db.Raw(union+workloadOrder(req.sorts)+" LIMIT ? OFFSET ?",
		projection, string(data), req.PageSize, req.offset()).Scan(&keys).Error; err != nil {
		return nil, 0, err
	}
	jobIDs := make([]uint, 0, len(keys))
	for _, key := range keys {
		if key.DeploymentID == "" {
			jobIDs = append(jobIDs, key.JobID)
		}
	}
	jobs := map[uint]JobResp{}
	if len(jobIDs) != 0 {
		found, err := j.WithContext(ctx).Where(j.ID.In(jobIDs...)).Preload(j.User, j.Account).Find()
		if err != nil {
			return nil, 0, err
		}
		converted := convertJobResp(found)
		for i := range converted {
			jobs[found[i].ID] = converted[i]
		}
	}
	rows := make([]JobResp, 0, len(keys))
	for _, key := range keys {
		if d := byID[key.DeploymentID]; d != nil {
			rows = append(rows, deploymentJobRow(d, token))
		} else if row, ok := jobs[key.JobID]; ok {
			rows = append(rows, row)
		}
	}
	return rows, total + int64(len(values)), nil
}

func workloadOrder(sorts []jobSort) string {
	columns := map[string]string{
		"id": "job_id", "name": "name", "jobName": "job_name", "owner": "owner", "queue": "queue",
		"jobType": "job_type", "status": "status", "billedPointsTotal": "billed_points",
		"createdAt": "created_at", "startedAt": "started_at", "completedAt": "completed_at", jobPhaseFacet: "phase_rank",
	}
	order := make([]string, 0, len(sorts)+1)
	for _, sort := range sorts {
		column := columns[sort.field]
		if sort.field == jobPhaseFacet && sort.descending {
			order = append(order, fmt.Sprintf("CASE WHEN phase_rank = %d THEN 1 ELSE 0 END ASC", len(jobPhaseSortOrder)), "phase_rank DESC")
		} else if sort.descending {
			order = append(order, column+" DESC NULLS LAST")
		} else {
			order = append(order, column+" ASC NULLS LAST")
		}
	}
	return strings.Join(append(order, "deployment_id ASC"), ", ")
}

func addDeploymentFacets(
	facets map[string][]resputil.FacetItem, deployments []inference.KthenaServiceResp, req *jobListQuery, days int,
) {
	since := workloadSince(req, days)
	for _, name := range []string{"job_type", "status", jobPhaseFacet} {
		filter := jobFacetQuery(req, name)
		counts := make(map[string]int64)
		for _, item := range facets[name] {
			counts[item.Value] = item.Count
		}
		for i := range deployments {
			d := &deployments[i]
			if d.ID == "" || !matchDeployment(d, &filter, since) {
				continue
			}
			status, phase, _ := deploymentStatus(d)
			counts[map[string]string{"job_type": deploymentJobType, "status": status, jobPhaseFacet: phase}[name]]++
		}
		items := make([]resputil.FacetItem, 0, len(counts))
		for value, count := range counts {
			items = append(items, resputil.FacetItem{Value: value, Count: count})
		}
		slices.SortFunc(items, func(a, b resputil.FacetItem) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Value, b.Value))
		})
		facets[name] = items
	}
}

func (mgr *VolcanojobMgr) addDeploymentCounts(c *gin.Context, counts *ActiveJobCounts) error {
	deployments, available := mgr.visibleDeployments(c, jobListScope{})
	counts.DeploymentsUnavailable = !available
	activeUsers := map[uint]bool{}
	for i := range deployments {
		d := &deployments[i]
		switch {
		case len(d.AllocatedResources) != 0:
			counts.Running++
			activeUsers[d.UserID] = true
		case d.Phase == string(batch.Pending) || d.Phase == string(model.Prequeue) || d.Phase == "Progressing":
			counts.Waiting++
		}
	}
	if len(activeUsers) == 0 {
		return nil
	}
	userIDs := make([]uint, 0, len(activeUsers))
	for id := range activeUsers {
		userIDs = append(userIDs, id)
	}
	j := query.Job
	both, err := applyJobFilters(c.Request.Context(), jobListScope{}, &jobListQuery{Statuses: []string{string(batch.Running)}}, -1).
		Where(j.UserID.In(userIDs...)).Distinct(j.UserID).Count()
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "count active workload owners failed")
	}
	counts.ActiveUsers += int64(len(userIDs)) - both
	return nil
}
