package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/vcjob"
)

const (
	AgentJobSubmissionHeader = "X-Crater-Job-Submission"
	jobPrepared              = "prepared"
	jobConfirmed             = "confirmed"
	jobSubmitting            = "submitting"
	jobSubmitted             = "submitted"
	jobSubmissionFailed      = "failed"
	jobSubmissionUnknown     = "unknown"
	jobSubmissionCanceled    = "canceled"
	jobReconcile             = "reconcile"
)

// AgentJobSubmission records the consent and outcome, without the submitted configuration.
type AgentJobSubmission struct {
	PreviousRevision string `json:"previousRevision,omitempty"` // Only used to replace an unconsumed preparation.
	PatchToolCallID  string `json:"patchToolCallId,omitempty"`
	KeepCurrent      bool   `json:"keepCurrent,omitempty"`
	Phase            string `json:"phase"`
	InstanceID       string `json:"instanceId,omitempty"`
	Revision         string `json:"revision,omitempty"`
	SchemaVersion    uint   `json:"schemaVersion,omitempty"`
	JobName          string `json:"jobName,omitempty"`
	ErrorCode        string `json:"errorCode,omitempty"`
	RequestDigest    string `json:"requestDigest,omitempty"`
	PreparedAt       int64  `json:"preparedAt,omitempty"`
	ConfirmedAt      int64  `json:"confirmedAt,omitempty"`
	StartedAt        int64  `json:"startedAt,omitempty"`
	SubmittedAt      int64  `json:"submittedAt,omitempty"`
}

type AgentJobSubmissionRef struct {
	ConversationID string `json:"conversationId"`
	MessageID      string `json:"messageId"`
	ToolCallID     string `json:"toolCallId"`
	Revision       string `json:"revision"`
}

type AgentJobSubmissionClaim struct {
	AgentJobSubmissionRef
	UserID    uint
	AccountID uint
	JobName   string
	SourceJob string
}

func agentCloneJobPrefix(capability string) string {
	switch capability {
	case "job.single":
		return "sg"
	case "job.jupyter":
		return "jpt"
	case "job.webide":
		return "vsc"
	case "job.pytorch-ddp":
		return "pyt"
	case "job.tensorflow-ps":
		return "tf"
	default:
		return ""
	}
}

func validAgentCloneInput(input *agentActionInput) bool {
	return input.AssistForm && input.CloneJobName != "" && agentCloneJobPrefix(input.CapabilityID) != "" &&
		len(validation.IsDNS1123Subdomain(input.CloneJobName)) == 0
}

func jobSubmissionChanged() error {
	return bizerr.Conflict.ResourceStatusError.New("Agent job confirmation is stale or has already been used")
}

func updateAgentJobSubmission(
	tx *gorm.DB, origin *model.AgentRun, parts []map[string]json.RawMessage, index int,
	input *agentActionInput, result *AgentToolOutput, next *AgentJobSubmission,
) error {
	part := parts[index]
	var output agentActionOutput
	if json.Unmarshal(part["output"], &output) != nil || output.Status != agentActionAccepted {
		return jobSubmissionChanged()
	}
	previous := output.Submission
	switch next.Phase {
	case jobPrepared, jobConfirmed:
		if err := ensureAgentActionOrder(parts, index); err != nil {
			return err
		}
		if err := acceptJobSubmissionForm(parts, &output, input, result, next); err != nil {
			return err
		}
	case jobSubmissionCanceled:
		if err := cancelJobSubmission(&output, next.Revision); err != nil {
			return err
		}
		retireSavedCloneDuplicates(parts, result.ToolCallID)
		updateAgentActionDependencies(parts, agentToolNavigate, input, &output, result.ToolCallID)
		if err := cancelAgentActionRun(tx, origin.AccountID, origin.ConversationID, result.MessageID, result.ToolCallID); err != nil {
			return err
		}
	case jobReconcile:
		if err := reconcileJobSubmission(tx, origin, previous, next.Revision); err != nil {
			return err
		}
	default:
		return bizerr.BadRequest.ParameterError.New("invalid Agent job submission state")
	}
	return recordAgentActionOutput(part, &output)
}

