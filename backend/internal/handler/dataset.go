package handler

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/governance/modeldataset"
	"github.com/raids-lab/crater/internal/pagination"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/internal/resputil"
	datasetservice "github.com/raids-lab/crater/internal/service/dataset"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

const autoDownloadTag = "auto-download"
const datasetMaxSearchRunes = 128

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	Registers = append(Registers, NewDatasetMgr)
}

type DatasetMgr struct {
	name    string
	reclaim *reclaim.Service
}

func NewDatasetMgr(conf *RegisterConfig) Manager {
	return &DatasetMgr{
		name:    "dataset",
		reclaim: conf.DataReclaim,
	}
}

func (mgr *DatasetMgr) GetName() string { return mgr.name }

func (mgr *DatasetMgr) RegisterPublic(g *gin.RouterGroup) {
	g.GET("/source-logo/:sourceId", mgr.GetSourceLogo)
}

func (mgr *DatasetMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("/path-policy", mgr.GetPathPolicy)
	g.GET("/mydataset", mgr.GetDatasets)
	g.GET("/:datasetId/usersNotIn", mgr.ListUsersOutOfDataset)
	g.GET("/:datasetId/usersIn", mgr.ListUserOfDataset)
	g.GET("/:datasetId/users", mgr.ListUserOfDataset)
	g.GET("/:datasetId/queuesNotIn", mgr.ListQueuesOutOfDataset)
	g.GET("/:datasetId/queuesIn", mgr.ListQueueOfDataset)
	g.GET("/:datasetId/queues", mgr.ListQueueOfDataset)
	g.POST("/create", mgr.CreateDataset)
	g.DELETE("/delete/:id", mgr.DeleteDataset)
	g.POST("/share/user", mgr.ShareDatasetWithUser)
	g.POST("/share/queue", mgr.ShareDatasetWithQueue)
	g.POST("/cancelshare/user", mgr.CancelShareDatasetWithUser)
	g.POST("/cancelshare/queue", mgr.CancelShareDatasetWithQueue)
	g.GET("/detail/:datasetId", mgr.GetDatasetByID)
	g.POST("/update", mgr.UpdateDataset)
}

func (mgr *DatasetMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("/reclaim/candidates", mgr.AdminReclaimCandidates)
	g.POST("/reclaim/batches", mgr.AdminQueueReclaim)
	g.POST("/reclaim/batches/:id/items/:itemId/retry", mgr.AdminRetryReclaim)

	g.GET("/alldataset", mgr.GetAllDataset)
	g.POST("/share/user", mgr.AdminShareDatasetWithUser)
	g.POST("/share/queue", mgr.AdminShareDatasetWithQueue)
	g.POST("/cancelshare/user", mgr.AdminCancelShareDatasetWithUser)
	g.POST("/cancelshare/queue", mgr.AdmincancelShareDatasetWithQueue)
}

// GetSourceLogo returns a platform-cached public source logo.
//
//	@Summary		获取平台缓存的模型或数据集来源 Logo
//	@Description	返回平台缓存的来源 Logo，不要求浏览器访问外部模型站点
//	@Tags			Dataset
//	@Produce		image/png,image/jpeg,image/webp,image/svg+xml
//	@Param			sourceId	path	int	true	"来源 ID"
//	@Success		200		{file}	binary
//	@Failure		400
//	@Failure		404
//	@Router			/dataset/source-logo/{sourceId} [get]
func (mgr *DatasetMgr) GetSourceLogo(c *gin.Context) {
	var req struct {
		SourceID uint `uri:"sourceId" binding:"required"`
	}
	if err := c.ShouldBindUri(&req); err != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	var source model.ModelDatasetSource
	if err := query.GetDB().WithContext(c.Request.Context()).
		Select("logo_data", "logo_content_type", "updated_at").
		First(&source, req.SourceID).Error; err != nil || len(source.LogoData) == 0 {
		c.Status(http.StatusNotFound)
		return
	}
	contentType := source.LogoContentType
	if contentType == "" {
		contentType = http.DetectContentType(source.LogoData)
	}
	etag := fmt.Sprintf("\"%x\"", sha256.Sum256(source.LogoData))
	c.Header("Cache-Control", "public, no-cache")
	c.Header("ETag", etag)
	c.Header("X-Content-Type-Options", "nosniff")
	if c.GetHeader("If-None-Match") == etag {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, contentType, source.LogoData)
}

type DatasetResp struct {
	Name            string                                 `json:"name"`
	ID              uint                                   `json:"id"`
	URL             string                                 `json:"url"`
	Describe        string                                 `json:"describe"`
	CreatedAt       time.Time                              `json:"createdAt"`
	UpdatedAt       time.Time                              `json:"updatedAt"`
	SourceUpdatedAt *time.Time                             `json:"sourceUpdatedAt"`
	Type            model.DataType                         `json:"type"`
	MountCount      int                                    `json:"mountCount"`
	SizeBytes       int64                                  `json:"sizeBytes"`
	DownloadCount   int                                    `json:"downloadCount"`
	Likes           int64                                  `json:"likes"`
	Source          string                                 `json:"source"`
	Organization    string                                 `json:"organization"`
	OrganizationURL string                                 `json:"organizationUrl"`
	DisplayName     string                                 `json:"displayName"`
	Readme          string                                 `json:"readme"`
	License         string                                 `json:"license"`
	Task            string                                 `json:"task"`
	Library         string                                 `json:"library"`
	ModelType       string                                 `json:"modelType"`
	ParameterCount  int64                                  `json:"parameterCount"`
	SourcePrivate   bool                                   `json:"sourcePrivate"`
	SourceGated     bool                                   `json:"sourceGated"`
	LoginRequired   bool                                   `json:"loginRequired"`
	SourceCreatedAt *time.Time                             `json:"sourceCreatedAt"`
	Extra           datatypes.JSONType[model.ExtraContent] `json:"extra"`
	UserInfo        model.UserInfo                         `json:"userInfo"`
}

type datasetListPageQuery struct {
	Page     int            `form:"page,default=1" binding:"min=1"`
	PageSize int            `form:"page_size,default=10" binding:"min=1,max=200"`
	Search   string         `form:"search"`
	Owner    string         `form:"owner,default=all" binding:"oneof=all mine others"`
	Sort     string         `form:"sort" binding:"omitempty,oneof=createdAt -createdAt updatedAt -updatedAt mountCount -mountCount"`
	Type     model.DataType `form:"type" binding:"omitempty,oneof=dataset model sharefile"`
}

func bindDatasetListPageQuery(c *gin.Context) (datasetListPageQuery, error) {
	var request datasetListPageQuery
	if err := c.ShouldBindQuery(&request); err != nil {
		return datasetListPageQuery{}, bizerr.BadRequest.ParameterError.Wrap(
			err,
			"invalid dataset list query",
		)
	}
	var err error
	request.Search, err = pagination.NormalizePageQuery(request.Search, request.Page, request.PageSize)
	if err != nil {
		return datasetListPageQuery{}, err
	}
	if request.Sort == "" {
		request.Sort = "-createdAt"
		if !pagination.Requested(c.Request.URL.Query()) {
			request.Sort = "-updatedAt"
		}
	}
	return request, nil
}

// The historical array takes a resource's position from its first visible row.
// Explicit sorts and row filters operate on the representative row instead.
func useLegacyDatasetOrder(c *gin.Context, hasRowFilter bool) bool {
	return c.Query("sort") == "" && !hasRowFilter
}

