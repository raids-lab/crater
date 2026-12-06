package handler

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

const (
	unknownOperatorValue = "unknown"
	operationLogTimeout  = 5 * time.Second
)

func recordLLMConfigOperation(c *gin.Context, opType, scope string, keySubmitted, success bool) {
	event := newLLMConfigAuditEvent(opType, scope, util.GetToken(c).UserID, keySubmitted, success)
	RecordOperationLog(c, opType, event.Target, event.Status, event.Message, event.Details)
}

// RecordOperationLog 记录操作日志的辅助函数
func RecordOperationLog(c *gin.Context, opType, target, status, message string, details map[string]any) {
	// The action has already occurred. Bound the operator lookup and insert
	// independently of the client connection.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), operationLogTimeout)
	defer cancel()
	operator, role := auditOperator(ctx, util.GetToken(c))

	// Convert map to datatypes.JSON
	jsonDetails := datatypes.JSON("{}")
	if len(details) > 0 {
		importJson, err := json.Marshal(details)
		if err == nil {
			jsonDetails = datatypes.JSON(importJson)
		} else {
			klog.Errorf("Failed to marshal details for operation log: %v", err)
		}
	}

	err := service.OpLog.Create(ctx, operator, role, opType, target, jsonDetails, status, message)
	if err != nil {
		klog.Errorf("Failed to create operation log: %v", err)
	}
}

func auditOperator(ctx context.Context, claims util.JWTMessage) (operator, role string) {
	role = unknownOperatorValue
	if claims.RolePlatform != 0 {
		role = claims.RolePlatform.String()
	}

	operator = unknownOperatorValue

	if claims.UserID != 0 {
		u := query.User
		user, err := u.WithContext(ctx).
			Select(u.Nickname, u.Name).
			Where(u.ID.Eq(claims.UserID)).
			First()
		if err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				klog.Errorf("failed to fetch operator profile: %v", err)
			}
		} else {
			if user.Nickname != "" {
				operator = user.Nickname
			} else if user.Name != "" {
				operator = user.Name
			}
		}
	}

	if operator == unknownOperatorValue && claims.Username != "" {
		operator = claims.Username
	}

	return operator, role
}
