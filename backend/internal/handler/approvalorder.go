package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/pagination"
	"github.com/raids-lab/crater/internal/resputil"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/constants"
)

const autoApprovalReason = "without review, approved by system"

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	Registers = append(Registers, NewApprovalOrderMgr)
}

type ApprovalOrderMgr struct {
	name string
}

func NewApprovalOrderMgr(_ *RegisterConfig) Manager {
	return &ApprovalOrderMgr{
		name: "approvalorder",
	}
}
func (mgr *ApprovalOrderMgr) GetName() string { return mgr.name }

func (mgr *ApprovalOrderMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *ApprovalOrderMgr) RegisterProtected(g *gin.RouterGroup) {
	// RESTful 风格的路由设计
	g.GET("", mgr.GetMyApprovalOrders)  // 获取我的审批工单列表
	g.GET("/:id", mgr.GetApprovalOrder) // 通过ID获取审批工单详情
	g.GET("/uploads", mgr.ListMyFileUploadTasks)
	g.GET("/:id/upload-events", mgr.GetMyFileUploadEvents)
	g.POST("", mgr.CreateApprovalOrder)              // 创建审批工单
	g.PUT("/:id", mgr.UpdateApprovalOrder)           // 更新审批工单
	g.DELETE("/:id", mgr.DeleteApprovalOrder)        // 删除审批工单
	g.GET("/name/:name", mgr.GetApprovalOrderByName) // 通过名字获取审批工单
}

func (mgr *ApprovalOrderMgr) RegisterAdmin(g *gin.RouterGroup) {
	// 管理员接口
	g.GET("", mgr.ListAllApprovalOrders)               // 获取所有审批工单
	g.GET("/summary", mgr.GetApprovalOrderSummary)     // 获取审批工单聚合统计
	g.GET("/:id", mgr.GetApprovalOrderAdmin)           // 管理员通过ID获取审批工单详情
	g.PUT("/:id/review", mgr.ReviewApprovalOrderAdmin) // 管理员审核审批工单
	g.PUT("/:id/approve-and-lock", mgr.ApproveJobOrderAdmin)
	g.PUT("/check", mgr.UpdateApprovalOrderByJobStatus) // 管理员检查待审批的作业锁定工单有效性
}

// swagger
//
//	@Summary		检查待审批作业工单有效性
//	@Description	检查数据库中待审批且类型为job的工单，如果对应作业不在运行状态则将工单状态更新为canceled
//	@Tags			approvalorder
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200 {object} resputil.Response[string] "成功返回检查结果消息"
//	@Failure		500 {object} resputil.Response[any] "服务器错误"
//	@Router			/v1/admin/approvalorder/check [put]
func (mgr *ApprovalOrderMgr) UpdateApprovalOrderByJobStatus(c *gin.Context) {
	klog.Infof("Starting to check pending job approval orders")

	// 1. 查询所有待审批且类型为job的工单
	ao := query.ApprovalOrder
	pendingJobOrders, err := ao.WithContext(c.Request.Context()).
		Where(ao.Status.Eq(string(model.ApprovalOrderStatusPending))).
		Where(ao.Type.Eq(string(model.ApprovalOrderTypeJob))).
		Find()

	if err != nil {
		klog.Errorf("failed to query pending job approval orders, err: %v", err)
		resputil.Error(c, "failed to query pending job orders", resputil.NotSpecified)
		return
	}

	if len(pendingJobOrders) == 0 {
		klog.Infof("no pending job approval orders found")
		resputil.Success(c, "no pending job approval orders found")
		return
	}

	// 2. 检查每个工单对应的作业状态
	jobDB := query.Job
	var canceledCount int

	for _, order := range pendingJobOrders {
		// 查询同名作业
		job, err := jobDB.WithContext(c.Request.Context()).
			Where(jobDB.JobName.Eq(order.Name)).
			First()

		if err != nil {
			// 如果作业不存在，将工单状态更新为取消
			klog.Warningf("job not found for approval order, orderID: %d, jobName: %s, err: %v",
				order.ID, order.Name, err)

			if updateErr := mgr.cancelApprovalOrder(c, order.ID, "Job not found"); updateErr != nil {
				klog.Errorf("failed to cancel approval order %d: %v", order.ID, updateErr)
				continue
			}

			canceledCount++
			continue
		}

		// 检查作业是否在运行状态
		if !mgr.isJobRunning(job.Status) {
			klog.Infof("job is not running, canceling approval order, orderID: %d, jobName: %s, jobStatus: %s",
				order.ID, order.Name, job.Status)

			reason := fmt.Sprintf("Job is not running (status: %s)", job.Status)
			if updateErr := mgr.cancelApprovalOrder(c, order.ID, reason); updateErr != nil {
				klog.Errorf("failed to cancel approval order %d: %v", order.ID, updateErr)
				continue
			}

			canceledCount++
		} else {
			klog.V(2).Infof("job is running, keeping approval order active, orderID: %d, jobName: %s, jobStatus: %s",
				order.ID, order.Name, job.Status)
		}
	}

	klog.Infof("job approval order check completed, checked: %d, canceled: %d",
		len(pendingJobOrders), canceledCount)

	message := fmt.Sprintf("job approval order check completed: checked %d orders, canceled %d orders",
		len(pendingJobOrders), canceledCount)
	resputil.Success(c, message)
}

