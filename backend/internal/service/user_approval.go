package service

import (
	"context"
	"fmt"
	"strconv"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

// ReadUserApprovalRequired 使用传入的查询读取开关，供建号事务复用。
// 已读取配置的注册或自动激活请求按该值完成；后续配置切换影响下一次读取。
func ReadUserApprovalRequired(ctx context.Context, q *query.Query) (bool, error) {
	sc := q.SystemConfig
	cfg, err := sc.WithContext(ctx).Where(sc.Key.Eq(model.ConfigKeyUserApprovalRequired)).First()
	if err != nil {
		return false, bizerr.Internal.DatabaseError.Wrap(err, "User approval configuration could not be loaded.")
	}
	required, err := strconv.ParseBool(cfg.Value)
	if err != nil {
		return false, bizerr.Internal.DatabaseError.Wrap(err, "User approval configuration is invalid.")
	}
	return required, nil
}

func (s *ConfigService) GetUserApprovalRequired(ctx context.Context) (bool, error) {
	return ReadUserApprovalRequired(ctx, s.q)
}

func (s *ConfigService) SetUserApprovalRequired(ctx context.Context, enabled bool, operator util.JWTMessage) error {
	return s.q.TransactionWithContext(ctx, func(tx *query.Query) error {
		sc := tx.SystemConfig
		cfg, err := sc.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(sc.Key.Eq(model.ConfigKeyUserApprovalRequired)).First()
		if err != nil {
			return err
		}
		previous, err := strconv.ParseBool(cfg.Value)
		if err != nil || previous == enabled {
			return err
		}
		if _, err := sc.WithContext(ctx).Where(sc.Key.Eq(cfg.Key)).Update(sc.Value, strconv.FormatBool(enabled)); err != nil {
			return err
		}
		auditDB := sc.WithContext(ctx).UnderlyingDB().Session(&gorm.Session{NewDB: true, Initialized: true})
		details := datatypes.JSON(fmt.Sprintf(`{"oldValue":%t,"newValue":%t}`, previous, enabled))
		return NewOperationLogService(auditDB).Create(ctx, operator.Username, operator.RolePlatform.String(),
			constants.OpTypeUpdateUserApprovalConfig, model.ConfigKeyUserApprovalRequired, details, constants.OpStatusSuccess, "")
	})
}

// RequireUserApproval 按数据库中的当前用户状态和平台角色判断是否需要审核。
func (s *ConfigService) RequireUserApproval(ctx context.Context, user *model.User) error {
	if user.Status != model.StatusPending || user.Role == model.RoleAdmin {
		return nil
	}
	required, err := s.GetUserApprovalRequired(ctx)
	if err != nil {
		return err
	}
	if required {
		return bizerr.Forbidden.UserPendingApproval.New("Account created. Awaiting administrator approval.")
	}
	current := *user
	err = s.q.TransactionWithContext(ctx, func(tx *query.Query) error {
		u := tx.User
		result, err := u.WithContext(ctx).
			Where(u.ID.Eq(user.ID), u.Status.Eq(uint8(model.StatusPending))).Update(u.Status, model.StatusActive)
		if err != nil {
			return err
		}
		if result.RowsAffected == 0 {
			stored, err := util.LoadPlatformUser(ctx, tx, user.ID)
			if err != nil {
				return err
			}
			current = *stored
			return nil
		}
		current.Status = model.StatusActive
		auditDB := u.WithContext(ctx).UnderlyingDB().Session(&gorm.Session{NewDB: true, Initialized: true})
		details := datatypes.JSON(fmt.Sprintf(`{"userId":%d,"source":"approval_disabled","approvalRequired":false,"status":2}`, user.ID))
		return NewOperationLogService(auditDB).Create(ctx, "system", "system", constants.OpTypeAutoActivateUser,
			user.Name, details, constants.OpStatusSuccess, "")
	})
	if err != nil {
		if _, ok := bizerr.FromError(err); ok {
			return err
		}
		return bizerr.Internal.DatabaseError.Wrap(err, "User approval status could not be updated.")
	}
	*user = current
	return nil
}
