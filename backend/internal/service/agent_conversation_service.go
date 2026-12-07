package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	agentDefaultConversationTitle = ""
	agentMessageSchemaVersion     = 1
	agentMaximumTitleRunes        = 80
	agentMaximumMessageIDLength   = 128
	agentMaximumMessagePartsBytes = 256 << 10
	agentMaximumErrorLength       = 2048
	agentRunFailureTimeout        = 5 * time.Second
	agentRunExpiredMessage        = "Agent run expired before completion"

	AgentRunStatusRunning   = "running"
	AgentRunStatusCompleted = "completed"
	AgentRunStatusCanceled  = "canceled"
	AgentRunStatusFailed    = "failed"

	AgentRunModeAppend   = "append"
	AgentRunModeReplace  = "replace"
	AgentRunModeContinue = "continue"

	agentRoleUser           = "user"
	agentRoleAssistant      = "assistant"
	agentToolStateAvailable = "output-available"
	agentToolStateError     = "output-error"
)

type AgentConversationService struct {
	db *gorm.DB
}

type AgentConversationSummary struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	CustomTitle bool   `json:"customTitle"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

type AdminAgentConversationSummary struct {
	AgentConversationSummary
	UserID        uint          `json:"userId"`
	Username      string        `json:"username"`
	Nickname      string        `json:"nickname"`
	IdentityScope AgentIdentity `json:"identityScope"`
	MessageCount  int64         `json:"messageCount"`
}

type AdminAgentConversationQuery struct {
	Page          int
	PageSize      int
	Search        string
	IdentityScope AgentIdentity
	UserID        uint
}

type AdminAgentConversationPage struct {
	Items    []AdminAgentConversationSummary `json:"items"`
	Total    int64                           `json:"total"`
	Page     int                             `json:"page"`
	PageSize int                             `json:"pageSize"`
}

type AdminAgentSubjectSummary struct {
	UserID            uint          `json:"userId"`
	Username          string        `json:"username"`
	Nickname          string        `json:"nickname"`
	IdentityScope     AgentIdentity `json:"identityScope"`
	ConversationCount int64         `json:"conversationCount"`
	MessageCount      int64         `json:"messageCount"`
	UpdatedAt         int64         `json:"updatedAt"`
}

type AdminAgentSubjectQuery struct {
	Page          int
	PageSize      int
	Search        string
	IdentityScope AgentIdentity
}

type AdminAgentSubjectPage struct {
	Items    []AdminAgentSubjectSummary `json:"items"`
	Total    int64                      `json:"total"`
	Page     int                        `json:"page"`
	PageSize int                        `json:"pageSize"`
}

// AgentUIMessage is the versioned wire representation stored by Crater. Parts
// intentionally remain structured JSON so future AI SDK tool and file parts do
// not require a message-table migration.
type AgentUIMessage struct {
	ID       string           `json:"id"`
	Role     string           `json:"role"`
	Parts    json.RawMessage  `json:"parts"`
	Metadata json.RawMessage  `json:"metadata,omitempty"`
	Run      *AgentMessageRun `json:"run,omitempty"`
}

// AgentMessageRun describes a reply or the run for an unanswered user message.
type AgentMessageRun struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type PreparedAgentRun struct {
	RunID                  string            `json:"runId"`
	Messages               []AgentUIMessage  `json:"messages"`
	IdentityScope          AgentIdentity     `json:"identityScope"`
	PageContext            *AgentPageContext `json:"pageContext,omitempty"`
	ContinuationToolCallID string            `json:"continuationToolCallId,omitempty"`
	AccountID              uint              `json:"accountId,omitempty"`
}

type AgentRunScope struct {
	AccountID   uint
	PageContext *AgentPageContext
	ToolCallID  string
}

type AgentRunCompletion struct {
	Status       string          `json:"status"`
	Message      *AgentUIMessage `json:"message,omitempty"`
	ErrorMessage string          `json:"error,omitempty"`
}

func NewAgentConversationService(db *gorm.DB) *AgentConversationService {
	return &AgentConversationService{db: db}
}

func normalizeAdminAgentPage(page, pageSize int) (normalizedPage, normalizedPageSize int) {
	const (
		defaultPageSize = 20
		maximumPageSize = 100
	)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = defaultPageSize
	} else if pageSize > maximumPageSize {
		pageSize = maximumPageSize
	}
	return page, pageSize
}

func (s *AgentConversationService) ListAdminSubjects(
	ctx context.Context,
	options AdminAgentSubjectQuery,
) (*AdminAgentSubjectPage, error) {
	options.Page, options.PageSize = normalizeAdminAgentPage(options.Page, options.PageSize)
	if options.IdentityScope != "" {
		if _, err := ParseAgentIdentity(string(options.IdentityScope)); err != nil {
			return nil, err
		}
	}

	baseQuery := func() *gorm.DB {
		query := s.db.WithContext(ctx).
			Table("agent_conversations AS conversation").
			Joins("JOIN users ON users.id = conversation.user_id").
			Where("conversation.deleted_at IS NULL")
		if search := strings.TrimSpace(options.Search); search != "" {
			pattern := "%" + search + "%"
			query = query.Where(
				`LOWER(users.name) LIKE LOWER(?) OR LOWER(users.nickname) LIKE LOWER(?)
					OR CAST(conversation.user_id AS TEXT) LIKE ?`,
				pattern, pattern, pattern,
			)
		}
		if options.IdentityScope != "" {
			query = query.Where("conversation.identity_scope = ?", options.IdentityScope)
		}
		return query
	}

	groupedSubjects := baseQuery().
		Select("conversation.user_id, conversation.identity_scope").
		Group("conversation.user_id, conversation.identity_scope")
	var total int64
	if err := s.db.WithContext(ctx).Table("(?) AS subject", groupedSubjects).Count(&total).Error; err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to count Agent users for administrators")
	}

	type adminSubjectRecord struct {
		UserID            uint
		Username          string
		Nickname          string
		IdentityScope     string
		ConversationCount int64
		MessageCount      int64
		UpdatedAt         time.Time
	}
	var records []adminSubjectRecord
	aggregated := baseQuery().
		Select(`conversation.user_id AS user_id, users.name AS username, users.nickname AS nickname,
			conversation.identity_scope AS identity_scope,
			COUNT(DISTINCT conversation.id) AS conversation_count,
			COUNT(message.id) AS message_count`).
		Joins(`LEFT JOIN agent_messages AS message ON message.conversation_id = conversation.id
			AND message.superseded_at IS NULL`).
		Group("conversation.user_id, conversation.identity_scope, users.id")
	// Select a real timestamp column, rather than relying on a database driver's
	// type inference for MAX(timestamp), which differs between PostgreSQL and SQLite.
	err := s.db.WithContext(ctx).Table("(?) AS subject", aggregated).
		Select("subject.*, latest.updated_at AS updated_at").
		Joins(`JOIN agent_conversations AS latest ON latest.id = (
			SELECT recent.id FROM agent_conversations AS recent
			WHERE recent.user_id = subject.user_id AND recent.identity_scope = subject.identity_scope
			AND recent.deleted_at IS NULL ORDER BY recent.updated_at DESC, recent.id DESC LIMIT 1
		)`).
		Order("latest.updated_at DESC").
		Order("subject.user_id ASC").
		Order("subject.identity_scope ASC").
		Offset((options.Page - 1) * options.PageSize).
		Limit(options.PageSize).
		Scan(&records).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to list Agent users for administrators")
	}

	items := make([]AdminAgentSubjectSummary, 0, len(records))
	for index := range records {
		record := &records[index]
		items = append(items, AdminAgentSubjectSummary{
			UserID:            record.UserID,
			Username:          record.Username,
			Nickname:          record.Nickname,
			IdentityScope:     AgentIdentity(record.IdentityScope),
			ConversationCount: record.ConversationCount,
			MessageCount:      record.MessageCount,
			UpdatedAt:         record.UpdatedAt.UnixMilli(),
		})
	}
	return &AdminAgentSubjectPage{
		Items: items, Total: total, Page: options.Page, PageSize: options.PageSize,
	}, nil
}

func (s *AgentConversationService) ListConversations(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
) ([]AgentConversationSummary, error) {
	var records []model.AgentConversation
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND identity_scope = ?", userID, identity).
		Order("updated_at DESC").
		Find(&records).Error; err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to list Agent conversations")
	}
	items := make([]AgentConversationSummary, 0, len(records))
	for index := range records {
		items = append(items, conversationSummary(&records[index]))
	}
	return items, nil
}

func (s *AgentConversationService) ListAllConversations(
	ctx context.Context,
	options AdminAgentConversationQuery,
) (*AdminAgentConversationPage, error) {
	options.Page, options.PageSize = normalizeAdminAgentPage(options.Page, options.PageSize)
	if options.IdentityScope != "" {
		if _, err := ParseAgentIdentity(string(options.IdentityScope)); err != nil {
			return nil, err
		}
	}

	type adminConversationRecord struct {
		model.AgentConversation
		Username     string
		Nickname     string
		MessageCount int64
	}
	baseQuery := func() *gorm.DB {
		query := s.db.WithContext(ctx).
			Table("agent_conversations AS conversation").
			Joins("JOIN users ON users.id = conversation.user_id").
			Where("conversation.deleted_at IS NULL")
		if search := strings.TrimSpace(options.Search); search != "" {
			pattern := "%" + search + "%"
			query = query.Where(
				`LOWER(conversation.title) LIKE LOWER(?) OR LOWER(users.name) LIKE LOWER(?)
					OR LOWER(users.nickname) LIKE LOWER(?) OR CAST(conversation.user_id AS TEXT) LIKE ?`,
				pattern, pattern, pattern, pattern,
			)
		}
		if options.IdentityScope != "" {
			query = query.Where("conversation.identity_scope = ?", options.IdentityScope)
		}
		if options.UserID != 0 {
			query = query.Where("conversation.user_id = ?", options.UserID)
		}
		return query
	}

	var total int64
	if err := baseQuery().Distinct("conversation.id").Count(&total).Error; err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to count Agent conversations for administrators")
	}

	var records []adminConversationRecord
	err := baseQuery().
		Select(`conversation.*, users.name AS username, users.nickname AS nickname,
			COUNT(message.id) AS message_count`).
		Joins(`LEFT JOIN agent_messages AS message ON message.conversation_id = conversation.id
			AND message.superseded_at IS NULL`).
		Group("conversation.id, users.id").
		Order("conversation.updated_at DESC").
		Order("conversation.id ASC").
		Offset((options.Page - 1) * options.PageSize).
		Limit(options.PageSize).
		Scan(&records).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to list Agent conversations for administrators")
	}
	items := make([]AdminAgentConversationSummary, 0, len(records))
	for index := range records {
		record := &records[index]
		items = append(items, AdminAgentConversationSummary{
			AgentConversationSummary: conversationSummary(&record.AgentConversation),
			UserID:                   record.UserID,
			Username:                 record.Username,
			Nickname:                 record.Nickname,
			IdentityScope:            AgentIdentity(record.IdentityScope),
			MessageCount:             record.MessageCount,
		})
	}
	return &AdminAgentConversationPage{
		Items:    items,
		Total:    total,
		Page:     options.Page,
		PageSize: options.PageSize,
	}, nil
}

func (s *AgentConversationService) GetMessages(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	conversationID string,
) ([]AgentUIMessage, error) {
	if err := validateConversationID(conversationID); err != nil {
		return nil, err
	}
	if err := s.ensureOwnedConversation(ctx, s.db, userID, identity, conversationID); err != nil {
		return nil, err
	}
	return activeAgentHistory(ctx, s.db, conversationID)
}

func ensureAdminAgentConversation(db *gorm.DB, conversationID string) error {
	if err := validateConversationID(conversationID); err != nil {
		return err
	}
	var count int64
	if err := db.Model(&model.AgentConversation{}).
		Where("id = ?", conversationID).Count(&count).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent conversation")
	}
	if count == 0 {
		return agentConversationNotFound()
	}
	return nil
}

func (s *AgentConversationService) RenameConversation(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	conversationID string,
	title string,
) error {
	if err := validateConversationID(conversationID); err != nil {
		return err
	}
	title, err := validateConversationTitle(title)
	if err != nil {
		return err
	}
	result := s.db.WithContext(ctx).
		Model(&model.AgentConversation{}).
		Where("id = ? AND user_id = ? AND identity_scope = ?", conversationID, userID, identity).
		Updates(map[string]any{"title": title, "custom_title": true, "updated_at": time.Now()})
	if result.Error != nil {
		return bizerr.Internal.DatabaseError.Wrap(result.Error, "failed to rename Agent conversation")
	}
	if result.RowsAffected == 0 {
		return agentConversationNotFound()
	}
	return nil
}

func (s *AgentConversationService) UpdateGeneratedTitle(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	conversationID string,
	title string,
) error {
	if err := validateConversationID(conversationID); err != nil {
		return err
	}
	title, err := validateConversationTitle(title)
	if err != nil {
		return err
	}
	result := s.db.WithContext(ctx).
		Model(&model.AgentConversation{}).
		Where(
			"id = ? AND user_id = ? AND identity_scope = ? AND custom_title = ?",
			conversationID, userID, identity, false,
		).
		Updates(map[string]any{"title": title, "updated_at": time.Now()})
	if result.Error != nil {
		return bizerr.Internal.DatabaseError.Wrap(result.Error, "failed to update Agent conversation title")
	}
	if result.RowsAffected == 0 {
		if findErr := s.ensureOwnedConversation(ctx, s.db, userID, identity, conversationID); findErr != nil {
			return findErr
		}
	}
	return nil
}

func (s *AgentConversationService) DeleteConversation(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	conversationID string,
) error {
	if err := validateConversationID(conversationID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ensureOwnedAgentConversation(ctx, tx, userID, identity, conversationID); err != nil {
			return err
		}
		if err := tx.Unscoped().Where("conversation_id = ?", conversationID).
			Delete(&model.AgentMessage{}).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to delete Agent conversation messages")
		}
		if err := tx.Unscoped().Where("conversation_id = ?", conversationID).
			Delete(&model.AgentRun{}).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to delete Agent conversation runs")
		}
		if err := tx.Unscoped().Where(
			"id = ? AND user_id = ? AND identity_scope = ?", conversationID, userID, identity,
		).Delete(&model.AgentConversation{}).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to delete Agent conversation")
		}
		return nil
	})
}

func (s *AgentConversationService) CancelActiveRun(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	conversationID string,
	triggerMessageID string,
) (bool, error) {
	if err := validateConversationID(conversationID); err != nil {
		return false, err
	}
	if triggerMessageID == "" || len(triggerMessageID) > agentMaximumMessageIDLength {
		return false, bizerr.BadRequest.ParameterError.New("Agent trigger message is required")
	}
	canceled := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ensureOwnedAgentConversation(ctx, tx, userID, identity, conversationID); err != nil {
			return err
		}
		now := time.Now()
		var activeRuns []model.AgentRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("conversation_id = ? AND trigger_message_id = ? AND status = ?",
			conversationID, triggerMessageID, AgentRunStatusRunning).Find(&activeRuns).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent actions for cancellation")
		}
		result := tx.Model(&model.AgentRun{}).
			Where(
				"conversation_id = ? AND user_id = ? AND identity_scope = ? AND status = ? AND trigger_message_id = ?",
				conversationID, userID, identity, AgentRunStatusRunning, triggerMessageID,
			).
			Updates(map[string]any{
				"status":        AgentRunStatusCanceled,
				"finished_at":   now,
				"error_message": "Agent response canceled by user",
			})
		if result.Error != nil {
			return bizerr.Internal.DatabaseError.Wrap(result.Error, "failed to cancel Agent response")
		}
		for index := range activeRuns {
			if err := finishAgentAction(ctx, tx, &activeRuns[index], AgentRunStatusCanceled); err != nil {
				return err
			}
		}
		canceled = result.RowsAffected > 0
		return nil
	})
	return canceled, err
}

func (s *AgentConversationService) PrepareRun(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	conversationID string,
	parentMessageID *string,
	mode string,
	candidate *AgentUIMessage,
	scopes ...AgentRunScope,
) (*PreparedAgentRun, error) {
	if err := validateConversationID(conversationID); err != nil {
		return nil, err
	}
	if mode != AgentRunModeAppend && mode != AgentRunModeReplace && mode != AgentRunModeContinue {
		return nil, bizerr.BadRequest.ParameterError.New("Agent run mode is invalid")
	}
	if candidate == nil {
		return nil, bizerr.BadRequest.MissingParameter.New("message is required")
	}
	expectedRole := agentRoleUser
	if mode == AgentRunModeContinue {
		expectedRole = agentRoleAssistant
		// Continuations only use the identifier; all parts come from the saved message.
		candidate = &AgentUIMessage{ID: candidate.ID, Role: candidate.Role,
			Parts: json.RawMessage(`[{"type":"text","text":"Continue saved action"}]`)}
	}
	if err := validateAgentUIMessage(candidate, expectedRole); err != nil {
		return nil, err
	}

	prepared := &PreparedAgentRun{}
	var scope AgentRunScope
	if len(scopes) > 0 {
		scope = scopes[0]
	}
	if mode == AgentRunModeContinue && scope.ToolCallID == "" {
		return nil, bizerr.BadRequest.MissingParameter.New("continuationToolCallId is required; refresh the page and confirm again")
	}
	if err := ValidateAgentPageContext(scope.PageContext, identity); err != nil {
		return nil, err
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if mode == AgentRunModeContinue {
			return prepareAgentActionContinuation(
				ctx, tx, userID, identity, conversationID, parentMessageID, candidate, prepared, scope,
			)
		}
		return prepareAgentRunTransaction(
			ctx, tx, userID, identity, conversationID, parentMessageID, mode, candidate, prepared, scope,
		)
	})
	if err != nil {
		return nil, err
	}
	return prepared, nil
}

func (s *AgentConversationService) CompleteRun(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	runID string,
	completion AgentRunCompletion,
) (err error) {
	if _, err := uuid.Parse(runID); err != nil {
		return bizerr.BadRequest.ParameterError.New("run id is invalid")
	}
	// Closing a failed completion must not depend on the request's canceled context.
	defer func() {
		s.finalizeFailedCompletion(ctx, userID, identity, runID, completion, err)
	}()
	if !isTerminalRunStatus(completion.Status) {
		return bizerr.BadRequest.ParameterError.New("run status is invalid")
	}
	message, err := publicAgentReply(completion.Message)
	if err != nil {
		return err
	}
	completion.Message = message
	if completion.Status == AgentRunStatusCompleted && completion.Message == nil {
		return bizerr.BadRequest.MissingParameter.New("completed Agent run requires an assistant message")
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		run, err := lockAgentRunForCompletion(ctx, tx, runID, userID, identity)
		if err != nil {
			return err
		}
		if isTerminalRunStatus(run.Status) {
			if run.Status == AgentRunStatusCanceled && completion.Status == AgentRunStatusCanceled && completion.Message != nil {
				return saveLateCanceledAssistantMessage(ctx, tx, &run, completion.Message)
			}
			return nil
		}

		if completion.Message != nil {
			if err := saveAssistantMessage(ctx, tx, &run, completion.Message, completion.Status); err != nil {
				return err
			}
		}
		if err := finishAgentAction(ctx, tx, &run, completion.Status); err != nil {
			return err
		}
		now := time.Now()
		updates := map[string]any{
			"status":        completion.Status,
			"finished_at":   now,
			"error_message": truncateString(completion.ErrorMessage, agentMaximumErrorLength),
		}
		if err := tx.Model(&run).Updates(updates).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to complete Agent run")
		}
		return nil
	})
}

func lockAgentRunForCompletion(ctx context.Context, tx *gorm.DB, runID string,
	userID uint, identity AgentIdentity,
) (model.AgentRun, error) {
	var run model.AgentRun
	err := tx.Where("id = ? AND user_id = ? AND identity_scope = ?", runID, userID, identity).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return run, bizerr.NotFound.DataBaseNotFound.New("Agent run not found")
	}
	if err != nil {
		return run, bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent run")
	}
	// Confirmation, cancellation and completion must lock the conversation first.
	if err := ensureOwnedAgentConversation(ctx, tx, userID, identity, run.ConversationID); err != nil {
		return run, err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&run).Error; err != nil {
		return run, bizerr.Internal.DatabaseError.Wrap(err, "failed to lock Agent run")
	}
	return run, nil
}

func (s *AgentConversationService) finalizeFailedCompletion(
	ctx context.Context, userID uint, identity AgentIdentity, runID string,
	completion AgentRunCompletion, completionErr error,
) {
	if completionErr == nil || (completion.Message == nil && completion.Status == AgentRunStatusFailed) {
		return
	}
	if err := s.FailRun(ctx, userID, identity, runID, completionErr); err != nil {
		klog.ErrorS(err, "Failed to close Agent run after completion failure", "runID", runID)
	}
}

func (s *AgentConversationService) FailRun(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	runID string,
	runErr error,
) error {
	// A canceled HTTP request must not prevent its persisted run from being closed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentRunFailureTimeout)
	defer cancel()
	message := ""
	if runErr != nil {
		message = runErr.Error()
	}
	return s.CompleteRun(ctx, userID, identity, runID, AgentRunCompletion{
		Status:       AgentRunStatusFailed,
		ErrorMessage: message,
	})
}

const (
	agentMaximumContextMessages = 100
	agentMaximumContextBytes    = 256 << 10
)

func prepareAgentRunTransaction(
	ctx context.Context,
	tx *gorm.DB,
	userID uint,
	identity AgentIdentity,
	conversationID string,
	parentMessageID *string,
	mode string,
	candidate *AgentUIMessage,
	prepared *PreparedAgentRun,
	scope AgentRunScope,
) error {
	conversation, err := findOrCreateAgentConversation(ctx, tx, userID, identity, conversationID)
	if err != nil {
		return err
	}
	if err := ensureNoRunningAgentRun(ctx, tx, conversationID); err != nil {
		return err
	}
	active, err := activeAgentMessages(ctx, tx, conversationID)
	if err != nil {
		return err
	}
	prefixLength, err := resolveAgentMessagePrefix(active, parentMessageID, mode)
	if err != nil {
		return err
	}
	if err := supersedeMessages(ctx, tx, active[prefixLength:]); err != nil {
		return err
	}
	if err := ensureMessageIDAvailable(ctx, tx, candidate.ID); err != nil {
		return err
	}

	sequence, err := nextMessageSequence(ctx, tx, conversationID)
	if err != nil {
		return err
	}
	var parentID *string
	if prefixLength > 0 {
		parent := active[prefixLength-1].ID
		parentID = &parent
	}
	now := time.Now()
	userMessage := model.AgentMessage{
		ID:              candidate.ID,
		ConversationID:  conversationID,
		ParentMessageID: parentID,
		Sequence:        sequence,
		Role:            agentRoleUser,
		Status:          AgentRunStatusCompleted,
		SchemaVersion:   agentMessageSchemaVersion,
		Parts:           datatypes.JSON(cloneJSON(candidate.Parts)),
		Metadata:        datatypes.JSON(cloneJSON(candidate.Metadata)),
	}
	if err := tx.Create(&userMessage).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to save Agent user message")
	}

	runID := uuid.NewString()
	run := model.AgentRun{
		ID:               runID,
		ConversationID:   conversationID,
		UserID:           userID,
		IdentityScope:    string(identity),
		TriggerMessageID: candidate.ID,
		Status:           AgentRunStatusRunning,
		StartedAt:        now,
		AccountID:        scope.AccountID,
	}
	if scope.PageContext != nil {
		encoded, err := json.Marshal(scope.PageContext)
		if err != nil {
			return bizerr.BadRequest.ParameterError.Wrap(err, "invalid Agent run context")
		}
		run.Context = datatypes.JSON(encoded)
	}
	if err := tx.Create(&run).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to create Agent run")
	}
	if err := tx.Model(conversation).Update("updated_at", now).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to update Agent conversation")
	}

	contextRecords := append(append([]model.AgentMessage{}, active[:prefixLength]...), userMessage)
	// Bound the database lookup by message count, then budget only the history sent to the model.
	contextRecords = contextRecords[max(0, len(contextRecords)-agentMaximumContextMessages):]
	contextRecords, err = filterInterruptedAgentHistory(tx, conversationID, contextRecords, scope.AccountID)
	if err != nil {
		return err
	}
	prepared.RunID = runID
	prepared.AccountID = scope.AccountID
	prepared.Messages, err = scopedAgentContext(tx, trimAgentContext(contextRecords), scope.AccountID)
	return err
}

func filterInterruptedAgentHistory(
	tx *gorm.DB, conversationID string, records []model.AgentMessage, accountID uint,
) ([]model.AgentMessage, error) {
	messageIDs := make([]string, 0, len(records))
	runIDs := make([]string, 0, len(records))
	for index := range records {
		record := &records[index]
		messageIDs = append(messageIDs, record.ID)
		if record.RunID != nil {
			runIDs = append(runIDs, *record.RunID)
		}
	}
	var runs []model.AgentRun
	if err := tx.Select("id", "trigger_message_id", "account_id").
		Where("conversation_id = ? AND status IN ? AND (trigger_message_id IN ? OR id IN ?)",
			conversationID, []string{AgentRunStatusFailed, AgentRunStatusCanceled}, messageIDs, runIDs).
		Find(&runs).Error; err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to load unsuccessful Agent runs")
	}
	// Interrupted prompts are reusable in the originating account; their outputs are never reused.
	otherAccountPrompts := make(map[string]bool, len(runs))
	interruptedRuns := make(map[string]bool, len(runs))
	for index := range runs {
		run := &runs[index]
		if run.AccountID != accountID {
			otherAccountPrompts[run.TriggerMessageID] = true
		}
		interruptedRuns[run.ID] = true
	}
	filtered := make([]model.AgentMessage, 0, len(records))
	for index := range records {
		record := &records[index]
		if (record.Role == agentRoleUser && otherAccountPrompts[record.ID]) ||
			(record.RunID != nil && interruptedRuns[*record.RunID]) {
			continue
		}
		filtered = append(filtered, *record)
	}
	return filtered, nil
}

func trimAgentContext(records []model.AgentMessage) []model.AgentMessage {
	start := len(records)
	contextBytes := 0
	for start > 0 && len(records)-start < agentMaximumContextMessages {
		candidate := records[start-1]
		candidateBytes := len(candidate.Parts) + len(candidate.Metadata) + len(candidate.ID) + len(candidate.Role)
		if start < len(records) && contextBytes+candidateBytes > agentMaximumContextBytes {
			break
		}
		contextBytes += candidateBytes
		start--
	}
	return records[start:]
}

func findOrCreateAgentConversation(
	ctx context.Context,
	tx *gorm.DB,
	userID uint,
	identity AgentIdentity,
	conversationID string,
) (*model.AgentConversation, error) {
	var conversation model.AgentConversation
	result := tx.WithContext(ctx).Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", conversationID).Limit(1).Find(&conversation)
	if result.Error != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(result.Error, "failed to load Agent conversation")
	}
	if result.RowsAffected > 0 {
		if conversation.UserID != userID || conversation.IdentityScope != string(identity) || conversation.DeletedAt.Valid {
			return nil, agentConversationNotFound()
		}
		return &conversation, nil
	}
	conversation = model.AgentConversation{
		ID:            conversationID,
		UserID:        userID,
		IdentityScope: string(identity),
		Title:         agentDefaultConversationTitle,
	}
	result = tx.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&conversation)
	if result.Error != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(result.Error, "failed to create Agent conversation")
	}
	if result.RowsAffected == 0 {
		result = tx.WithContext(ctx).Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", conversationID).Limit(1).Find(&conversation)
		if result.Error != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(result.Error, "failed to load Agent conversation")
		}
		if result.RowsAffected == 0 || conversation.UserID != userID ||
			conversation.IdentityScope != string(identity) || conversation.DeletedAt.Valid {
			return nil, agentConversationNotFound()
		}
	}
	return &conversation, nil
}

func ensureNoRunningAgentRun(ctx context.Context, tx *gorm.DB, conversationID string) error {
	now := time.Now()
	if err := tx.WithContext(ctx).Model(&model.AgentRun{}).
		Where(
			"conversation_id = ? AND status = ? AND started_at < ?",
			conversationID, AgentRunStatusRunning, now.Add(-agentContextLifetime),
		).
		Updates(map[string]any{
			"status":        AgentRunStatusFailed,
			"finished_at":   now,
			"error_message": agentRunExpiredMessage,
		}).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to expire stale Agent runs")
	}

	var count int64
	if err := tx.WithContext(ctx).Model(&model.AgentRun{}).
		Where("conversation_id = ? AND status = ?", conversationID, AgentRunStatusRunning).
		Count(&count).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to check active Agent runs")
	}
	if count > 0 {
		return bizerr.Conflict.ResourceStatusError.New("Agent response is still being generated")
	}
	return nil
}

func (s *AgentConversationService) ensureOwnedConversation(
	ctx context.Context,
	db *gorm.DB,
	userID uint,
	identity AgentIdentity,
	conversationID string,
) error {
	var conversation model.AgentConversation
	err := db.WithContext(ctx).
		Where("id = ? AND user_id = ? AND identity_scope = ?", conversationID, userID, identity).
		First(&conversation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return agentConversationNotFound()
	}
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent conversation")
	}
	return nil
}

func (s *AgentConversationService) EnsureConversationOwned(
	ctx context.Context,
	userID uint,
	identity AgentIdentity,
	conversationID string,
) error {
	return s.ensureOwnedConversation(ctx, s.db, userID, identity, conversationID)
}

func activeAgentMessageQuery(ctx context.Context, db *gorm.DB, conversationID string) *gorm.DB {
	return db.WithContext(ctx).Model(&model.AgentMessage{}).
		Where("agent_messages.conversation_id = ? AND agent_messages.superseded_at IS NULL", conversationID).
		Order("agent_messages.sequence ASC")
}

func activeAgentMessages(ctx context.Context, db *gorm.DB, conversationID string) ([]model.AgentMessage, error) {
	var records []model.AgentMessage
	err := activeAgentMessageQuery(ctx, db, conversationID).Find(&records).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent messages")
	}
	return records, nil
}

type agentMessageWithRun struct {
	model.AgentMessage
	HistoryRunID *string
	RunStartedAt *time.Time
	RunStatus    string
	RunError     string
}

func agentMessageWithRunQuery(query *gorm.DB) *gorm.DB {
	return query.Select(`agent_messages.*, agent_runs.id AS history_run_id, agent_runs.started_at AS run_started_at,
		agent_runs.status AS run_status, agent_runs.error_message AS run_error`).
		Joins(`LEFT JOIN agent_runs ON agent_runs.conversation_id = agent_messages.conversation_id
		AND agent_runs.id = COALESCE(agent_messages.run_id, (
			SELECT initiating_run.id FROM agent_runs AS initiating_run
			WHERE agent_messages.role = 'user' AND initiating_run.conversation_id = agent_messages.conversation_id
			AND initiating_run.trigger_message_id = agent_messages.id
			ORDER BY initiating_run.created_at DESC, initiating_run.id DESC LIMIT 1
		))`)
}

func activeAgentHistory(ctx context.Context, db *gorm.DB, conversationID string) ([]AgentUIMessage, error) {
	var records []agentMessageWithRun
	err := agentMessageWithRunQuery(activeAgentMessageQuery(ctx, db, conversationID)).Find(&records).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to load Agent history")
	}
	messages := make([]AgentUIMessage, 0, len(records))
	replied := make(map[string]struct{})
	for index := range records {
		message := records[index].toDTO()
		if message.Role == agentRoleAssistant && message.Run != nil {
			replied[message.Run.ID] = struct{}{}
		}
		messages = append(messages, message)
	}
	for index := range messages {
		message := &messages[index]
		if message.Role == agentRoleUser && message.Run != nil {
			if _, hasReply := replied[message.Run.ID]; hasReply {
				message.Run = nil
			}
		}
	}
	return messages, nil
}

func resolveAgentMessagePrefix(stored []model.AgentMessage, parentMessageID *string, mode string) (int, error) {
	parentID := ""
	if parentMessageID != nil {
		parentID = strings.TrimSpace(*parentMessageID)
	}
	if mode == AgentRunModeAppend {
		if len(stored) == 0 && parentID == "" {
			return 0, nil
		}
		if len(stored) > 0 && parentID == stored[len(stored)-1].ID {
			return len(stored), nil
		}
		return 0, agentConversationChanged()
	}
	if parentID == "" {
		return 0, nil
	}
	for index := range stored {
		if stored[index].ID == parentID {
			return index + 1, nil
		}
	}
	return 0, agentConversationChanged()
}

func agentConversationChanged() error {
	return bizerr.Conflict.ResourceStatusError.New("Agent conversation changed; reload it before sending")
}

func supersedeMessages(ctx context.Context, tx *gorm.DB, messages []model.AgentMessage) error {
	if len(messages) == 0 {
		return nil
	}
	ids := make([]string, 0, len(messages))
	for index := range messages {
		ids = append(ids, messages[index].ID)
	}
	now := time.Now()
	if err := tx.WithContext(ctx).Model(&model.AgentMessage{}).
		Where("id IN ?", ids).
		Update("superseded_at", now).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to supersede Agent messages")
	}
	return nil
}

func ensureMessageIDAvailable(ctx context.Context, tx *gorm.DB, messageID string) error {
	var count int64
	if err := tx.WithContext(ctx).Model(&model.AgentMessage{}).Where("id = ?", messageID).Count(&count).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to validate Agent message id")
	}
	if count > 0 {
		return bizerr.Conflict.ResourceAlreadyExists.New("Agent message already exists")
	}
	return nil
}

func nextMessageSequence(ctx context.Context, tx *gorm.DB, conversationID string) (int64, error) {
	var result struct {
		Maximum int64
	}
	err := tx.WithContext(ctx).Model(&model.AgentMessage{}).
		Select("COALESCE(MAX(sequence), 0) AS maximum").
		Where("conversation_id = ?", conversationID).
		Scan(&result).Error
	if err != nil {
		return 0, bizerr.Internal.DatabaseError.Wrap(err, "failed to allocate Agent message sequence")
	}
	return result.Maximum + 1, nil
}

// Cancel marks the run terminal before Runtime delivers the partial reply. Save
// that reply once, while its user message is still the latest active turn.
func saveLateCanceledAssistantMessage(ctx context.Context, tx *gorm.DB, run *model.AgentRun, message *AgentUIMessage) error {
	var latest model.AgentMessage
	result := tx.WithContext(ctx).Select("id", "role").
		Where("conversation_id = ? AND superseded_at IS NULL", run.ConversationID).
		Order("sequence DESC").Limit(1).Find(&latest)
	if result.Error != nil {
		return bizerr.Internal.DatabaseError.Wrap(result.Error, "failed to load Agent message for interrupted run")
	}
	if latest.ID != run.TriggerMessageID || latest.Role != agentRoleUser {
		return nil
	}
	return saveAssistantMessage(ctx, tx, run, message, AgentRunStatusCanceled)
}

func saveAssistantMessage(
	ctx context.Context,
	tx *gorm.DB,
	run *model.AgentRun,
	message *AgentUIMessage,
	status string,
) error {
	var trigger model.AgentMessage
	result := tx.WithContext(ctx).Where(
		"id = ? AND conversation_id = ? AND role = ? AND superseded_at IS NULL",
		run.TriggerMessageID, run.ConversationID, agentRoleAssistant,
	).Limit(1).Find(&trigger)
	if result.Error != nil {
		return bizerr.Internal.DatabaseError.Wrap(result.Error, "failed to load Agent continuation message")
	}
	if result.RowsAffected > 0 {
		if status != AgentRunStatusCompleted {
			return nil
		}
		if message.ID != trigger.ID {
			return bizerr.Conflict.ResourceStatusError.New("Agent continuation message id changed")
		}
		if run.TriggerToolCallID != "" {
			return saveAgentActionProposal(ctx, tx, run, &trigger, message)
		}
		if err := tx.WithContext(ctx).Model(&trigger).Updates(map[string]any{
			"parts":    datatypes.JSON(cloneJSON(message.Parts)),
			"metadata": datatypes.JSON(cloneJSON(message.Metadata)),
		}).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "failed to save Agent continuation")
		}
		return nil
	}
	messageID := strings.TrimSpace(message.ID)
	if messageID == "" {
		messageID = uuid.NewString()
	}
	var count int64
	if err := tx.WithContext(ctx).Model(&model.AgentMessage{}).Where("id = ?", messageID).Count(&count).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to validate Agent response id")
	}
	if count > 0 {
		messageID = uuid.NewString()
	}
	sequence, err := nextMessageSequence(ctx, tx, run.ConversationID)
	if err != nil {
		return err
	}
	runID := run.ID
	parentID := run.TriggerMessageID
	record := model.AgentMessage{
		ID:              messageID,
		ConversationID:  run.ConversationID,
		RunID:           &runID,
		ParentMessageID: &parentID,
		Sequence:        sequence,
		Role:            agentRoleAssistant,
		Status:          status,
		SchemaVersion:   agentMessageSchemaVersion,
		Parts:           datatypes.JSON(cloneJSON(message.Parts)),
		Metadata:        datatypes.JSON(cloneJSON(message.Metadata)),
	}
	if err := tx.WithContext(ctx).Create(&record).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to save Agent response")
	}
	if err := tx.WithContext(ctx).Model(&model.AgentConversation{}).
		Where(
			"id = ? AND user_id = ? AND identity_scope = ?",
			run.ConversationID, run.UserID, run.IdentityScope,
		).
		Update("updated_at", time.Now()).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to update Agent conversation")
	}
	return nil
}

func validateAgentUIMessage(message *AgentUIMessage, expectedRole string) error {
	message.ID = strings.TrimSpace(message.ID)
	if (message.ID == "" && expectedRole != agentRoleAssistant) || len(message.ID) > agentMaximumMessageIDLength ||
		strings.ContainsAny(message.ID, "\x00\r\n") {
		return bizerr.BadRequest.ParameterError.New("message id is invalid")
	}
	if message.Role != expectedRole {
		return bizerr.BadRequest.ParameterError.New("message role is invalid")
	}
	if len(message.Parts) > agentMaximumMessagePartsBytes {
		return bizerr.PayloadTooLarge.PayloadTooLarge.New("message parts are too large")
	}
	var parts []agentMessagePart
	if err := json.Unmarshal(message.Parts, &parts); err != nil || len(parts) == 0 {
		return bizerr.BadRequest.ParameterError.New("message parts are invalid")
	}
	if err := validateAgentMessageParts(parts, expectedRole); err != nil {
		return err
	}
	if len(message.Metadata) > 0 && !json.Valid(message.Metadata) {
		return bizerr.BadRequest.ParameterError.New("message metadata is invalid")
	}
	return nil
}

type agentMessagePart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func validateAgentMessageParts(parts []agentMessagePart, expectedRole string) error {
	for _, part := range parts {
		if strings.TrimSpace(part.Type) == "" {
			return bizerr.BadRequest.ParameterError.New("message part type is required")
		}
		if expectedRole == agentRoleUser && part.Type != "text" {
			return bizerr.BadRequest.ParameterError.New("user messages only support text parts")
		}
		if expectedRole == agentRoleUser && strings.TrimSpace(part.Text) == "" {
			return bizerr.BadRequest.ParameterError.New("user message text is required")
		}
	}
	return nil
}

func hasAgentMessageParts(parts json.RawMessage) bool {
	var values []agentMessagePart
	return json.Unmarshal(parts, &values) == nil &&
		slices.ContainsFunc(values, func(part agentMessagePart) bool { return part.Type != "step-start" })
}

func validateConversationID(conversationID string) error {
	if _, err := uuid.Parse(conversationID); err != nil {
		return bizerr.BadRequest.ParameterError.New("conversation id is invalid")
	}
	return nil
}

func validateConversationTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", bizerr.BadRequest.MissingParameter.New("conversation title is required")
	}
	if utf8.RuneCountInString(title) > agentMaximumTitleRunes {
		return "", bizerr.BadRequest.ParameterError.New("conversation title is too long")
	}
	return title, nil
}

func conversationSummary(record *model.AgentConversation) AgentConversationSummary {
	return AgentConversationSummary{
		ID:          record.ID,
		Title:       record.Title,
		CustomTitle: record.CustomTitle,
		CreatedAt:   record.CreatedAt.UnixMilli(),
		UpdatedAt:   record.UpdatedAt.UnixMilli(),
	}
}

func messageRecordsToDTO(records []model.AgentMessage) []AgentUIMessage {
	items := make([]AgentUIMessage, 0, len(records))
	for index := range records {
		items = append(items, messageRecordToDTO(&records[index]))
	}
	return items
}

func messageRecordToDTO(record *model.AgentMessage) AgentUIMessage {
	parts := cloneJSON(record.Parts)
	if record.Role == agentRoleAssistant {
		parts = publicAgentMessageParts(parts)
	}
	return AgentUIMessage{
		ID:       record.ID,
		Role:     record.Role,
		Parts:    parts,
		Metadata: cloneJSON(record.Metadata),
	}
}

func publicAgentReply(message *AgentUIMessage) (*AgentUIMessage, error) {
	if message == nil || !hasAgentMessageParts(message.Parts) {
		return nil, nil
	}
	if err := validateAgentUIMessage(message, agentRoleAssistant); err != nil {
		return nil, err
	}
	public := *message
	public.Parts = publicAgentMessageParts(message.Parts)
	if !hasAgentMessageParts(public.Parts) {
		return nil, nil
	}
	return &public, nil
}

// Legacy SDK responses can contain unmarked provider reasoning in saved history.
// Only Runtime's display projection is allowed across the user-facing boundary.
func publicAgentMessageParts(parts json.RawMessage) json.RawMessage {
	var records []json.RawMessage
	if err := json.Unmarshal(parts, &records); err != nil {
		return json.RawMessage("[]")
	}
	public := records[:0]
	for _, raw := range records {
		var part struct {
			Type             string          `json:"type"`
			ProviderMetadata json.RawMessage `json:"providerMetadata"`
		}
		if json.Unmarshal(raw, &part) != nil || part.Type == "reasoning-file" {
			continue
		}
		if part.Type == "reasoning" {
			var metadata struct {
				Crater struct {
					ReasoningDisplay bool `json:"reasoningDisplay"`
				} `json:"crater"`
			}
			if json.Unmarshal(part.ProviderMetadata, &metadata) != nil || !metadata.Crater.ReasoningDisplay {
				continue
			}
		}
		public = append(public, raw)
	}
	if len(public) == len(records) {
		return parts
	}
	encoded, _ := json.Marshal(public)
	return encoded
}

func (record *agentMessageWithRun) toDTO() AgentUIMessage {
	message := messageRecordToDTO(&record.AgentMessage)
	if record.HistoryRunID == nil || (record.Role == agentRoleUser && record.RunStatus == AgentRunStatusCompleted) {
		return message
	}
	status, reason := record.RunStatus, record.RunError
	if status == AgentRunStatusRunning && record.RunStartedAt != nil && time.Since(*record.RunStartedAt) > agentContextLifetime {
		status, reason = AgentRunStatusFailed, agentRunExpiredMessage
	}
	message.Run = &AgentMessageRun{ID: *record.HistoryRunID, Status: status}
	if status == AgentRunStatusFailed {
		message.Run.Error = reason
	}
	return message
}

func cloneJSON(value []byte) json.RawMessage {
	if len(value) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), value...)
}

func isTerminalRunStatus(status string) bool {
	return status == AgentRunStatusCompleted || status == AgentRunStatusCanceled || status == AgentRunStatusFailed
}

func truncateString(value string, maximum int) string {
	characters := []rune(value)
	if len(characters) <= maximum {
		return value
	}
	return string(characters[:maximum])
}

func agentConversationNotFound() error {
	return bizerr.NotFound.DataBaseNotFound.New("Agent conversation not found")
}
