//go:build agent

package service

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

func newAgentAuditTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newAgentConversationTestDB(t)
	mustAgentTestNoError(t, db.AutoMigrate(&model.Account{}))
	return db
}

func TestAdminAgentAuditMeasuresEvidenceRatherThanSDKOutputState(t *testing.T) {
	t.Parallel()
	message := model.AgentMessage{Role: agentRoleAssistant, Parts: []byte(`[
		{"type":"tool-get_job_logs","state":"output-available","input":{"key":"test-secret"},
			"output":{"executionStatus":"failed","reason":"test-secret"}},
		{"type":"tool-get_resource_prices","state":"output-available","output":{"executionStatus":"skipped"}},
		{"type":"tool-get_account_queue","state":"output-available","output":{"executionStatus":"executed","dataAvailability":"complete"}},
		{"type":"tool-find_job_by_pod","state":"output-available","output":{"executionStatus":"executed","dataAvailability":"complete"}},
		{"type":"tool-get_job_detail","state":"output-available","output":{"executionStatus":"executed","dataAvailability":"partial","data":"test-secret"}},
		{"type":"tool-get_node_health","state":"output-available","output":{"executionStatus":"executed","dataAvailability":"unavailable"}},
		{"type":"tool-list_images","state":"output-available","output":{"executionStatus":"reused","dataAvailability":"partial"}},
		{"type":"tool-list_models","state":"output-available","output":{"executionStatus":"reused","dataAvailability":"complete"}},
		{"type":"tool-list_datasets","state":"output-available","output":{"executionStatus":"reused","dataAvailability":"unavailable"}},
		{"type":"tool-list_nodes","state":"output-available","output":[]},
		{"type":"tool-get_node_capacity","state":"output-available","output":{"executionStatus":"executed","dataAvailability":"test-secret"}},
		{"type":"tool-get_job_diagnostic_snapshots","state":"output-available","output":{"status":"partial-error","succeeded":1,"failed":1}},
		{"type":"tool-get_job_diagnostic_snapshots","state":"output-available","output":{"status":"partial-error","succeeded":0,"failed":2}},
		{"type":"tool-list_nodes","state":"output-available"},
		{"type":"tool-list_nodes","state":"output-available","output":null},
		{"type":"tool-list_nodes","state":"output-available","output":{"truncated":true,"notice":"test-secret"}}
	]`)}
	audit := summarizeAuditMessage(&message, nil, nil, nil, nil)
	want := []AdminAgentAuditTool{
		{Name: "get_job_logs", Status: auditToolError},
		{Name: "get_resource_prices", Status: "skipped"},
		{Name: "get_account_queue", Status: "success"},
		{Name: "find_job_by_pod", Status: "success"},
		{Name: "get_job_detail", Status: "partial"},
		{Name: "get_node_health", Status: "unavailable"},
		{Name: "list_images", Status: "partial", Reused: true},
		{Name: "list_models", Status: "success", Reused: true},
		{Name: "list_datasets", Status: "unavailable", Reused: true},
		{Name: "list_nodes", Status: "success"},
		{Name: "get_node_capacity", Status: auditUnknown},
		{Name: "get_job_diagnostic_snapshots", Status: "partial"},
		{Name: "get_job_diagnostic_snapshots", Status: auditToolError},
		{Name: "list_nodes", Status: "unavailable"},
		{Name: "list_nodes", Status: "unavailable"},
		{Name: "list_nodes", Status: "unavailable"},
	}
	mustAgentTestLength(t, len(audit.Tools), len(want))
	for i := range want {
		assertAdminAuditTool(t, audit.Tools[i], want[i])
	}
	encoded, err := json.Marshal(audit)
	mustAgentTestNoError(t, err)
	if strings.Contains(string(encoded), "test-secret") {
		t.Fatal("audit exposed raw tool diagnostics")
	}
}

