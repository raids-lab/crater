//go:build agent

package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/raids-lab/crater/dao/model"
)

func newAgentActionFixture(t *testing.T) (*AgentConversationService, string, AgentRunScope) {
	t.Helper()
	s := NewAgentConversationService(newAgentConversationTestDB(t))
	id, scope := prepareAgentActionFixture(t, s)
	return s, id, scope
}

func prepareAgentActionFixture(t *testing.T, s *AgentConversationService) (string, AgentRunScope) {
	t.Helper()
	id := uuid.NewString()
	user := testAgentMessage("question", "user", "Use the GPU just queried and fill Jupyter, then open images")
	scope := AgentRunScope{AccountID: 7, ToolCallID: "first", PageContext: &AgentPageContext{
		Route: "/portal/jobs/new/jupyter-job", Action: "assist-form", Title: "Jupyter", Prompt: "Fill the form",
		Form: &AgentFormContext{InstanceID: uuid.NewString(), CapabilityID: "job.jupyter", SchemaVersion: 1,
			Title: "Jupyter", Fields: []AgentFormFieldDescriptor{{Path: "name", Label: "Name", ValueType: "string"}}},
	}}
	run, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, nil, AgentRunModeAppend, &user, AgentRunScope{AccountID: 7})
	mustAgentTestNoError(t, err)
	answer := &AgentUIMessage{ID: "answer", Role: "assistant", Parts: json.RawMessage(`[
		{"type":"text","text":"v100 has remaining requests capacity"},
		{"type":"tool-list_nodes","toolCallId":"nodes","state":"output-available","output":[{"name":"worker","gpu":"v100","remaining":2}]},
		{"type":"tool-navigate_to_page","toolCallId":"first","state":"input-available","input":{"path":"/portal/jobs/new/jupyter-job","assistForm":true,"capabilityId":"job.jupyter"}},
		{"type":"tool-navigate_to_page","toolCallId":"second","state":"input-available","input":{"path":"/portal/env/images","assistForm":false}}
	]`)}
	mustAgentTestNoError(t, s.CompleteRun(context.Background(), 1, AgentIdentityUser, run.RunID, AgentRunCompletion{Status: AgentRunStatusCompleted, Message: answer}))
	return id, scope
}

func saveAgentActionTest(t *testing.T, s *AgentConversationService, id, toolID string, scope AgentRunScope, output string) *AgentUIMessage {
	t.Helper()
	result := &AgentToolOutput{MessageID: "answer", ToolCallID: toolID, State: agentToolStateAvailable,
		AccountID: scope.AccountID, PageContext: scope.PageContext, Output: json.RawMessage(output)}
	mustAgentTestNoError(t, s.SaveToolOutput(context.Background(), 1, AgentIdentityUser, id, result))
	return result.Message
}

func TestAgentActionContinuesBeforeLaterNavigationAndRetainsEvidence(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	answer := saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job","assistanceStatus":"waiting"}`)
	run, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestNoError(t, err)
	if run.ContinuationToolCallID != "first" || !strings.Contains(string(run.Messages[1].Parts), `"gpu":"v100"`) ||
		!strings.Contains(string(run.Messages[1].Metadata), "agentObservedAt") {
		t.Fatal("selected action lost its scoped query evidence or time")
	}
	result := &AgentToolOutput{MessageID: answer.ID, ToolCallID: "second", State: agentToolStateAvailable,
		AccountID: 7, Output: json.RawMessage(`{"status":"accepted","path":"/portal/env/images"}`)}
	mustAgentTestError(t, s.SaveToolOutput(context.Background(), 1, AgentIdentityUser, id, result))
	parts, err := decodeAgentActions(run.Messages[1].Parts)
	mustAgentTestNoError(t, err)
	input, _ := json.Marshal(map[string]any{"sourceToolCallId": "first", "instanceId": scope.PageContext.Form.InstanceID,
		"capabilityId": "job.jupyter", "schemaVersion": 1, "summary": "Fill name", "patches": []any{map[string]any{"path": "name", "value": "demo", "reason": "Demo name"}}})
	parts = append(parts, map[string]json.RawMessage{"type": mustMarshalJSON("tool-propose_form_patch"),
		"toolCallId": mustMarshalJSON("patch"), "state": mustMarshalJSON("input-available"), "input": input})
	answer.Parts, err = json.Marshal(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.CompleteRun(context.Background(), 1, AgentIdentityUser, run.RunID, AgentRunCompletion{Status: AgentRunStatusCompleted, Message: answer}))
	// Duplicate navigation confirmation returns the saved proposed state, not a new waiting step.
	saved := saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)
	if !strings.Contains(string(saved.Parts), `"assistanceStatus":"proposed"`) {
		t.Fatal("confirmation was not idempotent")
	}
	_, err = s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestError(t, err)
	saveAgentActionTest(t, s, id, "patch", scope, `{"status":"accepted","changedPaths":["name"]}`)
	saveAgentActionTest(t, s, id, "second", scope, `{"status":"accepted","path":"/portal/env/images"}`)
}

