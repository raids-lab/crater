package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/constants"
)

func recordApprovalOrderOperation(c *gin.Context, operation string, order *model.ApprovalOrder, previous model.ApprovalOrderStatus) {
	details := map[string]any{
		"orderId":        order.ID,
		"orderType":      order.Type,
		"status":         order.Status,
		"previousStatus": previous,
		"requestedHours": order.Content.Data().ApprovalOrderExtensionHours,
	}
	RecordOperationLog(c, operation, order.Name, constants.OpStatusSuccess, "", details)
}

func recordApprovalOrderWithdrawal(c *gin.Context, order *model.ApprovalOrder) {
	withdrawn := *order
	withdrawn.Status = model.ApprovalOrderStatusCancelled
	recordApprovalOrderOperation(c, constants.OpTypeWithdrawApprovalOrder, &withdrawn, order.Status)
}
