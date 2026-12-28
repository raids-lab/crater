package reclaim

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/pkg/constants"
)

// Match the varchar limits on model.OperationLog.
const (
	maxOperatorRunes = 64
	maxTargetRunes   = 255
)

// Write the audit event in the same transaction as the task transition.
// Finalization also runs in storage-server, outside the request's Gin context.
func logReclaimResult(tx *gorm.DB, row *model.Dataset, before model.DataReclaimState) error {
	op := row.ReclaimInfo.Data().Operation
	if op.State == before || op.BatchID == "" {
		return nil
	}
	switch op.State {
	case model.DataReclaimDeleted, model.DataReclaimFailed, model.DataReclaimSkipped, model.DataReclaimCancelled:
	default:
		return nil
	}
	operator := fmt.Sprintf("user-%d", op.UserID)
	if op.UserID != 0 {
		var user model.User
		if err := tx.Unscoped().Select("name", "nickname").Where("id = ?", op.UserID).Limit(1).Find(&user).Error; err != nil {
			return err
		}
		if user.Nickname != "" {
			operator = user.Nickname
		} else if user.Name != "" {
			operator = user.Name
		}
	}
	status := constants.OpStatusSuccess
	message := ""
	if op.State != model.DataReclaimDeleted {
		status = constants.OpStatusFailed
		message = op.Reason
	}
	details, err := json.Marshal(map[string]any{
		"batchId": op.BatchID, "userId": op.UserID, "datasetId": row.ID,
		"path": op.Path, "state": op.State, "attempts": op.Attempts,
		"sizeBytes": op.SizeBytes, "storageKey": op.StorageKey,
	})
	if err != nil {
		return err
	}
	operatorRunes := []rune(operator)
	operator = string(operatorRunes[:min(len(operatorRunes), maxOperatorRunes)])
	target := []rune(row.Name)
	if len(target) == 0 {
		target = []rune(op.Path)
	}
	return tx.Create(&model.OperationLog{
		Operator: operator, OperatorRole: "admin", OperationType: constants.OpTypeDataReclaim,
		Target: string(target[:min(len(target), maxTargetRunes)]), Details: details, Status: status, Message: message,
	}).Error
}
