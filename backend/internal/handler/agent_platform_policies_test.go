package handler

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/cronjob"
)

func TestAgentCleanupReadsChangesAndPreservesUnknownSchedule(t *testing.T) {
	db := newApprovalOrderTestDB(t, batch.Running)
	if err := db.AutoMigrate(&model.CronJobConfig{}); err != nil {
		t.Fatal(err)
	}
	previous := *query.Q
	query.SetDefault(db)
	t.Cleanup(func() { *query.Q = previous })

	row := &model.CronJobConfig{Name: cleaner.CLEAN_LONG_TIME_RUNNING_JOB, Type: model.CronJobTypeCleanerFunc,
		Status: model.CronJobConfigStatusIdle, Spec: "*/10 * * * *",
		Config: datatypes.JSON(`{"batchDays":5,"interactiveDays":2}`)}
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	mgr := AgentMgr{cronJobs: cronjob.NewCronJobManager(nil, nil, nil, nil, nil, nil)}
	for _, tc := range []struct {
		status model.CronJobConfigStatus
		days   int
	}{
		{model.CronJobConfigStatusIdle, 5},
		{model.CronJobConfigStatusSuspended, 7},
	} {
		if tc.days == 7 {
			row.Status = tc.status
			row.Config = datatypes.JSON(`{"batchDays":7,"interactiveDays":2}`)
			if err := db.Save(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		rules, _, status := mgr.readAgentCleanupRules(t.Context())
		if status != service.AgentEvidenceAvailable || len(rules) != len(agentCleanupRules) {
			t.Fatalf("incorrect rule listing: %v %v", rules, status)
		}
		rule := rules[1]
		if rule["id"] != row.Name || rule["configStatus"] != tc.status || rule["scheduleStatus"] != "unknown" ||
			rule["nextRun"] != nil || rule["parameters"].(gin.H)["batchDays"] != tc.days {
			t.Fatalf("incorrect effective rule: %v", rule)
		}
	}
}

func TestAgentCleanupCandidateChecksLockBeforeThreshold(t *testing.T) {
	now := time.Now()
	start := now.Add(-72 * time.Hour)
	evidence := &service.AgentJobCleanupEvidence{
		Type: model.JobTypeJupyter, Status: string(batch.Running), RunningSince: &start,
		Lock: service.AgentJobLock{Active: true},
	}
	rule := &model.CronJobConfig{Name: cleaner.CLEAN_LONG_TIME_RUNNING_JOB, Status: model.CronJobConfigStatusIdle,
		Config: datatypes.JSON(`{"batchDays":5,"interactiveDays":2}`)}
	if got := checkAgentCleanupRules(evidence, []*model.CronJobConfig{rule}, now)[rule.Name]; got != "protected_by_lock" {
		t.Fatalf("active lock gives %q", got)
	}
	evidence.Lock.Active = false
	if got := checkAgentCleanupRules(evidence, []*model.CronJobConfig{rule}, now)[rule.Name]; got != "runtime_threshold_met" {
		t.Fatalf("elapsed interactive job gives %q", got)
	}
	rule.Name, rule.Config = cleaner.CLEAN_LOW_GPU_USAGE_JOB, datatypes.JSON(`{"timeRange":15,"waitTime":5,"util":10}`)
	mgr := AgentMgr{diagnostics: service.NewAgentJobDiagnosticService(nil, nil)}
	claims := &service.AgentContextClaims{UserID: 1, AccountID: 1, IdentityScope: service.AgentIdentityUser}
	response := mgr.readAgentGPUCleanup(t.Context(), claims, evidence, []*model.CronJobConfig{rule}, now)
	if testingOutput, err := json.Marshal(response); err != nil || !strings.Contains(string(testingOutput), `"status":"unavailable"`) {
		t.Fatalf("missing GPU monitoring produced %s, %v", testingOutput, err)
	}
}
