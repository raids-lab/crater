package imageregistry

import (
	"context"
)

type ImageRegistryInterface interface {
	/// Project operations

	// CheckOrCreateProjectForUser checks if the project exists for the user, if not, create one.
	CheckOrCreateProjectForUser(ctx context.Context, userName string) error

	// GetQuotaForProject gets the quota size for the project.
	UpdateQuotaForProject(ctx context.Context, projectName string, quotaSize int64) error

	/// Image operations

	// DeleteImageFromProject deletes the image from the project.
	DeleteImageFromProject(ctx context.Context, fullImageURL string) error

	GetImageSize(ctx context.Context, fullImageName, digest string) (int64, error)
	ListProjectImages(ctx context.Context, userName string) (ProjectImages, error)
	GetProjectImage(ctx context.Context, userName, repository, digest string) (ProjectImage, error)
	CreateProjectImageTag(ctx context.Context, userName, repository, digest, tag string) error
	DeleteProjectImage(ctx context.Context, userName, repository, digest, tag string) error

	CheckOrCreateUser(ctx context.Context, userName string) (string, error)

	CheckUserExist(ctx context.Context, userName string) bool

	AddProjectMember(c context.Context, userName string) error

	CreateUser(c context.Context, userName string) (string, error)

	DeleteUser(c context.Context, userName string) error

	GetProjectQuota(c context.Context, projectName string) (int64, int64, error)

	GetProjectDetail(c context.Context, userName string) (PorjetcDetail, error)

	GetHarborIP() string
}

type PorjetcDetail struct {
	ProjectName string
	UsedSize    int64
	TotalSize   int64
	ImageNumber int64
}

type ImageRegistry struct {
	harborClient *HarborClient
}

func NewImageRegistry() ImageRegistryInterface {
	harborClient := NewHarborClient()
	return &ImageRegistry{
		harborClient: &harborClient,
	}
}
