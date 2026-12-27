//go:build agent

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

func TestAdminAgentAuditPostgresReadsOneSnapshot(t *testing.T) {
	writerDB, schema := newAgentAuditPostgresDB(t)
	readerDB := openAgentAuditPostgres(t)
	mustAgentTestNoError(t, readerDB.Exec("SET search_path TO "+schema).Error)
	writer := NewAgentConversationService(writerDB)
	reader := NewAgentConversationService(readerDB)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	id := uuid.NewString()
	prepared, err := writer.PrepareRun(ctx, 1, AgentIdentityUser, id, nil, AgentRunModeAppend,
		agentTestUserMessagePointer("question", "List nodes"))
	mustAgentTestNoError(t, err)

	readRuns := make(chan struct{})
	resume := make(chan struct{})
	mustAgentTestNoError(t, readerDB.Callback().Query().After("gorm:query").Register("hold_agent_audit_after_runs", func(tx *gorm.DB) {
		if tx.Statement.Context == ctx && tx.Statement.Table == "agent_runs" {
			close(readRuns)
			select {
			case <-resume:
			case <-ctx.Done():
			}
		}
	}))
	type auditResult struct {
		detail *AdminAgentAuditDetail
		err    error
	}
	snapshot := make(chan auditResult, 1)
	go func() {
		detail, readErr := reader.GetAuditForAdmin(ctx, id)
		snapshot <- auditResult{detail: detail, err: readErr}
	}()
	select {
	case <-readRuns:
	case result := <-snapshot:
		t.Fatalf("audit returned before reading runs: %v", result.err)
	case <-ctx.Done():
		t.Fatal("audit did not reach the run query")
	}

	reply := &AgentUIMessage{ID: "answer", Role: agentRoleAssistant, Parts: json.RawMessage(`[
		{"type":"tool-list_nodes","state":"output-available","output":[{"name":"worker"}]},
		{"type":"text","text":"The node query completed."}
	]`)}
	mustAgentTestNoError(t, writer.CompleteRun(ctx, 1, AgentIdentityUser, prepared.RunID, AgentRunCompletion{
		Status: AgentRunStatusCompleted, Message: reply,
	}))
	close(resume)
	select {
	case result := <-snapshot:
		mustAgentTestNoError(t, result.err)
		mustAgentTestLength(t, len(result.detail.Runs), 1)
		mustAgentTestEqual(t, result.detail.Runs[0].Status, AgentRunStatusRunning)
		mustAgentTestLength(t, len(result.detail.Runs[0].Tools), 0)
		mustAgentTestLength(t, len(result.detail.Messages), 1)
	case <-ctx.Done():
		t.Fatal("audit did not complete after the concurrent write")
	}

	latest, err := reader.GetAuditForAdmin(t.Context(), id)
	mustAgentTestNoError(t, err)
	mustAgentTestLength(t, len(latest.Runs), 1)
	mustAgentTestEqual(t, latest.Runs[0].Status, AgentRunStatusCompleted)
	mustAgentTestLength(t, len(latest.Runs[0].Tools), 1)
	mustAgentTestLength(t, len(latest.Messages), 2)
	mustAgentTestEqual(t, latest.Messages[1].ID, reply.ID)
}

func TestAdminAgentAuditPostgresFormPreparationRetries(t *testing.T) {
	testAdminAgentAuditFormPreparationRetries(t, func(t *testing.T) *AgentConversationService {
		db, _ := newAgentAuditPostgresDB(t)
		return NewAgentConversationService(db)
	})
}

