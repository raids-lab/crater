package handler

import (
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/pagination"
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
	UploadSession *FileUploadSessionResp    `json:"uploadSession,omitempty" gorm:"-"`
}

const uploadFileName = "approval_orders.content -> 'largeFileUpload' ->> 'fileName'"
const uploadTargetDir = "approval_orders.content -> 'largeFileUpload' ->> 'targetDir'"

var uploadTaskSortFields = map[string]string{
	"fileName": uploadFileName, "targetDir": uploadTargetDir, "status": "approval_orders.status",
	"createdAt": "approval_orders.created_at", "uploadStatus": "s.status", "progress": "s.confirmed_bytes",
}

// ListMyFileUploadTasks returns a page when requested and preserves the legacy array for complete-list callers.
//
//	@Summary	List my large-file upload tasks
//	@Tags		approvalorder
//	@Security	Bearer
//	@Param		page	query	int	false	"Page number, starting at 1"
//	@Param		page_size	query	int	false	"Items per page (1–200)"
//	@Param		search	query	string	false	"File name, target directory or status"
//	@Param		sort	query	string	false	"Sort fields, with - for descending"
//	@Success	200	{object}	resputil.Response[resputil.Page[FileUploadTaskResp]]	"Explicit page; without pagination data is an array"
//	@Router		/v1/approvalorder/uploads [get]
func (mgr *ApprovalOrderMgr) ListMyFileUploadTasks(c *gin.Context) {
	userID := util.GetToken(c).UserID
	if userID == 0 {
		resputil.HandleError(c, bizerr.Auth.TokenInvalid.New("cannot get user id"))
		return
	}
	var req approvalOrderListQuery
	if err := pagination.PrepareBoundPageQuery(c.ShouldBindQuery(&req), "invalid upload task query", &req.Search, req.Page, req.PageSize,
		&req.Sort, "-createdAt", uploadTaskSortFields); err != nil {
		resputil.HandleError(c, err)
		return
	}
	paged := pagination.Requested(c.Request.URL.Query())
	offset, limit := pagination.Bounds(c.Request.URL.Query(), req.Page, req.PageSize)
	db := query.ApprovalOrder.WithContext(c).UnderlyingDB()
	var tasks []FileUploadTaskResp
	var total int64
	err := pagination.WithListSnapshot(db, paged, func(tx *gorm.DB) error {
		scoped := tx.Model(&model.ApprovalOrder{}).
			Joins("LEFT JOIN file_upload_sessions s ON s.order_id = approval_orders.id AND s.user_id = approval_orders.creator_id").
			Where("approval_orders.creator_id = ? AND approval_orders.type = ?", userID, model.ApprovalOrderTypeLargeFileUpload).
			Where(uploadFileName + " IS NOT NULL")
		if req.Search != "" {
			pattern := util.ContainsPattern(req.Search)
			const match = " LIKE ? ESCAPE '\\' "
			const search = "LOWER(" + uploadFileName + ")" + match + "OR LOWER(" + uploadTargetDir + ")" + match +
				"OR LOWER(approval_orders.status)" + match + "OR LOWER(s.status)" + match
			scoped = scoped.Where(search, pattern, pattern, pattern, pattern)
		}
		if paged {
			if err := scoped.Count(&total).Error; err != nil {
				return err
			}
		}
		var rows []struct {
			FileUploadTaskResp `gorm:"embedded"`
			SessionID          uint
			TransferStatus     model.FileUploadSessionStatus
			ConfirmedBytes     int64
			FailureReason      model.FileUploadEventKind
		}
		order := strings.Join(pagination.SortClauses(req.Sort, uploadTaskSortFields, "approval_orders.id DESC"), ", ")
		err := scoped.Select("approval_orders.id, approval_orders.status, approval_orders.created_at, " +
			uploadFileName + " AS file_name, " + uploadTargetDir + " AS target_dir, " +
			"CAST(approval_orders.content -> 'largeFileUpload' ->> 'sizeBytes' AS BIGINT) AS size_bytes, " +
			"s.id AS session_id, s.status AS transfer_status, s.confirmed_bytes, s.failure_reason").
			Order(order).Offset(offset).Limit(limit).Scan(&rows).Error
		if err != nil {
			return err
		}
		tasks = make([]FileUploadTaskResp, 0, len(rows))
		for i := range rows {
			row := &rows[i]
			task := row.FileUploadTaskResp
			if row.SessionID != 0 {
				task.UploadSession = &FileUploadSessionResp{ID: row.SessionID, Status: row.TransferStatus,
					ConfirmedBytes: row.ConfirmedBytes, FailureReason: row.FailureReason}
			}
			tasks = append(tasks, task)
		}
		return nil
	})
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "load file upload tasks"))
		return
	}
	if paged {
		resputil.Success(c, resputil.NewPage(tasks, total, req.Page, req.PageSize))
		return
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
