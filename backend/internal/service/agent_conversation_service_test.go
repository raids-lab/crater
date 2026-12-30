//go:build agent

package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

func TestAgentConversationLifecycleAndEditHistory(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	service := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()

	firstUser := testAgentMessage("user-1", "user", "分析作业失败原因")
	firstRun, err := service.PrepareRun(
		ctx, 1, AgentIdentityUser, conversationID, nil, AgentRunModeAppend, &firstUser,
	)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(firstRun.Messages), 1)
	mustAgentTestNoError(t, service.CompleteRun(ctx, 1, AgentIdentityUser, firstRun.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: testAgentAssistantPointer("assistant-1", "需要检查事件和日志"),
	}))

	secondUser := testAgentMessage("user-2", "user", "继续说明")
	secondRun, err := service.PrepareRun(
		ctx, 1, AgentIdentityUser, conversationID, agentTestStringPointer("assistant-1"), AgentRunModeAppend, &secondUser,
	)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(secondRun.Messages), 3)
	mustAgentTestNoError(t, service.CompleteRun(ctx, 1, AgentIdentityUser, secondRun.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: testAgentAssistantPointer("assistant-2", "第二轮回答"),
	}))

	editedUser := testAgentMessage("user-edited", "user", "重新分析镜像问题")
	editedRun, err := service.PrepareRun(
		ctx, 1, AgentIdentityUser, conversationID, nil, AgentRunModeReplace, &editedUser,
	)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(editedRun.Messages), 1)
	mustAgentTestNoError(t, service.CompleteRun(ctx, 1, AgentIdentityUser, editedRun.RunID, AgentRunCompletion{
		Status: AgentRunStatusCompleted,
		Message: &AgentUIMessage{
			ID:   "assistant-edited",
			Role: "assistant",
			Parts: json.RawMessage(`[
				{"type":"text","text":"镜像拉取失败"},
				{"type":"data-table","data":{"columns":["事件"],"rows":[["ImagePullBackOff"]]}}
			]`),
		},
	}))

	messages, err := service.GetMessages(ctx, 1, AgentIdentityUser, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(messages), 2)
	mustAgentTestEqual(t, messages[0].ID, "user-edited")
	mustAgentTestEqual(t, messages[1].ID, "assistant-edited")
	if !strings.Contains(string(messages[1].Parts), "data-table") {
		t.Fatal("structured assistant parts were not preserved")
	}

	var superseded int64
	mustAgentTestNoError(t, db.Model(&model.AgentMessage{}).
		Where("conversation_id = ? AND superseded_at IS NOT NULL", conversationID).
		Count(&superseded).Error)
	if superseded != 4 {
		t.Fatalf("superseded message count = %d, want 4", superseded)
	}

	_, err = service.GetMessages(ctx, 2, AgentIdentityUser, conversationID)
	mustAgentTestError(t, err)
	mustAgentTestNoError(t, service.DeleteConversation(ctx, 1, AgentIdentityUser, conversationID))
	_, err = service.GetMessages(ctx, 1, AgentIdentityUser, conversationID)
	mustAgentTestError(t, err)
	for _, value := range []any{&model.AgentRun{}, &model.AgentMessage{}} {
		var count int64
		mustAgentTestNoError(t, db.Unscoped().Model(value).
			Where("conversation_id = ?", conversationID).
			Count(&count).Error)
		if count != 0 {
			t.Fatalf("deleted conversation data remains for %T", value)
		}
	}
	var conversationCount int64
	mustAgentTestNoError(t, db.Unscoped().Model(&model.AgentConversation{}).
		Where("id = ?", conversationID).Count(&conversationCount).Error)
	if conversationCount != 0 {
		t.Fatal("deleted conversation record remains")
	}
}

func TestAgentConversationFiltersPrivateReasoningOnSaveAndReload(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	svc := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()
	user := testAgentMessage("user", "user", "Read the version")
	run, err := svc.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, nil, AgentRunModeAppend, &user)
	mustAgentTestNoError(t, err)
	parts := json.RawMessage(`[
		{"type":"reasoning","text":"PRIVATE_FIXTURE"},
		{"type":"reasoning-file","url":"ENCRYPTED_FIXTURE"},
		{"type":"reasoning","text":"Public summary","providerMetadata":{"crater":{"reasoningDisplay":true,"durationMs":123}}},
		{"type":"text","text":"Final answer"}
	]`)
	mustAgentTestNoError(t, svc.CompleteRun(ctx, 1, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: &AgentUIMessage{ID: "assistant", Role: "assistant", Parts: parts},
	}))
	var stored model.AgentMessage
	mustAgentTestNoError(t, db.Take(&stored, "id = ?", "assistant").Error)
	if strings.Contains(string(stored.Parts), "_FIXTURE") {
		t.Fatal("private reasoning was persisted")
	}
	stored.Parts = []byte(parts) // Model a record saved before reasoning was filtered.
	projected := string(messageRecordToDTO(&stored).Parts)
	if strings.Contains(projected, "_FIXTURE") || !strings.Contains(projected, "Public summary") ||
		!strings.Contains(projected, "Final answer") {
		t.Fatalf("unexpected projected history: %s", projected)
	}
}

