package handler

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

//nolint:gochecknoinits // Gin managers are registered via package init hooks.
func init() {
	Registers = append(Registers, NewNoticeMgr)
}

// NoticeMgr exposes the shared notification center and administrator management APIs.
type NoticeMgr struct {
	name    string
	service *service.NoticeService
}

func NewNoticeMgr(conf *RegisterConfig) Manager {
	return &NoticeMgr{
		name:    "notices",
		service: conf.NoticeService,
	}
}

func (mgr *NoticeMgr) GetName() string { return mgr.name }

func (mgr *NoticeMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *NoticeMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("", mgr.ListVisibleNotices)
	g.PUT("/read-all", mgr.MarkAllNoticesRead)
	g.PUT("/:id/read", mgr.MarkNoticeRead)
}

func (mgr *NoticeMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("", mgr.ListNotices)
	g.POST("", mgr.CreateNotice)
	g.PUT("/:id", mgr.UpdateNotice)
	g.DELETE("/:id", mgr.WithdrawNotice)
}

type CreateNoticeReq struct {
	Title    string `json:"title" binding:"required"`
	Content  string `json:"content" binding:"required"`
	Category string `json:"category"`
	Severity string `json:"severity"`
	Audience string `json:"audience"`
	UserID   *uint  `json:"userId"`
}

type UpdateNoticeReq struct {
	Title     string    `json:"title" binding:"required"`
	Content   string    `json:"content" binding:"required"`
	Category  string    `json:"category"`
	Severity  string    `json:"severity"`
	UpdatedAt time.Time `json:"updatedAt" binding:"required"`
}

