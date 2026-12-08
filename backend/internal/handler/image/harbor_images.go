package image

import (
	"errors"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	harborerrors "github.com/mittwald/goharbor-client/v5/apiv2/pkg/errors"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

const harborSourcePlatform = "platform"

type HarborImage struct {
	imageregistry.ProjectImage
	Source        string                    `json:"source" enums:"platform,harbor,unknown"`
	Build         *HarborImageBuild         `json:"build,omitempty"`
	Registrations []HarborImageRegistration `json:"registrations,omitempty"`
}

type HarborImageBuild struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type HarborImageList struct {
	Registry   string              `json:"registry"`
	Project    string              `json:"project"`
	Images     []HarborImage       `json:"images"`
	ImportTags map[string][]string `json:"importTags,omitempty"`
}

// UserListHarborImages returns the image versions in the signed-in user's Harbor project.
//
// @Summary List the current user's Harbor image versions
// @Tags ImagePack
// @Produce json
// @Security Bearer
// @Success 200 {object} resputil.Response[HarborImageList]
// @Router /v1/images/harbor/images [get]
func (mgr *ImagePackMgr) UserListHarborImages(c *gin.Context) {
	token := util.GetToken(c)
	project, err := mgr.imageRegistry.ListProjectImages(c.Request.Context(), token.Username)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ThirdPartyApiError.Wrap(err, "Unable to list images in Harbor."))
		return
	}
	result := HarborImageList{Registry: project.Registry, Project: project.Project, Images: []HarborImage{}}
	if len(project.Images) > 0 {
		k := query.Kaniko
		builds, err := k.WithContext(c.Request.Context()).Unscoped().
			Select(k.ID, k.ImageLink, k.PublishedDigest, k.ImagePackName, k.Description, k.DeletedAt).
			Where(k.UserID.Eq(token.UserID), k.Status.Eq(string(model.BuildJobFinished))).Order(k.ID.Desc()).Find()
		if err != nil {
			resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "Unable to read image build history."))
			return
		}
		result.Images = associateHarborImageBuilds(project, builds)
		i := query.Image
		records, err := i.WithContext(c.Request.Context()).Select(i.ID, i.ImageLink, i.Description, i.Tags, i.ImageSource).
			Where(i.UserID.Eq(token.UserID)).
			Order(i.CreatedAt.Desc(), i.ID.Desc()).Find()
		if err != nil {
			resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "Unable to read image list records."))
			return
		}
		result.ImportTags = harborImportTags(project, records)
		attachHarborImageRegistrations(result.Images, project.Registry+"/"+project.Project, records)
	}
	resputil.Success(c, result)
}

func harborImportTags(project imageregistry.ProjectImages, imports []*model.Image) map[string][]string {
	prefix := project.Registry + "/" + project.Project + "/"
	current := make(map[string]bool)
	for _, version := range project.Images {
		current[version.Repository] = true
	}
	result := make(map[string][]string)
	for _, record := range imports {
		if record.ImageSource != model.ImageUploadType {
			continue
		}
		ref, matches := strings.CutPrefix(record.ImageLink, prefix)
		tags := record.Tags.Data()
		end := strings.IndexAny(ref, ":@")
		if !matches || end < 0 || len(tags) == 0 {
			continue
		}
		repository := ref[:end]
		if current[repository] && result[repository] == nil {
			result[repository] = tags
		}
	}
	return result
}

type CreateHarborImageTagRequest struct {
	Repository string `json:"repository" binding:"required,max=255"`
	Digest     string `json:"digest" binding:"required"`
	Tag        string `json:"tag" binding:"required,max=128"`
}