func TestAgentHistoryRestoresUnansweredRun(t *testing.T) {
	t.Parallel()
	svc := NewAgentConversationService(newAgentConversationTestDB(t))
	ctx := context.Background()
	conversationID := uuid.NewString()
	user := testAgentMessage("question", "user", "Read cluster capacity")
	run, err := svc.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, nil, AgentRunModeAppend, &user)
	mustAgentTestNoError(t, err)
	assertRun := func(status, reason string) {
		t.Helper()
		messages, err := svc.GetMessages(ctx, 1, AgentIdentityUser, conversationID)
		mustAgentTestNoError(t, err)
		mustAgentTestLength(t, len(messages), 1)
		if messages[0].ID != user.ID || messages[0].Run == nil ||
			*messages[0].Run != (AgentMessageRun{ID: run.RunID, Status: status, Error: reason}) {
			t.Fatalf("unexpected restored run: %+v", messages[0].Run)
		}
	}
	assertRun(AgentRunStatusRunning, "")
	reason := "模型请求已达并发或频率上限，请稍后重试。"
	mustAgentTestNoError(t, svc.CompleteRun(ctx, 1, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status: AgentRunStatusFailed, ErrorMessage: reason,
	}))
	assertRun(AgentRunStatusFailed, reason)
}

func TestAgentContinuationRequiresAcceptedNavigation(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	answer := &AgentUIMessage{ID: "answer", Role: agentRoleAssistant}
	_, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestError(t, err)
	answer = saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)
	run, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestNoError(t, err)
	parts, err := decodeAgentActions(run.Messages[1].Parts)
	mustAgentTestNoError(t, err)
	parts = append(parts, map[string]json.RawMessage{"type": mustMarshalJSON("text"), "text": mustMarshalJSON("Suggestions explained")})
	answer.Parts, err = json.Marshal(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.CompleteRun(context.Background(), 1, AgentIdentityUser, run.RunID,
		AgentRunCompletion{Status: AgentRunStatusCompleted, Message: answer}))
	messages, err := s.GetMessages(context.Background(), 1, AgentIdentityUser, id)
	mustAgentTestNoError(t, err)
	if !strings.Contains(string(messages[1].Parts), "Suggestions explained") {
		t.Fatal("continuation was not saved")
	}
}

func TestAgentContinuationRequiresToolCallID(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	answer := saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)
	scope.ToolCallID = ""
	for _, accountID := range []uint{scope.AccountID, scope.AccountID + 1} {
		scope.AccountID = accountID
		_, err := s.PrepareRun(context.Background(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
		mustAgentTestError(t, err)
		if !strings.Contains(err.Error(), "continuationToolCallId") {
			t.Fatal("missing action fell through to an unscoped continuation")
		}
	}
}

func TestTrimAgentContextBoundsMessageCountAndPayload(t *testing.T) {
	t.Parallel()
	records := make([]model.AgentMessage, agentMaximumContextMessages+2)
	for index := range records {
		records[index] = model.AgentMessage{ID: uuid.NewString(), Role: "user", Parts: []byte(`[{"type":"text"}]`)}
	}
	trimmed := trimAgentContext(records)
	mustAgentTestLength(t, len(trimmed), agentMaximumContextMessages)

	large := []model.AgentMessage{
		{ID: "old", Role: "user", Parts: make([]byte, agentMaximumContextBytes)},
		{ID: "latest", Role: "user", Parts: []byte(`[{"type":"text","text":"latest"}]`)},
	}
	trimmed = trimAgentContext(large)
	mustAgentTestLength(t, len(trimmed), 1)
	mustAgentTestEqual(t, trimmed[0].ID, "latest")
}

func TestAgentAcceptedNavigationIgnoresOtherOutputShapes(t *testing.T) {
	_, _, scope := newAgentActionFixture(t)
	for _, output := range []string{`[]`, `[{"name":"worker"}]`, `null`, `42`, `"text"`} {
		parts, err := decodeAgentActions([]byte(`[{"type":"tool-list_nodes","output":` + output + `},
   {"type":"tool-navigate_to_page","state":"output-available",
   "input":{"assistForm":true,"path":"/portal/jobs/new/jupyter-job"},"output":{"status":"accepted"}}]`))
		mustAgentTestNoError(t, err)
		mustAgentTestNoError(t, validateAgentContinuationTarget(parts, 1, scope))
	}
}

func TestAgentOversizedCompletionClosesRunWithCanceledContext(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	s := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()
	user := testAgentMessage("oversized-user", "user", "列出节点")
	run, err := s.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, nil, AgentRunModeAppend, &user)
	mustAgentTestNoError(t, err)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err = s.CompleteRun(canceled, 1, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: testAgentAssistantPointer("oversized-answer", strings.Repeat("x", agentMaximumMessagePartsBytes)),
	})
	mustAgentTestError(t, err)
	var stored model.AgentRun
	mustAgentTestNoError(t, db.First(&stored, "id = ?", run.RunID).Error)
	if stored.Status != AgentRunStatusFailed || stored.FinishedAt == nil {
		t.Fatalf("oversized completion left the run open: %+v", stored)
	}
	next := testAgentMessage("after-oversized", "user", "你好")
	_, err = s.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, &user.ID, AgentRunModeAppend, &next)
	mustAgentTestNoError(t, err)
}

