package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/governance/modeldataset"
	"github.com/raids-lab/crater/internal/pagination"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/utils"
)

const (
	defaultDownloadLogTailLines   int64 = 1000
	maxStoredDownloadLogBytes           = 64 * 1024
	maxCapturedReadmeBytes              = modeldataset.MaxStoredReadmeBytes
	readmeLogChunkCharacters            = 4096
	maxDownloadRevisionLength           = 128
	CategoryModel                       = "model"
	CategoryDataset                     = "dataset"
	modelDownloadModelsBasePath         = "public/Models"
	modelDownloadDatasetsBasePath       = "public/Datasets"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	Registers = append(Registers, NewModelDownloadMgr)
}

type ModelDownloadMgr struct {
	name           string
	crClient       kubernetes.Interface
	namespace      string
	quotaService   *service.ModelDownloadQuotaService
	configService  *service.ConfigService
	userBanService *service.UserBanService
}

func NewModelDownloadMgr(conf *RegisterConfig) Manager {
	return &ModelDownloadMgr{
		name:           "model-download",
		crClient:       conf.KubeClient,
		namespace:      config.GetConfig().Namespaces.Job,
		quotaService:   service.NewModelDownloadQuotaService(conf.ConfigService),
		configService:  conf.ConfigService,
		userBanService: conf.UserBanService,
	}
}

func (mgr *ModelDownloadMgr) GetName() string { return mgr.name }

func (mgr *ModelDownloadMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *ModelDownloadMgr) RegisterProtected(g *gin.RouterGroup) {
	g.POST("/models/download", mgr.CreateDownload)
	g.GET("/models/downloads", mgr.ListDownloads)
	g.GET("/models/downloads/summary", mgr.ListDownloadsSummary)
	g.GET("/models/downloads/:id", mgr.GetDownload)
	g.GET("/models/downloads/:id/logs", mgr.GetDownloadLogs)
	g.POST("/models/downloads/:id/retry", mgr.RetryDownload)
	g.POST("/models/downloads/:id/pause", mgr.PauseDownload)
	g.POST("/models/downloads/:id/resume", mgr.ResumeDownload)
	g.DELETE("/models/downloads/:id", mgr.DeleteDownload)
}

func (mgr *ModelDownloadMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("/models/downloads", mgr.ListDownloads)
	g.DELETE("/models/downloads/:id", mgr.AdminDeleteDownload)
}

// Request/Response types
type CreateDownloadReq struct {
	Name     string `json:"name" binding:"required"`
	Revision string `json:"revision"`
	Source   string `json:"source"`
	Category string `json:"category" binding:"required,oneof=model dataset"`
	// Token is an optional access token for gated/private repositories on the
	// source site. It is only forwarded to the download Job as an env var and is
	// never persisted on the (shared, deduplicated) download record.
	Token string `json:"token"`
}

type DownloadActionReq struct {
	Token string `json:"token"`
	// Revision is optional and only used by retry. A non-nil empty value means
	// "use the source default branch" while preserving the failed record's path.
	Revision *string `json:"revision"`
}

type ModelDownloadResp struct {
	ID              uint             `json:"id"`
	ResourceID      *uint            `json:"resourceId,omitempty"` // Linked resource, when available in a Ready download detail.
	Name            string           `json:"name"`
	Source          string           `json:"source"`
	Category        string           `json:"category"`
	Revision        string           `json:"revision"`
	Path            string           `json:"path"`
	SizeBytes       int64            `json:"sizeBytes"`
	DownloadedBytes int64            `json:"downloadedBytes"`
	DownloadSpeed   string           `json:"downloadSpeed"`
	Status          string           `json:"status"`
	Message         string           `json:"message"`
	JobName         string           `json:"jobName"`
	CreatorID       uint             `json:"creatorId"`
	ReferenceCount  int              `json:"referenceCount"` // Deprecated: use requesterCount.
	RequesterCount  int              `json:"requesterCount"`
	Requesters      []model.UserInfo `json:"requesters"`
	Relation        string           `json:"relation"`
	CreatedAt       time.Time        `json:"createdAt"`
	UpdatedAt       time.Time        `json:"updatedAt"`
	SourceUpdatedAt *time.Time       `json:"sourceUpdatedAt"`
	UserInfo        model.UserInfo   `json:"userInfo"`
	CanManage       bool             `json:"canManage"`
	CanDelete       bool             `json:"canDelete"`
	CanViewLogs     bool             `json:"canViewLogs"`
	SourceURL       string           `json:"sourceUrl"`
	DisplayName     string           `json:"displayName"`
	License         string           `json:"license"`
	Task            string           `json:"task"`
	Library         string           `json:"library"`
	ModelType       string           `json:"modelType"`
	ParameterCount  int64            `json:"parameterCount"`
	SourceCreatedAt *time.Time       `json:"sourceCreatedAt"`
	ClientInfo      *util.ClientInfo `json:"clientInfo"`
}

const (
	ModelDownloadRelationNone      = "none"
	ModelDownloadRelationCreator   = "creator"
	ModelDownloadRelationSubmitted = "submitted"
)

type ModelDownloadListResp struct {
	Page     int                 `json:"page,omitempty"`
	PageSize int                 `json:"page_size,omitempty"`
	Total    int64               `json:"total"`
	Items    []ModelDownloadResp `json:"items"`
	Summary  *map[string]int64   `json:"summary,omitempty"`
}

func bindDownloadAction(c *gin.Context) (DownloadActionReq, error) {
	var req DownloadActionReq
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		return req, bizerr.BadRequest.InvalidRequest.Wrap(err, "invalid download action request")
	}
	return req, nil
}

func (mgr *ModelDownloadMgr) requireDownloadCapability(c *gin.Context, category model.DownloadCategory) bool {
	capability := service.UserBanCapabilityModelDownload
	if category == model.DownloadCategoryDataset {
		capability = service.UserBanCapabilityDatasetDownload
	}
	return RequireUserBanCapability(c, mgr.userBanService, capability)
}

func downloadRequestsByUser(ctx context.Context, conn *query.Query, userID uint) query.IUserModelDownloadDo {
	q := conn.UserModelDownload
	return q.WithContext(ctx).Where(q.UserID.Eq(userID))
}

func downloadRelation(creatorID, userID uint, requested bool) string {
	switch {
	case creatorID == userID:
		return ModelDownloadRelationCreator
	case requested:
		return ModelDownloadRelationSubmitted
	default:
		return ModelDownloadRelationNone
	}
}

func canViewDownloadLogs(admin bool, relation string) bool {
	return admin ||
		relation == ModelDownloadRelationCreator || relation == ModelDownloadRelationSubmitted
}

func readDownloadLogRecord(ctx context.Context, id uint) (*model.ModelDownload, error) {
	q := query.ModelDownload
	return q.WithContext(ctx).Select(q.Status, q.UpdatedAt, q.Message, q.Logs, q.LogsSavedAt).Where(q.ID.Eq(id)).First()
}

func applyDownloadUserContext(
	ctx context.Context, conn *query.Query, responses []ModelDownloadResp, token util.JWTMessage,
) error {
	if len(responses) == 0 {
		return nil
	}
	ids := make([]uint, len(responses))
	for i := range responses {
		ids[i] = responses[i].ID
	}
	q := conn.UserModelDownload
	associations, err := q.WithContext(ctx).
		Preload(q.User).
		Where(q.ModelDownloadID.In(ids...)).
		Order(q.CreatedAt.Asc()).
		Find()
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "list download requesters failed")
	}
	applyDownloadRequesters(responses, associations, token)
	return nil
}

func applyDownloadRequesters(
	responses []ModelDownloadResp, associations []*model.UserModelDownload, token util.JWTMessage,
) {
	requestersByDownload := make(map[uint][]model.UserInfo, len(responses))
	requesterCountByDownload := make(map[uint]int, len(responses))
	requestedByCurrentUser := make(map[uint]struct{}, len(responses))
	for _, association := range associations {
		requesterCountByDownload[association.ModelDownloadID]++
		if association.UserID == token.UserID {
			requestedByCurrentUser[association.ModelDownloadID] = struct{}{}
		}
		if association.User.Name == "" {
			continue
		}
		nickname := association.User.Nickname
		if nickname == "" {
			nickname = association.User.Name
		}
		requestersByDownload[association.ModelDownloadID] = append(
			requestersByDownload[association.ModelDownloadID],
			model.UserInfo{Username: association.User.Name, Nickname: nickname},
		)
	}
	for i := range responses {
		response := &responses[i]
		response.RequesterCount = requesterCountByDownload[response.ID]
		response.ReferenceCount = response.RequesterCount
		response.Requesters = requestersByDownload[response.ID]
		if response.Requesters == nil {
			response.Requesters = []model.UserInfo{}
		}
		if _, requested := requestedByCurrentUser[response.ID]; requested && response.Relation != ModelDownloadRelationCreator {
			response.Relation = ModelDownloadRelationSubmitted
		}
		response.CanViewLogs = response.CanViewLogs || canViewDownloadLogs(token.RolePlatform == model.RoleAdmin, response.Relation)
	}
}

// CreateDownload godoc
//
// associateUserWithDownload 关联用户与下载记录
func (mgr *ModelDownloadMgr) associateUserWithDownload(
	c *gin.Context, txQ *query.Query, userID uint, downloadID uint,
) error {
	txQUserDownload := txQ.UserModelDownload
	txQModelDownload := txQ.ModelDownload

	userDownload, _ := txQUserDownload.WithContext(c).
		Where(txQUserDownload.UserID.Eq(userID), txQUserDownload.ModelDownloadID.Eq(downloadID)).First()
	if userDownload == nil {
		if err := txQUserDownload.WithContext(c).Create(&model.UserModelDownload{
			UserID: userID, ModelDownloadID: downloadID}); err != nil {
			return fmt.Errorf("create association failed: %w", err)
		}
		_, _ = txQModelDownload.WithContext(c).Where(txQModelDownload.ID.Eq(downloadID)).UpdateSimple(txQModelDownload.ReferenceCount.Add(1))
	}
	return nil
}

// findReadyOrOngoingDownload reuses the one shared public copy for a logical
// resource. It prefers Ready records, then an active record. The requested
// revision is only a preference: this product currently exposes one reusable
// revision for each name and category.
func (mgr *ModelDownloadMgr) findReadyOrOngoingDownload(
	c *gin.Context, txQ *query.Query,
	name string, category model.DownloadCategory, revision string,
) (*model.ModelDownload, error) {
	q := txQ.ModelDownload

	find := func(statuses []string, exactRevision bool) (*model.ModelDownload, error) {
		builder := q.WithContext(c).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(q.Name.Eq(name), q.Category.Eq(string(category)))
		if exactRevision {
			builder = builder.Where(q.Revision.Eq(revision))
		}
		return builder.Where(q.Status.In(statuses...)).First()
	}

	readyStatuses := []string{string(model.ModelDownloadStatusReady)}
	ongoingStatuses := []string{
		string(model.ModelDownloadStatusPending),
		string(model.ModelDownloadStatusDownloading),
		string(model.ModelDownloadStatusPaused),
	}
	for _, querySpec := range []struct {
		statuses      []string
		exactRevision bool
	}{
		{statuses: readyStatuses, exactRevision: true},
		{statuses: readyStatuses, exactRevision: false},
		{statuses: ongoingStatuses, exactRevision: true},
		{statuses: ongoingStatuses, exactRevision: false},
	} {
		download, err := find(querySpec.statuses, querySpec.exactRevision)
		if err == nil {
			return download, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "find reusable logical download")
		}
	}
	return nil, nil
}

