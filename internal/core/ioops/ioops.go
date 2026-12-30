package ioops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"diskclone/internal/core/controller"
	"diskclone/internal/core/sysinfo"
)

// ErrIOTimeout is returned when a disk read, write, or fsync stalls beyond the configured timeout.
var ErrIOTimeout = errors.New("디스크 I/O 응답 시간 초과 (배드섹터 또는 장치 지연 의심)")

// TailVerifyMaxBytes is the maximum tail window (1 MiB) verified during byte-level crash resume.
const TailVerifyMaxBytes int64 = 1024 * 1024

// ReadAtWithTimeout reads len(buf) bytes from f at offset with a stall timeout watchdog.
func ReadAtWithTimeout(ctx context.Context, f *os.File, buf []byte, offset int64, timeout time.Duration) (int, error) {
	if timeout <= 0 {
		return f.ReadAt(buf, offset)
	}
	type result struct {
		n   int
		err error
	}
	ch := make(chan result, 1)
	go func() {
		n, err := f.ReadAt(buf, offset)
		ch <- result{n: n, err: err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res.n, res.err
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-timer.C:
		return 0, fmt.Errorf("%w (읽기, offset=%d, %s 초과)", ErrIOTimeout, offset, timeout)
	}
}

// WriteAtWithTimeout writes buf to f at offset with a stall timeout watchdog.
func WriteAtWithTimeout(ctx context.Context, f *os.File, buf []byte, offset int64, timeout time.Duration) (int, error) {
	if timeout <= 0 {
		return f.WriteAt(buf, offset)
	}
	type result struct {
		n   int
		err error
	}
	ch := make(chan result, 1)
	go func() {
		n, err := f.WriteAt(buf, offset)
		ch <- result{n: n, err: err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res.n, res.err
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-timer.C:
		return 0, fmt.Errorf("%w (쓰기, offset=%d, %s 초과)", ErrIOTimeout, offset, timeout)
	}
}

// ReadWithTimeout reads sequentially from f with a stall timeout watchdog.
func ReadWithTimeout(ctx context.Context, f *os.File, buf []byte, timeout time.Duration) (int, error) {
	if timeout <= 0 {
		return f.Read(buf)
	}
	type result struct {
		n   int
		err error
	}
	ch := make(chan result, 1)
	go func() {
		n, err := f.Read(buf)
		ch <- result{n: n, err: err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res.n, res.err
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-timer.C:
		return 0, fmt.Errorf("%w (순차 읽기, %s 초과)", ErrIOTimeout, timeout)
	}
}

// SyncWithTimeout executes f.Sync() guarded by a stall timeout watchdog.
func SyncWithTimeout(ctx context.Context, f *os.File, timeout time.Duration) error {
	if timeout <= 0 {
		return f.Sync()
	}
	ch := make(chan error, 1)
	go func() {
		ch <- f.Sync()
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return fmt.Errorf("%w (fsync, %s 초과)", ErrIOTimeout, timeout)
	}
}

// ComputeSHA256Hex returns the SHA-256 hex digest of a byte slice.
func ComputeSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// VerifyBlockMatch compares [offset, offset+length) between srcFile and partFile byte-for-byte
// and optionally checks expectedSHA256.
func VerifyBlockMatch(ctx context.Context, srcFile, partFile *os.File, offset, length int64, expectedSHA256 string, timeout time.Duration) (bool, error) {
	if length <= 0 {
		return true, nil
	}
	if length > TailVerifyMaxBytes {
		offset += length - TailVerifyMaxBytes
		length = TailVerifyMaxBytes
	}

	srcBuf := make([]byte, length)
	partBuf := make([]byte, length)

	sn, err := ReadAtWithTimeout(ctx, srcFile, srcBuf, offset, timeout)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if int64(sn) != length {
		return false, nil
	}

	pn, err := ReadAtWithTimeout(ctx, partFile, partBuf, offset, timeout)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if int64(pn) != length {
		return false, nil
	}

	if !bytes.Equal(srcBuf, partBuf) {
		return false, nil
	}
	if expectedSHA256 != "" && ComputeSHA256Hex(partBuf) != expectedSHA256 {
		return false, nil
	}
	return true, nil
}

// HashFile streams a file from disk with pause/timeout support and returns its SHA-256 hex digest.
func HashFile(
	ctx context.Context,
	path string,
	chunkSize int64,
	ioTimeout time.Duration,
	ctrl *controller.Controller,
	onBytes func(int64),
) (string, error) {
	f, err := os.Open(sysinfo.LongPath(path))
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, chunkSize)

	for {
		if ctrl != nil {
			if err := ctrl.WaitIfPaused(ctx); err != nil {
				return "", err
			}
		} else if ctx.Err() != nil {
			return "", ctx.Err()
		}

		n, rerr := ReadWithTimeout(ctx, f, buf, ioTimeout)
		if n > 0 {
			_, _ = h.Write(buf[:n])
			if onBytes != nil {
				onBytes(int64(n))
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return "", rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashPairParallel computes SHA-256 of source and target files concurrently (maximizing dual-HDD read throughput).
func HashPairParallel(
	ctx context.Context,
	srcPath, dstPath string,
	chunkSize int64,
	ioTimeout time.Duration,
	ctrl *controller.Controller,
	onDstBytes func(int64),
) (string, string, error) {
	var wg sync.WaitGroup
	var srcHash, dstHash string
	var srcErr, dstErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		srcHash, srcErr = HashFile(ctx, srcPath, chunkSize, ioTimeout, ctrl, nil)
	}()
	go func() {
		defer wg.Done()
		dstHash, dstErr = HashFile(ctx, dstPath, chunkSize, ioTimeout, ctrl, onDstBytes)
	}()
	wg.Wait()

	if srcErr != nil {
		return "", "", fmt.Errorf("소스 파일(%s): %w", filepath.Base(srcPath), srcErr)
	}
	if dstErr != nil {
		return "", "", fmt.Errorf("대상 파일(%s): %w", filepath.Base(dstPath), dstErr)
	}
	return srcHash, dstHash, nil
}

// AtomicReplaceFile atomically promotes partPath to dstPath, restores mtime/mode, and optionally fsyncs parent dir.
func AtomicReplaceFile(partPath, dstPath string, modTime time.Time, mode fs.FileMode, syncParentDir bool) error {
	partLong := sysinfo.LongPath(partPath)
	dstLong := sysinfo.LongPath(dstPath)

	if existing, err := os.Lstat(dstLong); err == nil {
		if existing.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(dstLong, existing.Mode().Perm()|0o200)
		}
		if runtime.GOOS == "windows" {
			_ = os.Remove(dstLong)
		}
	}

	if err := os.Rename(partLong, dstLong); err != nil {
		return fmt.Errorf("임시 파일 최종 반영(rename) 실패: %w", err)
	}
	_ = os.Chtimes(dstLong, modTime, modTime)
	if runtime.GOOS != "windows" {
		_ = os.Chmod(dstLong, mode.Perm())
	}
	if syncParentDir {
		_ = sysinfo.SyncDir(filepath.Dir(dstPath))
	}
	return nil
}

// AtomicWriteBytes atomically writes raw bytes to targetPath via temp file + fsync + rename + dir fsync.
func AtomicWriteBytes(targetPath string, data []byte) error {
	tmpPath := targetPath + ".tmp"
	f, err := os.OpenFile(sysinfo.LongPath(tmpPath), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(sysinfo.LongPath(tmpPath), sysinfo.LongPath(targetPath)); err != nil {
		return err
	}
	_ = sysinfo.SyncDir(filepath.Dir(targetPath))
	return nil
}

// AtomicWriteJSON serializes v as indented JSON and atomically persists it to targetPath.
func AtomicWriteJSON(targetPath string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteBytes(targetPath, data)
}

// CopySymlink creates or updates a symbolic link at dstPath pointing to linkTarget.
func CopySymlink(dstPath, linkTarget string) error {
	dstLong := sysinfo.LongPath(dstPath)
	if err := os.MkdirAll(sysinfo.LongPath(filepath.Dir(dstPath)), 0o755); err != nil {
		return err
	}
	if cur, err := os.Readlink(dstLong); err == nil && cur == linkTarget {
		return nil
	}
	_ = os.Remove(dstLong)
	return os.Symlink(linkTarget, dstLong)
}
