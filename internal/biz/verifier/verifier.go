package verifier

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"diskclone/internal/biz/model"
	"diskclone/internal/biz/scanner"
	"diskclone/internal/core/controller"
	"diskclone/internal/core/ioops"
	"diskclone/internal/core/logger"
	"diskclone/internal/core/sysinfo"
)

// Verifier enforces post-copy 4-way integrity comparison and 100% SHA-256 verification rules.
type Verifier struct {
	cfg   model.Config
	log   *logger.Logger
	ctrl  *controller.Controller
	stats *model.StatsTracker
}

// New creates a Verifier business service.
func New(cfg model.Config, log *logger.Logger, ctrl *controller.Controller, stats *model.StatsTracker) *Verifier {
	cfg.Normalize()
	return &Verifier{cfg: cfg, log: log, ctrl: ctrl, stats: stats}
}

// Execute compares source plan against destination independently using parallel SHA-256 hashing.
func (v *Verifier) Execute(ctx context.Context, plan *model.ScanPlan) (*model.VerifyReport, error) {
	startTime := time.Now()
	v.stats.StartVerify(int64(len(plan.Files)), plan.TotalBytes)
	v.log.State("소스-대상 SHA-256 전수 비교 검증 시작 (대상 파일 %d개, %s)",
		len(plan.Files), sysinfo.FormatBytes(uint64(plan.TotalBytes)))

	rep := &model.VerifyReport{
		Source:           v.cfg.Source,
		Dest:             v.cfg.Dest,
		StartedAt:        startTime,
		TotalSourceFiles: int64(len(plan.Files)),
	}

	addIssue := func(t model.IssueType, relPath, detail string) {
		rep.Issues = append(rep.Issues, model.VerifyIssue{Type: t, RelPath: relPath, Detail: detail})
		switch t {
		case model.IssueMissing:
			rep.MissingCount++
		case model.IssueExtra:
			rep.ExtraCount++
		case model.IssueSizeMismatch:
			rep.SizeMismatchCount++
		case model.IssueHashMismatch:
			rep.HashMismatchCount++
		case model.IssueTypeMismatch:
			rep.TypeMismatchCount++
		case model.IssueSymlinkMismatch:
			rep.SymlinkMismatch++
		case model.IssueIOError:
			rep.IOErrorCount++
		}
		v.log.Error("[검증 이상] [%s] %s — %s", t, relPath, detail)
	}

	expectedFiles := make(map[string]model.FileEntry, len(plan.Files))
	for _, f := range plan.Files {
		expectedFiles[f.RelPath] = f
	}
	expectedDirs := make(map[string]bool, len(plan.Dirs))
	for _, d := range plan.Dirs {
		expectedDirs[d.RelPath] = true
	}
	expectedSymlinks := make(map[string]model.FileEntry, len(plan.Symlinks))
	for _, s := range plan.Symlinks {
		expectedSymlinks[s.RelPath] = s
	}

	// 1. Detect unexpected extra files/directories in destination.
	targetFiles, extraEntries, scanErr := scanner.ScanTargetExtras(ctx, v.cfg, expectedFiles, expectedDirs, expectedSymlinks, v.ctrl)
	if scanErr != nil {
		if errors.Is(scanErr, context.Canceled) {
			rep.Cancelled = true
			return rep, scanErr
		}
		addIssue(model.IssueIOError, ".", fmt.Sprintf("대상 폴더 스캔 중 오류: %v", scanErr))
	}
	rep.TotalTargetFiles = targetFiles
	sort.Strings(extraEntries)
	for _, rel := range extraEntries {
		addIssue(model.IssueExtra, rel, "소스에 존재하지 않는 파일 또는 폴더가 대상에 존재합니다")
	}

	// 2. Verify all source directories exist in destination.
	for _, d := range plan.Dirs {
		if err := v.ctrl.WaitIfPaused(ctx); err != nil {
			rep.Cancelled = true
			return rep, err
		}
		info, err := os.Lstat(sysinfo.LongPath(d.DstPath))
		if err != nil {
			if os.IsNotExist(err) {
				addIssue(model.IssueMissing, d.RelPath, "대상 폴더가 누락되었습니다")
			} else {
				addIssue(model.IssueIOError, d.RelPath, fmt.Sprintf("대상 폴더 상태 확인 실패: %v", err))
			}
			continue
		}
		if !info.IsDir() {
			addIssue(model.IssueTypeMismatch, d.RelPath, "소스는 폴더이나 대상은 폴더가 아닙니다")
		}
	}

	// 3. Verify symlinks.
	for _, s := range plan.Symlinks {
		if err := v.ctrl.WaitIfPaused(ctx); err != nil {
			rep.Cancelled = true
			return rep, err
		}
		target, err := os.Readlink(sysinfo.LongPath(s.DstPath))
		if err != nil {
			if os.IsNotExist(err) {
				addIssue(model.IssueMissing, s.RelPath, "심볼릭 링크가 대상에 누락되었습니다")
			} else {
				addIssue(model.IssueSymlinkMismatch, s.RelPath, fmt.Sprintf("심볼릭 링크 읽기 실패: %v", err))
			}
			continue
		}
		if target != s.SymlinkTarget {
			addIssue(model.IssueSymlinkMismatch, s.RelPath, fmt.Sprintf("링크 대상 불일치 (소스=%s, 대상=%s)", s.SymlinkTarget, target))
		}
	}

	// 4. Verify every regular file: existence, type, exact size, and full parallel SHA-256 digest.
	for _, f := range plan.Files {
		if err := v.ctrl.WaitIfPaused(ctx); err != nil {
			rep.Cancelled = true
			return rep, err
		}

		v.stats.SetVerifyFile(f.RelPath)

		dstInfo, err := os.Lstat(sysinfo.LongPath(f.DstPath))
		if err != nil {
			if os.IsNotExist(err) {
				addIssue(model.IssueMissing, f.RelPath, "대상 파일이 누락되었습니다")
			} else {
				addIssue(model.IssueIOError, f.RelPath, fmt.Sprintf("대상 파일 상태 확인 실패: %v", err))
			}
			v.stats.FinishVerifyFile(true)
			continue
		}
		if !dstInfo.Mode().IsRegular() {
			addIssue(model.IssueTypeMismatch, f.RelPath, "소스는 일반 파일이나 대상이 일반 파일이 아닙니다")
			v.stats.FinishVerifyFile(true)
			continue
		}
		if dstInfo.Size() != f.Size {
			addIssue(model.IssueSizeMismatch, f.RelPath, fmt.Sprintf("파일 크기 불일치 (소스=%d bytes, 대상=%d bytes)", f.Size, dstInfo.Size()))
			v.stats.FinishVerifyFile(true)
			continue
		}

		srcHash, dstHash, herr := ioops.HashPairParallel(ctx, f.SrcPath, f.DstPath, v.cfg.ChunkSize, v.cfg.IOTimeout, v.ctrl, v.stats.AddVerifyBytes)
		if herr != nil {
			if errors.Is(herr, context.Canceled) {
				rep.Cancelled = true
				return rep, herr
			}
			addIssue(model.IssueIOError, f.RelPath, fmt.Sprintf("SHA-256 계산 중 읽기 오류: %v", herr))
			v.stats.FinishVerifyFile(true)
			continue
		}

		if srcHash != dstHash {
			addIssue(model.IssueHashMismatch, f.RelPath, fmt.Sprintf("SHA-256 불일치 (소스=%s, 대상=%s)", srcHash, dstHash))
			v.stats.FinishVerifyFile(true)
			continue
		}

		rep.VerifiedFiles++
		rep.VerifiedBytes += f.Size
		v.stats.FinishVerifyFile(false)
	}

	rep.Elapsed = time.Since(startTime)
	v.log.State("%s (소요 시간: %s)", rep.SummaryMessage(), sysinfo.FormatDuration(rep.Elapsed))
	return rep, nil
}
