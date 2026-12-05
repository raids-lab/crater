package handler

import (
	"strings"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/pkg/config"
)

func servingRuntimeImage() (string, error) {
	image := nonEmpty(config.GetConfig().Kthena.RuntimeImage, kthena.VLLMImage)
	if !pinnedServingImage(image) {
		return "", bizerr.Conflict.ResourceStatusError.New("the serving runtime image must use a fixed version or digest")
	}
	return image, nil
}

func pinnedServingImage(image string) bool {
	if strings.TrimSpace(image) != image || strings.ContainsAny(image, " \t\n") {
		return false
	}
	if _, digest, ok := strings.Cut(image, "@sha256:"); ok {
		const sha256HexLength = 64
		if len(digest) != sha256HexLength {
			return false
		}
		for _, c := range digest {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return false
			}
		}
		return true
	}
	leaf := image[strings.LastIndex(image, "/")+1:]
	_, tag, ok := strings.Cut(leaf, ":")
	return ok && tag != "" && tag != "latest"
}