func TestAdminAgentAuditShowsPublicConfirmationSummary(t *testing.T) {
	t.Parallel()
	message := model.AgentMessage{Role: agentRoleAssistant, Parts: []byte(`[
		{"type":"tool-get_job_logs","input":{"reason":"test-secret"}},
		{"type":"tool-navigate_to_page","state":"input-available","input":{"reason":"Prepare the cloned configuration"}},
		{"type":"tool-propose_form_patch","input":{"summary":"Set CPU to two cores","patches":[{"value":"test-secret"}]}}
	]`)}
	audit := summarizeAuditMessage(&message, nil, nil, nil, nil)
	mustAgentTestEqual(t, audit.Text, "")
	mustAgentTestEqual(t, audit.ActionSummary, "Prepare the cloned configuration")
	raw, err := json.Marshal(audit)
	mustAgentTestNoError(t, err)
	if strings.Contains(string(raw), "test-secret") {
		t.Fatal("audit exposed raw tool parameters")
	}
}

//go:embed testdata/agent_audit_tool_results.json
var auditToolResultFixtures []byte

func TestAdminAgentAuditClassifiesToolEvidence(t *testing.T) {
	t.Parallel()
	var fixtures []struct {
		Name   string
		Output json.RawMessage
		Status string
		Reused bool
	}
	mustAgentTestNoError(t, json.Unmarshal(auditToolResultFixtures, &fixtures))
	for _, fixture := range fixtures {
		t.Run(fixture.Name, func(t *testing.T) {
			parts, err := json.Marshal([]map[string]any{{
				"type":   "tool-list_nodes",
				"state":  agentToolStateAvailable,
				"output": fixture.Output,
			}})
			mustAgentTestNoError(t, err)
			message := model.AgentMessage{Role: agentRoleAssistant, Parts: parts}
			audit := summarizeAuditMessage(&message, nil, nil, nil, nil)
			mustAgentTestLength(t, len(audit.Tools), 1)
			assertAdminAuditTool(t, audit.Tools[0], AdminAgentAuditTool{
				Name: "list_nodes", Status: fixture.Status, Reused: fixture.Reused,
			})
			encoded, err := json.Marshal(audit)
			mustAgentTestNoError(t, err)
			if strings.Contains(string(encoded), "test-secret") {
				t.Fatal("audit exposed raw tool evidence")
			}
		})
	}
}

