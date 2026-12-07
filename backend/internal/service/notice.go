package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

const (
	noticeTitleMaxRunes   = 200
	noticeContentMaxRunes = 20000
)

// NoticeService manages user-facing operations notices and their audit logs.
type NoticeService struct {
	db *gorm.DB
}

func NewNoticeService(db *gorm.DB) *NoticeService {
	return &NoticeService{db: db}
}

func (s *NoticeService) ListActive(ctx context.Context) ([]*model.Notice, error) {
	notices := make([]*model.Notice, 0)
	err := s.db.WithContext(ctx).
		Where("active = ?", true).
		Order("created_at DESC, id DESC").
		Find(&notices).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "list active notices failed")
	}
	return notices, nil
}

func (s *NoticeService) ListAll(ctx context.Context) ([]*model.Notice, error) {
	notices := make([]*model.Notice, 0)
	err := s.db.WithContext(ctx).
		Order("active DESC, created_at DESC, id DESC").
		Find(&notices).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "list notices failed")
	}
	return notices, nil
}

func (s *NoticeService) Create(
	ctx context.Context,
	operator util.JWTMessage,
	title, content string,
) (*model.Notice, error) {
	title, content, err := normalizeNoticeInput(title, content)
	if err != nil {
		return nil, err
	}

	notice := &model.Notice{Title: title, Content: content, Active: true}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(notice).Error; err != nil {
			return err
		}
		return writeNoticeLog(ctx, tx, operator, constants.OpTypePublishNotice, notice, "")
	})
	if err != nil {
		return nil, wrapNoticeError(err, "create notice failed")
	}
	return notice, nil
}

func (s *NoticeService) Update(
	ctx context.Context,
	operator util.JWTMessage,
	id uint,
	title, content string,
) (*model.Notice, error) {
	title, content, err := normalizeNoticeInput(title, content)
	if err != nil {
		return nil, err
	}

	var updated model.Notice
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		notice, err := loadChangeableNotice(tx, id)
		if err != nil {
			return err
		}
		previousTitle := notice.Title
		if err := tx.Model(notice).Updates(map[string]any{
			"title":   title,
			"content": content,
		}).Error; err != nil {
			return err
		}
		if err := tx.First(&updated, id).Error; err != nil {
			return err
		}
		return writeNoticeLog(ctx, tx, operator, constants.OpTypeUpdateNotice, &updated, previousTitle)
	})
	if err != nil {
		return nil, wrapNoticeError(err, "update notice failed")
	}
	return &updated, nil
}

func (s *NoticeService) Withdraw(
	ctx context.Context,
	operator util.JWTMessage,
	id uint,
) (*model.Notice, error) {
	var updated model.Notice
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		notice, err := loadChangeableNotice(tx, id)
		if err != nil {
			return err
		}
		if err := tx.Model(notice).Update("active", false).Error; err != nil {
			return err
		}
		if err := tx.First(&updated, id).Error; err != nil {
			return err
		}
		return writeNoticeLog(ctx, tx, operator, constants.OpTypeWithdrawNotice, &updated, "")
	})
	if err != nil {
		return nil, wrapNoticeError(err, "withdraw notice failed")
	}
	return &updated, nil
}

func normalizeNoticeInput(title, content string) (string, string, error) {
	title = strings.TrimSpace(title)
	content = strings.TrimSpace(content)
	if title == "" {
		return "", "", bizerr.BadRequest.ParameterError.New("notice title is required")
	}
	if utf8.RuneCountInString(title) > noticeTitleMaxRunes {
		return "", "", bizerr.BadRequest.ParameterError.New("notice title is too long")
	}
	if content == "" {
		return "", "", bizerr.BadRequest.ParameterError.New("notice content is required")
	}
	if utf8.RuneCountInString(content) > noticeContentMaxRunes {
		return "", "", bizerr.BadRequest.ParameterError.New("notice content is too long")
	}
	return title, content, nil
}

func loadChangeableNotice(tx *gorm.DB, id uint) (*model.Notice, error) {
	var notice model.Notice
	if err := tx.First(&notice, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, bizerr.NotFound.DataBaseNotFound.New("notice not found")
		}
		return nil, err
	}
	if !notice.Active {
		return nil, bizerr.Conflict.ResourceStatusError.New("notice has already been withdrawn")
	}
	return &notice, nil
}

func writeNoticeLog(
	ctx context.Context,
	tx *gorm.DB,
	operator util.JWTMessage,
	opType string,
	notice *model.Notice,
	previousTitle string,
) error {
	details, err := noticeAuditDetails(notice, previousTitle)
	if err != nil {
		return err
	}
	return NewOperationLogService(tx).Create(
		ctx,
		operator.Username,
		operator.RolePlatform.String(),
		opType,
		notice.Title,
		details,
		constants.OpStatusSuccess,
		"",
	)
}

func noticeAuditDetails(notice *model.Notice, previousTitle string) (datatypes.JSON, error) {
	payload := map[string]any{
		"noticeId": notice.ID,
		"title":    notice.Title,
	}
	if previousTitle != "" && previousTitle != notice.Title {
		payload["previousTitle"] = previousTitle
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(encoded), nil
}

func wrapNoticeError(err error, message string) error {
	if _, ok := bizerr.FromError(err); ok {
		return err
	}
	return bizerr.Internal.DatabaseError.Wrap(err, message)
}
