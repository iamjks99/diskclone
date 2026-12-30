package cloner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"diskclone/internal/biz/model"
	"diskclone/internal/core/checkpoint"
	"diskclone/internal/core/controller"
	"diskclone/internal/core/ioops"
	"diskclone/internal/core/logger"
	"diskclone/internal/core/sysinfo"
)

const emptyFileSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// Cloner implements cloning business policies: file-level skip, 2-tier crash-safe byte resume,
// exponential-backoff retries, ENOSPC auto-pause, on-demand cached directory creation, and batched WAL sync.
type Cloner struct {
	cfg         model.Config
	log         *logger.Logger
	ctrl        *controller.Controller
	stats       *model.StatsTracker
	store       *checkpoint.Store
	createdDirs map[string]bool
	copyBuf     []byte
}

// New creates a Cloner business service.
func New(cfg model.Config, log *logger.Logger, ctrl *controller.Controller, stats *model.StatsTracker, store *checkpoint.Store) *Cloner {
	cfg.Normalize()
	return &Cloner{
		cfg:         cfg,
		log:         log,
		ctrl:        ctrl,
		stats:       stats,
		store:       store,
		createdDirs: make(map[string]bool, 4096),
	}
}

// IsAlreadyCloned applies the file-level resume policy to decide whether a destination file can be skipped.
// Checks destination existence first to avoid unnecessary .part stat syscalls on fresh clones.
func (c *Cloner) IsAlreadyCloned(f model.FileEntry) bool {
	dstInfo, err := os.Lstat(sysinfo.LongPath(f.DstPath))
	if err != nil || !dstInfo.Mode().IsRegular() {
		return false
	}
	if dstInfo.Size() != f.Size {
		return false
	}

	// Only check for a leftover .part file if the destination file actually exists.
	if _, err := os.Stat(sysinfo.LongPath(f.DstPath + sysinfo.PartSuffix)); err == nil {
		return false
	}

	if entry, ok := c.store.GetCompleted(f.RelPath); ok {
		if entry.Size == f.Size && entry.ModTimeUnixNano == f.ModTime.UnixNano() {
			return true
		}
	}

	// FAT32/exFAT 2-second mtime resolution tolerance fallback.
	diff := dstInfo.ModTime().Sub(f.ModTime)
	if diff < 0 {
		diff = -diff
	}
	return diff <= 2*time.Second
}

