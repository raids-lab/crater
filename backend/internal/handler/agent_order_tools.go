package handler

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/pagination"
	"github.com/raids-lab/crater/internal/service"
)

func (mgr *AgentMgr) registerApprovalTools(g *gin.RouterGroup) {
	g.GET("/approval-orders", agentQuery(mgr, agentListApprovalOrders))
	g.GET("/approval-orders/:id", agentQuery(mgr, mgr.agentApprovalOrder))
}

type agentOrderPage struct {
	agentCatalogPage
	Type   string `form:"type" binding:"omitempty,oneof=job dataset large-file-upload"`
	Status string `form:"status" binding:"omitempty,oneof=Pending Queued Approved Rejected Canceled"`
}

type agentOrderItem struct {
	ID             uint                      `json:"id"`
	Name           string                    `json:"name"`
	Type           model.ApprovalOrderType   `json:"type"`
	Status         model.ApprovalOrderStatus `json:"status"`
	CreatedAt      time.Time                 `json:"createdAt"`
	UpdatedAt      time.Time                 `json:"updatedAt"`
	Creator        string                    `json:"creator,omitempty"`
	Reviewed       bool                      `json:"reviewed"`
	Editable       *bool                     `json:"editable,omitempty"`
	CanCancel      bool                      `json:"canCancel"`
	Withdrawn      bool                      `json:"withdrawn,omitempty"`
	ExtensionHours uint                      `json:"requestedExtensionHours,omitempty"`
	ApprovedLock   *model.ApprovedJobLock    `json:"approvedLock,omitempty"`
}

func projectAgentOrder(order *model.ApprovalOrder, claims *service.AgentContextClaims) agentOrderItem {
	content := order.Content.Data()
	pendingOwner := claims.IdentityScope == service.AgentIdentityUser && order.CreatorID == claims.UserID &&
		!order.DeletedAt.Valid && order.Status == model.ApprovalOrderStatusPending
	editable := ptr.To(pendingOwner && order.Type != model.ApprovalOrderTypeLargeFileUpload)
	if pendingOwner && order.Type == model.ApprovalOrderTypeJob {
		// The detail endpoint checks the target job against the active account.
		editable = nil
	}
	return agentOrderItem{
		ID: order.ID, Name: order.Name, Type: order.Type, Status: approvalOrderDisplayStatus(order),
		CreatedAt: order.CreatedAt, UpdatedAt: order.UpdatedAt, Creator: order.Creator.Name, Reviewed: order.ReviewerID != nil,
		Editable: editable, CanCancel: pendingOwner,
		Withdrawn:      order.DeletedAt.Valid && order.Status == model.ApprovalOrderStatusPending,
		ExtensionHours: content.ApprovalOrderExtensionHours, ApprovedLock: content.ApprovedLock,
	}
}

func agentListApprovalOrders(c *gin.Context, claims *service.AgentContextClaims, opts agentOrderPage) (any, error) {
	var owner *uint
	if claims.IdentityScope != service.AgentIdentityAdmin {
		owner = &claims.UserID
	}
	includeWithdrawn := owner == nil || opts.Status == string(model.ApprovalOrderStatusCancelled)
	q := approvalOrderReadQuery(
		c.Request.Context(), owner, nonemptyOrderFilter(opts.Type), nonemptyOrderFilter(opts.Status), opts.Search, includeWithdrawn,
	).Order(approvalOrderOrderExpressions("status,-createdAt", !includeWithdrawn, owner == nil)...)
	rows, total, err := pagination.FindPage(q, (opts.Page-1)*opts.PageSize, opts.PageSize)
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read approval orders failed")
	}
	items := make([]agentOrderItem, 0, len(rows))
	for _, order := range rows {
		items = append(items, projectAgentOrder(order, claims))
	}
	return agentCatalogResult(opts.agentCatalogPage, "Crater approval orders", items, int64(opts.Page*opts.PageSize) < total), nil
}

func nonemptyOrderFilter(value string) []string {
	if value == "" {
		return nil
	}
	return []string{value}
}

func (mgr *AgentMgr) agentApprovalOrder(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	id, err := agentPathID(c)
	if err != nil {
		return nil, err
	}
	ctx := c.Request.Context()
	orders := query.ApprovalOrder
	scope := approvalOrderRetainedVisibility(orders.WithContext(ctx).Preload(orders.Creator).Where(orders.ID.Eq(id)), nil)
	if claims.IdentityScope != service.AgentIdentityAdmin {
		scope = scope.Where(orders.CreatorID.Eq(claims.UserID))
	}
	row, err := scope.First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.NotFound.DataBaseNotFound.New("approval order not found")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read approval order failed")
	}
	order := projectAgentOrder(row, claims)
	if order.Editable == nil {
		order.Editable = ptr.To(approvalOrderEditable(ctx, claims.UserID, claims.AccountID, row))
	}
	result := gin.H{"order": order}
	switch row.Type {
	case model.ApprovalOrderTypeJob:
		result["relatedJob"] = mgr.agentOrderJob(ctx, claims, row.Name)
	case model.ApprovalOrderTypeDataset:
		result["relatedDataset"] = gin.H{"id": row.Content.Data().ApprovalOrderTypeID, "name": row.Name}
	case model.ApprovalOrderTypeLargeFileUpload:
		if upload := row.Content.Data().LargeFileUpload; upload != nil {
			result["relatedUpload"] = gin.H{"sizeBytes": upload.SizeBytes}
		}
	}
	return result, nil
}

func (mgr *AgentMgr) agentOrderJob(ctx context.Context, claims *service.AgentContextClaims, name string) any {
	detail, err := mgr.diagnostics.GetJobDetail(ctx, claims, name)
	if err != nil {
		return gin.H{"name": name, "status": "unavailable"}
	}
	return detail
}
