package sysinfo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	StateDirName   = ".diskclone_state"
	LogFileName    = "diskclone.log"
	ReportFileName = "diskclone_report.txt"
	LockFileName   = "diskclone.lock"
	PartSuffix     = ".diskclone.part"
)

// DriveInfo represents an OS-level mounted drive, partition, or volume.
type DriveInfo struct {
	Path       string
	Label      string
	FSType     string
	DriveType  string
	TotalBytes uint64
	FreeBytes  uint64
}

// UsedBytes returns the used space in bytes.
func (d DriveInfo) UsedBytes() uint64 {
	if d.TotalBytes >= d.FreeBytes {
		return d.TotalBytes - d.FreeBytes
	}
	return 0
}

// FormatBytes formats a byte count into a human-readable string.
func FormatBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	if exp >= len(units) {
		exp = len(units) - 1
	}
	return fmt.Sprintf("%.2f %s", float64(b)/float64(div), units[exp])
}

// FormatSpeed formats bytes per second into a readable transfer rate.
func FormatSpeed(bytesPerSec float64) string {
	if bytesPerSec < 0 {
		bytesPerSec = 0
	}
	return FormatBytes(uint64(bytesPerSec)) + "/s"
}

// FormatDuration formats a duration as HH:MM:SS.
func FormatDuration(d time.Duration) string {
	if d < 0 {
		return "--:--:--"
	}
	totalSec := int64(d.Seconds())
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

// IsInternalMeta reports whether a relative path belongs to diskclone's own metadata/log storage.
func IsInternalMeta(relPath string) bool {
	p := filepath.ToSlash(filepath.Clean(relPath))
	p = strings.TrimPrefix(p, "./")
	if p == "." || p == "" {
		return false
	}
	top := p
	if idx := strings.IndexByte(p, '/'); idx >= 0 {
		top = p[:idx]
	}
	switch top {
	case StateDirName, LogFileName, ReportFileName, LockFileName:
		return true
	}
	return strings.HasSuffix(p, PartSuffix)
}

// IsNoSpaceError reports whether err indicates the destination filesystem is full.
func IsNoSpaceError(err error) bool {
	if err == nil {
		return false
	}
	if IsNoSpaceErrPlatform(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no space left on device") ||
		strings.Contains(msg, "not enough space on the disk") ||
		strings.Contains(msg, "disk full")
}

// IsTransientIOError classifies whether a low-level OS I/O error is eligible for retry.
func IsTransientIOError(err error) bool {
	if err == nil {
		return false
	}
	if IsNoSpaceError(err) {
		return false
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		return false
	}
	return true
}

// LockFile provides OS-level single-instance mutual exclusion on a destination directory.
type LockFile struct {
	path string
}

// AcquireLock creates an exclusive lock file inside <dstDir>/.diskclone_state/.
func AcquireLock(dstDir string, forceUnlock bool) (*LockFile, error) {
	stateDir := filepath.Join(dstDir, StateDirName)
	if err := os.MkdirAll(LongPath(stateDir), 0o755); err != nil {
		return nil, fmt.Errorf("대상 상태 디렉터리 생성 실패: %w", err)
	}
	lockPath := filepath.Join(stateDir, LockFileName)

	if forceUnlock {
		_ = os.Remove(LongPath(lockPath))
	}

	f, err := os.OpenFile(LongPath(lockPath), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			content, _ := os.ReadFile(LongPath(lockPath))
			if isStaleLock(string(content)) {
				_ = os.Remove(LongPath(lockPath))
				f, err = os.OpenFile(LongPath(lockPath), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("이미 다른 복제 작업이 대상 폴더에서 실행 중이거나 잠금 파일(%s)이 남아 있습니다. 강제 해제는 --force-unlock 옵션을 사용하세요", lockPath)
		}
	}
	defer f.Close()

	_, _ = fmt.Fprintf(f, "pid=%d\ntime=%s\n", os.Getpid(), time.Now().Format(time.RFC3339))
	_ = f.Sync()
	return &LockFile{path: lockPath}, nil
}

// Release removes the lock file.
func (l *LockFile) Release() error {
	if l == nil || l.path == "" {
		return nil
	}
	err := os.Remove(LongPath(l.path))
	l.path = ""
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func isStaleLock(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "pid=") {
			pidStr := strings.TrimSpace(strings.TrimPrefix(line, "pid="))
			pid, err := strconv.Atoi(pidStr)
			if err != nil || pid <= 0 {
				return true
			}
			return !IsProcessAlive(pid)
		}
	}
	return false
}
