package handler

import (
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

const maxFileUploadEvents = 100

// FileUploadTaskResp describes a request and its current server-confirmed progress.
type FileUploadTaskResp struct {
	ID            uint                      `json:"id"`
	FileName      string                    `json:"fileName"`
	SizeBytes     int64                     `json:"sizeBytes"`
	TargetDir     string                    `json:"targetDir"`
	Status        model.ApprovalOrderStatus `json:"status"`
	CreatedAt     time.Time                 `json:"createdAt"`
	UploadSession *FileUploadSessionResp    `json:"uploadSession,omitempty"`
}

// ListMyFileUploadTasks lists the caller's requests and current upload progress.
//
//	@Summary		List my large-file upload tasks
//	@Tags			approvalorder
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]FileUploadTaskResp]
//	@Router			/v1/approvalorder/uploads [get]
func (mgr *ApprovalOrderMgr) ListMyFileUploadTasks(c *gin.Context) {
	userID := util.GetToken(c).UserID
	if userID == 0 {
		resputil.HandleError(c, bizerr.Auth.TokenInvalid.New("cannot get user id"))
		return
	}
	orders := query.ApprovalOrder
	requests, err := orders.WithContext(c).Select(orders.ID, orders.Status, orders.Content, orders.CreatedAt).
		Where(orders.CreatorID.Eq(userID), orders.Type.Eq(string(model.ApprovalOrderTypeLargeFileUpload))).
		Order(orders.CreatedAt.Desc(), orders.ID.Desc()).Find()
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "load file upload tasks"))
		return
	}
	tasks := make([]FileUploadTaskResp, 0, len(requests))
	orderIDs := make([]uint, 0, len(requests))
	for _, order := range requests {
		if upload := order.Content.Data().LargeFileUpload; upload != nil {
			tasks = append(tasks, FileUploadTaskResp{
				ID: order.ID, FileName: upload.FileName, SizeBytes: upload.SizeBytes, TargetDir: upload.TargetDir,
				Status: order.Status, CreatedAt: order.CreatedAt,
			})
			orderIDs = append(orderIDs, order.ID)
		}
	}
	if len(orderIDs) > 0 {
		sessions := query.FileUploadSession
		rows, err := sessions.WithContext(c).Select(sessions.ID, sessions.OrderID, sessions.Status, sessions.ConfirmedBytes).
			Where(sessions.UserID.Eq(userID), sessions.OrderID.In(orderIDs...)).Find()
		if err != nil {
			resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "load file upload progress"))
			return
		}
		byOrder := make(map[uint]*FileUploadSessionResp, len(rows))
		for _, session := range rows {
			byOrder[session.OrderID] = fileUploadSessionResponse(session)
		}
		for i := range tasks {
			tasks[i].UploadSession = byOrder[tasks[i].ID]
		}
	}
	resputil.Success(c, tasks)
}

// GetMyFileUploadEvents returns the approval history and the latest upload events.
//
//	@Summary		Get my large-file upload activity
//	@Tags			approvalorder
//	@Security		Bearer
//	@Param			id	path	int	true	"Approval order ID"
//	@Success		200	{object}	resputil.Response[[]model.FileUploadEvent]
//	@Router			/v1/approvalorder/{id}/upload-events [get]
func (mgr *ApprovalOrderMgr) GetMyFileUploadEvents(c *gin.Context) {
	userID := util.GetToken(c).UserID
	if userID == 0 {
		resputil.HandleError(c, bizerr.Auth.TokenInvalid.New("cannot get user id"))
		return
	}
	var req ApprovalOrderIDReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid upload order ID"))
		return
	}
	orders := query.ApprovalOrder
	order, err := orders.WithContext(c).Select(orders.ID, orders.Status, orders.CreatedAt, orders.UpdatedAt).
		Where(orders.ID.Eq(req.ID), orders.CreatorID.Eq(userID),
			orders.Type.Eq(string(model.ApprovalOrderTypeLargeFileUpload))).Take()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.New("upload task not found"))
		return
	}
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "load the upload task"))
		return
	}
	events := query.FileUploadEvent
	recorded, err := events.WithContext(c).Where(events.OrderID.Eq(order.ID)).
		Order(events.ID.Desc()).Limit(maxFileUploadEvents).Find()
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "load file upload activity"))
		return
	}
	resputil.Success(c, uploadTaskHistory(order, recorded))
}

func uploadTaskHistory(order *model.ApprovalOrder, recorded []*model.FileUploadEvent) []*model.FileUploadEvent {
	history := []*model.FileUploadEvent{{Kind: model.FileUploadSubmitted, CreatedAt: order.CreatedAt}}
	switch order.Status {
	case model.ApprovalOrderStatusApproved:
		history = append(history, &model.FileUploadEvent{Kind: model.FileUploadApproved, CreatedAt: order.UpdatedAt})
	case model.ApprovalOrderStatusRejected:
		history = append(history, &model.FileUploadEvent{Kind: model.FileUploadRejected, CreatedAt: order.UpdatedAt})
	}
	slices.Reverse(recorded)
	history = append(history, recorded...)
	sort.SliceStable(history, func(i, j int) bool { return history[i].CreatedAt.Before(history[j].CreatedAt) })
	return history
}
