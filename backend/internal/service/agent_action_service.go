package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	agentToolStatePending   = "input-available"
	agentToolNavigate       = "tool-navigate_to_page"
	agentToolNavigateJob    = "tool-navigate_to_job_detail"
	agentToolFormPatch      = "tool-propose_form_patch"
	agentActionAccepted     = "accepted"
	agentActionRejected     = "rejected"
	agentActionWaiting      = "waiting"
	agentActionOptionsError = "options-error"
	agentActionProposed     = "proposed"
	agentActionSkipped      = "skipped"
	agentPatchPending       = "pending"
	agentPatchApplied       = "applied"
	agentPatchFailed        = "failed"
	agentPatchCanceled      = "canceled"

	agentProposalRunIDKey         = "proposalRunId"
	agentPreparationAfterRunIDKey = "preparationAfterRunId"
)

type agentActionInput struct {
	Path             string `json:"path"`
	AssistForm       bool   `json:"assistForm"`
	CapabilityID     string `json:"capabilityId"`
	InstanceID       string `json:"instanceId"`
	SchemaVersion    uint   `json:"schemaVersion"`
	SourceToolCallID string `json:"sourceToolCallId"`
	CloneJobName     string `json:"cloneJobName"`
	CloneEdit        bool   `json:"cloneEdit"`
}

type agentActionOutput struct {
	Application           string              `json:"application,omitempty"`
	ChangedPaths          []string            `json:"changedPaths,omitempty"`
	Status                string              `json:"status"`
	AssistanceStatus      string              `json:"assistanceStatus,omitempty"`
	Path                  string              `json:"path,omitempty"`
	CapabilityID          string              `json:"capabilityId,omitempty"`
	InstanceID            string              `json:"instanceId,omitempty"`
	FormReady             bool                `json:"formReady"`
	RunID                 string              `json:"runId,omitempty"`
	PreparationAfterRunID string              `json:"preparationAfterRunId,omitempty"`
	Submission            *AgentJobSubmission `json:"submission,omitempty"`
}

func decodeAgentActions(raw []byte) ([]map[string]json.RawMessage, error) {
	var parts []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, bizerr.Internal.ServiceError.Wrap(err, "failed to decode Agent actions")
	}
	return parts, nil
}

func agentPartString(part map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(part[key], &value)
	return value
}

func agentActionIndex(parts []map[string]json.RawMessage, id string) int {
	for index, part := range parts {
		if agentPartString(part, "toolCallId") == id {
			return index
		}
	}
	return -1
}

func agentNavigationUnfinished(part map[string]json.RawMessage) bool {
	if agentPartString(part, "type") != agentToolNavigate && agentPartString(part, "type") != agentToolNavigateJob {
		return false
	}
	if agentPartString(part, "state") == agentToolStatePending {
		return true
	}
	var input agentActionInput
	var output agentActionOutput
	_ = json.Unmarshal(part["input"], &input)
	_ = json.Unmarshal(part["output"], &output)
	return input.AssistForm && agentActionHasFormRoute(input.Path) && output.Status == agentActionAccepted &&
		output.AssistanceStatus != AgentRunStatusCompleted && output.AssistanceStatus != agentActionSkipped
}

func setAgentActionStatus(parts []map[string]json.RawMessage, id, status, runID string) {
	index := agentActionIndex(parts, id)
	if index < 0 {
		return
	}
	var output map[string]json.RawMessage
	if json.Unmarshal(parts[index]["output"], &output) != nil || output == nil {
		output = make(map[string]json.RawMessage)
	}
	output["assistanceStatus"] = mustMarshalJSON(status)
	if runID != "" {
		output["runId"] = mustMarshalJSON(runID)
		delete(output, agentPreparationAfterRunIDKey)
	}
	encoded, _ := json.Marshal(output)
	parts[index]["output"] = encoded
}