func matchesUnconsumedRevision(previous *AgentJobSubmission, revision string) bool {
	return previous.Revision == revision && isUnconsumedJobSubmission(previous)
}

func isUnconsumedJobSubmission(previous *AgentJobSubmission) bool {
	return previous.Phase == jobPrepared || previous.Phase == jobConfirmed
}

func cancelJobSubmission(output *agentActionOutput, revision string) error {
	previous := output.Submission
	if previous == nil {
		if revision != "" {
			return jobSubmissionChanged()
		}
		previous = &AgentJobSubmission{}
	} else if previous.Phase == jobSubmissionCanceled && previous.Revision == revision {
		return nil
	} else if !matchesUnconsumedRevision(previous, revision) {
		return jobSubmissionChanged()
	}
	previous.Phase, previous.RequestDigest = jobSubmissionCanceled, ""
	output.Submission, output.AssistanceStatus = previous, agentActionSkipped
	return nil
}

func acceptJobSubmissionForm(parts []map[string]json.RawMessage, output *agentActionOutput,
	input *agentActionInput, result *AgentToolOutput, next *AgentJobSubmission,
) error {
	if output.AssistanceStatus == agentActionSkipped || output.AssistanceStatus == AgentRunStatusRunning ||
		!matchesJobSubmissionForm(input, result.PageContext, next) {
		return jobSubmissionChanged()
	}
	previous := output.Submission
	if next.Phase == jobConfirmed {
		if previous == nil || !jobSubmissionPatchReady(parts, output, input, result.ToolCallID, previous) {
			return jobSubmissionChanged()
		}
		return confirmJobSubmission(previous, next, result, input.CapabilityID)
	}
	if (previous == nil && next.PreviousRevision != "") ||
		(previous != nil && (!matchesUnconsumedRevision(previous, next.PreviousRevision) || previous.Revision == next.Revision)) ||
		!jobSubmissionPatchReady(parts, output, input, result.ToolCallID, next) {
		return jobSubmissionChanged()
	}
	if next.KeepCurrent {
		cancelAgentFormPatches(parts, result.ToolCallID)
	}
	output.AssistanceStatus = AgentRunStatusCompleted
	output.Submission = &AgentJobSubmission{
		Phase: jobPrepared, InstanceID: next.InstanceID, Revision: next.Revision, SchemaVersion: next.SchemaVersion,
		PatchToolCallID: next.PatchToolCallID, KeepCurrent: next.KeepCurrent, PreparedAt: time.Now().UnixMilli(),
	}
	return nil
}

