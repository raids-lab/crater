package service

import (
	"context"
	"strconv"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
)

// ReadUserApprovalRequired 使用传入的查询读取开关，供建号事务复用。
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

func (s *ConfigService) SetUserApprovalRequired(ctx context.Context, enabled bool) error {
	return s.updateConfigs(ctx, map[string]string{model.ConfigKeyUserApprovalRequired: strconv.FormatBool(enabled)})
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
	u := s.q.User
	result, err := u.WithContext(ctx).
		Where(u.ID.Eq(user.ID), u.Status.Eq(uint8(model.StatusPending))).Update(u.Status, model.StatusActive)
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "User approval status could not be updated.")
	}
	if result.RowsAffected == 0 {
		current, err := util.LoadPlatformUser(ctx, s.q, user.ID)
		if err != nil {
			return err
		}
		*user = *current
		return nil
	}
	user.Status = model.StatusActive
	return nil
}
