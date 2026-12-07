package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

const agentMaximumToolOutputBytes = 32 << 10

type AgentToolOutput struct {
	MessageID      string              `json:"messageId"`
	ToolCallID     string              `json:"toolCallId"`
	State          string              `json:"state"`
	Output         json.RawMessage     `json:"output,omitempty"`
	ErrorText      string              `json:"errorText,omitempty"`
	AccountID      uint                `json:"-"`
	ReserveJobName func(string) string `json:"-"`
	Claimed        bool                `json:"claimed,omitempty"`
	PageContext    *AgentPageContext   `json:"-"`
	Message        *AgentUIMessage     `json:"message,omitempty"`
}

func (s *AgentConversationService) SaveToolOutput(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	conversationID string,
	toolOutput *AgentToolOutput,
) error {
	if err := validateConversationID(conversationID); err != nil {
		return err
	}
	if err := validateAgentToolOutput(toolOutput); err != nil {
		return err
	}
	if err := ValidateAgentPageContext(toolOutput.PageContext, identity); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return saveAgentToolOutputTransaction(ctx, tx, userID, identity, conversationID, toolOutput)
	})
}

func validateAgentToolOutput(toolOutput *AgentToolOutput) error {
	if toolOutput == nil {
		return bizerr.BadRequest.MissingParameter.New("Agent tool output is required")
	}
	toolOutput.MessageID = strings.TrimSpace(toolOutput.MessageID)
	toolOutput.ToolCallID = strings.TrimSpace(toolOutput.ToolCallID)
	toolOutput.ErrorText = strings.TrimSpace(toolOutput.ErrorText)
	if toolOutput.MessageID == "" || len(toolOutput.MessageID) > agentMaximumMessageIDLength ||
		toolOutput.ToolCallID == "" || len(toolOutput.ToolCallID) > agentMaximumMessageIDLength {
		return bizerr.BadRequest.ParameterError.New("Agent tool output identifier is invalid")
	}
	if toolOutput.State != agentToolStateAvailable && toolOutput.State != agentToolStateError {
		return bizerr.BadRequest.ParameterError.New("Agent tool output state is invalid")
	}
	if len(toolOutput.Output) > agentMaximumToolOutputBytes || len(toolOutput.ErrorText) > agentMaximumErrorLength ||
		(len(toolOutput.Output) > 0 && !json.Valid(toolOutput.Output)) {
		return bizerr.BadRequest.ParameterError.New("Agent tool output is invalid")
	}
	return nil
}

func saveAgentToolOutputTransaction(
	ctx context.Context,
	tx *gorm.DB,
	userID uint,
	identity AgentIdentity,
	conversationID string,
	toolOutput *AgentToolOutput,
) error {
	record, err := lockAgentActionMessage(ctx, tx, userID, identity, conversationID, toolOutput.MessageID, true)
	if err != nil {
		return err
	}
	message := &record.AgentMessage
	var updatedParts []byte
	if toolOutput.AccountID != 0 {
		updatedParts, err = mergeScopedAgentToolOutput(ctx, tx, message, toolOutput)
	} else {
		updatedParts, err = mergeAgentToolOutput(message.Parts, toolOutput)
	}
	if err != nil {
		return err
	}
	if err := saveAgentActionParts(tx, message, updatedParts); err != nil {
		return err
	}
	parts, err := decodeAgentActions(updatedParts)
	if err != nil {
		return err
	}
	if index := agentActionIndex(parts, toolOutput.ToolCallID); index >= 0 {
		toolOutput.State = agentPartString(parts[index], "state")
		toolOutput.Output = parts[index]["output"]
	}
	saved := record.toDTO()
	toolOutput.Message = &saved
	return nil
}

// Agent actions always lock the conversation before the assistant message.
func lockAgentActionMessage(ctx context.Context, tx *gorm.DB, userID uint, identity AgentIdentity,
	conversationID, messageID string, activeOnly bool,
) (*agentMessageWithRun, error) {
	if err := ensureOwnedAgentConversation(ctx, tx, userID, identity, conversationID); err != nil {
		return nil, err
	}
	query := agentMessageWithRunQuery(tx.WithContext(ctx).Model(&model.AgentMessage{})).
		Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate, Table: clause.Table{Name: clause.CurrentTable}}).
		Where("agent_messages.id = ? AND agent_messages.conversation_id = ? AND agent_messages.role = ?",
			messageID, conversationID, agentRoleAssistant)
	if activeOnly {
		query = query.Where("agent_messages.superseded_at IS NULL")
	}
	var record agentMessageWithRun
	if err := query.First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, bizerr.NotFound.DataBaseNotFound.New("Agent message not found")
		}
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent message")
	}
	if activeOnly && record.RunStatus == AgentRunStatusCanceled {
		return nil, bizerr.Conflict.ResourceStatusError.New("Agent action belongs to an interrupted run")
	}
	return &record, nil
}

func saveAgentActionParts(tx *gorm.DB, message *model.AgentMessage, encoded []byte) error {
	message.Parts = datatypes.JSON(encoded)
	if err := tx.Model(message).Update("parts", message.Parts).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to save Agent tool output")
	}
	return nil
}

