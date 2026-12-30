package image

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/pagination"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

// UserRemoveKanikoByID godoc
//
//	@Summary		删除或取消镜像制作任务（批量）
//	@Description	Cancel active builds or delete terminal builds with or without their artifacts. Omit action to choose by status.
//	@Tags			ImagePack
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body	DeleteKanikoByIDListRequest	true	"Build IDs and optional action"
//	@Failure		409	{object}	resputil.Response[any]
//	@Router			/v1/images/remove [POST]
func (mgr *ImagePackMgr) UserRemoveKanikoByID(c *gin.Context) {
	mgr.handleImageBuildRemoval(c, false)
}

// AdminRemoveKanikoByIDList godoc
//
//	@Summary		管理员模式下删除或取消镜像制作任务（批量）
//	@Description	Cancel active builds or delete terminal builds as an administrator. Omit action to choose by status.
//	@Tags			ImagePack
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			request	body	DeleteKanikoByIDListRequest	true	"Build IDs and optional action"
//	@Failure		409	{object}	resputil.Response[any]
//	@Router			/v1/admin/images/remove [POST]
func (mgr *ImagePackMgr) AdminRemoveKanikoByIDList(c *gin.Context) {
	mgr.handleImageBuildRemoval(c, true)
}

type imageBuildRemovalAction string

const (
	cancelImageBuild       imageBuildRemovalAction = "cancel"
	deleteImageBuild       imageBuildRemovalAction = "delete"
	deleteImageBuildRecord imageBuildRemovalAction = "delete-record"
)

func (mgr *ImagePackMgr) handleImageBuildRemoval(c *gin.Context, isAdminMode bool) {
	var req DeleteKanikoByIDListRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err,
			"Provide build IDs and an optional cancel, delete or delete-record action."))
		return
	}
	if err := mgr.applyImageBuildRemoval(c, isAdminMode, req); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "")
}

func (mgr *ImagePackMgr) applyImageBuildRemoval(c *gin.Context, isAdminMode bool, req DeleteKanikoByIDListRequest) error {
	if len(req.IDList) == 0 {
		return bizerr.BadRequest.ParameterError.New("Provide at least one image build ID.")
	}
	userID := util.GetToken(c).UserID
	builds := make([]*model.Kaniko, 0, len(req.IDList))
	seen := make(map[uint]struct{}, len(req.IDList))
	for _, id := range req.IDList {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		build, err := findKanikoForRemoval(c, isAdminMode, id, userID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return bizerr.NotFound.DataBaseNotFound.New("Image build not found.")
		}
		if err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Unable to read image build.")
		}
		if build.DeletedAt.Valid {
			continue
		}
		if err := validateImageBuildRemoval(buildRemovalAction(req.Action, build.Status), build); err != nil {
			return err
		}
		builds = append(builds, build)
	}
	for _, build := range builds {
		switch buildRemovalAction(req.Action, build.Status) {
		case cancelImageBuild:
			if err := mgr.cancelBuild(c, build); err != nil {
				return err
			}
		case deleteImageBuildRecord:
			k := query.Kaniko
			if _, err := k.WithContext(c).Where(k.ID.Eq(build.ID)).Delete(); err != nil {
				return bizerr.Internal.DatabaseError.Wrap(err, "Unable to delete the image build record.")
			}
		case deleteImageBuild:
			if err := mgr.deleteKaniko(c, build); err != nil {
				return err
			}
		}
	}
	return nil
}

func (mgr *ImagePackMgr) cancelBuild(c *gin.Context, build *model.Kaniko) error {
	err := mgr.imagePacker.DeleteJob(c, build.ImagePackName, UserNameSpace)
	if err == nil {
		return nil
	}
	if _, ok := bizerr.FromError(err); ok {
		return err
	}
	return bizerr.Internal.K8sServiceError.Wrap(err, "Unable to cancel image build.")
}