func TestAgentMessageWriteFailureClosesRun(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	s := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()
	user := testAgentMessage("write-failure-user", "user", "列出节点")
	run, err := s.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, nil, AgentRunModeAppend, &user)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, db.Exec(`CREATE TRIGGER fail_assistant_insert BEFORE INSERT ON agent_messages
		WHEN NEW.role = 'assistant' BEGIN SELECT RAISE(FAIL, 'isolated message write failure'); END`).Error)
	err = s.CompleteRun(ctx, 1, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status: AgentRunStatusCompleted, Message: testAgentAssistantPointer("write-failure-answer", "answer"),
	})
	mustAgentTestError(t, err)
	var stored model.AgentRun
	mustAgentTestNoError(t, db.First(&stored, "id = ?", run.RunID).Error)
	if stored.Status != AgentRunStatusFailed {
		t.Fatal("message write failure left the run running")
	}
	next := testAgentMessage("after-write-failure", "user", "你好")
	_, err = s.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, &user.ID, AgentRunModeAppend, &next)
	mustAgentTestNoError(t, err)
}

func TestAgentConversationTitleAndRunCompletionAreIdempotent(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	service := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()

	run, err := service.PrepareRun(
		ctx, 7, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("message-1", "如何创建作业"),
	)
	mustAgentTestNoError(t, err)
	completion := AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: testAgentAssistantPointer("answer-1", "打开作业创建页面"),
	}
	mustAgentTestNoError(t, service.CompleteRun(ctx, 7, AgentIdentityUser, run.RunID, completion))
	mustAgentTestNoError(t, service.CompleteRun(ctx, 7, AgentIdentityUser, run.RunID, completion))
	mustAgentTestNoError(t, service.UpdateGeneratedTitle(ctx, 7, AgentIdentityUser, conversationID, "创建交互式作业"))
	mustAgentTestNoError(t, service.RenameConversation(ctx, 7, AgentIdentityUser, conversationID, "我的作业配置"))
	mustAgentTestNoError(t, service.UpdateGeneratedTitle(ctx, 7, AgentIdentityUser, conversationID, "不应覆盖自定义标题"))

	items, err := service.ListConversations(ctx, 7, AgentIdentityUser)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(items), 1)
	mustAgentTestEqual(t, items[0].Title, "我的作业配置")
	if !items[0].CustomTitle {
		t.Fatal("conversation title should be marked as custom")
	}

	var assistantCount int64
	mustAgentTestNoError(t, db.Model(&model.AgentMessage{}).
		Where("conversation_id = ? AND role = ?", conversationID, "assistant").
		Count(&assistantCount).Error)
	if assistantCount != 1 {
		t.Fatalf("assistant message count = %d, want 1", assistantCount)
	}
}