func TestAgentActionRetriesFailuresCancellationAndRefreshedForms(t *testing.T) {
	for _, status := range []string{AgentRunStatusFailed, AgentRunStatusCanceled} {
		t.Run(status, func(t *testing.T) {
			s, id, scope := newAgentActionFixture(t)
			answer := saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)
			run, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
			mustAgentTestNoError(t, err)
			if status == AgentRunStatusCanceled {
				_, err = s.CancelActiveRun(context.Background(), 1, AgentIdentityUser, id, answer.ID)
			} else {
				err = s.CompleteRun(context.Background(), 1, AgentIdentityUser, run.RunID, AgentRunCompletion{Status: status, ErrorMessage: "model failed"})
			}
			mustAgentTestNoError(t, err)
			run, err = s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
			mustAgentTestNoError(t, err)
			answer.Parts = run.Messages[1].Parts
			mustAgentTestNoError(t, s.CompleteRun(context.Background(), 1, AgentIdentityUser, run.RunID, AgentRunCompletion{Status: AgentRunStatusCompleted, Message: answer}))
			scope.PageContext.Form.InstanceID = uuid.NewString()
			_, err = s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
			mustAgentTestNoError(t, err)
		})
	}
}

func TestAgentActionValidatesAccountTargetAndSkip(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	answer := saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job","assistanceStatus":"options-error"}`)
	wrong := scope
	wrong.AccountID = 8
	_, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, wrong)
	mustAgentTestError(t, err)
	scope.PageContext.Form.CapabilityID = "job.webide"
	_, err = s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestError(t, err)
	scope.PageContext.Form.CapabilityID = "job.jupyter"
	saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job","assistanceStatus":"skipped"}`)
	saveAgentActionTest(t, s, id, "second", scope, `{"status":"accepted","path":"/portal/env/images"}`)
}

func TestAgentActionContextOmitsOtherAccountEvidence(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	user := testAgentMessage("new-account", "user", "What GPUs can I request here?")
	run, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, agentTestStringPointer("answer"),
		AgentRunModeAppend, &user, AgentRunScope{AccountID: scope.AccountID + 1})
	mustAgentTestNoError(t, err)
	if strings.Contains(string(run.Messages[1].Parts), "remaining") {
		t.Fatal("other account evidence leaked into model context")
	}
}