func prepareAgentActionContinuation(
	ctx context.Context, tx *gorm.DB, userID uint, identity AgentIdentity, conversationID string,
	parentID *string, candidate *AgentUIMessage, prepared *PreparedAgentRun, scope AgentRunScope,
) error {
	if err := ensureOwnedAgentConversation(ctx, tx, userID, identity, conversationID); err != nil {
		return err
	}
	if err := ensureNoRunningAgentRun(ctx, tx, conversationID); err != nil {
		return err
	}
	active, err := activeAgentMessages(ctx, tx, conversationID)
	if err != nil {
		return err
	}
	if len(active) == 0 || parentID == nil || *parentID != candidate.ID || active[len(active)-1].ID != candidate.ID {
		return agentConversationChanged()
	}
	message := &active[len(active)-1]
	if err := ensureAgentActionAccount(tx, message, scope.AccountID); err != nil {
		return err
	}
	parts, err := decodeAgentActions(message.Parts)
	if err != nil {
		return err
	}
	index := agentActionIndex(parts, scope.ToolCallID)
	if index < 0 || agentPartString(parts[index], "type") != agentToolNavigate {
		return agentConversationChanged()
	}
	if err := validateAgentContinuationTarget(parts, index, scope); err != nil {
		return err
	}
	var input agentActionInput
	_ = json.Unmarshal(parts[index]["input"], &input)
	if validAgentCloneInput(&input) {
		cancelAgentFormPatches(parts, scope.ToolCallID)
	} else if err := ensureAgentActionNotCompleted(tx, message, scope); err != nil {
		return err
	}
	return startAgentActionRun(tx, message, parts, active, userID, identity, scope, prepared)
}

func startAgentActionRun(
	tx *gorm.DB, message *model.AgentMessage, parts []map[string]json.RawMessage,
	active []model.AgentMessage, userID uint, identity AgentIdentity, scope AgentRunScope, prepared *PreparedAgentRun,
) error {
	runID := uuid.NewString()
	for _, part := range parts {
		var proposal agentActionInput
		_ = json.Unmarshal(part["input"], &proposal)
		if agentPartString(part, "type") == agentToolFormPatch && proposal.SourceToolCallID == scope.ToolCallID &&
			agentPartString(part, "state") == agentToolStatePending {
			part["state"] = mustMarshalJSON(agentToolStateAvailable)
			part["output"] = json.RawMessage(`{"status":"superseded"}`)
		}
	}
	setAgentActionStatus(parts, scope.ToolCallID, AgentRunStatusRunning, runID)
	encoded, err := encodeAgentMessageParts(parts)
	if err != nil {
		return err
	}
	message.Parts = datatypes.JSON(encoded)
	if err := tx.Model(message).Update("parts", message.Parts).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to start Agent action")
	}
	formContext, err := json.Marshal(scope.PageContext)
	if err != nil {
		return bizerr.BadRequest.ParameterError.Wrap(err, "invalid Agent action context")
	}
	run := model.AgentRun{ID: runID, ConversationID: message.ConversationID, UserID: userID, IdentityScope: string(identity),
		TriggerMessageID: message.ID, TriggerToolCallID: scope.ToolCallID, AccountID: scope.AccountID,
		Context: datatypes.JSON(formContext), Status: AgentRunStatusRunning, StartedAt: time.Now()}
	if err := tx.Create(&run).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to create Agent action run")
	}
	prepared.RunID, prepared.AccountID, prepared.ContinuationToolCallID = runID, scope.AccountID, scope.ToolCallID
	prepared.Messages, err = scopedAgentContext(tx, trimAgentContext(active), scope.AccountID)
	return err
}

