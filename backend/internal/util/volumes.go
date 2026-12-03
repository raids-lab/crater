package util

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	v1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/config"
)

type VolumeType uint

const (
	_ VolumeType = iota
	FileType
	DataType
)

type JobSource uint

const (
	_ JobSource = iota
	Task
	ImageCreate
)

type VolumeMount struct {
	Type      VolumeType `json:"type"`
	DatasetID uint       `json:"datasetID"`
	SubPath   string     `json:"subPath"`
	MountPath string     `json:"mountPath"`
}

// ResolveVolumeMount resolves the subpath and PVC for a resource mount.
func ResolveVolumeMount(c context.Context, token JWTMessage, vm VolumeMount, source JobSource) (v1.VolumeMount, error) {
	cfg := config.GetConfig()
	if vm.Type == FileType {
		normalized, err := normalizeFileMountPath(vm.SubPath)
		if err != nil {
			return v1.VolumeMount{}, err
		}
		vm.SubPath = normalized
	}

	mount := v1.VolumeMount{
		Name:      cfg.Storage.PVC.ReadWriteMany,
		MountPath: vm.MountPath,
	}
	switch {
	case vm.Type == DataType:
		datasetPath, editable, err := GetSubPathByDatasetVolume(c, token.UserID, vm.DatasetID)
		if err != nil {
			return v1.VolumeMount{}, err
		}
		if err := ValidateResourcePath(datasetPath); err != nil {
			return v1.VolumeMount{}, err
		}
		mount.SubPath, mount.ReadOnly = datasetPath, !editable
	case strings.HasPrefix(vm.SubPath, "public"):
		mount.SubPath = filepath.Clean(cfg.Storage.Prefix.Public + strings.TrimPrefix(vm.SubPath, "public"))
		mount.ReadOnly = IsReadOnly(token.PublicAccessMode) || source == ImageCreate
	case strings.HasPrefix(vm.SubPath, "account"):
		a := query.Account
		account, err := a.WithContext(c).Where(a.ID.Eq(token.AccountID)).First()
		if err != nil {
			return v1.VolumeMount{}, err
		}
		mount.SubPath = filepath.Clean(cfg.Storage.Prefix.Account + "/" + account.Space + strings.TrimPrefix(vm.SubPath, "account"))
		mount.ReadOnly = IsReadOnly(token.AccountAccessMode) || source == ImageCreate
	case strings.HasPrefix(vm.SubPath, "user"):
		u := query.User
		user, err := u.WithContext(c).Where(u.ID.Eq(token.UserID)).First()
		if err != nil {
			return v1.VolumeMount{}, err
		}
		mount.SubPath = filepath.Clean(cfg.Storage.Prefix.User + "/" + user.Space + strings.TrimPrefix(vm.SubPath, "user"))
		mount.ReadOnly = source == ImageCreate
	default:
		return v1.VolumeMount{}, fmt.Errorf("invalid mount path format: %s", vm.SubPath)
	}
	if mount.ReadOnly && cfg.Storage.PVC.ReadOnlyMany != nil {
		mount.Name = *cfg.Storage.PVC.ReadOnlyMany
	}
	return mount, nil
}

func normalizeFileMountPath(raw string) (string, error) {
	normalized, err := NormalizeResourcePath(raw)
	if err != nil {
		return "", err
	}
	return normalized, ValidateResourcePath(normalized)
}

// isReadOnly determines the appropriate PVC and read-only flag based on the access mode
func IsReadOnly(accessMode model.AccessMode) bool {
	switch accessMode {
	case model.AccessModeRO, model.AccessModeAO:
		// Read-only access
		return true
	case model.AccessModeRW:
		// Read-write access
		return false
	default:
		// Invalid access mode
		return true
	}
}

// 创建 PVC Volume
func CreateVolume(volumeName string) v1.Volume {
	return v1.Volume{
		Name: volumeName,
		VolumeSource: v1.VolumeSource{
			PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{
				ClaimName: volumeName,
			},
		},
	}
}

func GetSubPathByDatasetVolume(c context.Context,
	userID, datasetID uint) (subPath string, editable bool, err error) {
	ud := query.UserDataset
	d := query.Dataset
	ad := query.AccountDataset
	ua := query.UserAccount
	dataset, err := d.WithContext(c).Where(d.ID.Eq(datasetID)).First()
	if err != nil {
		return "", false, err
	}
	editable = dataset.Extra.Data().Editable
	// Find()方法没找到不会报err，而是返回nil
	accountDatasets, err := ad.WithContext(c).Where(ad.DatasetID.Eq(datasetID)).Find()
	if err != nil {
		return "", false, err
	}
	for _, accountDataset := range accountDatasets {
		_, err = ua.WithContext(c).Where(ua.AccountID.Eq(accountDataset.AccountID), ua.UserID.Eq(userID)).First()
		if err == nil {
			return dataset.URL, editable, nil
		}
	}
	_, err = ud.WithContext(c).Where(ud.UserID.Eq(userID), ud.DatasetID.Eq(datasetID)).First()
	if err != nil {
		return "", false, err
	}

	return dataset.URL, editable, nil
}