func TestMergeAgentToolOutputAcceptsJobDetailNavigation(t *testing.T) {
	t.Parallel()
	parts := []byte(`[
		{"type":"text","text":"可以打开这个作业的详情查看日志。"},
		{"type":"tool-navigate_to_job_detail","toolCallId":"job-detail-1","state":"input-available","input":{"jobName":"sg-wangjh-260926-d52cc"}}
	]`)
	updated, err := mergeAgentToolOutput(parts, &AgentToolOutput{
		ToolCallID: "job-detail-1",
		State:      "output-available",
		Output:     json.RawMessage(`{"status":"accepted","jobName":"sg-wangjh-260926-d52cc"}`),
	})
	mustAgentTestNoError(t, err)
	if !strings.Contains(string(updated), `"state":"output-available"`) ||
		!strings.Contains(string(updated), `"jobName":"sg-wangjh-260926-d52cc"`) {
		t.Fatalf("job detail navigation output was not merged: %s", updated)
	}
}

func TestAgentRunCompletionSupportsGeneratedIDAndCancellation(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	service := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()

	run, err := service.PrepareRun(
		ctx, 12, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("question-1", "介绍平台"),
	)
	mustAgentTestNoError(t, err)
	mustAgentTestError(t, service.CompleteRun(ctx, 13, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: testAgentAssistantPointer("", "平台介绍"),
	}))
	mustAgentTestNoError(t, service.CompleteRun(ctx, 12, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: testAgentAssistantPointer("", "平台介绍"),
	}))

	messages, err := service.GetMessages(ctx, 12, AgentIdentityUser, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(messages), 2)
	if messages[1].ID == "" {
		t.Fatal("assistant message id was not generated")
	}

	cancelRun, err := service.PrepareRun(
		ctx, 12, AgentIdentityUser, conversationID, agentTestStringPointer(messages[len(messages)-1].ID), AgentRunModeAppend,
		agentTestUserMessagePointer("question-2", "停止回答"),
	)
	mustAgentTestNoError(t, err)
	canceled, err := service.CancelActiveRun(ctx, 12, AgentIdentityUser, conversationID, "question-2")
	mustAgentTestNoError(t, err)
	if !canceled {
		t.Fatal("active Agent run was not canceled")
	}
	canceled, err = service.CancelActiveRun(ctx, 12, AgentIdentityUser, conversationID, "question-2")
	mustAgentTestNoError(t, err)
	if canceled {
		t.Fatal("canceling an already canceled Agent run should be idempotent")
	}

	// A late completion callback from the interrupted runtime must not revive the canceled run.
	mustAgentTestNoError(t, service.CompleteRun(ctx, 12, AgentIdentityUser, cancelRun.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: testAgentAssistantPointer("late-assistant", "不应保存"),
	}))
	var storedRun model.AgentRun
	mustAgentTestNoError(t, db.First(&storedRun, "id = ?", cancelRun.RunID).Error)
	mustAgentTestEqual(t, storedRun.Status, AgentRunStatusCanceled)

	messages, err = service.GetMessages(ctx, 12, AgentIdentityUser, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(messages), 3)
	mustAgentTestEqual(t, messages[2].ID, "question-2")
	nextRun, err := service.PrepareRun(
		ctx, 12, AgentIdentityUser, conversationID, agentTestStringPointer("question-2"), AgentRunModeAppend,
		agentTestUserMessagePointer("question-3", "继续提问"),
	)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(nextRun.Messages), 4)
	mustAgentTestEqual(t, nextRun.Messages[2].ID, "question-2")
	mustAgentTestEqual(t, nextRun.Messages[3].ID, "question-3")
	canceled, err = service.CancelActiveRun(ctx, 12, AgentIdentityUser, conversationID, "question-2")
	mustAgentTestNoError(t, err)
	if canceled {
		t.Fatal("a delayed cancellation must not stop the next turn")
	}
	mustAgentTestNoError(t, service.CompleteRun(ctx, 12, AgentIdentityUser, nextRun.RunID, AgentRunCompletion{
		Status: AgentRunStatusCanceled,
	}))
}

