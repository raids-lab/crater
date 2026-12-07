package service

import (
	"bytes"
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
	auditToolSuccess    = "success"
	auditToolSuperseded = "superseded"
	auditRunUnconfirmed = "unconfirmed"
	auditUnavailable    = "unavailable"
	auditPartial        = "partial"
	auditAwaitingAction = "awaitingConfirmation"
)

type AdminAgentAuditDetail struct {
	Messages []AdminAgentAuditMessage `json:"messages"`
	Runs     []AdminAgentAuditRun     `json:"runs"`
	// UnattributedTools contains tools from earlier branches that have no known run.
	UnattributedTools []AdminAgentAuditTool `json:"unattributedTools,omitempty"`
}

type AdminAgentAuditMessage struct {
	ID            string                `json:"id"`
	Role          string                `json:"role"`
	Text          string                `json:"text"`
	ActionSummary string                `json:"actionSummary,omitempty"`
	RunID         string                `json:"runId,omitempty"`
	Tools         []AdminAgentAuditTool `json:"tools,omitempty"`
}

type AdminAgentAuditRun struct {
	ID               string                `json:"id"`
	TriggerMessageID string                `json:"triggerMessageId"`
	FormAssistance   bool                  `json:"formAssistance,omitempty"`
	Superseded       bool                  `json:"superseded,omitempty"`
	AccountID        uint                  `json:"accountId,omitempty"`
	AccountName      string                `json:"accountName,omitempty"`
	AccountNickname  string                `json:"accountNickname,omitempty"`
	Status           string                `json:"status"`
	StartedAt        int64                 `json:"startedAt,omitempty"`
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
	*AdminAgentAuditSubmission
}

// AdminAgentAuditSubmission exposes observed clone milestones without the form or confirmation token.
type AdminAgentAuditSubmission struct {
	CloneSourceJobName  string `json:"cloneSourceJobName,omitempty"`
	SubmissionStatus    string `json:"submissionStatus,omitempty" enums:"prepared,confirmed,submitting,submitted,failed,unknown,canceled"`
	SubmittedJobName    string `json:"submittedJobName,omitempty"`
	SubmissionErrorCode string `json:"submissionErrorCode,omitempty"`
	PreparedAt          int64  `json:"preparedAt,omitempty"`
	ConfirmedAt         int64  `json:"confirmedAt,omitempty"`
	SubmittedAt         int64  `json:"submittedAt,omitempty"`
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

// auditToolOutput keeps status fields and the classification of legacy truncated evidence.
type auditToolOutput struct {
	Application           string              `json:"application"`
	Status                string              `json:"status"`
	Succeeded             int                 `json:"succeeded"`
	AssistanceStatus      string              `json:"assistanceStatus"`
	PreparationAfterRunID string              `json:"preparationAfterRunId"`
	ExecutionStatus       string              `json:"executionStatus"`
	DataAvailability      string              `json:"dataAvailability"`
	Truncated             bool                `json:"truncated"`
	Submission            *AgentJobSubmission `json:"submission"`
	hasResult             bool
	truncationStatus      string
}

func (output *auditToolOutput) UnmarshalJSON(raw []byte) error {
	type fields auditToolOutput
	*output = auditToolOutput{hasResult: string(raw) != "null"}
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, (*fields)(output))
		if output.Truncated && output.ExecutionStatus == "" && output.DataAvailability == "" {
			output.truncationStatus = auditLegacyTruncationStatus(raw)
		}
	}
	return nil
}

type auditActionKey struct {
	messageID  string
	toolCallID string
}

type auditRunRecord struct {
	model.AgentRun
	AccountName     string
	AccountNickname string
}

func (s *AgentConversationService) GetAuditForAdmin(ctx context.Context, conversationID string) (*AdminAgentAuditDetail, error) {
	var runs []auditRunRecord
	var messages []model.AgentMessage
	// A completion changes the message and run together. Read both from one snapshot.
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ensureAdminAgentConversation(tx, conversationID); err != nil {
			return err
		}
		if err := tx.Model(&model.AgentRun{}).Select(
			"agent_runs.id", "trigger_message_id", "trigger_tool_call_id", "status", "started_at", "finished_at",
			"error_message", "account_id", "accounts.name AS account_name", "accounts.nickname AS account_nickname",
		).Joins("LEFT JOIN accounts ON accounts.id = agent_runs.account_id AND accounts.deleted_at IS NULL").
			Where("conversation_id = ?", conversationID).Order("started_at ASC, agent_runs.id ASC").Find(&runs).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent runs")
		}
		// Keep tool results for replaced turns, while the transcript remains the active branch.
		if err := tx.Select("id", "run_id", "role", "parts", "superseded_at").
			Where("conversation_id = ? AND role IN ?", conversationID, []string{agentRoleUser, agentRoleAssistant}).
			Order("sequence ASC").Find(&messages).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent audit messages")
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return buildAdminAgentAudit(runs, messages, time.Now()), nil
}

