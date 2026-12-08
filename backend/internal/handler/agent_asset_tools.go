package handler

import (
	"context"
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gen"
	"gorm.io/gen/field"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/governance/modeldataset"
	"github.com/raids-lab/crater/internal/service"
	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/ceph"
	"github.com/raids-lab/crater/pkg/storagequota"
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

type agentDataDetailQuery struct {
	CheckStorage bool `form:"checkStorage"`
}

func agentDataDetail(dataType model.DataType) func(*gin.Context, *service.AgentContextClaims, agentDataDetailQuery) (any, error) {
	return func(c *gin.Context, claims *service.AgentContextClaims, options agentDataDetailQuery) (any, error) {
		id, err := agentPathID(c)
		if err != nil {
			return nil, err
		}
		ctx := c.Request.Context()
		db := query.Dataset
		scope, err := agentDataScope(ctx, claims)
		if err != nil {
			return nil, err
		}
		row, err := scope.Where(db.ID.Eq(id), db.Type.Eq(string(dataType))).First()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, bizerr.NotFound.DataBaseNotFound.New("resource not found")
		}
		if err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "read data resource failed")
		}
		resolved, err := resolveDatasetMetadata(c, []*model.Dataset{row}, false, false)
		if err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "read data metadata failed")
		}
		meta := resolved[0]
		out := gin.H{"id": row.ID, "name": row.Name, "type": row.Type, "access": agentDataAccess(row.UserID, claims),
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
		publicPath, public := modeldataset.LogicalStoragePath(row.URL, model.PublicPath, storagePrefixes().Public)
		if public {
			out["storageScope"] = model.PublicPath
		}
		download, err := agentDataDownload(ctx, row, publicPath, public)
		if err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "read data download status failed")
		}
		if download != nil {
			out["downloadStatus"], out["downloadTaskId"] = download.Status, download.ID
		}
		if options.CheckStorage {
			out["publicStorage"] = agentDataStorage(ctx, claims.UserID, publicPath, public)
		}
		if operation := row.ReclaimInfo.Data().Operation; operation != nil {
			out["storageState"] = operation.State
		}
		return out, nil
	}
}

// agentDataDownload also handles older downloaded catalog rows without a source ID.
func agentDataDownload(ctx context.Context, row *model.Dataset, publicPath string, public bool) (*model.ModelDownload, error) {
	q := query.ModelDownload
	category := model.DownloadCategory(row.Type)
	scope := q.WithContext(ctx).Where(q.Category.Eq(string(category))).
		Select(q.ID, q.Status).Order(q.UpdatedAt.Desc(), q.ID.Desc())
	if row.ModelDatasetSourceID != nil {
		scope = scope.Where(q.ModelDatasetSourceID.Eq(*row.ModelDatasetSourceID))
	} else if public && isValidModelName(row.Name) &&
		publicPath == modelDownloadStoragePath(modelDownloadBasePath(category), row.Name) {
		scope = scope.Where(q.Path.Eq(publicPath))
	} else {
		return nil, nil
	}
	task, err := scope.First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return task, err
}

// agentDataStorage only accepts the logical location from an authorized resource record.
func agentDataStorage(ctx context.Context, userID uint, logicalPath string, public bool) gin.H {
	relative, matched := strings.CutPrefix(logicalPath, model.PublicPath+"/")
	if !public || !matched || relative == "." || !fs.ValidPath(relative) {
		return gin.H{"status": agentReadUnavailable}
	}
	mode, err := util.LoadPublicAccessMode(ctx, query.Q, userID)
	if err != nil {
		return gin.H{"status": agentReadUnavailable}
	}
	if mode != model.AccessModeRO && mode != model.AccessModeRW {
		return gin.H{"status": "restricted"}
	}
	item, err := ceph.GetStorageMetadata(ctx, model.PublicPath, relative, storagePrefixes())
	switch {
	case storagequota.FileMetadataNotFound(err):
		return gin.H{"status": "not_found"}
	case err != nil:
		return gin.H{"status": agentReadUnavailable}
	}
	result := gin.H{"status": service.AgentEvidenceAvailable, "type": item.Type, "modifiedAt": item.ModifiedAt}
	if item.Type == "directory" {
		const maxFileExamples = 5
		files, err := ceph.ListStorageMetadata(ctx, model.PublicPath, relative, "", 0, maxFileExamples, storagePrefixes())
		if err == nil {
			result["files"] = files
		}
	}
	return result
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
	Source   string `form:"source" binding:"omitempty,oneof=huggingface modelscope"`
	Status   string `form:"status" binding:"omitempty,oneof=Pending Downloading Paused Ready Failed"`
	Scope    string `form:"scope" binding:"omitempty,oneof=mine visible"`
	ID       uint   `form:"id" binding:"omitempty,min=1,max=4294967295"`
}

type agentDownloadItem struct {
	ID              uint                      `json:"id"`
	Name            string                    `json:"name"`
	Category        model.DownloadCategory    `json:"category"`
	Source          model.ModelSource         `json:"source"`
	Status          model.ModelDownloadStatus `json:"status"`
	Relation        string                    `json:"relation"`
	DownloadedBytes int64                     `json:"downloadedBytes"`
	SizeBytes       *int64                    `json:"sizeBytes,omitempty"`
	RecordedSpeed   string                    `json:"lastRecordedSpeed,omitempty"`
	UpdatedAt       time.Time                 `json:"updatedAt"`
	CanViewLogs     bool                      `json:"canViewLogs"`
	Evidence        gin.H                     `json:"evidence,omitempty"`
	PublicStorage   gin.H                     `json:"publicStorage,omitempty"`
}