func TestAgentLateCanceledCompletionPreservesPublicReply(t *testing.T) {
	t.Parallel()
	svc := NewAgentConversationService(newAgentAuditTestDB(t))
	ctx := context.Background()
	conversationID := uuid.NewString()
	run, err := svc.PrepareRun(ctx, 12, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("question", "停止回答"))
	mustAgentTestNoError(t, err)
	canceled, err := svc.CancelActiveRun(ctx, 12, AgentIdentityUser, conversationID, "question")
	mustAgentTestNoError(t, err)
	if !canceled {
		t.Fatal("expected to cancel the active run")
	}
	partial := testAgentAssistantPointer("partial", "已显示的部分回复")
	partial.Parts = json.RawMessage(`[
		{"type":"reasoning","text":"private trace"},
		{"type":"text","text":"已显示的部分回复"},
		{"type":"tool-list_jobs","toolCallId":"done","state":"output-available","output":{"items":[]}},
		{"type":"tool-get_job_detail","toolCallId":"unfinished","state":"input-available"}
	]`)
	completion := AgentRunCompletion{Status: AgentRunStatusCanceled, Message: partial}
	for range 2 {
		mustAgentTestNoError(t, svc.CompleteRun(ctx, 12, AgentIdentityUser, run.RunID, completion))
	}
	owner, err := svc.GetMessages(ctx, 12, AgentIdentityUser, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(owner), 2)
	mustAgentTestEqual(t, owner[1].ID, "partial")
	mustAgentTestEqual(t, owner[1].Run.Status, AgentRunStatusCanceled)
	if strings.Contains(string(owner[1].Parts), "private trace") {
		t.Fatal("private reasoning was saved in Portal history")
	}
	admin, err := svc.GetAuditForAdmin(ctx, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(admin.Messages), 2)
	mustAgentTestEqual(t, admin.Messages[1].ID, "partial")
	mustAgentTestEqual(t, admin.Messages[1].Text, "已显示的部分回复")
	mustAgentTestLength(t, len(admin.Runs), 1)
	mustAgentTestEqual(t, admin.Runs[0].Status, AgentRunStatusCanceled)
	mustAgentTestLength(t, len(admin.Runs[0].Tools), 2)
	assertAdminAuditTool(t, admin.Runs[0].Tools[0], AdminAgentAuditTool{Name: "list_jobs", Status: "success"})
	assertAdminAuditTool(t, admin.Runs[0].Tools[1], AdminAgentAuditTool{Name: "get_job_detail", Status: "canceled"})
	parent := "partial"
	next, err := svc.PrepareRun(ctx, 12, AgentIdentityUser, conversationID, &parent, AgentRunModeAppend,
		agentTestUserMessagePointer("next", "换个问题"))
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(next.Messages), 2)
	mustAgentTestEqual(t, next.Messages[0].ID, "question")
	mustAgentTestEqual(t, next.Messages[1].ID, "next")
}

func TestAgentHistoryRestoresFailedReplyAndKeepsRetrySeparate(t *testing.T) {
	t.Parallel()
	service := NewAgentConversationService(newAgentConversationTestDB(t))
	ctx := context.Background()
	conversationID := uuid.NewString()
	const prompt = "List the failed jobs and diagnose them"
	const failure = "已取得查询结果，但未生成最终答复，请重试"
	run, err := service.PrepareRun(ctx, 12, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("failed-question", prompt))
	mustAgentTestNoError(t, err)
	reply := &AgentUIMessage{
		ID:   "failed-reply",
		Role: agentRoleAssistant,
		Parts: json.RawMessage(`[
			{"type":"tool-list_jobs","toolCallId":"list","state":"output-available","input":{},"output":{"items":[]}},
			{"type":"tool-get_job_diagnostic_snapshots","toolCallId":"diagnosis","state":"output-error","errorText":"query failed"}
		]`),
	}
	mustAgentTestNoError(t, service.CompleteRun(ctx, 12, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status: AgentRunStatusFailed, Message: reply, ErrorMessage: failure,
	}))

	history, err := service.GetMessages(ctx, 12, AgentIdentityUser, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(history), 2)
	if history[0].Run != nil {
		t.Fatalf("user message unexpectedly has run outcome %+v", history[0].Run)
	}
	failed := history[1]
	wantFailure := AgentMessageRun{ID: run.RunID, Status: AgentRunStatusFailed, Error: failure}
	if failed.Run == nil || *failed.Run != wantFailure || string(failed.Parts) != string(reply.Parts) {
		t.Fatalf("failed history entry = %+v, run = %+v, want parts and run %+v", failed, failed.Run, wantFailure)
	}

	retry, err := service.PrepareRun(ctx, 12, AgentIdentityUser, conversationID, &failed.ID, AgentRunModeAppend,
		agentTestUserMessagePointer("retry-question", prompt))
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(retry.Messages), 2)
	mustAgentTestEqual(t, retry.Messages[0].ID, "failed-question")
	mustAgentTestEqual(t, retry.Messages[1].ID, "retry-question")
	mustAgentTestNoError(t, service.CompleteRun(ctx, 12, AgentIdentityUser, retry.RunID, AgentRunCompletion{
		Status: AgentRunStatusCompleted, Message: testAgentAssistantPointer("retry-reply", "There are no failed jobs."),
	}))
	history, err = service.GetMessages(ctx, 12, AgentIdentityUser, conversationID)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(history), 4)
	if history[1].Run == nil || *history[1].Run != wantFailure {
		t.Fatalf("retry changed the failed reply outcome: %+v", history[1].Run)
	}
	wantRetry := AgentMessageRun{ID: retry.RunID, Status: AgentRunStatusCompleted}
	if history[3].Run == nil || *history[3].Run != wantRetry {
		t.Fatalf("retry outcome = %+v, want %+v", history[3].Run, wantRetry)
	}
}