func validateImageBuildRemoval(action imageBuildRemovalAction, build *model.Kaniko) error {
	status := build.Status
	switch action {
	case cancelImageBuild:
		if isTerminalImageBuild(status) {
			return bizerr.Conflict.ResourceStatusError.New("The image build has already ended and cannot be canceled.")
		}
	case deleteImageBuild, deleteImageBuildRecord:
		if !isTerminalImageBuild(status) {
			return bizerr.Conflict.ResourceStatusError.New("Cancel the active image build before deleting it.")
		}
		if action == deleteImageBuild && status == model.BuildJobFinished && !hasPublishedDigest(build) {
			return bizerr.Conflict.ResourceStatusError.New(
				"The published digest is unknown. Delete the version from the Harbor inventory or remove only the build record.")
		}
	default:
		return bizerr.BadRequest.InvalidRequest.New("Unknown image build action.")
	}
	return nil
}

func isTerminalImageBuild(status model.BuildStatus) bool {
	return status == model.BuildJobFinished || status == model.BuildJobFailed || status == model.BuildJobCanceled
}

func findKanikoForRemoval(c *gin.Context, isAdminMode bool, kanikoID, userID uint) (*model.Kaniko, error) {
	k := query.Kaniko
	q := k.WithContext(c).Unscoped().Where(k.ID.Eq(kanikoID))
	if !isAdminMode {
		q = q.Where(k.UserID.Eq(userID))
	}
	return q.First()
}

func buildRemovalAction(action imageBuildRemovalAction, status model.BuildStatus) imageBuildRemovalAction {
	if action != "" {
		return action
	}
	if isTerminalImageBuild(status) {
		return deleteImageBuild
	}
	return cancelImageBuild
}

func (mgr *ImagePackMgr) deleteKaniko(c *gin.Context, build *model.Kaniko) error {
	return withHarborOwner(c.Request.Context(), build.UserID, func(tx *gorm.DB, owner model.User) error {
		if build.Status == model.BuildJobFinished {
			registry := strings.TrimPrefix(mgr.imageRegistry.GetHarborIP(), "https://")
			username, repository, _, ok := personalHarborLink(registry, build.ImageLink)
			if !ok || username != owner.Name {
				return bizerr.Conflict.ResourceStatusError.New("The build does not point to its owner's Harbor project.")
			}
			if err := mgr.deleteBuildArtifact(tx, build, username, repository); err != nil {
				return err
			}
		}
		if err := tx.Delete(build).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Unable to delete the image build record.")
		}
		return nil
	})
}

// A second finished build may still reference this artifact. Legacy records
// have no digest, so keep the artifact if they share the original link.
func (mgr *ImagePackMgr) deleteBuildArtifact(tx *gorm.DB, build *model.Kaniko, username, repository string) error {
	var remaining int64
	err := tx.Model(&model.Kaniko{}).
		Where("id <> ? AND status = ? AND image_link = ?", build.ID, model.BuildJobFinished, build.ImageLink).
		Where("published_digest = ? OR published_digest IS NULL OR published_digest = ''", *build.PublishedDigest).
		Count(&remaining).Error
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "Unable to check other builds for this artifact.")
	}
	if remaining > 0 {
		var ids []uint
		if err := tx.Model(&model.Image{}).Where("image_pack_name = ?", build.ImagePackName).Pluck("id", &ids).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Unable to read image registrations for the build.")
		}
		return removeImageRegistrations(tx, ids)
	}
	target := DeleteHarborImageRequest{Repository: repository, Digest: *build.PublishedDigest, Action: "version"}
	return mgr.deleteHarborVersion(tx, username, target, build.ImagePackName)
}

func hasPublishedDigest(build *model.Kaniko) bool {
	return build.PublishedDigest != nil && harborDigestPattern.MatchString(*build.PublishedDigest)
}

// UserGetKanikoByImagePackName godoc
//
// @Summary Get a visible image build
// @Description Owners receive full build details. Public and shared image readers receive configuration without pod or node information.
// @Tags ImagePack
// @Produce json
// @Security Bearer
// @Param name query string true "Image build name"
// @Success 200 {object} resputil.Response[GetKanikoResponse]
// @Failure 400,403,404,500 {object} resputil.Response[any]
// @Router /v1/images/getbyname [get]
func (mgr *ImagePackMgr) UserGetKanikoByImagePackName(c *gin.Context) {
	mgr.getKanikoByImagePackName(c, false)
}