var downloadSpeedFormat = regexp.MustCompile(`^\d{1,19}([.]\d{2})? (B|KB|MB|GB)/s$`)

func agentDownloadTasks(c *gin.Context, claims *service.AgentContextClaims, options *agentDownloadPage) (any, error) {
	ctx := c.Request.Context()
	admin := claims.IdentityScope == service.AgentIdentityAdmin
	q, requests := query.ModelDownload, query.UserModelDownload
	requested := downloadRequestsByUser(ctx, query.Q, claims.UserID)
	var statuses []string
	if options.Status != "" {
		statuses = []string{options.Status}
	}
	search, category := agentDownloadSearch(options.Search, model.DownloadCategory(options.Category))
	base := downloadListQuery(ctx, query.Q, string(category), statuses, search)
	if options.Source != "" {
		base = base.Where(q.Source.Eq(options.Source))
	}
	scope := "visible"
	const mineScope = "mine"
	if options.Scope == mineScope || (options.Scope == "" && !admin) {
		scope = mineScope
		base = base.Where(field.Or(q.CreatorID.Eq(claims.UserID), gen.Columns{q.ID}.In(requested.Select(requests.ModelDownloadID))))
	}
	if options.ID != 0 {
		base = base.Where(q.ID.Eq(options.ID))
	}
	limit := options.PageSize
	rows, err := base.Select(q.ID, q.Name, q.Category, q.Source, q.Status, q.CreatorID,
		q.DownloadedBytes, q.SizeBytes, q.DownloadSpeed, q.UpdatedAt, q.Path).
		Order(q.UpdatedAt.Desc(), q.ID.Desc()).Offset((options.Page - 1) * limit).Limit(limit + 1).Find()
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read download tasks failed")
	}
	page := rows[:min(limit, len(rows))]
	ids := make([]uint, len(page))
	for i, row := range page {
		ids[i] = row.ID
	}
	var joined []uint
	if len(ids) > 0 {
		if err := requested.Where(requests.ModelDownloadID.In(ids...)).Pluck(requests.ModelDownloadID, &joined); err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "read download request membership failed")
		}
	}
	items := make([]agentDownloadItem, 0, len(page))
	for _, row := range page {
		item := projectAgentDownload(row, downloadRelation(row.CreatorID, claims.UserID, slices.Contains(joined, row.ID)), admin)
		if options.ID != 0 {
			addAgentDownloadDetails(ctx, claims.UserID, row, &item)
		}
		items = append(items, item)
	}
	out := agentCatalogResult(options.agentCatalogPage, "Crater download task records", items, len(rows) > limit)
	out["scope"] = scope
	return out, nil
}

func addAgentDownloadDetails(ctx context.Context, userID uint, row *model.ModelDownload, item *agentDownloadItem) {
	item.Evidence = agentDownloadEvidence(ctx, item)
	if row.Status == model.ModelDownloadStatusReady {
		public := validateDownloadStoragePath(row) == nil
		item.PublicStorage = agentDataStorage(ctx, userID, row.Path, public)
	}
}

func projectAgentDownload(row *model.ModelDownload, relation string, admin bool) agentDownloadItem {
	item := agentDownloadItem{ID: row.ID, Name: row.Name, Category: row.Category, Source: row.Source, Status: row.Status,
		DownloadedBytes: row.DownloadedBytes, UpdatedAt: row.UpdatedAt, Relation: relation, CanViewLogs: canViewDownloadLogs(admin, relation)}
	if row.SizeBytes > 0 {
		item.SizeBytes = &row.SizeBytes
	}
	if downloadSpeedFormat.MatchString(row.DownloadSpeed) {
		item.RecordedSpeed = row.DownloadSpeed
	}
	return item
}

// agentDownloadEvidence exposes fixed diagnostic codes, never raw text or URLs.
func agentDownloadEvidence(ctx context.Context, item *agentDownloadItem) gin.H {
	if !item.CanViewLogs {
		return gin.H{"logs": "restricted"}
	}
	out := gin.H{"logs": agentReadUnavailable}
	row, err := readDownloadLogRecord(ctx, item.ID)
	if err != nil || row.Status != item.Status || !row.UpdatedAt.Equal(item.UpdatedAt) {
		return out
	}
	logs := truncateDownloadLogTail(row.Logs, maxStoredDownloadLogBytes)
	if strings.TrimSpace(logs) != "" {
		out["logs"] = service.AgentEvidenceAvailable
		if row.LogsSavedAt != nil {
			out["logsSavedAt"] = row.LogsSavedAt
		}
	}
	if item.Status != model.ModelDownloadStatusFailed {
		return out
	}
	if code := modeldataset.DownloadFailureFromMessage(row.Message); code != "" {
		out["failureReason"], out["source"] = code, "download_message"
	} else if code, _ := modeldataset.DownloadFailureFromLogs(logs); code != "" {
		out["failureReason"], out["source"] = code, "persisted_download_log"
	}
	return out
}

func agentDownloadSearch(search string, category model.DownloadCategory) (string, model.DownloadCategory) {
	for _, candidate := range []model.DownloadCategory{model.DownloadCategoryDataset, model.DownloadCategoryModel} {
		if category != "" && category != candidate {
			continue
		}
		name, ok := strings.CutPrefix(strings.Trim(strings.TrimSpace(search), "/"), modelDownloadBasePath(candidate)+"/")
		if ok && isValidModelName(name) {
			return name, candidate
		}
	}
	return search, category
}