func scopedAgentContext(tx *gorm.DB, records []model.AgentMessage, accountID uint) ([]AgentUIMessage, error) {
	if accountID == 0 {
		return messageRecordsToDTO(records), nil
	}
	ids := make([]string, 0, len(records))
	for index := range records {
		record := &records[index]
		if record.RunID != nil {
			ids = append(ids, *record.RunID)
		}
	}
	var runs []model.AgentRun
	if len(ids) > 0 {
		if err := tx.Where("id IN ?", ids).Find(&runs).Error; err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to scope Agent context")
		}
	}
	byID := make(map[string]*model.AgentRun)
	for index := range runs {
		byID[runs[index].ID] = &runs[index]
	}
	result := messageRecordsToDTO(records)
	for index := range records {
		record := &records[index]
		if record.Role != agentRoleAssistant {
			continue
		}
		run := &model.AgentRun{}
		if record.RunID != nil && byID[*record.RunID] != nil {
			run = byID[*record.RunID]
		}
		if run.AccountID != accountID {
			result[index].Parts = json.RawMessage(`[{"type":"text","text":"Earlier account evidence omitted; query again in the current account."}]`)
		}
		metadata, _ := json.Marshal(map[string]any{"agentAccountId": run.AccountID, "agentObservedAt": run.StartedAt, "agentRunId": run.ID})
		result[index].Metadata = metadata
	}
	return result, nil
}

func saveAgentActionProposal(
	ctx context.Context, tx *gorm.DB, run *model.AgentRun, trigger *model.AgentMessage, message *AgentUIMessage,
) error {
	before, err := decodeAgentActions(trigger.Parts)
	if err != nil {
		return err
	}
	after, err := decodeAgentActions(message.Parts)
	if err != nil {
		return err
	}
	if len(after) < len(before) {
		return bizerr.BadRequest.ParameterError.New("Agent continuation lost previous actions")
	}
	status := AgentRunStatusCompleted
	for _, part := range after[len(before):] {
		if agentPartString(part, "type") == agentToolFormPatch {
			var input agentActionInput
			_ = json.Unmarshal(part["input"], &input)
			if input.SourceToolCallID != run.TriggerToolCallID {
				return bizerr.BadRequest.ParameterError.New("Agent proposal action does not match")
			}
			// Later continuations change the navigation output but keep this proposal.
			part[agentProposalRunIDKey] = mustMarshalJSON(run.ID)
			status = agentActionProposed
		}
		before = append(before, part)
	}
	setAgentActionStatus(before, run.TriggerToolCallID, status, run.ID)
	encoded, err := encodeAgentMessageParts(before)
	if err != nil {
		return err
	}
	if err := tx.WithContext(ctx).Model(trigger).Update("parts", datatypes.JSON(encoded)).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to save Agent action proposal")
	}
	return nil
}

func finishAgentAction(ctx context.Context, tx *gorm.DB, run *model.AgentRun, status string) error {
	if run.TriggerToolCallID == "" || status == AgentRunStatusCompleted {
		return nil
	}
	var message model.AgentMessage
	if err := tx.Where("id = ?", run.TriggerMessageID).First(&message).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent action result")
	}
	parts, err := decodeAgentActions(message.Parts)
	if err != nil {
		return err
	}
	setAgentActionStatus(parts, run.TriggerToolCallID, status, run.ID)
	encoded, err := encodeAgentMessageParts(parts)
	if err != nil {
		return err
	}
	if err := tx.WithContext(ctx).Model(&message).Update("parts", datatypes.JSON(encoded)).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to save Agent action result")
	}
	return nil
}

func mergeScopedAgentToolOutput(ctx context.Context, tx *gorm.DB, message *model.AgentMessage, result *AgentToolOutput) ([]byte, error) {
	origin, err := readAgentActionOrigin(tx.WithContext(ctx), message)
	if err != nil {
		return nil, err
	}
	parts, err := decodeAgentActions(message.Parts)
	if err != nil {
		return nil, err
	}
	index := agentActionIndex(parts, result.ToolCallID)
	if index < 0 || !isAgentConfirmationPart(parts[index]["type"]) {
		return nil, bizerr.NotFound.DataBaseNotFound.New("Agent action not found")
	}
	part := parts[index]
	var input agentActionInput
	_ = json.Unmarshal(part["input"], &input)
	incoming, err := decodeAgentConfirmation(result)
	if err != nil {
		return nil, err
	}
	if origin.AccountID != result.AccountID {
		if !isAgentActionCancellation(incoming) {
			return nil, bizerr.Conflict.ResourceStatusError.New("Agent action account changed; skip it or send a new request")
		}
		return cancelOtherAccountActions(tx, message, origin.AccountID, parts)
	}
	if err := applyScopedAgentToolOutput(tx, message, origin, parts, index, &input, incoming, result); err != nil {
		return nil, err
	}
	return encodeAgentMessageParts(parts)
}

