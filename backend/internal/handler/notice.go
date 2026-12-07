package handler

import (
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

// NoticeMgr exposes user-facing notices and their administrator management APIs.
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
	g.GET("", mgr.ListActiveNotices)
}

func (mgr *NoticeMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("", mgr.ListNotices)
	g.POST("", mgr.CreateNotice)
	g.PUT("/:id", mgr.UpdateNotice)
	g.DELETE("/:id", mgr.WithdrawNotice)
}

type UpsertNoticeReq struct {
	Title   string `json:"title" binding:"required,max=200"`
	Content string `json:"content" binding:"required,max=20000"`
}

type NoticeResp struct {
	ID        uint      `json:"id"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ListActiveNotices godoc
//
//	@Summary		获取生效中的运维通知
//	@Description	返回当前所有生效中的通知，供用户端轮播展示
//	@Tags			Notice
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]NoticeResp]
//	@Router			/v1/notices [get]
func (mgr *NoticeMgr) ListActiveNotices(c *gin.Context) {
	notices, err := mgr.service.ListActive(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, noticeResponses(notices))
}

// ListNotices godoc
//
//	@Summary		管理员获取全部运维通知
//	@Description	返回全部通知，包含已撤下通知，按生效中优先排序
//	@Tags			Notice
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]NoticeResp]
//	@Router			/v1/admin/notices [get]
func (mgr *NoticeMgr) ListNotices(c *gin.Context) {
	notices, err := mgr.service.ListAll(c.Request.Context())
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, noticeResponses(notices))
}

// CreateNotice godoc
//
//	@Summary		发布运维通知
//	@Description	发布一条用户端可见的运维通知，并记录操作日志
//	@Tags			Notice
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			data	body		UpsertNoticeReq	true	"通知标题和正文"
//	@Success		200		{object}	resputil.Response[NoticeResp]
//	@Router			/v1/admin/notices [post]
func (mgr *NoticeMgr) CreateNotice(c *gin.Context) {
	req, ok := bindUpsertNoticeReq(c)
	if !ok {
		return
	}
	notice, err := mgr.service.Create(c.Request.Context(), util.GetToken(c), req.Title, req.Content)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, noticeToResp(notice))
}

// UpdateNotice godoc
//
//	@Summary		修改运维通知
//	@Description	修改一条生效中的通知，并记录操作日志
//	@Tags			Notice
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id		path		int				true	"通知 ID"
//	@Param			data	body		UpsertNoticeReq	true	"通知标题和正文"
//	@Success		200		{object}	resputil.Response[NoticeResp]
//	@Router			/v1/admin/notices/{id} [put]
func (mgr *NoticeMgr) UpdateNotice(c *gin.Context) {
	id, err := parseNoticeID(c.Param("id"))
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	req, ok := bindUpsertNoticeReq(c)
	if !ok {
		return
	}
	notice, err := mgr.service.Update(c.Request.Context(), util.GetToken(c), id, req.Title, req.Content)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, noticeToResp(notice))
}

// WithdrawNotice godoc
//
//	@Summary		撤下运维通知
//	@Description	将通知标记为已撤下，用户端不再展示，并记录操作日志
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
	resputil.Success(c, noticeToResp(notice))
}

func bindUpsertNoticeReq(c *gin.Context) (UpsertNoticeReq, bool) {
	var req UpsertNoticeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid request body"))
		return UpsertNoticeReq{}, false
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

func noticeToResp(notice *model.Notice) NoticeResp {
	return NoticeResp{
		ID:        notice.ID,
		Title:     notice.Title,
		Content:   notice.Content,
		Active:    notice.Active,
		CreatedAt: notice.CreatedAt,
		UpdatedAt: notice.UpdatedAt,
	}
}

func noticeResponses(notices []*model.Notice) []NoticeResp {
	responses := make([]NoticeResp, 0, len(notices))
	for _, notice := range notices {
		responses = append(responses, noticeToResp(notice))
	}
	return responses
}