func BenchmarkAdminAgentAuditLongConversation(b *testing.B) {
	db, _ := newAgentAuditPostgresDB(b)
	s := NewAgentConversationService(db)
	ctx := b.Context()
	const turns = 300
	conversationID := uuid.NewString()
	now := time.Now()
	mustAgentTestNoError(b, db.Create(&model.AgentConversation{
		ID: conversationID, UserID: 1, IdentityScope: string(AgentIdentityUser),
	}).Error)

	nodes := make([]map[string]any, 630)
	for index := range nodes {
		nodes[index] = map[string]any{
			"name":  fmt.Sprintf("fixture-node-%04d", index),
			"pool":  fmt.Sprintf("pool-%02d", index%37),
			"ready": index%8 != 0, "total": 8, "available": index % 9,
		}
	}
	replyParts, err := json.Marshal([]map[string]any{
		{"type": "tool-list_nodes", "state": agentToolStateAvailable, "output": nodes},
		{"type": "text", "text": "**Node query complete.** Review the available capacity before submitting a job."},
	})
	mustAgentTestNoError(b, err)
	userParts := []byte(`[{"type":"text","text":"List nodes and summarize capacity."}]`)
	runs := make([]model.AgentRun, 0, turns)
	messages := make([]model.AgentMessage, 0, turns*2)
	for index := range turns {
		runID, userID := fmt.Sprintf("fixture-run-%d", index), fmt.Sprintf("fixture-user-%d", index)
		runs = append(runs, model.AgentRun{ID: runID, ConversationID: conversationID, TriggerMessageID: userID,
			Status: AgentRunStatusCompleted, StartedAt: now.Add(time.Duration(index) * time.Second)})
		var supersededAt *time.Time
		if index%4 == 0 {
			supersededAt = &now
		}
		messages = append(messages,
			model.AgentMessage{ID: userID, ConversationID: conversationID, Role: agentRoleUser, Sequence: int64(2*index + 1),
				Parts: userParts, SupersededAt: supersededAt},
			model.AgentMessage{ID: fmt.Sprintf("fixture-assistant-%d", index), ConversationID: conversationID,
				Role: agentRoleAssistant, Sequence: int64(2*index + 2), RunID: &runID, Parts: replyParts, SupersededAt: supersededAt},
		)
	}
	mustAgentTestNoError(b, db.CreateInBatches(runs, 50).Error)
	mustAgentTestNoError(b, db.CreateInBatches(messages, 20).Error)

	b.ReportAllocs()
	var responseBytes int
	for b.Loop() {
		detail, err := s.GetAuditForAdmin(ctx, conversationID)
		mustAgentTestNoError(b, err)
		response, err := json.Marshal(detail)
		mustAgentTestNoError(b, err)
		responseBytes = len(response)
	}
	b.ReportMetric(float64(turns*(len(replyParts)+len(userParts))), "input-parts-B/op")
	b.ReportMetric(float64(responseBytes), "response-B/op")
}

func openAgentAuditPostgres(t testing.TB) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set CRATER_TEST_POSTGRES_DSN to an isolated PostgreSQL test database")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("open PostgreSQL fixture database failed")
	}
	connection, err := db.DB()
	mustAgentTestNoError(t, err)
	connection.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = connection.Close() })
	return db
}

func newAgentAuditPostgresDB(t testing.TB) (db *gorm.DB, schema string) {
	t.Helper()
	db = openAgentAuditPostgres(t)
	schema = "agent_audit_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	mustAgentTestNoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		if err := db.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	mustAgentTestNoError(t, db.Exec("SET search_path TO "+schema).Error)
	mustAgentTestNoError(t, db.AutoMigrate(&model.AgentConversation{}, &model.AgentRun{}, &model.AgentMessage{}, &model.Account{}))
	return db, schema
}

func TestAgentClonePostgresOneTimeConfirmation(t *testing.T) {
	writerDB, schema := newAgentAuditPostgresDB(t)
	readerDB := openAgentAuditPostgres(t)
	mustAgentTestNoError(t, readerDB.Exec("SET search_path TO "+schema).Error)
	writer, reader := NewAgentConversationService(writerDB), NewAgentConversationService(readerDB)
	id, scope := prepareAgentCloneFixture(t, writer, false)
	next := AgentJobSubmission{
		Phase: jobPrepared, Revision: uuid.NewString(), InstanceID: scope.PageContext.Form.InstanceID,
		SchemaVersion: 1, RequestDigest: strings.Repeat("a", 64),
	}
	_, err := saveAgentClone(t, writer, id, scope, &next, scope.AccountID)
	mustAgentTestNoError(t, err)

	race := func(action func(*AgentConversationService) error) {
		t.Helper()
		raceAgentCloneTransitions(t, func() error { return action(writer) }, func() error { return action(reader) })
	}
	next.Phase = jobConfirmed
	race(func(actor *AgentConversationService) error {
		_, err := saveAgentClone(t, actor, id, scope, &next, scope.AccountID)
		return err
	})

	// The client lost the confirmation response. Neither reconciliation nor
	// issuing a new preparation can consume the previous confirmation.
	reconcile := next
	reconcile.Phase = jobReconcile
	result, err := saveAgentClone(t, reader, id, scope, &reconcile, scope.AccountID)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, agentClonePhase(t, result), jobConfirmed)
	previous := next.Revision
	next.Phase, next.PreviousRevision, next.Revision = jobPrepared, previous, uuid.NewString()
	result, err = saveAgentClone(t, reader, id, scope, &next, scope.AccountID)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, agentClonePhase(t, result), jobPrepared)
	next.Phase = jobConfirmed
	_, err = saveAgentClone(t, writer, id, scope, &next, scope.AccountID)
	mustAgentTestNoError(t, err)

	ref := AgentJobSubmissionRef{ConversationID: id, MessageID: "answer", ToolCallID: "first", Revision: previous}
	header, _ := json.Marshal(ref)
	_, err = reader.TakeJobSubmission(t.Context(), 1, scope.AccountID, "jpt", string(header), next.RequestDigest)
	mustAgentTestError(t, err)
	ref.Revision = next.Revision
	header, _ = json.Marshal(ref)
	claimed := make(chan *AgentJobSubmissionClaim, 1)
	race(func(actor *AgentConversationService) error {
		claim, err := actor.TakeJobSubmission(t.Context(), 1, scope.AccountID, "jpt", string(header), next.RequestDigest)
		if err == nil {
			claimed <- claim
		}
		return err
	})
	canceled := next
	canceled.Phase = jobSubmissionCanceled
	_, err = saveAgentClone(t, reader, id, scope, &canceled, scope.AccountID)
	mustAgentTestError(t, err)
	mustAgentTestNoError(t, writer.FinishJobSubmission(t.Context(), <-claimed))
	reconcile.Revision = next.Revision
	result, err = saveAgentClone(t, reader, id, scope, &reconcile, scope.AccountID)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, agentClonePhase(t, result), jobSubmitted)
}

