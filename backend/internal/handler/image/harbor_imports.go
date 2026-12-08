package image

import (
	"context"
	"slices"
	"strings"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

type HarborVersionTarget struct {
	Repository string `json:"repository" binding:"required,max=255"`
	Digest     string `json:"digest" binding:"required"`
}

type HarborImageRegistration struct {
	ID          uint     `json:"id"`
	ImageLink   string   `json:"imageLink"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

func harborVersionLinks(projectPath string, version *imageregistry.ProjectImage) []string {
	repository := projectPath + "/" + version.Repository
	links := []string{repository + "@" + version.Digest}
	for _, tag := range version.Tags {
		links = append(links, repository+":"+tag)
	}
	return links
}

func attachHarborImageRegistrations(versions []HarborImage, projectPath string, records []*model.Image) {
	registered := make(map[string][]HarborImageRegistration)
	for _, record := range records {
		registration := HarborImageRegistration{ID: record.ID, ImageLink: record.ImageLink, Tags: record.Tags.Data()}
		if record.Description != nil {
			registration.Description = *record.Description
		}
		registered[record.ImageLink] = append(registered[record.ImageLink], registration)
	}
	for i := range versions {
		for _, link := range harborVersionLinks(projectPath, &versions[i].ProjectImage) {
			versions[i].Registrations = append(versions[i].Registrations, registered[link]...)
		}
	}
}

func (mgr *ImagePackMgr) importHarborVersion(
	ctx context.Context, token util.JWTMessage, target HarborVersionTarget, record *model.Image,
) error {
	if !harborRepositoryPattern.MatchString(target.Repository) || !harborDigestPattern.MatchString(target.Digest) {
		return bizerr.BadRequest.ParameterError.New("Invalid Harbor image version.")
	}
	version, err := mgr.imageRegistry.GetProjectImage(ctx, token.Username, target.Repository, target.Digest)
	if err != nil {
		return bizerr.Internal.ThirdPartyApiError.Wrap(err, "Unable to verify the selected Harbor version.")
	}
	registry := strings.TrimPrefix(mgr.imageRegistry.GetHarborIP(), "https://")
	links := harborVersionLinks(registry+"/user-"+token.Username, &version)
	if !slices.Contains(links, record.ImageLink) {
		return bizerr.Conflict.ResourceStatusError.New(
			"The image reference no longer points to this Harbor version. Refresh the repository and try again.")
	}
	if err := setHarborImportMetadata(record, version.Architectures); err != nil {
		return err
	}
	return query.Q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize imports for this owner before checking every alias of the digest.
		var owner model.User
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).First(&owner, token.UserID).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Unable to load the image owner.")
		}
		var existing int64
		if err := tx.Model(&model.Image{}).Where("user_id = ? AND image_link IN ?", token.UserID, links).Count(&existing).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Unable to check existing image list records.")
		}
		if existing > 0 {
			return bizerr.Conflict.ResourceAlreadyExists.New("This version is already in your image list.")
		}
		if err := tx.Create(record).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Unable to import the image.")
		}
		return nil
	})
}

func setHarborImportMetadata(record *model.Image, architectures []string) error {
	if record.TaskType == "" {
		record.TaskType = model.JobTypeCustom
	}
	switch record.TaskType {
	case model.JobTypeJupyter, model.JobTypeWebIDE, model.JobTypeCustom, model.JobTypePytorch, model.JobTypeTensorflow:
	default:
		return bizerr.BadRequest.ParameterError.New("Choose a supported job type for the image list record.")
	}
	if len(architectures) > 0 {
		record.Archs = datatypes.NewJSONType(architectures)
	} else if len(record.Archs.Data()) == 0 {
		return bizerr.BadRequest.ParameterError.New(
			"Harbor has no architecture data for this version. Provide its verified architectures to import it.")
	}
	return nil
}