// ensureDir creates dstDir (and parents) once and caches the entire chain inside c.cfg.Dest
// so hundreds of thousands of files never trigger redundant MkdirAll / Stat syscalls.
func (c *Cloner) ensureDir(dstDir string) error {
	clean := filepath.Clean(dstDir)
	if c.createdDirs[clean] {
		return nil
	}
	if err := os.MkdirAll(sysinfo.LongPath(clean), 0o755); err != nil {
		return err
	}
	rootClean := filepath.Clean(c.cfg.Dest)
	cur := clean
	for {
		c.createdDirs[cur] = true
		if cur == rootClean {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || !strings.HasPrefix(cur, rootClean) {
			break
		}
		cur = parent
	}
	return nil
}

// Execute clones all files immediately (creating parent folders on-demand so progress starts in <1s),
// then creates remaining empty directories, replicates symlinks, and restores directory metadata.
func (c *Cloner) Execute(ctx context.Context, plan *model.ScanPlan) (*model.CloneResult, error) {
	startTime := time.Now()
	c.stats.SetPhase(model.PhaseCloning)
	c.stats.SetStatusDetail("")
	c.log.State("복제 작업 시작: %s -> %s", c.cfg.Source, c.cfg.Dest)

	// Allocate reusable I/O buffer ONCE for the entire job (eliminates TB-scale GC churn on ~1M files).
	c.copyBuf = make([]byte, c.cfg.ChunkSize)
	defer func() {
		c.copyBuf = nil
		_ = c.store.Flush()
	}()

	res := &model.CloneResult{
		Plan:       plan,
		TotalBytes: plan.TotalBytes,
	}

	_ = c.store.SaveJobState(checkpoint.JobState{
		Source:     c.cfg.Source,
		Dest:       c.cfg.Dest,
		Status:     "CLONING",
		StartedAt:  startTime,
		TotalFiles: int64(len(plan.Files)),
		TotalBytes: plan.TotalBytes,
	})

	// 1. Clone regular files FIRST, creating parent directories on-demand via createdDirs cache.
	//    This guarantees file cloning & progress percentage begin immediately even with 300k+ folders.
	for _, f := range plan.Files {
		if paused, _ := c.ctrl.IsPaused(); paused {
			_ = c.store.Flush()
		}
		if err := c.ctrl.WaitIfPaused(ctx); err != nil {
			res.Cancelled = true
			_ = c.store.Flush()
			c.saveJobSnapshot("INTERRUPTED", res)
			return res, err
		}

		if c.IsAlreadyCloned(f) {
			// Record parent dir as known-existing in cache so empty-dir pass skips it.
			c.markDirChainCached(filepath.Dir(f.DstPath))
			c.stats.FinishFile(f.Size, true)
			res.CompletedFiles++
			res.SkippedFiles++
			res.CopiedBytes += f.Size
			continue
		}

		resumed, err := c.copyFileResilient(ctx, f)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				res.Cancelled = true
				_ = c.store.Flush()
				c.saveJobSnapshot("INTERRUPTED", res)
				c.log.State("사용자 중단/종료 감지: 현재 위치가 안전하게 저장되었습니다. 재실행 시 이어서 복사됩니다.")
				return res, err
			}
			c.stats.FailFile(f.RelPath)
			res.FailedItems = append(res.FailedItems, model.FailedItem{RelPath: f.RelPath, Reason: err.Error()})
			c.log.Error("파일 복제 최종 실패 (%s): %v", f.RelPath, err)
			if !c.cfg.ContinueOnError {
				_ = c.store.Flush()
				c.saveJobSnapshot("FAILED", res)
				return res, err
			}
			continue
		}

		if resumed {
			res.ResumedFiles++
		}
		c.stats.FinishFile(f.Size, false)
		res.CompletedFiles++
		res.CopiedBytes += f.Size
	}

	// Ensure all batched WAL records are flushed to disk before finishing directories.
	_ = c.store.Flush()

	// 2. Create any remaining empty directories not already created during file copying.
	totalDirs := len(plan.Dirs)
	if totalDirs > 0 {
		createdEmpty := 0
		for idx, d := range plan.Dirs {
			if err := c.ctrl.WaitIfPaused(ctx); err != nil {
				res.Cancelled = true
				c.saveJobSnapshot("INTERRUPTED", res)
				return res, err
			}
			cleanDst := filepath.Clean(d.DstPath)
			if c.createdDirs[cleanDst] {
				continue
			}
			if idx%500 == 0 || createdEmpty == 0 {
				c.stats.SetStatusDetail(fmt.Sprintf("빈 폴더 구조 생성 중 (%d / %d)", idx+1, totalDirs))
			}
			if err := c.ensureDir(cleanDst); err != nil {
				c.log.Error("폴더 생성 실패 (%s): %v", d.RelPath, err)
				res.FailedItems = append(res.FailedItems, model.FailedItem{RelPath: d.RelPath, Reason: err.Error()})
				if !c.cfg.ContinueOnError {
					return res, err
				}
				continue
			}
			createdEmpty++
		}
		if createdEmpty > 0 {
			c.log.Info("빈 폴더 %d개 생성 완료", createdEmpty)
		}
	}

	// 3. Replicate symlinks safely.
	for _, sl := range plan.Symlinks {
		if err := c.ctrl.WaitIfPaused(ctx); err != nil {
			res.Cancelled = true
			return res, err
		}
		if err := c.ensureDir(filepath.Dir(sl.DstPath)); err != nil {
			c.log.Warn("심볼릭 링크 상위 폴더 생성 실패 (%s): %v", sl.RelPath, err)
			continue
		}
		if err := ioops.CopySymlink(sl.DstPath, sl.SymlinkTarget); err != nil {
			c.log.Warn("심볼릭 링크 복제 실패 (%s -> %s): %v", sl.RelPath, sl.SymlinkTarget, err)
		}
	}

	// 4. Restore directory timestamps & permissions bottom-up (with live status & cancel support).
	if totalDirs > 0 {
		c.log.Info("디렉터리 속성 및 수정시각 복원 중 (%d개)...", totalDirs)
		for i := totalDirs - 1; i >= 0; i-- {
			doneCount := totalDirs - i
			if doneCount%1000 == 0 || doneCount == 1 {
				if err := c.ctrl.WaitIfPaused(ctx); err != nil {
					res.Cancelled = true
					c.saveJobSnapshot("INTERRUPTED", res)
					return res, err
				}
				c.stats.SetStatusDetail(fmt.Sprintf("디렉터리 수정시각/권한 복원 중 (%d / %d)", doneCount, totalDirs))
			}
			d := plan.Dirs[i]
			_ = os.Chtimes(sysinfo.LongPath(d.DstPath), d.ModTime, d.ModTime)
			if runtime.GOOS != "windows" {
				_ = os.Chmod(sysinfo.LongPath(d.DstPath), d.Mode.Perm())
			}
		}
	}
	c.stats.SetStatusDetail("")

	res.Elapsed = time.Since(startTime) - c.ctrl.TotalPausedDuration()
	if res.Elapsed < 0 {
		res.Elapsed = 0
	}

	status := "CLONED"
	if len(res.FailedItems) > 0 {
		status = "CLONED_WITH_ERRORS"
	}
	c.saveJobSnapshot(status, res)
	c.log.State("복제 단계 완료: 성공 %d개 (이어쓰기 건너뜀 %d개, 부분이어쓰기 %d개), 실패 %d개, 소요 %s",
		res.CompletedFiles, res.SkippedFiles, res.ResumedFiles, len(res.FailedItems), sysinfo.FormatDuration(res.Elapsed))

	return res, nil
}