type NoticeResp struct {
	ID             uint            `json:"id"`
	Title          string          `json:"title"`
	Content        string          `json:"content"`
	Category       string          `json:"category"`
	Severity       string          `json:"severity"`
	Audience       string          `json:"audience"`
	Source         string          `json:"source"`
	UserID         *uint           `json:"userId"`
	UserName       string          `json:"userName"`
	UserNickname   string          `json:"userNickname"`
	RelatedType    string          `json:"relatedType"`
	RelatedID      string          `json:"relatedId"`
	TemplateKey    string          `json:"templateKey"`
	TemplateParams json.RawMessage `json:"templateParams"`
	Active         bool            `json:"active"`
	Read           bool            `json:"read"`
	CreatedBy      string          `json:"createdBy"`
	CreatedAt      time.Time       `json:"createdAt"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

type NoticeListResp struct {
	Items       []NoticeResp `json:"items"`
	UnreadCount int          `json:"unreadCount"`
}

// ListVisibleNotices godoc
//
//	@Summary		获取当前用户可见的通知
//	@Description	返回生效中的平台公告和当前用户自己的个人通知，并附带个人未读数
//	@Tags			Notice
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[NoticeListResp]
//	@Router			/v1/notices [get]
func (mgr *NoticeMgr) ListVisibleNotices(c *gin.Context) {
	token := util.GetToken(c)
	notices, err := mgr.service.ListVisible(c.Request.Context(), token.UserID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	readIDs, err := mgr.service.ReadIDs(c.Request.Context(), token.UserID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	items := noticeResponses(notices, readIDs)
	unread := 0
	for _, notice := range notices {
		if notice.Audience == model.NoticeAudienceUser {
			if _, read := readIDs[notice.ID]; !read {
				unread++
			}
		}
	}
	resputil.Success(c, NoticeListResp{Items: items, UnreadCount: unread})
}

// ListNotices godoc
//
//	@Summary		管理员获取全部通知
//	@Description	返回平台公告、管理员定向通知和系统通知，包含已撤下记录
//	@Tags			Notice
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]NoticeResp]
//	@Router			/v1/admin/notices [get]
func (mgr *NoticeMgr) ListNotices(c *gin.Context) {
	notices, err := mgr.service.ListAdmin(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, noticeResponses(notices, nil))
}

// CreateNotice godoc
//
//	@Summary		发布通知
//	@Description	发布平台公告或指定单个用户的个人通知，并记录操作日志
//	@Tags			Notice
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			data	body		CreateNoticeReq	true	"通知内容"
//	@Success		200		{object}	resputil.Response[NoticeResp]
//	@Router			/v1/admin/notices [post]
func (mgr *NoticeMgr) CreateNotice(c *gin.Context) {
	req, ok := bindCreateNoticeReq(c)
	if !ok {
		return
	}
	notice, err := mgr.service.Create(c.Request.Context(), util.GetToken(c), &service.UpsertNoticeInput{
		Title:    req.Title,
		Content:  req.Content,
		Category: req.Category,
		Severity: req.Severity,
		Audience: req.Audience,
		UserID:   req.UserID,
	})
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, noticeToResp(notice, false))
}

// UpdateNotice godoc
//
//	@Summary		修改平台公告
//	@Description	只允许修改平台公告；个人通知和系统通知不可编辑
//	@Tags			Notice
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id		path		int				true	"通知 ID"
//	@Param			data	body		UpdateNoticeReq	true	"通知内容"
//	@Success		200		{object}	resputil.Response[NoticeResp]
//	@Router			/v1/admin/notices/{id} [put]
func (mgr *NoticeMgr) UpdateNotice(c *gin.Context) {
	id, err := parseNoticeID(c.Param("id"))
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	req, ok := bindUpdateNoticeReq(c)
	if !ok {
		return
	}
	notice, err := mgr.service.Update(c.Request.Context(), util.GetToken(c), id, &service.UpdateNoticeInput{
		Title:     req.Title,
		Content:   req.Content,
		Category:  req.Category,
		Severity:  req.Severity,
		UpdatedAt: req.UpdatedAt,
	})
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, noticeToResp(notice, false))
}

// WithdrawNotice godoc
//
//	@Summary		撤下通知
//	@Description	将平台公告、个人通知或系统通知标记为已撤下，并记录操作日志
//	@Tags			Notice
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"通知 ID"
//	@Success		200	{object}	resputil.Response[NoticeResp]
//	@Router			/v1/admin/notices/{id} [delete]
func (mgr *NoticeMgr) WithdrawNotice(c *gin.Context) {
	id, err := parseNoticeID(c.Param("id"))
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	notice, err := mgr.service.Withdraw(c.Request.Context(), util.GetToken(c), id)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, noticeToResp(notice, false))
}

// MarkNoticeRead godoc
//
//	@Summary		标记个人通知已读
//	@Description	只允许标记当前用户自己的个人通知；平台公告不可标记已读
//	@Tags			Notice
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		int	true	"通知 ID"
//	@Success		200	{object}	resputil.Response[any]
//	@Router			/v1/notices/{id}/read [put]
func (mgr *NoticeMgr) MarkNoticeRead(c *gin.Context) {
	id, err := parseNoticeID(c.Param("id"))
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	if err := mgr.service.MarkRead(c.Request.Context(), util.GetToken(c).UserID, id); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, nil)
}

// MarkAllNoticesRead godoc
//
//	@Summary		全部个人通知标记已读
//	@Description	将当前用户的全部生效个人通知标记为已读
//	@Tags			Notice
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[map[string]int64]
//	@Router			/v1/notices/read-all [put]
func (mgr *NoticeMgr) MarkAllNoticesRead(c *gin.Context) {
	count, err := mgr.service.MarkAllRead(c.Request.Context(), util.GetToken(c).UserID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, map[string]int64{"count": count})
}

func bindCreateNoticeReq(c *gin.Context) (CreateNoticeReq, bool) {
	var req CreateNoticeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid request body"))
		return CreateNoticeReq{}, false
	}
	return req, true
}

func bindUpdateNoticeReq(c *gin.Context) (UpdateNoticeReq, bool) {
	var req UpdateNoticeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid request body"))
		return UpdateNoticeReq{}, false
	}
	return req, true
}

func parseNoticeID(raw string) (uint, error) {
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		return 0, bizerr.BadRequest.ParameterError.New("invalid notice id")
	}
	return uint(id), nil
}

func noticeToResp(notice *model.Notice, read bool) NoticeResp {
	resp := NoticeResp{
		ID:          notice.ID,
		Title:       notice.Title,
		Content:     notice.Content,
		Category:    notice.Category,
		Severity:    string(notice.Severity),
		Audience:    string(notice.Audience),
		Source:      string(notice.Source),
		UserID:      notice.UserID,
		TemplateKey: notice.TemplateKey,
		Active:      notice.Active,
		Read:        read,
		CreatedBy:   notice.CreatedBy,
		CreatedAt:   notice.CreatedAt,
		UpdatedAt:   notice.UpdatedAt,
	}
	if notice.RelatedType != nil {
		resp.RelatedType = *notice.RelatedType
	}
	if notice.RelatedID != nil {
		resp.RelatedID = *notice.RelatedID
	}
	if len(notice.TemplateParams) > 0 {
		resp.TemplateParams = json.RawMessage(notice.TemplateParams)
	}
	if notice.Recipient != nil {
		resp.UserName = notice.Recipient.Name
		resp.UserNickname = notice.Recipient.Nickname
	}
	return resp
}

func noticeResponses(notices []*model.Notice, readIDs map[uint]struct{}) []NoticeResp {
	responses := make([]NoticeResp, 0, len(notices))
	for _, notice := range notices {
		_, read := readIDs[notice.ID]
		if notice.Audience != model.NoticeAudienceUser {
			read = false
		}
		responses = append(responses, noticeToResp(notice, read))
	}
	return responses
}
