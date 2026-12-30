package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"diskclone/internal/biz/model"
	"diskclone/internal/core/controller"
	"diskclone/internal/core/logger"
	"diskclone/internal/core/sysinfo"
)

// ValidatePaths enforces business safety rules on source & destination directories
// (non-empty, readable source, distinct paths, and infinite-recursion prevention).
func ValidatePaths(src, dst string) (string, string, error) {
	src = strings.TrimSpace(src)
	dst = strings.TrimSpace(dst)
	if src == "" {
		return "", "", errors.New("소스 경로가 비어 있습니다")
	}
	if dst == "" {
		return "", "", errors.New("대상 경로가 비어 있습니다")
	}

	absSrc, err := filepath.Abs(src)
	if err != nil {
		return "", "", fmt.Errorf("소스 경로 해석 실패: %w", err)
	}
	absDst, err := filepath.Abs(dst)
	if err != nil {
		return "", "", fmt.Errorf("대상 경로 해석 실패: %w", err)
	}

	srcInfo, err := os.Stat(sysinfo.LongPath(absSrc))
	if err != nil {
		return "", "", fmt.Errorf("소스 경로에 접근할 수 없습니다 (%s): %w", absSrc, err)
	}
	if !srcInfo.IsDir() {
		return "", "", fmt.Errorf("소스 경로가 폴더 또는 드라이브가 아닙니다: %s", absSrc)
	}

	realSrc := absSrc
	if resolved, err := filepath.EvalSymlinks(absSrc); err == nil {
		realSrc = resolved
	}
	realDst := absDst
	if resolved, err := evalClosestSymlinks(absDst); err == nil {
		realDst = resolved
	}

	cmpSrc := normalizeForCompare(realSrc)
	cmpDst := normalizeForCompare(realDst)

	if cmpSrc == cmpDst {
		return "", "", errors.New("소스 경로와 대상 경로가 동일합니다. 서로 다른 폴더 또는 드라이브를 지정하세요")
	}

	sep := string(filepath.Separator)
	srcPrefix := cmpSrc
	if !strings.HasSuffix(srcPrefix, sep) {
		srcPrefix += sep
	}
	if strings.HasPrefix(cmpDst, srcPrefix) {
		return "", "", fmt.Errorf("대상 경로(%s)가 소스 경로(%s)의 하위 폴더입니다. 무한 복사를 방지하기 위해 중단합니다", absDst, absSrc)
	}

	if dstInfo, err := os.Stat(sysinfo.LongPath(absDst)); err == nil && !dstInfo.IsDir() {
		return "", "", fmt.Errorf("대상 경로가 이미 파일로 존재합니다: %s", absDst)
	}

	return absSrc, absDst, nil
}

func normalizeForCompare(p string) string {
	c := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(c)
	}
	return c
}

func evalClosestSymlinks(p string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved, nil
	}
	var suffix []string
	cur := filepath.Clean(p)
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return p, nil
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, suffix...)
			return filepath.Join(parts...), nil
		}
	}
}

// IsDefaultSystemExclude defines OS virtual/protected system entries excluded by default.
func IsDefaultSystemExclude(name string) bool {
	lower := strings.ToLower(name)
	switch lower {
	case "system volume information",
		"$recycle.bin",
		"recycler",
		"pagefile.sys",
		"hiberfil.sys",
		"swapfile.sys",
		"dumpstack.log",
		"dumpstack.log.tmp",
		"lost+found",
		".spotlight-v100",
		".fseventsd",
		".trashes",
		".temporaryitems":
		return true
	}
	if strings.HasPrefix(lower, ".trash-") {
		return true
	}
	// Windows chkdsk hidden system recovery folders (found.000, found.001, ...)
	if strings.HasPrefix(lower, "found.") && len(lower) == 9 {
		suffix := lower[6:]
		if suffix[0] >= '0' && suffix[0] <= '9' && suffix[1] >= '0' && suffix[1] <= '9' && suffix[2] >= '0' && suffix[2] <= '9' {
			return true
		}
	}
	return false
}

// ShouldExclude evaluates exclusion policy for a relative slash path and base name.
func ShouldExclude(cfg model.Config, relSlash, baseName string) bool {
	if sysinfo.IsInternalMeta(relSlash) {
		return true
	}
	if !cfg.IncludeSystem && IsDefaultSystemExclude(baseName) {
		return true
	}
	for _, pat := range cfg.ExcludePatterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if matched, _ := filepath.Match(pat, baseName); matched {
			return true
		}
		if matched, _ := filepath.Match(pat, relSlash); matched {
			return true
		}
	}
	return false
}

// Scanner implements source/target directory discovery and pre-flight space policies.
type Scanner struct {
	cfg   model.Config
	log   *logger.Logger
	ctrl  *controller.Controller
	stats *model.StatsTracker
}