func buildAdminAgentAudit(runs []auditRunRecord, messages []model.AgentMessage, now time.Time) *AdminAgentAuditDetail {
	detail := &AdminAgentAuditDetail{
		Runs:     make([]AdminAgentAuditRun, len(runs)),
		Messages: make([]AdminAgentAuditMessage, 0, len(messages)),
	}
	runIndexes := make(map[string]int, len(runs))
	actionRuns := make(map[auditActionKey]*model.AgentRun)
	superseded := make(map[string]bool)
	for index := range messages {
		if messages[index].SupersededAt != nil {
			superseded[messages[index].ID] = true
		}
	}
	for index := range runs {
		record := &runs[index]
		run := &record.AgentRun
		auditRun := AdminAgentAuditRun{
			ID:               run.ID,
			TriggerMessageID: run.TriggerMessageID,
			FormAssistance:   run.TriggerToolCallID != "",
			Superseded:       superseded[run.TriggerMessageID],
			AccountID:        run.AccountID,
			AccountName:      record.AccountName,
			AccountNickname:  record.AccountNickname,
			Status:           auditRunStatus(run, now),
		}
		if !run.StartedAt.IsZero() {
			auditRun.StartedAt = run.StartedAt.UnixMilli()
		}
		if run.FinishedAt != nil && !run.FinishedAt.IsZero() {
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
	message *model.AgentMessage, runs []auditRunRecord, auditRuns []AdminAgentAuditRun,
	runIndexes map[string]int, actionRuns map[auditActionKey]*model.AgentRun,
) AdminAgentAuditMessage {
	auditMessage := AdminAgentAuditMessage{ID: message.ID, Role: message.Role, RunID: auditMessageRunID(message, runIndexes)}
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
		if auditMessage.ActionSummary == "" && message.SupersededAt == nil {
			auditMessage.ActionSummary = auditActionSummary(part)
		}
		tool := AdminAgentAuditTool{
			Name:             auditToolName(part.Kind),
			Status:           auditToolStatus(part.Kind, part.State, &part.Output),
			Reused:           part.State == agentToolStateAvailable && part.Output.ExecutionStatus == "reused",
			AssistanceStatus: auditFormAssistanceStatus(part, message.ID, actionRuns),
		}
		applyAuditJobSubmission(&tool, part)
		if runIndex, ok := auditToolRunIndex(part, message, runs, runIndexes); ok {
			if auditRuns[runIndex].Status == AgentRunStatusCanceled && (tool.Status == agentActionWaiting || tool.Status == auditAwaitingAction) {
				tool.Status = AgentRunStatusCanceled
			}
			auditRuns[runIndex].Tools = append(auditRuns[runIndex].Tools, tool)
			continue
		}
		auditMessage.Tools = append(auditMessage.Tools, tool)
	}
	auditMessage.Text = text.String()
	if strings.TrimSpace(auditMessage.Text) != "" {
		auditMessage.ActionSummary = ""
	}
	return auditMessage
}

func auditMessageRunID(message *model.AgentMessage, runIndexes map[string]int) string {
	if message.Role == agentRoleAssistant && message.RunID != nil {
		if _, ok := runIndexes[*message.RunID]; ok {
			return *message.RunID
		}
	}
	return ""
}

func auditActionSummary(part *auditMessagePart) string {
	if !isAgentConfirmationType(part.Kind) {
		return ""
	}
	var input struct {
		Reason  string `json:"reason"`
		Summary string `json:"summary"`
	}
	if json.Unmarshal(part.Input, &input) != nil {
		return ""
	}
	description := input.Reason
	if part.Kind == agentToolFormPatch {
		description = input.Summary
	}
	const maxActionSummary = 300
	return truncateString(strings.TrimSpace(description), maxActionSummary)
}

func applyAuditJobSubmission(tool *AdminAgentAuditTool, part *auditMessagePart) {
	if part.Kind != agentToolNavigate {
		return
	}
	var input agentActionInput
	if json.Unmarshal(part.Input, &input) != nil || !validAgentCloneInput(&input) {
		return
	}
	tool.Name = "prepare_job_clone"
	tool.AdminAgentAuditSubmission = &AdminAgentAuditSubmission{CloneSourceJobName: input.CloneJobName}
	submission := part.Output.Submission
	if submission == nil {
		if tool.Status == auditToolSuccess {
			tool.Status = agentActionWaiting
		}
		return
	}
	if submission.Phase == jobSubmitted {
		tool.SubmittedJobName = submission.JobName
	}
	tool.SubmissionStatus = submission.Phase
	tool.SubmissionErrorCode = submission.ErrorCode
	tool.PreparedAt, tool.ConfirmedAt, tool.SubmittedAt = submission.PreparedAt, submission.ConfirmedAt, submission.SubmittedAt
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
	part *auditMessagePart, message *model.AgentMessage, runs []auditRunRecord, runIndexes map[string]int,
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
		if !run.StartedAt.IsZero() && run.StartedAt.Before(now.Add(-agentContextLifetime)) {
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
		return auditUnavailable
	default:
		return auditUnknown
	}
}

func auditToolName(kind string) string {
	switch kind {
	case "tool-list_jobs", "tool-get_job_diagnostic_snapshot", "tool-get_job_diagnostic_snapshots",
		"tool-get_job_scheduling_diagnosis", "tool-list_nodes", "tool-get_node_capacity", "tool-get_cluster_capacity",
		"tool-get_gpu_utilization", "tool-get_job_resource_metrics", "tool-get_node_network_metrics",
		"tool-get_job_logs", "tool-get_account_queue",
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
	switch {
	case state == agentToolStateError:
		return auditToolError
	case state == "output-denied":
		return AgentRunStatusCanceled
	case state == "approval-requested", state == agentToolStatePending &&
		(kind == agentToolNavigate || kind == agentToolNavigateJob || kind == agentToolFormPatch):
		return auditAwaitingAction
	case state == agentToolStatePending, state == "input-streaming", state == "approval-responded":
		return agentActionWaiting
	case state == agentToolStateAvailable:
		return auditAvailableToolStatus(output)
	default:
		return auditUnknown
	}
}

func auditActionStatus(output *auditToolOutput) string {
	if output.Submission != nil {
		switch output.Submission.Phase {
		case jobPrepared:
			return auditAwaitingAction
		case jobConfirmed, jobSubmitting:
			return agentActionWaiting
		case jobSubmitted:
			return auditToolSuccess
		case jobSubmissionFailed:
			return auditToolError
		case jobSubmissionUnknown:
			return auditUnavailable
		case jobSubmissionCanceled:
			return AgentRunStatusCanceled
		}
	}
	switch output.Application {
	case agentPatchPending:
		return agentActionWaiting
	case agentPatchApplied:
		return auditToolSuccess
	case agentPatchFailed:
		return auditToolError
	case agentPatchCanceled:
		return AgentRunStatusCanceled
	}
	return ""
}

func auditAvailableToolStatus(output *auditToolOutput) string {
	if status := auditActionStatus(output); status != "" {
		return status
	}
	switch output.Status {
	case auditToolError:
		return auditToolError
	case "partial-error":
		// The diagnostic batch can report partial-error even when every job failed.
		if output.Succeeded > 0 {
			return auditPartial
		}
		return auditToolError
	case auditToolSuperseded:
		return auditToolSuperseded
	case agentActionRejected:
		return AgentRunStatusCanceled
	}
	switch output.ExecutionStatus {
	case AgentRunStatusFailed:
		return auditToolError
	case "skipped":
		return "skipped"
	case "", "executed", "reused":
	default:
		return auditUnknown
	}
	switch output.DataAvailability {
	case "complete":
		return auditToolSuccess
	case auditPartial, auditUnavailable:
		return output.DataAvailability
	case "":
		if output.ExecutionStatus == "" {
			return auditLegacyAvailableStatus(output)
		}
	}
	return auditUnknown
}

func auditLegacyAvailableStatus(output *auditToolOutput) string {
	switch {
	case !output.hasResult:
		return auditUnavailable
	case output.Status == auditPartial, output.Status == auditUnavailable:
		return output.Status
	case output.truncationStatus != "":
		return output.truncationStatus
	default:
		return auditToolSuccess
	}
}

// Legacy Runtime results keep whole list items or compact job diagnostics.
// An omission marker can also stand alone when the storage budget drops all evidence.
func auditLegacyTruncationStatus(raw []byte) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return auditUnknown
	}
	status := auditUnavailable
	for name, value := range fields {
		var fieldStatus string
		switch name {
		case "truncated", "notice", "total", "omitted", "observedAt", "status", "requested", "succeeded", "failed":
			continue
		case "items", "findings", "warnings", "events", "terminations":
			fieldStatus = auditRetainedCollectionStatus(value, '[')
		case "job":
			fieldStatus = auditRetainedCollectionStatus(value, '{')
		case "results":
			fieldStatus = auditRetainedBatchStatus(value)
		default:
			fieldStatus = auditUnknown
		}
		if fieldStatus == auditPartial {
			return auditPartial
		}
		if fieldStatus == auditUnknown {
			status = auditUnknown
		}
	}
	return status
}

func auditRetainedCollectionStatus(raw []byte, open byte) string {
	if len(raw) < 2 || raw[0] != open {
		return auditUnknown
	}
	if len(bytes.TrimSpace(raw[1:len(raw)-1])) > 0 {
		return auditPartial
	}
	return auditUnavailable
}

func auditRetainedBatchStatus(raw []byte) string {
	if len(raw) == 0 || raw[0] != '[' {
		return auditUnknown
	}
	var results []*struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	status := auditUnavailable
	if json.Unmarshal(raw, &results) != nil {
		status = auditUnknown
	}
	for _, result := range results {
		if result == nil {
			status = auditUnknown
		} else if len(result.Data) > 0 {
			return auditPartial
		}
	}
	return status
}
