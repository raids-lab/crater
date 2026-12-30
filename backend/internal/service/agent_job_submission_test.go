//go:build agent

package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/service/vcjob"
)

const agentCloneSourceJob = "jpt-user-261207-abcde"

func prepareAgentCloneFixture(t *testing.T, s *AgentConversationService, edit bool) (string, AgentRunScope) {
	t.Helper()
	id, scope := prepareAgentActionFixture(t, s)
	var message model.AgentMessage
	mustAgentTestNoError(t, s.db.Where("id = ?", "answer").First(&message).Error)
	parts, err := decodeAgentActions(message.Parts)
	mustAgentTestNoError(t, err)
	part := parts[agentActionIndex(parts, "first")]
	part["input"] = json.RawMessage(`{"path":"/portal/jobs/new/jupyter-job","assistForm":true,"capabilityId":"job.jupyter","cloneJobName":"` + agentCloneSourceJob + `"}`)
	if edit {
		part["input"] = json.RawMessage(strings.Replace(string(part["input"]), `"assistForm":true`, `"assistForm":true,"cloneEdit":true`, 1))
	}
	encoded, err := encodeAgentMessageParts(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.db.Model(&message).Update("parts", datatypes.JSON(encoded)).Error)
	saveAgentActionTest(t, s, id, "first", scope, `{"status":"accepted","path":"/portal/jobs/new/jupyter-job"}`)

	return id, scope
}

func saveAgentClone(t *testing.T, s *AgentConversationService, id string, scope AgentRunScope, next *AgentJobSubmission, account uint) (*AgentToolOutput, error) {
	t.Helper()
	raw, err := json.Marshal(agentActionOutput{Status: agentActionAccepted, Submission: next})
	mustAgentTestNoError(t, err)
	result := &AgentToolOutput{MessageID: "answer", ToolCallID: "first", State: agentToolStateAvailable,
		AccountID: account, PageContext: scope.PageContext, Output: raw,
		ReserveJobName: func(prefix string) string { return prefix + "-user-261207-clone" }}
	return result, s.SaveToolOutput(t.Context(), 1, AgentIdentityUser, id, result)
}

func agentClonePhase(t *testing.T, output *AgentToolOutput) string {
	t.Helper()
	var result agentActionOutput
	mustAgentTestNoError(t, json.Unmarshal(output.Output, &result))
	if result.Submission == nil {
		t.Fatal("missing clone submission")
	}
	return result.Submission.Phase
}

func TestAgentCloneConfirmationIsBoundAndConsumedOnce(t *testing.T) {
	s := NewAgentConversationService(newAgentConversationTestDB(t))
	id, scope := prepareAgentCloneFixture(t, s, false)
	ctx := t.Context()
	revision := uuid.NewString()
	request := func(next *AgentJobSubmission, account uint) (*AgentToolOutput, error) {
		return saveAgentClone(t, s, id, scope, next, account)
	}
	next := AgentJobSubmission{Phase: jobPrepared, Revision: revision, InstanceID: scope.PageContext.Form.InstanceID, SchemaVersion: 1}
	_, err := request(&next, scope.AccountID)
	mustAgentTestNoError(t, err)
	stale := next
	stale.Phase, stale.InstanceID = jobConfirmed, uuid.NewString()
	_, err = request(&stale, scope.AccountID)
	mustAgentTestError(t, err)

	next.Phase = jobConfirmed
	_, err = request(&next, scope.AccountID)
	mustAgentTestError(t, err)
	digest := sha256.Sum256([]byte("confirmed job body"))
	next.RequestDigest = hex.EncodeToString(digest[:])
	_, err = request(&next, scope.AccountID+1)
	mustAgentTestError(t, err)
	confirmed, err := request(&next, scope.AccountID)
	mustAgentTestNoError(t, err)
	if !confirmed.Claimed {
		t.Fatal("the confirmation did not grant a one-time claim")
	}
	_, err = request(&next, scope.AccountID)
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
	next.Phase = jobSubmissionUnknown
	_, err = request(&next, scope.AccountID)
	mustAgentTestError(t, err)
	mustAgentTestNoError(t, s.RecordJobSubmissionFailure(ctx, claim, true, "request_failed"))
	mustAgentTestNoError(t, s.FinishJobSubmission(ctx, claim))
	mustAgentTestNoError(t, s.RecordJobSubmissionFailure(ctx, claim, false, "request_failed"))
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

func TestAgentCloneReconcilesOnlyCompletedActivation(t *testing.T) {
	s := NewAgentConversationService(newAgentConversationTestDB(t))
	id, scope := prepareAgentCloneFixture(t, s, false)
	mustAgentTestNoError(t, s.db.Exec(`CREATE TABLE jobs (
		id INTEGER PRIMARY KEY, user_id INTEGER, account_id INTEGER, job_name TEXT, created_at TIMESTAMP, updated_at TIMESTAMP, deleted_at TIMESTAMP, attributes TEXT
	)`).Error)
	next := AgentJobSubmission{Phase: jobPrepared, Revision: uuid.NewString(), InstanceID: scope.PageContext.Form.InstanceID, SchemaVersion: 1}
	request := func(phase string) string {
		next.Phase = phase
		result, err := saveAgentClone(t, s, id, scope, &next, scope.AccountID)
		mustAgentTestNoError(t, err)
		return agentClonePhase(t, result)
	}
	mustAgentTestEqual(t, request(jobPrepared), jobPrepared)
	next.RequestDigest = strings.Repeat("2", sha256.Size*2)
	mustAgentTestEqual(t, request(jobConfirmed), jobConfirmed)
	mustAgentTestEqual(t, request(jobReconcile), jobConfirmed)
	header, _ := json.Marshal(AgentJobSubmissionRef{ConversationID: id, MessageID: "answer", ToolCallID: "first", Revision: next.Revision})
	claim, err := s.TakeJobSubmission(t.Context(), 1, scope.AccountID, "jpt", string(header), next.RequestDigest)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.RecordJobSubmissionFailure(t.Context(), claim, true, "request_failed"))
	job := model.Job{JobName: claim.JobName, UserID: 1, AccountID: scope.AccountID,
		Attributes: datatypes.NewJSONType(&batch.Job{ObjectMeta: metav1.ObjectMeta{
			Annotations: map[string]string{"crater.raids-lab.github.io/agent-job-revision": next.Revision},
		}}),
	}
	mustAgentTestNoError(t, s.db.Select("UserID", "AccountID", "JobName", "Attributes").Create(&job).Error)
	mustAgentTestNoError(t, s.db.Delete(&job).Error)
	// A job that appeared and was rolled back has no completion marker.
	mustAgentTestEqual(t, request(jobReconcile), jobSubmissionUnknown)
	actual := job.Attributes.Data()
	actual.Annotations[vcjob.AnnotationKeyAgentJobCompleted] = next.Revision
	mustAgentTestNoError(t, s.db.Unscoped().Model(&job).Update("attributes", datatypes.NewJSONType(actual)).Error)
	mustAgentTestEqual(t, request(jobReconcile), jobSubmitted)
	mustAgentTestNoError(t, s.db.Unscoped().Delete(&job).Error)
	mustAgentTestEqual(t, request(jobReconcile), jobSubmitted)
}

