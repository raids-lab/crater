package imageregistry

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	harbormodel "github.com/mittwald/goharbor-client/v5/apiv2/model"
	harborerrors "github.com/mittwald/goharbor-client/v5/apiv2/pkg/errors"
	"golang.org/x/sync/errgroup"
)

const imageArtifactType = "IMAGE"
const repositoryListConcurrency = 6

type ProjectImage struct {
	Repository    string    `json:"repository"`
	Digest        string    `json:"digest"`
	Tags          []string  `json:"tags"`
	Architectures []string  `json:"architectures,omitempty"`
	Size          int64     `json:"size"`
	PushedAt      time.Time `json:"pushedAt"`
}

type ProjectImages struct {
	Registry string         `json:"registry"`
	Project  string         `json:"project"`
	Images   []ProjectImage `json:"images"`
}

func (r *ImageRegistry) GetImageSize(ctx context.Context, fullImageName, digest string) (int64, error) {
	project, repository, reference, err := r.getImageInfo(fullImageName)
	if err != nil {
		return 0, err
	}
	if digest != "" {
		reference = digest
	}
	artifact, err := r.harborClient.GetArtifact(ctx, project, url.PathEscape(repository), reference)
	if err != nil {
		return 0, err
	}
	return artifact.Size, nil
}

func (r *ImageRegistry) ListProjectImages(ctx context.Context, userName string) (ProjectImages, error) {
	project := "user-" + userName
	result := ProjectImages{Registry: r.harborClient.RegistryServer, Project: project, Images: []ProjectImage{}}
	exists, err := r.harborClient.ProjectExists(ctx, project)
	if err != nil || !exists {
		return result, err
	}
	repositories, err := r.harborClient.ListRepositories(ctx, project)
	if err != nil {
		return result, err
	}
	group, groupContext := errgroup.WithContext(ctx)
	group.SetLimit(repositoryListConcurrency)
	imagesByRepository := make([][]ProjectImage, len(repositories))
	for index, repo := range repositories {
		group.Go(func() error {
			repository := strings.TrimPrefix(repo.Name, project+"/")
			artifacts, err := r.harborClient.ListArtifacts(groupContext, project, url.PathEscape(repository))
			if err != nil {
				return fmt.Errorf("list images in repository %q: %w", repository, err)
			}
			imagesByRepository[index] = listImageVersions(repository, artifacts)
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return result, err
	}
	for _, images := range imagesByRepository {
		result.Images = append(result.Images, images...)
	}
	slices.SortFunc(result.Images, func(a, b ProjectImage) int {
		return cmp.Or(b.PushedAt.Compare(a.PushedAt), cmp.Compare(a.Repository, b.Repository), cmp.Compare(a.Digest, b.Digest))
	})
	return result, nil
}

func listImageVersions(repository string, artifacts []*harbormodel.Artifact) []ProjectImage {
	children := make(map[string]struct{})
	for _, artifact := range artifacts {
		if artifact.Type != imageArtifactType {
			continue
		}
		for _, reference := range artifact.References {
			children[reference.ChildDigest] = struct{}{}
		}
	}
	images := make([]ProjectImage, 0, len(artifacts))
	for _, artifact := range artifacts {
		if artifact.Type != imageArtifactType {
			continue
		}
		// An untagged platform manifest is part of its multi-platform version.
		if _, child := children[artifact.Digest]; child && len(artifact.Tags) == 0 {
			continue
		}
		images = append(images, projectImageFromArtifact(repository, artifact))
	}
	return images
}

func (r *ImageRegistry) GetProjectImage(ctx context.Context, userName, repository, digest string) (ProjectImage, error) {
	artifact, err := r.harborClient.GetArtifact(ctx, "user-"+userName, url.PathEscape(repository), digest)
	if err != nil {
		return ProjectImage{}, err
	}
	if artifact.Type != imageArtifactType || artifact.Digest != digest {
		return ProjectImage{}, fmt.Errorf("registry did not return image version %s", digest)
	}
	return projectImageFromArtifact(repository, artifact), nil
}

func IsArtifactNotFound(err error) bool {
	var notFound *harborerrors.ErrNotFound
	var response interface{ IsCode(int) bool }
	if errors.As(err, &notFound) || (errors.As(err, &response) && response.IsCode(http.StatusNotFound)) {
		return true
	}
	var payload interface{ GetPayload() *harbormodel.Errors }
	if errors.As(err, &payload) && payload.GetPayload() != nil {
		return slices.ContainsFunc(payload.GetPayload().Errors, func(problem *harbormodel.Error) bool {
			return problem != nil && problem.Code == "NOT_FOUND"
		})
	}
	return false
}

func (r *ImageRegistry) ProjectImageExists(ctx context.Context, userName, repository, reference string) (bool, error) {
	artifact, err := r.harborClient.GetArtifact(ctx, "user-"+userName, url.PathEscape(repository), reference)
	if IsArtifactNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return artifact.Type == imageArtifactType, nil
}

func projectImageFromArtifact(repository string, artifact *harbormodel.Artifact) ProjectImage {
	tags := make([]string, 0, len(artifact.Tags))
	for _, tag := range artifact.Tags {
		tags = append(tags, tag.Name)
	}
	slices.Sort(tags)
	return ProjectImage{
		Repository:    repository,
		Digest:        artifact.Digest,
		Tags:          tags,
		Architectures: artifactArchitectures(artifact),
		Size:          artifact.Size,
		PushedAt:      time.Time(artifact.PushTime),
	}
}

func artifactArchitectures(artifact *harbormodel.Artifact) []string {
	architectures := make(map[string]struct{})
	add := func(osName, architecture, variant string) {
		// BuildKit provenance and SBOM manifests use the unknown platform.
		if architecture == "" || architecture == "unknown" {
			return
		}
		if osName != "" && osName != "unknown" {
			architecture = osName + "/" + architecture
		}
		if variant != "" {
			architecture += "/" + variant
		}
		architectures[architecture] = struct{}{}
	}
	osName, _ := artifact.ExtraAttrs["os"].(string)
	architecture, _ := artifact.ExtraAttrs["architecture"].(string)
	add(osName, architecture, "")
	for _, ref := range artifact.References {
		if platform := ref.Platform; platform != nil {
			add(platform.Os, platform.Architecture, platform.Variant)
		}
	}
	return slices.Sorted(maps.Keys(architectures))
}

func (r *ImageRegistry) CreateProjectImageTag(ctx context.Context, userName, repository, digest, tag string) error {
	err := r.harborClient.CreateTag(ctx, "user-"+userName, url.PathEscape(repository), digest, &harbormodel.Tag{Name: tag})
	// The generated client's documented 409 response carries the Harbor error payload.
	var response interface{ GetPayload() *harbormodel.Errors }
	if errors.As(err, &response) {
		if payload := response.GetPayload(); payload != nil {
			for _, problem := range payload.Errors {
				if problem != nil && problem.Code == "CONFLICT" {
					return &harborerrors.ErrConflict{}
				}
			}
		}
	}
	return err
}

func (r *ImageRegistry) DeleteProjectImage(ctx context.Context, userName, repository, digest, tag string) error {
	project := "user-" + userName
	repository = url.PathEscape(repository)
	if tag != "" {
		return r.harborClient.DeleteTag(ctx, project, repository, digest, tag)
	}
	return r.harborClient.DeleteArtifact(ctx, project, repository, digest)
}
