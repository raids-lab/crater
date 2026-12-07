package vcjob

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gen"
	"gorm.io/gen/field"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/pagination"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

const (
	allJobsDefaultDays  = 7
	userJobsDefaultDays = 30
	jobMaxSearchRunes   = 128
	jobMaxPhaseValues   = 20
)

type jobListScope struct {
	UserID    *uint
	AccountID *uint
}

func selfJobScope(c *gin.Context) jobListScope {
	token := util.GetToken(c)
	return jobListScope{UserID: &token.UserID, AccountID: &token.AccountID}
}

type jobListQuery struct {
	Page                       int      `form:"page,default=1" binding:"min=1"`
	PageSize                   int      `form:"page_size,default=10" binding:"min=1,max=200"`
	Sort                       string   `form:"sort"`
	Search                     string   `form:"search"`
	Days                       *int     `form:"days" binding:"omitempty,eq=-1|gt=0"`
	IncludeDeployments         bool     `form:"include_deployments"`
	IncludeOccupiedDeployments bool     `form:"include_occupied_deployments"`
	IncludeRunning             bool     `form:"include_running"`
	Summary                    string   `form:"summary" binding:"omitempty,oneof=submissions"`
	JobTypes                   []string `form:"job_type" binding:"max=20,dive,required"`
	Statuses                   []string `form:"status" binding:"max=20,dive,required"`
	Phases                     []string `form:"phase" binding:"max=20,dive,required"`
	Node                       *string  `form:"node"`
	sorts                      []jobSort
}

type jobSort struct {
	field      string
	descending bool
}

func bindJobListQuery(c *gin.Context, withSort bool) (jobListQuery, error) {
	var request jobListQuery
	if err := c.ShouldBindQuery(&request); err != nil {
		return jobListQuery{}, bizerr.BadRequest.ParameterError.Wrap(err, "invalid job list query")
	}
	if len(request.Phases) > 0 {
		request.Phases = strings.SplitN(strings.Join(request.Phases, ","), ",", jobMaxPhaseValues+1)
		if len(request.Phases) > jobMaxPhaseValues {
			return jobListQuery{}, bizerr.BadRequest.ParameterError.New("phase accepts at most " + strconv.Itoa(jobMaxPhaseValues) + " values")
		}
	}
	request.Search = strings.TrimSpace(request.Search)
	if utf8.RuneCountInString(request.Search) > jobMaxSearchRunes {
		return jobListQuery{}, bizerr.BadRequest.ParameterError.New("search accepts at most 128 characters")
	}
	if request.Node != nil {
		*request.Node = strings.TrimSpace(*request.Node)
		if *request.Node == "" {
			return jobListQuery{}, bizerr.BadRequest.ParameterError.New("node must not be empty")
		}
	}
	if err := validateJobListEnums(&request); err != nil {
		return jobListQuery{}, err
	}
	if request.Page > int(^uint(0)>>1)/request.PageSize {
		return jobListQuery{}, bizerr.BadRequest.ParameterError.New("page is too large for page_size")
	}
	if withSort {
		sorts, err := parseJobSort(request.Sort)
		if err != nil {
			return jobListQuery{}, err
		}
		request.sorts = sorts
	}
	return request, nil
}

func (request *jobListQuery) offset() int {
	return (request.Page - 1) * request.PageSize
}

func (request *jobListQuery) days(defaultDays int) int {
	if request.Days == nil {
		return defaultDays
	}
	return *request.Days
}

