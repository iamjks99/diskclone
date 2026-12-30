//go:build !linux && !windows

package sysinfo

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// ListDrives returns the root volume as a fallback on non-Linux/Windows Unix systems.
func ListDrives() ([]DriveInfo, error) {
	total, free, err := DiskFreeSpace("/")
	if err != nil {
		return nil, err
	}
	return []DriveInfo{{
		Path:       "/",
		Label:      "root",
		FSType:     "unix",
		DriveType:  "Volume",
		TotalBytes: total,
		FreeBytes:  free,
	}}, nil
}

// DiskFreeSpace returns total and free bytes on Unix systems.
func DiskFreeSpace(path string) (uint64, uint64, error) {
	checkPath := path
	for {
		var st syscall.Statfs_t
		if err := syscall.Statfs(checkPath, &st); err == nil {
			bsize := uint64(st.Bsize)
			return st.Blocks * bsize, st.Bavail * bsize, nil
		}
		parent := filepath.Dir(checkPath)
		if parent == checkPath {
			return 0, 0, errors.New("디스크 여유 공간을 확인할 수 없습니다")
		}
		checkPath = parent
	}
}

func LongPath(p string) string {
	return p
}

func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func IsNoSpaceErrPlatform(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