// cancelApprovalOrder 取消审批工单
func (mgr *ApprovalOrderMgr) cancelApprovalOrder(c *gin.Context, orderID uint, reason string) error {
	ao := query.ApprovalOrder

	// 更新工单状态为取消，并添加备注说明原因
	info, err := ao.WithContext(c.Request.Context()).
		Where(ao.ID.Eq(orderID), ao.Status.Eq(string(model.ApprovalOrderStatusPending))).
		Updates(map[string]any{
			"status":       string(model.ApprovalOrderStatusCancelled),
			"review_notes": reason,
		})

	if err != nil {
		return fmt.Errorf("failed to update approval order status: %w", err)
	}
	if info.RowsAffected == 0 {
		return bizerr.Conflict.ResourceStatusError.New("only pending approval orders can be canceled")
	}

	return nil
}

// isJobRunning 判断作业是否在运行状态
func (mgr *ApprovalOrderMgr) isJobRunning(jobStatus batch.JobPhase) bool {
	runningStatuses := []batch.JobPhase{
		batch.Running,
		batch.Pending,
		model.Prequeue,
	}

	for _, status := range runningStatuses {
		if jobStatus == status {
			return true
		}
	}

	return false
}

type ApprovalOrderResp struct {
	ID            uint                       `json:"id"`
	Name          string                     `json:"name"`
	Type          model.ApprovalOrderType    `json:"type"`
	Status        model.ApprovalOrderStatus  `json:"status"`
	Withdrawn     bool                       `json:"withdrawn,omitempty"`
	Editable      *bool                      `json:"editable,omitempty"`
	Content       model.ApprovalOrderContent `json:"content"`
	UploadSession *FileUploadSessionResp     `json:"uploadSession,omitempty"`
	ReviewNotes   string                     `json:"reviewNotes"`
	CreatedAt     time.Time                  `json:"createdAt"`
	ReviewedAt    *time.Time                 `json:"reviewedAt,omitempty"`

	CreatorID  uint           `json:"creatorID"`
	Creator    model.UserInfo `json:"creator"`
	ReviewerID uint           `json:"reviewerID"`
	Reviewer   model.UserInfo `json:"reviewer"`
}

// 辅助函数：将 datatypes.JSONType 转换为 ApprovalOrderContent
func unmarshalApprovalOrderContent(content datatypes.JSONType[model.ApprovalOrderContent]) model.ApprovalOrderContent {
	var result model.ApprovalOrderContent
	jsonBytes, err := content.MarshalJSON()
	if err != nil {
		klog.Warningf("failed to marshal approval order content: %v", err)
		return model.ApprovalOrderContent{}
	}
	if err := json.Unmarshal(jsonBytes, &result); err != nil {
		klog.Warningf("failed to unmarshal approval order content: %v", err)
		return model.ApprovalOrderContent{}
	}
	return result
}

// 新增辅助函数：将 ApprovalOrder 数组转换为 ApprovalOrderResp 数组
func convertToApprovalOrderResps(orders []*model.ApprovalOrder) []ApprovalOrderResp {
	var result []ApprovalOrderResp
	for _, order := range orders {
		result = append(result, convertToApprovalOrderResp(order))
	}
	return result
}

type ApprovalOrderreq struct {
	Name            string                    `json:"name" binding:"required_unless=Type large-file-upload"`
	Type            model.ApprovalOrderType   `json:"type" binding:"required"`
	Status          model.ApprovalOrderStatus `json:"status"`
	TypeID          uint                      `json:"approvalorderTypeID"`         // 关联的ID，可能是数据集或任务ID
	Reason          string                    `json:"approvalOrderReason"`         // 审批原因
	ExtensionHours  uint                      `json:"approvalOrderExtensionHours"` // 延长小时数
	LargeFileUpload *model.LargeFileUpload    `json:"largeFileUpload,omitempty"`
}

// swagger
//
//	@Summary		创建审批工单
//	@Description	创建新的审批工单，作业工单关联本人在活动账户中的作业
//	@Tags			approvalorder
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			body body ApprovalOrderreq true "审批工单信息"
//	@Success		200 {object} resputil.Response[any] "大文件上传返回包含工单 id 的对象，其他类型返回消息"
//	@Failure		400 {object} resputil.Response[any] "请求参数错误"
//	@Failure		404 {object} resputil.Response[any] "关联作业未找到"
//	@Failure		500 {object} resputil.Response[any] "服务器错误"
//	@Router			/v1/approvalorder [post]
func (mgr *ApprovalOrderMgr) CreateApprovalOrder(c *gin.Context) {
	var req ApprovalOrderreq
	if err := c.ShouldBindJSON(&req); err != nil {
		klog.Errorf("failed to bind request parameters: %v", err)
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid request parameters"))
		return
	}

	// 1. 获取当前用户信息
	token := util.GetToken(c)
	if token.UserID == 0 {
		resputil.HandleError(c, bizerr.Auth.TokenInvalid.New("cannot get user id"))
		return
	}

	if req.Type == model.ApprovalOrderTypeLargeFileUpload {
		mgr.createLargeFileUploadOrder(c, &req, token.UserID)
		return
	}

	// 2. 检查是否满足自动审批条件
	canAutoApprove, err := mgr.checkAutoApprovalEligibility(c, token.UserID, &req)
	if err != nil {
		klog.Errorf("failed to check auto approval eligibility, userID: %d, err: %v", token.UserID, err)
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to check recent orders"))
		return
	}

	// 3. 创建审批工单
	order := model.ApprovalOrder{
		Name:   req.Name,
		Type:   req.Type,
		Status: model.ApprovalOrderStatusPending,
		Content: datatypes.NewJSONType(model.ApprovalOrderContent{
			ApprovalOrderTypeID:         req.TypeID,
			ApprovalOrderExtensionHours: req.ExtensionHours,
			ApprovalOrderReason:         req.Reason,
		}),
		CreatorID: token.UserID,
	}

	if err := mgr.createApprovalOrder(c.Request.Context(), query.Q, token.AccountID, &order, canAutoApprove); err != nil {
		if errors.Is(err, bizerr.Conflict.Base) || errors.Is(err, bizerr.BadRequest.Base) || errors.Is(err, bizerr.NotFound.Base) {
			resputil.HandleError(c, err)
			return
		}
		klog.Errorf("failed to create approval order, userID: %d, err: %v", token.UserID, err)
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to create approval order"))
		return
	}
	recordApprovalOrderOperation(c, constants.OpTypeSubmitApprovalOrder, &order, "")

	message := "create approvalorder successfully"
	if order.Status == model.ApprovalOrderStatusApproved {
		message = "create approvalorder successfully and auto-approved with job locked"
	}

	resputil.Success(c, message)
}

