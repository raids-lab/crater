package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"gorm.io/datatypes"

	"github.com/raids-lab/crater/dao/model"
)

func TestAgentCloneConfirmationIsBoundAndConsumedOnce(t *testing.T) {
	s, id, scope := newAgentActionFixture(t)
	ctx := context.Background()
	var message model.AgentMessage
	mustAgentTestNoError(t, s.db.Where("id = ?", "answer").First(&message).Error)
	parts, err := decodeAgentActions(message.Parts)
	mustAgentTestNoError(t, err)
	part := parts[agentActionIndex(parts, "first")]
	part["input"] = json.RawMessage(`{"path":"/portal/jobs/new/jupyter-job","assistForm":true,"capabilityId":"job.jupyter","cloneJobName":"jpt-user-261207-abcde"}`)
	encoded, err := encodeAgentMessageParts(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.db.Model(&message).Update("parts", datatypes.JSON(encoded)).Error)
	saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)

	revision := uuid.NewString()
	request := func(next AgentJobSubmission, account uint) (*AgentToolOutput, error) {
		raw, _ := json.Marshal(agentActionOutput{Status: agentActionAccepted, Submission: &next})
		result := &AgentToolOutput{MessageID: "answer", ToolCallID: "first", State: agentToolStateAvailable,
			AccountID: account, PageContext: scope.PageContext, Output: raw,
			ReserveJobName: func(prefix string) string { return prefix + "-user-261207-clone" }}
		return result, s.SaveToolOutput(ctx, 1, AgentIdentityUser, id, result)
	}
	next := AgentJobSubmission{Phase: jobPrepared, Revision: revision, InstanceID: scope.PageContext.Form.InstanceID, SchemaVersion: 1}
	_, err = request(next, scope.AccountID)
	mustAgentTestNoError(t, err)
	stale := next
	stale.Phase, stale.InstanceID = jobConfirmed, uuid.NewString()
	_, err = request(stale, scope.AccountID)
	mustAgentTestError(t, err)

	next.Phase = jobConfirmed
	_, err = request(next, scope.AccountID)
	mustAgentTestError(t, err)
	digest := sha256.Sum256([]byte("confirmed job body"))
	next.RequestDigest = hex.EncodeToString(digest[:])
	_, err = request(next, scope.AccountID+1)
	mustAgentTestError(t, err)
	confirmed, err := request(next, scope.AccountID)
	mustAgentTestNoError(t, err)
	if !confirmed.Claimed {
		t.Fatal("the confirmation did not grant a one-time claim")
	}
	_, err = request(next, scope.AccountID)
	mustAgentTestError(t, err)

	header, _ := json.Marshal(AgentJobSubmissionRef{ConversationID: id, MessageID: "answer", ToolCallID: "first", Revision: revision})
	_, err = s.TakeJobSubmission(ctx, 2, scope.AccountID, "jpt", string(header), next.RequestDigest)
	mustAgentTestError(t, err)
	_, err = s.TakeJobSubmission(ctx, 1, scope.AccountID+1, "jpt", string(header), next.RequestDigest)
	mustAgentTestError(t, err)
	_, err = s.TakeJobSubmission(ctx, 1, scope.AccountID, "sg", string(header), next.RequestDigest)
	mustAgentTestError(t, err)
	changed := sha256.Sum256([]byte("modified job body"))
	_, err = s.TakeJobSubmission(ctx, 1, scope.AccountID, "jpt", string(header), hex.EncodeToString(changed[:]))
	mustAgentTestError(t, err)
	claim, err := s.TakeJobSubmission(ctx, 1, scope.AccountID, "jpt", string(header), next.RequestDigest)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, claim.SourceJob, "jpt-user-261207-abcde")
	_, err = s.TakeJobSubmission(ctx, 1, scope.AccountID, "jpt", string(header), next.RequestDigest)
	mustAgentTestError(t, err)
	// An ambiguous client response does not permit another create. K8s can still
	// complete the already consumed operation and record the original job name.
	next.Phase = jobSubmissionUnknown
	_, err = request(next, scope.AccountID)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.FinishJobSubmission(ctx, claim))
	mustAgentTestNoError(t, s.db.AutoMigrate(&model.Account{}))
	audit, err := s.GetAuditForAdmin(ctx, id)
	mustAgentTestNoError(t, err)
	for _, tool := range audit.Runs[0].Tools {
		if tool.Name == "prepare_job_clone" {
			mustAgentTestEqual(t, tool.SubmissionStatus, jobSubmitted)
			mustAgentTestEqual(t, tool.SubmittedJobName, claim.JobName)
			if tool.PreparedAt == 0 || tool.ConfirmedAt < tool.PreparedAt || tool.SubmittedAt < tool.ConfirmedAt {
				t.Fatalf("missing preparation, confirmation or submission audit timestamp: %+v", tool)
			}
			return
		}
	}
	t.Fatal("clone submission missing from audit")
}

func TestAgentCloneFailureAndUnknownOutcomeRemainDistinct(t *testing.T) {
	for _, phase := range []string{jobSubmissionFailed, jobSubmissionUnknown} {
		t.Run(phase, func(t *testing.T) {
			stored := AgentJobSubmission{Phase: jobSubmitting, JobName: "sg-user-261207-clone", Revision: uuid.NewString()}
			previousRevision := stored.Revision
			err := recordJobSubmissionFailure(&stored, &AgentJobSubmission{
				Phase: phase, Revision: previousRevision, ErrorCode: "admission_failed",
			})
			mustAgentTestNoError(t, err)
			mustAgentTestEqual(t, stored.Phase, phase)
			mustAgentTestEqual(t, stored.ErrorCode, "admission_failed")
			if stored.SubmittedAt != 0 {
				t.Fatalf("unexpected successful submission time for %s: %d", phase, stored.SubmittedAt)
			}
			mustAgentTestError(t, recordJobSubmissionFailure(&stored, &AgentJobSubmission{
				Phase: jobSubmissionFailed, Revision: previousRevision,
			}))
		})
	}
}
