package inference

import (
	"github.com/raids-lab/crater/internal/serving"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/pkg/config"
)

func servingRuntimeImage() (string, error) {
	image := nonEmpty(config.GetConfig().Kthena.RuntimeImage, kthena.VLLMImage)
	if !serving.PinnedImage(image) {
		return "", bizerr.Conflict.ResourceStatusError.New("the serving runtime image must use a fixed version or digest")
	}
	return image, nil
}
