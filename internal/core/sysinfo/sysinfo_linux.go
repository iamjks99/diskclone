//go:build linux

package sysinfo

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ListDrives enumerates mounted storage filesystems on Linux.
func ListDrives() ([]DriveInfo, error) {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	skipFS := map[string]bool{
		"proc": true, "sysfs": true, "devtmpfs": true, "devpts": true,
		"tmpfs": true, "cgroup": true, "cgroup2": true, "pstore": true,
		"securityfs": true, "debugfs": true, "tracefs": true, "configfs": true,
		"fusectl": true, "mqueue": true, "hugetlbfs": true, "autofs": true,
		"binfmt_misc": true, "efivarfs": true, "squashfs": true, "overlay": true,
		"nsfs": true, "ramfs": true, "rpc_pipefs": true,
	}

	seen := map[string]bool{}
	var drives []DriveInfo
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		device := fields[0]
		mountPoint := unescapeMountPath(fields[1])
		fsType := fields[2]

		if skipFS[fsType] {
			continue
		}
		if strings.HasPrefix(mountPoint, "/proc") ||
			strings.HasPrefix(mountPoint, "/sys") ||
			strings.HasPrefix(mountPoint, "/dev") ||
			strings.HasPrefix(mountPoint, "/run") ||
			strings.HasPrefix(mountPoint, "/snap") {
			continue
		}
		if seen[mountPoint] {
			continue
		}
		seen[mountPoint] = true

		total, free, err := DiskFreeSpace(mountPoint)
		if err != nil || total == 0 {
			continue
		}

		drives = append(drives, DriveInfo{
			Path:       mountPoint,
			Label:      device,
			FSType:     fsType,
			DriveType:  "Mounted Volume",
			TotalBytes: total,
			FreeBytes:  free,
		})
	}
	return drives, nil
}

func unescapeMountPath(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

// DiskFreeSpace returns total and available bytes for the filesystem containing path.
func DiskFreeSpace(path string) (uint64, uint64, error) {
	checkPath := path
	for {
		var st syscall.Statfs_t
		if err := syscall.Statfs(checkPath, &st); err == nil {
			bsize := uint64(st.Bsize)
			total := st.Blocks * bsize
			free := st.Bavail * bsize
			return total, free, nil
		}
		parent := filepath.Dir(checkPath)
		if parent == checkPath {
			return 0, 0, errors.New("디스크 여유 공간을 확인할 수 없습니다")
		}
		checkPath = parent
	}
}

// LongPath is a no-op on Linux.
func LongPath(p string) string {
	return p
}

// SyncDir flushes directory metadata to disk after atomic rename.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// IsNoSpaceErrPlatform checks POSIX ENOSPC / EDQUOT.
func IsNoSpaceErrPlatform(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

// IsProcessAlive checks if a PID exists on Linux.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