func TestAgentCloneRequiresCurrentAppliedPatchOrExplicitKeep(t *testing.T) {
	s := NewAgentConversationService(newAgentConversationTestDB(t))
	id, scope := prepareAgentCloneFixture(t, s, true)
	next := AgentJobSubmission{Phase: jobPrepared, Revision: uuid.NewString(), InstanceID: scope.PageContext.Form.InstanceID, SchemaVersion: 1}
	_, err := saveAgentClone(t, s, id, scope, &next, scope.AccountID)
	mustAgentTestError(t, err)
	prepareClonePatch(t, s, id, scope)
	next.PatchToolCallID = "patch-clone"
	patch := func(out string) {
		saveAgentActionTest(t, s, id, "patch-clone", scope, out)
	}
	patch(`{"status":"accepted","application":"pending","changedPaths":["task.resource.cpu"]}`)
	_, err = saveAgentClone(t, s, id, scope, &next, scope.AccountID)
	mustAgentTestError(t, err)
	patch(`{"status":"accepted","application":"applied"}`)
	refreshed := *scope.PageContext
	form := *scope.PageContext.Form
	form.InstanceID = uuid.NewString()
	refreshed.Form = &form
	refreshedScope := scope
	refreshedScope.PageContext = &refreshed
	stale := next
	stale.InstanceID = form.InstanceID
	_, err = saveAgentClone(t, s, id, refreshedScope, &stale, scope.AccountID)
	mustAgentTestError(t, err)
	prepared, err := saveAgentClone(t, s, id, scope, &next, scope.AccountID)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, agentClonePhase(t, prepared), jobPrepared)
	stale.PreviousRevision, stale.Revision, stale.KeepCurrent = next.Revision, uuid.NewString(), true
	stale.PatchToolCallID = ""
	reprepared, err := saveAgentClone(t, s, id, refreshedScope, &stale, scope.AccountID)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, agentClonePhase(t, reprepared), jobPrepared)
}

func TestAgentCloneCancelInAnotherAccountRetiresPendingProposal(t *testing.T) {
	s := NewAgentConversationService(newAgentConversationTestDB(t))
	id, scope := prepareAgentCloneFixture(t, s, true)
	prepareClonePatch(t, s, id, scope)
	canceled, err := saveAgentClone(t, s, id, scope, &AgentJobSubmission{Phase: jobSubmissionCanceled}, scope.AccountID+1)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, agentClonePhase(t, canceled), jobSubmissionCanceled)
	parts, err := decodeAgentActions(canceled.Message.Parts)
	mustAgentTestNoError(t, err)
	patch := parts[agentActionIndex(parts, "patch-clone")]
	mustAgentTestEqual(t, agentPartString(patch, "state"), agentToolStateAvailable)
	mustAgentTestEqual(t, string(patch["output"]), `{"status":"rejected"}`)
	response := &AgentToolOutput{MessageID: "answer", ToolCallID: "patch-clone", State: agentToolStateAvailable,
		AccountID: scope.AccountID, PageContext: scope.PageContext, Output: json.RawMessage(`{"status":"accepted","application":"pending"}`)}
	mustAgentTestError(t, s.SaveToolOutput(t.Context(), 1, AgentIdentityUser, id, response))
	saveAgentActionTest(t, s, id, "second", scope, `{"status":"accepted","path":"/portal/env/images"}`)
}

