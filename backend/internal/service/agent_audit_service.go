package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	auditUnknown        = "unknown"
	auditToolError      = "error"
	auditToolSuperseded = "superseded"
	auditRunUnconfirmed = "unconfirmed"
)

type AdminAgentAuditDetail struct {
	Messages []AdminAgentAuditMessage `json:"messages"`
	Runs     []AdminAgentAuditRun     `json:"runs"`
	// UnattributedTools contains tools from earlier branches that have no known run.
	UnattributedTools []AdminAgentAuditTool `json:"unattributedTools,omitempty"`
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
	FormAssistance   bool                  `json:"formAssistance,omitempty"`
	Status           string                `json:"status"`
	StartedAt        int64                 `json:"startedAt"`
	FinishedAt       *int64                `json:"finishedAt,omitempty"`
	FailureReason    string                `json:"failureReason,omitempty"`
	Tools            []AdminAgentAuditTool `json:"tools,omitempty"`
}

type AdminAgentAuditTool struct {
	Name   string `json:"name"`
	Status string `json:"status" enums:"waiting,success,error,canceled,superseded,awaitingConfirmation,skipped,partial,unavailable,unknown"`
	Reused bool   `json:"reused,omitempty"`
	// AssistanceStatus summarizes the current preparation before its continuation exists.
	AssistanceStatus string `json:"assistanceStatus,omitempty" enums:"waiting,options-error,skipped"`
}

type auditMessagePart struct {
	Kind          string          `json:"type"`
	ToolCallID    string          `json:"toolCallId"`
	State         string          `json:"state"`
	Text          string          `json:"text"`
	ProposalRunID string          `json:"proposalRunId"`
	Input         json.RawMessage `json:"input"`
	Output        auditToolOutput `json:"output"`
}

// auditToolOutput reads only status fields from object results.
type auditToolOutput struct {
	Status                string `json:"status"`
	AssistanceStatus      string `json:"assistanceStatus"`
	PreparationAfterRunID string `json:"preparationAfterRunId"`
	ExecutionStatus       string `json:"executionStatus"`
	DataAvailability      string `json:"dataAvailability"`
}

func (output *auditToolOutput) UnmarshalJSON(raw []byte) error {
	type fields auditToolOutput
	*output = auditToolOutput{}
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, (*fields)(output))
	}
	return nil
}

type auditActionKey struct {
	messageID  string
	toolCallID string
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
	return buildAdminAgentAudit(runs, messages, time.Now()), nil
}