func associateHarborImageBuilds(project imageregistry.ProjectImages, builds []*model.Kaniko) []HarborImage {
	known := make(map[string]*model.Kaniko)
	legacy := make(map[string]bool)
	prefix := project.Registry + "/" + project.Project + "/"
	for _, build := range builds {
		if !strings.HasPrefix(build.ImageLink, prefix) {
			continue
		}
		if build.PublishedDigest == nil {
			legacy[build.ImageLink] = true
			continue
		}
		// The registry may include a port. Split the tag after removing the project prefix.
		repository, _, _ := strings.Cut(strings.TrimPrefix(build.ImageLink, prefix), ":")
		key := repository + "@" + *build.PublishedDigest
		if previous := known[key]; previous == nil || (previous.DeletedAt.Valid && !build.DeletedAt.Valid) {
			known[key] = build
		}
	}
	images := make([]HarborImage, 0, len(project.Images))
	for _, version := range project.Images {
		image := HarborImage{ProjectImage: version, Source: "harbor"}
		if build := known[version.Repository+"@"+version.Digest]; build != nil {
			image.Source = harborSourcePlatform
			if !build.DeletedAt.Valid {
				image.Build = &HarborImageBuild{ID: build.ID, Name: build.ImagePackName}
				if build.Description != nil {
					image.Build.Description = *build.Description
				}
			}
		} else {
			for _, tag := range version.Tags {
				if legacy[prefix+version.Repository+":"+tag] {
					image.Source = "unknown"
					break
				}
			}
		}
		images = append(images, image)
	}
	return images
}

type DeleteHarborImageRequest struct {
	Repository string `json:"repository" binding:"required,max=255"`
	Digest     string `json:"digest" binding:"required"`
	Action     string `json:"action" binding:"required,oneof=version tag" enums:"version,tag"`
	Tag        string `json:"tag"`
}

var (
	harborRepositoryPattern = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+|/)[a-z0-9]+)*$`)
	harborDigestPattern     = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	harborTagPattern        = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// UserCreateHarborImageTag adds a new tag to the selected version in the user's Harbor project.
//
// @Summary Create a tag for a Harbor image version
// @Tags ImagePack
// @Accept json
// @Produce json
// @Security Bearer
// @Param data body CreateHarborImageTagRequest true "Harbor image digest and new tag"
// @Success 200 {object} resputil.Response[string]
// @Router /v1/images/harbor/images/tags [post]
func (mgr *ImagePackMgr) UserCreateHarborImageTag(c *gin.Context) {
	var target CreateHarborImageTagRequest
	if err := c.ShouldBindJSON(&target); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "Provide a repository, digest and tag."))
		return
	}
	if !harborRepositoryPattern.MatchString(target.Repository) || !harborDigestPattern.MatchString(target.Digest) ||
		!harborTagPattern.MatchString(target.Tag) {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("Invalid Harbor image tag."))
		return
	}
	username := util.GetToken(c).Username
	err := mgr.imageRegistry.CreateProjectImageTag(c.Request.Context(), username, target.Repository, target.Digest, target.Tag)
	var conflict *harborerrors.ErrConflict
	if errors.As(err, &conflict) {
		resputil.HandleError(c, bizerr.Conflict.ResourceAlreadyExists.New("This tag already exists in the Harbor repository."))
		return
	}
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ThirdPartyApiError.Wrap(err, "Harbor could not create the tag."))
		return
	}
	resputil.Success(c, "")
}

// UserDeleteHarborImage deletes an image version or a single tag in the user's Harbor project.
//
// @Summary Delete a Harbor image version or tag
// @Tags ImagePack
// @Accept json
// @Produce json
// @Security Bearer
// @Param data body DeleteHarborImageRequest true "Image version or tag to delete"
// @Success 200 {object} resputil.Response[string]
// @Router /v1/images/harbor/images [delete]
func (mgr *ImagePackMgr) UserDeleteHarborImage(c *gin.Context) {
	var target DeleteHarborImageRequest
	if err := c.ShouldBindJSON(&target); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "Provide a repository, digest and deletion action."))
		return
	}
	if !harborRepositoryPattern.MatchString(target.Repository) || !harborDigestPattern.MatchString(target.Digest) ||
		(target.Action == "tag" && !harborTagPattern.MatchString(target.Tag)) ||
		(target.Action == "version" && target.Tag != "") {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("Invalid Harbor image deletion target."))
		return
	}
	username := util.GetToken(c).Username
	err := mgr.imageRegistry.DeleteProjectImage(c.Request.Context(), username, target.Repository, target.Digest, target.Tag)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ThirdPartyApiError.Wrap(err,
			"Harbor did not confirm deletion. Refresh the image list and check the target before retrying."))
		return
	}
	resputil.Success(c, "")
}
