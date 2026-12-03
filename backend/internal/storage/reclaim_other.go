//go:build !linux

package storage

import "os"

func lockReclaimStorage(_ *os.Root) (func(), error) {
	return nil, errRemoveOperationUnsupported
}

func reclaimDirectoryIdentity(_ os.FileInfo) (string, error) {
	return "", errRemoveOperationUnsupported
}
