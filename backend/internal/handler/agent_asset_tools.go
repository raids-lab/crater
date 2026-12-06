package handler

import (
	"errors"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gen"
	"gorm.io/gen/field"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/internal/util"
)

func (mgr *AgentMgr) registerAssetTools(g *gin.RouterGroup) {
	g.GET("/models/:id", agentQuery(mgr, agentDataDetail(model.DataTypeModel)))
	g.GET("/datasets/:id", agentQuery(mgr, agentDataDetail(model.DataTypeDataset)))
	g.GET("/images/:id", agentQuery(mgr, agentImageDetail))
	g.GET("/download-tasks", agentQuery(mgr, agentDownloadTasks))
}

func agentPathID(c *gin.Context) (uint, error) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		return 0, bizerr.BadRequest.ParameterError.New("invalid resource ID")
	}
	return uint(id), nil
}

func agentDataDetail(dataType model.DataType) func(*gin.Context, *service.AgentContextClaims, struct{}) (any, error) {
	return func(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
		id, err := agentPathID(c)
		if err != nil {
			return nil, err
		}
		ctx := c.Request.Context()
		db := query.Dataset
		scope := db.WithContext(ctx)
		if claims.IdentityScope != service.AgentIdentityAdmin {
			if claims.AccountID == 0 {
				return nil, bizerr.Forbidden.PermissionDenied.New("an active account is required")
			}
			scope = sharedDatasets(ctx, util.JWTMessage{UserID: claims.UserID, AccountID: claims.AccountID})
		}
		row, err := scope.Where(db.ID.Eq(id), db.Type.Eq(string(dataType))).First()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, bizerr.NotFound.DataBaseNotFound.New("resource not found")
		}
		if err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "read data resource failed")
		}
		resolved, err := convertDatasetBatch(c, []*model.Dataset{row}, false)
		if err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "read data metadata failed")
		}
		meta := resolved[0]
		visibility := "shared"
		if row.UserID == claims.UserID {
			visibility = "owner"
		} else if claims.IdentityScope == service.AgentIdentityAdmin {
			visibility = "platform_admin_view"
		}
		out := gin.H{"id": row.ID, "name": row.Name, "type": row.Type, "access": visibility,
			"source": meta.Source, "sourceGated": meta.SourceGated, "sourcePrivate": meta.SourcePrivate,
			"loginRequired": meta.LoginRequired, "license": meta.License, "task": meta.Task,
			"library": meta.Library, "modelType": meta.ModelType, "architectureStatus": "unknown",
			"downloadStatus": "unknown", "sizeStatus": "unknown", "createdAt": row.CreatedAt}
		if meta.SizeBytes > 0 {
			out["sizeBytes"], out["sizeStatus"] = meta.SizeBytes, service.AgentEvidenceAvailable
		}
		if meta.ParameterCount > 0 {
			out["parameterCount"] = meta.ParameterCount
		}
		if row.ModelDatasetSourceID != nil {
			d := query.ModelDownload
			download, lookupErr := d.WithContext(ctx).
				Where(d.ModelDatasetSourceID.Eq(*row.ModelDatasetSourceID), d.Category.Eq(string(dataType))).
				Select(d.ID, d.Status).Order(d.UpdatedAt.Desc(), d.ID.Desc()).First()
			switch {
			case lookupErr == nil:
				out["downloadStatus"] = download.Status
			case !errors.Is(lookupErr, gorm.ErrRecordNotFound):
				return nil, bizerr.Internal.DatabaseError.Wrap(lookupErr, "read data download status failed")
			}
		}
		if operation := row.ReclaimInfo.Data().Operation; operation != nil {
			out["storageState"] = operation.State
		}
		return out, nil
	}
}

func agentImageDetail(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	id, err := agentPathID(c)
	if err != nil {
		return nil, err
	}
	admin := claims.IdentityScope == service.AgentIdentityAdmin
	if !admin && claims.AccountID == 0 {
		return nil, bizerr.Forbidden.PermissionDenied.New("an active account is required")
	}
	db, visibility := imageservice.VisibleQuery(c.Request.Context(), query.Q, claims.UserID, claims.AccountID, admin, "")
	var row agentImageRow
	err = db.Where("images.id = ? AND images.deleted_at IS NULL", id).
		Select(agentImageColumns, visibility).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.NotFound.DataBaseNotFound.New("image not found")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read image metadata failed")
	}
	return row.item(), nil
}

type agentDownloadPage struct {
	agentCatalogPage
	Category string `form:"category" binding:"omitempty,oneof=model dataset"`
	Status   string `form:"status" binding:"omitempty,oneof=Pending Downloading Paused Ready Failed"`
}

type agentDownloadItem struct {
	ID              uint      `json:"id"`
	Name            string    `json:"name"`
	Category        string    `json:"category"`
	Source          string    `json:"source"`
	Status          string    `json:"status"`
	DownloadedBytes int64     `json:"downloadedBytes"`
	SizeBytes       *int64    `json:"sizeBytes,omitempty"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

func agentDownloadTasks(c *gin.Context, claims *service.AgentContextClaims, options agentDownloadPage) (any, error) {
	ctx := c.Request.Context()
	q, requesters := query.ModelDownload, query.UserModelDownload
	var statuses []string
	if options.Status != "" {
		statuses = []string{options.Status}
	}
	base := downloadListQuery(ctx, query.Q, options.Category, statuses, options.Search)
	if claims.IdentityScope != service.AgentIdentityAdmin {
		requested := requesters.WithContext(ctx).Select(requesters.ModelDownloadID).Where(requesters.UserID.Eq(claims.UserID))
		base = base.Where(field.Or(q.CreatorID.Eq(claims.UserID), gen.Columns{q.ID}.In(requested)))
	}
	limit := options.PageSize
	rows, err := base.Select(q.ID, q.Name, q.Category, q.Source, q.Status, q.DownloadedBytes, q.SizeBytes, q.UpdatedAt).
		Order(q.UpdatedAt.Desc(), q.ID.Desc()).Offset((options.Page - 1) * limit).Limit(limit + 1).Find()
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read download tasks failed")
	}
	items := make([]agentDownloadItem, 0, min(limit, len(rows)))
	for _, row := range rows[:min(limit, len(rows))] {
		item := agentDownloadItem{ID: row.ID, Name: row.Name, Category: string(row.Category), Source: string(row.Source),
			Status: string(row.Status), DownloadedBytes: row.DownloadedBytes, UpdatedAt: row.UpdatedAt}
		if row.SizeBytes > 0 {
			item.SizeBytes = &row.SizeBytes
		}
		items = append(items, item)
	}
	return agentCatalogResult(options.agentCatalogPage, "Crater download task records", items, len(rows) > limit), nil
}