// AdminGetKanikoByImagePackName godoc
//
// @Summary Get any image build as an administrator
// @Description Returns full build configuration and pod information through the admin route.
// @Tags ImagePack
// @Produce json
// @Security Bearer
// @Param name query string true "Image build name"
// @Success 200 {object} resputil.Response[GetKanikoResponse]
// @Failure 400,403,404,500 {object} resputil.Response[any]
// @Router /v1/admin/images/getbyname [get]
func (mgr *ImagePackMgr) AdminGetKanikoByImagePackName(c *gin.Context) {
	mgr.getKanikoByImagePackName(c, true)
}

func (mgr *ImagePackMgr) getKanikoByImagePackName(c *gin.Context, admin bool) {
	var req GetKanikoRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "Image build name is required"))
		return
	}
	token := util.GetToken(c)
	kaniko, canManage, err := service.NewImageBuildDetailService(query.Q).Get(
		c, req.ImagePackName, token.UserID, token.AccountID, admin,
	)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	response := GetKanikoResponse{
		ID:               kaniko.ID,
		ImageLink:        kaniko.ImageLink,
		Status:           kaniko.Status,
		BuildSource:      kaniko.BuildSource,
		CreatedAt:        kaniko.CreatedAt,
		ImagePackName:    kaniko.ImagePackName,
		CanManage:        canManage,
		CanViewBuildLogs: canManage,
	}
	if kaniko.Description != nil {
		response.Description = *kaniko.Description
	}
	if kaniko.Dockerfile != nil {
		response.Dockerfile = *kaniko.Dockerfile
	}
	if canManage {
		response.PublishedDigest = kaniko.PublishedDigest
		response.PodName, response.PodNameSpace, response.NodeName = mgr.getBuildPodName(c, kaniko.ImagePackName)
	}
	resputil.Success(c, response)
}

// GetKanikoTemplateByImagePackName godoc
//
//	@Summary		获取imagepack的模板信息
//	@Description	获取imagepackname，搜索到imagepack的模板信息
//	@Tags			ImagePack
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	query	string	true	"获取ImagePack的name"
//	@Router			/v1/images/get [GET]
func (mgr *ImagePackMgr) GetKanikoTemplateByImagePackName(c *gin.Context) {
	var req GetKanikoRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		msg := fmt.Sprintf("validate image get parameters failed, err %v", err)
		resputil.BadRequestError(c, msg)
		return
	}
	kaniko, err := mgr.findCurrentUserKaniko(c, req.ImagePackName, 0)
	if err != nil {
		msg := fmt.Sprintf("fetch kaniko by name failed, err %v", err)
		resputil.BadRequestError(c, msg)
		return
	}

	resputil.Success(c, kaniko.Template)
}

// GetImagepackPodName godoc
//
//	@Summary		获取镜像构建Pod名称
//	@Description	根据ID获取镜像构建Pod名称和命名空间
//	@Tags			ImagePack
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id	query	uint	true	"镜像构建任务ID"
//	@Router			/v1/images/podname [GET]
func (mgr *ImagePackMgr) GetImagepackPodName(c *gin.Context) {
	var req GetKanikoPodRequest
	var err error
	if err = c.ShouldBindQuery(&req); err != nil {
		msg := fmt.Sprintf("validate image get parameters failed, err %v", err)
		resputil.BadRequestError(c, msg)
		return
	}
	if _, err = mgr.findCurrentUserKaniko(c, "", req.ID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("permission denied to view this image build"))
			return
		}
		klog.Errorf("fetch kaniko pod failed, id: %d, err: %v", req.ID, err)
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "fetch kaniko pod failed"))
		return
	}
	podName, podNameSpace, nodeName := mgr.getPodName(c, req.ID)
	resp := GetKanikoPodResponse{
		PodName:      podName,
		PodNameSpace: podNameSpace,
		NodeName:     nodeName,
	}
	resputil.Success(c, resp)
}