func buildAdminAgentAudit(runs []model.AgentRun, messages []model.AgentMessage, now time.Time) *AdminAgentAuditDetail {
	detail := &AdminAgentAuditDetail{
		Runs:     make([]AdminAgentAuditRun, len(runs)),
		Messages: make([]AdminAgentAuditMessage, 0, len(messages)),
	}
	runIndexes := make(map[string]int, len(runs))
	actionRuns := make(map[auditActionKey]*model.AgentRun)
	for index := range runs {
		run := &runs[index]
		auditRun := AdminAgentAuditRun{
			ID:               run.ID,
			TriggerMessageID: run.TriggerMessageID,
			FormAssistance:   run.TriggerToolCallID != "",
			Status:           auditRunStatus(run, now),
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
		if run.TriggerToolCallID != "" {
			key := auditActionKey{run.TriggerMessageID, run.TriggerToolCallID}
			// Runs are ordered by start time. An active continuation owns the action.
			if previous := actionRuns[key]; previous == nil || previous.Status != AgentRunStatusRunning {
				actionRuns[key] = run
			}
		}
	}
	for index := range messages {
		message := &messages[index]
		auditMessage := summarizeAuditMessage(message, runs, detail.Runs, runIndexes, actionRuns)
		if message.SupersededAt == nil {
			detail.Messages = append(detail.Messages, auditMessage)
		} else {
			detail.UnattributedTools = append(detail.UnattributedTools, auditMessage.Tools...)
		}
	}
	return detail
}

func summarizeAuditMessage(
	message *model.AgentMessage, runs []model.AgentRun, auditRuns []AdminAgentAuditRun,
	runIndexes map[string]int, actionRuns map[auditActionKey]*model.AgentRun,
) AdminAgentAuditMessage {
	auditMessage := AdminAgentAuditMessage{ID: message.ID, Role: message.Role}
	var parts []auditMessagePart
	_ = json.Unmarshal(message.Parts, &parts)
	var text strings.Builder
	for index := range parts {
		part := &parts[index]
		if part.Kind == "text" && message.SupersededAt == nil {
			text.WriteString(part.Text)
		}
		if message.Role != agentRoleAssistant || (!strings.HasPrefix(part.Kind, "tool-") && part.Kind != "dynamic-tool") {
			continue
		}
		tool := AdminAgentAuditTool{
			Name:             auditToolName(part.Kind),
			Status:           auditToolStatus(part.Kind, part.State, &part.Output),
			Reused:           part.State == agentToolStateAvailable && part.Output.ExecutionStatus == "reused",
			AssistanceStatus: auditFormAssistanceStatus(part, message.ID, actionRuns),
		}
		if runIndex, ok := auditToolRunIndex(part, message, runs, runIndexes); ok {
			auditRuns[runIndex].Tools = append(auditRuns[runIndex].Tools, tool)
			continue
		}
		auditMessage.Tools = append(auditMessage.Tools, tool)
	}
	auditMessage.Text = text.String()
	return auditMessage
}

func auditFormAssistanceStatus(part *auditMessagePart, messageID string, actionRuns map[auditActionKey]*model.AgentRun) string {
	if part.Kind != agentToolNavigate || part.ToolCallID == "" ||
		part.State != agentToolStateAvailable || part.Output.Status != agentActionAccepted {
		return ""
	}
	// Only preparation saved after the latest finished continuation can belong to a new attempt.
	if run := actionRuns[auditActionKey{messageID, part.ToolCallID}]; run != nil &&
		(!isTerminalRunStatus(run.Status) || part.Output.PreparationAfterRunID != run.ID) {
		return ""
	}
	switch part.Output.AssistanceStatus {
	case agentActionWaiting, agentActionOptionsError, agentActionSkipped:
		var input struct {
			AssistForm bool `json:"assistForm"`
		}
		if json.Unmarshal(part.Input, &input) == nil && input.AssistForm {
			return part.Output.AssistanceStatus
		}
	}
	return ""
}

func auditToolRunIndex(
	part *auditMessagePart, message *model.AgentMessage, runs []model.AgentRun, runIndexes map[string]int,
) (int, bool) {
	if part.Kind == agentToolFormPatch {
		var input *agentActionInput
		if json.Unmarshal(part.Input, &input) != nil || input == nil {
			return 0, false
		}
		if input.SourceToolCallID != "" {
			index, ok := runIndexes[part.ProposalRunID]
			if !ok {
				return 0, false
			}
			run := &runs[index]
			return index, run.TriggerMessageID == message.ID &&
				run.TriggerToolCallID == input.SourceToolCallID && run.Status == AgentRunStatusCompleted
		}
	}
	if message.RunID == nil {
		return 0, false
	}
	index, ok := runIndexes[*message.RunID]
	return index, ok
}

func auditRunStatus(run *model.AgentRun, now time.Time) string {
	switch run.Status {
	case AgentRunStatusRunning:
		if run.StartedAt.Before(now.Add(-agentContextLifetime)) {
			return auditRunUnconfirmed
		}
		return AgentRunStatusRunning
	case AgentRunStatusCompleted, AgentRunStatusFailed, AgentRunStatusCanceled:
		return run.Status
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
		"tool-get_gpu_utilization", "tool-get_job_resource_metrics", "tool-get_job_logs", "tool-get_account_queue",
		"tool-get_resource_quota", "tool-get_node_health", "tool-list_models", "tool-list_datasets", "tool-list_images",
		"tool-get_storage_quota", "tool-get_job_detail", "tool-find_job_by_pod", "tool-list_job_pods",
		"tool-check_job_admission", "tool-estimate_job_cost", "tool-list_job_templates", "tool-get_job_template",
		"tool-get_model_detail", "tool-get_dataset_detail", "tool-get_image_detail", "tool-list_download_tasks",
		"tool-list_storage_files", "tool-get_file_metadata", "tool-get_current_account", "tool-list_my_accounts",
		"tool-get_account_resource_usage", "tool-get_billing_summary", "tool-get_resource_prices",
		"tool-get_billing_history", "tool-get_platform_info", "tool-get_platform_policies", "tool-list_approval_orders",
		"tool-get_approval_order", "tool-list_admin_accounts", "tool-list_admin_users", "tool-list_tensorboards",
		"tool-get_tensorboard_source_config",
		agentToolNavigate, agentToolNavigateJob, agentToolFormPatch:
		return strings.TrimPrefix(kind, "tool-")
	default:
		return auditUnknown
	}
}

func auditToolStatus(kind, state string, output *auditToolOutput) string {
	outputStatus := output.Status
	switch {
	case state == agentToolStateError, outputStatus == auditToolError, outputStatus == "partial-error":
		return auditToolError
	case outputStatus == auditToolSuperseded:
		return auditToolSuperseded
	case state == "output-denied", outputStatus == agentActionRejected:
		return AgentRunStatusCanceled
	case state == "approval-requested", state == agentToolStatePending &&
		(kind == agentToolNavigate || kind == agentToolNavigateJob || kind == agentToolFormPatch):
		return "awaitingConfirmation"
	case state == agentToolStatePending, state == "input-streaming", state == "approval-responded":
		return "waiting"
	case state == agentToolStateAvailable:
		return auditAvailableToolStatus(output)
	default:
		return auditUnknown
	}
}

func auditAvailableToolStatus(output *auditToolOutput) string {
	switch output.ExecutionStatus {
	case "failed":
		return auditToolError
	case "skipped":
		return "skipped"
	case "", "executed", "reused":
	default:
		return auditUnknown
	}
	switch output.DataAvailability {
	case "complete":
		return "success"
	case "partial", "unavailable":
		return output.DataAvailability
	case "":
		if output.ExecutionStatus == "" {
			return "success" // Legacy tools and confirmed actions have no execution envelope.
		}
	}
	return auditUnknown
}