func applyScopedAgentToolOutput(tx *gorm.DB, message *model.AgentMessage, origin *model.AgentRun,
	parts []map[string]json.RawMessage, index int, input *agentActionInput, incoming *agentActionOutput, result *AgentToolOutput,
) error {
	part := parts[index]
	if incoming.Submission != nil {
		if agentPartString(part, "type") != agentToolNavigate || !validAgentCloneInput(input) ||
			origin.IdentityScope != string(AgentIdentityUser) {
			return bizerr.BadRequest.ParameterError.New("Agent action does not support submission")
		}
		return updateAgentJobSubmission(tx, origin, parts, index, input, result, incoming.Submission)
	}
	if agentPartString(part, "type") == agentToolFormPatch && input.SourceToolCallID != "" {
		if navigation := agentActionIndex(parts, input.SourceToolCallID); navigation >= 0 {
			var source agentActionInput
			_ = json.Unmarshal(parts[navigation]["input"], &source)
			if validAgentCloneInput(&source) {
				return updateClonePatch(tx, message, origin, parts[navigation], part, input, incoming, result.PageContext)
			}
		}
	}
	if ignoreResolvedAgentAction(part, input, incoming) {
		return nil
	}
	return applyAgentActionOutput(tx, message, origin, parts, index, input, incoming, result)
}

func decodeAgentConfirmation(result *AgentToolOutput) (*agentActionOutput, error) {
	var output agentActionOutput
	if result.State != agentToolStateAvailable || json.Unmarshal(result.Output, &output) != nil {
		return nil, bizerr.BadRequest.ParameterError.New("invalid Agent confirmation result")
	}
	if output.Status != agentActionAccepted && output.Status != agentActionRejected {
		return nil, bizerr.BadRequest.ParameterError.New("invalid Agent confirmation status")
	}
	return &output, nil
}

func ignoreResolvedAgentAction(part map[string]json.RawMessage, input *agentActionInput, incoming *agentActionOutput) bool {
	if agentPartString(part, "state") == agentToolStatePending {
		return false
	}
	var previous agentActionOutput
	_ = json.Unmarshal(part["output"], &previous)
	if agentPartString(part, "type") != agentToolNavigate || !input.AssistForm || previous.Status != agentActionAccepted {
		return true
	}
	switch previous.AssistanceStatus {
	case AgentRunStatusRunning, AgentRunStatusCompleted, agentActionSkipped:
		return true
	case agentActionProposed:
		return incoming.AssistanceStatus != agentActionSkipped
	default:
		return false
	}
}

func ensureAgentActionOrder(parts []map[string]json.RawMessage, index int) error {
	for _, prior := range parts[:index] {
		if agentNavigationUnfinished(prior) {
			return bizerr.Conflict.ResourceStatusError.New("complete or skip the earlier Agent action first")
		}
	}
	return nil
}

func validateAgentProposalBinding(tx *gorm.DB, message *model.AgentMessage, origin *model.AgentRun,
	input *agentActionInput, page *AgentPageContext,
) error {
	binding := *origin
	if input.SourceToolCallID != "" {
		binding = model.AgentRun{}
		if err := tx.Where("conversation_id = ? AND trigger_message_id = ? AND trigger_tool_call_id = ? AND status = ?",
			message.ConversationID, message.ID, input.SourceToolCallID, AgentRunStatusCompleted).
			Order("started_at DESC").First(&binding).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent form binding")
		}
	}
	var stored AgentPageContext
	if json.Unmarshal(binding.Context, &stored) != nil || stored.Form == nil || page == nil || page.Form == nil {
		return bizerr.Conflict.ResourceStatusError.New("Agent form context is unavailable; regenerate suggestions")
	}
	if page.Route != stored.Route || page.Form.InstanceID != input.InstanceID || stored.Form.InstanceID != input.InstanceID ||
		page.Form.CapabilityID != input.CapabilityID || stored.Form.CapabilityID != input.CapabilityID ||
		page.Form.SchemaVersion != input.SchemaVersion || stored.Form.SchemaVersion != input.SchemaVersion {
		return bizerr.Conflict.ResourceStatusError.New("Agent form changed; regenerate suggestions for the current form")
	}
	return nil
}