func (c *Cloner) markDirChainCached(dstDir string) {
	rootClean := filepath.Clean(c.cfg.Dest)
	cur := filepath.Clean(dstDir)
	for {
		if c.createdDirs[cur] {
			break
		}
		c.createdDirs[cur] = true
		if cur == rootClean {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || !strings.HasPrefix(cur, rootClean) {
			break
		}
		cur = parent
	}
}

func (c *Cloner) saveJobSnapshot(status string, res *model.CloneResult) {
	snap := c.stats.Snapshot()
	_ = c.store.SaveJobState(checkpoint.JobState{
		Source:         c.cfg.Source,
		Dest:           c.cfg.Dest,
		Status:         status,
		StartedAt:      snap.StartedAt,
		TotalFiles:     snap.TotalFiles,
		TotalBytes:     snap.TotalBytes,
		CompletedFiles: res.CompletedFiles,
		CompletedBytes: res.CopiedBytes,
		FailedFiles:    int64(len(res.FailedItems)),
	})
}

func (c *Cloner) copyFileResilient(ctx context.Context, f model.FileEntry) (bool, error) {
	if err := c.ensureDir(filepath.Dir(f.DstPath)); err != nil {
		return false, fmt.Errorf("상위 폴더 생성 실패: %w", err)
	}

	partPath := f.DstPath + sysinfo.PartSuffix
	partLong := sysinfo.LongPath(partPath)
	srcLong := sysinfo.LongPath(f.SrcPath)

	// Zero-byte fast path.
	if f.Size == 0 {
		c.stats.BeginFile(f.RelPath, 0, 0)
		pf, err := os.OpenFile(partLong, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			return false, err
		}
		if err := pf.Close(); err != nil {
			return false, err
		}
		return false, c.commitFile(f, partPath, emptyFileSHA256, false)
	}

	// Large files (>= SyncIntervalBytes, default 16 MiB) get strict per-file fsync & byte checkpointing.
	// Small files use atomic .part->rename + batched WAL fsync (every 200 files / 2s), avoiding
	// 10-30ms HDD platter flush stalls on hundreds of thousands of small files.
	isLargeFile := f.Size >= c.cfg.SyncIntervalBytes

	srcFile, err := os.Open(srcLong)
	if err != nil {
		return false, fmt.Errorf("소스 파일 열기 실패: %w", err)
	}
	partFile, err := os.OpenFile(partLong, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		_ = srcFile.Close()
		return false, fmt.Errorf("임시 대상 파일 열기 실패: %w", err)
	}

	closeHandles := func() {
		if partFile != nil {
			_ = partFile.Close()
			partFile = nil
		}
		if srcFile != nil {
			_ = srcFile.Close()
			srcFile = nil
		}
	}
	defer closeHandles()

	offset, resumed := c.determineResumeOffset(ctx, f, srcFile, partFile)
	if resumed {
		c.log.State("[이어쓰기] %s — %s / %s 지점부터 재개합니다",
			f.RelPath, sysinfo.FormatBytes(uint64(offset)), sysinfo.FormatBytes(uint64(f.Size)))
	}
	c.stats.BeginFile(f.RelPath, f.Size, offset)

	var lastTailOffset, lastTailLen int64
	var lastTailHash string
	var bytesSinceSync int64

	fullHasher := sha256.New()
	canHashFull := offset == 0
	buf := c.copyBuf
	if int64(len(buf)) < c.cfg.ChunkSize {
		buf = make([]byte, c.cfg.ChunkSize)
	}
	attempt := 0

	reopenHandles := func() error {
		closeHandles()
		sf, err := os.Open(srcLong)
		if err != nil {
			return fmt.Errorf("소스 파일 재오픈 실패: %w", err)
		}
		pf, err := os.OpenFile(partLong, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			_ = sf.Close()
			return fmt.Errorf("대상 임시 파일 재오픈 실패: %w", err)
		}
		if err := pf.Truncate(offset); err != nil {
			_ = sf.Close()
			_ = pf.Close()
			return fmt.Errorf("임시 파일 크기 정렬 실패: %w", err)
		}
		srcFile = sf
		partFile = pf
		return nil
	}

	persistCheckpoint := func() error {
		if partFile != nil {
			if err := ioops.SyncWithTimeout(ctx, partFile, c.cfg.IOTimeout); err != nil {
				return err
			}
		}
		if offset > 0 && lastTailLen > 0 {
			_ = c.store.SaveInProgress(checkpoint.InProgressRecord{
				RelPath:         f.RelPath,
				TotalSize:       f.Size,
				SourceModTimeNs: f.ModTime.UnixNano(),
				CopiedBytes:     offset,
				TailOffset:      lastTailOffset,
				TailLength:      lastTailLen,
				TailSHA256:      lastTailHash,
			})
		}
		_ = c.store.Flush()
		bytesSinceSync = 0
		return nil
	}

	for offset < f.Size {
		if ctx.Err() != nil {
			_ = persistCheckpoint()
			return resumed, ctx.Err()
		}
		if paused, _ := c.ctrl.IsPaused(); paused {
			_ = persistCheckpoint()
			closeHandles()
			if err := c.ctrl.WaitIfPaused(ctx); err != nil {
				return resumed, err
			}
			if err := reopenHandles(); err != nil {
				return resumed, err
			}
		}

		toRead := c.cfg.ChunkSize
		if rem := f.Size - offset; rem < toRead {
			toRead = rem
		}
		chunk := buf[:toRead]

		rn, rerr := ioops.ReadAtWithTimeout(ctx, srcFile, chunk, offset, c.cfg.IOTimeout)
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			if errors.Is(rerr, context.Canceled) {
				_ = persistCheckpoint()
				return resumed, rerr
			}
			attempt++
			if attempt > c.cfg.MaxRetries || !sysinfo.IsTransientIOError(rerr) {
				_ = persistCheckpoint()
				return resumed, fmt.Errorf("소스 읽기 오류 (offset=%d, 재시도 %d회 실패): %w", offset, attempt-1, rerr)
			}
			c.stats.IncRetry()
			backoff := retryBackoff(attempt)
			c.log.Warn("소스 읽기 일시 오류 (%s, offset=%d) — %s 후 재시도 (%d/%d): %v",
				f.RelPath, offset, backoff, attempt, c.cfg.MaxRetries, rerr)
			if err := sleepWithContext(ctx, backoff); err != nil {
				_ = persistCheckpoint()
				return resumed, err
			}
			if err := reopenHandles(); err != nil {
				c.log.Warn("파일 핸들 재연결 실패 (재시도 계속): %v", err)
			}
			continue
		}
		if rn == 0 {
			if errors.Is(rerr, io.EOF) {
				return resumed, fmt.Errorf("복사 중 소스 파일 크기가 변경되었습니다 (예상 %d, 실제 %d)", f.Size, offset)
			}
			continue
		}

		data := chunk[:rn]
		wn, werr := ioops.WriteAtWithTimeout(ctx, partFile, data, offset, c.cfg.IOTimeout)
		if werr != nil || wn != rn {
			if werr == nil {
				werr = io.ErrShortWrite
			}
			if errors.Is(werr, context.Canceled) {
				_ = persistCheckpoint()
				return resumed, werr
			}
			if sysinfo.IsNoSpaceError(werr) {
				_ = persistCheckpoint()
				closeHandles()
				c.log.Error("대상 디스크 여유 공간 부족 (%s, offset=%d): 자동 일시정지됩니다.", f.RelPath, offset)
				c.ctrl.Stop("대상 디스크 공간 부족! 공간 확보 후 [S]를 눌러 이어서 복제하세요")
				if err := c.ctrl.WaitIfPaused(ctx); err != nil {
					return resumed, err
				}
				if err := reopenHandles(); err != nil {
					return resumed, err
				}
				attempt = 0
				continue
			}

			attempt++
			if attempt > c.cfg.MaxRetries || !sysinfo.IsTransientIOError(werr) {
				_ = persistCheckpoint()
				return resumed, fmt.Errorf("대상 쓰기 오류 (offset=%d, 재시도 %d회 실패): %w", offset, attempt-1, werr)
			}
			c.stats.IncRetry()
			backoff := retryBackoff(attempt)
			c.log.Warn("대상 쓰기 일시 오류 (%s, offset=%d) — %s 후 재시도 (%d/%d): %v",
				f.RelPath, offset, backoff, attempt, c.cfg.MaxRetries, werr)
			if err := sleepWithContext(ctx, backoff); err != nil {
				_ = persistCheckpoint()
				return resumed, err
			}
			if err := reopenHandles(); err != nil {
				c.log.Warn("파일 핸들 재연결 실패 (재시도 계속): %v", err)
			}
			continue
		}

		attempt = 0
		if canHashFull {
			_, _ = fullHasher.Write(data)
		}
		offset += int64(wn)
		bytesSinceSync += int64(wn)

		if isLargeFile {
			tailSlice := data
			if int64(len(tailSlice)) > ioops.TailVerifyMaxBytes {
				tailSlice = tailSlice[int64(len(tailSlice))-ioops.TailVerifyMaxBytes:]
			}
			lastTailLen = int64(len(tailSlice))
			lastTailOffset = offset - lastTailLen
			lastTailHash = ioops.ComputeSHA256Hex(tailSlice)
		}

		c.stats.UpdateFileProgress(offset, int64(wn))

		if isLargeFile && bytesSinceSync >= c.cfg.SyncIntervalBytes {
			if err := persistCheckpoint(); err != nil {
				c.log.Warn("체크포인트 fsync 경고 (%s): %v", f.RelPath, err)
			}
		}
	}

	if isLargeFile {
		if err := ioops.SyncWithTimeout(ctx, partFile, c.cfg.IOTimeout); err != nil {
			return resumed, fmt.Errorf("최종 fsync 실패: %w", err)
		}
	}
	closeHandles()

	var finalHash string
	if canHashFull {
		finalHash = hex.EncodeToString(fullHasher.Sum(nil))
	}
	return resumed, c.commitFile(f, partPath, finalHash, isLargeFile)
}

