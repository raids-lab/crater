package inference

import (
	"context"
	"errors"
	"strings"

	datasetservice "github.com/raids-lab/crater/internal/service/dataset"
	"gorm.io/gen/field"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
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

func nonEmpty(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}