func matchesJobSubmissionForm(input *agentActionInput, page *AgentPageContext, submission *AgentJobSubmission) bool {
	return page != nil && page.Form != nil && page.Route == input.Path &&
		page.Form.CapabilityID == input.CapabilityID && page.Form.InstanceID == submission.InstanceID &&
		page.Form.SchemaVersion == submission.SchemaVersion && uuid.Validate(submission.Revision) == nil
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

type agentCloneSuggestion struct {
	agentActionInput
	Patches []struct {
		Path  string `json:"path"`
		Value any    `json:"value"`
	} `json:"patches"`
}

func retireRedundantCloneSuggestions(parts []map[string]json.RawMessage, linked map[string]json.RawMessage) {
	var current agentCloneSuggestion
	if json.Unmarshal(linked["input"], &current) != nil || len(current.Patches) == 0 || current.InstanceID == "" {
		return
	}
	for _, part := range parts {
		if agentPartString(part, "type") != agentToolFormPatch || agentPartString(part, "state") != agentToolStatePending {
			continue
		}
		var previous agentCloneSuggestion
		if json.Unmarshal(part["input"], &previous) == nil && previous.SourceToolCallID == "" &&
			previous.InstanceID == current.InstanceID && previous.CapabilityID == current.CapabilityID &&
			previous.SchemaVersion == current.SchemaVersion && reflect.DeepEqual(previous.Patches, current.Patches) {
			resolvePendingAgentAction(part, auditToolSuperseded)
		}
	}
}

func retireSavedCloneDuplicates(parts []map[string]json.RawMessage, navigationID string) {
	for _, part := range parts {
		if agentPartString(part, "type") != agentToolFormPatch {
			continue
		}
		var input agentActionInput
		if json.Unmarshal(part["input"], &input) == nil && input.SourceToolCallID == navigationID {
			retireRedundantCloneSuggestions(parts, part)
		}
	}
}

func jobSubmissionPatchReady(parts []map[string]json.RawMessage, navigation *agentActionOutput,
	input *agentActionInput, navigationID string, submission *AgentJobSubmission,
) bool {
	if !input.CloneEdit || submission.KeepCurrent {
		return true
	}
	index := agentActionIndex(parts, submission.PatchToolCallID)
	if submission.PatchToolCallID == "" || index < 0 || navigation.RunID == "" {
		return false
	}
	patch := parts[index]
	var patchInput agentActionInput
	var patchOutput agentActionOutput
	return agentPartString(patch, "type") == agentToolFormPatch &&
		agentPartString(patch, agentProposalRunIDKey) == navigation.RunID &&
		json.Unmarshal(patch["input"], &patchInput) == nil && json.Unmarshal(patch["output"], &patchOutput) == nil &&
		patchInput.SourceToolCallID == navigationID && patchInput.InstanceID == submission.InstanceID &&
		patchInput.CapabilityID == input.CapabilityID && patchInput.SchemaVersion == submission.SchemaVersion &&
		patchOutput.Status == agentActionAccepted && patchOutput.Application == agentPatchApplied
}

func confirmJobSubmission(previous, next *AgentJobSubmission, result *AgentToolOutput, capability string) error {
	digest, err := hex.DecodeString(next.RequestDigest)
	if previous == nil || previous.Phase != jobPrepared || previous.InstanceID != next.InstanceID ||
		previous.Revision != next.Revision || previous.SchemaVersion != next.SchemaVersion || result.ReserveJobName == nil ||
		err != nil || len(digest) != sha256.Size {
		return jobSubmissionChanged()
	}
	previous.Phase = jobConfirmed
	previous.ConfirmedAt = time.Now().UnixMilli()
	previous.RequestDigest = hex.EncodeToString(digest)
	previous.JobName = result.ReserveJobName(agentCloneJobPrefix(capability))
	result.Claimed = true
	return nil
}

func reconcileJobSubmission(tx *gorm.DB, origin *model.AgentRun, previous *AgentJobSubmission, revision string) error {
	if previous == nil || previous.Revision != revision || previous.JobName == "" {
		return jobSubmissionChanged()
	}
	if previous.Phase == jobSubmitted || previous.Phase == jobConfirmed || previous.Phase == jobSubmissionFailed {
		return nil
	}
	if previous.Phase != jobSubmitting && previous.Phase != jobSubmissionUnknown {
		return jobSubmissionChanged()
	}
	var job model.Job
	err := tx.Unscoped().Select("attributes").Where("job_name = ? AND user_id = ? AND account_id = ?",
		previous.JobName, origin.UserID, origin.AccountID).Take(&job).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return bizerr.Internal.DatabaseError.Wrap(err, "cannot verify Agent job submission")
	}
	if actual := job.Attributes.Data(); actual != nil && actual.Annotations[vcjob.AnnotationKeyAgentJobCompleted] == revision {
		markJobSubmitted(previous)
	} else if previous.StartedAt == 0 || time.Since(time.UnixMilli(previous.StartedAt)) > time.Minute {
		// A positive receipt may still arrive later. Absence cannot prove failure.
		previous.Phase = jobSubmissionUnknown
	}
	return nil
}

func markJobSubmitted(submission *AgentJobSubmission) {
	submission.Phase, submission.ErrorCode = jobSubmitted, ""
	submission.SubmittedAt = time.Now().UnixMilli()
}