func parseJobSort(raw string) ([]jobSort, error) {
	if raw == "" {
		return []jobSort{{field: "createdAt", descending: true}, {field: "id", descending: true}}, nil
	}
	allowed := map[string]struct{}{
		"id": {}, "name": {}, "jobName": {}, "owner": {}, "queue": {}, "jobType": {},
		"status": {}, "phase": {}, "billedPointsTotal": {}, "createdAt": {},
		"startedAt": {}, "completedAt": {},
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 3 {
		return nil, bizerr.BadRequest.ParameterError.New("sort accepts at most 3 fields")
	}
	seen := make(map[string]struct{}, len(parts)+1)
	sorts := make([]jobSort, 0, len(parts)+1)
	for _, part := range parts {
		descending := strings.HasPrefix(part, "-")
		name := strings.TrimPrefix(part, "-")
		if _, ok := allowed[name]; !ok {
			return nil, bizerr.BadRequest.ParameterError.New("unsupported sort field " + strconv.Quote(name))
		}
		if _, ok := seen[name]; ok {
			return nil, bizerr.BadRequest.ParameterError.New("duplicate sort field " + strconv.Quote(name))
		}
		seen[name] = struct{}{}
		sorts = append(sorts, jobSort{field: name, descending: descending})
	}
	if _, phaseSort := seen["phase"]; phaseSort {
		if _, explicitCreatedAt := seen["createdAt"]; !explicitCreatedAt {
			sorts = append(sorts, jobSort{field: "createdAt", descending: true})
		}
	}
	if _, explicitID := seen["id"]; !explicitID {
		sorts = append(sorts, jobSort{field: "id", descending: true})
	}
	return sorts, nil
}

func validateJobListEnums(request *jobListQuery) error {
	for _, value := range request.JobTypes {
		switch value {
		case "jupyter", "webide", "pytorch", "tensorflow", "kuberay", "deepspeed", "openmpi", "custom", "inference":
		default:
			return bizerr.BadRequest.ParameterError.New("unsupported job_type " + strconv.Quote(value))
		}
	}
	for _, value := range request.Statuses {
		if !validRawJobStatus(value) {
			return bizerr.BadRequest.ParameterError.New("unsupported status " + strconv.Quote(value))
		}
	}
	for _, value := range request.Phases {
		if !validJobFilterPhase(value) {
			return bizerr.BadRequest.ParameterError.New("unsupported phase " + strconv.Quote(value))
		}
	}
	return nil
}

func findJobs(
	ctx context.Context,
	scope jobListScope,
	request *jobListQuery,
	defaultDays int,
) ([]*model.Job, int64, error) {
	q := applyJobFilters(ctx, scope, request, defaultDays).
		Preload(query.Job.User).
		Preload(query.Job.Account)
	fields := jobSortFields()
	for _, sort := range request.sorts {
		if sort.field == "phase" {
			q = q.Order(jobFilterPhaseRank(sort.descending).Asc())
			continue
		}
		expression := fields[sort.field]
		if sort.descending {
			q = q.Order(expression.Desc())
		} else {
			q = q.Order(expression.Asc())
		}
	}
	return pagination.FindPage(q, request.offset(), request.PageSize)
}

func applyJobFilters(
	ctx context.Context,
	scope jobListScope,
	request *jobListQuery,
	defaultDays int,
) query.IJobDo {
	j := query.Job
	u := query.User
	a := query.Account
	q := j.WithContext(ctx).
		Select(j.ALL).
		Where(j.JobType.Neq(string(model.JobTypeTensorboard))).
		LeftJoin(u, j.UserID.EqCol(u.ID)).
		LeftJoin(a, j.AccountID.EqCol(a.ID))

	if scope.UserID != nil {
		q = q.Where(j.UserID.Eq(*scope.UserID))
	}
	if scope.AccountID != nil {
		q = q.Where(j.AccountID.Eq(*scope.AccountID))
	}
	if days := request.days(defaultDays); days != -1 {
		withinRange := j.CreationTimestamp.Gte(time.Now().AddDate(0, 0, -days))
		if request.IncludeRunning {
			withinRange = field.Or(withinRange, j.Status.Eq("Running"))
		}
		q = q.Where(withinRange)
	}
	if len(request.JobTypes) > 0 {
		q = q.Where(j.JobType.In(request.JobTypes...))
	}
	if len(request.Statuses) > 0 {
		q = q.Where(j.Status.In(request.Statuses...))
	}
	if len(request.Phases) > 0 {
		values := make([]driver.Valuer, len(request.Phases))
		for i, phase := range request.Phases {
			values[i] = sql.NullString{String: phase, Valid: true}
		}
		q = q.Where(jobFilterPhaseExpr().In(values...))
	}
	if request.Node != nil {
		q = q.Where(gen.Cond(datatypes.JSONArrayQuery("nodes").Contains(*request.Node))...)
	}
	if request.Search != "" {
		pattern := util.ContainsPattern(request.Search)
		q = q.Where(field.Or(
			j.Name.Lower().Like(pattern),
			j.JobName.Lower().Like(pattern),
			j.Queue.Lower().Like(pattern),
			u.Name.Lower().Like(pattern),
			u.Nickname.Lower().Like(pattern),
			a.Name.Lower().Like(pattern),
			a.Nickname.Lower().Like(pattern),
		))
	}
	return q
}

func jobSortFields() map[string]field.OrderExpr {
	j := query.Job
	return map[string]field.OrderExpr{
		"id":                j.ID,
		"name":              j.Name,
		"jobName":           j.JobName,
		"owner":             query.User.Nickname,
		"queue":             query.Account.Nickname,
		"jobType":           j.JobType,
		"status":            j.Status,
		"billedPointsTotal": j.BilledPointsTotal,
		"createdAt":         j.CreationTimestamp,
		"startedAt":         j.RunningTimestamp,
		"completedAt":       j.CompletedTimestamp,
	}
}

func findJobFacets(
	ctx context.Context,
	scope jobListScope,
	request *jobListQuery,
	defaultDays int,
	includeOverview bool,
) (map[string][]resputil.FacetItem, error) {
	typeRequest := jobFacetQuery(request, "job_type")
	types, err := scanJobStringFacet(ctx, scope, &typeRequest, defaultDays, &query.Job.JobType)
	if err != nil {
		return nil, err
	}
	statusRequest := jobFacetQuery(request, "status")
	statuses, err := scanJobStringFacet(ctx, scope, &statusRequest, defaultDays, &query.Job.Status)
	if err != nil {
		return nil, err
	}
	phaseRequest := jobFacetQuery(request, "phase")
	phases, err := scanJobPhaseFacet(ctx, scope, &phaseRequest, defaultDays)
	if err != nil {
		return nil, err
	}
	result := map[string][]resputil.FacetItem{
		"job_type": types,
		"status":   statuses,
		"phase":    phases,
	}
	if !includeOverview {
		return result, nil
	}
	if request.Summary == "submissions" {
		result["submitter"], err = scanJobSubmitterFacet(ctx, scope, request, defaultDays)
		return result, err
	}
	// Running-only summaries still honor the requested status and phase filters.
	result["owner"], err = scanJobStringFacet(
		ctx, scope, request, defaultDays, &query.User.Nickname, query.Job.Status.Eq("Running"),
	)
	if err != nil {
		return nil, err
	}
	result["gpu_resource"], err = scanJobGPUResourceFacet(ctx, scope, request, defaultDays)
	return result, err
}

func jobFacetQuery(source *jobListQuery, facet string) jobListQuery {
	request := *source
	switch facet {
	case "job_type":
		request.JobTypes = nil
	case "status":
		request.Statuses = nil
	case "phase":
		request.Phases = nil
	}
	return request
}

func scanJobStringFacet(
	ctx context.Context,
	scope jobListScope,
	request *jobListQuery,
	defaultDays int,
	group *field.String,
	conditions ...gen.Condition,
) ([]resputil.FacetItem, error) {
	rows := make([]struct {
		Value string
		Count int64
	}, 0)
	err := applyJobFilters(ctx, scope, request, defaultDays).
		Where(conditions...).
		Select(group.As("value"), query.Job.ID.Count().As("count")).
		Group(group).
		Order(query.Job.ID.Count().Desc(), group.Asc()).
		Scan(&rows)
	if err != nil {
		return nil, err
	}
	items := make([]resputil.FacetItem, len(rows))
	for index, row := range rows {
		items[index] = resputil.FacetItem{Value: row.Value, Count: row.Count}
	}
	return items, nil
}

func scanJobSubmitterFacet(
	ctx context.Context,
	scope jobListScope,
	request *jobListQuery,
	defaultDays int,
) ([]resputil.FacetItem, error) {
	j, u := query.Job, query.User
	rows := make([]struct {
		UserID   uint
		Username string
		Nickname string
		Count    int64
	}, 0)
	err := applyJobFilters(ctx, scope, request, defaultDays).
		Select(j.UserID, u.Name.As("username"), u.Nickname, j.ID.Count().As("count")).
		Group(j.UserID, u.Name, u.Nickname).
		Order(j.ID.Count().Desc(), j.UserID.Asc()).
		Scan(&rows)
	if err != nil {
		return nil, err
	}
	items := make([]resputil.FacetItem, len(rows))
	for i, row := range rows {
		items[i] = resputil.FacetItem{
			Value: strconv.FormatUint(uint64(row.UserID), 10),
			Label: cmp.Or(row.Nickname, row.Username),
			Count: row.Count,
		}
	}
	return items, nil
}

func scanJobGPUResourceFacet(
	ctx context.Context,
	scope jobListScope,
	request *jobListQuery,
	defaultDays int,
) ([]resputil.FacetItem, error) {
	items := make([]resputil.FacetItem, 0)
	err := applyJobFilters(ctx, scope, request, defaultDays).
		Where(query.Job.Status.Eq("Running")).
		UnderlyingDB().
		Joins("CROSS JOIN LATERAL jsonb_each_text(jobs.resources) AS resource(key, value)").
		Where("resource.key LIKE ?", "nvidia.com/%").
		Select("regexp_replace(resource.key, '^nvidia.com/', '') AS value, " +
			"SUM(CASE WHEN resource.value ~ '^[0-9]+$' THEN resource.value::bigint ELSE 0 END) AS count").
		Group("resource.key").
		Order("count DESC, resource.key ASC").
		Scan(&items).Error
	return items, err
}
