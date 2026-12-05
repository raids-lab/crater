package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	auditUnknown   = "unknown"
	auditToolError = "error"
)

type AdminAgentAuditDetail struct {
	Messages []AdminAgentAuditMessage `json:"messages"`
	Runs     []AdminAgentAuditRun     `json:"runs"`
}

type AdminAgentAuditMessage struct {
	ID    string                `json:"id"`
	Role  string                `json:"role"`
	Text  string                `json:"text"`
	Tools []AdminAgentAuditTool `json:"tools,omitempty"`
}

type AdminAgentAuditRun struct {
	ID               string                `json:"id"`
	TriggerMessageID string                `json:"triggerMessageId"`
	Status           string                `json:"status"`
	StartedAt        int64                 `json:"startedAt"`
	FinishedAt       *int64                `json:"finishedAt,omitempty"`
	FailureReason    string                `json:"failureReason,omitempty"`
	Tools            []AdminAgentAuditTool `json:"tools,omitempty"`
}

type AdminAgentAuditTool struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

func (s *AgentConversationService) GetAuditForAdmin(ctx context.Context, conversationID string) (*AdminAgentAuditDetail, error) {
	var runs []model.AgentRun
	var messages []model.AgentMessage
	// A completion changes the message and run together. Read both from one snapshot.
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ensureAdminAgentConversation(tx, conversationID); err != nil {
			return err
		}
		if err := tx.Select(
			"id", "trigger_message_id", "trigger_tool_call_id", "status", "started_at", "finished_at", "error_message",
		).
			Where("conversation_id = ?", conversationID).Order("started_at ASC, id ASC").Find(&runs).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent runs")
		}
		// Keep tool results for replaced turns, while the transcript remains the active branch.
		if err := tx.Select("id", "run_id", "role", "parts", "superseded_at").
			Where("conversation_id = ?", conversationID).Order("sequence ASC").Find(&messages).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent audit messages")
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return buildAdminAgentAudit(runs, messages), nil
}

func buildAdminAgentAudit(runs []model.AgentRun, messages []model.AgentMessage) *AdminAgentAuditDetail {
	detail := &AdminAgentAuditDetail{
		Runs:     make([]AdminAgentAuditRun, len(runs)),
		Messages: make([]AdminAgentAuditMessage, 0, len(messages)),
	}
	runIndexes := make(map[string]int, len(runs))
	for index := range runs {
		run := &runs[index]
		auditRun := AdminAgentAuditRun{
			ID:               run.ID,
			TriggerMessageID: run.TriggerMessageID,
			Status:           auditRunStatus(run.Status),
			StartedAt:        run.StartedAt.UnixMilli(),
		}
		if run.FinishedAt != nil {
			finishedAt := run.FinishedAt.UnixMilli()
			auditRun.FinishedAt = &finishedAt
		}
		if run.Status == AgentRunStatusFailed {
			auditRun.FailureReason = auditFailureReason(run.ErrorMessage)
		}
		detail.Runs[index] = auditRun
		runIndexes[run.ID] = index
	}
	for index := range messages {
		message := &messages[index]
		auditMessage := summarizeAuditMessage(message, runs, detail.Runs, runIndexes)
		if message.SupersededAt == nil {
			detail.Messages = append(detail.Messages, auditMessage)
		}
	}
	return detail
}

func summarizeAuditMessage(
	message *model.AgentMessage, runs []model.AgentRun, auditRuns []AdminAgentAuditRun, runIndexes map[string]int,
) AdminAgentAuditMessage {
	auditMessage := AdminAgentAuditMessage{ID: message.ID, Role: message.Role}
	var parts []map[string]json.RawMessage
	_ = json.Unmarshal(message.Parts, &parts)
	var text strings.Builder
	actionRuns := auditActionRunIndexes(parts, message.ID, runs, runIndexes)
	for _, part := range parts {
		kind := agentPartString(part, "type")
		if kind == "text" && message.SupersededAt == nil {
			text.WriteString(agentPartString(part, "text"))
		}
		if message.Role != agentRoleAssistant || (!strings.HasPrefix(kind, "tool-") && kind != "dynamic-tool") {
			continue
		}
		var output agentActionOutput
		_ = json.Unmarshal(part["output"], &output)
		tool := AdminAgentAuditTool{
			Name:   auditToolName(kind),
			Status: auditToolStatus(kind, agentPartString(part, "state"), &output),
		}
		if kind == agentToolFormPatch {
			var input agentActionInput
			_ = json.Unmarshal(part["input"], &input)
			if index, ok := actionRuns[input.SourceToolCallID]; ok &&
				runs[index].Status == AgentRunStatusCompleted && output.Status != "superseded" {
				auditRuns[index].Tools = append(auditRuns[index].Tools, tool)
				continue
			}
			// Older proposals without an explicit run link stay with their message.
		} else if message.RunID != nil {
			if index, ok := runIndexes[*message.RunID]; ok {
				auditRuns[index].Tools = append(auditRuns[index].Tools, tool)
				continue
			}
		}
		auditMessage.Tools = append(auditMessage.Tools, tool)
	}
	auditMessage.Text = text.String()
	return auditMessage
}