// GetDatasets serves management tables and complete-list consumers through one paginated endpoint.
//
//	@Summary	获取可访问数据资源分页
//	@Description	按权限、类型、搜索和排序条件过滤后分页返回数据资源
//	@Description	Supplying page or page_size returns a page; omitting both preserves the complete legacy array on the same route.
//	@Tags		Dataset
//	@Produce	json
//	@Security	Bearer
//	@Param		page		query	int		false	"Page number"
//	@Param		page_size	query	int		false	"Page size, 1-200"
//	@Param		search		query	string		false	"Search name or description"
//	@Param		owner		query	string		false	"Owner scope: all, mine, or others"
//	@Param		sort		query	string		false	"Sort by createdAt, updatedAt, or mountCount"
//	@Param		type		query	string		false	"Resource type: dataset, model, or sharefile"
//	@Success	200	{object}	resputil.Response[resputil.Page[DatasetResp]]
//	@Failure	400	{object}	resputil.Response[any]
//	@Failure	500	{object}	resputil.Response[any]
//	@Router		/v1/dataset/mydataset [get]
func (mgr *DatasetMgr) GetDatasets(c *gin.Context) {
	request, err := bindDatasetListPageQuery(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}

	token := util.GetToken(c)
	scope := sharedDatasets(c.Request.Context(), token).UnderlyingDB().Model(&model.Dataset{})
	offset, limit := pagination.Bounds(c.Request.URL.Query(), request.Page, request.PageSize)
	datasets, total, err := datasetservice.List(c.Request.Context(), &datasetservice.ListOptions{
		Scope:       scope,
		Offset:      offset,
		Limit:       limit,
		Search:      request.Search,
		Owner:       request.Owner,
		Sort:        request.Sort,
		Type:        request.Type,
		UserID:      token.UserID,
		LegacyOrder: useLegacyDatasetOrder(c, request.Search != "" || request.Owner != "all"),
	})
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list datasets failed"))
		return
	}
	result, err := convertDatasetBatch(c, datasets, limit < 0)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "enrich datasets failed"))
		return
	}

	if limit < 0 {
		resputil.Success(c, result)
		return
	}
	resputil.Success(c, resputil.NewPage(result, total, request.Page, request.PageSize))
}

// 函数名称 GetDatasetByID
//
//	@Summary		通过数据集id获取数据集信息
//	@Description	通过数据集id获取数据集信息
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			req	path		DatasetGetReq			true	"数据集ID"
//	@Success		200	{object}	resputil.Response[any]	"成功返回值描述"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		404	{object}	resputil.Response[any]	"Dataset not found"
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/dataset/detail/{datasetId} [get]
func (mgr *DatasetMgr) GetDatasetByID(c *gin.Context) {
	var req DatasetGetReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("get dataset failed, detail: %v", err))
		return
	}
	dataset, err := visibleDataset(c, req.DatasetID).Preload(query.Dataset.User).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.New("Dataset not found"))
		return
	}
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to get dataset details"))
		return
	}
	res := convertDataset(c, dataset)
	var result []DatasetResp
	result = append(result, res)
	resputil.Success(c, result)
}

type DatasetReq struct {
	Name     string         `json:"name" binding:"required"`
	URL      string         `json:"url" binding:"required"`
	Describe string         `json:"describe" binding:"required"`
	Type     model.DataType `json:"type"`
	Ispublic bool           `json:"ispublic"`
	Tags     []string       `json:"tags"`
	WebURL   *string        `json:"weburl"`
	Editable bool           `json:"editable"`
}

// CreateDataset godoc
//
//	@Summary		创建数据集
//	@Description	输入数据集名字和URL，创建数据集
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			datasetReq			body		DatasetReq					true	"参数描述"
//	@Success		200					{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400					{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500					{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/dataset/create	[post]
func (mgr *DatasetMgr) CreateDataset(c *gin.Context) {
	token := util.GetToken(c)
	var datasetReq DatasetReq
	if err := c.ShouldBindJSON(&datasetReq); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	// 设置默认值
	if datasetReq.Type == "" {
		datasetReq.Type = "dataset"
	}
	var datasetid uint
	regex := regexp.MustCompile("^/+")
	url := regex.ReplaceAllString(datasetReq.URL, "")
	realURL, urlerr := redirectDatasetURL(c, url, token)
	if urlerr != nil {
		resputil.Error(c, urlerr.Error(), resputil.NotSpecified)
		return
	}
	if err := util.ValidateResourcePath(realURL); err != nil {
		resputil.HandleError(c, err)
		return
	}
	use, err := reclaim.BeginUse(c.Request.Context(), reclaim.Reference{}, realURL)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	defer use.Release()
	db := query.Use(query.GetDB())
	err = db.Transaction(func(tx *query.Query) error {
		d := tx.Dataset
		ud := tx.UserDataset
		var dataset model.Dataset
		dataset.Name = datasetReq.Name
		dataset.Describe = datasetReq.Describe
		dataset.URL = realURL
		dataset.UserID = token.UserID
		dataset.Type = datasetReq.Type
		dataset.Extra = datatypes.NewJSONType(model.ExtraContent{
			Tags:     datasetReq.Tags,
			WebURL:   datasetReq.WebURL,
			Editable: datasetReq.Editable,
		})
		if err := d.WithContext(c).Create(&dataset); err != nil {
			return err
		}
		var userDataset model.UserDataset
		userDataset.UserID = token.UserID
		userDataset.DatasetID = dataset.ID
		datasetid = dataset.ID
		if err := ud.WithContext(c).Create(&userDataset); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	} else {
		if datasetReq.Ispublic {
			qd := query.AccountDataset
			queuedataset := model.AccountDataset{
				AccountID: 1,
				DatasetID: datasetid,
			}
			if err := qd.WithContext(c).Create(&queuedataset); err != nil {
				resputil.Error(c, err.Error(), resputil.NotSpecified)
				return
			}
		}
		resputil.Success(c, "created dataset successfully")
	}
}

// 正则去除前缀/后的url,重定向到实际位置，如在user后加上user.space的路径
func redirectDatasetURL(c *gin.Context, url string, token util.JWTMessage) (string, error) {
	var normalizeErr error
	url, normalizeErr = util.NormalizeResourcePath(url)
	if normalizeErr != nil {
		return "", normalizeErr
	}

	if strings.HasPrefix(url, "public") {
		subPath := filepath.Clean(config.GetConfig().Storage.Prefix.Public + strings.TrimPrefix(url, "public"))
		return subPath, nil
	} else if strings.HasPrefix(url, "account") {
		a := query.Account
		account, aerr := a.WithContext(c).Where(a.ID.Eq(token.AccountID)).First()
		if aerr != nil {
			return "", aerr
		}
		subPath := filepath.Clean(config.GetConfig().Storage.Prefix.Account + "/" + account.Space + strings.TrimPrefix(url, "account"))
		return subPath, nil
	} else if strings.HasPrefix(url, "user") {
		u := query.User
		user, uerr := u.WithContext(c).Where(u.ID.Eq(token.UserID)).First()
		if uerr != nil {
			return "", uerr
		}
		subPath := config.GetConfig().Storage.Prefix.User + "/" + user.Space + strings.TrimPrefix(url, "user")
		return subPath, nil
	} else {
		return "", fmt.Errorf("dataset url err")
	}
}

type SharedUserReq struct {
	DatasetID uint   `json:"datasetID" binding:"required"`
	UserIDs   []uint `json:"userIDs" binding:"required"`
}
type cancelsharedUserReq struct {
	DatasetID uint `json:"datasetID" binding:"required"`
	UserID    uint `json:"userID" binding:"required"`
}

// ShareDatasetWithUser godoc
//
//	@Summary	跟用户共享数据集
//	@Tags		Dataset
//	@Accept		json
//	@Produce	json
//	@Security	Bearer
//	@Param		userReq	body		SharedUserReq				true	"共享数据集用户"
//	@Success	200		{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure	400		{object}	resputil.Response[any]		"Request parameter error"
//	@Failure	500		{object}	resputil.Response[any]		"Other errors"
//	@Router		/v1/dataset/share/user [post]
func (mgr *DatasetMgr) ShareDatasetWithUser(c *gin.Context) {
	token := util.GetToken(c)
	var userReq SharedUserReq
	if err := c.ShouldBindJSON(&userReq); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	d := query.Dataset
	_, err := d.WithContext(c).Where(d.UserID.Eq(token.UserID), d.ID.Eq(userReq.DatasetID)).First()
	if err != nil {
		resputil.Error(c, "you has no permission or this dataset not exist", resputil.InvalidRequest)
		return
	}
	err = mgr.shareWithUser(c, userReq)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.InvalidRequest)
		return
	}
	resputil.Success(c, "Shared successfully")
}

