// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package vcjob

import (
	"context"
	"strings"

	"gorm.io/gen/field"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
)

const (
	//nolint:misspell // Preserve the historical API spelling.
	legacyCancelled     = "Cancelled"
	filterPhaseInit     = "Init" // Nonempty wire encoding of the existing empty job phase.
	filterPhaseStarting = "Starting"
)

func validRawJobStatus(value string) bool {
	switch value {
	case string(model.Prequeue), string(batch.Pending), string(batch.Aborting), string(batch.Aborted),
		string(batch.Running), string(batch.Restarting), string(batch.Completing), string(batch.Completed),
		string(batch.Terminating), string(batch.Terminated), string(batch.Failed), string(model.Deleted),
		string(model.Freed), legacyCancelled:
		return true
	default:
		return false
	}
}

func validJobFilterPhase(value string) bool {
	if value == filterPhaseInit || value == filterPhaseStarting || value == string(scheduling.PodGroupInqueue) {
		return true
	}
	return value != string(model.Prequeue) && value != legacyCancelled && validRawJobStatus(value)
}

// Filter the indexed jobs.status column before deriving the display phase from the PodGroup.
func pendingJobStatuses() []string {
	return []string{"", string(batch.Pending), string(model.Prequeue)}
}

// This is the sole database-stage expression, shared by filtering, facets, and sorting.
// Fixed identifiers are never derived from input; every stage value is bound.
// Keep the existing getJobDisplayPhase semantics, merging legacy Prequeue into Pending.
func jobFilterPhaseExpr() field.Field {
	return field.NewUnsafeFieldRaw(`CASE
 WHEN jobs.status = ? THEN ?
 WHEN jobs.status NOT IN (?, ?) THEN jobs.status
 WHEN COALESCE(jobs.pod_group_phase, '') IN (?, ?) THEN ?
 WHEN COALESCE(jobs.pod_group_phase, '') NOT IN (?, ?) THEN ?
 WHEN jobs.status = ? THEN ?
 ELSE ? END`,
		model.Prequeue, batch.Pending,
		"", batch.Pending,
		scheduling.PodGroupRunning, scheduling.PodGroupCompleted, filterPhaseStarting,
		"", scheduling.PodGroupPending, scheduling.PodGroupInqueue,
		"", filterPhaseInit,
		batch.Pending)
}

// These are sorting priorities only. Classification comes from the same CASE
// used by filtering and facets, including the historical Prequeue alias.
var jobPhaseSortOrder = []string{
	filterPhaseInit, string(batch.Pending), string(scheduling.PodGroupInqueue), filterPhaseStarting,
	string(batch.Running), string(batch.Restarting), string(batch.Completing), string(batch.Aborting), string(batch.Terminating),
	string(batch.Completed), string(batch.Aborted), string(batch.Terminated), string(batch.Failed), string(model.Deleted), string(model.Freed),
}

func jobFilterPhaseRank(descending bool) field.Field {
	args := []any{jobFilterPhaseExpr()}
	for rank, phase := range jobPhaseSortOrder {
		if descending {
			rank = -rank
		}
		args = append(args, phase, rank)
	}
	args = append(args, len(jobPhaseSortOrder)) // Unknown phases stay last in both directions.
	return field.NewUnsafeFieldRaw(
		"CASE ?"+strings.Repeat(" WHEN ? THEN CAST(? AS INTEGER)", len(jobPhaseSortOrder))+" ELSE CAST(? AS INTEGER) END",
		args...,
	)
}

func jobPhaseCountQuery(
	ctx context.Context,
	scope jobListScope,
	request *jobListQuery,
	defaultDays int,
	extraColumns ...field.Expr,
) query.IJobDo {
	columns := []field.Expr{jobFilterPhaseExpr().As("value"), query.Job.ID.Count().As("count")}
	// Group by the output alias so PostgreSQL does not see two CASE expressions
	// with different bind parameter numbers as different grouping expressions.
	return applyJobFilters(ctx, scope, request, defaultDays).
		Select(append(columns, extraColumns...)...).
		Group(field.NewString("", "value"))
}

func scanJobPhaseFacet(ctx context.Context, scope jobListScope, request *jobListQuery, defaultDays int) ([]resputil.FacetItem, error) {
	items := make([]resputil.FacetItem, 0)
	err := jobPhaseCountQuery(ctx, scope, request, defaultDays).
		Order(query.Job.ID.Count().Desc(), field.NewString("", "value").Asc()).
		Scan(&items)
	return items, err
}

type ActiveJobCounts struct {
	DeploymentsUnavailable bool  `json:"deploymentsUnavailable,omitempty"`
	Running                int64 `json:"running"`
	Waiting                int64 `json:"waiting"`
	ActiveUsers            int64 `json:"activeUsers"`
}

func countActiveJobs(ctx context.Context) (ActiveJobCounts, error) {
	request := jobListQuery{
		Statuses: append(pendingJobStatuses(), string(batch.Running)),
	}
	var phases []struct {
		Value      string
		Count      int64
		Submitters int64
	}
	err := jobPhaseCountQuery(ctx, jobListScope{}, &request, -1, query.Job.UserID.Distinct().Count().As("submitters")).
		Scan(&phases)
	if err != nil {
		return ActiveJobCounts{}, err
	}

	var counts ActiveJobCounts
	for _, phase := range phases {
		switch phase.Value {
		case string(batch.Running):
			counts.Running = phase.Count
			counts.ActiveUsers = phase.Submitters
		case filterPhaseInit, string(batch.Pending), string(scheduling.PodGroupInqueue), filterPhaseStarting:
			counts.Waiting += phase.Count
		}
	}
	return counts, nil
}