func applyAgentActionOutput(tx *gorm.DB, message *model.AgentMessage, origin *model.AgentRun,
	parts []map[string]json.RawMessage, index int, input *agentActionInput, incoming *agentActionOutput, result *AgentToolOutput,
) error {
	part := parts[index]
	kind := agentPartString(part, "type")
	if kind == agentToolNavigate || kind == agentToolNavigateJob {
		if err := ensureAgentActionOrder(parts, index); err != nil {
			return err
		}
	}
	if kind == agentToolFormPatch && incoming.Status == agentActionAccepted {
		if err := validateAgentProposalBinding(tx, message, origin, input, result.PageContext); err != nil {
			return err
		}
	}
	part["output"] = result.Output
	if kind == agentToolNavigate && incoming.Status == agentActionAccepted {
		if err := applyAgentNavigationOutput(tx, message, part, input, incoming, result.ToolCallID); err != nil {
			return err
		}
	}
	part["state"] = mustMarshalJSON(agentToolStateAvailable)
	updateAgentActionDependencies(parts, kind, input, incoming, result.ToolCallID)
	return nil
}

func applyAgentNavigationOutput(tx *gorm.DB, message *model.AgentMessage, part map[string]json.RawMessage,
	input *agentActionInput, incoming *agentActionOutput, toolCallID string,
) error {
	if input.CloneJobName != "" && !validAgentCloneInput(input) {
		return bizerr.BadRequest.ParameterError.New("invalid Agent job clone")
	}
	if incoming.Path != input.Path {
		return bizerr.BadRequest.ParameterError.New("Agent navigation destination does not match")
	}
	if !input.AssistForm {
		return nil
	}
	if incoming.AssistanceStatus != agentActionSkipped && incoming.AssistanceStatus != agentActionOptionsError {
		incoming.AssistanceStatus = agentActionWaiting
	}
	priorRunID, err := precedingAgentActionRunID(tx, message, toolCallID)
	if err != nil {
		return err
	}
	// Only a server-side continuation may attach a Run to the current outcome.
	incoming.RunID, incoming.PreparationAfterRunID = "", priorRunID
	return recordAgentActionOutput(part, incoming)
}

func recordAgentActionOutput(part map[string]json.RawMessage, output *agentActionOutput) error {
	raw, err := json.Marshal(output)
	if err != nil {
		return bizerr.Internal.ServiceError.Wrap(err, "failed to encode Agent action outcome")
	}
	part["output"] = raw
	return nil
}

func precedingAgentActionRunID(tx *gorm.DB, message *model.AgentMessage, toolCallID string) (string, error) {
	var latest model.AgentRun
	err := tx.Select("id", "status").Where("conversation_id = ? AND trigger_message_id = ? AND trigger_tool_call_id = ?",
		message.ConversationID, message.ID, toolCallID).Order("started_at DESC, id DESC").Limit(1).Find(&latest).Error
	if err != nil {
		return "", bizerr.Internal.DatabaseError.Wrap(err, "failed to associate Agent form preparation")
	}
	if isTerminalRunStatus(latest.Status) {
		return latest.ID, nil
	}
	return "", nil
}

func updateAgentActionDependencies(parts []map[string]json.RawMessage, kind string,
	input *agentActionInput, incoming *agentActionOutput, toolCallID string,
) {
	if kind == agentToolNavigate && incoming.AssistanceStatus == agentActionSkipped {
		cancelAgentFormPatches(parts, toolCallID)
	}
	if kind == agentToolFormPatch && input.SourceToolCallID != "" {
		status := agentActionSkipped
		if incoming.Status == agentActionAccepted {
			status = AgentRunStatusCompleted
		}
		setAgentActionStatus(parts, input.SourceToolCallID, status, "")
	}
}