func TestAdminAgentAuditPreservesRunsAndRedactsDiagnostics(t *testing.T) {
	t.Parallel()
	db := newAgentAuditTestDB(t)
	s := NewAgentConversationService(db)
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)
	conversationID, otherID := uuid.NewString(), uuid.NewString()
	accounts := []model.Account{
		{Name: "first-account", Nickname: "First account", Space: "/first"},
		{Name: "second-account", Nickname: "Second account", Space: "/second"},
		{Name: "deleted-account", Nickname: "Deleted account", Space: "/deleted"},
	}
	mustAgentTestNoError(t, db.Create(&accounts).Error)
	mustAgentTestNoError(t, db.Delete(&accounts[2]).Error)
	mustAgentTestNoError(t, db.Create(&[]model.AgentConversation{
		{ID: conversationID, UserID: 1, IdentityScope: string(AgentIdentityUser)},
		{ID: otherID, UserID: 2, IdentityScope: string(AgentIdentityUser)},
	}).Error)
	runs := []model.AgentRun{
		{ID: "failed", ConversationID: conversationID, TriggerMessageID: "question", Status: AgentRunStatusFailed,
			AccountID: accounts[0].ID, StartedAt: now, FinishedAt: &now,
			ErrorMessage: "context deadline exceeded for https://runtime.internal.invalid Bearer test-secret"},
		{ID: "completed", ConversationID: conversationID, TriggerMessageID: "question", Status: AgentRunStatusCompleted,
			AccountID: accounts[1].ID, StartedAt: now.Add(time.Second), Context: []byte(`{"internal":"test-secret"}`)},
		{ID: "canceled", ConversationID: conversationID, TriggerMessageID: "old-question", Status: AgentRunStatusCanceled,
			AccountID: accounts[2].ID, StartedAt: now.Add(2 * time.Second), ErrorMessage: "test-secret"},
		{ID: "running", ConversationID: conversationID, TriggerMessageID: "next-question", Status: AgentRunStatusRunning,
			StartedAt: now.Add(3 * time.Second)},
		{ID: "other", ConversationID: otherID, TriggerMessageID: "question", Status: AgentRunStatusFailed, StartedAt: now},
	}
	mustAgentTestNoError(t, db.Create(&runs).Error)
	mustAgentTestNoError(t, db.Create(&[]model.AgentMessage{
		{ID: "old-question", ConversationID: conversationID, Sequence: 1, Role: agentRoleUser, SupersededAt: &now,
			Parts: []byte(`[{"type":"text","text":"superseded-text"}]`)},
		{ID: "question", ConversationID: conversationID, Sequence: 2, Role: agentRoleUser,
			Parts: []byte(`[{"type":"text","text":"有哪些节点？"}]`)},
		{ID: "answer", ConversationID: conversationID, Sequence: 3, Role: agentRoleAssistant, RunID: &runs[1].ID,
			Parts: []byte(`[
				{"type":"tool-list_nodes","state":"output-available","output":{"node":"runtime.internal.invalid"}},
				{"type":"tool-get_cluster_capacity","state":"output-available","output":{"status":"partial-error","error":"test-secret"}},
				{"type":"tool-private-tool-name","state":"output-error","errorText":"test-secret","input":{"key":"test-secret"}},
				{"type":"text","text":"查询完成。"}
			]`), Metadata: []byte(`{"credential":"test-secret"}`)},
		{ID: "legacy", ConversationID: conversationID, Sequence: 4, Role: agentRoleAssistant,
			Parts: []byte(`[{"type":"tool-navigate_to_page","state":"input-available"},{"type":"text","text":"历史消息"}]`)},
		{ID: "next-question", ConversationID: conversationID, Sequence: 5, Role: agentRoleUser, Parts: []byte(`[]`)},
		{ID: "legacy-internal-message", ConversationID: conversationID, Sequence: 6, Role: "system",
			Parts: []byte(`[{"type":"text","text":"internal-system-instruction"}]`)},
		{ID: "other-message", ConversationID: otherID, Sequence: 1, Role: agentRoleAssistant,
			Parts: []byte(`[{"type":"text","text":"other-conversation-data"}]`)},
	}).Error)

	detail, err := s.GetAuditForAdmin(ctx, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(detail.Runs), 4)
	mustAgentTestLength(t, len(detail.Messages), 4)
	mustAgentTestEqual(t, detail.Runs[0].Status, AgentRunStatusFailed)
	mustAgentTestEqual(t, detail.Runs[0].AccountNickname, accounts[0].Nickname)
	mustAgentTestEqual(t, detail.Runs[0].FailureReason, "timeout")
	if run := detail.Runs[0]; run.StartedAt != now.UnixMilli() || run.FinishedAt == nil || *run.FinishedAt != now.UnixMilli() {
		t.Fatalf("failed run lost its timestamps: %+v", run)
	}
	mustAgentTestLength(t, len(detail.Runs[0].Tools), 0)
	mustAgentTestEqual(t, detail.Runs[0].TriggerMessageID, detail.Runs[1].TriggerMessageID)
	mustAgentTestEqual(t, detail.Runs[1].Status, AgentRunStatusCompleted)
	mustAgentTestEqual(t, detail.Runs[1].AccountName, accounts[1].Name)
	mustAgentTestLength(t, len(detail.Runs[1].Tools), 3)
	assertAdminAuditTool(t, detail.Runs[1].Tools[0], AdminAgentAuditTool{Name: "list_nodes", Status: "success"})
	assertAdminAuditTool(t, detail.Runs[1].Tools[1], AdminAgentAuditTool{Name: "get_cluster_capacity", Status: auditToolError})
	assertAdminAuditTool(t, detail.Runs[1].Tools[2], AdminAgentAuditTool{Name: "unknown", Status: auditToolError})
	mustAgentTestEqual(t, detail.Runs[2].Status, AgentRunStatusCanceled)
	mustAgentTestEqual(t, detail.Runs[2].TriggerMessageID, "old-question")
	mustAgentTestEqual(t, detail.Runs[2].AccountName, "")
	mustAgentTestEqual(t, detail.Runs[2].FailureReason, "")
	mustAgentTestEqual(t, detail.Runs[3].Status, AgentRunStatusRunning)
	for index, want := range []uint{accounts[0].ID, accounts[1].ID, accounts[2].ID, 0} {
		if got := detail.Runs[index].AccountID; got != want {
			t.Errorf("run %d account ID = %d, want %d", index, got, want)
		}
	}
	if !detail.Runs[2].Superseded {
		t.Error("execution triggered by an edited question was not marked superseded")
	}
	if detail.Runs[3].FinishedAt != nil {
		t.Fatalf("running execution has finish time: %+v", detail.Runs[3])
	}
	mustAgentTestEqual(t, detail.Messages[1].Text, "查询完成。")
	mustAgentTestEqual(t, detail.Messages[1].RunID, detail.Runs[1].ID)
	mustAgentTestEqual(t, detail.Messages[2].Text, "历史消息")
	mustAgentTestEqual(t, detail.Messages[2].RunID, "")
	mustAgentTestLength(t, len(detail.Messages[2].Tools), 1)
	assertAdminAuditTool(t, detail.Messages[2].Tools[0], AdminAgentAuditTool{Name: "navigate_to_page", Status: "awaitingConfirmation"})

	body, err := json.Marshal(detail)
	mustAgentTestNoError(t, err)
	for _, unwanted := range []string{
		"runtime.internal.invalid", "test-secret", "private-tool-name", "superseded-text", "other-conversation-data",
		"internal-system-instruction",
	} {
		if strings.Contains(string(body), unwanted) {
			t.Errorf("audit response leaked %q", unwanted)
		}
	}

	mustAgentTestNoError(t, db.Delete(&model.AgentConversation{ID: conversationID}).Error)
	_, err = s.GetAuditForAdmin(ctx, conversationID)
	mustAgentTestError(t, err)
}

