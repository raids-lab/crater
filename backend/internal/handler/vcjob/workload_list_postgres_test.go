package vcjob

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/raids-lab/crater/internal/service/inference"
	"github.com/raids-lab/crater/internal/util"
)

func TestPostgresDeploymentAndJobPagination(t *testing.T) {
	if os.Getenv("CRATER_PHASE_TEST_DATABASE") != "postgres" {
		t.Skip("requires PostgreSQL 16")
	}
	db := phaseTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	for _, statement := range []string{
		"ALTER TABLE jobs ADD COLUMN billed_points_total bigint, ADD COLUMN running_timestamp timestamptz, ADD COLUMN completed_timestamp timestamptz",
		"INSERT INTO users (id,name,nickname) VALUES (1,'owner','Owner')",
		"INSERT INTO accounts (id,name,nickname) VALUES (1,'public','Public')",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO jobs (id,status,user_id,account_id,job_type,name,job_name,creation_timestamp)
		VALUES (1,'Running',1,1,'custom','training-old','job-old',?), (2,'Pending',1,1,'custom','training-new','job-new',?)`,
		now.Add(-time.Hour), now.Add(time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	deployments := []inference.KthenaServiceResp{
		{ID: "wait", Phase: "Pending", Name: "waiting-deployment", CreationTimestamp: now},
		{ID: "old", Phase: "Ready", Name: "older-deployment", CreationTimestamp: now.AddDate(0, 0, -30)},
	}
	req := jobListQuery{Page: 1, PageSize: 2}
	req.sorts, _ = parseJobSort("-createdAt")
	if !matchDeployment(&deployments[1], &req, workloadSince(&req, allJobsDefaultDays)) {
		t.Fatal("default date range excluded an active deployment")
	}
	for page, expected := range [][]string{{"training-new", "waiting-deployment"}, {"training-old", "older-deployment"}, {}} {
		req.Page = page + 1
		rows, total, err := pageWorkloads(t.Context(), jobListScope{}, &req, allJobsDefaultDays, deployments, util.JWTMessage{})
		if err != nil || total != 4 {
			t.Fatalf("page %d total=%d err=%v", req.Page, total, err)
		}
		actual := make([]string, 0, len(rows))
		for _, row := range rows {
			actual = append(actual, row.Name)
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatalf("page %d = %v, want %v", req.Page, actual, expected)
		}
	}
}