func cancelAgentFormPatches(parts []map[string]json.RawMessage, navigationID string) {
	for _, patch := range parts {
		if agentPartString(patch, "type") != agentToolFormPatch {
			continue
		}
		var input agentActionInput
		_ = json.Unmarshal(patch["input"], &input)
		if input.SourceToolCallID != navigationID {
			continue
		}
		var output agentActionOutput
		_ = json.Unmarshal(patch["output"], &output)
		switch {
		case agentPartString(patch, "state") == agentToolStatePending:
			patch["state"] = mustMarshalJSON(agentToolStateAvailable)
			patch["output"] = json.RawMessage(`{"status":"rejected"}`)
		case output.Application == agentPatchPending:
			output.Application = agentPatchCanceled
			_ = recordAgentActionOutput(patch, &output)
		}
	}
}

func updateClonePatch(tx *gorm.DB, message *model.AgentMessage, origin *model.AgentRun,
	navigation, patch map[string]json.RawMessage, input *agentActionInput, incoming *agentActionOutput, page *AgentPageContext,
) error {
	var source, previous agentActionOutput
	_ = json.Unmarshal(navigation["output"], &source)
	_ = json.Unmarshal(patch["output"], &previous)
	if !clonePatchIsCurrent(&source, patch) {
		return jobSubmissionChanged()
	}
	if incoming.Status == agentActionAccepted {
		if err := validateAgentProposalBinding(tx, message, origin, input, page); err != nil {
			return err
		}
	}
	if agentPartString(patch, "state") == agentToolStatePending {
		if incoming.Status == agentActionAccepted && incoming.Application != agentPatchPending {
			return jobSubmissionChanged()
		}
		patch["state"] = mustMarshalJSON(agentToolStateAvailable)
		return recordAgentActionOutput(patch, &agentActionOutput{
			Status: incoming.Status, Application: incoming.Application, ChangedPaths: incoming.ChangedPaths,
		})
	}
	if alreadyRecordedCloneApplication(&previous, incoming) {
		return nil
	}
	if previous.Status != agentActionAccepted || previous.Application != agentPatchPending ||
		incoming.Status != agentActionAccepted ||
		(incoming.Application != agentPatchApplied && incoming.Application != agentPatchFailed) {
		return jobSubmissionChanged()
	}
	previous.Application = incoming.Application
	return recordAgentActionOutput(patch, &previous)
}

func alreadyRecordedCloneApplication(previous, incoming *agentActionOutput) bool {
	return previous.Status == agentActionAccepted && incoming.Status == agentActionAccepted &&
		previous.Application == incoming.Application &&
		(previous.Application == agentPatchApplied || previous.Application == agentPatchFailed)
}

func clonePatchIsCurrent(navigation *agentActionOutput, patch map[string]json.RawMessage) bool {
	return navigation.Status == agentActionAccepted && navigation.AssistanceStatus != agentActionSkipped &&
		navigation.RunID != "" && navigation.RunID == agentPartString(patch, agentProposalRunIDKey) &&
		(navigation.Submission == nil || navigation.Submission.Phase == jobPrepared)
}

func cancelAgentActionRun(tx *gorm.DB, accountID uint, conversationID, messageID, toolCallID string) error {
	query := tx.Model(&model.AgentRun{}).Where(
		"conversation_id = ? AND trigger_message_id = ? AND account_id = ? AND status = ?",
		conversationID, messageID, accountID, AgentRunStatusRunning,
	)
	if toolCallID != "" {
		query = query.Where("trigger_tool_call_id = ?", toolCallID)
	}
	if err := query.Updates(map[string]any{"status": AgentRunStatusCanceled, "finished_at": time.Now(),
		"error_message": "Agent action canceled"}).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to cancel Agent actions")
	}
	return nil
}