func TestAgentClonePostgresCrossAccountCancellation(t *testing.T) {
	writerDB, schema := newAgentAuditPostgresDB(t)
	readerDB := openAgentAuditPostgres(t)
	mustAgentTestNoError(t, readerDB.Exec("SET search_path TO "+schema).Error)
	writer, reader := NewAgentConversationService(writerDB), NewAgentConversationService(readerDB)
	id, scope := prepareAgentCloneFixture(t, writer, false)
	next := AgentJobSubmission{
		Phase: jobPrepared, Revision: uuid.NewString(), InstanceID: scope.PageContext.Form.InstanceID,
		SchemaVersion: 1, RequestDigest: strings.Repeat("a", 64),
	}
	_, err := saveAgentClone(t, writer, id, scope, &next, scope.AccountID)
	mustAgentTestNoError(t, err)
	next.Phase = jobConfirmed
	_, err = saveAgentClone(t, writer, id, scope, &next, scope.AccountID)
	mustAgentTestNoError(t, err)
	ref := AgentJobSubmissionRef{ConversationID: id, MessageID: "answer", ToolCallID: "first", Revision: next.Revision}
	header, err := json.Marshal(ref)
	mustAgentTestNoError(t, err)
	cancellation := AgentJobSubmission{Phase: jobSubmissionCanceled, Revision: next.Revision}
	var claim *AgentJobSubmissionClaim
	cancellationWon := raceAgentCloneTransitions(t, func() error {
		_, err := saveAgentClone(t, reader, id, scope, &cancellation, scope.AccountID+1)
		return err
	}, func() error {
		var err error
		claim, err = writer.TakeJobSubmission(t.Context(), 1, scope.AccountID, "jpt", string(header), next.RequestDigest)
		return err
	})
	result, err := saveAgentClone(t, reader, id, scope, &cancellation, scope.AccountID+1)
	if cancellationWon {
		mustAgentTestNoError(t, err)
		mustAgentTestEqual(t, agentClonePhase(t, result), jobSubmissionCanceled)
		return
	}
	mustAgentTestError(t, err)
	mustAgentTestNoError(t, writer.FinishJobSubmission(t.Context(), claim))
	next.Phase = jobReconcile
	result, err = saveAgentClone(t, reader, id, scope, &next, scope.AccountID)
	mustAgentTestNoError(t, err)
	mustAgentTestEqual(t, agentClonePhase(t, result), jobSubmitted)
}

func raceAgentCloneTransitions(t *testing.T, first, second func() error) bool {
	t.Helper()
	begin := make(chan struct{})
	firstResult, secondResult := make(chan error, 1), make(chan error, 1)
	go func() { <-begin; firstResult <- first() }()
	go func() { <-begin; secondResult <- second() }()
	close(begin)
	a, b := <-firstResult, <-secondResult
	if (a == nil) == (b == nil) {
		t.Fatalf("expected exactly one transition, got %v and %v", a, b)
	}
	return a == nil
}