// AdminShareDatasetWithUser godoc
//
//	@Summary		管理员对用户分享数据集
//	@Description	管理员对用户分享数据集
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			userReq	body		SharedUserReq				true	"共享数据集用户"
//	@Success		200		{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400		{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/admin/dataset/share/user [post]
func (mgr *DatasetMgr) AdminShareDatasetWithUser(c *gin.Context) {
	var userReq SharedUserReq
	if err := c.ShouldBindJSON(&userReq); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	d := query.Dataset
	_, err := d.WithContext(c).Where(d.ID.Eq(userReq.DatasetID)).First()
	if err != nil {
		resputil.Error(c, "this dataset not exist", resputil.InvalidRequest)
		return
	}
	err = mgr.shareWithUser(c, userReq)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.InvalidRequest)
		return
	}
	resputil.Success(c, "Shared with user successfully")
}

func (mgr *DatasetMgr) shareWithUser(c *gin.Context, userReq SharedUserReq) error {
	u := query.User
	if len(userReq.UserIDs) == 0 {
		return fmt.Errorf("need to choose users to share")
	}
	use, err := reserveSharingChange(c, userReq.DatasetID)
	if err != nil {
		return err
	}
	defer use.Release()
	for _, uid := range userReq.UserIDs {
		_, err := u.WithContext(c).Where(u.ID.Eq(uid)).First()
		if err != nil {
			return fmt.Errorf("user not exist")
		}
		ud := query.UserDataset
		hud, _ := ud.WithContext(c).Where(ud.UserID.Eq(uid), ud.DatasetID.Eq(userReq.DatasetID)).First()
		if hud != nil {
			return fmt.Errorf("user has shared dataset")
		}
		userDataset := model.UserDataset{
			UserID:    uid,
			DatasetID: userReq.DatasetID,
		}
		if err := ud.WithContext(c).Create(&userDataset); err != nil {
			return err
		}
	}
	return nil
}

// 函数名称 CancelShareDatasetWithUser
//
//	@Summary		普通用户取消数据集共享用户
//	@Description	普通用户取消数据集共享
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			Req	body		cancelsharedUserReq			true	"共享数据集用户"
//	@Success		200	{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400	{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/dataset/cancelshare/user [post]
func (mgr *DatasetMgr) CancelShareDatasetWithUser(c *gin.Context) {
	var Req cancelsharedUserReq
	if err := c.ShouldBindJSON(&Req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	d := query.Dataset
	token := util.GetToken(c)
	if _, err := d.WithContext(c).Where(d.UserID.Eq(token.UserID), d.ID.Eq(Req.DatasetID)).First(); err != nil {
		resputil.Error(c, "you has no permission to cancel share with user", resputil.NotSpecified)
		return
	}
	if err := mgr.cancelShareWithUser(c, Req); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, "cancel share with user successfully")
}

// 函数名称 AdminCancelShareDatasetWithUser
//
//	@Summary		管理员取消数据集共享用户
//	@Description	管理员取消数据集共享用户
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			Req	body		cancelsharedUserReq			true	"共享数据集用户"
//	@Success		200	{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400	{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/admin/dataset/cancelshare/user [post]
func (mgr *DatasetMgr) AdminCancelShareDatasetWithUser(c *gin.Context) {
	var Req cancelsharedUserReq
	if err := c.ShouldBindJSON(&Req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	d := query.Dataset
	if _, err := d.WithContext(c).Where(d.ID.Eq(Req.DatasetID)).First(); err != nil {
		resputil.Error(c, "this dataset not exist", resputil.NotSpecified)
		return
	}
	if err := mgr.cancelShareWithUser(c, Req); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, "Shared with user successfully")
}
func (mgr *DatasetMgr) cancelShareWithUser(c *gin.Context, userReq cancelsharedUserReq) error {
	ud := query.UserDataset
	u := query.User
	if _, err := u.WithContext(c).Where(u.ID.Eq(userReq.UserID)).First(); err != nil {
		return fmt.Errorf("can't find user")
	}
	d := query.Q.Dataset
	if _, err := d.WithContext(c).Where(d.ID.Eq(userReq.DatasetID), d.UserID.Eq(userReq.UserID)).First(); err == nil {
		return fmt.Errorf("can't cancel share with creator")
	}
	uud, _ := ud.WithContext(c).Where(ud.UserID.Eq(userReq.UserID), ud.DatasetID.Eq(userReq.DatasetID)).First()
	if uud == nil {
		return fmt.Errorf("user doesn't shared dataset")
	}
	if _, err := ud.WithContext(c).Delete(uud); err != nil {
		return err
	}
	return nil
}

type SharedQueueReq struct {
	DatasetID uint   `json:"datasetID" binding:"required"`
	QueueIDs  []uint `json:"queueIDs" binding:"required"`
}

// ShareDatasetWithQueue godoc
//
//	@Summary		跟队列共享数据集
//	@Description	跟队列共享数据集
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			queueReq	body		SharedQueueReq				true	"共享数据集队列"
//	@Success		200			{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400			{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500			{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/dataset/share/queue [post]
func (mgr *DatasetMgr) ShareDatasetWithQueue(c *gin.Context) {
	var queueReq SharedQueueReq
	if err := c.ShouldBindJSON(&queueReq); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	token := util.GetToken(c)
	d := query.Dataset
	_, err := d.WithContext(c).Where(d.UserID.Eq(token.UserID), d.ID.Eq(queueReq.DatasetID)).First()
	if err != nil {
		resputil.Error(c, "you has no permission or this dataset not exist", resputil.InvalidRequest)
		return
	}
	err = mgr.shareWithQueue(c, queueReq)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.InvalidRequest)
		return
	}
	resputil.Success(c, "Shared successfully")
}

// AdminShareDatasetWithQueue godoc
//
//	@Summary		管理员对队列分享数据集
//	@Description	管理员对队列分享数据集
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			queueReq	body		SharedQueueReq				true	"共享数据集队列"
//	@Success		200			{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400			{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500			{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/admin/dataset/share/queue [post]
func (mgr *DatasetMgr) AdminShareDatasetWithQueue(c *gin.Context) {
	var queueReq SharedQueueReq
	d := query.Dataset
	err := c.ShouldBindJSON(&queueReq)
	if err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	if _, err = d.WithContext(c).Where(d.ID.Eq(queueReq.DatasetID)).First(); err != nil {
		resputil.Error(c, "can't find this dataset", resputil.InvalidRequest)
		return
	}
	err = mgr.shareWithQueue(c, queueReq)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.InvalidRequest)
		return
	}
	resputil.Success(c, "Shared with queue successfully")
}

