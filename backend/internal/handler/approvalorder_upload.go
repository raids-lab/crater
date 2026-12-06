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
	"github.com/raids-lab/crater/pkg/constants"
)

// CreateFileUploadOrderResp identifies the newly submitted order.
type CreateFileUploadOrderResp struct {
	ID     uint                      `json:"id"`
	Status model.ApprovalOrderStatus `json:"status"`
}

// FileUploadSessionResp contains the transfer state displayed in order details.
type FileUploadSessionResp struct {
	ID             uint                          `json:"id"`
	Status         model.FileUploadSessionStatus `json:"status"`
	ConfirmedBytes int64                         `json:"confirmedBytes"`
	FailureReason  model.FileUploadEventKind     `json:"failureReason,omitempty"`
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
	recordApprovalOrderOperation(c, constants.OpTypeSubmitApprovalOrder, &order, "")
	resputil.Success(c, CreateFileUploadOrderResp{ID: order.ID, Status: order.Status})
}

func (mgr *ApprovalOrderMgr) createLimitedUploadOrder(ctx context.Context, order *model.ApprovalOrder) error {
	return query.Q.Transaction(func(tx *query.Query) error {
		if err := lockUploadApprovalQueue(ctx, tx, order.CreatorID); err != nil {
			return err
		}
		remaining, err := advanceUploadApprovalQueue(ctx, tx, order.CreatorID)
		if err != nil {
			return err
		}
		if remaining == 0 {
			order.Status = model.ApprovalOrderStatusQueued
		}
		if err := tx.ApprovalOrder.WithContext(ctx).Create(order); err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "create the large-file upload order")
		}
		if order.Status != model.ApprovalOrderStatusQueued {
			return nil
		}
		event := &model.FileUploadEvent{OrderID: order.ID, Kind: model.FileUploadApprovalQueued}
		return bizerr.Internal.DatabaseError.Wrap(tx.FileUploadEvent.WithContext(ctx).Create(event),
			"record the queued upload approval")
	})
}

func lockUploadApprovalQueue(ctx context.Context, tx *query.Query, userID uint) error {
	db := tx.ApprovalOrder.WithContext(ctx).UnderlyingDB()
	if db.Name() != "postgres" {
		return nil
	}
	key := fmt.Sprintf("large-file-upload-approval:%d", userID)
	return bizerr.Internal.DatabaseError.Wrap(
		db.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", key).Error, "lock the user's upload approval queue")
}

// advanceUploadApprovalQueue must run with the owner's approval queue lock held.
func advanceUploadApprovalQueue(ctx context.Context, tx *query.Query, userID uint) (int, error) {
	orders := tx.ApprovalOrder
	db := orders.WithContext(ctx).UnderlyingDB().Session(&gorm.Session{NewDB: true})
	limits, err := storage.GetLargeFileUploadLimits(db)
	if err != nil {
		return 0, err
	}
	matching := func() query.IApprovalOrderDo {
		return orders.WithContext(ctx).Where(orders.CreatorID.Eq(userID),
			orders.Type.Eq(string(model.ApprovalOrderTypeLargeFileUpload)))
	}
	pending, err := matching().Where(orders.Status.Eq(string(model.ApprovalOrderStatusPending))).Count()
	if err != nil {
		return 0, bizerr.Internal.DatabaseError.Wrap(err, "count pending upload approvals")
	}
	available := limits.MaxPendingPerUser - int(pending)
	if available <= 0 {
		return 0, nil
	}
	queued, err := matching().Where(orders.Status.Eq(string(model.ApprovalOrderStatusQueued))).
		Select(orders.ID).Order(orders.ID).Limit(available).Find()
	if err != nil {
		return 0, bizerr.Internal.DatabaseError.Wrap(err, "load queued upload approvals")
	}
	if len(queued) == 0 {
		return available, nil
	}
	ids := make([]uint, 0, len(queued))
	for _, order := range queued {
		ids = append(ids, order.ID)
	}
	result, err := matching().Where(orders.ID.In(ids...), orders.Status.Eq(string(model.ApprovalOrderStatusQueued))).
		Update(orders.Status, string(model.ApprovalOrderStatusPending))
	if err != nil {
		return 0, bizerr.Internal.DatabaseError.Wrap(err, "advance the upload approval queue")
	}
	events := make([]*model.FileUploadEvent, 0, len(ids))
	for _, id := range ids {
		events = append(events, &model.FileUploadEvent{OrderID: id, Kind: model.FileUploadPendingApproval})
	}
	err = tx.FileUploadEvent.WithContext(ctx).Create(events...)
	return available - int(result.RowsAffected), bizerr.Internal.DatabaseError.Wrap(err, "record advanced upload approvals")
}

func withdrawLargeFileUploadOrder(ctx context.Context, order *model.ApprovalOrder) error {
	return query.Q.Transaction(func(tx *query.Query) error {
		if err := lockUploadApprovalQueue(ctx, tx, order.CreatorID); err != nil {
			return err
		}
		orders := tx.ApprovalOrder
		result, err := orders.WithContext(ctx).Where(orders.ID.Eq(order.ID),
			orders.Status.In(string(model.ApprovalOrderStatusPending), string(model.ApprovalOrderStatusQueued))).Delete()
		if err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "withdraw the large-file upload request")
		}
		if result.RowsAffected == 0 {
			return bizerr.Conflict.ResourceStatusError.New("only queued or pending upload requests can be withdrawn")
		}
		_, err = advanceUploadApprovalQueue(ctx, tx, order.CreatorID)
		return err
	})
}

func reconcileUploadApprovalQueues(ctx context.Context) error {
	orders := query.ApprovalOrder
	var owners []uint
	err := orders.WithContext(ctx).Where(orders.Type.Eq(string(model.ApprovalOrderTypeLargeFileUpload)),
		orders.Status.Eq(string(model.ApprovalOrderStatusQueued))).Distinct(orders.CreatorID).Pluck(orders.CreatorID, &owners)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		if err := query.Q.Transaction(func(tx *query.Query) error {
			if err := lockUploadApprovalQueue(ctx, tx, owner); err != nil {
				return err
			}
			_, err := advanceUploadApprovalQueue(ctx, tx, owner)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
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

func respondApprovalOrderDetail(c *gin.Context, order *model.ApprovalOrder, editable *bool) {
	result := convertToApprovalOrderResp(order)
	result.Editable = editable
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
		result.UploadSession = fileUploadSessionResponse(session)
	}
	resputil.Success(c, result)
}

func fileUploadSessionResponse(session *model.FileUploadSession) *FileUploadSessionResp {
	return &FileUploadSessionResp{ID: session.ID, Status: session.Status,
		ConfirmedBytes: session.ConfirmedBytes, FailureReason: session.FailureReason}
}
