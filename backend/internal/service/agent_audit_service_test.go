package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/raids-lab/crater/dao/model"
)

func TestAdminAgentAuditPreservesRunsAndRedactsDiagnostics(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	s := NewAgentConversationService(db)
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)
	conversationID, otherID := uuid.NewString(), uuid.NewString()
	mustAgentTestNoError(t, db.Create(&[]model.AgentConversation{
		{ID: conversationID, UserID: 1, IdentityScope: string(AgentIdentityUser)},
		{ID: otherID, UserID: 2, IdentityScope: string(AgentIdentityUser)},
	}).Error)
	runs := []model.AgentRun{
		{ID: "failed", ConversationID: conversationID, TriggerMessageID: "question", Status: AgentRunStatusFailed,
			StartedAt: now, FinishedAt: &now, ErrorMessage: "context deadline exceeded for https://runtime.internal.invalid Bearer test-secret"},
		{ID: "completed", ConversationID: conversationID, TriggerMessageID: "question", Status: AgentRunStatusCompleted,
			StartedAt: now.Add(time.Second), Context: []byte(`{"internal":"test-secret"}`)},
		{ID: "canceled", ConversationID: conversationID, TriggerMessageID: "old-question", Status: AgentRunStatusCanceled,
			StartedAt: now.Add(2 * time.Second), ErrorMessage: "test-secret"},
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
		{ID: "other-message", ConversationID: otherID, Sequence: 1, Role: agentRoleAssistant,
			Parts: []byte(`[{"type":"text","text":"other-conversation-data"}]`)},
	}).Error)

	detail, err := s.GetAuditForAdmin(ctx, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(detail.Runs), 4)
	mustAgentTestLength(t, len(detail.Messages), 4)
	mustAgentTestEqual(t, detail.Runs[0].Status, AgentRunStatusFailed)
	mustAgentTestEqual(t, detail.Runs[0].FailureReason, "timeout")
	if run := detail.Runs[0]; run.StartedAt != now.UnixMilli() || run.FinishedAt == nil || *run.FinishedAt != now.UnixMilli() {
		t.Fatalf("failed run lost its timestamps: %+v", run)
	}
	mustAgentTestLength(t, len(detail.Runs[0].Tools), 0)
	mustAgentTestEqual(t, detail.Runs[0].TriggerMessageID, detail.Runs[1].TriggerMessageID)
	mustAgentTestEqual(t, detail.Runs[1].Status, AgentRunStatusCompleted)
	mustAgentTestLength(t, len(detail.Runs[1].Tools), 3)
	assertAdminAuditTool(t, detail.Runs[1].Tools[0], AdminAgentAuditTool{Name: "list_nodes", Status: "success"})
	assertAdminAuditTool(t, detail.Runs[1].Tools[1], AdminAgentAuditTool{Name: "get_cluster_capacity", Status: auditToolError})
	assertAdminAuditTool(t, detail.Runs[1].Tools[2], AdminAgentAuditTool{Name: "unknown", Status: auditToolError})
	mustAgentTestEqual(t, detail.Runs[2].Status, AgentRunStatusCanceled)
	mustAgentTestEqual(t, detail.Runs[2].TriggerMessageID, "old-question")
	mustAgentTestEqual(t, detail.Runs[2].FailureReason, "")
	mustAgentTestEqual(t, detail.Runs[3].Status, AgentRunStatusRunning)
	if detail.Runs[3].FinishedAt != nil {
		t.Fatalf("running execution has finish time: %+v", detail.Runs[3])
	}
	mustAgentTestEqual(t, detail.Messages[1].Text, "查询完成。")
	mustAgentTestEqual(t, detail.Messages[2].Text, "历史消息")
	mustAgentTestLength(t, len(detail.Messages[2].Tools), 1)
	assertAdminAuditTool(t, detail.Messages[2].Tools[0], AdminAgentAuditTool{Name: "navigate_to_page", Status: "awaitingConfirmation"})

	body, err := json.Marshal(detail)
	mustAgentTestNoError(t, err)
	for _, unwanted := range []string{
		"runtime.internal.invalid", "test-secret", "private-tool-name", "superseded-text", "other-conversation-data",
	} {
		if strings.Contains(string(body), unwanted) {
			t.Errorf("audit response leaked %q", unwanted)
		}
	}

	mustAgentTestNoError(t, db.Delete(&model.AgentConversation{ID: conversationID}).Error)
	_, err = s.GetAuditForAdmin(ctx, conversationID)
	mustAgentTestError(t, err)
}

func TestAdminAgentAuditAttributesFormProposalToItsContinuation(t *testing.T) {
	t.Parallel()
	runs := []model.AgentRun{
		{ID: "chat", Status: AgentRunStatusCompleted, TriggerMessageID: "question"},
		{ID: "failed", Status: AgentRunStatusFailed, TriggerMessageID: "answer", TriggerToolCallID: "navigate", ErrorMessage: "Bearer secret"},
		{ID: "retry", Status: AgentRunStatusCompleted, TriggerMessageID: "answer", TriggerToolCallID: "navigate"},
	}
	messages := []model.AgentMessage{
		{ID: "answer", Role: agentRoleAssistant, RunID: &runs[0].ID, Parts: []byte(`[
			{"type":"tool-navigate_to_page","toolCallId":"navigate","state":"output-available",
				"output":{"status":"accepted","assistanceStatus":"proposed","runId":"retry"}},
			{"type":"tool-propose_form_patch","state":"input-available","input":{"sourceToolCallId":"navigate"}}
		]`)},
	}
	detail := buildAdminAgentAudit(runs, messages)
	mustAgentTestLength(t, len(detail.Runs[0].Tools), 1)
	mustAgentTestLength(t, len(detail.Runs[1].Tools), 0)
	mustAgentTestEqual(t, detail.Runs[1].FailureReason, "unknown")
	mustAgentTestLength(t, len(detail.Runs[2].Tools), 1)
	assertAdminAuditTool(t, detail.Runs[2].Tools[0], AdminAgentAuditTool{Name: "propose_form_patch", Status: "awaitingConfirmation"})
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
