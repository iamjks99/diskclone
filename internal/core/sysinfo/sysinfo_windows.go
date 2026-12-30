//go:build windows

package sysinfo

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procGetLogicalDrives     = kernel32.NewProc("GetLogicalDrives")
	procGetDriveTypeW        = kernel32.NewProc("GetDriveTypeW")
	procGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetVolumeInformation = kernel32.NewProc("GetVolumeInformationW")
	procOpenProcess          = kernel32.NewProc("OpenProcess")
	procCloseHandle          = kernel32.NewProc("CloseHandle")
)

const (
	driveRemovable = 2
	driveFixed     = 3
	driveRemote    = 4
	driveCDROM     = 5
	driveRAMDisk   = 6

	processQueryLimitedInfo = 0x1000
	errDiskFull             = syscall.Errno(112)
	errHandleDiskFull       = syscall.Errno(39)
)

// ListDrives enumerates mounted Windows drive letters (A:\ .. Z:\).
func ListDrives() ([]DriveInfo, error) {
	mask, _, err := procGetLogicalDrives.Call()
	if mask == 0 {
		return nil, err
	}

	var drives []DriveInfo
	for i := 0; i < 26; i++ {
		if (mask & (1 << uint(i))) == 0 {
			continue
		}
		root := fmt.Sprintf("%c:\\", 'A'+i)
		rootPtr, err := syscall.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		dtype, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rootPtr)))
		typeName := driveTypeName(uint32(dtype))

		total, free, err := DiskFreeSpace(root)
		if err != nil {
			continue
		}

		label, fsName := getVolumeInfo(root)
		drives = append(drives, DriveInfo{
			Path:       root,
			Label:      label,
			FSType:     fsName,
			DriveType:  typeName,
			TotalBytes: total,
			FreeBytes:  free,
		})
	}
	return drives, nil
}

func driveTypeName(t uint32) string {
	switch t {
	case driveFixed:
		return "Local HDD/SSD"
	case driveRemovable:
		return "Removable USB"
	case driveRemote:
		return "Network Drive"
	case driveCDROM:
		return "CD/DVD"
	case driveRAMDisk:
		return "RAM Disk"
	default:
		return "Unknown"
	}
}

func getVolumeInfo(root string) (string, string) {
	rootPtr, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return "", ""
	}
	volName := make([]uint16, 256)
	fsName := make([]uint16, 256)
	ret, _, _ := procGetVolumeInformation.Call(
		uintptr(unsafe.Pointer(rootPtr)),
		uintptr(unsafe.Pointer(&volName[0])),
		uintptr(len(volName)),
		0, 0, 0,
		uintptr(unsafe.Pointer(&fsName[0])),
		uintptr(len(fsName)),
	)
	if ret == 0 {
		return "", ""
	}
	return syscall.UTF16ToString(volName), syscall.UTF16ToString(fsName)
}

// DiskFreeSpace returns total and available bytes on Windows.
func DiskFreeSpace(path string) (uint64, uint64, error) {
	checkPath := path
	for {
		ptr, err := syscall.UTF16PtrFromString(checkPath)
		if err != nil {
			return 0, 0, err
		}
		var freeBytesAvail, totalBytes, totalFree uint64
		ret, _, callErr := procGetDiskFreeSpaceExW.Call(
			uintptr(unsafe.Pointer(ptr)),
			uintptr(unsafe.Pointer(&freeBytesAvail)),
			uintptr(unsafe.Pointer(&totalBytes)),
			uintptr(unsafe.Pointer(&totalFree)),
		)
		if ret != 0 {
			return totalBytes, freeBytesAvail, nil
		}
		parent := filepath.Dir(checkPath)
		if parent == checkPath {
			return 0, 0, callErr
		}
		checkPath = parent
	}
}

// LongPath applies the Windows \\?\ extended-length prefix for paths near/over MAX_PATH.
func LongPath(p string) string {
	if len(p) < 240 {
		return p
	}
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return p
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if strings.HasPrefix(abs, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(abs, `\\`)
	}
	return `\\?\` + abs
}

// SyncDir is a no-op on Windows (NTFS journals directory metadata on rename).
func SyncDir(dir string) error {
	return nil
}

// IsNoSpaceErrPlatform checks Windows ERROR_DISK_FULL / ERROR_HANDLE_DISK_FULL.
func IsNoSpaceErrPlatform(err error) bool {
	return errors.Is(err, errDiskFull) || errors.Is(err, errHandleDiskFull)
}

// IsProcessAlive checks if a Windows PID is still active.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, _, _ := procOpenProcess.Call(uintptr(processQueryLimitedInfo), 0, uintptr(pid))
	if h == 0 {
		return false
	}
	_, _, _ = procCloseHandle.Call(h)
	return true
}
