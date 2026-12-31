package imageregistry

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	harbormodelv2 "github.com/mittwald/goharbor-client/v5/apiv2/model"
	"gorm.io/gorm"

	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/query"
)

var (
	ProjectIsPublic = true
	//nolint:mnd // default project quota: 40GB
	DefaultQuotaSize = int64(40 * math.Pow(2, 30))
	TmpEmailSuffix   = "@example.com"
	PasswordLength   = 20
)

// CheckOrCreateProjectForUser checks if the project for the user exists, if not, create a new project for the user.
func (r *ImageRegistry) CheckOrCreateProjectForUser(c context.Context, userName string) error {
	return r.CheckOrCreateProjectForUserWithDB(c, query.Q.DB(), userName)
}

// CheckOrCreateProjectForUserWithDB reuses the submission's pinned connection for quota updates.
func (r *ImageRegistry) CheckOrCreateProjectForUserWithDB(c context.Context, db *gorm.DB, userName string) error {
	projectName := fmt.Sprintf("user-%s", userName)
	if exist, _ := r.harborClient.ProjectExists(c, projectName); exist {
		return nil
	}

	u := query.Use(db).User
	if _, err := u.WithContext(c).Where(u.Name.Eq(userName)).
		Update(u.ImageQuota, DefaultQuotaSize); err != nil {
		klog.Errorf("save user imageQuota failed, err:%v", err)
		return err
	}

	if err := r.harborClient.NewProject(c, &harbormodelv2.ProjectReq{
		ProjectName:  projectName,
		Public:       &ProjectIsPublic,
		StorageLimit: &DefaultQuotaSize,
	}); err != nil {
		klog.Errorf("create harbor project failed! err:%+v", err)
		return err
	}
	klog.Info("create harbor project success!")
	return nil
}

func (r *ImageRegistry) getImageInfo(fullImageURL string) (projectName, imageName, imageTag string, err error) {
	// fullImageURL like: crater-harbor-URL/crater-images/crater:latest
	// projectName: crater-images, imageName: crater, imageTag: latest
	// get projectName, imageName, imageTag from fullImageURL by regex
	// check if full image url starts with inner registry
	if !strings.HasPrefix(fullImageURL, r.harborClient.RegistryServer) {
		// skip delete if image is not in inner registry
		return "", "", "", fmt.Errorf("image is not in inner registry: %s", fullImageURL)
	}

	regexPattern := fmt.Sprintf(`%s/(.*?)/(.*?):(.*?)$`, r.harborClient.RegistryServer)
	re := regexp.MustCompile(regexPattern)
	matches := re.FindStringSubmatch(fullImageURL)
	exceptedMatchesLen := 4
	if len(matches) != exceptedMatchesLen {
		klog.Errorf("invalid full image url: %s", fullImageURL)
		return "", "", "", fmt.Errorf("invalid full image url: %s", fullImageURL)
	}
	projectName = matches[1]
	imageName = matches[2]
	imageTag = matches[3]
	return projectName, imageName, imageTag, nil
}

// DeleteImageFromProject deletes the image from the project.
func (r *ImageRegistry) DeleteImageFromProject(c context.Context, fullImageURL string) error {
	projectName, imageName, imageTag, err := r.getImageInfo(fullImageURL)
	if err != nil {
		return err
	}

	return r.harborClient.DeleteArtifact(c, projectName, imageName, imageTag)
}

var ErrInvalidStorageLimit = errors.New("storage limit must be positive and cover current usage")

func (r *ImageRegistry) UpdateQuotaForProject(c context.Context, projectName string, quotaSize int64) error {
	quota, err := r.projectStorageQuota(c, projectName)
	if err != nil {
		return err
	}
	if quotaSize <= 0 || quotaSize < quota.Used["storage"] {
		return ErrInvalidStorageLimit
	}
	// In goharbor-client v5.6.4 this method passes its ID directly to
	// PUT /quotas/{id}. Harbor quota IDs can differ from project IDs.
	if err := r.harborClient.UpdateStorageQuotaByProjectID(c, quota.ID, quotaSize); err != nil {
		return err
	}
	// The SDK may suppress an HTTP error. Confirm the same quota before recording success.
	updated, err := r.projectStorageQuota(c, projectName)
	if err != nil {
		return err
	}
	if updated.ID != quota.ID || updated.Hard["storage"] != quotaSize {
		return errors.New("could not confirm the updated Harbor storage limit")
	}
	return nil
}