func updateDownloadAndReleaseQuota(
	ctx context.Context, db *gorm.DB, download *model.ModelDownload, updates map[string]any,
) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.ModelDownload{}).
			Where("id = ? AND status = ? AND job_name = ?", download.ID, download.Status, download.JobName).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		return service.ReleaseModelDownloadQuotaReservation(ctx, tx, download.ID)
	})
}

// finishDownloadSubmission preserves state changes observed while the Job
// creation request was in flight and returns the current persisted response.
func finishDownloadSubmission(ctx context.Context, db *gorm.DB, download *model.ModelDownload) (*model.ModelDownload, error) {
	if err := db.WithContext(ctx).Model(&model.ModelDownload{}).
		Where("id = ? AND status = ? AND job_name = ?", download.ID, model.ModelDownloadStatusPending, download.JobName).
		Update("status", model.ModelDownloadStatusDownloading).Error; err != nil {
		return nil, err
	}
	var current model.ModelDownload
	if err := db.WithContext(ctx).First(&current, download.ID).Error; err != nil {
		return nil, err
	}
	return &current, nil
}

func pauseDownloadAndReleaseQuota(ctx context.Context, db *gorm.DB, download *model.ModelDownload) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.ModelDownload{}).
			Where("id = ? AND status = ? AND job_name = ?",
				download.ID, model.ModelDownloadStatusDownloading, download.JobName).
			Updates(map[string]any{
				"status":  model.ModelDownloadStatusPaused,
				"message": "Download paused by user",
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return bizerr.Conflict.ResourceStatusError.New("download state changed; only the current downloading task can be paused")
		}
		return service.ReleaseModelDownloadQuotaReservation(ctx, tx, download.ID)
	})
}

// restoreAndResetSoftDeletedDownload reuses Ready records and prepares all
// other restored records for a new submission while holding the row lock.
func (mgr *ModelDownloadMgr) restoreAndResetSoftDeletedDownload(
	c *gin.Context, txQ *query.Query,
	name string, source model.ModelSource, category model.DownloadCategory, revision string, username string,
) (*model.ModelDownload, error) {
	q := txQ.ModelDownload

	softDeletedDownload, err := q.WithContext(c).Unscoped().
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(q.Name.Eq(name), q.Source.Eq(string(source)),
			q.Category.Eq(string(category)), q.Revision.Eq(revision),
			q.DeletedAt.IsNotNull()).First()

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "find soft-deleted download")
	}

	updates := map[string]any{"deleted_at": nil}
	if shouldSubmitRestoredDownload(softDeletedDownload) {
		if err := mgr.requirePreviousDownloadStopped(c, softDeletedDownload); err != nil {
			return nil, err
		}
		softDeletedDownload.Status = model.ModelDownloadStatusPending
		softDeletedDownload.JobName = fmt.Sprintf("model-dl-%s-%s", username, uuid.New().String()[:8])
		softDeletedDownload.Message = ""
		updates["status"] = softDeletedDownload.Status
		updates["job_name"] = softDeletedDownload.JobName
		updates["message"] = softDeletedDownload.Message
	}
	if _, err := q.WithContext(c).Unscoped().Where(q.ID.Eq(softDeletedDownload.ID)).Updates(updates); err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "restore soft-deleted download")
	}
	softDeletedDownload.DeletedAt = gorm.DeletedAt{}
	return softDeletedDownload, nil
}

// resetFailedDownload 重置失败的下载记录
func (mgr *ModelDownloadMgr) resetFailedDownload(
	c *gin.Context, txQ *query.Query,
	name string, source model.ModelSource, category model.DownloadCategory, revision string, username string,
) (*model.ModelDownload, error) {
	q := txQ.ModelDownload

	failedDownload, _ := q.WithContext(c).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(q.Name.Eq(name), q.Source.Eq(string(source)),
			q.Category.Eq(string(category)), q.Revision.Eq(revision),
			q.Status.Eq(string(model.ModelDownloadStatusFailed))).First()

	if failedDownload == nil {
		return nil, nil
	}

	// 重置失败的记录
	newJobName := fmt.Sprintf("model-dl-%s-%s", username, uuid.New().String()[:8])
	updates := map[string]any{
		"status":   model.ModelDownloadStatusPending,
		"message":  "",
		"job_name": newJobName,
	}
	_, err := q.WithContext(c).Where(q.ID.Eq(failedDownload.ID)).Updates(updates)
	if err != nil {
		return nil, fmt.Errorf("update failed download failed: %w", err)
	}
	failedDownload.Status = model.ModelDownloadStatusPending
	failedDownload.JobName = newJobName

	return failedDownload, nil
}

// getOrCreateDownload 在事务中获取或创建下载任务
func (mgr *ModelDownloadMgr) getOrCreateDownload(
	c *gin.Context, db *query.Query, req *CreateDownloadReq, token util.JWTMessage,
	source model.ModelSource, category model.DownloadCategory, downloadPath, revision string,
) (*model.ModelDownload, bool, error) {
	var download *model.ModelDownload
	var isNewDownload bool

	err := db.Transaction(func(tx *query.Query) error {
		if err := lockModelDownloadIdentity(c, tx, req.Name, category); err != nil {
			return err
		}

		// 1. 查找已完成或正在进行的下载
		existing, err := mgr.findReadyOrOngoingDownload(
			c, tx, req.Name, category, revision,
		)
		if err != nil {
			return err
		}
		if existing != nil {
			if err := mgr.associateUserWithDownload(c, tx, token.UserID, existing.ID); err != nil {
				return err
			}
			download, isNewDownload = existing, false
			return nil
		}

		// 2. 查找并恢复软删除的记录
		restored, err := mgr.restoreAndResetSoftDeletedDownload(c, tx, req.Name, source, category, revision, token.Username)
		if err != nil {
			return err
		}
		if restored != nil {
			if err := mgr.associateUserWithDownload(c, tx, token.UserID, restored.ID); err != nil {
				return err
			}
			download, isNewDownload = restored, shouldSubmitRestoredDownload(restored)
			if isNewDownload {
				return mgr.quotaService.Reserve(
					c, tx.ModelDownload.WithContext(c).UnderlyingDB(), token.UserID,
					restored.ID, model.ModelDownloadSubmissionCreate,
				)
			}
			return nil
		}

		// 3. 重置失败的记录
		failed, err := mgr.resetFailedDownload(c, tx, req.Name, source, category, revision, token.Username)
		if err != nil {
			return err
		}
		if failed != nil {
			if err := mgr.associateUserWithDownload(c, tx, token.UserID, failed.ID); err != nil {
				return err
			}
			download, isNewDownload = failed, true
			return mgr.quotaService.Reserve(
				c, tx.ModelDownload.WithContext(c).UnderlyingDB(), token.UserID,
				failed.ID, model.ModelDownloadSubmissionCreate,
			)
		}

		// 4. 创建新的下载任务
		txQ := tx.ModelDownload
		txQUserDownload := tx.UserModelDownload
		userAgent := ""
		if c.Request != nil {
			userAgent = c.Request.UserAgent()
		}
		newDownload := &model.ModelDownload{
			Name: req.Name, Source: source, Category: category, Revision: revision, Path: downloadPath,
			Status: model.ModelDownloadStatusPending, JobName: fmt.Sprintf("model-dl-%s-%s", token.Username, uuid.New().String()[:8]),
			CreatorID: token.UserID, ReferenceCount: 1,
			ClientInfo: datatypes.JSON(util.EncodeClientInfo(util.ParseClientInfo(userAgent))),
		}
		if err := txQ.WithContext(c).Create(newDownload); err != nil {
			return fmt.Errorf("create download failed: %w", err)
		}
		if err := txQUserDownload.WithContext(c).Create(&model.UserModelDownload{
			UserID: token.UserID, ModelDownloadID: newDownload.ID}); err != nil {
			return fmt.Errorf("create association failed: %w", err)
		}
		download, isNewDownload = newDownload, true
		return mgr.quotaService.Reserve(
			c, tx.ModelDownload.WithContext(c).UnderlyingDB(), token.UserID,
			newDownload.ID, model.ModelDownloadSubmissionCreate,
		)
	})

	return download, isNewDownload, err
}

func shouldSubmitRestoredDownload(download *model.ModelDownload) bool {
	return download.Status != model.ModelDownloadStatusReady
}

// @Summary		创建或复用模型/数据集下载任务
// @Description	按 name + category 复用已有有效公共资源，响应可能返回不同的 source/revision 且不创建 Job；否则创建下载 Job 并异步处理源站错误。
// @Tags			ModelDownload
// @Accept			json
// @Produce		json
// @Security		Bearer
// @Param			data	body		CreateDownloadReq		true	"下载请求"
// @Success		200		{object}	resputil.Response[ModelDownloadResp]
// @Router			/v1/models/download [POST]
func (mgr *ModelDownloadMgr) CreateDownload(c *gin.Context) {
	req, source, category, valid := mgr.parseCreateDownloadRequest(c)
	if !valid {
		return
	}
	token := util.GetToken(c)

	// 生成安全的路径名
	safeName := sanitizeModelName(req.Name)

	// 根据category自动确定下载路径: public/Models/ 或 public/Datasets/
	basePath := modelDownloadBasePath(category)
	downloadPath := modelDownloadStoragePath(basePath, safeName)
	use, err := reclaim.BeginDownloadUse(c.Request.Context(), downloadPath)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	defer use.Release()

	// 在事务中获取或创建下载任务
	download, isNewDownload, err := mgr.getOrCreateDownload(
		c, query.Use(query.GetDB()), &req, token, source, category, downloadPath, req.Revision,
	)
	if err != nil {
		klog.Errorf("get or create download failed: %v", err)
		resputil.HandleError(c, err)
		return
	}

	// 如果是已存在的下载（Ready 或 Ongoing）
	if !isNewDownload {
		resp := convertDownloadToResp(download, token)
		resp.CanViewLogs = true
		if download.CreatorID != token.UserID {
			resp.Relation = ModelDownloadRelationSubmitted
		}
		c.JSON(http.StatusOK, gin.H{
			"code": resputil.OK,
			"data": resp,
			"msg":  reusedDownloadMessage(download, source, req.Revision),
		})
		return
	}

	// 提交 K8s Job
	if err := mgr.submitDownloadJob(c, download, token.Username, req.Token, true); err != nil {
		klog.Errorf("submit download job failed: %v", err)
		updates := map[string]any{
			"status":  model.ModelDownloadStatusFailed,
			"message": fmt.Sprintf("submit job failed: %v", err),
		}
		if rollbackErr := updateDownloadAndReleaseQuota(c, query.GetDB(), download, updates); rollbackErr != nil {
			klog.Errorf("release failed download quota reservation: %v", rollbackErr)
		}

		resputil.Error(c, "submit download job failed", resputil.NotSpecified)
		return
	}

	download, err = finishDownloadSubmission(c, query.GetDB(), download)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "read submitted download state failed"))
		return
	}

	resputil.Success(c, convertDownloadToResp(download, token))
}