func TestAgentCloneContinuationRetiresOnlyDuplicateSuggestionsForItsForm(t *testing.T) {
	s := NewAgentConversationService(newAgentConversationTestDB(t))
	id, scope := prepareAgentCloneFixture(t, s, true)
	var message model.AgentMessage
	mustAgentTestNoError(t, s.db.Where("conversation_id = ? AND id = ?", id, "answer").First(&message).Error)
	parts, err := decodeAgentActions(message.Parts)
	mustAgentTestNoError(t, err)
	for _, tc := range []struct {
		id, instance string
		cpu          int
	}{
		{"duplicate", scope.PageContext.Form.InstanceID, 1},
		{"different-value", scope.PageContext.Form.InstanceID, 2},
		{"different-form", uuid.NewString(), 1},
	} {
		input, err := json.Marshal(map[string]any{
			"instanceId": tc.instance, "capabilityId": scope.PageContext.Form.CapabilityID, "schemaVersion": 1,
			"patches": []map[string]any{{"path": "task.resource.cpu", "value": tc.cpu, "reason": "Different explanation"}},
		})
		mustAgentTestNoError(t, err)
		parts = append(parts, map[string]json.RawMessage{"type": mustMarshalJSON(agentToolFormPatch),
			"toolCallId": mustMarshalJSON(tc.id), "state": mustMarshalJSON(agentToolStatePending), "input": input})
	}
	encoded, err := encodeAgentMessageParts(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.db.Model(&message).Update("parts", datatypes.JSON(encoded)).Error)
	prepareClonePatch(t, s, id, scope)
	mustAgentTestNoError(t, s.db.First(&message, "id = ?", "answer").Error)
	parts, err = decodeAgentActions(message.Parts)
	mustAgentTestNoError(t, err)
	for _, name := range []string{"different-value", "different-form", "patch-clone"} {
		mustAgentTestEqual(t, agentPartString(parts[agentActionIndex(parts, name)], "state"), agentToolStatePending)
	}
	duplicate := parts[agentActionIndex(parts, "duplicate")]
	mustAgentTestEqual(t, agentPartString(duplicate, "state"), agentToolStateAvailable)
	mustAgentTestEqual(t, string(duplicate["output"]), `{"status":"superseded"}`)
	// A history saved before deduplication can still cancel its old suggestions.
	duplicate["state"] = mustMarshalJSON(agentToolStatePending)
	delete(duplicate, "output")
	encoded, err = encodeAgentMessageParts(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.db.Model(&message).Update("parts", datatypes.JSON(encoded)).Error)
	canceled, err := saveAgentClone(t, s, id, scope, &AgentJobSubmission{Phase: jobSubmissionCanceled}, scope.AccountID+1)
	mustAgentTestNoError(t, err)
	parts, err = decodeAgentActions(canceled.Message.Parts)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, string(parts[agentActionIndex(parts, "duplicate")]["output"]), `{"status":"superseded"}`)
}

func prepareClonePatch(t *testing.T, s *AgentConversationService, id string, scope AgentRunScope) {
	t.Helper()
	var message model.AgentMessage
	mustAgentTestNoError(t, s.db.Where("conversation_id = ? AND id = ?", id, "answer").First(&message).Error)
	answer := &AgentUIMessage{ID: message.ID, Role: message.Role, Parts: json.RawMessage(message.Parts)}
	run, err := s.PrepareRun(t.Context(), 1, AgentIdentityUser, id, &answer.ID, AgentRunModeContinue, answer, scope)
	mustAgentTestNoError(t, err)
	parts, err := decodeAgentActions(run.Messages[len(run.Messages)-1].Parts)
	mustAgentTestNoError(t, err)
	input, err := json.Marshal(map[string]any{
		"instanceId": scope.PageContext.Form.InstanceID, "capabilityId": scope.PageContext.Form.CapabilityID,
		"schemaVersion": 1, "sourceToolCallId": "first",
		"patches": []map[string]any{{"path": "task.resource.cpu", "value": 1}},
	})
	mustAgentTestNoError(t, err)
	parts = append(parts, map[string]json.RawMessage{"type": mustMarshalJSON(agentToolFormPatch),
		"toolCallId": mustMarshalJSON("patch-clone"), "state": mustMarshalJSON(agentToolStatePending), "input": input})
	answer.Parts, err = json.Marshal(parts)
	mustAgentTestNoError(t, err)
	mustAgentTestNoError(t, s.CompleteRun(t.Context(), 1, AgentIdentityUser, run.RunID, AgentRunCompletion{
		Status: AgentRunStatusCompleted, Message: answer,
	}))
}