func TestAgentFollowUpRetainsInterruptedPromptOnlyInItsAccount(t *testing.T) {
	t.Parallel()

	const originalAccount = 7
	cases := []struct {
		name        string
		status      string
		nextAccount uint
		mode        string
		largeAnswer bool
		wantPrompt  bool
	}{
		{name: "failed", status: AgentRunStatusFailed, nextAccount: originalAccount, mode: AgentRunModeAppend, wantPrompt: true},
		{name: "canceled", status: AgentRunStatusCanceled, nextAccount: originalAccount, mode: AgentRunModeAppend, wantPrompt: true},
		{name: "account changed after failure", status: AgentRunStatusFailed, nextAccount: 8, mode: AgentRunModeAppend},
		{name: "account changed after cancellation", status: AgentRunStatusCanceled, nextAccount: 8, mode: AgentRunModeAppend},
		{name: "original prompt replaced", status: AgentRunStatusFailed, nextAccount: originalAccount, mode: AgentRunModeReplace},
		{
			name: "large partial answer does not use the context budget", status: AgentRunStatusFailed,
			nextAccount: originalAccount, mode: AgentRunModeAppend, largeAnswer: true, wantPrompt: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewAgentConversationService(newAgentConversationTestDB(t))
			ctx := context.Background()
			conversationID := uuid.NewString()
			question := agentTestUserMessagePointer("original", "Find the available A100 nodes. "+strings.Repeat("x", 1024))
			previous, err := s.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
				question, AgentRunScope{AccountID: originalAccount})
			mustAgentTestNoError(t, err)

			partial := &AgentUIMessage{ID: "partial", Role: agentRoleAssistant, Parts: json.RawMessage(`[
				{"type":"text","text":"incomplete-answer"},
				{"type":"tool-list_nodes","toolCallId":"nodes","state":"output-available","output":{"node":"partial-tool-result"}}
			]`)}
			if tc.largeAnswer {
				partial = testAgentAssistantPointer(partial.ID, strings.Repeat("x", agentMaximumMessagePartsBytes-256))
			}
			mustAgentTestNoError(t, s.CompleteRun(ctx, 1, AgentIdentityUser, previous.RunID,
				AgentRunCompletion{Status: tc.status, Message: partial}))

			history, err := s.GetMessages(ctx, 1, AgentIdentityUser, conversationID)
			mustAgentTestNoError(t, err)
			mustAgentTestLength(t, len(history), 2)
			mustAgentTestEqual(t, history[0].ID, question.ID)
			mustAgentTestEqual(t, history[1].ID, partial.ID)

			var parentID *string
			if tc.mode == AgentRunModeAppend {
				parentID = &partial.ID
			}
			followUp := agentTestUserMessagePointer("follow-up", "What did I ask earlier?")
			next, err := s.PrepareRun(ctx, 1, AgentIdentityUser, conversationID, parentID, tc.mode,
				followUp, AgentRunScope{AccountID: tc.nextAccount})
			mustAgentTestNoError(t, err)
			if tc.wantPrompt {
				mustAgentTestLength(t, len(next.Messages), 2)
				mustAgentTestEqual(t, next.Messages[0].ID, question.ID)
				mustAgentTestEqual(t, string(next.Messages[0].Parts), string(question.Parts))
			} else {
				mustAgentTestLength(t, len(next.Messages), 1)
			}
			mustAgentTestEqual(t, next.Messages[len(next.Messages)-1].ID, followUp.ID)
		})
	}
}

func TestAgentPrepareRunRejectsStaleAppendAndAllowsExplicitReplacement(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	service := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()

	firstRun, err := service.PrepareRun(
		ctx, 21, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("user-1", "第一轮"),
	)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, service.CompleteRun(ctx, 21, AgentIdentityUser, firstRun.RunID, AgentRunCompletion{
		Status:  AgentRunStatusCompleted,
		Message: testAgentAssistantPointer("assistant-1", "第一轮回答"),
	}))

	_, err = service.PrepareRun(
		ctx, 21, AgentIdentityUser, conversationID, agentTestStringPointer("user-1"), AgentRunModeAppend,
		agentTestUserMessagePointer("stale-user", "过期页面发送"),
	)
	mustAgentTestError(t, err)

	replacement, err := service.PrepareRun(
		ctx, 21, AgentIdentityUser, conversationID, agentTestStringPointer("user-1"), AgentRunModeReplace,
		agentTestUserMessagePointer("replacement-user", "从这里重新开始"),
	)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(replacement.Messages), 2)
	mustAgentTestEqual(t, replacement.Messages[0].ID, "user-1")
	mustAgentTestEqual(t, replacement.Messages[1].ID, "replacement-user")
}

