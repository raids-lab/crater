package utils

import (
	"fmt"
	"strings"
	"time"

	// reference: https://stackoverflow.com/questions/60103251/time-loadlocation-works-regularly-but-throws-an-error-on-my-docker-instance-how
	_ "time/tzdata"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/uuid"

	"github.com/raids-lab/crater/pkg/config"
)

// SplitImageLink extracts a Harbor artifact reference. In a tag@digest
// reference Harbor must look up the digest even when the tag has moved.
func SplitImageLink(imageLink string) (host, project, repository, reference string, err error) {
	parts := strings.SplitN(imageLink, "/", 3)
	if len(parts) != 3 {
		return "", "", "", "", fmt.Errorf("invalid image link: %s", imageLink)
	}
	repository, reference, err = GetImageNameAndTag(imageLink)
	if err != nil {
		return "", "", "", "", err
	}
	if _, digest, pinned := strings.Cut(imageLink, "@"); pinned {
		reference = digest
	}
	if reference == "" {
		return "", "", "", "", fmt.Errorf("image link needs a tag or digest: %s", imageLink)
	}
	return parts[0], parts[1], repository, reference, nil
}

// GetImageNameAndTag keeps the repository path within the source project when
// naming a new build or snapshot. A digest pins the source but is never a tag.
func GetImageNameAndTag(imageLink string) (repository, tag string, err error) {
	if _, err = name.ParseReference(imageLink); err != nil {
		return "", "", fmt.Errorf("invalid base image: %w", err)
	}
	base, _, _ := strings.Cut(imageLink, "@")
	parts := strings.SplitN(base, "/", 3) // [registry/] [project/] repository[:tag]
	repository, tag, _ = strings.Cut(parts[len(parts)-1], ":")
	return repository, tag, nil
}

func GenerateNewImageLinkForEnvdBuild(username, python, base, imageName, imageTag string) (newImageLink string, err error) {
	registryServer := config.GetConfig().Registry.Harbor.Server
	registryProject := fmt.Sprintf("user-%s", username)
	if imageName == "" {
		imageName = "envd"
	}
	if imageTag == "" {
		if base == "" {
			imageTag = fmt.Sprintf("py%s-%s", python, uuid.New().String()[:4])
		} else {
			imageTag = fmt.Sprintf("py%s-%s-%s", python, base, uuid.New().String()[:4])
		}
	}
	newImageLink = fmt.Sprintf("%s/%s/%s:%s", registryServer, registryProject, imageName, imageTag)
	return newImageLink, nil
}

func GenerateNewImageLinkForDockerfileBuild(imageLink, username, imageName, imageTag string) (newImageLink string, err error) {
	registryServer := config.GetConfig().Registry.Harbor.Server
	registryProject := fmt.Sprintf("user-%s", username)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	if imageName == "" {
		if imageName, _, err = GetImageNameAndTag(imageLink); err != nil {
			return "", err
		}
	}
	if imageTag == "" {
		now := time.Now().In(loc)
		imageTag = fmt.Sprintf("%02d%02d%02d%02d-%s", now.Month(), now.Day(), now.Hour(), now.Minute(), uuid.New().String()[:4])
	}
	newImageLink = fmt.Sprintf("%s/%s/%s:%s", registryServer, registryProject, imageName, imageTag)
	return newImageLink, nil
}
