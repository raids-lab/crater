package handler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func (mgr *KthenaMgr) loadAccessibleModelDataset(ctx context.Context, datasetID uint, token util.JWTMessage) (*model.Dataset, error) {
	d := mgr.db.Dataset
	dataset, err := d.WithContext(ctx).Where(d.ID.Eq(datasetID), d.Type.Eq(string(model.DataTypeModel))).First()
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, bizerr.NotFound.DataBaseNotFound.New("selected platform model was not found")
		}
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "look up platform model failed")
	}
	if dataset.UserID == token.UserID {
		return dataset, nil
	}
	ud := mgr.db.UserDataset
	if _, err := ud.WithContext(ctx).Where(ud.UserID.Eq(token.UserID), ud.DatasetID.Eq(datasetID)).First(); err == nil {
		return dataset, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "check platform model access failed")
	}
	qd := mgr.db.AccountDataset
	accountGrants := qd.WithContext(ctx).Where(qd.AccountID.In(token.AccountID, model.DefaultAccountID), qd.DatasetID.Eq(datasetID))
	if _, err := accountGrants.First(); err == nil {
		return dataset, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "check platform model access failed")
	}
	return nil, bizerr.Forbidden.PermissionDenied.New("you do not have permission to use the selected platform model")
}

func datasetToKthenaModelURI(dataset *model.Dataset) string {
	url := strings.TrimSpace(dataset.URL)
	if strings.HasPrefix(url, "pvc://") {
		return url
	}
	return "pvc://" + datasetModelCacheMountPath() + "/" + strings.TrimLeft(url, "/")
}

func datasetModelCacheURI() string {
	pvcName := strings.TrimSpace(config.GetConfig().Storage.PVC.ReadWriteMany)
	if pvcName == "" {
		return ""
	}
	return "pvc://" + pvcName
}

func datasetModelCacheMountPath() string {
	pvcName := strings.TrimSpace(config.GetConfig().Storage.PVC.ReadWriteMany)
	if pvcName == "" {
		return ""
	}
	return "/" + strings.Trim(pvcName, "/")
}

func stringValue(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func nonEmpty(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}