func (r *ImageRegistry) GetImageSize(c context.Context, fullImageName string) (int64, error) {
	projectName, imageName, imageTag, err := r.getImageInfo(fullImageName)
	if err != nil {
		return 0, err
	}

	imageArtifact, err := r.harborClient.GetArtifact(c, projectName, imageName, imageTag)
	if err != nil {
		klog.Errorf("get image artifact failed! err:%+v", err)
		return 0, err
	}
	return imageArtifact.Size, nil
}

// GenerateRandomPassword generates a random 10-character password
func GenerateRandomPassword(length int) (string, error) {
	bytes := make([]byte, length)
	_, err := rand.Read(bytes)
	if err != nil {
		return "", err
	}

	// Encode the bytes to a base64 string and take the first 10 characters
	password := base64.URLEncoding.EncodeToString(bytes)[:length]
	return password, nil
}

func (r *ImageRegistry) CheckUserExist(c context.Context, userName string) bool {
	name := intstr.IntOrString{
		Type:   intstr.String,
		StrVal: userName,
	}
	if exist, _ := r.harborClient.UserExists(c, name); exist {
		return true
	}
	return false
}

func (r *ImageRegistry) CreateUser(c context.Context, userName string) (string, error) {
	email := userName + TmpEmailSuffix
	password, err := GenerateRandomPassword(PasswordLength)
	if err != nil {
		klog.Errorf("generate random password failed! err:%+v", err)
		return "", err
	}
	if err = r.harborClient.NewUser(c, userName, email, userName, password, ""); err != nil {
		klog.Errorf("create harbor user failed! err:%+v", err)
		return "", err
	}
	return password, nil
}

func (r *ImageRegistry) AddProjectMember(c context.Context, userName string) error {
	projectName := fmt.Sprintf("user-%s", userName)
	harborMember := &harbormodelv2.ProjectMember{
		RoleID: 1,
		MemberUser: &harbormodelv2.UserEntity{
			Username: userName,
		},
	}
	return r.harborClient.AddProjectMember(c, projectName, harborMember)
}

func (r *ImageRegistry) CheckOrCreateUser(c context.Context, userName string) (string, error) {
	if exist := r.CheckUserExist(c, userName); exist {
		return "", nil
	}
	password, err := r.CreateUser(c, userName)
	if err != nil {
		return "", err
	}

	if err = r.AddProjectMember(c, userName); err != nil {
		klog.Errorf("add project member failed! err:%+v", err)
		return password, err
	}

	return password, nil
}

func (r *ImageRegistry) DeleteUser(c context.Context, userName string) error {
	userResp, err := r.harborClient.GetUserByName(c, userName)
	if err != nil {
		klog.Errorf("get harbor user failed! err:%+v", err)
		return err
	}
	return r.harborClient.DeleteUser(c, userResp.UserID)
}

func (r *ImageRegistry) GetProjectDetail(c context.Context, userName string) (PorjetcDetail, error) {
	projectName := fmt.Sprintf("user-%s", userName)
	if exist, _ := r.harborClient.ProjectExists(c, projectName); !exist {
		return PorjetcDetail{ProjectName: projectName, UsedSize: 0, TotalSize: DefaultQuotaSize}, nil
	}
	used, total, err := r.GetProjectQuota(c, projectName)
	if err != nil {
		return PorjetcDetail{}, err
	}

	detail := PorjetcDetail{
		ProjectName: projectName,
		UsedSize:    used,
		TotalSize:   total,
	}
	return detail, nil
}

func (r *ImageRegistry) GetProjectQuota(c context.Context, projectName string) (used, total int64, err error) {
	quota, err := r.projectStorageQuota(c, projectName)
	if err != nil {
		return 0, 0, err
	}
	return quota.Used["storage"], quota.Hard["storage"], nil
}

func (r *ImageRegistry) projectStorageQuota(c context.Context, projectName string) (*harbormodelv2.Quota, error) {
	project, err := r.harborClient.GetProject(c, projectName)
	if err != nil {
		return nil, err
	}
	if project == nil || project.ProjectID <= 0 || project.Name != projectName {
		return nil, errors.New("unexpected Harbor project")
	}
	quota, err := r.harborClient.GetQuotaByProjectID(c, int64(project.ProjectID))
	if err != nil {
		return nil, err
	}
	if quota == nil || quota.ID <= 0 {
		return nil, errors.New("missing Harbor project storage quota")
	}
	used, hasUsed := quota.Used["storage"]
	limit, hasLimit := quota.Hard["storage"]
	if !hasUsed || !hasLimit || used < 0 || limit < -1 {
		return nil, errors.New("invalid Harbor project storage quota")
	}
	return quota, nil
}

func (r *ImageRegistry) GetHarborIP() string {
	return "https://" + r.harborClient.RegistryServer
}