func (mgr *ModelDownloadMgr) parseCreateDownloadRequest(
	c *gin.Context,
) (CreateDownloadReq, model.ModelSource, model.DownloadCategory, bool) {
	var req CreateDownloadReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid request body"))
		return CreateDownloadReq{}, "", "", false
	}
	if !isValidModelName(req.Name) {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("invalid model name format, expected: owner/model-name"))
		return CreateDownloadReq{}, "", "", false
	}

	source := model.ModelSourceModelScope
	if req.Source != "" {
		source = model.ModelSource(req.Source)
	}
	if source != model.ModelSourceModelScope && source != model.ModelSourceHuggingFace {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("source must be modelscope or huggingface"))
		return CreateDownloadReq{}, "", "", false
	}
	if len(req.Revision) > maxDownloadRevisionLength {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("revision must not exceed 128 characters"))
		return CreateDownloadReq{}, "", "", false
	}

	category := model.DownloadCategory(req.Category)
	if !mgr.requireDownloadCapability(c, category) {
		return CreateDownloadReq{}, "", "", false
	}
	return req, source, category, true
}

func reusedDownloadMessage(
	download *model.ModelDownload, requestedSource model.ModelSource, requestedRevision string,
) string {
	revisionNote := ""
	if download.Revision != requestedRevision {
		revisionNote = fmt.Sprintf(" The shared revision is %q.", download.Revision)
	}
	if download.Status == model.ModelDownloadStatusReady {
		if download.Source == requestedSource {
			return fmt.Sprintf("Resource is already available at: %s.%s", download.Path, revisionNote)
		}
		return fmt.Sprintf(
			"Resource is already available from %s at %s; reusing it instead of downloading from %s.%s",
			download.Source, download.Path, requestedSource, revisionNote,
		)
	}

	if download.Source == requestedSource {
		return "Resource is already being downloaded; your request has been recorded." + revisionNote
	}
	return fmt.Sprintf(
		"Resource is already being downloaded from %s; reusing that download instead of starting one from %s.%s",
		download.Source, requestedSource, revisionNote,
	)
}

// downloadStatusSummary returns record counts grouped by status, optionally
// scoped to a category.
func downloadStatusSummary(ctx context.Context, conn *query.Query, category string) (map[string]int64, error) {
	q := conn.ModelDownload
	builder := q.WithContext(ctx)
	if category == CategoryModel || category == CategoryDataset {
		builder = builder.Where(q.Category.Eq(category))
	}

	var rows []struct {
		Status string `json:"status"`
		Count  int64  `json:"count"`
	}
	if err := builder.Select(q.Status, q.ID.Count().As("count")).Group(q.Status).Scan(&rows); err != nil {
		return nil, err
	}

	summary := make(map[string]int64, len(rows))
	for _, row := range rows {
		summary[row.Status] = row.Count
	}
	return summary, nil
}

// GetDownload godoc
//
//	@Summary		获取单个模型下载任务详情
//	@Description	根据 ID 获取模型下载任务详情，已完成任务包含实际关联资源的 resourceId（资源存在时）
//	@Tags			ModelDownload
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"下载任务ID"
//	@Success		200	{object}	resputil.Response[ModelDownloadResp]
//	@Router			/v1/models/downloads/{id} [GET]
func (mgr *ModelDownloadMgr) GetDownload(c *gin.Context) {
	var req struct {
		ID uint `uri:"id" binding:"required"`
	}
	token := util.GetToken(c)

	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid download id"))
		return
	}
	// 下载记录对所有登录用户可见
	q := query.ModelDownload
	download, err := q.WithContext(c).
		Preload(q.Creator).
		Where(q.ID.Eq(req.ID)).
		First()
	if err != nil {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found"))
		return
	}

	resp := convertDownloadToResp(download, token)
	responses := []ModelDownloadResp{resp}
	if err := applyDownloadUserContext(c.Request.Context(), query.Q, responses, token); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resp = responses[0]
	resp.ResourceID, err = mgr.findDownloadResourceID(c, query.Q, download)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "get linked download resource failed"))
		return
	}

	resputil.Success(c, resp)
}

// findDownloadResourceID uses the same storage-path/type identity as resource
// publication. Resolving it on read also covers existing downloads and avoids
// returning a stale link after the resource is deleted or renamed.
func (mgr *ModelDownloadMgr) findDownloadResourceID(
	ctx context.Context, db *query.Query, download *model.ModelDownload,
) (*uint, error) {
	if download.Status != model.ModelDownloadStatusReady || download.Path == "" {
		return nil, nil
	}
	q := db.Dataset
	linkedDataset, err := q.WithContext(ctx).Select(q.ID).
		Where(q.URL.Eq(mgr.convertToPhysicalPath(download.Path)), q.Type.Eq(string(download.Category))).
		First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &linkedDataset.ID, nil
}

// requireManagePermission allows only the creator or a platform administrator
// to mutate a download task.
func (mgr *ModelDownloadMgr) requireManagePermission(c *gin.Context, downloadID uint) (*model.ModelDownload, error) {
	q := query.ModelDownload
	download, err := q.WithContext(c).Where(q.ID.Eq(downloadID)).First()
	if err != nil {
		return nil, bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found")
	}

	token := util.GetToken(c)
	if download.CreatorID != token.UserID && token.RolePlatform != model.RoleAdmin {
		return nil, bizerr.Forbidden.PermissionDenied.New("only the creator or a platform administrator can manage this download")
	}
	return download, nil
}

// RetryDownload godoc
//
//	@Summary		重试失败的下载任务
//	@Description	重新提交失败的模型下载任务
//	@Tags			ModelDownload
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"下载任务ID"
//	@Param			data	body		DownloadActionReq	false	"可选的临时访问令牌和重试版本"
//	@Success		200	{object}	resputil.Response[ModelDownloadResp]
//	@Router			/v1/models/downloads/{id}/retry [POST]
func (mgr *ModelDownloadMgr) RetryDownload(c *gin.Context) {
	var req struct {
		ID uint `uri:"id" binding:"required"`
	}
	token := util.GetToken(c)

	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid download id"))
		return
	}
	action, err := bindDownloadAction(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	if err := normalizeRetryRevision(&action); err != nil {
		resputil.HandleError(c, err)
		return
	}

	existingDownload, err := mgr.requireManagePermission(c, req.ID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	if !mgr.requireDownloadCapability(c, existingDownload.Category) {
		return
	}
	use, err := reclaim.BeginDownloadUse(c.Request.Context(), existingDownload.Path)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	defer use.Release()

	download, err := mgr.prepareRetryDownload(c, req.ID, token, action.Revision)

	if err != nil {
		klog.Errorf("retry download transaction failed: %v", err)
		resputil.HandleError(c, err)
		return
	}
	// 事务成功后提交 Job
	if err := mgr.submitDownloadJob(c, download, token.Username, action.Token, true); err != nil {
		klog.Errorf("submit download job failed: %v", err)
		// 回滚状态
		updates := map[string]any{
			"status":  model.ModelDownloadStatusFailed,
			"message": fmt.Sprintf("submit job failed: %v", err),
		}
		if rollbackErr := updateDownloadAndReleaseQuota(c, query.GetDB(), download, updates); rollbackErr != nil {
			klog.Errorf("release failed retry quota reservation: %v", rollbackErr)
		}
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "submit download job failed"))
		return
	}

	download, err = finishDownloadSubmission(c, query.GetDB(), download)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "read retried download state failed"))
		return
	}

	resputil.Success(c, convertDownloadToResp(download, token))
}

func normalizeRetryRevision(action *DownloadActionReq) error {
	if action.Revision == nil {
		return nil
	}
	revision := strings.TrimSpace(*action.Revision)
	if len(revision) > maxDownloadRevisionLength {
		return bizerr.BadRequest.ParameterError.New("revision must not exceed 128 characters")
	}
	action.Revision = &revision
	return nil
}

// prepareRetryDownload updates the failed record under a row lock. Correcting
// the revision deliberately does not rewrite Path: the source SDK receives the
// same local directory and can validate/reuse files from the failed attempt.
func (mgr *ModelDownloadMgr) prepareRetryDownload(
	c *gin.Context, downloadID uint, token util.JWTMessage, revision *string,
) (*model.ModelDownload, error) {
	db := query.Use(query.GetDB())
	var download *model.ModelDownload
	err := db.Transaction(func(tx *query.Query) error {
		txQ := tx.ModelDownload
		identity, err := txQ.WithContext(c).Where(txQ.ID.Eq(downloadID)).First()
		if err != nil {
			return bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found")
		}
		if err := lockModelDownloadIdentity(c, tx, identity.Name, identity.Category); err != nil {
			return err
		}

		d, err := txQ.WithContext(c).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(txQ.ID.Eq(downloadID)).
			First()
		if err != nil {
			return bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found")
		}
		if d.Status != model.ModelDownloadStatusFailed {
			return bizerr.Conflict.ResourceStatusError.New(
				fmt.Sprintf("only failed downloads can be retried, current status: %s", d.Status),
			)
		}
		if err := checkLogicalDownloadConflict(c, tx, d); err != nil {
			return err
		}
		if err := checkRetryRevisionConflict(c, tx, d, revision); err != nil {
			return err
		}
		if err := mgr.quotaService.Reserve(
			c, tx.ModelDownload.WithContext(c).UnderlyingDB(), token.UserID,
			d.ID, model.ModelDownloadSubmissionRetry,
		); err != nil {
			return err
		}
		if err := mgr.associateUserWithDownload(c, tx, token.UserID, d.ID); err != nil {
			return err
		}

		newJobName := fmt.Sprintf("model-dl-%s-%s", token.Username, uuid.New().String()[:8])
		updates := map[string]any{
			"status": model.ModelDownloadStatusPending, "message": "", "job_name": newJobName,
		}
		if revision != nil {
			updates["revision"] = *revision
		}
		if _, err = txQ.WithContext(c).Where(txQ.ID.Eq(d.ID)).Updates(updates); err != nil {
			return retryUpdateError(err)
		}

		d.Status, d.JobName, d.Message = model.ModelDownloadStatusPending, newJobName, ""
		if revision != nil {
			d.Revision = *revision
		}
		download = d
		return nil
	})
	return download, err
}

func checkLogicalDownloadConflict(
	c *gin.Context, txQ *query.Query, download *model.ModelDownload,
) error {
	q := txQ.ModelDownload
	conflict, err := q.WithContext(c).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(q.ID.Neq(download.ID), q.Name.Eq(download.Name),
			q.Category.Eq(string(download.Category)), q.Status.In(
				string(model.ModelDownloadStatusReady),
				string(model.ModelDownloadStatusPending),
				string(model.ModelDownloadStatusDownloading),
				string(model.ModelDownloadStatusPaused),
			)).
		First()
	if err == nil && conflict != nil {
		return bizerr.Conflict.ResourceStatusError.New(
			"another active or ready download already uses this model or dataset; reuse it instead of starting this record",
		)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return bizerr.Internal.DatabaseError.Wrap(err, "check logical download conflict")
	}
	return nil
}