var errApprovalOrderJobInactive = bizerr.BadRequest.ParameterError.New("cannot create approval order for an inactive job")

func (mgr *ApprovalOrderMgr) checkApprovalOrderJob(
	ctx context.Context, q *query.Query, userID, accountID uint, name string, lock bool,
) error {
	job, err := loadOwnedApprovalJob(ctx, q, userID, accountID, name, lock)
	if err != nil {
		return err
	}
	if !mgr.isJobRunning(job.Status) {
		return errApprovalOrderJobInactive
	}
	return nil
}

func loadOwnedApprovalJob(
	ctx context.Context, q *query.Query, userID, accountID uint, name string, lock bool,
) (*model.Job, error) {
	j := q.Job
	target := j.WithContext(ctx).Where(j.JobName.Eq(name), j.UserID.Eq(userID), j.AccountID.Eq(accountID))
	if lock {
		target = target.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	job, err := target.First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.NotFound.DataBaseNotFound.Wrap(err, "job not found in the active account")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "failed to load target job")
	}
	return job, nil
}

func (mgr *ApprovalOrderMgr) createApprovalOrder(
	ctx context.Context, q *query.Query, accountID uint, order *model.ApprovalOrder, canAutoApprove bool,
) error {
	if order.Type != model.ApprovalOrderTypeJob {
		return q.ApprovalOrder.WithContext(ctx).Create(order)
	}

	return q.TransactionWithContext(ctx, func(tx *query.Query) error {
		// Hold the job row lock through the status check, lock extension, and order
		// insertion so a rejected or failed request cannot leave an unrecorded extension.
		if err := mgr.checkApprovalOrderJob(ctx, tx, order.CreatorID, accountID, order.Name, true); err != nil {
			return err
		}
		if canAutoApprove {
			content := order.Content.Data()
			duration, err := requestedJobLock(content.ApprovalOrderExtensionHours)
			if err != nil {
				return err
			}
			// The status check above also allows jobs that are still queued.
			lock, err := vcjobservice.ExtendJobLock(ctx, tx, order.Name, *duration, false)
			if err != nil {
				return err
			}
			content.ApprovedLock = lock
			order.Content = datatypes.NewJSONType(content)
			order.Status = model.ApprovalOrderStatusApproved
			order.ReviewNotes = autoApprovalReason
		}
		return tx.ApprovalOrder.WithContext(ctx).Create(order)
	})
}

type UpdateApprovalOrder struct {
	Name           string                    `json:"name" binding:"required"`
	Type           model.ApprovalOrderType   `json:"type" binding:"required"`
	Status         model.ApprovalOrderStatus `json:"status"`
	TypeID         uint                      `json:"approvalorderTypeID"`         // 关联的ID，可能是数据集或任务ID
	Reason         string                    `json:"approvalOrderReason"`         // 审批原因
	ExtensionHours uint                      `json:"approvalOrderExtensionHours"` // 延长小时数
	ReviewerID     uint                      `json:"reviewerID"`                  // 审批人ID
	ReviewNotes    string                    `json:"reviewNotes"`                 // 审批备注
}

type ReviewApprovalOrderReq struct {
	Status      model.ApprovalOrderStatus `json:"status" binding:"required"`
	ReviewNotes string                    `json:"reviewNotes"`
}

func (req ReviewApprovalOrderReq) validate() error {
	switch req.Status {
	case model.ApprovalOrderStatusApproved, model.ApprovalOrderStatusCancelled:
		return nil
	case model.ApprovalOrderStatusRejected:
		if req.ReviewNotes == "" {
			return bizerr.BadRequest.MissingParameter.New("review notes are required when rejecting an order")
		}
		return nil
	default:
		return bizerr.BadRequest.ParameterError.New("invalid review status")
	}
}

type ApprovalOrderIDReq struct {
	ID uint `uri:"id" binding:"required"` // 工单ID
}