func TestAgentPrepareRunRejectsAnotherRunningTurn(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	service := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()

	firstRun, err := service.PrepareRun(
		ctx, 31, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("user-running", "第一轮仍在生成"),
	)
	mustAgentTestNoError(t, err)
	_, err = service.PrepareRun(
		ctx, 31, AgentIdentityUser, conversationID, agentTestStringPointer("user-running"), AgentRunModeAppend,
		agentTestUserMessagePointer("user-concurrent", "并发发送"),
	)
	mustAgentTestError(t, err)

	mustAgentTestNoError(t, service.CompleteRun(ctx, 31, AgentIdentityUser, firstRun.RunID, AgentRunCompletion{
		Status: AgentRunStatusCanceled,
	}))
	_, err = service.PrepareRun(
		ctx, 31, AgentIdentityUser, conversationID, agentTestStringPointer("user-running"), AgentRunModeAppend,
		agentTestUserMessagePointer("user-after-cancel", "取消后重试"),
	)
	mustAgentTestNoError(t, err)
}

func TestAgentPrepareRunExpiresUnrecoverableTurn(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	service := NewAgentConversationService(db)
	ctx := context.Background()
	conversationID := uuid.NewString()

	staleRun, err := service.PrepareRun(
		ctx, 32, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("user-stale", "不会完成的请求"),
	)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, db.Model(&model.AgentRun{}).
		Where("id = ?", staleRun.RunID).
		Update("started_at", time.Now().Add(-agentContextLifetime-time.Minute)).Error)

	_, err = service.PrepareRun(
		ctx, 32, AgentIdentityUser, conversationID, agentTestStringPointer("user-stale"), AgentRunModeAppend,
		agentTestUserMessagePointer("user-after-expiry", "继续提问"),
	)
	mustAgentTestNoError(t, err)

	var storedRun model.AgentRun
	mustAgentTestNoError(t, db.First(&storedRun, "id = ?", staleRun.RunID).Error)
	mustAgentTestEqual(t, storedRun.Status, AgentRunStatusFailed)
}