func TestAgentOtherAccountCanSkipButNotApplyOldActions(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	answer := saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)
	run, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestNoError(t, err)
	other := scope
	other.AccountID++
	result := &AgentToolOutput{MessageID: answer.ID, ToolCallID: "first", AccountID: other.AccountID,
		State: agentToolStateAvailable, Output: json.RawMessage(`{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)}
	mustAgentTestError(t, s.SaveToolOutput(context.Background(), 1, AgentIdentityUser, id, result))
	closed := saveAgentActionTest(t, s, id, "first", other,
		`{"status":"accepted","path":"/portal/jobs/new/jupyter-job","assistanceStatus":"skipped"}`)
	parts, err := decodeAgentActions(closed.Parts)
	mustAgentTestNoError(t, err)
	for _, part := range parts {
		if agentNavigationUnfinished(part) || agentPartString(part, "state") == agentToolStatePending {
			t.Fatal("an old account card still blocks the conversation")
		}
	}
	var stored model.AgentRun
	mustAgentTestNoError(t, s.db.First(&stored, "id = ?", run.RunID).Error)
	if stored.Status != AgentRunStatusCanceled {
		t.Fatal("old generation remained running")
	}
	// A late model response cannot reopen the canceled cards.
	answer.Parts = run.Messages[1].Parts
	mustAgentTestNoError(t, s.CompleteRun(context.Background(), 1, AgentIdentityUser, run.RunID,
		AgentRunCompletion{Status: AgentRunStatusCompleted, Message: answer}))
	question := testAgentMessage("question-b", "user", "Show my jobs in this account")
	next, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeAppend, &question, other)
	mustAgentTestNoError(t, err)
	if strings.Contains(string(next.Messages[1].Parts), "remaining") {
		t.Fatal("account A evidence reached account B")
	}
}

func inflateAgentEvidence(t *testing.T, s *AgentConversationService, id string, target int) {
	t.Helper()
	messages, err := s.GetMessages(context.Background(), 1, AgentIdentityUser, id)
	mustAgentTestNoError(t, err)
	parts, err := decodeAgentActions(messages[1].Parts)
	mustAgentTestNoError(t, err)
	parts[1]["output"] = json.RawMessage(`[{"data":""}]`)
	base, err := json.Marshal(parts)
	mustAgentTestNoError(t, err)
	if target < len(base) {
		t.Fatal("invalid evidence fixture budget")
	}
	parts[1]["output"], err = json.Marshal([]map[string]string{{"data": strings.Repeat("x", target-len(base))}})
	mustAgentTestNoError(t, err)
	encoded, err := json.Marshal(parts)
	mustAgentTestNoError(t, err)
	if len(encoded) != target {
		t.Fatalf("fixture size = %d, want %d", len(encoded), target)
	}
	mustAgentTestNoError(t, s.db.Model(&model.AgentMessage{}).Where("id = ?", "answer").Update("parts", encoded).Error)
}

func TestAgentExistingOversizedMessageCanContinueAndSkip(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)
	inflateAgentEvidence(t, s, id, 264032)
	messages, err := s.GetMessages(context.Background(), 1, AgentIdentityUser, id)
	mustAgentTestNoError(t, err)
	answer := &messages[1]
	run, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestNoError(t, err)
	if len(run.Messages[1].Parts) > agentMaximumMessagePartsBytes {
		t.Fatal("oversized context was not repaired")
	}
	mustAgentTestNoError(t, s.CompleteRun(context.Background(), 1, AgentIdentityUser, run.RunID,
		AgentRunCompletion{Status: AgentRunStatusFailed, ErrorMessage: "retry later"}))
	saveAgentActionTest(t, s, id, "first", scope,
		`{"status":"accepted","path":"/portal/jobs/new/jupyter-job","assistanceStatus":"skipped"}`)
	saveAgentActionTest(t, s, id, "second", scope, `{"status":"accepted","path":"/portal/env/images"}`)
}

func TestAgentConsecutiveFormContinuationsBoundMergedMessage(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	messages, err := s.GetMessages(context.Background(), 1, AgentIdentityUser, id)
	mustAgentTestNoError(t, err)
	parts, err := decodeAgentActions(messages[1].Parts)
	mustAgentTestNoError(t, err)
	parts[3]["input"] = parts[2]["input"]
	encoded, err := json.Marshal(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.db.Model(&model.AgentMessage{}).Where("id = ?", "answer").Update("parts", encoded).Error)
	for index, toolID := range []string{"first", "second"} {
		scope.ToolCallID = toolID
		scope.PageContext.Form.InstanceID = uuid.NewString()
		answer := saveAgentActionTest(t, s, id, toolID, scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)
		inflateAgentEvidence(t, s, id, 239<<10)
		run, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
		mustAgentTestNoError(t, err)
		parts, err = decodeAgentActions(run.Messages[1].Parts)
		mustAgentTestNoError(t, err)
		// The Agent shortened old query evidence to send a completion within its own budget.
		parts[1]["output"] = json.RawMessage(`{"truncated":true,"reference":"nodes"}`)
		parts = append(parts, map[string]json.RawMessage{"type": mustMarshalJSON("text"),
			"text": mustMarshalJSON(strings.Repeat("explanation ", 2048))})
		patchID := "patch-" + toolID
		input, err := json.Marshal(map[string]any{"sourceToolCallId": toolID, "instanceId": scope.PageContext.Form.InstanceID,
			"capabilityId": "job.jupyter", "schemaVersion": 1, "summary": "Set demo name", "patches": []any{
				map[string]any{"path": "name", "value": "demo", "reason": "Demo name"}}})
		mustAgentTestNoError(t, err)
		parts = append(parts, map[string]json.RawMessage{"type": mustMarshalJSON(agentToolFormPatch),
			"toolCallId": mustMarshalJSON(patchID), "state": mustMarshalJSON(agentToolStatePending), "input": input})
		answer.Parts, err = json.Marshal(parts)
		mustAgentTestNoError(t, err)
		mustAgentTestNoError(t, s.CompleteRun(context.Background(), 1, AgentIdentityUser, run.RunID,
			AgentRunCompletion{Status: AgentRunStatusCompleted, Message: answer}))
		output := `{"status":"accepted","changedPaths":["name"]}`
		if index > 0 {
			output = `{"status":"rejected"}`
		}
		saved := saveAgentActionTest(t, s, id, patchID, scope, output)
		if len(saved.Parts) > agentMaximumMessagePartsBytes {
			t.Fatal("merged continuation exceeded the storage limit")
		}
		if !strings.Contains(string(saved.Parts), "explanation") {
			t.Fatal("answer was discarded instead of read evidence")
		}
	}
}
