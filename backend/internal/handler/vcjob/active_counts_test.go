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
	"strings"
	"testing"

	. "github.com/smartystreets/goconvey/convey"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/utils/tests"

	"github.com/raids-lab/crater/dao/query"
)

type capturedStatement struct {
	sql  string
	vars []any
}

// Routes the global query to a dry-run DummyDialector and records each built statement instead of executing it.
func captureJobStatements(t *testing.T) *[]capturedStatement {
	t.Helper()
	db, err := gorm.Open(tests.DummyDialector{}, &gorm.Config{DryRun: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	statements := make([]capturedStatement, 0)
	record := func(tx *gorm.DB) {
		statements = append(statements, capturedStatement{
			sql:  strings.ReplaceAll(tx.Statement.SQL.String(), "`", ""),
			vars: append([]any(nil), tx.Statement.Vars...),
		})
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_query", record); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:capture_row", record); err != nil {
		t.Fatal(err)
	}
	if query.Job != nil {
		previous := query.Job.WithContext(t.Context()).UnderlyingDB()
		t.Cleanup(func() { query.SetDefault(previous) })
	}
	query.SetDefault(db)
	return &statements
}

func TestSummarizeActiveJobs(t *testing.T) {
	Convey("summarizeActiveJobs", t, func() {
		Convey("counts every phase that has not started running as waiting", func() {
			counts := summarizeActiveJobs([]activeJobPhaseCount{
				{Value: filterPhaseInit, Count: 1, Submitters: 1},
				{Value: "Pending", Count: 2, Submitters: 1},
				{Value: "Inqueue", Count: 3, Submitters: 2},
				{Value: filterPhaseStarting, Count: 4, Submitters: 3},
				{Value: "Running", Count: 5, Submitters: 2},
				{Value: "Completed", Count: 9, Submitters: 9},
			})
			So(counts, ShouldResemble, ActiveJobCounts{Running: 5, Waiting: 10, ActiveUsers: 2})
		})

		Convey("returns zeros when nothing is active", func() {
			So(summarizeActiveJobs(nil), ShouldResemble, ActiveJobCounts{})
		})
	})
}

func TestCountActiveJobsScope(t *testing.T) {
	Convey("countActiveJobs", t, func() {
		statements := captureJobStatements(t)

		Convey("limits the account scope to the active account", func() {
			accountID := uint(42)
			_, _ = countActiveJobs(t.Context(), jobListScope{AccountID: &accountID})
			So(*statements, ShouldHaveLength, 1)
			So((*statements)[0].sql, ShouldContainSubstring, "jobs.account_id = ?")
			So((*statements)[0].vars, ShouldContain, accountID)
		})

		Convey("counts the whole cluster without an account filter", func() {
			_, _ = countActiveJobs(t.Context(), jobListScope{})
			So(*statements, ShouldHaveLength, 1)
			So((*statements)[0].sql, ShouldNotContainSubstring, "jobs.account_id = ?")
		})
	})
}

func TestIncludeActiveJobs(t *testing.T) {
	Convey("applyJobFilters with a submission range", t, func() {
		statements := captureJobStatements(t)
		days := 7

		Convey("also keeps running and waiting jobs submitted earlier", func() {
			request := jobListQuery{Days: &days, IncludeActive: true}
			_, err := applyJobFilters(t.Context(), jobListScope{}, &request, allJobsDefaultDays).Find()
			So(err, ShouldBeNil)
			So(*statements, ShouldHaveLength, 1)
			So((*statements)[0].sql, ShouldContainSubstring, "jobs.creation_timestamp >= ? OR jobs.status IN (?,?,?,?)")
			for _, status := range activeJobStatuses() {
				So((*statements)[0].vars, ShouldContain, status)
			}
		})

		Convey("keeps only the submission range by default", func() {
			request := jobListQuery{Days: &days}
			_, err := applyJobFilters(t.Context(), jobListScope{}, &request, allJobsDefaultDays).Find()
			So(err, ShouldBeNil)
			So(*statements, ShouldHaveLength, 1)
			So((*statements)[0].sql, ShouldContainSubstring, "jobs.creation_timestamp >= ?")
			So((*statements)[0].sql, ShouldNotContainSubstring, "jobs.status IN")
		})

		Convey("limits the list query to the active account when account scoped", func() {
			accountID := uint(42)
			request := jobListQuery{Days: &days, IncludeActive: true}
			_, err := applyJobFilters(t.Context(), jobListScope{AccountID: &accountID}, &request, allJobsDefaultDays).Find()
			So(err, ShouldBeNil)
			So(*statements, ShouldHaveLength, 1)
			So((*statements)[0].sql, ShouldContainSubstring, "jobs.account_id = ?")
			So((*statements)[0].vars, ShouldContain, accountID)
		})
	})
}