// swagger
//
//	@Summary		更新审批工单
//	@Description	创建者更新待审批工单。更换关联作业时检查本人及活动账户范围。
//	@Tags			approvalorder
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id path int true "工单ID"
//	@Param			body body UpdateApprovalOrder true "审批工单信息"
//	@Success		200 {object} resputil.Response[string] "成功返回值描述"
//	@Failure		400 {object} resputil.Response[any] "请求参数错误"
//	@Failure		403 {object} resputil.Response[any] "工单无权编辑"
//	@Failure		404 {object} resputil.Response[any] "工单或关联作业未找到"
//	@Failure		409 {object} resputil.Response[any] "工单当前状态不可编辑"
//	@Failure		500 {object} resputil.Response[any] "服务器错误"
//	@Router			/v1/approvalorder/{id} [put]
func (mgr *ApprovalOrderMgr) UpdateApprovalOrder(c *gin.Context) {
	var req UpdateApprovalOrder
	var orderID ApprovalOrderIDReq
	if err := c.ShouldBindJSON(&req); err != nil {
		klog.Errorf("failed to bind request parameters: %v", err)
		resputil.Error(c, "invalid request parameters", resputil.NotSpecified)
		return
	}
	if err := c.ShouldBindUri(&orderID); err != nil {
		klog.Errorf("failed to bind request parameters: %v", err)
		resputil.Error(c, "invalid request parameters", resputil.NotSpecified)
		return
	}
	// 1. 获取当前用户信息
	token := util.GetToken(c)
	if token.UserID == 0 {
		resputil.Error(c, "cannot get user id", resputil.NotSpecified)
		return
	}

	ao := query.ApprovalOrder
	existingOrder, err := ao.WithContext(c.Request.Context()).
		Where(ao.ID.Eq(orderID.ID)).
		First()
	if err != nil {
		klog.Errorf("approval order not found, userID: %d, orderID: %d, err: %v", token.UserID, orderID.ID, err)
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "approval order not found"))
		return
	}

	if err := mgr.checkApprovalOrderEdit(c.Request.Context(), token, existingOrder, &req); err != nil {
		resputil.HandleError(c, err)
		return
	}

	// 2. 更新审批工单
	order := model.ApprovalOrder{
		Name:   req.Name,
		Type:   req.Type,
		Status: model.ApprovalOrderStatusPending,
		Content: datatypes.NewJSONType(model.ApprovalOrderContent{
			ApprovalOrderTypeID:         req.TypeID,
			ApprovalOrderExtensionHours: req.ExtensionHours,
			ApprovalOrderReason:         req.Reason,
		}),
	}

	info, err := ao.WithContext(c.Request.Context()).
		Where(ao.ID.Eq(orderID.ID), ao.Status.Eq(string(model.ApprovalOrderStatusPending)),
			ao.Name.Eq(existingOrder.Name), ao.Type.Eq(string(existingOrder.Type))).
		Updates(&order)
	if err != nil {
		klog.Errorf("failed to update approval order, userID: %d, err: %v", token.UserID, err)
		resputil.Error(c, "failed to update approval order", resputil.NotSpecified)
		return
	}
	if info.RowsAffected == 0 {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("approval order changed while editing"))
		return
	}
	order.ID = orderID.ID
	recordApprovalOrderOperation(c, constants.OpTypeEditApprovalOrder, &order, existingOrder.Status)
	klog.Infof("updated approval order successfully, affected rows: %d", info.RowsAffected)
	resputil.Success(c, "update approvalorder successfully")
}

func (mgr *ApprovalOrderMgr) checkApprovalOrderEdit(
	ctx context.Context, token util.JWTMessage, order *model.ApprovalOrder, req *UpdateApprovalOrder,
) error {
	switch {
	case order.CreatorID != token.UserID:
		return bizerr.Forbidden.PermissionDenied.New("permission denied to update this approval order")
	case order.Status != model.ApprovalOrderStatusPending:
		return bizerr.Conflict.ResourceStatusError.New("only pending approval orders can be updated")
	case order.Type == model.ApprovalOrderTypeLargeFileUpload || req.Type == model.ApprovalOrderTypeLargeFileUpload:
		return bizerr.BadRequest.ParameterError.New("submit a new large file upload order to change its details")
	case req.Status != "" && req.Status != model.ApprovalOrderStatusPending:
		return bizerr.Forbidden.PermissionDenied.New("permission denied to review approval orders")
	}
	if order.Type == model.ApprovalOrderTypeJob {
		if _, err := loadOwnedApprovalJob(ctx, query.Q, token.UserID, token.AccountID, order.Name, false); err != nil {
			return err
		}
	}
	if req.Type == model.ApprovalOrderTypeJob && (order.Type != req.Type || order.Name != req.Name) {
		return mgr.checkApprovalOrderJob(ctx, query.Q, token.UserID, token.AccountID, req.Name, false)
	}
	return nil
}

func approvalOrderEditable(ctx context.Context, userID, accountID uint, order *model.ApprovalOrder) bool {
	if order.CreatorID != userID || approvalOrderDisplayStatus(order) != model.ApprovalOrderStatusPending ||
		order.Type == model.ApprovalOrderTypeLargeFileUpload {
		return false
	}
	if order.Type == model.ApprovalOrderTypeJob {
		_, err := loadOwnedApprovalJob(ctx, query.Q, userID, accountID, order.Name, false)
		return err == nil
	}
	return true
}

// swagger
//
//	@Summary		管理员审核审批工单
//	@Description	审批数据集工单或拒绝、取消工单。批准作业工单使用 approve-and-lock
//	@Tags			approvalorder
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id		path	int						true	"工单ID"
//	@Param			body	body	ReviewApprovalOrderReq	true	"审核信息"
//	@Success		200		{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400		{object}	resputil.Response[any]		"请求参数错误"
//	@Failure		500		{object}	resputil.Response[any]		"服务器错误"
//	@Router			/v1/admin/approvalorder/{id}/review [put]
func (mgr *ApprovalOrderMgr) ReviewApprovalOrderAdmin(c *gin.Context) {
	var req ReviewApprovalOrderReq
	var orderID ApprovalOrderIDReq
	if err := c.ShouldBindJSON(&req); err != nil {
		klog.Errorf("failed to bind review request: %v", err)
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid request parameters"))
		return
	}
	if err := c.ShouldBindUri(&orderID); err != nil {
		klog.Errorf("failed to bind request parameters: %v", err)
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid request parameters"))
		return
	}

	token := util.GetToken(c)
	if token.UserID == 0 {
		resputil.HandleError(c, bizerr.Auth.TokenInvalid.New("cannot get user id"))
		return
	}
	if token.RolePlatform != model.RoleAdmin {
		klog.Warningf("permission denied: user %d (role: %s) attempted to review order %d",
			token.UserID, token.RolePlatform, orderID.ID)
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("permission denied: only admins can review orders"))
		return
	}
	if err := req.validate(); err != nil {
		resputil.HandleError(c, err)
		return
	}

	ao := query.ApprovalOrder
	existingOrder, err := ao.WithContext(c.Request.Context()).
		Where(ao.ID.Eq(orderID.ID)).
		First()
	if err != nil {
		klog.Errorf("approval order not found, reviewerID: %d, orderID: %d, err: %v", token.UserID, orderID.ID, err)
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "approval order not found"))
		return
	}
	if existingOrder.Status != model.ApprovalOrderStatusPending {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("only pending approval orders can be reviewed"))
		return
	}

	if existingOrder.Type == model.ApprovalOrderTypeJob && req.Status == model.ApprovalOrderStatusApproved {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("job approvals require approve-and-lock"))
		return
	}

	if err := reviewPendingOrder(c.Request.Context(), existingOrder, token.UserID, req); err != nil {
		klog.Errorf("failed to review approval order, reviewerID: %d, orderID: %d, err: %v",
			token.UserID, orderID.ID, err)
		resputil.HandleError(c, err)
		return
	}
	klog.Infof("reviewed approval order successfully, reviewerID: %d, orderID: %d", token.UserID, orderID.ID)
	resputil.Success(c, "review approvalorder successfully")
}

