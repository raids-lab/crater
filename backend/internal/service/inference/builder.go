package inference

import (
	"context"
	"path"
	"strings"

	"github.com/raids-lab/crater/internal/serving"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func (mgr *Service) resolveServingModel(ctx context.Context, req *serving.DeploymentSpec, token util.JWTMessage) error {
	req.Name = strings.TrimSpace(req.Name)
	if errs := validation.IsDNS1123Label(req.Name); len(errs) > 0 {
		return bizerr.BadRequest.ParameterError.New("name must be a valid Kubernetes name with lowercase letters, digits, or hyphens")
	}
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
	req.ModelURI = datasetToKthenaModelURI(dataset)
	req.ServedModel = dataset.Name
	req.CacheURI = datasetModelCacheURI()
	return nil
}
