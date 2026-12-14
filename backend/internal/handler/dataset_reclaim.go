package handler

import (
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

func reserveSharingChange(c *gin.Context, id uint) (reclaim.Reservation, error) {
	if !reclaim.Protecting() {
		return reclaim.Reservation{}, nil
	}
	datasets := query.Dataset
	dataset, err := datasets.WithContext(c).Where(datasets.ID.Eq(id)).First()
	if err != nil {
		return reclaim.Reservation{}, err
	}
	reservation, err := reclaim.BeginUse(c.Request.Context(), reclaim.Reference{}, dataset.URL)
	if err != nil {
		return reclaim.Reservation{}, err
	}
	exists, err := datasets.WithContext(c).Where(datasets.ID.Eq(id), datasets.URL.Eq(dataset.URL)).Count()
	if err != nil || exists == 0 {
		reservation.Release()
		if err == nil {
			err = bizerr.Conflict.ResourceStatusError.New("Resource changed while sharing. Reload it and try again.")
		}
		return reclaim.Reservation{}, err
	}
	return reservation, nil
}

type ReclaimCandidatesResponse struct {
	StorageUnavailable bool                `json:"storageUnavailable,omitempty"`
	Enabled            bool                `json:"enabled"`
	Items              []reclaim.Candidate `json:"items"`
	BatchLimit         int                 `json:"batchLimit"`
}

type QueueReclaimRequest struct {
	Filter     reclaim.Filter      `json:"filter" binding:"required"`
	Selections []reclaim.Selection `json:"selections" binding:"required,dive"`
	Confirm    bool                `json:"confirm"`
}

// AdminReclaimCandidates list idle model and dataset reclaim candidates.
// @Summary List idle model and dataset reclaim candidates
// @Tags Dataset
// @Produce json
// @Security Bearer
// @Param days query int false "Minimum idle days, or zero for all eligible durations" default(30)
// @Param category query string false "Resource type" Enums(model,dataset)
// @Success 200 {object} resputil.Response[ReclaimCandidatesResponse]
// @Failure 400 {object} resputil.Response[any]
// @Failure 403 {object} resputil.Response[any]
// @Failure 409 {object} resputil.Response[any]
// @Failure 500 {object} resputil.Response[any]
// @Router /v1/admin/dataset/reclaim/candidates [get]
func (mgr *DatasetMgr) AdminReclaimCandidates(c *gin.Context) {
	filter := reclaim.Filter{Days: 30}
	if err := c.ShouldBindQuery(&filter); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Invalid reclaim filters."))
		return
	}
	if !reclaim.Enabled() {
		resputil.Success(c, ReclaimCandidatesResponse{Items: []reclaim.Candidate{}, BatchLimit: reclaim.MaxBatchSize})
		return
	}
	items, unavailable, err := mgr.reclaim.Candidates(c.Request.Context(), filter)
	if err != nil {
		var databaseErr *pgconn.PgError
		if errors.As(err, &databaseErr) &&
			(databaseErr.Code == "42703" && strings.Contains(databaseErr.Message, "reclaim_")) {
			err = bizerr.Conflict.ResourceStatusError.Wrap(err, "Apply the idle data reclaim database migration, then reload this page.")
		}
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, ReclaimCandidatesResponse{
		Enabled: true, StorageUnavailable: unavailable, Items: items, BatchLimit: reclaim.MaxBatchSize,
	})
}

// AdminQueueReclaim queue a confirmed reclaim batch.
// @Summary Queue a confirmed reclaim batch
// @Tags Dataset
// @Produce json
// @Security Bearer
// @Accept json
// @Param request body QueueReclaimRequest true "Confirmed resource IDs, paths, versions, and filters"
// @Success 200 {object} resputil.Response[reclaim.Batch]
// @Failure 400 {object} resputil.Response[any]
// @Failure 403 {object} resputil.Response[any]
// @Failure 409 {object} resputil.Response[any]
// @Failure 500 {object} resputil.Response[any]
// @Router /v1/admin/dataset/reclaim/batches [post]
func (mgr *DatasetMgr) AdminQueueReclaim(c *gin.Context) {
	var request QueueReclaimRequest
	request.Filter.Days = 30
	if err := c.ShouldBindJSON(&request); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err,
			"Invalid reclaim request. Provide the selected resources with their IDs, paths, and versions."))
		return
	}
	if !request.Confirm {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("Confirm permanent removal of the selected resources."))
		return
	}
	batch, err := mgr.reclaim.Queue(c.Request.Context(), util.GetToken(c).UserID, request.Filter, request.Selections)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, batch)
}

// AdminRetryReclaim retry a failed reclaim item.
// @Summary Retry a failed reclaim item
// @Tags Dataset
// @Produce json
// @Security Bearer
// @Param id path string true "Batch ID"
// @Param itemId path int true "Resource record ID"
// @Success 200 {object} resputil.Response[bool]
// @Failure 400 {object} resputil.Response[any]
// @Failure 403 {object} resputil.Response[any]
// @Failure 409 {object} resputil.Response[any]
// @Failure 500 {object} resputil.Response[any]
// @Router /v1/admin/dataset/reclaim/batches/{id}/items/{itemId}/retry [post]
func (mgr *DatasetMgr) AdminRetryReclaim(c *gin.Context) {
	var request struct {
		ID     string `uri:"id" binding:"required"`
		ItemID uint   `uri:"itemId" binding:"required"`
	}
	if err := c.ShouldBindUri(&request); err != nil || uuid.Validate(request.ID) != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Invalid reclaim item."))
		return
	}
	if err := mgr.reclaim.Retry(c.Request.Context(), request.ID, request.ItemID, util.GetToken(c).UserID); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, true)
}