// swagger
//
//	@Summary		撤回审批工单
//	@Description	创建者撤回待审批工单，或撤回允许取消的大文件上传申请。
//	@Tags			approvalorder
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id path int true "工单ID"
//	@Success		200 {object} resputil.Response[string] "成功返回值描述"
//	@Failure		400 {object} resputil.Response[any] "请求参数错误"
//	@Failure		403 {object} resputil.Response[any] "工单无权撤回"
//	@Failure		404 {object} resputil.Response[any] "工单未找到或已撤回"
//	@Failure		409 {object} resputil.Response[any] "工单当前状态不可撤回"
//	@Failure		500 {object} resputil.Response[any] "服务器错误"
//	@Router			/v1/approvalorder/{id} [delete]
//
// DeleteApprovalOrder 撤回当前用户的指定审批工单。
func (mgr *ApprovalOrderMgr) DeleteApprovalOrder(c *gin.Context) {
	// 1. 获取当前用户信息
	token := util.GetToken(c)

	if token.UserID == 0 {
		resputil.Error(c, "cannot get user id", resputil.NotSpecified)
		return
	}

	// 2. 获取工单ID
	var orderID ApprovalOrderIDReq
	if err := c.ShouldBindUri(&orderID); err != nil {
		klog.Errorf("failed to bind request parameters: %v", err)
		resputil.Error(c, "failed to bind request parameters", resputil.NotSpecified)
		return
	}

	// 3. 首先检查工单是否存在且属于当前用户
	ao := query.ApprovalOrder
	existingOrder, err := ao.WithContext(c.Request.Context()).
		Where(ao.ID.Eq(orderID.ID)).
		First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "approval order not found"))
		return
	}
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to load approval order"))
		return
	}

	// 4. 权限检查：只有创建者才能删除自己的工单
	if existingOrder.CreatorID != token.UserID {
		klog.Warningf("user attempted to delete an order not created by themselves, userID: %d, orderID: %d, creatorID: %d",
			token.UserID, orderID, existingOrder.CreatorID)
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("permission denied to withdraw this approval order"))
		return
	}
	if existingOrder.Type == model.ApprovalOrderTypeLargeFileUpload {
		if err := withdrawLargeFileUploadOrder(c.Request.Context(), existingOrder); err != nil {
			resputil.HandleError(c, err)
			return
		}
		recordApprovalOrderWithdrawal(c, existingOrder)
		resputil.Success(c, "upload request withdrawn")
		return
	}
	if existingOrder.Status != model.ApprovalOrderStatusPending {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("only pending approval orders can be deleted"))
		return
	}

	// 6. 执行删除操作
	result, err := ao.WithContext(c.Request.Context()).
		Where(ao.ID.Eq(orderID.ID), ao.Status.Eq(string(model.ApprovalOrderStatusPending))).
		Delete()
	if err != nil {
		klog.Errorf("failed to delete approval order, userID: %d, orderID: %d, err: %v", token.UserID, orderID, err)
		resputil.Error(c, "failed to delete approval order", resputil.NotSpecified)
		return
	}

	// 7. 检查是否真的删除了记录
	if result.RowsAffected == 0 {
		klog.Warningf("delete operation affected no records, userID: %d, orderID: %d", token.UserID, orderID)
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("only pending approval orders can be deleted"))
		return
	}

	recordApprovalOrderWithdrawal(c, existingOrder)
	klog.Infof("deleted approval order successfully, userID: %d, orderID: %d", token.UserID, orderID)
	resputil.Success(c, "delete approvalorder successfully")
}