// New creates a Scanner business component.
func New(cfg model.Config, log *logger.Logger, ctrl *controller.Controller, stats *model.StatsTracker) *Scanner {
	return &Scanner{cfg: cfg, log: log, ctrl: ctrl, stats: stats}
}

// ScanSource recursively discovers source entries without following symlinks and sorts them deterministically.
func (s *Scanner) ScanSource(ctx context.Context) (*model.ScanPlan, error) {
	s.stats.SetPhase(model.PhaseScanning)
	s.log.State("소스 스캔 시작: %s", s.cfg.Source)

	plan := &model.ScanPlan{
		Source:    s.cfg.Source,
		Dest:      s.cfg.Dest,
		ScannedAt: time.Now(),
	}
	if err := s.walkSource(ctx, s.cfg.Source, "", plan); err != nil {
		return nil, err
	}

	sort.Slice(plan.Dirs, func(i, j int) bool { return plan.Dirs[i].RelPath < plan.Dirs[j].RelPath })
	sort.Slice(plan.Symlinks, func(i, j int) bool { return plan.Symlinks[i].RelPath < plan.Symlinks[j].RelPath })
	sort.Slice(plan.Files, func(i, j int) bool { return plan.Files[i].RelPath < plan.Files[j].RelPath })

	s.stats.SetStatusDetail("")
	s.stats.SetScanTotals(int64(len(plan.Files)), int64(len(plan.Dirs)), int64(len(plan.Symlinks)), plan.TotalBytes)
	s.log.Info("스캔 완료: 파일 %d개, 폴더 %d개, 심볼릭 링크 %d개, 총 용량 %s (특수파일 제외: %d건, 스캔오류: %d건)",
		len(plan.Files), len(plan.Dirs), len(plan.Symlinks),
		sysinfo.FormatBytes(uint64(plan.TotalBytes)), plan.SkippedSpecial, len(plan.ScanErrors))

	return plan, nil
}

func (s *Scanner) walkSource(ctx context.Context, absDir, relDir string, plan *model.ScanPlan) error {
	if err := s.ctrl.WaitIfPaused(ctx); err != nil {
		return err
	}

	entries, err := os.ReadDir(sysinfo.LongPath(absDir))
	if err != nil {
		msg := fmt.Sprintf("디렉터리 읽기 실패 (%s): %v", absDir, err)
		s.log.Error("%s", msg)
		plan.ScanErrors = append(plan.ScanErrors, msg)
		if !s.cfg.ContinueOnError {
			return err
		}
		return nil
	}

	for _, de := range entries {
		if err := s.ctrl.WaitIfPaused(ctx); err != nil {
			return err
		}
		name := de.Name()
		relSlash := name
		if relDir != "" {
			relSlash = relDir + "/" + name
		}
		if ShouldExclude(s.cfg, relSlash, name) {
			continue
		}

		srcPath := filepath.Join(absDir, name)
		dstPath := filepath.Join(s.cfg.Dest, filepath.FromSlash(relSlash))

		// Use DirEntry.Info() which reuses cached WIN32_FIND_DATA on Windows (0 extra syscalls!)
		// and guarantees Lstat semantics (never follows symlinks) on all platforms.
		info, err := de.Info()
		if err != nil {
			msg := fmt.Sprintf("메타데이터 읽기 실패 (%s): %v", relSlash, err)
			s.log.Error("%s", msg)
			plan.ScanErrors = append(plan.ScanErrors, msg)
			if !s.cfg.ContinueOnError {
				return err
			}
			continue
		}

		mode := info.Mode()

		if mode&os.ModeSymlink != 0 {
			target, err := os.Readlink(sysinfo.LongPath(srcPath))
			if err != nil {
				s.log.Warn("심볼릭 링크 대상 읽기 실패 (%s): %v", relSlash, err)
				continue
			}
			plan.Symlinks = append(plan.Symlinks, model.FileEntry{
				RelPath:       relSlash,
				SrcPath:       srcPath,
				DstPath:       dstPath,
				Mode:          mode,
				ModTime:       info.ModTime(),
				IsSymlink:     true,
				SymlinkTarget: target,
			})
			continue
		}

		if mode&(os.ModeNamedPipe|os.ModeSocket|os.ModeDevice|os.ModeCharDevice|os.ModeIrregular) != 0 {
			plan.SkippedSpecial++
			s.log.Warn("특수 파일(파이프/소켓/장치) 건너뜀: %s (mode=%s)", relSlash, mode.String())
			continue
		}

		if info.IsDir() {
			plan.Dirs = append(plan.Dirs, model.FileEntry{
				RelPath: relSlash,
				SrcPath: srcPath,
				DstPath: dstPath,
				Mode:    mode,
				ModTime: info.ModTime(),
				IsDir:   true,
			})
			s.stats.AddScanProgress(0, 1, 0)
			if len(plan.Dirs)%200 == 0 {
				s.stats.SetStatusDetail(fmt.Sprintf("소스 스캔 중: 파일 %d개, 폴더 %d개 (%s)",
					len(plan.Files), len(plan.Dirs), sysinfo.FormatBytes(uint64(plan.TotalBytes))))
			}
			if err := s.walkSource(ctx, srcPath, relSlash, plan); err != nil {
				return err
			}
			continue
		}

		if mode.IsRegular() {
			sz := info.Size()
			plan.Files = append(plan.Files, model.FileEntry{
				RelPath: relSlash,
				SrcPath: srcPath,
				DstPath: dstPath,
				Size:    sz,
				Mode:    mode,
				ModTime: info.ModTime(),
			})
			plan.TotalBytes += sz
			s.stats.AddScanProgress(1, 0, sz)
			if len(plan.Files)%1000 == 0 {
				s.stats.SetStatusDetail(fmt.Sprintf("소스 스캔 중: 파일 %d개, 폴더 %d개 (%s)",
					len(plan.Files), len(plan.Dirs), sysinfo.FormatBytes(uint64(plan.TotalBytes))))
			}
		}
	}
	return nil
}