func (mgr *ImagePackMgr) findCurrentUserKaniko(c *gin.Context, imagePackName string, id uint) (*model.Kaniko, error) {
	kanikoQuery := query.Kaniko
	q := kanikoQuery.WithContext(c).Where(kanikoQuery.UserID.Eq(util.GetToken(c).UserID))
	if imagePackName != "" {
		q = q.Where(kanikoQuery.ImagePackName.Eq(imagePackName))
	} else {
		q = q.Where(kanikoQuery.ID.Eq(id))
	}
	return q.First()
}

func (mgr *ImagePackMgr) getPodName(c *gin.Context, kanikoID uint) (name, ns, nodeName string) {
	var kaniko *model.Kaniko
	var err error
	kanikoQuery := query.Kaniko
	if kaniko, err = kanikoQuery.WithContext(c).
		Where(kanikoQuery.ID.Eq(kanikoID)).
		First(); err != nil {
		msg := fmt.Sprintf("fetch kaniko record by id failed, err %v", err)
		resputil.BadRequestError(c, msg)
		return "", UserNameSpace, ""
	}
	return mgr.getBuildPodName(c, kaniko.ImagePackName)
}

func (mgr *ImagePackMgr) getBuildPodName(c *gin.Context, imagePackName string) (name, ns, nodeName string) {
	if imagePackName == "" {
		return "", UserNameSpace, ""
	}
	var pod *corev1.Pod
	pod, err := mgr.imagepackClient.GetImagePackPod(c, imagePackName, UserNameSpace)
	if err != nil || pod == nil {
		return "", UserNameSpace, ""
	}
	return pod.Name, UserNameSpace, pod.Spec.NodeName
}

func (mgr *ImagePackMgr) generateKanikoInfos(kanikos []*model.Kaniko) []KanikoInfo {
	kanikoInfos := []KanikoInfo{}
	for i := range kanikos {
		kaniko := kanikos[i]
		archs := kaniko.Archs.Data()
		// TODO: remove temporary fix for empty archs
		if kaniko.Archs.Data() == nil {
			archs = []string{"linux/amd64"}
		}
		description := ""
		if kaniko.Description != nil {
			description = *kaniko.Description
		}
		kanikoInfo := KanikoInfo{
			ID:          kaniko.ID,
			ImageLink:   kaniko.ImageLink,
			Status:      kaniko.Status,
			CreatedAt:   kaniko.CreatedAt,
			Size:        kaniko.Size,
			Description: description,
			UserInfo: model.UserInfo{
				Username: kaniko.User.Name,
				Nickname: kaniko.User.Nickname,
			},
			Tags:            kaniko.Tags.Data(),
			Archs:           archs,
			ImagePackName:   kaniko.ImagePackName,
			BuildSource:     kaniko.BuildSource,
			ClientInfo:      util.DecodeClientInfo(kaniko.ClientInfo),
			PublishedDigest: kaniko.PublishedDigest,
		}
		kanikoInfos = append(kanikoInfos, kanikoInfo)
	}
	return kanikoInfos
}

type kanikoListPageQuery struct {
	Page     int    `form:"page,default=1" binding:"min=1"`
	PageSize int    `form:"page_size,default=10" binding:"min=1,max=200"`
	Search   string `form:"search"`
	Sort     string `form:"sort"`
}

var kanikoListSortFields = map[string]string{
	"image":       "kanikos.image_link",
	"userInfo":    "users.name",
	"createdAt":   "kanikos.created_at",
	"status":      "kanikos.status",
	"size":        "kanikos.size",
	"buildSource": "kanikos.build_source",
}

var kanikoListStatuses = map[string]struct{}{
	string(model.BuildJobInitial):  {},
	string(model.BuildJobPending):  {},
	string(model.BuildJobRunning):  {},
	string(model.BuildJobFinished): {},
	string(model.BuildJobFailed):   {},
	string(model.BuildJobCanceled): {},
}