func (c *Cloner) determineResumeOffset(ctx context.Context, f model.FileEntry, srcFile, partFile *os.File) (int64, bool) {
	info, err := partFile.Stat()
	if err != nil || info.Size() == 0 {
		_ = partFile.Truncate(0)
		return 0, false
	}
	partSize := info.Size()

	// Tier 1: Validate explicit atomic inprogress.json checkpoint.
	if rec := c.store.GetInProgress(f.RelPath); rec != nil {
		if rec.TotalSize == f.Size &&
			rec.SourceModTimeNs == f.ModTime.UnixNano() &&
			rec.CopiedBytes > 0 &&
			rec.CopiedBytes <= partSize &&
			rec.CopiedBytes < f.Size {

			ok, verr := ioops.VerifyBlockMatch(ctx, srcFile, partFile, rec.TailOffset, rec.TailLength, rec.TailSHA256, c.cfg.IOTimeout)
			if verr == nil && ok {
				if err := partFile.Truncate(rec.CopiedBytes); err == nil {
					return rec.CopiedBytes, true
				}
			}
			c.log.Warn("체크포인트 꼬리 블록 검증 불일치 (%s): 안전을 위해 처음부터 다시 복사합니다", f.RelPath)
		}
	}

	// Tier 2: Hard power-cut recovery without inprogress.json (step back one full chunk & verify 1 MiB tail).
	if partSize >= c.cfg.ChunkSize*2 && partSize < f.Size {
		safeOffset := (partSize/c.cfg.ChunkSize - 1) * c.cfg.ChunkSize
		if safeOffset > 0 {
			tailLen := ioops.TailVerifyMaxBytes
			if safeOffset < tailLen {
				tailLen = safeOffset
			}
			ok, verr := ioops.VerifyBlockMatch(ctx, srcFile, partFile, safeOffset-tailLen, tailLen, "", c.cfg.IOTimeout)
			if verr == nil && ok {
				if err := partFile.Truncate(safeOffset); err == nil {
					c.log.State("비정상 강제종료 임시파일(.part) 자동 복구 성공: %s (안전 경계 %s부터 재개)",
						f.RelPath, sysinfo.FormatBytes(uint64(safeOffset)))
					return safeOffset, true
				}
			}
		}
	}

	_ = partFile.Truncate(0)
	return 0, false
}

func (c *Cloner) commitFile(f model.FileEntry, partPath, sha256Hex string, strictSync bool) error {
	if err := ioops.AtomicReplaceFile(partPath, f.DstPath, f.ModTime, f.Mode, strictSync); err != nil {
		return err
	}
	if err := c.store.RecordCompleted(checkpoint.CompletedEntry{
		RelPath:         f.RelPath,
		Size:            f.Size,
		ModTimeUnixNano: f.ModTime.UnixNano(),
		SHA256:          sha256Hex,
	}, strictSync); err != nil {
		c.log.Warn("manifest WAL 기록 실패 (%s): %v", f.RelPath, err)
	}
	_ = c.store.ClearInProgress()
	return nil
}

func retryBackoff(attempt int) time.Duration {
	d := 500 * time.Millisecond
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= 8*time.Second {
			return 8 * time.Second
		}
	}
	return d
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
