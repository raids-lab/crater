package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/deviceview"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

type DeviceMgr struct{ service *deviceview.Service }

//nolint:gochecknoinits // Register the device API with the existing handler registry.
func init() {
	Registers = append(Registers, func(c *RegisterConfig) Manager {
		return &DeviceMgr{service: c.DeviceService}
	})
}

func (*DeviceMgr) GetName() string                 { return "devices" }
func (*DeviceMgr) RegisterPublic(*gin.RouterGroup) {}

func (m *DeviceMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("", m.UserList)
}

func (m *DeviceMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("", m.AdminList)
}

// UserList godoc
//
//	@Summary		获取加速卡占用与健康状态
//	@Description	按真实设备 ID 汇总节点观测。普通用户仅可查看自己的作业详情，账户管理员可查看当前账户的作业详情；其他占用保留计数并隐藏身份。未启用或采集不完整时通过 sources 和 stale 标明。
//	@Tags			Device
//	@Produce		json
//	@Security		Bearer
//	@Param			node	query		string	false	"节点名称；省略时返回所有观测节点"
//	@Success		200		{object}	resputil.Response[deviceview.View]
//	@Failure		401		{object}	resputil.Response[any]
//	@Failure		500		{object}	resputil.Response[any]
//	@Router			/v1/devices [get]
func (m *DeviceMgr) UserList(c *gin.Context) {
	m.list(c)
}

// AdminList godoc
//
//	@Summary		管理员获取加速卡占用与健康状态
//	@Description	返回节点设备、健康证据与完整占用身份。可按节点过滤；未启用或采集不完整时通过 sources 和 stale 标明。
//	@Tags			Device
//	@Produce		json
//	@Security		Bearer
//	@Param			node	query		string	false	"节点名称；省略时返回所有观测节点"
//	@Success		200		{object}	resputil.Response[deviceview.View]
//	@Failure		401		{object}	resputil.Response[any]
//	@Failure		403		{object}	resputil.Response[any]
//	@Failure		500		{object}	resputil.Response[any]
//	@Router			/v1/admin/devices [get]
func (m *DeviceMgr) AdminList(c *gin.Context) {
	m.list(c)
}

func (m *DeviceMgr) list(c *gin.Context) {
	if m.service == nil {
		resputil.Success(c, deviceview.UnavailableView("Device observation is not enabled"))
		return
	}
	v, err := m.service.View(util.GetToken(c), c.Query("node"))
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, "failed to prepare device observations"))
		return
	}
	resputil.Success(c, v)
}
