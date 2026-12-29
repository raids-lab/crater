// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package image

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	harborerrors "github.com/mittwald/goharbor-client/v5/apiv2/pkg/errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/constants"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

type AdminProjectQuotaResponse struct {
	Project    string `json:"project"`
	Exists     bool   `json:"exists"`
	UsedBytes  int64  `json:"usedBytes"`
	QuotaBytes int64  `json:"quotaBytes"` // -1 indicates unlimited storage.
}

func quotaUser(ctx context.Context, q *query.Query, username string, lock bool) (*model.User, error) {
	if !config.GetConfig().Registry.Enable {
		return nil, bizerr.ServiceError.ServiceUnavailable.New("The image registry is disabled.")
	}
	u := q.User
	users := u.WithContext(ctx).Select(u.ID, u.Name).Where(u.Name.Eq(username))
	if lock {
		users = users.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	user, err := users.First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.NotFound.DataBaseNotFound.New("User not found.")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "Failed to read the user.")
	}
	return user, nil
}

// AdminGetProjectQuota godoc
//
// @Summary Get a user's Harbor project storage usage and limit in bytes
// @Tags ImagePack
// @Produce json
// @Security Bearer
// @Param username path string true "Crater username"
// @Success 200 {object} resputil.Response[AdminProjectQuotaResponse]
// @Failure 403,404,500,503 {object} resputil.Response[any]
// @Router /v1/admin/images/quota/{username} [get]
func (mgr *ImagePackMgr) AdminGetProjectQuota(c *gin.Context) {
	ctx := c.Request.Context()
	user, err := quotaUser(ctx, query.Q, c.Param("username"), false)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	project := "user-" + user.Name
	used, limit, err := mgr.imageRegistry.GetProjectQuota(ctx, project)
	if errors.Is(err, &harborerrors.ErrProjectNotFound{}) {
		resputil.Success(c, AdminProjectQuotaResponse{Project: project})
		return
	}
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ThirdPartyApiError.Wrap(err, "Failed to read the Harbor project quota."))
		return
	}
	resputil.Success(c, AdminProjectQuotaResponse{
		Project: project, Exists: true, UsedBytes: used, QuotaBytes: limit,
	})
}

// AdminUpdateProjectQuota godoc
//
// @Summary Set an existing user's Harbor project storage limit
// @Tags ImagePack
// @Accept json
// @Produce json
// @Security Bearer
// @Param username path string true "Crater username"
// @Param req body UpdateProjectQuotaRequest true "Positive storage limit in bytes, at least the current usage"
// @Success 200 {object} resputil.Response[any]
// @Failure 400,403,404,409,500,503 {object} resputil.Response[any]
// @Router /v1/admin/images/quota/{username} [put]
func (mgr *ImagePackMgr) AdminUpdateProjectQuota(c *gin.Context) {
	var req UpdateProjectQuotaRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Size <= 0 {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("Provide a positive storage limit in bytes."))
		return
	}
	username := c.Param("username")
	details := map[string]any{"quota_bytes": req.Size}
	if err := mgr.setProjectQuota(c.Request.Context(), username, req.Size); err != nil {
		handler.RecordOperationLog(c, constants.OpTypeSetImageQuota, username, constants.OpStatusFailed, err.Error(), details)
		resputil.HandleError(c, err)
		return
	}
	handler.RecordOperationLog(c, constants.OpTypeSetImageQuota, username, constants.OpStatusSuccess, "", details)
	resputil.Success(c, nil)
}

const quotaUpdateTimeout = 15 * time.Second

func (mgr *ImagePackMgr) setProjectQuota(ctx context.Context, username string, size int64) error {
	// Serialize changes for one user, including the local record of the applied limit.
	ctx, cancel := context.WithTimeout(ctx, quotaUpdateTimeout)
	defer cancel()
	applied := false
	err := query.Q.TransactionWithContext(ctx, func(tx *query.Query) error {
		user, err := quotaUser(ctx, tx, username, true)
		if err != nil {
			return err
		}
		err = mgr.imageRegistry.UpdateQuotaForProject(ctx, "user-"+user.Name, size)
		switch {
		case errors.Is(err, &harborerrors.ErrProjectNotFound{}):
			return bizerr.NotFound.StorageResourceNotFound.New("The user has no Harbor project.")
		case errors.Is(err, imageregistry.ErrInvalidStorageLimit):
			return bizerr.Conflict.ResourceStatusError.New("The storage limit cannot be lower than current usage.")
		case err != nil:
			return bizerr.Internal.ThirdPartyApiError.Wrap(err, "Failed to update the Harbor project quota. Refresh to check the current limit.")
		}
		applied = true
		u := tx.User
		_, err = u.WithContext(ctx).Where(u.ID.Eq(user.ID)).Update(u.ImageQuota, size)
		return err
	})
	if err == nil {
		return nil
	}
	if applied {
		return bizerr.Internal.DatabaseError.Wrap(err, "Harbor updated the quota but Crater could not save it. Refresh to verify the limit.")
	}
	if _, ok := bizerr.FromError(err); ok {
		return err
	}
	return bizerr.Internal.DatabaseError.Wrap(err, "Failed to start the quota update.")
}