func auditActionRunIndexes(
	parts []map[string]json.RawMessage, messageID string, runs []model.AgentRun, runIndexes map[string]int,
) map[string]int {
	// A form continuation appends its proposal to the original assistant message.
	// The navigation part stores the run ID for the latest continuation of that tool call.
	actionRuns := make(map[string]int)
	for _, part := range parts {
		if agentPartString(part, "type") != agentToolNavigate {
			continue
		}
		var output agentActionOutput
		_ = json.Unmarshal(part["output"], &output)
		callID := agentPartString(part, "toolCallId")
		if index, ok := runIndexes[output.RunID]; ok && callID != "" &&
			runs[index].TriggerMessageID == messageID && runs[index].TriggerToolCallID == callID {
			actionRuns[callID] = index
		}
	}
	return actionRuns
}

func auditRunStatus(status string) string {
	switch status {
	case AgentRunStatusRunning, AgentRunStatusCompleted, AgentRunStatusFailed, AgentRunStatusCanceled:
		return status
	default:
		return auditUnknown
	}
}

func auditFailureReason(errorMessage string) string {
	// Only return fixed categories. Stored errors can include credentials, endpoints and stack traces.
	switch text := strings.ToLower(errorMessage); {
	case strings.Contains(text, "未生成最终答复"):
		return "noAnswer"
	case strings.Contains(text, "请求超时"), strings.Contains(text, "context deadline exceeded"),
		strings.Contains(text, "agent run expired before completion"):
		return "timeout"
	case strings.Contains(text, "回答过长"), strings.Contains(text, "message storage limit"):
		return "responseTooLarge"
	case strings.Contains(text, "回答保存失败"), strings.Contains(text, "failed to save agent response"):
		return "saveFailed"
	case strings.Contains(text, "ai 服务或平台数据暂不可用"), strings.Contains(text, "failed to request agent runtime"):
		return "unavailable"
	default:
		return auditUnknown
	}
}

func auditToolName(kind string) string {
	switch kind {
	case "tool-list_jobs", "tool-get_job_diagnostic_snapshot", "tool-get_job_diagnostic_snapshots",
		"tool-get_job_scheduling_diagnosis", "tool-list_nodes", "tool-get_node_capacity", "tool-get_cluster_capacity",
		agentToolNavigate, agentToolNavigateJob, agentToolFormPatch:
		return strings.TrimPrefix(kind, "tool-")
	default:
		return auditUnknown
	}
}

func auditToolStatus(kind, state string, output *agentActionOutput) string {
	switch {
	case state == agentToolStateError, output.Status == auditToolError, output.Status == "partial-error",
		output.AssistanceStatus == AgentRunStatusFailed, output.AssistanceStatus == agentActionOptionsError:
		return auditToolError
	case state == "output-denied", output.Status == agentActionRejected, output.Status == "superseded",
		output.AssistanceStatus == AgentRunStatusCanceled:
		return AgentRunStatusCanceled
	case state == "approval-requested", state == agentToolStatePending &&
		(kind == agentToolNavigate || kind == agentToolNavigateJob || kind == agentToolFormPatch):
		return "awaitingConfirmation"
	case state == agentToolStatePending, state == "input-streaming", state == "approval-responded",
		output.AssistanceStatus == AgentRunStatusRunning, output.AssistanceStatus == agentActionWaiting,
		output.AssistanceStatus == agentActionProposed:
		return "waiting"
	case state == agentToolStateAvailable:
		return "success"
	default:
		return auditUnknown
	}
}
