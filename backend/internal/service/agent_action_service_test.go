package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func newAgentActionFixture(t *testing.T) (*AgentConversationService, string, AgentRunScope) {
	t.Helper()
	s := NewAgentConversationService(newAgentConversationTestDB(t))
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
	return s, id, scope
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