// swagger
//
//	@Summary		获取审批工单详情
//	@Description	通过ID获取审批工单详情（仅限创建者）
//	@Tags			approvalorder
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id path int true "工单ID"
//	@Success		200 {object} resputil.Response[ApprovalOrderResp] "成功返回工单详情"
//	@Failure		400 {object} resputil.Response[any] "请求参数错误"
//	@Failure		403 {object} resputil.Response[any] "权限不足"
//	@Failure		404 {object} resputil.Response[any] "工单不存在"
//	@Failure		500 {object} resputil.Response[any] "服务器错误"
//	@Router			/v1/approvalorder/{id} [get]
func (mgr *ApprovalOrderMgr) GetApprovalOrder(c *gin.Context) {
	// 1. 获取当前用户信息
	token := util.GetToken(c)
	if token.UserID == 0 {
		resputil.Error(c, "can not get user ID", resputil.NotSpecified)
		return
	}

	// 2. 获取工单ID
	var orderID ApprovalOrderIDReq
	if err := c.ShouldBindUri(&orderID); err != nil {
		klog.Errorf("failed to bind request parameters: %v", err)
		resputil.Error(c, "invalid request parameters", resputil.NotSpecified)
		return
	}

	// 3. 查询工单详情
	ao := query.ApprovalOrder
	ctx := c.Request.Context()
	order, err := approvalOrderRetainedVisibility(ao.WithContext(ctx).
		Preload(ao.Creator).
		Preload(ao.Reviewer).
		Where(ao.ID.Eq(orderID.ID)), nil).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.New("approval order not found"))
		return
	}
	if err != nil {
		klog.Errorf("failed to query approval order, userID: %d, orderID: %d, err: %v", token.UserID, orderID, err)
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to load approval order"))
		return
	}

	// 4. 权限检查：只有创建者才能查看自己的工单
	if order.CreatorID != token.UserID {
		klog.Warningf("user attempted to view an order not created by themselves, userID: %d, orderID: %d, creatorID: %d",
			token.UserID, orderID.ID, order.CreatorID)
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("permission denied to view this approval order"))
		return
	}

	// 5. 转换为响应格式
	edit := approvalOrderEditable(ctx, token.UserID, token.AccountID, order)
	respondApprovalOrderDetail(c, order, &edit)
}

// swagger
//
//	@Summary		管理员获取审批工单详情
//	@Description	管理员通过ID获取任意审批工单详情
//	@Tags			approvalorder
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id path int true "工单ID"
//	@Success		200 {object} resputil.Response[ApprovalOrderResp] "成功返回工单详情"
//	@Failure		400 {object} resputil.Response[any] "请求参数错误"
//	@Failure		404 {object} resputil.Response[any] "工单不存在"
//	@Failure		500 {object} resputil.Response[any] "服务器错误"
//	@Router			/v1/admin/approvalorder/{id} [get]
func (mgr *ApprovalOrderMgr) GetApprovalOrderAdmin(c *gin.Context) {
	// 1. 获取当前用户信息
	token := util.GetToken(c)
	if token.UserID == 0 {
		resputil.Error(c, "can not get user ID", resputil.NotSpecified)
		return
	}

	// 2. 权限检查：只有管理员才能查看
	if token.RolePlatform != model.RoleAdmin {
		klog.Warningf("permission denied: user %d (role: %s) attempted to access admin route",
			token.UserID, token.RolePlatform)
		resputil.Error(c, "permission denied", resputil.NotSpecified)
		return
	}

	// 3. 获取工单ID
	var orderID ApprovalOrderIDReq
	if err := c.ShouldBindUri(&orderID); err != nil {
		klog.Errorf("bind uri error: %v", err)
		resputil.Error(c, "uri error", resputil.NotSpecified)
		return
	}

	// 4. 查询工单详情
	ao := query.ApprovalOrder
	order, err := approvalOrderRetainedVisibility(ao.WithContext(c.Request.Context()).
		Preload(ao.Creator).
		Preload(ao.Reviewer).
		Where(ao.ID.Eq(orderID.ID)), nil).First()
	if err != nil {
		klog.Errorf("admin failed to query approval order, orderID: %d, err: %v", orderID.ID, err)
		resputil.Error(c, "approval order not found", resputil.NotSpecified)
		return
	}

	// 5. 转换为响应格式
	respondApprovalOrderDetail(c, order, nil)
}

// 新增辅助函数：将单个 ApprovalOrder 转换为 ApprovalOrderResp
func convertToApprovalOrderResp(order *model.ApprovalOrder) ApprovalOrderResp {
	resp := ApprovalOrderResp{
		ID:          order.ID,
		Name:        order.Name,
		Type:        order.Type,
		Status:      approvalOrderDisplayStatus(order),
		Content:     unmarshalApprovalOrderContent(order.Content),
		ReviewNotes: order.ReviewNotes,
		CreatedAt:   order.CreatedAt,
		CreatorID:   order.CreatorID,
		Creator: model.UserInfo{
			Username: order.Creator.Name,
			Nickname: order.Creator.Nickname,
		},
		ReviewerID: ptr.Deref(order.ReviewerID, 0),
	}

	if order.DeletedAt.Valid && order.Status == model.ApprovalOrderStatusPending {
		resp.Withdrawn = true
	}

	if (order.Status == model.ApprovalOrderStatusApproved || order.Status == model.ApprovalOrderStatusRejected) &&
		!order.UpdatedAt.IsZero() && !order.UpdatedAt.Before(order.CreatedAt) {
		resp.ReviewedAt = &order.UpdatedAt
	}

	// 处理审批人信息
	if order.ReviewerID != nil {
		resp.Reviewer = model.UserInfo{
			Username: order.Reviewer.Name,
			Nickname: order.Reviewer.Nickname,
		}
	}

	return resp
}

func approvalOrderDisplayStatus(order *model.ApprovalOrder) model.ApprovalOrderStatus {
	if order.DeletedAt.Valid && order.Status == model.ApprovalOrderStatusPending {
		return model.ApprovalOrderStatusCancelled
	}
	return order.Status
}