func TestAgentFailRunAfterRequestCancellationAllowsNextTurn(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	service := NewAgentConversationService(db)
	conversationID := uuid.NewString()
	run, err := service.PrepareRun(
		context.Background(), 33, AgentIdentityUser, conversationID, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("user-canceled", "Analyze this job"),
	)
	mustAgentTestNoError(t, err)
	checkedCleanup := false
	mustAgentTestNoError(t, db.Callback().Update().Before("gorm:update").Register("check_agent_cleanup_context", func(tx *gorm.DB) {
		deadline, ok := tx.Statement.Context.Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > agentRunFailureTimeout || tx.Statement.Context.Err() != nil {
			t.Error("run cleanup must use an independent, bounded context")
		}
		checkedCleanup = true
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mustAgentTestNoError(t, service.FailRun(ctx, 33, AgentIdentityUser, run.RunID, ctx.Err()))
	mustAgentTestNoError(t, db.Callback().Update().Remove("check_agent_cleanup_context"))
	if !checkedCleanup {
		t.Fatal("run cleanup did not update the database")
	}
	var storedRun model.AgentRun
	mustAgentTestNoError(t, db.First(&storedRun, "id = ?", run.RunID).Error)
	mustAgentTestEqual(t, storedRun.Status, AgentRunStatusFailed)
	mustAgentTestEqual(t, storedRun.ErrorMessage, context.Canceled.Error())
	nextRun, err := service.PrepareRun(
		context.Background(), 33, AgentIdentityUser, conversationID, agentTestStringPointer("user-canceled"), AgentRunModeAppend,
		agentTestUserMessagePointer("user-retry", "Hello"),
	)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(nextRun.Messages), 2)
	mustAgentTestEqual(t, nextRun.Messages[0].ID, "user-canceled")
	mustAgentTestEqual(t, nextRun.Messages[1].ID, "user-retry")
}

func TestAdminAgentConversationListSupportsPaginationAndFiltering(t *testing.T) {
	t.Parallel()
	db := newAgentConversationTestDB(t)
	mustAgentTestNoError(t, db.Exec(`
		CREATE TABLE users (
			id integer PRIMARY KEY,
			name text NOT NULL,
			nickname text NOT NULL
		)
	`).Error)
	mustAgentTestNoError(t, db.Exec(`
		INSERT INTO users (id, name, nickname) VALUES
			(41, 'alice', 'Alice'),
			(42, 'bob', 'Bob'),
			(43, 'charlie', 'Charlie')
	`).Error)
	now := time.Now()
	mustAgentTestNoError(t, db.Create(&[]model.AgentConversation{
		{ID: uuid.NewString(), UserID: 41, IdentityScope: string(AgentIdentityUser), Title: "Dataset help", CreatedAt: now, UpdatedAt: now},
		{ID: uuid.NewString(), UserID: 41, IdentityScope: string(AgentIdentityUser), Title: "Job help", CreatedAt: now, UpdatedAt: now},
		{ID: uuid.NewString(), UserID: 41, IdentityScope: string(AgentIdentityAdmin), Title: "Admin review", CreatedAt: now, UpdatedAt: now},
		{ID: uuid.NewString(), UserID: 42, IdentityScope: string(AgentIdentityAdmin), Title: "Cluster review", CreatedAt: now, UpdatedAt: now},
	}).Error)

	service := NewAgentConversationService(db)
	page, err := service.ListAllConversations(context.Background(), AdminAgentConversationQuery{
		Page: 1, PageSize: 1, Search: "bob", IdentityScope: AgentIdentityAdmin,
	})
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(page.Items), 1)
	if page.Total != 1 || page.Items[0].Username != "bob" || page.Items[0].IdentityScope != AgentIdentityAdmin {
		t.Fatalf("unexpected admin conversation page: %+v", page)
	}
	aliceUserPage, err := service.ListAllConversations(context.Background(), AdminAgentConversationQuery{
		Page: 1, PageSize: 20, UserID: 41, IdentityScope: AgentIdentityUser,
	})
	mustAgentTestNoError(t, err)
	if aliceUserPage.Total != 2 || len(aliceUserPage.Items) != 2 {
		t.Fatalf("unexpected user-scoped conversation page: %+v", aliceUserPage)
	}
	for _, item := range aliceUserPage.Items {
		if item.UserID != 41 || item.IdentityScope != AgentIdentityUser {
			t.Fatalf("conversation escaped the selected user identity: %+v", item)
		}
	}

	subjects, err := service.ListAdminSubjects(context.Background(), AdminAgentSubjectQuery{
		Page: 1, PageSize: 20, Search: "alice",
	})
	mustAgentTestNoError(t, err)
	if subjects.Total != 2 || len(subjects.Items) != 2 {
		t.Fatalf("expected separate user and admin subjects for alice: %+v", subjects)
	}

	userSubjects, err := service.ListAdminSubjects(context.Background(), AdminAgentSubjectQuery{
		Page: 1, PageSize: 20, IdentityScope: AgentIdentityUser,
	})
	mustAgentTestNoError(t, err)
	if userSubjects.Total != 1 || len(userSubjects.Items) != 1 ||
		userSubjects.Items[0].UserID != 41 || userSubjects.Items[0].ConversationCount != 2 {
		t.Fatalf("unexpected grouped user subjects: %+v", userSubjects)
	}
}

func newAgentConversationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{})
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, db.AutoMigrate(
		&model.AgentConversation{},
		&model.AgentRun{},
		&model.AgentMessage{},
	))
	return db
}

func testAgentMessage(id, role, text string) AgentUIMessage {
	parts, _ := json.Marshal([]map[string]string{{"type": "text", "text": text}})
	return AgentUIMessage{ID: id, Role: role, Parts: parts}
}

func testAgentAssistantPointer(id, text string) *AgentUIMessage {
	message := testAgentMessage(id, "assistant", text)
	return &message
}

func agentTestUserMessagePointer(id, text string) *AgentUIMessage {
	message := testAgentMessage(id, "user", text)
	return &message
}

func agentTestStringPointer(value string) *string {
	return &value
}

func mustAgentTestNoError(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func mustAgentTestError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
}

func mustAgentTestLength(t *testing.T, actual, expected int) {
	t.Helper()
	if actual != expected {
		t.Fatalf("length = %d, want %d", actual, expected)
	}
}

func mustAgentTestEqual(t *testing.T, actual, expected string) {
	t.Helper()
	if actual != expected {
		t.Fatalf("value = %q, want %q", actual, expected)
	}
}
