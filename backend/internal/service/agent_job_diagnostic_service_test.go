//go:build agent

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/internal/bizerr"
)

func newAgentDiagnosticTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newAgentConversationTestDB(t)
	for _, sql := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, nickname TEXT, deleted_at DATETIME)`,
		`CREATE TABLE accounts (id INTEGER PRIMARY KEY, deleted_at DATETIME)`,
		`CREATE TABLE jobs (id INTEGER PRIMARY KEY, user_id INTEGER, account_id INTEGER, job_name TEXT,
		name TEXT, status TEXT, attributes TEXT, resources TEXT, events TEXT, terminated_states TEXT,
		creation_timestamp DATETIME, completed_timestamp DATETIME, deleted_at DATETIME)`,
		`INSERT INTO users(id, name) VALUES(1, 'alice'), (2, 'bob')`,
		`INSERT INTO accounts(id) VALUES(1), (2)`,
	} {
		mustAgentTestNoError(t, db.Exec(sql).Error)
	}
	for index := 1; index <= 10; index++ {
		name := fmt.Sprintf("job-%d", index)
		attributes, err := json.Marshal(&batch.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test"}})
		mustAgentTestNoError(t, err)
		mustAgentTestNoError(t, db.Exec(`INSERT INTO jobs (id, user_id, account_id, job_name, name, status, attributes)
		VALUES (?, 1, 1, ?, ?, 'Pending', ?)`, index, name, name, string(attributes)).Error)
	}
	return db
}

func TestAgentSchedulingFailureIsNotAStateConflict(t *testing.T) {
	db := newAgentDiagnosticTestDB(t)
	kube := fake.NewSimpleClientset()
	kube.PrependReactor("list", "nodes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, bizerr.Internal.K8sServiceError.New("isolated node read failure")
	})
	s := NewAgentJobDiagnosticService(db, kube)
	snapshot, err := s.GetSnapshot(context.Background(), 1, 1, AgentIdentityUser, "job-1")
	mustAgentTestNoError(t, err)
	if snapshot.Scheduling != nil || len(snapshot.Warnings) == 0 {
		t.Fatal("full diagnosis must disclose missing scheduling data")
	}
	_, err = s.GetSchedulingDiagnosis(context.Background(), 1, 1, AgentIdentityUser, "job-1")
	var business *bizerr.BizError
	if !errors.As(err, &business) || business.Code != bizerr.ServiceError.ServiceUnavailable {
		t.Fatalf("expected service unavailable, got %v", err)
	}
	mustAgentTestNoError(t, db.Exec(`UPDATE jobs SET status = 'Running' WHERE id = 1`).Error)
	_, err = s.GetSchedulingDiagnosis(context.Background(), 1, 1, AgentIdentityUser, "job-1")
	if !errors.As(err, &business) || business.Code != bizerr.Conflict.ResourceStatusError {
		t.Fatalf("expected non-waiting conflict, got %v", err)
	}
}

func TestAgentBatchSharesSchedulingReadsAndKeepsAuthorization(t *testing.T) {
	db := newAgentDiagnosticTestDB(t)
	kube := fake.NewSimpleClientset(&v1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker"}})
	names := make([]string, 10)
	for index := range names {
		names[index] = fmt.Sprintf("job-%d", index+1)
	}
	result, err := NewAgentJobDiagnosticService(db, kube).GetSnapshots(context.Background(), 1, 1, AgentIdentityUser, names)
	mustAgentTestNoError(t, err)
	if result.Succeeded != 10 {
		t.Fatalf("unexpected batch: %+v", result)
	}
	nodes, pods := 0, 0
	for _, action := range kube.Actions() {
		if action.GetVerb() == "list" && action.GetResource().Resource == "nodes" {
			nodes++
		}
		if action.GetVerb() == "list" && action.GetResource().Resource == "pods" && action.GetNamespace() == "" {
			pods++
		}
	}
	if nodes != 1 || pods != 1 {
		t.Fatalf("expected one cluster read, got nodes=%d pods=%d", nodes, pods)
	}
	result, err = NewAgentJobDiagnosticService(db, kube).GetSnapshots(context.Background(), 2, 1, AgentIdentityUser, names)
	mustAgentTestNoError(t, err)
	if result.Succeeded != 0 || result.Failed != 10 || result.Results[0].Data != nil {
		t.Fatal("batch authorization leaked another user's diagnosis")
	}
}

func TestAgentSchedulingEventCanHaveMultipleFindings(t *testing.T) {
	findings := buildAgentDiagnosticFindings(&AgentJobDiagnosticSnapshot{Events: []AgentDiagnosticEvent{{
		Reason: "FailedScheduling", Message: "Insufficient GPU, node affinity mismatch, untolerated taint",
	}}})
	if len(findings) != 3 {
		t.Fatalf("expected all three causes, got %+v", findings)
	}
}

func TestBuildAgentDiagnosticFindingsUsesRecordedEvidence(t *testing.T) {
	snapshot := &AgentJobDiagnosticSnapshot{
		Terminations: []AgentDiagnosticTermination{{Reason: "OOMKilled", ExitCode: 137}},
		Events: []AgentDiagnosticEvent{
			{Reason: "FailedScheduling", Message: "0/3 nodes are available: Insufficient nvidia.com/gpu"},
			{Reason: "ErrImagePull", Message: "failed to pull image"},
		},
	}

	findings := buildAgentDiagnosticFindings(snapshot)
	wantCodes := map[string]bool{
		"oom-killed":             false,
		"insufficient-resources": false,
		"image-pull-failed":      false,
	}
	for _, finding := range findings {
		if _, wanted := wantCodes[finding.Code]; wanted {
			wantCodes[finding.Code] = true
		}
		if finding.Code == "oom-killed" &&
			(len(finding.Evidence) != 1 ||
				!strings.Contains(finding.Evidence[0], "Container limit and memory peak are unknown")) {
			t.Errorf("OOM finding must confirm the recorded termination without inferring a limit or peak: %+v", finding)
		}
	}
	for code, found := range wantCodes {
		if !found {
			t.Errorf("missing finding %q in %#v", code, findings)
		}
	}
}

func TestBuildAgentDiagnosticFindingsMarksSchedulingEstimateObserved(t *testing.T) {
	snapshot := &AgentJobDiagnosticSnapshot{
		Scheduling: &AgentSchedulingDiagnosis{
			Tasks: []AgentSchedulingTaskDiagnosis{{
				CompatibleNodes:      2,
				ResourceMatchedNodes: 0,
				ResourceShortages:    map[string]int{"nvidia.com/gpu": 2},
			}},
		},
	}

	findings := buildAgentDiagnosticFindings(snapshot)
	if len(findings) != 1 || findings[0].Code != "estimated-resource-shortage" {
		t.Fatalf("findings = %#v", findings)
	}
	if findings[0].Confidence != "observed" {
		t.Fatalf("confidence = %q, want observed", findings[0].Confidence)
	}
}

func TestBuildAgentDiagnosticFindingsDoesNotTreatExit137AsConfirmedOOM(t *testing.T) {
	findings := buildAgentDiagnosticFindings(&AgentJobDiagnosticSnapshot{
		Terminations: []AgentDiagnosticTermination{{ExitCode: 137}},
	})
	if len(findings) != 1 || findings[0].Code != "sigkill-exit" {
		t.Fatalf("findings = %#v, want one sigkill-exit finding", findings)
	}
	if findings[0].Confidence != "observed" {
		t.Fatalf("confidence = %q, want observed", findings[0].Confidence)
	}
}

func TestIsAgentSchedulingPhase(t *testing.T) {
	for _, phase := range []batch.JobPhase{batch.Pending, batch.JobPhase("Prequeue")} {
		if !isAgentSchedulingPhase(phase) {
			t.Errorf("phase %q should be a scheduling phase", phase)
		}
	}
	if isAgentSchedulingPhase(batch.Running) {
		t.Fatal("running job should not be a scheduling phase")
	}
}
