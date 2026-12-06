package handler

import (
	"errors"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

type UserApprovalConfigResp struct {
	Enabled bool `json:"enabled"`
}

type UpdateUserApprovalConfigReq struct {
	Enabled *bool `json:"enabled" binding:"required"`
}

type ApproveUserReq struct {
	ID uint `uri:"id" binding:"required,min=1"`
}

// GetUserApprovalConfig godoc
//
//	@Summary	管理员获取新用户审核开关
//	@Tags		SystemConfig
//	@Produce	json
//	@Security	Bearer
//	@Success	200	{object}	resputil.Response[UserApprovalConfigResp]
//	@Router		/v1/admin/system-config/user-approval [get]
func (mgr *SystemConfigMgr) GetUserApprovalConfig(c *gin.Context) {
	enabled, err := mgr.service.GetUserApprovalRequired(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, UserApprovalConfigResp{Enabled: enabled})
}

// UpdateUserApprovalConfig godoc
//
//	@Summary	管理员更新新用户审核开关
//	@Tags		SystemConfig
//	@Accept		json
//	@Produce	json
//	@Security	Bearer
//	@Param		data	body		UpdateUserApprovalConfigReq	true	"审核开关"
//	@Success	200		{object}	resputil.Response[string]
//	@Router		/v1/admin/system-config/user-approval [put]
func (mgr *SystemConfigMgr) UpdateUserApprovalConfig(c *gin.Context) {
	var request UpdateUserApprovalConfigReq
	if err := c.ShouldBindJSON(&request); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "Provide the user approval setting."))
		return
	}
	if err := mgr.service.SetUserApprovalRequired(c.Request.Context(), *request.Enabled, util.GetToken(c)); err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "User approval configuration could not be updated."))
		return
	}
	resputil.Success(c, "User approval configuration updated.")
}

// ApproveUser godoc
//
//	@Summary	管理员通过用户审核
//	@Tags		User
//	@Produce	json
//	@Security	Bearer
//	@Param		id		path		int		true	"User ID"
//	@Success	200		{object}	resputil.Response[string]
//	@Router		/v1/admin/users/approval/{id} [put]
func (mgr *UserMgr) ApproveUser(c *gin.Context) {
	var request ApproveUserReq
	if err := c.ShouldBindUri(&request); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "Provide a valid user ID."))
		return
	}
	ctx := c.Request.Context()
	claims := util.GetToken(c)
	err := query.Q.TransactionWithContext(ctx, func(tx *query.Query) error {
		u := tx.User
		user, err := u.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where(u.ID.Eq(request.ID)).First()
		if err != nil {
			return err
		}
		if user.Status == model.StatusActive {
			return nil
		}
		if user.Status != model.StatusPending {
			return bizerr.BadRequest.ParameterError.New("Only pending users can be approved.")
		}
		if _, err := u.WithContext(ctx).Where(u.ID.Eq(user.ID)).Update(u.Status, model.StatusActive); err != nil {
			return err
		}
		// 清除 User 查询模型，保留当前事务供操作日志写入。
		auditDB := u.WithContext(ctx).UnderlyingDB().Session(&gorm.Session{NewDB: true, Initialized: true})
		return service.NewOperationLogService(auditDB).Create(ctx,
			claims.Username, claims.RolePlatform.String(), constants.OpTypeApproveUser,
			user.Name, datatypes.JSON(`{"status":2}`), constants.OpStatusSuccess, "",
		)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "User not found."))
		return
	}
	if err != nil {
		if _, ok := bizerr.FromError(err); ok {
			resputil.HandleError(c, err)
			return
		}
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "User approval could not be saved."))
		return
	}
	resputil.Success(c, "User approved.")
}
