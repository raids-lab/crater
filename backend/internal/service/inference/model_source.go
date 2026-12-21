package inference

import (
	"cmp"
	"context"
	"errors"
	"path"
	"strings"

	"gorm.io/gen/field"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	datasetservice "github.com/raids-lab/crater/internal/service/dataset"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func (mgr *Service) loadAccessibleModelDataset(ctx context.Context, datasetID uint, token util.JWTMessage) (*model.Dataset, error) {
	d := mgr.db.Dataset
	candidate := d.WithContext(ctx).Where(d.ID.Eq(datasetID), d.Type.Eq(string(model.DataTypeModel)))
	dataset, err := candidate.Where(field.Or(d.UserID.Eq(token.UserID), datasetservice.ShareCondition(ctx, mgr.db, token))).First()
	if err == nil {
		return dataset, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "look up platform model failed")
	}
	// Preserve the API distinction between a missing model and denied access.
	count, err := d.WithContext(ctx).Where(d.ID.Eq(datasetID), d.Type.Eq(string(model.DataTypeModel))).Count()
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "look up platform model failed")
	}
	if count == 0 {
		return nil, bizerr.NotFound.DataBaseNotFound.New("selected platform model was not found")
	}
	return nil, bizerr.Forbidden.PermissionDenied.New("you do not have permission to use the selected platform model")
}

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

func servingRuntimeImage() (string, error) {
	image := cmp.Or(strings.TrimSpace(config.GetConfig().Kthena.RuntimeImage), kthena.VLLMImage)
	if !kthena.PinnedImage(image) {
		return "", bizerr.Conflict.ResourceStatusError.New("the serving runtime image must use a fixed version or digest")
	}
	return image, nil
}