func (mgr *DatasetMgr) shareWithQueue(c *gin.Context, queueReq SharedQueueReq) error {
	q := query.Account
	qd := query.AccountDataset
	if len(queueReq.QueueIDs) == 0 {
		return fmt.Errorf("need to choose queues to share")
	}
	use, err := reserveSharingChange(c, queueReq.DatasetID)
	if err != nil {
		return err
	}
	defer use.Release()
	for _, QueueID := range queueReq.QueueIDs {
		_, err := q.WithContext(c).Where(q.ID.Eq(QueueID)).First()
		if err != nil {
			return fmt.Errorf("queue not exist")
		}
		hqd, _ := qd.WithContext(c).Where(qd.AccountID.Eq(QueueID), qd.DatasetID.Eq(queueReq.DatasetID)).First()
		if hqd != nil {
			return fmt.Errorf("queue has shared dataset")
		}
		queuedataset := model.AccountDataset{
			AccountID: QueueID,
			DatasetID: queueReq.DatasetID,
		}
		if err := qd.WithContext(c).Create(&queuedataset); err != nil {
			return err
		}
	}
	return nil
}

type cancelSharedQueueReq struct {
	DatasetID uint `json:"datasetID" binding:"required"`
	QueueID   uint `json:"queueID" binding:"required"`
}

// 函数名称 CancelShareDatasetWithQueue
//
//	@Summary		普通用户取消数据共享队列
//	@Description	普通用户取消数据共享队列
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			queueReq	body		cancelSharedQueueReq		true	"共享数据集队列"
//	@Success		200			{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400			{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500			{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/dataset/cancelshare/queue [post]
func (mgr *DatasetMgr) CancelShareDatasetWithQueue(c *gin.Context) {
	var queueReq cancelSharedQueueReq
	if err := c.ShouldBindJSON(&queueReq); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	d := query.Dataset
	token := util.GetToken(c)
	_, err := d.WithContext(c).Where(d.UserID.Eq(token.UserID), d.ID.Eq(queueReq.DatasetID)).First()
	if err != nil {
		resputil.Error(c, "you can't cancel share with queue", resputil.InvalidRequest)
		return
	}
	err = mgr.cancelShareWithQueue(c, queueReq)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.InvalidRequest)
		return
	}
	resputil.Success(c, "cancel successfully")
}

// 函数名称 AdmincancelShareDatasetWithQueue
//
//	@Summary		管理员取消数据共享队列
//	@Description	管理员取消数据共享队列
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			queueReq	body		cancelSharedQueueReq		true	"共享数据集队列"
//	@Success		200			{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400			{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500			{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/admin/dataset/cancelshare/queue [post]
func (mgr *DatasetMgr) AdmincancelShareDatasetWithQueue(c *gin.Context) {
	var queueReq cancelSharedQueueReq
	err := c.ShouldBindJSON(&queueReq)
	if err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	d := query.Dataset
	_, err = d.WithContext(c).Where(d.ID.Eq(queueReq.DatasetID)).First()
	if err != nil {
		resputil.Error(c, "dataset does not exist", resputil.InvalidRequest)
		return
	}
	err = mgr.cancelShareWithQueue(c, queueReq)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.InvalidRequest)
		return
	}
	resputil.Success(c, "cancel successfully")
}

func (mgr *DatasetMgr) cancelShareWithQueue(c *gin.Context, cancelQueueReq cancelSharedQueueReq) error {
	q := query.Account
	qd := query.AccountDataset
	_, err := q.WithContext(c).Where(q.ID.Eq(cancelQueueReq.QueueID)).First()
	if err != nil {
		return fmt.Errorf("queue not exist")
	}
	hqd, _ := qd.WithContext(c).Where(qd.AccountID.Eq(cancelQueueReq.QueueID), qd.DatasetID.Eq(cancelQueueReq.DatasetID)).First()
	if hqd == nil {
		return fmt.Errorf("the dataset was not shared with the queue")
	}
	if _, err := qd.WithContext(c).Delete(hqd); err != nil {
		return err
	}
	return nil
}

type DeleteDatasetReq struct {
	ID uint `uri:"id" binding:"required"`
}

// DeleteDataset godoc
//
//	@Summary		删除数据集
//	@Description	删除数据集
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			req	path		DeleteDatasetReq			true	"删除数据集ID"
//	@Success		200	{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400	{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/dataset/delete/{id} [delete]
func (mgr *DatasetMgr) DeleteDataset(c *gin.Context) {
	token := util.GetToken(c)
	var req DeleteDatasetReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("validate delete parameters failed, detail: %v", err))
		return
	}
	db := query.Use(query.GetDB())
	err := db.Transaction(func(tx *query.Query) error {
		d := tx.Dataset
		ud := tx.UserDataset
		qd := tx.AccountDataset
		dataset, err := d.WithContext(c).Where(d.ID.Eq(req.ID)).First()
		if err != nil {
			return err
		}
		if dataset.UserID != token.UserID && token.RolePlatform != model.RoleAdmin {
			return fmt.Errorf("you has no permission")
		}
		userDataset, err := ud.WithContext(c).Where(ud.DatasetID.Eq(req.ID)).Find()
		if err != nil {
			return err
		}
		queueDataset, err := qd.WithContext(c).Where(qd.DatasetID.Eq(req.ID)).Find()
		if err != nil {
			return err
		}
		if len(userDataset) > 0 {
			if _, err := ud.WithContext(c).Delete(userDataset...); err != nil {
				return err
			}
		}

		if len(queueDataset) > 0 {
			if _, err := qd.WithContext(c).Delete(queueDataset...); err != nil {
				return err
			}
		}

		if _, err := d.WithContext(c).Delete(dataset); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	} else {
		resputil.Success(c, "Deleted successfully")
	}
}

type UpdateDatasetreq struct {
	DatasetID uint     `json:"datasetID" binding:"required"`
	Name      string   `json:"name" binding:"required"`
	Describe  string   `json:"describe" binding:"required"`
	Tags      []string `json:"tags"`
	// Set to an empty string to clear the repository URL. Omit or use null to keep it.
	WebURL *string `json:"weburl,omitempty"`
	// Set this field to change the registered path within the caller's logical storage space.
	SelectedURL *string `json:"selectedUrl,omitempty"`
	// Deprecated: accepted and ignored. Use selectedUrl to change the storage path.
	URL string `json:"url,omitempty"`
}