func checkRetryRevisionConflict(
	c *gin.Context, txQ *query.Query, download *model.ModelDownload, revision *string,
) error {
	if revision == nil || *revision == download.Revision {
		return nil
	}
	conflict, err := txQ.ModelDownload.WithContext(c).Unscoped().
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where(txQ.ModelDownload.ID.Neq(download.ID), txQ.ModelDownload.Name.Eq(download.Name),
			txQ.ModelDownload.Source.Eq(string(download.Source)),
			txQ.ModelDownload.Category.Eq(string(download.Category)),
			txQ.ModelDownload.Revision.Eq(*revision)).
		First()
	if err == nil && conflict != nil {
		return bizerr.Conflict.ResourceStatusError.New("download with requested revision already exists")
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return bizerr.Internal.DatabaseError.Wrap(err, "check retry revision conflict")
	}
	return nil
}

func retryUpdateError(err error) error {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return bizerr.Conflict.ResourceStatusError.New("download with requested revision already exists")
	}
	var sqlStateError interface{ SQLState() string }
	if errors.As(err, &sqlStateError) && sqlStateError.SQLState() == "23505" {
		return bizerr.Conflict.ResourceStatusError.New("download with requested revision already exists")
	}
	return bizerr.Internal.DatabaseError.Wrap(err, "update download record failed")
}

// DeleteDownload godoc
//
//	@Summary		删除模型下载任务
//	@Description	删除下载任务记录(仅平台管理员),已下载的文件保留在存储中
//	@Tags			ModelDownload
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"下载任务ID"
//	@Success		200	{object}	resputil.Response[string]
//	@Router			/v1/models/downloads/{id} [DELETE]
func (mgr *ModelDownloadMgr) DeleteDownload(c *gin.Context) {
	token := util.GetToken(c)
	if !canDeleteDownload(token) {
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("only a platform administrator can delete download records"))
		return
	}
	var req struct {
		ID uint `uri:"id" binding:"required"`
	}

	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid download id"))
		return
	}
	q := query.ModelDownload
	download, err := q.WithContext(c).Where(q.ID.Eq(req.ID)).First()
	if err != nil {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found"))
		return
	}

	// Capture the latest logs and stop an active Job before deleting its record.
	if download.JobName != "" &&
		(download.Status == model.ModelDownloadStatusDownloading || download.Status == model.ModelDownloadStatusPending) {
		mgr.captureJobLogsToRecord(c, download)
		if err := mgr.deleteDownloadJob(c, download.JobName); err != nil {
			resputil.HandleError(c, err)
			return
		}
	}

	if err := mgr.deleteDownloadRecord(c, req.ID); err != nil {
		resputil.HandleError(c, err)
		return
	}

	klog.Infof("Download record %d deleted, files preserved at: %s", req.ID, download.Path)
	resputil.Success(c, "deleted successfully")
}

func canDeleteDownload(token util.JWTMessage) bool {
	return token.RolePlatform == model.RoleAdmin
}

// PauseDownload godoc
//
//	@Summary		暂停下载任务
//	@Description	暂停正在进行的模型下载任务
//	@Tags			ModelDownload
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"下载任务ID"
//	@Success		200	{object}	resputil.Response[ModelDownloadResp]
//	@Router			/v1/models/downloads/{id}/pause [POST]
func (mgr *ModelDownloadMgr) PauseDownload(c *gin.Context) {
	var req struct {
		ID uint `uri:"id" binding:"required"`
	}
	token := util.GetToken(c)

	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid download id"))
		return
	}
	download, err := mgr.requireManagePermission(c, req.ID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}

	if download.Status != model.ModelDownloadStatusDownloading {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("only downloading tasks can be paused"))
		return
	}

	// Persist the user's pause intent before deleting the Job. Kubernetes deletion
	// is asynchronous, so the reconciler must be able to observe Paused before it
	// handles the Job deletion event.
	mgr.captureJobLogsToRecord(c, download)
	if err := pauseDownloadAndReleaseQuota(c, query.GetDB(), download); err != nil {
		if errors.Is(err, bizerr.Conflict.Base) {
			resputil.HandleError(c, err)
			return
		}
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "update paused download failed"))
		return
	}

	download.Status = model.ModelDownloadStatusPaused
	download.Message = "Download paused by user"
	if err := mgr.deleteDownloadJob(c, download.JobName); err != nil {
		// Paused is the durable desired state. Keep it instead of rolling back to
		// Downloading; the reconciler will retry the idempotent Job cleanup.
		klog.Warningf("download %d was paused but Job %q cleanup failed: %v", download.ID, download.JobName, err)
	}

	resputil.Success(c, convertDownloadToResp(download, token))
}

// ResumeDownload godoc
//
//	@Summary		恢复下载任务
//	@Description	恢复已暂停的模型下载任务
//	@Tags			ModelDownload
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"下载任务ID"
//	@Param			data	body		DownloadActionReq	false	"可选的临时访问令牌"
//	@Success		200	{object}	resputil.Response[ModelDownloadResp]
//	@Router			/v1/models/downloads/{id}/resume [POST]
func (mgr *ModelDownloadMgr) ResumeDownload(c *gin.Context) {
	var req struct {
		ID uint `uri:"id" binding:"required"`
	}
	token := util.GetToken(c)

	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid download id"))
		return
	}
	action, err := bindDownloadAction(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}

	download, err := mgr.requireManagePermission(c, req.ID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	if !mgr.requireDownloadCapability(c, download.Category) {
		return
	}

	use, err := reclaim.BeginDownloadUse(c.Request.Context(), download.Path)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	defer use.Release()
	download, err = mgr.prepareResumeDownload(c, query.Use(query.GetDB()), download.ID, token)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}

	// 提交新 Job (会从已下载的部分继续)
	if err := mgr.submitDownloadJob(c, download, token.Username, action.Token, false); err != nil {
		klog.Errorf("submit download job failed: %v", err)
		// 回滚状态
		rollbackUpdates := map[string]any{
			"status":  model.ModelDownloadStatusPaused,
			"message": fmt.Sprintf("resume failed: %v", err),
		}
		if rollbackErr := updateDownloadAndReleaseQuota(c, query.GetDB(), download, rollbackUpdates); rollbackErr != nil {
			klog.Errorf("release failed resume quota reservation: %v", rollbackErr)
		}
		resputil.HandleError(c, bizerr.Internal.K8sServiceError.Wrap(err, "submit download job failed"))
		return
	}

	download, err = finishDownloadSubmission(c, query.GetDB(), download)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "read resumed download state failed"))
		return
	}

	resputil.Success(c, convertDownloadToResp(download, token))
}

// prepareResumeDownload serializes resume with create and retry for the same
// logical resource before reserving quota or changing the paused record.
func (mgr *ModelDownloadMgr) prepareResumeDownload(
	c *gin.Context, db *query.Query, downloadID uint, token util.JWTMessage,
) (*model.ModelDownload, error) {
	var download *model.ModelDownload
	err := db.Transaction(func(tx *query.Query) error {
		txQ := tx.ModelDownload
		identity, err := txQ.WithContext(c).Where(txQ.ID.Eq(downloadID)).First()
		if err != nil {
			return bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found")
		}
		if err := lockModelDownloadIdentity(c, tx, identity.Name, identity.Category); err != nil {
			return err
		}

		locked, err := txQ.WithContext(c).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(txQ.ID.Eq(downloadID)).
			First()
		if err != nil {
			return bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found")
		}
		if locked.Status != model.ModelDownloadStatusPaused {
			return bizerr.Conflict.ResourceStatusError.New("only paused tasks can be resumed")
		}
		if err := checkLogicalDownloadConflict(c, tx, locked); err != nil {
			return err
		}
		if err := mgr.requirePreviousDownloadStopped(c, locked); err != nil {
			return err
		}
		if err := mgr.quotaService.Reserve(
			c, txQ.WithContext(c).UnderlyingDB(), token.UserID,
			locked.ID, model.ModelDownloadSubmissionResume,
		); err != nil {
			return err
		}

		newJobName := fmt.Sprintf("model-dl-%s-%s", token.Username, uuid.New().String()[:8])
		if _, err := txQ.WithContext(c).Where(txQ.ID.Eq(locked.ID)).Updates(map[string]any{
			"status":   model.ModelDownloadStatusPending,
			"message":  "",
			"job_name": newJobName,
		}); err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "update resumed download")
		}
		locked.Status = model.ModelDownloadStatusPending
		locked.JobName = newJobName
		locked.Message = ""
		download = locked
		return nil
	})
	return download, err
}

// Wait for the old downloader before starting a new writer in the same
// directory. A failed attempt may retain a finished Job for diagnostics.
func (mgr *ModelDownloadMgr) requirePreviousDownloadStopped(ctx context.Context, download *model.ModelDownload) error {
	jobName := download.JobName
	if jobName == "" {
		return nil
	}
	const stoppingMessage = "previous download is still stopping; retry shortly"
	job, err := mgr.crClient.BatchV1().Jobs(mgr.namespace).Get(ctx, jobName, metav1.GetOptions{})
	if err == nil {
		finished := slices.ContainsFunc(job.Status.Conditions, func(condition batchv1.JobCondition) bool {
			return condition.Status == corev1.ConditionTrue &&
				(condition.Type == batchv1.JobFailed || condition.Type == batchv1.JobComplete)
		})
		if download.Status != model.ModelDownloadStatusFailed || !finished {
			return bizerr.Conflict.ResourceStatusError.New(stoppingMessage)
		}
	} else if !k8serrors.IsNotFound(err) {
		return bizerr.Internal.K8sServiceError.Wrap(err, "check previous download Job")
	}
	pods, err := mgr.crClient.CoreV1().Pods(mgr.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "job-name=" + jobName,
	})
	if err != nil {
		return bizerr.Internal.K8sServiceError.Wrap(err, "check previous download Pods")
	}
	for i := range pods.Items {
		phase := pods.Items[i].Status.Phase
		if phase != corev1.PodSucceeded && phase != corev1.PodFailed {
			return bizerr.Conflict.ResourceStatusError.New(stoppingMessage)
		}
	}
	return nil
}

// AdminDeleteDownload godoc
//
//	@Summary		管理员删除模型下载任务
//	@Description	管理员删除任意用户的模型下载任务
//	@Tags			ModelDownload
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"下载任务ID"
//	@Success		200	{object}	resputil.Response[string]
//	@Router			/v1/admin/models/downloads/{id} [DELETE]
func (mgr *ModelDownloadMgr) AdminDeleteDownload(c *gin.Context) {
	var req struct {
		ID uint `uri:"id" binding:"required"`
	}

	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid download id"))
		return
	}

	q := query.ModelDownload
	download, err := q.WithContext(c).Where(q.ID.Eq(req.ID)).First()
	if err != nil {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found"))
		return
	}
	if download.JobName != "" &&
		(download.Status == model.ModelDownloadStatusDownloading || download.Status == model.ModelDownloadStatusPending) {
		mgr.captureJobLogsToRecord(c, download)
		if err := mgr.deleteDownloadJob(c, download.JobName); err != nil {
			resputil.HandleError(c, err)
			return
		}
	}
	if err := mgr.deleteDownloadRecord(c, req.ID); err != nil {
		resputil.HandleError(c, err)
		return
	}

	resputil.Success(c, "deleted successfully")
}