func TestAdminAgentAuditLeavesLegacyProposalsUnattributed(t *testing.T) {
	t.Parallel()
	runs := []auditRunRecord{
		{AgentRun: model.AgentRun{ID: "chat", Status: AgentRunStatusCompleted, TriggerMessageID: "question"}},
		{AgentRun: model.AgentRun{ID: "retry", Status: AgentRunStatusCompleted, TriggerMessageID: "answer", TriggerToolCallID: "navigate"}},
	}
	now := time.Now()
	messages := []model.AgentMessage{
		{ID: "answer", Role: agentRoleAssistant, RunID: &runs[0].ID, Parts: []byte(`[
			{"type":"tool-navigate_to_page","toolCallId":"navigate","state":"output-available",
				"output":{"status":"accepted","assistanceStatus":"proposed","runId":"retry"}},
			{"type":"tool-propose_form_patch","state":"input-available","input":{"sourceToolCallId":"navigate"}}
		]`)},
		{ID: "old-answer", Role: agentRoleAssistant, SupersededAt: &now, Parts: []byte(`[
			{"type":"tool-propose_form_patch","state":"output-available","input":{"sourceToolCallId":"navigate"},
				"output":{"status":"superseded"}}
		]`)},
	}
	detail := buildAdminAgentAudit(runs, messages, now)
	mustAgentTestLength(t, len(detail.Runs[0].Tools), 1)
	mustAgentTestLength(t, len(detail.Runs[1].Tools), 0)
	mustAgentTestLength(t, len(detail.Messages), 1)
	mustAgentTestLength(t, len(detail.Messages[0].Tools), 1)
	assertAdminAuditTool(t, detail.Messages[0].Tools[0], AdminAgentAuditTool{Name: "propose_form_patch", Status: "awaitingConfirmation"})
	mustAgentTestLength(t, len(detail.UnattributedTools), 1)
	assertAdminAuditTool(t, detail.UnattributedTools[0], AdminAgentAuditTool{Name: "propose_form_patch", Status: auditToolSuperseded})
}

