package handler

import (
	"errors"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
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
	var row struct {
		model.Image
		ImageShareStatus model.ImageShareType
	}
	err = db.Where("images.id = ? AND images.deleted_at IS NULL", id).
		Select("images.id, images.image_link, images.image_source, images.tags, images.archs, ? AS image_share_status", visibility).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.NotFound.DataBaseNotFound.New("image not found")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read image metadata failed")
	}
	return agentImageItem{ID: row.ID, ImageLink: service.AgentImageReference(row.ImageLink),
		ImageSource: row.ImageSource, ImageShareStatus: row.ImageShareStatus,
		Tags:  row.Tags.Data()[:min(len(row.Tags.Data()), maxAgentImageTags)],
		Archs: row.Archs.Data()[:min(len(row.Archs.Data()), maxAgentImageArchitectures)]}, nil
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
	db := query.GetDB().WithContext(c.Request.Context())
	base := db.Model(&model.ModelDownload{})
	if claims.IdentityScope != service.AgentIdentityAdmin {
		requested := db.Model(&model.UserModelDownload{}).Select("model_download_id").Where("user_id = ?", claims.UserID)
		base = base.Where("creator_id = ? OR id IN (?)", claims.UserID, requested)
	}
	if options.Category != "" {
		base = base.Where("category = ?", options.Category)
	}
	if options.Status != "" {
		base = base.Where("status = ?", options.Status)
	}
	if options.Search != "" {
		base = base.Where("LOWER(name) LIKE ?", util.ContainsPattern(options.Search))
	}
	var rows []model.ModelDownload
	limit := options.PageSize
	err := base.Select("id", "name", "category", "source", "status", "downloaded_bytes", "size_bytes", "updated_at").
		Order("updated_at DESC, id DESC").Offset((options.Page - 1) * limit).Limit(limit + 1).Find(&rows).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read download tasks failed")
	}
	items := make([]agentDownloadItem, 0, min(limit, len(rows)))
	for i := range rows[:min(limit, len(rows))] {
		row := &rows[i]
		item := agentDownloadItem{ID: row.ID, Name: row.Name, Category: string(row.Category), Source: string(row.Source),
			Status: string(row.Status), DownloadedBytes: row.DownloadedBytes, UpdatedAt: row.UpdatedAt}
		if row.SizeBytes > 0 {
			item.SizeBytes = &row.SizeBytes
		}
		items = append(items, item)
	}
	return agentCatalogResult(options.agentCatalogPage, "Crater download task records", items, len(rows) > limit), nil
}