// downloadJobBackoffLimit lets the Job retry transient failures (network blips)
// a couple of times before being marked Failed.
const downloadJobBackoffLimit int32 = 2

const (
	defaultModelDownloaderImage = "ghcr.io/raids-lab/crater-model-downloader:v1.0.0"
	huggingFaceHubVersion       = "1.23.0"
	modelScopeVersion           = "1.38.1"
	modelScopeHubVersion        = "0.1.7"
)

func (mgr *ModelDownloadMgr) submitDownloadJob(
	c *gin.Context, download *model.ModelDownload, username, accessToken string, clearOutput bool,
) error {
	if err := validateDownloadStoragePath(download); err != nil {
		return err
	}
	podAnnotations, err := service.ModelDownloadPodBandwidthAnnotations(
		c.Request.Context(), mgr.configService, mgr.crClient,
	)
	if err != nil {
		return err
	}
	physicalPath := mgr.convertToPhysicalPath(download.Path)
	subPath := filepath.Dir(physicalPath)
	modelDirName := filepath.Base(physicalPath)

	downloadCmd := mgr.buildDownloadCommand(download, modelDirName, clearOutput)
	memRequest, memLimit := mgr.memoryForModel(download.Name)
	backoffLimit := downloadJobBackoffLimit

	// 创建 Job
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      download.JobName,
			Namespace: mgr.namespace,
			Labels: map[string]string{
				"app":               "model-download",
				"model-download-id": fmt.Sprintf("%d", download.ID),
				"user":              username,
			},
		},
		Spec: batchv1.JobSpec{
			TTLSecondsAfterFinished: ptr.To(utils.SevenDaySeconds),
			BackoffLimit:            &backoffLimit,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app":               "model-download",
						"model-download-id": fmt.Sprintf("%d", download.ID),
					},
					Annotations: podAnnotations,
				},
				Spec: corev1.PodSpec{
					RestartPolicy:    corev1.RestartPolicyNever,
					ImagePullSecrets: downloadImagePullSecrets(config.GetConfig().Secrets.ImagePullSecretName),
					Containers: []corev1.Container{
						{
							Name:    "downloader",
							Image:   mgr.getDownloadImage(download.Source),
							Command: []string{"/bin/bash", "-c"},
							Args:    []string{downloadCmd},
							Env:     downloadJobEnv(download.Source, accessToken),
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("1"),
									corev1.ResourceMemory: memRequest,
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("3"),
									corev1.ResourceMemory: memLimit,
								},
							},
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "crater-storage",
									MountPath: "/data",
									SubPath:   subPath,
								},
							},
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "crater-storage",
							VolumeSource: corev1.VolumeSource{
								PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
									ClaimName: config.GetConfig().Storage.PVC.ReadWriteMany,
								},
							},
						},
					},
				},
			},
		},
	}

	// Invalidate history before a fresh Job can remove its backing files.
	if clearOutput {
		if err := invalidateSoftDeletedDownloadsForCleanup(c, query.GetDB(), download); err != nil {
			return err
		}
	}

	// 提交 Job 到集群
	_, err = mgr.crClient.BatchV1().Jobs(mgr.namespace).Create(c, job, metav1.CreateOptions{})
	return err
}

// downloadImagePullSecrets keeps the public-image path credential-free while
// allowing deployments to use a private, internally mirrored downloader image.
// The secret itself remains an administrator-owned deployment setting; download
// requests never accept or persist registry credentials.
func downloadImagePullSecrets(secretName string) []corev1.LocalObjectReference {
	if secretName == "" {
		return nil
	}
	return []corev1.LocalObjectReference{{Name: secretName}}
}

// downloadTokenEnv injects the access token for the given source as the env var
// the corresponding SDK expects, when a token is provided.
func downloadTokenEnv(source model.ModelSource, accessToken string) []corev1.EnvVar {
	if accessToken == "" {
		return nil
	}
	switch source {
	case model.ModelSourceHuggingFace:
		return []corev1.EnvVar{
			{Name: "HF_TOKEN", Value: accessToken},
			{Name: "HUGGING_FACE_HUB_TOKEN", Value: accessToken},
		}
	case model.ModelSourceModelScope:
		return []corev1.EnvVar{{Name: "MODELSCOPE_API_TOKEN", Value: accessToken}}
	default:
		return nil
	}
}

// downloadJobEnv reuses the administrator-configured cluster egress proxy for
// Hugging Face downloads. Hub file responses can redirect to separate hf.co
// CDN hosts even when HF_ENDPOINT points at a mirror.
func downloadJobEnv(source model.ModelSource, accessToken string) []corev1.EnvVar {
	env := downloadTokenEnv(source, accessToken)
	if source != model.ModelSourceHuggingFace {
		return env
	}

	cfg := config.GetConfig()
	proxy := cfg.Registry.BuildTools.ProxyConfig
	return append(env, huggingFaceDownloadEnv(
		cfg.HuggingFaceDownloadEndpoint(), proxy.HTTPSProxy, proxy.HTTPProxy, proxy.NoProxy,
	)...)
}

// Parameter-count thresholds (in billions) used to size download job memory.
const (
	paramThresholdHuge   = 70
	paramThresholdLarge  = 30
	paramThresholdMedium = 13
)

// memoryForModel returns request/limit memory sized by hints in the model name.
// Larger parameter counts need more RAM to stage shards before flushing to disk.
func (mgr *ModelDownloadMgr) memoryForModel(name string) (request, limit resource.Quantity) {
	lower := strings.ToLower(name)
	billions := parseParamBillions(lower)
	switch {
	case billions >= paramThresholdHuge:
		return resource.MustParse("4Gi"), resource.MustParse("24Gi")
	case billions >= paramThresholdLarge:
		return resource.MustParse("4Gi"), resource.MustParse("16Gi")
	case billions >= paramThresholdMedium:
		return resource.MustParse("2Gi"), resource.MustParse("12Gi")
	default:
		return resource.MustParse("2Gi"), resource.MustParse("6Gi")
	}
}

// parseParamBillions extracts a parameter count in billions from a model name
// such as "Qwen/Qwen2.5-7B" or "meta-llama/Llama-3.2-70b". Returns 0 if unknown.
func parseParamBillions(lowerName string) float64 {
	matches := paramSizePattern.FindAllStringSubmatch(lowerName, -1)
	var maxB float64
	for _, m := range matches {
		v, err := strconv.ParseFloat(m[1], 64)
		if err == nil && v > maxB {
			maxB = v
		}
	}
	return maxB
}

var paramSizePattern = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*b\b`)

func (mgr *ModelDownloadMgr) getDownloadImage(_ model.ModelSource) string {
	// 优先使用配置文件中的镜像
	if img := config.GetConfig().ModelDownload.Image; img != "" {
		return img
	}
	// The public default is reproducible and can be mirrored or overridden by each deployment.
	return defaultModelDownloaderImage
}

func (mgr *ModelDownloadMgr) buildDownloadCommand(
	download *model.ModelDownload, modelDirName string, clearOutput bool,
) string {
	var installCmd, preflightCmd, downloadCommand, totalProbeCmd, metadataCmd string
	prepareOutputCmd := `mkdir -p "$OUT_DIR"`
	if clearOutput {
		prepareOutputCmd = `# Historical Ready records were invalidated before this cleanup Job was submitted.
