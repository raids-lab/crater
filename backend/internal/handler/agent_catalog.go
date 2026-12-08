package handler

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	datasetservice "github.com/raids-lab/crater/internal/service/dataset"
	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/internal/util"
)

type agentCatalogPage struct {
	Page     int    `form:"page,default=1" binding:"min=1,max=1000"`
	PageSize int    `form:"pageSize,default=10" binding:"min=1,max=25"`
	Search   string `form:"search" binding:"max=128"`
}

type agentDatasetItem struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	SizeBytes   *int64 `json:"sizeBytes,omitempty"`
	Source      string `json:"source"`
	Status      string `json:"status"`
	Access      string `json:"access"`
	SourceGated bool   `json:"sourceGated,omitempty"`
}

func agentDataScope(ctx context.Context, claims *service.AgentContextClaims) (query.IDatasetDo, error) {
	if claims.IdentityScope == service.AgentIdentityAdmin {
		return query.Dataset.WithContext(ctx), nil
	}
	if claims.AccountID == 0 {
		return nil, bizerr.Forbidden.PermissionDenied.New("an active account is required")
	}
	return sharedDatasets(ctx, util.JWTMessage{UserID: claims.UserID, AccountID: claims.AccountID}), nil
}

func agentDataAccess(userID uint, claims *service.AgentContextClaims) string {
	switch {
	case userID == claims.UserID:
		return "owner"
	case claims.IdentityScope == service.AgentIdentityAdmin:
		return "platform_admin_view"
	default:
		return "shared"
	}
}

func agentListData(dataType model.DataType) func(*gin.Context, *service.AgentContextClaims, agentCatalogPage) (any, error) {
	return func(c *gin.Context, claims *service.AgentContextClaims, page agentCatalogPage) (any, error) {
		ctx := c.Request.Context()
		scope, err := agentDataScope(ctx, claims)
		if err != nil {
			return nil, err
		}
		search, _ := agentDownloadSearch(page.Search, model.DownloadCategory(dataType))
		rows, total, err := datasetservice.List(ctx, &datasetservice.ListOptions{
			Scope:  scope.UnderlyingDB().Model(&model.Dataset{}),
			Offset: (page.Page - 1) * page.PageSize, Limit: page.PageSize,
			Search: search, UserID: claims.UserID, Type: dataType,
		})
		if err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "read authorized data library failed")
		}
		metadata, err := resolveDatasetMetadata(c, rows, false, false)
		if err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "read data library metadata failed")
		}
		items := make([]agentDatasetItem, 0, len(rows))
		for i, row := range rows {
			status := "registered"
			if operation := row.ReclaimInfo.Data().Operation; operation != nil {
				switch operation.State {
				case model.DataReclaimQueued, model.DataReclaimDeleting, model.DataReclaimFailed:
					status = "storage_availability_unknown"
				}
			}
			item := agentDatasetItem{ID: row.ID, Name: row.Name, Source: metadata[i].Source, Status: status,
				Access: agentDataAccess(row.UserID, claims), SourceGated: metadata[i].SourceGated}
			if item.Source == "" {
				item.Source = "Crater library"
			}
			if metadata[i].SizeBytes > 0 {
				item.SizeBytes = &metadata[i].SizeBytes
			}
			items = append(items, item)
		}
		return agentCatalogResult(page, "Crater data library", items, int64(page.Page*page.PageSize) < total), nil
	}
}

const maxAgentImageTags, maxAgentImageArchitectures = 20, 10

const agentImageColumns = "images.id, images.image_link, images.image_source, images.tags, images.archs, ? AS image_share_status"

type agentImageItem struct {
	ID               uint                  `json:"id"`
	ImageLink        string                `json:"image"`
	ImageShareStatus model.ImageShareType  `json:"visibility"`
	ImageSource      model.ImageSourceType `json:"source"`
	Tags             []string              `json:"tags,omitempty"`
	Archs            []string              `json:"architectures,omitempty"`
}

type agentImageRow struct {
	model.Image
	ImageShareStatus model.ImageShareType
}

func (row *agentImageRow) item() agentImageItem {
	tags, archs := row.Tags.Data(), row.Archs.Data()
	return agentImageItem{
		ID: row.ID, ImageLink: service.AgentImageReference(row.ImageLink),
		ImageSource: row.ImageSource, ImageShareStatus: row.ImageShareStatus,
		Tags: tags[:min(len(tags), maxAgentImageTags)], Archs: archs[:min(len(archs), maxAgentImageArchitectures)],
	}
}

func agentListImages(c *gin.Context, claims *service.AgentContextClaims, page agentCatalogPage) (any, error) {
	admin := claims.IdentityScope == service.AgentIdentityAdmin
	if !admin && claims.AccountID == 0 {
		return nil, bizerr.Forbidden.PermissionDenied.New("an active account is required")
	}
	db, visibility := imageservice.VisibleQuery(c.Request.Context(), query.Q, claims.UserID, claims.AccountID, admin, page.Search)
	var rows []agentImageRow
	limit := page.PageSize
	err := db.Select(agentImageColumns, visibility).Order("images.created_at DESC, images.id DESC").
		Where(clause.Eq{Column: "images.deleted_at", Value: nil}).
		Offset((page.Page - 1) * limit).Limit(limit + 1).Scan(&rows).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read authorized image library failed")
	}
	items := make([]agentImageItem, 0, min(limit, len(rows)))
	for i := range rows[:min(limit, len(rows))] {
		items = append(items, rows[i].item())
	}
	return agentCatalogResult(page, "Crater image catalog", items, len(rows) > limit), nil
}

func agentCatalogResult[T any](page agentCatalogPage, source string, items []T, hasMore bool) gin.H {
	return gin.H{"items": items, "page": page.Page, "pageSize": page.PageSize,
		"hasMore": hasMore, "observedAt": time.Now(), "source": source}
}