// TakeJobSubmission consumes a confirmed operation before the normal create
// handler can create the job. The reserved name is stable across recovery reads.
func (s *AgentConversationService) TakeJobSubmission(
	ctx context.Context, userID, accountID uint, prefix, header, requestDigest string,
) (*AgentJobSubmissionClaim, error) {
	var ref AgentJobSubmissionRef
	if len(header) > 1_024 || json.Unmarshal([]byte(header), &ref) != nil ||
		validateConversationID(ref.ConversationID) != nil || uuid.Validate(ref.Revision) != nil ||
		ref.MessageID == "" || len(ref.MessageID) > agentMaximumMessageIDLength ||
		ref.ToolCallID == "" || len(ref.ToolCallID) > agentMaximumMessageIDLength {
		return nil, bizerr.BadRequest.ParameterError.New("invalid Agent job submission reference")
	}
	claim := &AgentJobSubmissionClaim{AgentJobSubmissionRef: ref, UserID: userID, AccountID: accountID}
	err := s.updateJobSubmission(ctx, claim, true, func(input *agentActionInput, submission *AgentJobSubmission) error {
		if submission.Phase != jobConfirmed || submission.JobName == "" || agentCloneJobPrefix(input.CapabilityID) != prefix ||
			submission.RequestDigest == "" || submission.RequestDigest != requestDigest {
			return jobSubmissionChanged()
		}
		claim.JobName, claim.SourceJob = submission.JobName, input.CloneJobName
		submission.Phase, submission.RequestDigest = jobSubmitting, ""
		submission.StartedAt = time.Now().UnixMilli()
		return nil
	})
	return claim, err
}

func (s *AgentConversationService) FinishJobSubmission(ctx context.Context, claim *AgentJobSubmissionClaim) error {
	return s.recordJobSubmission(ctx, claim, func(submission *AgentJobSubmission) {
		markJobSubmitted(submission)
	})
}

// RecordJobSubmissionFailure is only called from the backend create path.
func (s *AgentConversationService) RecordJobSubmissionFailure(
	ctx context.Context, claim *AgentJobSubmissionClaim, uncertain bool, code string,
) error {
	return s.recordJobSubmission(ctx, claim, func(submission *AgentJobSubmission) {
		submission.Phase, submission.ErrorCode = jobSubmissionFailed, code
		if uncertain {
			submission.Phase = jobSubmissionUnknown
		}
	})
}

func (s *AgentConversationService) recordJobSubmission(
	ctx context.Context, claim *AgentJobSubmissionClaim, record func(*AgentJobSubmission),
) error {
	return s.updateJobSubmission(ctx, claim, false, func(_ *agentActionInput, submission *AgentJobSubmission) error {
		if claim.JobName != submission.JobName {
			return jobSubmissionChanged()
		}
		if submission.Phase == jobSubmitted {
			return nil
		}
		if submission.Phase != jobSubmitting && submission.Phase != jobSubmissionUnknown {
			return jobSubmissionChanged()
		}
		record(submission)
		return nil
	})
}

func (s *AgentConversationService) updateJobSubmission(
	ctx context.Context, claim *AgentJobSubmissionClaim, activeOnly bool,
	update func(*agentActionInput, *AgentJobSubmission) error,
) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		record, err := lockAgentActionMessage(ctx, tx, claim.UserID, AgentIdentityUser, claim.ConversationID, claim.MessageID, activeOnly)
		if err != nil {
			return err
		}
		message := &record.AgentMessage
		if err := ensureAgentActionAccount(tx, message, claim.AccountID); err != nil {
			return err
		}
		parts, err := decodeAgentActions(message.Parts)
		if err != nil {
			return err
		}
		index := agentActionIndex(parts, claim.ToolCallID)
		if index < 0 || agentPartString(parts[index], "type") != agentToolNavigate {
			return jobSubmissionChanged()
		}
		if err := updateClaimedJobSubmission(parts[index], claim.Revision, update); err != nil {
			return err
		}
		encoded, err := encodeAgentMessageParts(parts)
		if err != nil {
			return err
		}
		return saveAgentActionParts(tx, message, encoded)
	})
}

func updateClaimedJobSubmission(
	part map[string]json.RawMessage, revision string, update func(*agentActionInput, *AgentJobSubmission) error,
) error {
	var input agentActionInput
	var output agentActionOutput
	if json.Unmarshal(part["input"], &input) != nil || !validAgentCloneInput(&input) ||
		json.Unmarshal(part["output"], &output) != nil || output.Submission == nil ||
		output.Submission.Revision != revision {
		return jobSubmissionChanged()
	}
	if err := update(&input, output.Submission); err != nil {
		return err
	}
	return recordAgentActionOutput(part, &output)
}
