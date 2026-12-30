package image

import (
	"context"
	"slices"
	"strings"

	"gorm.io/datatypes"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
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

func (mgr *ImagePackMgr) prepareHarborImport(
	ctx context.Context, username string, target HarborVersionTarget, record *model.Image,
) ([]string, error) {
	if !harborRepositoryPattern.MatchString(target.Repository) || !harborDigestPattern.MatchString(target.Digest) {
		return nil, bizerr.BadRequest.ParameterError.New("Invalid Harbor image version.")
	}
	version, err := mgr.imageRegistry.GetProjectImage(ctx, username, target.Repository, target.Digest)
	if err != nil {
		return nil, bizerr.Internal.ThirdPartyApiError.Wrap(err, "Unable to verify the selected Harbor version.")
	}
	registry := strings.TrimPrefix(mgr.imageRegistry.GetHarborIP(), "https://")
	links := harborVersionLinks(registry+"/user-"+username, &version)
	if !slices.Contains(links, record.ImageLink) {
		return nil, bizerr.Conflict.ResourceStatusError.New(
			"The image reference no longer points to this Harbor version. Refresh the repository and try again.")
	}
	return links, setHarborImportMetadata(record, version.Architectures)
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