func TestAdminAgentAuditKeepsProposalRunsAcrossRetries(t *testing.T) {
	type proposalOutcome struct{ id, status string }
	for _, priorProposal := range []struct {
		name          string
		output        string
		expectedState string
		reopen        bool
	}{
		{name: "rejected", output: `{"status":"rejected"}`, expectedState: AgentRunStatusCanceled},
		{name: "applied before reopening", output: `{"status":"accepted","changedPaths":["name"]}`, expectedState: "success", reopen: true},
		{name: "replaced", expectedState: auditToolSuperseded, reopen: true},
	} {
		t.Run(priorProposal.name, func(t *testing.T) {
			s := NewAgentConversationService(newAgentAuditTestDB(t))
			id, scope := prepareAgentActionFixture(t, s)
			ctx := t.Context()
			answer := saveAgentActionTest(t, s, id, "first", scope,
				`{"status":"accepted","path":"/portal/jobs/new/jupyter-job","assistanceStatus":"options-error"}`)
			detail, err := s.GetAuditForAdmin(ctx, id)
			mustAgentTestNoError(t, err)
			mustAgentTestLength(t, len(detail.Runs), 1)
			assertAuditNavigationSucceeded(t, &detail.Runs[0], agentActionOptionsError)

			failed, err := s.PrepareRun(ctx, 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
			mustAgentTestNoError(t, err)
			mustAgentTestNoError(t, s.CompleteRun(ctx, 1, AgentIdentityUser, failed.RunID, AgentRunCompletion{
				Status: AgentRunStatusFailed, ErrorMessage: "context deadline exceeded",
			}))
			detail, err = s.GetAuditForAdmin(ctx, id)
			mustAgentTestNoError(t, err)
			mustAgentTestLength(t, len(detail.Runs), 2)
			assertAuditNavigationSucceeded(t, &detail.Runs[0], "")
			if run := detail.Runs[1]; run.ID != failed.RunID || !run.FormAssistance ||
				run.Status != AgentRunStatusFailed || run.FailureReason != "timeout" || len(run.Tools) != 0 {
				t.Fatalf("unexpected failed assistance run: %+v", run)
			}

			firstID := persistAuditTestProposal(t, s, id, answer, scope, "proposal-a")
			if priorProposal.output != "" {
				saveAgentActionTest(t, s, id, "proposal-a", scope, priorProposal.output)
			}
			wantProposals := []proposalOutcome{{id: firstID, status: priorProposal.expectedState}}
			if priorProposal.reopen {
				scope.PageContext.Form.InstanceID = uuid.NewString()
				secondID := persistAuditTestProposal(t, s, id, answer, scope, "proposal-b")
				wantProposals = append(wantProposals, proposalOutcome{id: secondID, status: "awaitingConfirmation"})
			}
			detail, err = s.GetAuditForAdmin(ctx, id)
			mustAgentTestNoError(t, err)
			mustAgentTestLength(t, len(detail.Runs), 2+len(wantProposals))
			assertAuditNavigationSucceeded(t, &detail.Runs[0], "")
			for index, want := range wantProposals {
				run := detail.Runs[index+2]
				if run.ID != want.id || !run.FormAssistance || run.Status != AgentRunStatusCompleted {
					t.Fatalf("unexpected completed assistance run: %+v", run)
				}
				mustAgentTestLength(t, len(run.Tools), 1)
				assertAdminAuditTool(t, run.Tools[0], AdminAgentAuditTool{Name: "propose_form_patch", Status: want.status})
			}
			mustAgentTestLength(t, len(detail.Messages[1].Tools), 0)
			mustAgentTestLength(t, len(detail.UnattributedTools), 0)
		})
	}
}

func TestAdminAgentAuditFormPreparationRetries(t *testing.T) {
	testAdminAgentAuditFormPreparationRetries(t, func(t *testing.T) *AgentConversationService {
		return NewAgentConversationService(newAgentAuditTestDB(t))
	})
}

func testAdminAgentAuditFormPreparationRetries(t *testing.T, serviceFor func(*testing.T) *AgentConversationService) {
	t.Helper()
	const optionError = `{"status":"accepted","path":"/portal/jobs/new/jupyter-job","assistanceStatus":"options-error"}`
	for _, tc := range []struct {
		name, statusA, preparation, output string
		completeB                          bool
	}{
		{"failed A, retry error, then B", AgentRunStatusFailed, agentActionOptionsError, optionError, true},
		{"canceled A, retry error", AgentRunStatusCanceled, agentActionOptionsError, optionError, false},
		{"failed A, skip preparation", AgentRunStatusFailed, agentActionSkipped,
			`{"status":"accepted","path":"/portal/jobs/new/jupyter-job","assistanceStatus":"skipped"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := serviceFor(t)
			id, scope := prepareAgentActionFixture(t, s)
			ctx := t.Context()
			answer := saveAgentActionTest(t, s, id, scope.ToolCallID, scope, optionError)
			readAudit := func(count int, preparation string) *AdminAgentAuditDetail {
				t.Helper()
				detail, err := s.GetAuditForAdmin(ctx, id)
				mustAgentTestNoError(t, err)
				mustAgentTestLength(t, len(detail.Runs), count)
				assertAuditNavigationSucceeded(t, &detail.Runs[0], preparation)
				return detail
			}
			readAudit(1, agentActionOptionsError)

			runA, err := s.PrepareRun(ctx, 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
			mustAgentTestNoError(t, err)
			assertAuditAssistanceRun(t, &readAudit(2, "").Runs[1], runA.RunID, answer.ID, AgentRunStatusRunning)
			mustAgentTestNoError(t, s.CompleteRun(ctx, 1, AgentIdentityUser, runA.RunID, AgentRunCompletion{Status: tc.statusA}))
			assertAuditAssistanceRun(t, &readAudit(2, "").Runs[1], runA.RunID, answer.ID, tc.statusA)

			answer = saveAgentActionTest(t, s, id, scope.ToolCallID, scope, tc.output)
			assertAuditAssistanceRun(t, &readAudit(2, tc.preparation).Runs[1], runA.RunID, answer.ID, tc.statusA)
			if !tc.completeB {
				return
			}

			runB, err := s.PrepareRun(ctx, 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
			mustAgentTestNoError(t, err)
			// A delayed preparation result cannot replace an active continuation.
			saveAgentActionTest(t, s, id, scope.ToolCallID, scope, optionError)
			running := readAudit(3, "")
			assertAuditAssistanceRun(t, &running.Runs[1], runA.RunID, answer.ID, tc.statusA)
			assertAuditAssistanceRun(t, &running.Runs[2], runB.RunID, answer.ID, AgentRunStatusRunning)
			completeAuditTestProposal(t, s, answer, scope, "proposal-b", runB)
			completed := readAudit(3, "")
			assertAuditAssistanceRun(t, &completed.Runs[1], runA.RunID, answer.ID, tc.statusA)
			assertAuditAssistanceRun(t, &completed.Runs[2], runB.RunID, answer.ID, AgentRunStatusCompleted)
			mustAgentTestLength(t, len(completed.Runs[1].Tools), 0)
			mustAgentTestLength(t, len(completed.Runs[2].Tools), 1)
			assertAdminAuditTool(t, completed.Runs[2].Tools[0], AdminAgentAuditTool{
				Name: "propose_form_patch", Status: "awaitingConfirmation",
			})
		})
	}
}

func assertAuditAssistanceRun(t *testing.T, run *AdminAgentAuditRun, id, trigger, status string) {
	t.Helper()
	if run.ID != id || !run.FormAssistance || run.TriggerMessageID != trigger || run.Status != status {
		t.Fatalf("got assistance run %+v, want %s with trigger %s and status %s", run, id, trigger, status)
	}
}

func TestAdminAgentAuditPreRunAssistanceUsesAllowlistAndTrigger(t *testing.T) {
	t.Parallel()
	const syntheticDetail = "synthetic-form-option-detail"
	for _, tc := range []struct {
		name, raw, want string
		assistForm      bool
		triggerMessage  string
		triggerTool     string
	}{
		{name: "waiting", raw: agentActionWaiting, want: agentActionWaiting, assistForm: true},
		{name: "options failed", raw: agentActionOptionsError, want: agentActionOptionsError, assistForm: true},
		{name: "skipped", raw: agentActionSkipped, want: agentActionSkipped, assistForm: true},
		{name: "unknown status", raw: syntheticDetail, assistForm: true},
		{name: "navigation only", raw: agentActionOptionsError},
		{name: "a different action ran", raw: agentActionWaiting, want: agentActionWaiting,
			assistForm: true, triggerMessage: "answer", triggerTool: "other"},
		{name: "same tool ID from another message", raw: agentActionOptionsError, want: agentActionOptionsError,
			assistForm: true, triggerMessage: "earlier-answer", triggerTool: "navigate"},
		{name: "matching run supersedes stale preparation", raw: agentActionOptionsError,
			assistForm: true, triggerMessage: "answer", triggerTool: "navigate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs := []auditRunRecord{{AgentRun: model.AgentRun{ID: "chat", Status: AgentRunStatusCompleted, TriggerMessageID: "question"}}}
			if tc.triggerTool != "" {
				runs = append(runs, auditRunRecord{AgentRun: model.AgentRun{
					ID: "continuation", Status: AgentRunStatusCompleted,
					TriggerMessageID: tc.triggerMessage, TriggerToolCallID: tc.triggerTool,
				}})
			}
			parts, err := json.Marshal([]map[string]any{{
				"type": agentToolNavigate, "toolCallId": "navigate", "state": agentToolStateAvailable,
				"input": map[string]any{"assistForm": tc.assistForm, "private": syntheticDetail},
				"output": map[string]string{
					"status": agentActionAccepted, "assistanceStatus": tc.raw, "error": syntheticDetail,
				},
			}})
			mustAgentTestNoError(t, err)
			messages := []model.AgentMessage{{ID: "answer", Role: agentRoleAssistant, RunID: &runs[0].ID, Parts: parts}}
			detail := buildAdminAgentAudit(runs, messages, time.Now())
			mustAgentTestLength(t, len(detail.Runs), len(runs))
			mustAgentTestLength(t, len(detail.Runs[0].Tools), 1)
			assertAdminAuditTool(t, detail.Runs[0].Tools[0], AdminAgentAuditTool{
				Name: "navigate_to_page", Status: "success", AssistanceStatus: tc.want,
			})
			payload, err := json.Marshal(detail)
			mustAgentTestNoError(t, err)
			body := string(payload)
			if strings.Contains(body, syntheticDetail) {
				t.Fatalf("audit leaked form option diagnostics: %s", body)
			}
			if tc.want == "" && strings.Contains(body, "assistanceStatus") {
				t.Fatalf("unexpected preparation status in audit: %s", body)
			}
		})
	}
}

func persistAuditTestProposal(
	t *testing.T, s *AgentConversationService, id string, answer *AgentUIMessage, scope AgentRunScope, proposalID string,
) string {
	t.Helper()
	ctx := t.Context()
	run, err := s.PrepareRun(ctx, 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestNoError(t, err)
	completeAuditTestProposal(t, s, answer, scope, proposalID, run)
	return run.RunID
}

func completeAuditTestProposal(
	t *testing.T, s *AgentConversationService, answer *AgentUIMessage, scope AgentRunScope, proposalID string, run *PreparedAgentRun,
) {
	t.Helper()
	parts, err := decodeAgentActions(run.Messages[len(run.Messages)-1].Parts)
	mustAgentTestNoError(t, err)
	form := scope.PageContext.Form
	input, err := json.Marshal(map[string]any{
		"sourceToolCallId": scope.ToolCallID, "instanceId": form.InstanceID,
		"capabilityId": form.CapabilityID, "schemaVersion": form.SchemaVersion, "summary": "Fill name",
		"patches": []map[string]string{{"path": "name", "value": proposalID, "reason": "Test proposal"}},
	})
	mustAgentTestNoError(t, err)
	parts = append(parts, map[string]json.RawMessage{
		"type":       mustMarshalJSON(agentToolFormPatch),
		"toolCallId": mustMarshalJSON(proposalID),
		"state":      mustMarshalJSON(agentToolStatePending),
		"input":      input,
	})
	reply := *answer
	reply.Parts, err = json.Marshal(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.CompleteRun(t.Context(), 1, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status: AgentRunStatusCompleted, Message: &reply,
	}))
}

func assertAuditNavigationSucceeded(t *testing.T, run *AdminAgentAuditRun, assistanceStatus string) {
	t.Helper()
	if run.FormAssistance || run.Status != AgentRunStatusCompleted {
		t.Fatalf("navigation's original run changed: %+v", run)
	}
	mustAgentTestLength(t, len(run.Tools), 3)
	assertAdminAuditTool(t, run.Tools[1], AdminAgentAuditTool{
		Name: "navigate_to_page", Status: "success", AssistanceStatus: assistanceStatus,
	})
}

func TestAdminAgentAuditShowsOverdueRunWithoutCompletingIt(t *testing.T) {
	t.Parallel()
	db := newAgentAuditTestDB(t)
	s := NewAgentConversationService(db)
	ctx := t.Context()
	id := uuid.NewString()
	prepared, err := s.PrepareRun(ctx, 1, AgentIdentityUser, id, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("question", "List jobs"))
	mustAgentTestNoError(t, err)
	fresh, err := s.GetAuditForAdmin(ctx, id)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(fresh.Runs), 1)
	mustAgentTestEqual(t, fresh.Runs[0].Status, AgentRunStatusRunning)

	started := time.Now().Add(-agentContextLifetime - time.Second)
	mustAgentTestNoError(t, db.Model(&model.AgentRun{}).Where("id = ?", prepared.RunID).Update("started_at", started).Error)
	stale, err := s.GetAuditForAdmin(ctx, id)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(stale.Runs), 1)
	if run := stale.Runs[0]; run.Status != auditRunUnconfirmed || run.FinishedAt != nil || run.FailureReason != "" {
		t.Fatalf("overdue run = %+v, want an unconfirmed outcome", run)
	}
	var stored model.AgentRun
	mustAgentTestNoError(t, db.First(&stored, "id = ?", prepared.RunID).Error)
	if stored.Status != AgentRunStatusRunning || stored.FinishedAt != nil || stored.ErrorMessage != "" {
		t.Fatalf("audit read modified the run: %+v", stored)
	}
}

func TestAdminAgentAuditFailureCategories(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ raw, expected string }{
		{"已取得查询结果，但未生成最终答复，请重试", "noAnswer"},
		{"Agent run expired before completion", "timeout"},
		{"Agent response exceeds the message storage limit", "responseTooLarge"},
		{"回答保存失败，请稍后重试", "saveFailed"},
		{"AI 服务或平台数据暂不可用，请稍后重试", "unavailable"},
		{"", "unknown"},
	} {
		mustAgentTestEqual(t, auditFailureReason(tc.raw), tc.expected)
	}
}

func assertAdminAuditTool(t *testing.T, got, want AdminAgentAuditTool) {
	t.Helper()
	if got != want {
		t.Errorf("audit tool = %+v, want %+v", got, want)
	}
}
