package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	AgentJobSubmissionHeader   = "X-Crater-Job-Submission"
	AgentJobRevisionAnnotation = "crater.raids-lab.github.io/agent-job-revision"
	jobPrepared                = "prepared"
	jobConfirmed               = "confirmed"
	jobSubmitting              = "submitting"
	jobSubmitted               = "submitted"
	jobSubmissionFailed        = "failed"
	jobSubmissionUnknown       = "unknown"
	jobSubmissionCanceled      = "canceled"
)

// AgentJobSubmission records the consent and outcome, without the submitted configuration.
type AgentJobSubmission struct {
	Phase         string `json:"phase"`
	InstanceID    string `json:"instanceId,omitempty"`
	Revision      string `json:"revision,omitempty"`
	SchemaVersion uint   `json:"schemaVersion,omitempty"`
	JobName       string `json:"jobName,omitempty"`
	ErrorCode     string `json:"errorCode,omitempty"`
	RequestDigest string `json:"requestDigest,omitempty"`
	PreparedAt    int64  `json:"preparedAt,omitempty"`
	ConfirmedAt   int64  `json:"confirmedAt,omitempty"`
	SubmittedAt   int64  `json:"submittedAt,omitempty"`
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
	tx *gorm.DB, origin *model.AgentRun, part map[string]json.RawMessage,
	input *agentActionInput, result *AgentToolOutput, next *AgentJobSubmission,
) error {
	var output agentActionOutput
	if json.Unmarshal(part["output"], &output) != nil || output.Status != agentActionAccepted {
		return jobSubmissionChanged()
	}
	previous := output.Submission
	switch next.Phase {
	case jobPrepared, jobConfirmed:
		if err := acceptJobSubmissionForm(&output, input, result, next); err != nil {
			return err
		}
	case jobSubmissionCanceled:
		if previous != nil && (previous.Phase != jobPrepared || previous.Revision != next.Revision) {
			return jobSubmissionChanged()
		}
		output.AssistanceStatus = agentActionSkipped
		output.Submission = &AgentJobSubmission{Phase: jobSubmissionCanceled}
		if previous != nil {
			output.Submission.PreparedAt = previous.PreparedAt
		}
	case jobSubmissionFailed, jobSubmissionUnknown:
		if err := recordJobSubmissionFailure(previous, next); err != nil {
			return err
		}
	case "reconcile":
		if err := reconcileJobSubmission(tx, origin, previous, next.Revision); err != nil {
			return err
		}
	default:
		return bizerr.BadRequest.ParameterError.New("invalid Agent job submission state")
	}
	return recordAgentActionOutput(part, &output)
}

func acceptJobSubmissionForm(output *agentActionOutput, input *agentActionInput, result *AgentToolOutput, next *AgentJobSubmission) error {
	page := result.PageContext
	if page == nil || page.Form == nil || page.Route != input.Path ||
		page.Form.CapabilityID != input.CapabilityID || page.Form.InstanceID != next.InstanceID ||
		page.Form.SchemaVersion != next.SchemaVersion || uuid.Validate(next.Revision) != nil {
		return jobSubmissionChanged()
	}
	previous := output.Submission
	if next.Phase == jobPrepared {
		if previous != nil && previous.Phase != jobPrepared {
			return jobSubmissionChanged()
		}
		output.AssistanceStatus = AgentRunStatusCompleted
		output.Submission = &AgentJobSubmission{
			Phase: jobPrepared, InstanceID: next.InstanceID, Revision: next.Revision, SchemaVersion: next.SchemaVersion,
			PreparedAt: time.Now().UnixMilli(),
		}
		return nil
	}
	return confirmJobSubmission(previous, next, result, input.CapabilityID)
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

func recordJobSubmissionFailure(previous, next *AgentJobSubmission) error {
	if previous == nil || previous.Revision != next.Revision ||
		(previous.Phase != jobConfirmed && previous.Phase != jobSubmitting) {
		return jobSubmissionChanged()
	}
	previous.Phase, previous.RequestDigest = next.Phase, ""
	switch next.ErrorCode {
	case "billing_blocked", "admission_failed", "permission_denied", "invalid_request", "request_failed":
		previous.ErrorCode = next.ErrorCode
	}
	return nil
}

func reconcileJobSubmission(tx *gorm.DB, origin *model.AgentRun, previous *AgentJobSubmission, revision string) error {
	if previous == nil || previous.Revision != revision || previous.JobName == "" {
		return jobSubmissionChanged()
	}
	if previous.Phase == jobSubmitted {
		return nil
	}
	if previous.Phase != jobConfirmed && previous.Phase != jobSubmitting && previous.Phase != jobSubmissionUnknown {
		return jobSubmissionChanged()
	}
	var job model.Job
	err := tx.Unscoped().Select("attributes").Where("job_name = ? AND user_id = ? AND account_id = ?",
		previous.JobName, origin.UserID, origin.AccountID).Take(&job).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return bizerr.Internal.DatabaseError.Wrap(err, "cannot verify Agent job submission")
	}
	if actual := job.Attributes.Data(); actual != nil && actual.Annotations[AgentJobRevisionAnnotation] == revision {
		markJobSubmitted(previous)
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
		return nil
	})
	return claim, err
}

func (s *AgentConversationService) FinishJobSubmission(ctx context.Context, claim *AgentJobSubmissionClaim) error {
	return s.updateJobSubmission(ctx, claim, false, func(_ *agentActionInput, submission *AgentJobSubmission) error {
		if claim.JobName != submission.JobName ||
			(submission.Phase != jobSubmitting && submission.Phase != jobSubmissionUnknown) {
			return jobSubmissionChanged()
		}
		markJobSubmitted(submission)
		return nil
	})
}

func (s *AgentConversationService) updateJobSubmission(
	ctx context.Context, claim *AgentJobSubmissionClaim, activeOnly bool,
	update func(*agentActionInput, *AgentJobSubmission) error,
) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ensureOwnedAgentConversation(ctx, tx, claim.UserID, AgentIdentityUser, claim.ConversationID); err != nil {
			return err
		}
		var message model.AgentMessage
		query := tx.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}).
			Where("id = ? AND conversation_id = ? AND role = ?", claim.MessageID, claim.ConversationID, agentRoleAssistant)
		if activeOnly {
			query = query.Where("superseded_at IS NULL")
		}
		if err := query.First(&message).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return jobSubmissionChanged()
			}
			return bizerr.Internal.DatabaseError.Wrap(err, "cannot read Agent job confirmation")
		}
		if err := ensureAgentActionAccount(tx, &message, claim.AccountID); err != nil {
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
		if err := tx.Model(&message).Update("parts", datatypes.JSON(encoded)).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "cannot save Agent job submission")
		}
		return nil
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