// checkAutoApprovalEligibility 检查是否满足自动审批条件
func (mgr *ApprovalOrderMgr) checkAutoApprovalEligibility(c *gin.Context, userID uint, req *ApprovalOrderreq) (bool, error) {
	// 只有申请延长 1 到 12 小时的作业工单才可能自动审批。
	if req.Type != model.ApprovalOrderTypeJob || req.ExtensionHours == 0 || req.ExtensionHours > 12 {
		return false, nil
	}

	// 查询该用户48小时内的所有工单
	ao := query.ApprovalOrder
	fortyEightHoursAgo := time.Now().Add(-48 * time.Hour)

	recentOrders, err := ao.WithContext(c.Request.Context()).
		Where(ao.CreatorID.Eq(userID)).
		Where(ao.CreatedAt.Gt(fortyEightHoursAgo)).
		Find()

	if err != nil {
		return false, err
	}

	for _, order := range recentOrders {
		if order.Type == model.ApprovalOrderTypeJob &&
			order.Status == model.ApprovalOrderStatusApproved &&
			ptr.Deref(order.ReviewerID, 0) == 0 {
			return false, nil
		}
	}

	return true, nil
}

const approvalOrderMaxSearchRunes = pagination.MaxSearchRunes

const approvalOrderDefaultSort = "-createdAt"

type approvalOrderListQuery struct {
	Page     int    `form:"page,default=1" binding:"min=1"`
	PageSize int    `form:"page_size,default=10" binding:"min=1,max=200"`
	Search   string `form:"search"`
	Sort     string `form:"sort"`
}

func bindApprovalOrderListQuery(
	c *gin.Context,
) (request approvalOrderListQuery, types, statuses []string, err error) {
	if err := c.ShouldBindQuery(&request); err != nil {
		return approvalOrderListQuery{}, nil, nil, bizerr.BadRequest.ParameterError.Wrap(
			err,
			"invalid approval order list query",
		)
	}
	request.Search, err = pagination.NormalizePageQuery(request.Search, request.Page, request.PageSize)
	if err != nil {
		return approvalOrderListQuery{}, nil, nil, err
	}

	types, statuses = c.QueryArray("type"), c.QueryArray("status")
	const filterLabel = "approval order filter"
	if err := pagination.ValidateAllowedValues(types, approvalOrderTypes, filterLabel); err != nil {
		return approvalOrderListQuery{}, nil, nil, err
	}
	if err := pagination.ValidateAllowedValues(statuses, approvalOrderStatuses, filterLabel); err != nil {
		return approvalOrderListQuery{}, nil, nil, err
	}
	request.Sort, err = pagination.DefaultAndValidateSort(request.Sort, approvalOrderDefaultSort, approvalOrderSortFields)
	if err != nil {
		return approvalOrderListQuery{}, nil, nil, err
	}
	return request, types, statuses, nil
}

var approvalOrderTypes = map[string]struct{}{
	string(model.ApprovalOrderTypeLargeFileUpload): {},
	string(model.ApprovalOrderTypeJob):             {},
	string(model.ApprovalOrderTypeDataset):         {},
}

var approvalOrderStatuses = map[string]struct{}{
	string(model.ApprovalOrderStatusQueued):    {},
	string(model.ApprovalOrderStatusPending):   {},
	string(model.ApprovalOrderStatusApproved):  {},
	string(model.ApprovalOrderStatusRejected):  {},
	string(model.ApprovalOrderStatusCancelled): {},
}

var approvalOrderSortFields = map[string]string{
	"name":      "name",
	"type":      "type",
	"status":    "status",
	"createdAt": "created_at",
}

// Preserve the portal's pending-first lifecycle order before taking a page.
// The expression is static; request values only select a validated direction.
const (
	approvalOrderAdminStatus = "CASE WHEN deleted_at IS NOT NULL AND status = 'Pending' THEN 'Canceled' ELSE status END"
	approvalOrderPriority    = " WHEN 'Pending' THEN 0 WHEN 'Queued' THEN 1 WHEN 'Approved' THEN 2 WHEN 'Rejected' THEN 3 "
)

func approvalOrderOrderExpressions(sortValue string, userList, adminDefault bool) []field.Expr {
	orders := pagination.SortFields(sortValue, approvalOrderSortFields, "id DESC")
	if adminDefault {
		priority := field.NewUnsafeFieldRaw("CASE (" + approvalOrderAdminStatus + ")" + approvalOrderPriority + "ELSE 4 END")
		return append([]field.Expr{priority.Asc()}, orders...)
	}
	status := approvalOrderAdminStatus
	if userList {
		status = "CASE status" + approvalOrderPriority + "WHEN 'Canceled' THEN 4 ELSE 5 END"
	}
	for index, part := range strings.Split(sortValue, ",") {
		if strings.TrimPrefix(part, "-") != "status" {
			continue
		}
		priority := field.NewUnsafeFieldRaw(status)
		if strings.HasPrefix(part, "-") {
			orders[index] = priority.Desc()
		} else {
			orders[index] = priority.Asc()
		}
	}
	return orders
}

func approvalOrderReadQuery(
	ctx context.Context, creatorID *uint, types, statuses []string, search string, includeWithdrawn bool,
) query.IApprovalOrderDo {
	q := query.ApprovalOrder
	db := q.WithContext(ctx).Preload(q.Creator, q.Reviewer)
	if creatorID != nil {
		db = db.Where(q.CreatorID.Eq(*creatorID))
	}
	if includeWithdrawn {
		db = approvalOrderRetainedVisibility(db, statuses)
	} else if len(statuses) > 0 {
		db = db.Where(q.Status.In(statuses...))
	}
	if len(types) > 0 {
		db = db.Where(q.Type.In(types...))
	}
	if search != "" {
		db = db.Where(q.Name.Lower().Like(util.ContainsPattern(search)))
	}
	return db
}

