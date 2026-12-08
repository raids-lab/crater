package ceph

import (
	"context"

	"github.com/raids-lab/crater/pkg/storagequota"
)

func GetStorageMetadata(
	ctx context.Context, scopeRoot, relativePath string, prefix StoragePrefixConfig,
) (storagequota.FileMetadata, error) {
	root, err := logicalPathToStorageRelativePath(scopeRoot, prefix)
	if err != nil {
		return storagequota.FileMetadata{}, err
	}
	return storageQuotaClient().GetFileMetadata(ctx, root, relativePath)
}

func ListStorageMetadata(
	ctx context.Context, scopeRoot, relativePath, search string, cursor, limit int, prefix StoragePrefixConfig,
) (storagequota.FilePage, error) {
	root, err := logicalPathToStorageRelativePath(scopeRoot, prefix)
	if err != nil {
		return storagequota.FilePage{}, err
	}
	return storageQuotaClient().ListFileMetadata(ctx, root, relativePath, search, cursor, limit)
}
