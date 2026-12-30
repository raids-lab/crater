//go:build agent

package service

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/raids-lab/crater/dao/model"
)

func TestAgentToolResultReplayAndIsolation(t *testing.T) {
	s := NewAgentConversationService(newAgentConversationTestDB(t))
	ctx := context.Background()
	id := uuid.NewString()
	run, err := s.PrepareRun(ctx, 41, AgentIdentityUser, id, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("user", "Open the job"))
	mustAgentTestNoError(t, err)
	parts := json.RawMessage(`[{"type":"tool-navigate_to_job_detail","toolCallId":"call","state":"input-available","input":{"jobName":"job-a"}}]`)
	mustAgentTestNoError(t, s.CompleteRun(ctx, 41, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: &AgentUIMessage{ID: "assistant", Role: "assistant", Parts: parts},
	}))
	output := &AgentToolOutput{MessageID: "assistant", ToolCallID: "call", State: "output-available", Output: json.RawMessage(`{"status":"rejected"}`)}
	mustAgentTestError(t, s.SaveToolOutput(ctx, 42, AgentIdentityUser, id, output))
	mustAgentTestError(t, s.SaveToolOutput(ctx, 41, AgentIdentityAdmin, id, output))
	mustAgentTestNoError(t, s.SaveToolOutput(ctx, 41, AgentIdentityUser, id, output))
	mustAgentTestNoError(t, s.SaveToolOutput(ctx, 41, AgentIdentityUser, id, output))
	output.Output = json.RawMessage(`{"status":"accepted"}`)
	mustAgentTestError(t, s.SaveToolOutput(ctx, 41, AgentIdentityUser, id, output))
	parts = json.RawMessage(`[{"type":"tool-list_jobs","toolCallId":"call","state":"input-available"}]`)
	_, err = mergeAgentToolOutput(parts, output)
	mustAgentTestError(t, err)
}

func TestAgentToolOutputPreservesHistoryOutcome(t *testing.T) {
	t.Parallel()
	const failure = "AI 服务或平台数据暂不可用，请稍后重试"
	for _, tc := range []struct {
		name   string
		status string
		output string
		legacy bool
	}{
		{"confirm failed reply", AgentRunStatusFailed, `{"status":"accepted","path":"/portal/overview"}`, false},
		{"reject failed reply", AgentRunStatusFailed, `{"status":"rejected"}`, false},
		{"confirm completed reply", AgentRunStatusCompleted, `{"status":"accepted","path":"/portal/overview"}`, false},
		{"reject legacy reply", AgentRunStatusCompleted, `{"status":"rejected"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newAgentConversationTestDB(t)
			s := NewAgentConversationService(db)
			ctx := t.Context()
			conversationID := uuid.NewString()
			scope := AgentRunScope{AccountID: 7}
			run, err := s.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
				agentTestUserMessagePointer("question", "List the nodes and open the overview"), scope)
			mustAgentTestNoError(t, err)
			var failureReason string
			if tc.status == AgentRunStatusFailed {
				failureReason = failure
			}
			mustAgentTestNoError(t, s.CompleteRun(ctx, 1, AgentIdentityUser, run.RunID, AgentRunCompletion{
				Status:       tc.status,
				ErrorMessage: failureReason,
				Message: &AgentUIMessage{ID: "answer", Role: agentRoleAssistant, Parts: json.RawMessage(`[
					{"type":"tool-list_nodes","toolCallId":"nodes","state":"output-available","output":[{"name":"worker"}]},
					{"type":"tool-navigate_to_page","toolCallId":"overview","state":"input-available","input":{"path":"/portal/overview"}}
				]`)},
			}))
			wantRun := &AgentMessageRun{ID: run.RunID, Status: tc.status, Error: failureReason}
			if tc.legacy {
				mustAgentTestNoError(t, db.Model(&model.AgentMessage{}).
					Where("conversation_id = ? AND id = ?", conversationID, "answer").Update("run_id", nil).Error)
				wantRun = nil
				// Older unscoped messages do not have a source Run to validate.
				scope = AgentRunScope{}
			}

			history, err := s.GetMessages(ctx, 1, AgentIdentityUser, conversationID)
			mustAgentTestNoError(t, err)
			mustAgentTestLength(t, len(history), 2)
			if !reflect.DeepEqual(history[1].Run, wantRun) {
				t.Fatalf("original history run = %+v, want %+v", history[1].Run, wantRun)
			}

			saved := saveAgentActionTest(t, s, conversationID, "overview", scope, tc.output)
			if saved == nil || !reflect.DeepEqual(saved.Run, wantRun) {
				t.Fatalf("tool output message = %+v, want run %+v", saved, wantRun)
			}
			parts, err := decodeAgentActions(saved.Parts)
			mustAgentTestNoError(t, err)
			mustAgentTestLength(t, len(parts), 2)
			mustAgentTestEqual(t, agentPartString(parts[0], "toolCallId"), "nodes")
			mustAgentTestEqual(t, agentPartString(parts[1], "state"), agentToolStateAvailable)

			history, err = s.GetMessages(ctx, 1, AgentIdentityUser, conversationID)
			mustAgentTestNoError(t, err)
			mustAgentTestLength(t, len(history), 2)
			if !reflect.DeepEqual(history[1].Run, wantRun) {
				t.Fatalf("updated history run = %+v, want %+v", history[1].Run, wantRun)
			}
			var savedParts, historyParts any
			mustAgentTestNoError(t, json.Unmarshal(saved.Parts, &savedParts))
			mustAgentTestNoError(t, json.Unmarshal(history[1].Parts, &historyParts))
			if !reflect.DeepEqual(historyParts, savedParts) {
				t.Fatalf("history parts = %s, want %s", history[1].Parts, saved.Parts)
			}
		})
	}
}