func bindKanikoListPageQuery(c *gin.Context) (kanikoListPageQuery, []string, error) {
	var request kanikoListPageQuery
	if err := pagination.PrepareBoundPageQuery(
		c.ShouldBindQuery(&request), "invalid image build list query", &request.Search,
		request.Page, request.PageSize, &request.Sort, "-createdAt", kanikoListSortFields,
	); err != nil {
		return kanikoListPageQuery{}, nil, err
	}

	statuses := c.QueryArray("status")
	if err := pagination.ValidateAllowedValues(statuses, kanikoListStatuses, "image build status"); err != nil {
		return kanikoListPageQuery{}, nil, err
	}
	return request, statuses, nil
}

func (mgr *ImagePackMgr) listKanikoPage(c *gin.Context, userID *uint) {
	mgr.listKanikoPageWithDB(c, query.GetDB(), userID)
}

func (mgr *ImagePackMgr) listKanikoPageWithDB(c *gin.Context, baseDB *gorm.DB, userID *uint) {
	request, statuses, err := bindKanikoListPageQuery(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	q := query.Use(baseDB)
	k, u := q.Kaniko, q.User
	db := k.WithContext(c.Request.Context()).LeftJoin(u, k.UserID.EqCol(u.ID)).Preload(k.User)
	if userID != nil {
		db = db.Where(k.UserID.Eq(*userID))
	}
	if len(statuses) > 0 {
		db = db.Where(k.Status.In(statuses...))
	}
	if request.Search != "" {
		pattern := util.ContainsPattern(request.Search)
		db = db.Where(field.Or(k.ImageLink.Lower().Like(pattern), k.ImagePackName.Lower().Like(pattern),
			k.Description.Lower().Like(pattern), u.Name.Lower().Like(pattern), u.Nickname.Lower().Like(pattern)))
	}
	offset, limit := pagination.Bounds(c.Request.URL.Query(), request.Page, request.PageSize)
	db = db.Order(pagination.SortFields(request.Sort, kanikoListSortFields, "kanikos.id DESC")...)
	kanikos, total, err := pagination.FindPage(db, offset, limit)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list image builds failed"))
		return
	}
	items := mgr.generateKanikoInfos(kanikos)
	if !pagination.Requested(c.Request.URL.Query()) {
		resputil.Success(c, ListKanikoResponse{KanikoInfoList: items})
		return
	}
	resputil.Success(c, resputil.NewPage(items, total, request.Page, request.PageSize))
}

// UserListKaniko returns the current user's image build records using the shared page protocol.
//
//	@Summary	分页获取当前用户的镜像制作记录
//	@Description	Supplying page or page_size returns a page; omitting both preserves the complete legacy kanikoList wrapper.
//	@Tags		ImagePack
//	@Produce	json
//	@Security	Bearer
//	@Param		page		query	int		false	"Page number"
//	@Param		page_size	query	int		false	"Page size, 1-200"
//	@Param		search		query	string	false	"Search image, description, or creator"
//	@Param		status		query	string	false	"Filter by status; repeatable"
//	@Param		sort		query	string	false	"Sort fields"
//	@Success	200			{object}	resputil.Response[resputil.Page[KanikoInfo]]
//	@Router		/v1/images/kaniko [get]
func (mgr *ImagePackMgr) UserListKaniko(c *gin.Context) {
	userID := util.GetToken(c).UserID
	mgr.listKanikoPage(c, &userID)
}

// AdminListKaniko returns all image build records using the shared page protocol.
//
//	@Summary	分页获取全部镜像制作记录
//	@Description	Supplying page or page_size returns a page; omitting both preserves the complete legacy kanikoList wrapper.
//	@Tags		ImagePack
//	@Produce	json
//	@Security	Bearer
//	@Param		page		query	int		false	"Page number"
//	@Param		page_size	query	int		false	"Page size, 1-200"
//	@Param		search		query	string	false	"Search image, description, or creator"
//	@Param		status		query	string	false	"Filter by status; repeatable"
//	@Param		sort		query	string	false	"Sort fields"
//	@Success	200			{object}	resputil.Response[resputil.Page[KanikoInfo]]
//	@Router		/v1/admin/images/kaniko [get]
func (mgr *ImagePackMgr) AdminListKaniko(c *gin.Context) {
	mgr.listKanikoPage(c, nil)
}