# Remove leftovers from a failed attempt so files from different sources cannot be mixed.
rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR"`
	}
	if download.Source == model.ModelSourceHuggingFace {
		// The official downloader image pins the Hub client version because the mirror
		// pagination workaround below intentionally targets that verified API surface.
		// Internal registries may mirror the image, but must preserve its contents.
		installCmd = fmt.Sprintf(
			`python - << 'PY'
import sys

try:
    import huggingface_hub
except ImportError as error:
    print(
        "[ERROR] huggingface_hub is missing; use crater-model-downloader:v1.0.0 or an exact mirror of it",
        file=sys.stderr,
        flush=True,
    )
    raise SystemExit(20) from error

expected = %q
actual = huggingface_hub.__version__
print("[TOOLS] huggingface_hub=" + actual, flush=True)
if actual != expected:
    print(
        "[ERROR] unsupported huggingface_hub version: expected {}, got {}; "
        "use crater-model-downloader:v1.0.0 or an exact mirror of it".format(expected, actual),
        file=sys.stderr,
        flush=True,
    )
    raise SystemExit(20)
PY`,
			huggingFaceHubVersion,
		)

		// 2. 用 Python API snapshot_download，而不是 huggingface-cli
		// 根据类别设置 repo_type
		var repoType string
		if download.Category == model.DownloadCategoryDataset {
			repoType = "dataset"
		} else {
			repoType = "model"
		}

		downloadCommand = fmt.Sprintf(`
python - << 'PY'
import os
import httpx
from huggingface_hub import set_client_factory, snapshot_download

%s

repo_id = %q
revision = %q
repo_type = %q

# huggingface_hub 1.x uses a custom httpx transport. Configure its supported
# client factory explicitly so restricted clusters reliably use their egress
# proxy for redirected CDN downloads while keeping TLS verification enabled.
# trust_env also preserves the administrator's NO_PROXY bypass list.
proxy = os.environ.get("HTTPS_PROXY") or os.environ.get("HTTP_PROXY")
if proxy:
    print("[NETWORK] using configured egress proxy", flush=True)

# Some mirrors return an absolute rel="next" Link URL pointing to huggingface.co.
# Rewrite those next-page requests so pagination stays on the configured mirror
# for repositories containing more than 1,000 entries.
mirror = os.environ.get("HF_ENDPOINT", "https://huggingface.co").rstrip("/")
upstream = "https://huggingface.co"
if proxy or mirror != upstream:
    set_client_factory(
        lambda: HuggingFaceMetadataClient(follow_redirects=True, trust_env=True)
    )
if mirror != upstream:
    try:
        from huggingface_hub.utils import _pagination
        original_get_next_page = _pagination._get_next_page
    except (ImportError, AttributeError) as error:
        raise RuntimeError(
            "crater-model-downloader:v1.0.0 requires the pagination API from "
            "huggingface_hub==1.23.0; rebuild or re-mirror the official downloader image"
        ) from error

    def get_next_page_via_configured_endpoint(response):
        url = original_get_next_page(response)
        if url and url.startswith(upstream + "/"):
            print("[PAGINATION] rewriting next-page URL to configured Hugging Face endpoint", flush=True)
            return mirror + url[len(upstream):]
        return url

    _pagination._get_next_page = get_next_page_via_configured_endpoint

kwargs = {
    "repo_id": repo_id,
    "repo_type": repo_type,
    "local_dir": os.environ["OUT_DIR"],
}
if revision:
    kwargs["revision"] = revision

snapshot_download(**kwargs)
PY
`, huggingFaceHTTPClientScript, download.Name, download.Revision, repoType)

		// Best-effort total-size probe so the UI can render a real progress bar.
		// Runs inside `|| true` so a probe failure never fails the download job.
		totalProbeCmd = fmt.Sprintf(`
echo "Probing repository total size..."
python - << 'PY' || true
try:
    from huggingface_hub import HfApi
    info = HfApi().repo_info(%q, repo_type=%q, revision=%q or None, files_metadata=True)
    total = sum((s.size or 0) for s in (info.siblings or []))
    if total > 0:
        print(f"[TOTAL] size_bytes={total}", flush=True)
except Exception:
    pass
PY
`, download.Name, repoType, download.Revision)

		metadataCmd = fmt.Sprintf(`
echo "Reading repository metadata..."
python - << 'PY' || true
import json
import os
import urllib.error
import urllib.parse
import urllib.request
from huggingface_hub import HfApi

info = HfApi().repo_info(%q, repo_type=%q, revision=%q or None)
updated_at = getattr(info, "last_modified", None) or getattr(info, "lastModified", None)
created_at = getattr(info, "created_at", None) or getattr(info, "createdAt", None)
card_data = getattr(info, "card_data", None) or getattr(info, "cardData", None) or {}
config = getattr(info, "config", None) or {}
safetensors = getattr(info, "safetensors", None) or {}
license_name = card_data.get("license", "") if isinstance(card_data, dict) else getattr(card_data, "license", "")
model_type = config.get("model_type", "") if isinstance(config, dict) else getattr(config, "model_type", "")
parameter_count = safetensors.get("total", 0) if isinstance(safetensors, dict) else getattr(safetensors, "total", 0)
owner = %q.split("/", 1)[0]
avatar_url = ""
for owner_type in ("organizations", "users"):
    endpoint = "{}/api/{}/{}/overview".format(
        os.environ.get("HF_ENDPOINT", "https://huggingface.co").rstrip("/"),
        owner_type,
        urllib.parse.quote(owner, safe=""),
    )
    try:
        with urllib.request.urlopen(endpoint, timeout=10) as response:
            avatar_url = json.load(response).get("avatarUrl", "")
        break
    except urllib.error.HTTPError as error:
        if error.code != 404:
            break
    except Exception:
        break
print("[META] " + json.dumps({
	"display_name": %q.split("/", 1)[-1],
	"license": str(license_name or ""),
	"task": str(getattr(info, "pipeline_tag", "") or ""),
	"library": str(getattr(info, "library_name", "") or ""),
	"model_type": str(model_type or ""),
	"parameter_count": int(parameter_count or 0),
	"private": bool(getattr(info, "private", False)),
	"gated": bool(getattr(info, "gated", False)),
    "downloads": int(getattr(info, "downloads", 0) or 0),
    "likes": int(getattr(info, "likes", 0) or 0),
    "logo_url": avatar_url,
	"created_at": created_at.isoformat() if created_at else "",
    "updated_at": updated_at.isoformat() if updated_at else "",
    "tags": list(getattr(info, "tags", None) or [])[:4],
}, separators=(",", ":")), flush=True)
PY
`, download.Name, repoType, download.Revision, download.Name, download.Name)
	} else {
		// The project image already contains these dependencies. The fallback keeps
		// user-supplied Python images working while avoiding an unpinned installation.
		installCmd = fmt.Sprintf(
			`if ! python -c 'import modelscope, modelscope_hub' >/dev/null 2>&1; then
    echo "ModelScope clients are missing; installing the tested fallback versions"
    pip install --no-cache-dir 'modelscope==%s' 'modelscope-hub==%s'
fi
python - << 'PY'
import modelscope
import modelscope_hub
print("[TOOLS] modelscope={} modelscope_hub={}".format(modelscope.__version__, modelscope_hub.__version__))
PY`,
			modelScopeVersion, modelScopeHubVersion,
		)

		// Validate an explicit revision before downloading. ModelScope's legacy file
		// API currently returns Files=null for an unknown branch, which otherwise
		// surfaces as an opaque "NoneType is not iterable" client error.
		resourcePath := "models"
		if download.Category == model.DownloadCategoryDataset {
			resourcePath = "datasets"
		}
		preflightCmd = fmt.Sprintf(`
echo "Validating ModelScope revision..."
python - << 'PY'
import json
import os
import sys
import urllib.parse
import urllib.request

repo_id = %q
revision = %q
resource_path = %q
if revision:
    endpoint = os.environ.get("MODELSCOPE_ENDPOINT", "https://modelscope.cn").rstrip("/")
    url = endpoint + "/api/v1/{}/{}/revisions".format(
        resource_path, urllib.parse.quote(repo_id, safe="/"))
    request = urllib.request.Request(url)
    token = os.environ.get("MODELSCOPE_API_TOKEN", "")
    if token:
        request.add_header("Authorization", "Bearer " + token)
    try:
        with urllib.request.urlopen(request, timeout=20) as response:
            payload = json.load(response)
        revision_map = (payload.get("Data") or payload.get("data") or {}).get("RevisionMap") or {}
        entries = (revision_map.get("Branches") or []) + (revision_map.get("Tags") or [])
        available = sorted({entry.get("Revision") for entry in entries if entry.get("Revision")})
    except Exception as error:
        print("[WARN] revision validation unavailable: {}".format(error), flush=True)
    else:
        if available and revision not in available:
            print(
                "[ERROR] revision_not_found: {!r} is not available for {}; available revisions: {}".format(
                    revision, repo_id, ", ".join(available)
                ),
                file=sys.stderr,
                flush=True,
            )
            raise SystemExit(22)
PY
`, download.Name, download.Revision, resourcePath)

		// Invoke the CLI through an argument array so
		// user-provided revisions never pass through shell parsing.
		var resourceFlag string
		if download.Category == model.DownloadCategoryDataset {
			resourceFlag = "--dataset"
		} else {
			resourceFlag = "--model"
		}

		downloadCommand = fmt.Sprintf(`
python - << 'PY'
import os
import subprocess

resource_flag = %q
repo_id = %q
revision = %q
args = ["modelscope", "download", resource_flag, repo_id]
if revision:
    args.extend(["--revision", revision])
args.extend(["--local_dir", os.environ["OUT_DIR"]])
subprocess.run(args, check=True)
PY
`, resourceFlag, download.Name, download.Revision)

		// Best-effort total-size probe so the UI can render a real progress bar.
		// Runs inside `|| true` so a probe failure never fails the download job.
		totalProbeCmd = fmt.Sprintf(`
echo "Probing repository total size..."
python - << 'PY' || true
try:
    from modelscope.hub.api import HubApi
    api = HubApi()
    name, revision, category = %q, %q, %q
    if category == "dataset":
        files = api.get_dataset_files(repo_id=name, revision=revision or "master", root_path="/", recursive=True)
    else:
        files = api.get_model_files(name, revision=revision or None, recursive=True)
    total = sum(int(f.get("Size") or 0) for f in (files or []) if f.get("Type") == "blob")
    if total > 0:
        print(f"[TOTAL] size_bytes={total}", flush=True)
except Exception:
    pass
PY
`, download.Name, download.Revision, string(download.Category))

		metadataCmd = fmt.Sprintf(`
echo "Reading repository metadata..."
python - << 'PY' || true
import json
import os
import urllib.request

url = os.environ.get("MODELSCOPE_ENDPOINT", "https://modelscope.cn").rstrip("/") + "/openapi/v1/%s/%s"
request = urllib.request.Request(url)
token = os.environ.get("MODELSCOPE_API_TOKEN", "")
if token:
    request.add_header("Authorization", "Bearer " + token)
with urllib.request.urlopen(request, timeout=20) as response:
    payload = json.load(response).get("data", {})
print("[META] " + json.dumps({
	"display_name": payload.get("display_name") or "",
	"description": (payload.get("description") or "")[:500],
	"license": payload.get("license") or "",
	"task": (payload.get("tasks") or [""])[0],
	"library": next((tag.split(":", 1)[1] for tag in payload.get("tags", []) if tag.startswith("library:")), ""),
	"model_type": next((tag.split(":", 1)[1] for tag in payload.get("tags", []) if tag.startswith("model_type:")), ""),
	"parameter_count": int(payload.get("params") or 0),
	"private": bool(payload.get("private", False)),
	"gated": bool(payload.get("gated", False)),
	"login_required": bool(payload.get("login_required", False)),
    "downloads": int(payload.get("downloads") or 0),
    "likes": int(payload.get("likes") or 0),
	"created_at": payload.get("created_at") or "",
    "updated_at": payload.get("last_modified") or "",
	"tags": list(dict.fromkeys((payload.get("tasks") or []) + (payload.get("tags") or [])))[:8],
}, separators=(",", ":")), flush=True)
PY
`, resourcePath, download.Name)
	}

	// Capture the README from the exact downloaded revision. It is compressed and
	// split across bounded log lines so the reconciler can persist it immediately
	// without relying on the periodic source metadata refresh job.
	descScript := fmt.Sprintf(`
echo "Extracting summary from README..."
python - << 'PY' || true
import base64
import os
import zlib

max_readme_bytes = %d
chunk_characters = %d
raw_readme = b""
for name in ("README.md", "readme.md", "README.MD", "README"):
    p = os.path.join(os.environ["OUT_DIR"], name)
    if os.path.isfile(p):
        try:
            with open(p, "rb") as f:
                raw_readme = f.read(max_readme_bytes)
        except Exception:
            pass
        break
text = raw_readme.decode("utf-8", errors="ignore")
if text:
    payload = base64.b64encode(zlib.compress(text.encode("utf-8"), level=9)).decode("ascii")
    print("[README] begin zlib+base64", flush=True)
    for offset in range(0, len(payload), chunk_characters):
        print("[README] chunk " + payload[offset:offset + chunk_characters], flush=True)
    print("[README] end", flush=True)
if text.startswith("---"):
    end = text.find("\n---", 3)
    if end != -1:
        text = text[end + 4:]
para = ""
code_fence = chr(96) * 3
for block in text.split("\n\n"):
    line = " ".join(block.split())
    if not line or line.startswith(("#", "<", "|", "[!", "![", "---", code_fence)):
        continue
    if len(line) < 20:
        continue
    para = line
    break
if para:
    print("[DESC] " + para[:300], flush=True)
PY
`, maxCapturedReadmeBytes, readmeLogChunkCharacters)

	// 进度监控脚本（保持你原来的逻辑）
	progressScript := `
monitor_progress() {
    while true; do
        if [ -d "$OUT_DIR" ]; then
            CURRENT_SIZE=$(du -sb "$OUT_DIR" 2>/dev/null | cut -f1 || echo 0)
            echo "[PROGRESS] downloaded_bytes=$CURRENT_SIZE"
        fi
        sleep 5
    done
}
monitor_progress &
MONITOR_PID=$!
trap "kill $MONITOR_PID 2>/dev/null || true" EXIT
`

	return fmt.Sprintf(`
set -euo pipefail
export MODELSCOPE_ENDPOINT=%q
OUT_DIR="/data/%s"
export OUT_DIR
%s
echo "Downloading model: %s from %s to $OUT_DIR"

# Surface the failing step clearly so the controller can classify the reason.
on_error() {
    code=$?
    echo "[ERROR] download failed at line $1 (exit code $code)" >&2
    exit $code
}
trap 'on_error $LINENO' ERR

# Verify preinstalled tools, with a pinned fallback for custom legacy images.
%s

# 确保 Python 包路径可用
export PYTHONPATH="${PYTHONPATH:-}:/usr/local/lib/python3.11/site-packages"
# 确保 PATH 包含 pip 安装的二进制目录（尽管我们现在不用 CLI 了，保留无妨）
export PATH="/usr/local/bin:/root/.local/bin:$PATH"

%s

%s

%s

# 执行下载
START_TIME=$(date +%%s)
%s
END_TIME=$(date +%%s)

kill $MONITOR_PID 2>/dev/null || true

echo "Download completed successfully"

%s

%s

# 修改权限，使得所有人都可以读取 (目录755, 文件644)
echo "Changing permissions for $OUT_DIR..."
chmod -R 755 "$OUT_DIR" || echo "Warning: Failed to change permissions"

SIZE=$(du -sb "$OUT_DIR" | cut -f1)
DURATION=$((END_TIME - START_TIME))
if [ $DURATION -gt 0 ]; then
    SPEED=$(( SIZE / DURATION ))
    echo "[RESULT] size_bytes=$SIZE duration_seconds=$DURATION speed_bytes_per_sec=$SPEED"
else
    echo "[RESULT] size_bytes=$SIZE"
fi
`,
		config.GetConfig().ModelScopeDownloadEndpoint(),
		modelDirName,
		prepareOutputCmd,
		download.Name,
		download.Source,
		installCmd,
		totalProbeCmd,
		preflightCmd,
		progressScript,
		downloadCommand,
		metadataCmd,
		descScript,
	)
}