// CheckDiskSpace estimates remaining bytes to write in O(N) pure RAM (0 per-file os.Stat calls)
// using the recovered manifest WAL, then checks destination free space.
func (s *Scanner) CheckDiskSpace(plan *model.ScanPlan, isCompletedInWAL func(f model.FileEntry) bool) error {
	if s.cfg.SkipSpaceCheck {
		return nil
	}
	var remaining int64
	if isCompletedInWAL == nil {
		remaining = plan.TotalBytes
	} else {
		for _, f := range plan.Files {
			if isCompletedInWAL(f) {
				continue
			}
			remaining += f.Size
		}
	}

	_, free, err := sysinfo.DiskFreeSpace(s.cfg.Dest)
	if err != nil {
		s.log.Warn("대상 디스크 여유 공간 확인 불가 (계속 진행): %v", err)
		return nil
	}

	const safetyMargin uint64 = 32 * 1024 * 1024
	need := uint64(remaining) + safetyMargin
	s.log.Info("디스크 공간 사전 점검: 필요 공간 약 %s / 대상 여유 공간 %s",
		sysinfo.FormatBytes(need), sysinfo.FormatBytes(free))

	if free < need {
		return fmt.Errorf("대상 디스크 여유 공간 부족: 필요 약 %s, 여유 %s (무시하려면 --skip-space-check 사용)",
			sysinfo.FormatBytes(need), sysinfo.FormatBytes(free))
	}
	return nil
}

// ScanTargetExtras walks the destination tree to detect unexpected extra files/directories not present in source.
func ScanTargetExtras(
	ctx context.Context,
	cfg model.Config,
	expectedFiles map[string]model.FileEntry,
	expectedDirs map[string]bool,
	expectedSymlinks map[string]model.FileEntry,
	ctrl *controller.Controller,
) (int64, []string, error) {
	var totalTargetFiles int64
	var extras []string

	var walk func(absDir, relDir string) error
	walk = func(absDir, relDir string) error {
		if err := ctrl.WaitIfPaused(ctx); err != nil {
			return err
		}
		entries, err := os.ReadDir(sysinfo.LongPath(absDir))
		if err != nil {
			return err
		}
		for _, de := range entries {
			if err := ctrl.WaitIfPaused(ctx); err != nil {
				return err
			}
			name := de.Name()
			relSlash := name
			if relDir != "" {
				relSlash = relDir + "/" + name
			}
			if sysinfo.IsInternalMeta(relSlash) {
				continue
			}
			if !cfg.IncludeSystem && IsDefaultSystemExclude(name) {
				continue
			}

			fullPath := filepath.Join(absDir, name)
			ft := de.Type()

			if ft&os.ModeSymlink != 0 {
				if _, ok := expectedSymlinks[relSlash]; !ok {
					extras = append(extras, relSlash)
				}
				continue
			}
			if ft.IsDir() {
				if !expectedDirs[relSlash] {
					extras = append(extras, relSlash+"/")
					continue
				}
				if err := walk(fullPath, relSlash); err != nil {
					return err
				}
				continue
			}
			if ft.IsRegular() {
				totalTargetFiles++
				if _, ok := expectedFiles[relSlash]; !ok {
					extras = append(extras, relSlash)
				}
			}
		}
		return nil
	}

	err := walk(cfg.Dest, "")
	return totalTargetFiles, extras, err
}