func ensureAgentActionAccount(tx *gorm.DB, message *model.AgentMessage, accountID uint) error {
	origin, err := readAgentActionOrigin(tx, message)
	if err != nil {
		return err
	}
	if accountID == 0 || origin.AccountID != accountID {
		return bizerr.Conflict.ResourceStatusError.New("Agent action account changed; skip it or send a new request")
	}
	return nil
}

func readAgentActionOrigin(tx *gorm.DB, message *model.AgentMessage) (*model.AgentRun, error) {
	if message.RunID == nil || message.Role != agentRoleAssistant {
		return nil, agentConversationChanged()
	}
	var origin model.AgentRun
	if err := tx.First(&origin, "id = ?", *message.RunID).Error; err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent action origin")
	}
	return &origin, nil
}

func isAgentActionCancellation(output *agentActionOutput) bool {
	return output.Status == agentActionRejected ||
		(output.Status == agentActionAccepted && output.AssistanceStatus == agentActionSkipped)
}

func cancelOtherAccountActions(tx *gorm.DB, message *model.AgentMessage, accountID uint,
	parts []map[string]json.RawMessage,
) ([]byte, error) {
	for _, part := range parts {
		if !isAgentConfirmationPart(part["type"]) {
			continue
		}
		if agentPartString(part, "state") == agentToolStatePending {
			part["state"], part["output"] = mustMarshalJSON(agentToolStateAvailable), json.RawMessage(`{"status":"rejected"}`)
		} else if agentNavigationUnfinished(part) {
			setAgentActionStatus(parts, agentPartString(part, "toolCallId"), agentActionSkipped, "")
		}
	}
	if err := cancelAgentActionRun(tx, accountID, message.ConversationID, message.ID, ""); err != nil {
		return nil, err
	}
	return encodeAgentMessageParts(parts)
}

func validateAgentContinuationTarget(parts []map[string]json.RawMessage, index int, scope AgentRunScope) error {
	if err := ensureAgentActionOrder(parts, index); err != nil {
		return err
	}
	var input agentActionInput
	var output agentActionOutput
	if json.Unmarshal(parts[index]["input"], &input) != nil || json.Unmarshal(parts[index]["output"], &output) != nil ||
		!input.AssistForm || output.Status != agentActionAccepted || output.AssistanceStatus == agentActionSkipped {
		return agentConversationChanged()
	}
	if output.Submission != nil && output.Submission.Phase != jobPrepared {
		return jobSubmissionChanged()
	}
	page := scope.PageContext
	if page == nil || page.Form == nil || page.Route != input.Path || !validAgentActionFormTarget(page) ||
		(input.CapabilityID != "" && input.CapabilityID != page.Form.CapabilityID) {
		return bizerr.Conflict.ResourceStatusError.New("Agent target form changed; reopen the requested form")
	}
	output.CapabilityID, output.InstanceID, output.FormReady = page.Form.CapabilityID, page.Form.InstanceID, true
	parts[index]["output"], _ = json.Marshal(output)
	return nil
}

func validAgentActionFormTarget(page *AgentPageContext) bool {
	form, found := agentFormCapabilities[page.Form.CapabilityID]
	return found && !form.InPlaceOnly && form.matches(page.Route)
}

func agentActionHasFormRoute(path string) bool {
	for _, form := range agentFormCapabilities {
		if !form.InPlaceOnly && form.matches(path) {
			return true
		}
	}
	return false
}

func ensureAgentActionNotCompleted(tx *gorm.DB, message *model.AgentMessage, scope AgentRunScope) error {
	var successful []model.AgentRun
	if err := tx.Where("conversation_id = ? AND trigger_message_id = ? AND trigger_tool_call_id = ? AND status = ?",
		message.ConversationID, message.ID, scope.ToolCallID, AgentRunStatusCompleted).Find(&successful).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to check Agent action completion")
	}
	for index := range successful {
		var previous AgentPageContext
		if json.Unmarshal(successful[index].Context, &previous) == nil && previous.Form != nil &&
			previous.Form.InstanceID == scope.PageContext.Form.InstanceID {
			return bizerr.Conflict.ResourceStatusError.New("Agent suggestions already generated for this form; apply or skip them")
		}
	}

	return nil
}