// convertToPhysicalPath 将前端路径转换为物理存储路径
func (mgr *ModelDownloadMgr) convertToPhysicalPath(frontendPath string) string {
	// public -> sugon-gpu-incoming
	if strings.HasPrefix(frontendPath, model.PublicPath+"/") || frontendPath == model.PublicPath {
		return strings.Replace(frontendPath, model.PublicPath, config.GetConfig().Storage.Prefix.Public, 1)
	}
	// user -> sugon-gpu-home-lab (if needed in future)
	if strings.HasPrefix(frontendPath, "user/") || frontendPath == "user" {
		return strings.Replace(frontendPath, "user", config.GetConfig().Storage.Prefix.User, 1)
	}
	return frontendPath
}

func isValidModelName(name string) bool {
	segments := strings.Split(name, "/")
	if len(segments) != 2 {
		return false
	}
	for _, segment := range segments {
		if segment == "." || segment == ".." {
			return false
		}
	}

	// Validate format: owner/model-name.
	pattern := `^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`
	matched, _ := regexp.MatchString(pattern, name)
	return matched
}

func sanitizeModelName(name string) string {
	// 保留 / 以支持 owner/model-name 目录结构
	// 只移除其他特殊字符
	pattern := regexp.MustCompile(`[^A-Za-z0-9_./-]`)
	return pattern.ReplaceAllString(name, "")
}

func modelDownloadStoragePath(basePath, safeName string) string {
	return filepath.Join(basePath, safeName)
}

func modelDownloadBasePath(category model.DownloadCategory) string {
	switch category {
	case model.DownloadCategoryModel:
		return modelDownloadModelsBasePath
	case model.DownloadCategoryDataset:
		return modelDownloadDatasetsBasePath
	default:
		return ""
	}
}

func validateDownloadStoragePath(download *model.ModelDownload) error {
	if download == nil || !isValidModelName(download.Name) {
		return bizerr.Internal.ServiceError.New("unsafe model download storage path")
	}

	basePath := modelDownloadBasePath(download.Category)
	if basePath == "" {
		return bizerr.Internal.ServiceError.New("unsafe model download storage path")
	}
	expectedPath := filepath.Clean(modelDownloadStoragePath(basePath, download.Name))
	actualPath := filepath.Clean(download.Path)
	relativePath, err := filepath.Rel(expectedPath, actualPath)
	if err != nil || filepath.IsAbs(relativePath) || relativePath == ".." ||
		strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
		return bizerr.Internal.ServiceError.New("unsafe model download storage path")
	}
	return nil
}

func convertDownloadToResp(d *model.ModelDownload, token util.JWTMessage) ModelDownloadResp {
	username := d.Creator.Name
	nickname := d.Creator.Nickname
	// Creator may not be preloaded on create/mutation paths; the actor is the
	// creator there, so fall back to the token identity.
	if username == "" && d.CreatorID == token.UserID {
		username = token.Username
	}
	if nickname == "" {
		nickname = username
	}

	relation := downloadRelation(d.CreatorID, token.UserID, false)

	return ModelDownloadResp{
		ID:              d.ID,
		Name:            d.Name,
		Source:          string(d.Source),
		Category:        string(d.Category),
		Revision:        d.Revision,
		Path:            d.Path,
		SizeBytes:       d.SizeBytes,
		DownloadedBytes: d.DownloadedBytes,
		DownloadSpeed:   d.DownloadSpeed,
		Status:          string(d.Status),
		Message:         d.Message,
		JobName:         d.JobName,
		CreatorID:       d.CreatorID,
		ReferenceCount:  d.ReferenceCount,
		RequesterCount:  d.ReferenceCount,
		Requesters:      []model.UserInfo{},
		Relation:        relation,
		CreatedAt:       d.CreatedAt,
		UpdatedAt:       d.UpdatedAt,
		SourceUpdatedAt: d.SourceUpdatedAt,
		UserInfo:        model.UserInfo{Username: username, Nickname: nickname},
		CanManage:       d.CreatorID == token.UserID || token.RolePlatform == model.RoleAdmin,
		CanDelete:       canDeleteDownload(token),
		CanViewLogs:     canViewDownloadLogs(token.RolePlatform == model.RoleAdmin, relation),
		SourceURL:       sourceURLForDownload(d),
		DisplayName:     d.DisplayName,
		License:         d.License,
		Task:            d.Task,
		Library:         d.Library,
		ModelType:       d.ModelType,
		ParameterCount:  d.ParameterCount,
		SourceCreatedAt: d.SourceCreatedAt,
		ClientInfo:      util.DecodeClientInfo(d.ClientInfo),
	}
}

func sourceURLForDownload(download *model.ModelDownload) string {
	if download.SourceURL != "" {
		return download.SourceURL
	}
	if download.Source == model.ModelSourceHuggingFace {
		endpoint := config.GetConfig().HuggingFaceDownloadEndpoint()
		if download.Category == model.DownloadCategoryDataset {
			return endpoint + "/datasets/" + download.Name
		}
		return endpoint + "/" + download.Name
	}
	endpoint := config.GetConfig().ModelScopeDownloadEndpoint()
	if download.Category == model.DownloadCategoryDataset {
		return endpoint + "/datasets/" + download.Name
	}
	return endpoint + "/models/" + download.Name
}

func (mgr *ModelDownloadMgr) deleteDownloadJob(c *gin.Context, jobName string) error {
	if jobName == "" {
		return nil
	}
	propagation := metav1.DeletePropagationForeground
	err := mgr.crClient.BatchV1().Jobs(mgr.namespace).Delete(c, jobName, metav1.DeleteOptions{
		PropagationPolicy: &propagation,
	})
	if err == nil || k8serrors.IsNotFound(err) {
		return nil
	}
	return bizerr.Internal.K8sServiceError.Wrap(err, "stop download job failed")
}

func (mgr *ModelDownloadMgr) deleteDownloadRecord(c *gin.Context, downloadID uint) error {
	db := query.Use(query.GetDB())
	err := db.Transaction(func(tx *query.Query) error {
		if releaseErr := service.ReleaseModelDownloadQuotaReservation(
			c, tx.ModelDownload.WithContext(c).UnderlyingDB().Session(&gorm.Session{NewDB: true}), downloadID,
		); releaseErr != nil {
			return releaseErr
		}
		qUserDownload := tx.UserModelDownload
		if _, deleteErr := qUserDownload.WithContext(c).
			Where(qUserDownload.ModelDownloadID.Eq(downloadID)).
			Delete(); deleteErr != nil {
			return deleteErr
		}

		qDownload := tx.ModelDownload
		result, deleteErr := qDownload.WithContext(c).Where(qDownload.ID.Eq(downloadID)).Delete()
		if deleteErr != nil {
			return deleteErr
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "delete download record failed")
	}
	return nil
}

// captureJobLogsToRecord best-effort persists the current pod log tail on the
// download record before its Job is deleted (pause/delete), so the history
// stays inspectable after the pod is gone.
func (mgr *ModelDownloadMgr) captureJobLogsToRecord(c *gin.Context, download *model.ModelDownload) {
	pod := mgr.findLatestDownloadPod(c, download.JobName)
	if pod == nil {
		return
	}

	logOptions := &corev1.PodLogOptions{
		Container: "downloader",
		TailLines: ptr.To(defaultDownloadLogTailLines),
	}
	raw, err := mgr.crClient.CoreV1().Pods(mgr.namespace).GetLogs(pod.Name, logOptions).DoRaw(c)
	if err != nil || len(raw) == 0 {
		return
	}

	now := time.Now()
	q := query.ModelDownload
	if _, err := q.WithContext(c).Where(q.ID.Eq(download.ID), q.Status.Eq(string(download.Status)),
		q.JobName.Eq(download.JobName)).Updates(map[string]any{
		"logs":          truncateDownloadLogTail(string(raw), maxStoredDownloadLogBytes),
		"logs_saved_at": now,
	}); err != nil {
		klog.Warningf("failed to capture logs for download %d: %v", download.ID, err)
	}
}

func truncateDownloadLogTail(logs string, maxBytes int) string {
	logs = strings.ToValidUTF8(logs, "\uFFFD")
	if len(logs) <= maxBytes {
		return logs
	}
	start := len(logs) - maxBytes
	for start < len(logs) && !utf8.RuneStart(logs[start]) {
		start++
	}
	tail := logs[start:]
	if idx := strings.IndexByte(tail, '\n'); idx >= 0 && idx+1 < len(tail) {
		return tail[idx+1:]
	}
	return tail
}

// findLatestDownloadPod returns the newest pod of the download job, or nil.
func (mgr *ModelDownloadMgr) findLatestDownloadPod(c *gin.Context, jobName string) *corev1.Pod {
	if jobName == "" {
		return nil
	}
	pods, err := mgr.crClient.CoreV1().Pods(mgr.namespace).List(c, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("job-name=%s", jobName),
	})
	if err != nil || len(pods.Items) == 0 {
		return nil
	}
	latestPod := &pods.Items[0]
	for i := range pods.Items {
		if pods.Items[i].CreationTimestamp.After(latestPod.CreationTimestamp.Time) {
			latestPod = &pods.Items[i]
		}
	}
	return latestPod
}

