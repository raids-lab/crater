package storage

import (
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

const reclaimLockFileMode os.FileMode = 0o600

func lockReclaimStorage(root *os.Root) (func(), error) {
	file, err := root.OpenFile(".crater-reclaim.lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, reclaimLockFileMode)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}

func reclaimDirectoryIdentity(info os.FileInfo) (string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ino == 0 {
		return "", errRemoveTargetChanged
	}
	return strconv.FormatUint(stat.Ino, 10), nil
}