func approvalOrderRetainedVisibility(db query.IApprovalOrderDo, statuses []string) query.IApprovalOrderDo {
	if len(statuses) > 0 && !slices.Contains(statuses, string(model.ApprovalOrderStatusCancelled)) {
		return db.Where(query.ApprovalOrder.Status.In(statuses...))
	}
	q := query.ApprovalOrder
	active := q.DeletedAt.IsNull()
	if len(statuses) > 0 {
		active = field.And(active, q.Status.In(statuses...))
	}
	withdrawn := field.And(q.DeletedAt.IsNotNull(),
		q.Type.Eq(string(model.ApprovalOrderTypeJob)), q.Status.Eq(string(model.ApprovalOrderStatusPending)))
	return db.Unscoped().Where(field.Or(active, withdrawn))
}

func (mgr *ApprovalOrderMgr) listApprovalOrdersPage(c *gin.Context, creatorID *uint) {
	request, types, statuses, err := bindApprovalOrderListQuery(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	// Keep the admin's historical UI priority for default paginated reads.
	defaultSort := c.Query("sort") == ""
	adminDefault := creatorID == nil && defaultSort && pagination.Requested(c.Request.URL.Query())
	if creatorID != nil && defaultSort {
		request.Sort = "status,-createdAt"
	}
	db := approvalOrderReadQuery(c.Request.Context(), creatorID, types, statuses, request.Search, creatorID == nil)
	db = db.Order(approvalOrderOrderExpressions(request.Sort, creatorID != nil, adminDefault)...)
	offset, limit := pagination.Bounds(c.Request.URL.Query(), request.Page, request.PageSize)
	orders, total, err := pagination.FindPage(db, offset, limit)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list approval orders failed"))
		return
	}
	items := convertToApprovalOrderResps(orders)
	if !pagination.Requested(c.Request.URL.Query()) {
		resputil.Success(c, items)
		return
	}
	resputil.Success(c, resputil.NewPage(items, total, request.Page, request.PageSize))
}

// GetMyApprovalOrders returns the current user's approval orders in a page.
//
//	@Summary	获取我的审批工单分页
//	@Description	按统一分页协议获取当前用户创建的审批工单
//	@Description	Supplying page or page_size returns a page; omitting both preserves the complete legacy array on the same route.
//	@Tags		approvalorder
//	@Produce	json
//	@Security	Bearer
//	@Param		page		query	int	false	"Page number"
//	@Param		page_size	query	int	false	"Page size, 1-200"
//	@Param		search		query	string	false	"Search order names"
//	@Param		type		query	string	false	"Filter by order type; repeatable"
//	@Param		status		query	string	false	"Filter by order status; repeatable"
//	@Param		sort		query	string	false	"Sort fields"
//	@Success	200	{object}	resputil.Response[resputil.Page[ApprovalOrderResp]]
//	@Router		/v1/approvalorder [get]
func (mgr *ApprovalOrderMgr) GetMyApprovalOrders(c *gin.Context) {
	token := util.GetToken(c)
	if token.UserID == 0 {
		resputil.HandleError(c, bizerr.Auth.TokenInvalid.New("cannot get user id"))
		return
	}
	mgr.listApprovalOrdersPage(c, &token.UserID)
}

// ListAllApprovalOrders returns all approval orders in a page for administrators.
//
//	@Summary	管理员获取审批工单分页
//	@Description	按统一分页协议获取审批工单，包含申请人撤回的作业工单
//	@Description	Supplying page or page_size returns a page; omitting both preserves the complete legacy array on the same route.
//	@Tags		approvalorder
//	@Produce	json
//	@Security	Bearer
//	@Param		page		query	int	false	"Page number"
//	@Param		page_size	query	int	false	"Page size, 1-200"
//	@Param		search		query	string	false	"Search order names"
//	@Param		type		query	string	false	"Filter by order type; repeatable"
//	@Param		status		query	string	false	"Filter by order status; repeatable"
//	@Param		sort		query	string	false	"Sort fields"
//	@Success	200	{object}	resputil.Response[resputil.Page[ApprovalOrderResp]]
//	@Router		/v1/admin/approvalorder [get]
func (mgr *ApprovalOrderMgr) ListAllApprovalOrders(c *gin.Context) {
	mgr.listApprovalOrdersPage(c, nil)
}

type ApprovalOrderSummaryResp struct {
	TotalPending    int64  `json:"totalPending"`
	PendingJobDelay int64  `json:"pendingJobDelay"`
	PendingDataset  int64  `json:"pendingDataset"`
	UpdatedAt       string `json:"updatedAt"`
}

// GetApprovalOrderSummary returns aggregate counts independent of the current page.
//
//	@Summary	获取审批工单聚合统计
//	@Description	返回与列表分页无关的审批工单统计数据
//	@Tags		approvalorder
//	@Produce	json
//	@Security	Bearer
//	@Success	200	{object}	resputil.Response[ApprovalOrderSummaryResp]
//	@Router		/v1/admin/approvalorder/summary [get]
func (mgr *ApprovalOrderMgr) GetApprovalOrderSummary(c *gin.Context) {
	ao := query.ApprovalOrder

	// One SELECT gives all three counts the same statement snapshot.
	// Only job orders need their stored content decoded.
	var pending []*model.ApprovalOrder
	err := ao.WithContext(c.Request.Context()).
		Where(ao.Status.Eq(string(model.ApprovalOrderStatusPending))).
		UnderlyingDB().
		Select("type, CASE WHEN type = ? THEN content END AS content", string(model.ApprovalOrderTypeJob)).
		Find(&pending).Error
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list pending approval orders failed"))
		return
	}

	result := ApprovalOrderSummaryResp{
		TotalPending: int64(len(pending)),
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	for _, order := range pending {
		switch order.Type {
		case model.ApprovalOrderTypeDataset:
			result.PendingDataset++
		case model.ApprovalOrderTypeJob:
			if order.Content.Data().ApprovalOrderExtensionHours > 0 {
				result.PendingJobDelay++
			}
		}
	}
	resputil.Success(c, result)
}
