// TODO(huangsy): This file is too long; consider splitting it into smaller files.
package image

import (
	"context"
	"math"

	"github.com/gin-gonic/gin"
	imrocreq "github.com/imroc/req/v3"

	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/packer"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	handler.Registers = append(handler.Registers, NewImagePackMgr)
}

type ImagePackMgr struct {
	name             string
	imagepackClient  *crclient.ImagePackController
	imagePacker      packer.ImagePackerInterface
	imageRegistry    imageregistry.ImageRegistryInterface
	resolvePlatforms func(context.Context, string) (imageregistry.ResolvedImage, error)
	req              *imrocreq.Client
	userBanService   *service.UserBanService
	imageReader      client.Reader
}

func (mgr *ImagePackMgr) importReader() client.Reader {
	if mgr.imageReader == nil && mgr.imagepackClient != nil {
		return mgr.imagepackClient.Client
	}
	return mgr.imageReader
}

func (mgr *ImagePackMgr) GetName() string { return mgr.name }

func (mgr *ImagePackMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *ImagePackMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("/kaniko", mgr.UserListKaniko)
	g.POST("/kaniko", mgr.UserCreateByPipApt)
	g.POST("/dockerfile", mgr.UserCreateByDockerfile)
	g.POST("/envd", mgr.UserCreateByEnvd)
	g.POST("/remove", mgr.UserRemoveKanikoByID)

	g.GET("/image", mgr.UserListImage)
	g.POST("/image", mgr.UserUploadImage)
	g.DELETE("/image/:id", mgr.DeleteImageByID)

	g.GET("/available", mgr.ListAvailableImages)
	g.GET("/getbyname", mgr.UserGetKanikoByImagePackName)
	g.POST("/quota", mgr.UpdateProjectQuota)

	g.GET("/podname", mgr.GetImagepackPodName)
	g.POST("/credential", mgr.UserGetProjectCredential)
	g.GET("/quota", mgr.UserGetProjectDetail)
	g.POST("/valid", mgr.CheckLinkValidity)
	g.POST("/description", mgr.UserChangeImageDescription)
	g.POST("/deleteimage", mgr.UserDeleteImageByIDList)
	g.POST("/type", mgr.UserChangeImageTaskType)
	g.GET("/harbor", mgr.GetHarborIP)
	g.POST("/tags", mgr.UserChangeImageTags)
	g.GET("/template", mgr.GetKanikoTemplateByImagePackName)

	g.POST("/share", mgr.UserShareImage)
	g.DELETE("/share", mgr.UserCancelShareImage)
	g.GET("/share", mgr.GetImageGrantedUserOrAccount)
	g.GET("/user", mgr.UserSearchUngrantedUsers)
	g.GET("/account", mgr.UserGetImageUngrantedAccounts)
	g.GET("/cudabaseimage", mgr.UserGetCudaBaseImages)
	g.POST("/arch", mgr.UserUpdateImageArch)
}

func (mgr *ImagePackMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("/getbyname", mgr.AdminGetKanikoByImagePackName)
	g.GET("/kaniko", mgr.AdminListKaniko)
	g.GET("/image", mgr.AdminListImage)
	g.POST("/deleteimage", mgr.AdminDeleteImageByIDList)
	g.POST("/remove", mgr.AdminRemoveKanikoByIDList)
	g.POST("/type", mgr.AdminChangeImageTaskType)
	g.POST("/change/:id", mgr.AdminUpdateImagePublicStatus)
	g.POST("/description", mgr.AdminChangeImageDescription)
	g.POST("/tags", mgr.AdminChangeImageTags)
	g.POST("/arch", mgr.AdminUpdateImageArch)
	g.POST("/cudabaseimage", mgr.AdminAddCudaBaseImage)
	g.DELETE("/cudabaseimage/:id", mgr.AdminDeleteCudaBaseImage)
}

func NewImagePackMgr(conf *handler.RegisterConfig) handler.Manager {
	return &ImagePackMgr{
		name:             "images",
		imagepackClient:  &crclient.ImagePackController{Client: conf.Client},
		imagePacker:      conf.ImagePacker,
		imageRegistry:    conf.ImageRegistry,
		resolvePlatforms: imageregistry.ResolvePlatforms,
		req:              imrocreq.C(),
		userBanService:   conf.UserBanService,
		imageReader:      conf.ImageReader,
	}
}

var (
	UserNameSpace   = config.GetConfig().Namespaces.Job
	ProjectIsPublic = true
	//nolint:mnd // default project quota: 20GB
	GBit = int64(math.Pow(2, 30))
)
