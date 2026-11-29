package handler

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/storage"
)

// CreateFileUploadOrderResp identifies the newly submitted order.
type CreateFileUploadOrderResp struct {
	ID uint `json:"id"`
}

// FileUploadSessionResp contains the transfer state displayed in order details.
type FileUploadSessionResp struct {
	ID             uint                          `json:"id"`
	Status         model.FileUploadSessionStatus `json:"status"`
	ConfirmedBytes int64                         `json:"confirmedBytes"`
}

func (mgr *ApprovalOrderMgr) createLargeFileUploadOrder(c *gin.Context, req *ApprovalOrderreq, userID uint) {
	reason := strings.TrimSpace(req.Reason)
	targetPath, err := largeFileUploadTarget(req.LargeFileUpload, reason)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	if !model.ValidUploadSHA256(req.LargeFileUpload.SHA256) {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("provide the SHA-256 of the selected file"))
		return
	}

	user := query.User
	owner, err := user.WithContext(c).Where(user.ID.Eq(userID)).Select(user.Space).Take()
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && owner.Space == "") {
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("a personal space is required to request a file upload"))
		return
	}
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to load the user's personal space"))
		return
	}

	upload := *req.LargeFileUpload
	upload.TargetDir = path.Dir(targetPath)
	order := model.ApprovalOrder{
		Name:      upload.FileName,
		Type:      model.ApprovalOrderTypeLargeFileUpload,
		Status:    model.ApprovalOrderStatusPending,
		CreatorID: userID,
		Content: datatypes.NewJSONType(model.ApprovalOrderContent{
			ApprovalOrderReason: reason,
			LargeFileUpload:     &upload,
		}),
	}
	if err := mgr.createLimitedUploadOrder(c.Request.Context(), &order); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, CreateFileUploadOrderResp{ID: order.ID})
}

func (mgr *ApprovalOrderMgr) createLimitedUploadOrder(ctx context.Context, order *model.ApprovalOrder) error {
	return query.Q.Transaction(func(tx *query.Query) error {
		orders := tx.ApprovalOrder
		db := orders.WithContext(ctx).UnderlyingDB()
		// Serialize this user's count and insert across backend replicas.
		if db.Name() == "postgres" {
			key := fmt.Sprintf("large-file-upload-approval:%d", order.CreatorID)
			if err := db.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", key).Error; err != nil {
				return bizerr.Internal.DatabaseError.Wrap(err, "reserve a large-file approval slot")
			}
		}
		limits, err := storage.GetLargeFileUploadLimits(db.Session(&gorm.Session{NewDB: true}))
		if err != nil {
			return err
		}
		pending, err := orders.WithContext(ctx).Where(
			orders.CreatorID.Eq(order.CreatorID),
			orders.Type.Eq(string(model.ApprovalOrderTypeLargeFileUpload)),
			orders.Status.Eq(string(model.ApprovalOrderStatusPending)),
		).Count()
		if err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "count pending large-file upload requests")
		}
		if pending >= int64(limits.MaxPendingPerUser) {
			return bizerr.RateLimit.TooManyRequests.New("pending large-file upload request limit reached")
		}
		return bizerr.Internal.DatabaseError.Wrap(mgr.createApprovalOrder(ctx, tx, order, false),
			"create the large-file upload order")
	})
}

func largeFileUploadTarget(upload *model.LargeFileUpload, reason string) (string, error) {
	if upload == nil || upload.SizeBytes <= 0 {
		return "", bizerr.BadRequest.ParameterError.New("provide a file with a positive size")
	}
	if strings.TrimSpace(reason) == "" {
		return "", bizerr.BadRequest.ParameterError.New("provide a reason for the file upload")
	}
	targetPath, err := storage.NormalizePersonalUploadTarget(upload.TargetDir, upload.FileName)
	if err != nil {
		return "", bizerr.BadRequest.ParameterError.Wrap(err, "provide a valid filename and personal space directory")
	}
	return targetPath, nil
}

func createFileUploadSession(ctx context.Context, tx *query.Query, orderID uint) error {
	orders := tx.ApprovalOrder
	order, err := orders.WithContext(ctx).Where(orders.ID.Eq(orderID)).Take()
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to load the approved upload order")
	}
	content := order.Content.Data()
	targetPath, err := largeFileUploadTarget(content.LargeFileUpload, content.ApprovalOrderReason)
	if err != nil {
		return err
	}
	session := model.FileUploadSession{
		OrderID:    order.ID,
		UserID:     order.CreatorID,
		TargetPath: targetPath,
		SizeBytes:  content.LargeFileUpload.SizeBytes,
		SHA256:     content.LargeFileUpload.SHA256,
		StagingKey: rand.Text(),
		Status:     model.FileUploadSessionWaiting,
	}
	if err := tx.FileUploadSession.WithContext(ctx).Create(&session); err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to create the upload session")
	}
	return nil
}

func respondApprovalOrderDetail(c *gin.Context, order *model.ApprovalOrder) {
	result := convertToApprovalOrderResp(order)
	if order.Type == model.ApprovalOrderTypeLargeFileUpload &&
		order.Status == model.ApprovalOrderStatusApproved && result.Content.LargeFileUpload != nil {
		sessions := query.FileUploadSession
		session, err := sessions.WithContext(c).
			Where(sessions.OrderID.Eq(order.ID), sessions.UserID.Eq(order.CreatorID)).
			Take()
		if err != nil {
			klog.Errorf("failed to load upload session, orderID: %d, err: %v", order.ID, err)
			resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to load the upload session"))
			return
		}
		result.UploadSession = &FileUploadSessionResp{
			ID: session.ID, Status: session.Status, ConfirmedBytes: session.ConfirmedBytes,
		}
	}
	resputil.Success(c, result)
}