func ensureOwnedAgentConversation(
	ctx context.Context,
	tx *gorm.DB,
	userID uint,
	identity AgentIdentity,
	conversationID string,
) error {
	var conversation model.AgentConversation
	if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND user_id = ? AND identity_scope = ?", conversationID, userID, identity).
		First(&conversation).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return bizerr.NotFound.DataBaseNotFound.New("Agent conversation not found")
		}
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to validate Agent conversation")
	}
	return nil
}

func mergeAgentToolOutput(partsJSON []byte, toolOutput *AgentToolOutput) ([]byte, error) {
	var parts []map[string]json.RawMessage
	if err := json.Unmarshal(partsJSON, &parts); err != nil {
		return nil, bizerr.Internal.ServiceError.Wrap(err, "failed to decode Agent message parts")
	}
	found := false
	for index := range parts {
		var toolCallID string
		if err := json.Unmarshal(parts[index]["toolCallId"], &toolCallID); err != nil ||
			toolCallID != toolOutput.ToolCallID {
			continue
		}
		if !isAgentConfirmationPart(parts[index]["type"]) {
			return nil, bizerr.BadRequest.ParameterError.New("Agent tool call is invalid")
		}
		var currentState string
		if err := json.Unmarshal(parts[index]["state"], &currentState); err != nil ||
			currentState != agentToolStatePending {
			if currentState == toolOutput.State && sameAgentToolOutput(parts[index], toolOutput) {
				return partsJSON, nil
			}
			return nil, bizerr.Conflict.ResourceStatusError.New("Agent tool call is already resolved")
		}
		parts[index]["state"] = mustMarshalJSON(toolOutput.State)
		if toolOutput.State == agentToolStateAvailable {
			parts[index]["output"] = toolOutput.Output
			delete(parts[index], "errorText")
		} else {
			parts[index]["errorText"] = mustMarshalJSON(toolOutput.ErrorText)
			delete(parts[index], "output")
		}
		found = true
		break
	}
	if !found {
		return nil, bizerr.NotFound.DataBaseNotFound.New("Agent tool call not found")
	}
	return encodeAgentMessageParts(parts)
}

func isAgentConfirmationPart(raw json.RawMessage) bool {
	var partType string
	if json.Unmarshal(raw, &partType) != nil {
		return false
	}
	return isAgentConfirmationType(partType)
}

func isAgentConfirmationType(partType string) bool {
	switch partType {
	case agentToolNavigate, agentToolNavigateJob, agentToolFormPatch:
		return true
	default:
		return false
	}
}

// A lost HTTP response may cause the browser to submit the same result again.
func sameAgentToolOutput(part map[string]json.RawMessage, output *AgentToolOutput) bool {
	if output.State == agentToolStateError {
		var text string
		return json.Unmarshal(part["errorText"], &text) == nil && text == output.ErrorText
	}
	var stored, incoming any
	return json.Unmarshal(part["output"], &stored) == nil &&
		json.Unmarshal(output.Output, &incoming) == nil && reflect.DeepEqual(stored, incoming)
}

func mustMarshalJSON(value string) json.RawMessage {
	encoded, _ := json.Marshal(value)
	return encoded
}

// Leave room for later confirmations without dropping text or interactive cards.
func encodeAgentMessageParts(parts []map[string]json.RawMessage) ([]byte, error) {
	encoded, err := json.Marshal(parts)
	if err != nil {
		return nil, bizerr.Internal.ServiceError.Wrap(err, "failed to encode Agent message")
	}
	const targetBytes = 240 << 10
	indices := make([]int, 0, len(parts))
	for index, part := range parts {
		if strings.HasPrefix(agentPartString(part, "type"), "tool-") && !isAgentConfirmationPart(part["type"]) &&
			len(part["output"]) > 512 {
			indices = append(indices, index)
		}
	}
	sort.Slice(indices, func(i, j int) bool { return len(parts[indices[i]]["output"]) > len(parts[indices[j]]["output"]) })
	for _, index := range indices {
		if len(encoded) <= targetBytes {
			break
		}
		part := parts[index]
		part["output"] = compactAgentReadEvidence(part)
		encoded, err = json.Marshal(parts)
		if err != nil {
			return nil, bizerr.Internal.ServiceError.Wrap(err, "failed to encode shortened Agent message")
		}
	}
	if len(encoded) > agentMaximumMessagePartsBytes {
		return nil, bizerr.BadRequest.ParameterError.New("Agent message is too large; request a shorter answer")
	}
	return encoded, nil
}

func compactAgentReadEvidence(part map[string]json.RawMessage) json.RawMessage {
	summary := map[string]any{
		"truncated": true, "reference": agentPartString(part, "toolCallId"),
		"notice": "Saved evidence shortened to fit the conversation. Query the object again for omitted details.",
	}
	var items []json.RawMessage
	if json.Unmarshal(part["output"], &items) == nil && items != nil {
		const sampleCount = 3
		const sampleBytes = 2 << 10
		sample := make([]json.RawMessage, 0, sampleCount)
		bytes := 0
		for _, item := range items {
			if len(sample) == sampleCount || bytes+len(item) > sampleBytes {
				break
			}
			sample = append(sample, item)
			bytes += len(item)
		}
		summary["items"], summary["total"], summary["omitted"] = sample, len(items), len(items)-len(sample)
	}
	encoded, _ := json.Marshal(summary)
	if len(encoded) >= len(part["output"]) {
		delete(summary, "items")
		encoded, _ = json.Marshal(summary)
	}
	return encoded
}
