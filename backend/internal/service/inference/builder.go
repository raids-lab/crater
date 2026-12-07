package inference

import (
	"context"
	"path"
	"strings"

	"github.com/raids-lab/crater/internal/kthena"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func (mgr *Service) resolveServingModel(ctx context.Context, req *kthena.CreateSpec, token util.JWTMessage) error {
	dataset, err := mgr.loadAccessibleModelDataset(ctx, req.PlatformModelID, token)
	if err != nil {
		return err
	}
	req.ModelSubPath = strings.TrimLeft(dataset.URL, "/")
	if req.ModelSubPath == "" || req.ModelSubPath == "." || path.Clean(req.ModelSubPath) != req.ModelSubPath ||
		strings.HasPrefix(req.ModelSubPath, "..") || strings.Contains(req.ModelSubPath, "://") {
		return bizerr.BadRequest.ParameterError.New("platform model storage path is invalid")
	}
	req.ModelPVC = strings.TrimSpace(config.GetConfig().Storage.PVC.ReadWriteMany)
	if req.ModelPVC == "" {
		return bizerr.Conflict.ResourceStatusError.New("platform model storage is not configured")
	}
	req.ServedModel = dataset.Name
	return nil
}