// GetDownloadLogs godoc
//
//	@Summary		获取模型下载任务日志
//	@Description	返回定时持久化到下载记录中的日志
//	@Tags			ModelDownload
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"下载任务ID"
//	@Success		200	{object}	resputil.Response[string]
//	@Router			/v1/models/downloads/{id}/logs [GET]
func (mgr *ModelDownloadMgr) GetDownloadLogs(c *gin.Context) {
	var req struct {
		ID uint `uri:"id" binding:"required"`
	}

	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid download id"))
		return
	}

	token := util.GetToken(c)
	q := query.ModelDownload
	download, err := q.WithContext(c).Select(q.CreatorID).Where(q.ID.Eq(req.ID)).First()
	if err != nil {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found"))
		return
	}
	if !canViewDownloadLogs(token.RolePlatform == model.RoleAdmin, downloadRelation(download.CreatorID, token.UserID, false)) {
		requests := query.UserModelDownload
		count, requestErr := downloadRequestsByUser(c, query.Q, token.UserID).
			Where(requests.ModelDownloadID.Eq(req.ID)).Count()
		if requestErr != nil {
			resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(requestErr, "check download log permission failed"))
			return
		}
		if !canViewDownloadLogs(token.RolePlatform == model.RoleAdmin, downloadRelation(download.CreatorID, token.UserID, count > 0)) {
			resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("you do not have permission to view this download log"))
			return
		}
	}
	download, err = readDownloadLogRecord(c, req.ID)
	if err != nil {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "download not found"))
		return
	}

	if download.Logs == "" {
		resputil.Success(c, "Waiting for download logs to be synchronized...")
		return
	}
	resputil.Success(c, download.Logs)
}

type modelDownloadPageQuery struct {
	Page           int    `form:"page,default=1"`
	PageSize       int    `form:"page_size,default=10" binding:"min=1,max=200"`
	Search         string `form:"search"`
	Sort           string `form:"sort"`
	Category       string `form:"category"`
	IncludeSummary bool   `form:"-"`
}

var modelDownloadSortFields = map[string]string{
	"id":        "model_downloads.id",
	"name":      "model_downloads.name",
	"category":  "model_downloads.category",
	"status":    "model_downloads.status",
	"sizeBytes": "model_downloads.size_bytes",
	"createdAt": "model_downloads.created_at",
	"updatedAt": "model_downloads.updated_at",
}

var modelDownloadStatuses = map[string]struct{}{
	string(model.ModelDownloadStatusPending):     {},
	string(model.ModelDownloadStatusDownloading): {},
	string(model.ModelDownloadStatusPaused):      {},
	string(model.ModelDownloadStatusReady):       {},
	string(model.ModelDownloadStatusFailed):      {},
}

func bindLegacyDownloadPage(c *gin.Context, request *modelDownloadPageQuery) error {
	const legacyMaxPageSize = 100
	var legacy struct {
		Page     int `form:"page"`
		PageSize int `form:"pageSize"`
	}
	if err := c.ShouldBindQuery(&legacy); err != nil {
		return bizerr.BadRequest.ParameterError.Wrap(err, "invalid pageSize")
	}
	request.PageSize = legacy.PageSize
	if request.PageSize <= 0 {
		request.PageSize = 20
	}
	if request.PageSize > legacyMaxPageSize {
		request.PageSize = legacyMaxPageSize
	}
	request.Page = legacy.Page
	if request.Category != CategoryModel && request.Category != CategoryDataset {
		request.Category = ""
	}
	return nil
}

func bindModelDownloadPageQuery(c *gin.Context) (modelDownloadPageQuery, []string, error) {
	const (
		maxPageSize = 200
		legacySort  = "-createdAt"
	)
	request := modelDownloadPageQuery{IncludeSummary: true}
	if err := c.ShouldBindQuery(&request); err != nil {
		return modelDownloadPageQuery{}, nil, bizerr.BadRequest.ParameterError.Wrap(
			err,
			"invalid model download list query",
		)
	}
	values := c.Request.URL.Query()
	var err error
	if !values.Has("page_size") {
		if err := bindLegacyDownloadPage(c, &request); err != nil {
			return modelDownloadPageQuery{}, nil, err
		}
		if request.Page <= 0 {
			request.Page = 0
			request.Search = ""
			request.Sort = legacySort
			return request, nil, nil
		}
	} else {
		request.PageSize, err = pagination.PageSizeAlias(values, request.PageSize, "pageSize", maxPageSize)
		if err != nil {
			return modelDownloadPageQuery{}, nil, err
		}
		if values.Has("include_summary") {
			request.IncludeSummary, err = strconv.ParseBool(values.Get("include_summary"))
			if err != nil {
				return modelDownloadPageQuery{}, nil, bizerr.BadRequest.ParameterError.Wrap(err, "invalid include_summary")
			}
		}
	}
	request.Search, err = pagination.NormalizePageQuery(request.Search, request.Page, request.PageSize)
	if err != nil {
		return modelDownloadPageQuery{}, nil, err
	}
	switch request.Category {
	case "", CategoryModel, CategoryDataset:
	default:
		return modelDownloadPageQuery{}, nil, bizerr.BadRequest.ParameterError.New(
			fmt.Sprintf("unsupported model download category %q", request.Category),
		)
	}
	request.Sort, err = pagination.DefaultAndValidateSort(request.Sort, "-updatedAt", modelDownloadSortFields)
	if err != nil {
		return modelDownloadPageQuery{}, nil, err
	}

	statuses := c.QueryArray("status")
	if err := pagination.ValidateAllowedValues(statuses, modelDownloadStatuses, "model download status"); err != nil {
		return modelDownloadPageQuery{}, nil, err
	}
	return request, statuses, nil
}

// ListDownloads returns model download records using the shared page protocol.
//
//	@Summary	分页获取模型下载任务
//	@Description	Without page_size, an omitted or nonpositive page preserves the complete legacy array.
//	@Description	Legacy page/pageSize requests keep items, total and summary; canonical page_size adds page metadata.
//	@Tags		ModelDownload
//	@Produce	json
//	@Security	Bearer
//	@Param		page		query	int		false	"Page number"
//	@Param		page_size	query	int		false	"Page size, 1-200"
//	@Param		pageSize	query	int		false	"Legacy page size, defaults to 20 and caps at 100"
//	@Param		search		query	string	false	"Search download name"
//	@Param		category	query	string	false	"Filter by model or dataset"
//	@Param		status		query	string	false	"Filter by status; repeatable"
//	@Param		sort		query	string	false	"Sort fields"
//	@Param		include_summary	query	bool	false	"Set false with page_size to omit status totals"	default(true)
//	@Success	200			{object}	resputil.Response[ModelDownloadListResp]
//	@Router		/v1/model-download/models/downloads [get]
//	@Router		/v1/admin/model-download/models/downloads [get]
func (mgr *ModelDownloadMgr) ListDownloads(c *gin.Context) {
	request, statuses, err := bindModelDownloadPageQuery(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	ctx := c.Request.Context()
	db := query.ModelDownload.WithContext(ctx).UnderlyingDB().Session(&gorm.Session{NewDB: true, Initialized: true})
	response := ModelDownloadListResp{Page: request.Page, PageSize: request.PageSize}
	err = pagination.WithListSnapshot(db, request.Page > 0, func(tx *gorm.DB) error {
		var readErr error
		response.Items, response.Total, readErr = mgr.readDownloadList(c, query.Use(tx), request, statuses)
		if readErr != nil || request.Page == 0 || !request.IncludeSummary {
			return readErr
		}
		// Isolate the optional aggregate with a savepoint. PostgreSQL aborts
		// the transaction on SQL errors, even after the page was read successfully.
		var summary map[string]int64
		summaryErr := tx.Transaction(func(nested *gorm.DB) error {
			var err error
			summary, err = downloadStatusSummary(ctx, query.Use(nested), request.Category)
			return err
		})
		if summaryErr != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			klog.Warningf("count download status summary failed: %v", summaryErr)
			summary = map[string]int64{}
		}
		response.Summary = &summary
		return nil
	})
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	if request.Page == 0 {
		resputil.Success(c, response.Items)
		return
	}
	canonicalPage := c.Request.URL.Query().Has("page_size")
	if !canonicalPage {
		response.Page, response.PageSize = 0, 0
	}
	resputil.Success(c, response)
}

func downloadListQuery(ctx context.Context, conn *query.Query, category string, statuses []string, search string) query.IModelDownloadDo {
	q := conn.ModelDownload
	db := q.WithContext(ctx)
	if category != "" {
		db = db.Where(q.Category.Eq(category))
	}
	if len(statuses) > 0 {
		db = db.Where(q.Status.In(statuses...))
	}
	if search != "" {
		db.ReplaceDB(db.UnderlyingDB().Where("LOWER(model_downloads.name) LIKE ? ESCAPE '\\'", util.ContainsPattern(search)))
	}
	return db
}

// readDownloadList reads records, creator preloads and requester associations on the supplied connection.
func (mgr *ModelDownloadMgr) readDownloadList(
	c *gin.Context, conn *query.Query, request modelDownloadPageQuery, statuses []string,
) ([]ModelDownloadResp, int64, error) {
	q := conn.ModelDownload
	db := downloadListQuery(c.Request.Context(), conn, request.Category, statuses, request.Search).Preload(q.Creator)
	if c.Request.URL.Query().Has("page_size") && request.Sort == "-updatedAt" {
		// An unset timestamp is serialized as Go's zero time. Sort both forms
		// together before paging so the ID tie-breaker matches the CLI list.
		db.ReplaceDB(db.UnderlyingDB().Clauses(clause.OrderBy{Expression: clause.Expr{
			SQL:  "COALESCE(?, ?) DESC, ? DESC",
			Vars: []any{q.UpdatedAt.RawExpr(), time.Time{}, q.ID.RawExpr()},
		}}))
	} else {
		db = db.Order(pagination.SortFields(request.Sort, modelDownloadSortFields, "model_downloads.id DESC")...)
	}
	var downloads []*model.ModelDownload
	var total int64
	var err error
	if request.Page == 0 {
		downloads, err = db.Find()
	} else {
		downloads, total, err = db.FindByPage((request.Page-1)*request.PageSize, request.PageSize)
	}
	if err != nil {
		return nil, 0, bizerr.Internal.DatabaseError.Wrap(err, "list model downloads failed")
	}
	token := util.GetToken(c)
	items := make([]ModelDownloadResp, len(downloads))
	for i, download := range downloads {
		items[i] = convertDownloadToResp(download, token)
	}
	if err := applyDownloadUserContext(c.Request.Context(), conn, items, token); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ListDownloadsSummary returns status totals independently from list filters.
//
//	@Summary	获取模型下载任务状态汇总
//	@Tags		ModelDownload
//	@Produce	json
//	@Security	Bearer
//	@Param		category	query		string	false	"Filter by model or dataset"
//	@Success	200			{object}	resputil.Response[map[string]int64]
//	@Router		/v1/model-download/models/downloads/summary [get]
func (mgr *ModelDownloadMgr) ListDownloadsSummary(c *gin.Context) {
	category := c.Query("category")
	if category != "" && category != CategoryModel && category != CategoryDataset {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New(
			fmt.Sprintf("unsupported model download category %q", category),
		))
		return
	}
	summary, err := downloadStatusSummary(c.Request.Context(), query.Q, category)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "count download status summary failed"))
		return
	}
	resputil.Success(c, summary)
}