func (req *UpdateDatasetreq) updatedStoragePath(c *gin.Context, token util.JWTMessage) (string, error) {
	if req.SelectedURL == nil {
		return "", nil
	}
	selected := strings.TrimLeft(*req.SelectedURL, "/")
	root, _, _ := strings.Cut(selected, "/")
	if (root != model.UserPath && root != model.AccountPath && root != model.PublicPath) ||
		!fs.ValidPath(selected) || strings.Contains(selected, `\`) {
		return "", bizerr.BadRequest.ParameterError.New("invalid selected dataset path")
	}
	storagePath, err := redirectDatasetURL(c, selected, token)
	if err != nil {
		return "", err
	}
	return storagePath, util.ValidateResourcePath(storagePath)
}

func datasetUpdateReclaimPaths(currentURL, selectedURL string) []string {
	var paths []string
	// Skip unusable legacy paths without trimming spaces that can identify a real directory.
	if currentPath, err := reclaim.StoragePath(currentURL); err == nil && strings.TrimSpace(currentPath) != "" {
		// An unchanged legacy collection root already blocks reclaim through its registration.
		if selectedURL == "" && util.IsBuiltInPublicCollectionRoot(currentPath) {
			return nil
		}
		paths = append(paths, currentPath)
	}
	if selectedURL != "" {
		paths = append(paths, selectedURL)
	}
	return paths
}

func setDatasetUpdatePath(changes map[string]any, dataset *model.Dataset, selectedURL string) {
	if selectedURL == "" {
		return
	}
	changes["url"] = selectedURL
	if dataset.Type == model.DataTypeShareFile {
		return
	}
	// The idle interval belongs to the directory. Update it atomically with a move.
	current, currentErr := reclaim.StoragePath(dataset.URL)
	selected, selectedErr := reclaim.StoragePath(selectedURL)
	if currentErr != nil || selectedErr != nil || current != selected {
		changes["reclaim_idle_since"] = time.Now().UTC()
	}
}

// swagger
// UpdateDataset godoc
//
//	@Summary		更新数据集
//	@Description	更新数据集
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			req	body		UpdateDatasetreq			true	"参数描述"
//	@Success		200	{object}	resputil.Response[string]	"成功返回值描述"
//	@Failure		400	{object}	resputil.Response[any]		"Request parameter error"
//	@Failure		409	{object}	resputil.Response[any]	"Dataset registration conflicts with storage reclaim or a concurrent update"
//	@Failure		500	{object}	resputil.Response[any]		"Other errors"
//	@Router			/v1/dataset/update [post]
func (mgr *DatasetMgr) UpdateDataset(c *gin.Context) {
	token := util.GetToken(c)
	var req UpdateDatasetreq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	d := query.Dataset
	dataset, err := d.WithContext(c).Where(d.ID.Eq(req.DatasetID)).First()
	if err != nil {
		resputil.Error(c, "this dataset not exist", resputil.InvalidRequest)
		return
	}
	if dataset.UserID != token.UserID && token.RolePlatform != model.RoleAdmin {
		resputil.Error(c, "you has no permission to update describe", resputil.InvalidRequest)
		return
	}
	url, err := req.updatedStoragePath(c, token)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	paths := datasetUpdateReclaimPaths(dataset.URL, url)
	ctx := c.Request.Context()
	use, err := reclaim.BeginUseWithDB(ctx, d.WithContext(ctx).UnderlyingDB(), reclaim.Reference{}, paths...)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	defer use.Release()
	tempExtra := dataset.Extra.Data()
	tempExtra.Tags = make([]string, 0, len(req.Tags))
	for _, tag := range req.Tags {
		if tag != autoDownloadTag {
			tempExtra.Tags = append(tempExtra.Tags, tag)
		}
	}
	if req.WebURL != nil {
		tempExtra.WebURL = req.WebURL
	}
	changes := map[string]any{
		"name":     req.Name,
		"describe": req.Describe,
		"extra":    datatypes.NewJSONType(tempExtra),
	}
	setDatasetUpdatePath(changes, dataset, url)
	update := d.WithContext(c).Where(d.ID.Eq(req.DatasetID))
	if reclaim.Protecting() {
		update = update.Where(d.URL.Eq(dataset.URL))
	}
	result, err := update.Updates(changes)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to update dataset"))
		return
	}
	if result.RowsAffected == 0 {
		resputil.HandleError(c, bizerr.Conflict.ResourceStatusError.New("Dataset registration changed. Reload it and try again."))
		return
	}
	resputil.Success(c, "Successfully update dataset describe")
}

type DatasetGetReq struct {
	DatasetID uint `uri:"datasetId" binding:"required"`
}

type UserDatasetGetResp struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

// ListUsersOutOfDataset godoc
//
//	@Summary		没有该数据集权限的用户列表
//	@Description	没有该数据集权限的用户列表
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			req	path		DatasetGetReq			true	"数据集ID"
//	@Success		200	{object}	resputil.Response[[]DatasetUserCandidate]	"成功返回值描述"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/dataset/{datasetId}/usersNotIn [get]
func (mgr *DatasetMgr) ListUsersOutOfDataset(c *gin.Context) {
	var req DatasetGetReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("get users out of dataset failed, detail: %v", err))
		return
	}
	dataset, err := visibleDataset(c, req.DatasetID).First()
	if err != nil {
		resputil.Error(c, "this dataset not exist", resputil.InvalidRequest)
		return
	}
	u := query.User
	ud := query.UserDataset
	var uids []uint
	if err := ud.WithContext(c.Request.Context()).Select(ud.UserID).Where(ud.DatasetID.Eq(dataset.ID)).Scan(&uids); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to scan user IDs: %v", err), resputil.NotSpecified)
		return
	}
	resp := make([]DatasetUserCandidate, 0)
	if err := u.WithContext(c.Request.Context()).Where(u.Status.Eq(uint8(model.StatusActive))).
		Where(u.ID.NotIn(uids...)).Distinct().Select(u.ID, u.Name, u.Nickname).Scan(&resp); err != nil {
		resputil.Error(c, fmt.Sprintf("Get UserDataset failed, detail: %v", err), resputil.NotSpecified)
		return
	}
	for i := range resp {
		resp[i].Nickname = visibleUserNickname(c, resp[i].ID, resp[i].Name, resp[i].Nickname)
	}
	resputil.Success(c, resp)
}

// DatasetUserCandidate contains only the canonical fields required by the sharing picker.
type DatasetUserCandidate struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	Nickname string `json:"nickname"`
}

type UserOfDatasetResp struct {
	Nickname       string                                  `json:"-"`
	ID             uint                                    `json:"id"`
	Name           string                                  `json:"name"`
	IsOwner        bool                                    `json:"isowner"`
	EmployeeNumber *string                                 `json:"-"`
	UserInfo       datatypes.JSONType[model.UserAttribute] `json:"userInfo"`
}

// 函数名称 ListUserOfDataset
//
//	@Summary		获取该数据集共享用户
//	@Description	获取该数据集共享用户
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			req	path		DatasetGetReq			true	"数据集ID"
//	@Success		200	{object}	resputil.Response[[]UserOfDatasetResp]	"Shared users"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/dataset/{datasetId}/usersIn [get]
//	@Router			/v1/dataset/{datasetId}/users [get]
func (mgr *DatasetMgr) ListUserOfDataset(c *gin.Context) {
	var req DatasetGetReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("get dataset failed, detail: %v", err))
		return
	}
	dataset, err := visibleDataset(c, req.DatasetID).First()
	if err != nil {
		resputil.Error(c, "this dataset not exist", resputil.InvalidRequest)
		return
	}
	u, ud := query.User, query.UserDataset
	db := u.WithContext(c.Request.Context()).Join(ud, ud.UserID.EqCol(u.ID)).
		Where(ud.DatasetID.Eq(dataset.ID), ud.DeletedAt.IsNull(), u.DeletedAt.IsNull())
	resp := make([]UserOfDatasetResp, 0)
	err = db.
		Distinct().
		Select(u.ID, u.Name, u.Nickname, u.EmployeeNumber, u.Attributes.As("user_info")).
		Order(u.ID.Asc()).
		Scan(&resp)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to get dataset shared users"))
		return
	}
	for i := range resp {
		resp[i].IsOwner = resp[i].ID == dataset.UserID
		attributes := resp[i].UserInfo.Data()
		attributes.EmployeeNumber = resp[i].EmployeeNumber
		resp[i].UserInfo = datatypes.NewJSONType(visibleUserAttributes(c, resp[i].ID, resp[i].Name, resp[i].Nickname, &attributes))
	}
	resputil.Success(c, resp)
}

type QueueDatasetGetResp struct {
	ID         uint                                    `json:"id"`
	Nickname   string                                  `json:"name"`
	Attributes datatypes.JSONType[model.UserAttribute] `json:"attributes"`
}

// ListQueuesOutOfDataset godoc
//
//	@Summary		没有该数据集权限的队列列表
//	@Description	没有该数据集权限的队列列表
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			req	path		DatasetGetReq			true	"数据集ID"
//	@Success		200	{object}	resputil.Response[any]	"成功返回值描述"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/dataset/{datasetId}/queuesNotIn [get]
func (mgr *DatasetMgr) ListQueuesOutOfDataset(c *gin.Context) {
	var req DatasetGetReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("get queues out of dataset failed, detail: %v", err))
		return
	}
	dataset, err := visibleDataset(c, req.DatasetID).First()
	if err != nil {
		resputil.Error(c, "this dataset not exist", resputil.InvalidRequest)
		return
	}
	q := query.Account
	qd := query.AccountDataset
	var qids []uint
	if err := qd.WithContext(c.Request.Context()).Select(qd.AccountID).Where(qd.DatasetID.Eq(dataset.ID)).Scan(&qids); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to scan queue IDs: %v", err), resputil.NotSpecified)
		return
	}
	var resp []QueueDatasetGetResp
	exec := q.WithContext(c.Request.Context()).Where(q.ID.NotIn(qids...)).Distinct()
	if err := exec.Scan(&resp); err != nil {
		resputil.Error(c, fmt.Sprintf("Get QueueDataset failed, detail: %v", err), resputil.NotSpecified)
		return
	}
	resputil.Success(c, resp)
}

// 函数名称 ListQueueOfDataset
//
//	@Summary		数据集的共享队列
//	@Description	数据集的共享队列
//	@Tags			Dataset
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			req	path		DatasetGetReq			true	"数据集ID"
//	@Success		200	{object}	resputil.Response[any]	"成功返回值描述"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/dataset/{datasetId}/queuesIn [get]
//	@Router			/v1/dataset/{datasetId}/queues [get]
func (mgr *DatasetMgr) ListQueueOfDataset(c *gin.Context) {
	var req DatasetGetReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("get queues of dataset failed, detail: %v", err))
		return
	}
	q := query.Account
	qd := query.AccountDataset
	dataset, err := visibleDataset(c, req.DatasetID).First()
	if err != nil {
		resputil.Error(c, "this dataset not exist", resputil.InvalidRequest)
		return
	}
	var qids []uint
	if err := qd.WithContext(c.Request.Context()).Select(qd.AccountID).Where(qd.DatasetID.Eq(dataset.ID)).Distinct().Scan(&qids); err != nil {
		resputil.Error(c, fmt.Sprintf("Failed to scan queue IDs: %v", err), resputil.NotSpecified)
		return
	}
	var resp []QueueDatasetGetResp
	exec := q.WithContext(c.Request.Context()).Where(q.ID.In(qids...)).Distinct()
	if err := exec.Scan(&resp); err != nil {
		resputil.Error(c, fmt.Sprintf("Get QueueDataset failed, detail: %v", err), resputil.NotSpecified)
		return
	}
	resputil.Success(c, resp)
}

// visibleDataset restricts detail and sharing reads to the dataset's owner,
// a platform administrator, or a user with a direct or account grant.
func visibleDataset(c *gin.Context, id uint) query.IDatasetDo {
	ctx := c.Request.Context()
	token := util.GetToken(c)
	d := query.Dataset
	row := d.WithContext(ctx).Where(d.ID.Eq(id))
	if token.RolePlatform == model.RoleAdmin {
		return row
	}
	return row.Where(field.Or(d.UserID.Eq(token.UserID), datasetShareCondition(ctx, token)))
}

func sharedDatasets(ctx context.Context, token util.JWTMessage) query.IDatasetDo {
	return query.Dataset.WithContext(ctx).Where(datasetShareCondition(ctx, token))
}

func datasetShareCondition(ctx context.Context, token util.JWTMessage) field.Expr {
	d := query.Dataset
	ud := query.UserDataset
	ad := query.AccountDataset
	userGrants := ud.WithContext(ctx).Select(ud.DatasetID).Where(ud.UserID.Eq(token.UserID))
	accountGrants := ad.WithContext(ctx).Select(ad.DatasetID).
		Where(ad.AccountID.In(model.DefaultAccountID, token.AccountID))
	datasetID := d.WithContext(ctx).Columns(d.ID)
	return field.Or(datasetID.In(userGrants), datasetID.In(accountGrants))
}

// deduplicateDownloadedDatasets keeps one canonical row for a downloaded
// logical resource. It deliberately does not merge user-created resources,
// which may legitimately reuse a name at different storage paths. Prefer the
// lowest ID because it is the original row and is most likely to carry existing
// sharing associations.
func deduplicateDownloadedDatasets(
	datasets []*model.Dataset, downloadedResourceKeys map[string]struct{},
) []*model.Dataset {
	result := make([]*model.Dataset, 0, len(datasets))
	positions := make(map[string]int, len(datasets))
	for _, dataset := range datasets {
		key := string(dataset.Type) + "\x00" + strings.ToLower(strings.TrimSpace(dataset.Name))
		if _, downloaded := downloadedResourceKeys[key]; !downloaded {
			result = append(result, dataset)
			continue
		}
		position, exists := positions[key]
		if !exists {
			positions[key] = len(result)
			result = append(result, dataset)
			continue
		}
		if dataset.ID < result[position].ID {
			result[position] = dataset
		}
	}
	return result
}

func convertDataset(c *gin.Context, dataset *model.Dataset) DatasetResp {
	responses, err := convertDatasetBatch(c, []*model.Dataset{dataset}, false)
	if err != nil || len(responses) == 0 {
		return baseDatasetResp(dataset)
	}
	return responses[0]
}

func convertDatasetBatch(c *gin.Context, datasets []*model.Dataset, legacyList bool) ([]DatasetResp, error) {
	return resolveDatasetMetadata(c, datasets, legacyList, true)
}

//nolint:gocyclo // Batch enrichment deliberately keeps legacy and source-table fallback in one pass.
func resolveDatasetMetadata(c *gin.Context, datasets []*model.Dataset, legacyList, includeLogos bool) ([]DatasetResp, error) {
	names := make([]string, 0, len(datasets))
	seenNames := make(map[string]struct{}, len(datasets))
	for _, dataset := range datasets {
		if dataset.Type != model.DataTypeModel && dataset.Type != model.DataTypeDataset {
			continue
		}
		if _, exists := seenNames[dataset.Name]; exists {
			continue
		}
		seenNames[dataset.Name] = struct{}{}
		names = append(names, dataset.Name)
	}

	downloadsByResource := make(map[string]*model.ModelDownload, len(names))
	downloadedResourceKeys := make(map[string]struct{}, len(names))
	if len(names) > 0 {
		q := query.ModelDownload
		downloads, err := q.WithContext(c.Request.Context()).
			Where(q.Name.In(names...), q.Status.Eq(string(model.ModelDownloadStatusReady))).
			Order(q.UpdatedAt.Desc()).
			Find()
		if err != nil {
			return nil, err
		}
		for _, download := range downloads {
			key := resourceMetadataKey(download.Name, string(download.Category))
			if _, exists := downloadsByResource[key]; !exists {
				downloadsByResource[key] = download
			}
			if legacyList {
				downloadedResourceKeys[resourceMetadataKey(
					strings.ToLower(strings.TrimSpace(download.Name)), string(download.Category),
				)] = struct{}{}
			}
		}
	}
	// The historical list keeps the first position and the lowest visible ID.
	// All complete arrays also retain Go's Unicode name comparison.
	if legacyList {
		datasets = deduplicateDownloadedDatasets(datasets, downloadedResourceKeys)
	}
	sourceIDs := make([]uint, 0, len(datasets))
	for _, dataset := range datasets {
		if dataset.ModelDatasetSourceID != nil {
			sourceIDs = append(sourceIDs, *dataset.ModelDatasetSourceID)
		}
	}
	sourcesByID := make(map[uint]*model.ModelDatasetSource, len(sourceIDs))
	if len(sourceIDs) > 0 {
		var sources []*model.ModelDatasetSource
		if err := query.Q.DB().WithContext(c.Request.Context()).Where("id IN ?", sourceIDs).Find(&sources).Error; err != nil {
			return nil, err
		}
		for _, source := range sources {
			sourcesByID[source.ID] = source
		}
	}
	var logoSourceIDs map[string]uint
	if includeLogos {
		logoKeys := make(map[string]struct{}, len(datasets)+len(downloadsByResource))
		for _, dataset := range datasets {
			if key := normalizedOrganizationLogoKey("", dataset.Name); key != "" {
				logoKeys[key] = struct{}{}
			}
		}
		for _, download := range downloadsByResource {
			if key := downloadOrganizationLogoKey(download); key != "" {
				logoKeys[key] = struct{}{}
			}
		}
		var err error
		logoSourceIDs, err = loadOrganizationLogoSourceIDs(c, sourcesByID, logoKeys)
		if err != nil {
			return nil, err
		}
	}

	responses := make([]DatasetResp, 0, len(datasets))
	for _, dataset := range datasets {
		resp := baseDatasetResp(dataset)
		if dataset.ModelDatasetSourceID != nil && sourcesByID[*dataset.ModelDatasetSourceID] != nil {
			source := sourcesByID[*dataset.ModelDatasetSourceID]
			enrichDatasetRespFromSource(&resp, source, logoSourceIDs[organizationLogoKey(source)])
		} else if download := downloadsByResource[resourceMetadataKey(dataset.Name, string(dataset.Type))]; download != nil {
			enrichDatasetResp(&resp, download, logoSourceIDs[downloadOrganizationLogoKey(download)])
		} else if logoSourceID := logoSourceIDs[normalizedOrganizationLogoKey("", dataset.Name)]; logoSourceID != 0 {
			resp.Organization = strings.SplitN(dataset.Name, "/", 2)[0]
			resp.OrganizationURL = fmt.Sprintf("/api/dataset/source-logo/%d", logoSourceID)
		}
		responses = append(responses, resp)
	}
	return responses, nil
}

func organizationLogoKey(source *model.ModelDatasetSource) string {
	return normalizedOrganizationLogoKey(source.Organization, source.RepositoryID)
}

func downloadOrganizationLogoKey(download *model.ModelDownload) string {
	return normalizedOrganizationLogoKey(download.Organization, download.Name)
}

func normalizedOrganizationLogoKey(organization, repositoryID string) string {
	organization = strings.TrimSpace(organization)
	if organization == "" {
		parts := strings.SplitN(strings.TrimSpace(repositoryID), "/", 2)
		if len(parts) < 2 {
			return ""
		}
		organization = parts[0]
	}
	return strings.ToLower(organization)
}

// loadOrganizationLogoSourceIDs lets repositories from the same organization reuse one
// platform-cached logo. Historical source rows may contain LogoURL but no LogoData because
// they were refreshed before binary logo caching was enabled.
func loadOrganizationLogoSourceIDs(
	c *gin.Context,
	sourcesByID map[uint]*model.ModelDatasetSource,
	additionalKeys map[string]struct{},
) (map[string]uint, error) {
	result := make(map[string]uint)
	missingKeys := make(map[string]struct{})
	for _, source := range sourcesByID {
		key := organizationLogoKey(source)
		if key == "" {
			continue
		}
		if len(source.LogoData) > 0 {
			result[key] = source.ID
		} else {
			missingKeys[key] = struct{}{}
		}
	}
	for key := range additionalKeys {
		if key != "" && result[key] == 0 {
			missingKeys[key] = struct{}{}
		}
	}
	if len(missingKeys) == 0 {
		return result, nil
	}

	organizations := make([]string, 0, len(missingKeys))
	for key := range missingKeys {
		if result[key] == 0 {
			organizations = append(organizations, key)
		}
	}
	if len(organizations) == 0 {
		return result, nil
	}

	var cachedSources []model.ModelDatasetSource
	if err := query.GetDB().WithContext(c.Request.Context()).
		Where("LOWER(organization) IN ? AND octet_length(logo_data) > 0", organizations).
		Order("updated_at DESC").
		Find(&cachedSources).Error; err != nil {
		return nil, err
	}
	for i := range cachedSources {
		key := organizationLogoKey(&cachedSources[i])
		if result[key] == 0 {
			result[key] = cachedSources[i].ID
		}
	}
	return result, nil
}

func enrichDatasetRespFromSource(resp *DatasetResp, source *model.ModelDatasetSource, logoSourceID uint) {
	resp.DownloadCount = int(source.Downloads)
	resp.Likes = source.Likes
	resp.Source = string(source.Provider)
	resp.Organization = source.Organization
	if resp.Organization == "" {
		resp.Organization = strings.SplitN(source.RepositoryID, "/", 2)[0]
	}
	if logoSourceID != 0 {
		resp.OrganizationURL = fmt.Sprintf("/api/dataset/source-logo/%d", logoSourceID)
	}
	resp.DisplayName = source.DisplayName
	resp.Readme = source.Readme
	resp.License = source.License
	resp.Task = source.Task
	resp.Library = source.Library
	resp.ModelType = source.ModelType
	resp.ParameterCount = source.ParameterCount
	resp.SourcePrivate = source.Private
	resp.SourceGated = source.Gated
	resp.LoginRequired = source.LoginRequired
	resp.SourceCreatedAt = source.SourceCreatedAt
	resp.SourceUpdatedAt = source.SourceUpdatedAt
	extra := resp.Extra.Data()
	filteredTags := extra.Tags[:0]
	for _, tag := range extra.Tags {
		if tag != autoDownloadTag {
			filteredTags = append(filteredTags, tag)
		}
	}
	extra.Tags = filteredTags
	if extra.WebURL == nil && source.RepositoryURL != "" {
		extra.WebURL = &source.RepositoryURL
	}
	resp.Extra = datatypes.NewJSONType(extra)
}

func resourceMetadataKey(name, category string) string {
	return category + "\x00" + name
}

func baseDatasetResp(dataset *model.Dataset) DatasetResp {
	return DatasetResp{
		Name:       dataset.Name,
		Describe:   dataset.Describe,
		URL:        logicalDatasetStoragePath(dataset.URL),
		ID:         dataset.ID,
		CreatedAt:  dataset.CreatedAt,
		UpdatedAt:  dataset.UpdatedAt,
		Type:       dataset.Type,
		MountCount: dataset.MountCount,
		SizeBytes:  dataset.SizeBytes,
		Extra:      dataset.Extra,
		UserInfo: model.UserInfo{
			Username: dataset.User.Name,
			Nickname: dataset.User.Nickname,
		},
	}
}

func logicalDatasetStoragePath(rawURL string) string {
	prefixes := config.GetConfig().Storage.Prefix
	mappings := []struct {
		physical string
		logical  string
	}{
		{physical: prefixes.Public, logical: model.PublicPath},
		{physical: prefixes.Account, logical: model.AccountPath},
		{physical: prefixes.User, logical: model.UserPath},
	}
	for _, mapping := range mappings {
		if logical, matched := modeldataset.LogicalStoragePath(rawURL, mapping.logical, mapping.physical); matched {
			return logical
		}
	}
	return rawURL
}

func enrichDatasetResp(resp *DatasetResp, download *model.ModelDownload, logoSourceID uint) {
	if resp.SizeBytes == 0 {
		resp.SizeBytes = download.SizeBytes
	}
	resp.DownloadCount = download.ReferenceCount
	if download.SourceDownloads > 0 {
		resp.DownloadCount = int(download.SourceDownloads)
	}
	resp.Likes = download.SourceLikes
	resp.Source = string(download.Source)
	extra := resp.Extra.Data()
	filteredTags := extra.Tags[:0]
	for _, tag := range extra.Tags {
		if tag != autoDownloadTag {
			filteredTags = append(filteredTags, tag)
		}
	}
	extra.Tags = filteredTags
	if extra.WebURL == nil {
		sourceURL := sourceURLForDownload(download)
		extra.WebURL = &sourceURL
	}
	resp.Extra = datatypes.NewJSONType(extra)
	resp.Organization = download.Organization
	if logoSourceID != 0 {
		resp.OrganizationURL = fmt.Sprintf("/api/dataset/source-logo/%d", logoSourceID)
	}
	resp.DisplayName = download.DisplayName
	resp.Readme = download.SourceReadme
	resp.License = download.License
	resp.Task = download.Task
	resp.Library = download.Library
	resp.ModelType = download.ModelType
	resp.ParameterCount = download.ParameterCount
	resp.SourcePrivate = download.SourcePrivate
	resp.SourceGated = download.SourceGated
	resp.LoginRequired = download.SourceLoginRequired
	resp.SourceCreatedAt = download.SourceCreatedAt
	if resp.Organization == "" {
		resp.Organization = strings.SplitN(download.Name, "/", 2)[0]
	}
	if download.SourceUpdatedAt != nil {
		resp.SourceUpdatedAt = download.SourceUpdatedAt
	}
}

type adminDatasetListPageQuery struct {
	Page     int    `form:"page,default=1" binding:"min=1"`
	PageSize int    `form:"page_size,default=10" binding:"min=1,max=200"`
	Search   string `form:"search"`
	Sort     string `form:"sort"`
}

var adminDatasetTypes = map[string]struct{}{
	string(model.DataTypeDataset):   {},
	string(model.DataTypeModel):     {},
	string(model.DataTypeShareFile): {},
}

var adminDatasetSortFields = map[string]string{
	"name":       "name",
	"type":       "type",
	"createdAt":  "created_at",
	"updatedAt":  "updated_at",
	"mountCount": "mount_count",
}

func bindAdminDatasetListPageQuery(c *gin.Context) (adminDatasetListPageQuery, []string, error) {
	var request adminDatasetListPageQuery
	if err := c.ShouldBindQuery(&request); err != nil {
		return adminDatasetListPageQuery{}, nil, bizerr.BadRequest.ParameterError.Wrap(err, "invalid admin dataset list query")
	}
	var err error
	request.Search, err = pagination.NormalizePageQuery(request.Search, request.Page, request.PageSize)
	if err != nil {
		return adminDatasetListPageQuery{}, nil, err
	}

	types := c.QueryArray("type")
	seenTypes := make(map[string]struct{}, len(types))
	validTypes := make([]string, 0, len(types))
	for _, value := range types {
		if _, ok := adminDatasetTypes[value]; !ok {
			return adminDatasetListPageQuery{}, nil, bizerr.BadRequest.ParameterError.New(fmt.Sprintf("unsupported dataset type %q", value))
		}
		if _, seen := seenTypes[value]; seen {
			continue
		}
		seenTypes[value] = struct{}{}
		validTypes = append(validTypes, value)
	}

	request.Sort, err = pagination.DefaultAndValidateSort(request.Sort, "-updatedAt", adminDatasetSortFields)
	if err != nil {
		return adminDatasetListPageQuery{}, nil, err
	}
	return request, validTypes, nil
}

func adminDatasetSortClauses(sortValue string) []string {
	return pagination.SortClauses(sortValue, adminDatasetSortFields, "id DESC")
}

// GetAllDataset returns all datasets visible to administrators in the shared page shape.
//
//	@Summary	管理员分页获取所有数据资源
//	@Description	按类型、搜索和排序条件过滤后分页返回数据资源
//	@Description	Supplying page or page_size returns a page; omitting both preserves the complete legacy array on the same route.
//	@Tags		Dataset
//	@Produce	json
//	@Security	Bearer
//	@Param		page		query	int		false	"Page number"
//	@Param		page_size	query	int		false	"Page size, 1-200"
//	@Param		search		query	string	false	"Search name or description"
//	@Param		type		query	string	false	"Filter by type; repeatable"
//	@Param		sort		query	string	false	"Sort fields"
//	@Success	200	{object}	resputil.Response[resputil.Page[DatasetResp]]
//	@Failure	400	{object}	resputil.Response[any]
//	@Failure	500	{object}	resputil.Response[any]
//	@Router		/v1/admin/dataset/alldataset [get]
func (mgr *DatasetMgr) GetAllDataset(c *gin.Context) {
	request, types, err := bindAdminDatasetListPageQuery(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}

	offset, limit := pagination.Bounds(c.Request.URL.Query(), request.Page, request.PageSize)
	db := query.Dataset.WithContext(c.Request.Context()).UnderlyingDB().Model(&model.Dataset{})
	db = datasetservice.ScopeForList(db, limit, useLegacyDatasetOrder(c, request.Search != ""))
	if len(types) > 0 {
		db = db.Where("type IN ?", types)
	}
	if request.Search != "" {
		pattern := util.ContainsPattern(request.Search)
		db = db.Where("(LOWER(name) LIKE ? ESCAPE '\\' OR LOWER(describe) LIKE ? ESCAPE '\\')", pattern, pattern)
	}
	for _, clause := range adminDatasetSortClauses(request.Sort) {
		db = db.Order(clause)
	}

	var total int64
	datasets := make([]*model.Dataset, 0)
	readErrorMessage := "list admin datasets failed"
	err = pagination.WithListSnapshot(db, limit >= 0, func(scoped *gorm.DB) error {
		if limit >= 0 {
			if err := scoped.Count(&total).Error; err != nil {
				readErrorMessage = "count admin datasets failed"
				return err
			}
		}
		return scoped.Preload("User").Offset(offset).Limit(limit).Find(&datasets).Error
	})
	if err != nil {
		klog.Errorf("%s: %v", readErrorMessage, err)
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, readErrorMessage))
		return
	}

	result, err := convertDatasetBatch(c, datasets, limit < 0)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "enrich admin datasets failed"))
		return
	}
	if limit < 0 {
		resputil.Success(c, result)
		return
	}
	resputil.Success(c, resputil.NewPage(result, total, request.Page, request.PageSize))
}
