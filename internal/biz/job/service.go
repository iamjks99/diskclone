package job

import (
	"context"
	"errors"
	"fmt"

	"diskclone/internal/biz/cloner"
	"diskclone/internal/biz/model"
	"diskclone/internal/biz/scanner"
	"diskclone/internal/biz/verifier"
	"diskclone/internal/core/checkpoint"
	"diskclone/internal/core/controller"
	"diskclone/internal/core/logger"
	"diskclone/internal/core/sysinfo"
)

// Session encapsulates an initialized cloning/verification business job with its core resources.
type Session struct {
	Cfg      model.Config
	Log      *logger.Logger
	Ctrl     *controller.Controller
	Stats    *model.StatsTracker
	Store    *checkpoint.Store
	Lock     *sysinfo.LockFile
	Scanner  *scanner.Scanner
	Cloner   *cloner.Cloner
	Verifier *verifier.Verifier
}

// Prepare validates paths, initializes destination logging, acquires the single-instance lock,
// opens crash-recovery checkpoints, and wires all business services.
func Prepare(cfg model.Config) (*Session, error) {
	cfg.Normalize()

	absSrc, absDst, err := scanner.ValidatePaths(cfg.Source, cfg.Dest)
	if err != nil {
		return nil, err
	}
	cfg.Source = absSrc
	cfg.Dest = absDst

	log, err := logger.New(absDst)
	if err != nil {
		return nil, err
	}

	lock, err := sysinfo.AcquireLock(absDst, cfg.ForceUnlock)
	if err != nil {
		log.Error("잠금 획득 실패: %v", err)
		_ = log.Close()
		return nil, err
	}

	store, err := checkpoint.Open(absDst)
	if err != nil {
		log.Error("체크포인트 초기화 실패: %v", err)
		_ = lock.Release()
		_ = log.Close()
		return nil, err
	}

	ctrl := controller.New()
	stats := model.NewStatsTracker(absSrc, absDst, ctrl)

	ctrl.SetStateCallback(func(paused bool, reason string) {
		stats.SetPaused(paused, reason)
		if paused {
			log.State("작업 일시정지 (STOP): %s", reason)
		} else {
			log.State("작업 재개 (START)")
		}
	})

	if store.HasPriorProgress() {
		stats.SetResumedSession(true)
		log.State("이전 중단 지점 감지: 완료 기록 %d건 복원됨 — 중단된 위치부터 이어서 진행합니다", store.PreviousCompletedCount())
	}

	return &Session{
		Cfg:      cfg,
		Log:      log,
		Ctrl:     ctrl,
		Stats:    stats,
		Store:    store,
		Lock:     lock,
		Scanner:  scanner.New(cfg, log, ctrl, stats),
		Cloner:   cloner.New(cfg, log, ctrl, stats, store),
		Verifier: verifier.New(cfg, log, ctrl, stats),
	}, nil
}

// Close releases checkpoint handles, destination lock, and log file cleanly.
func (s *Session) Close() {
	if s.Store != nil {
		_ = s.Store.Close()
	}
	if s.Lock != nil {
		_ = s.Lock.Release()
	}
	if s.Log != nil {
		_ = s.Log.Close()
	}
}

// Execute runs the full end-to-end business workflow:
// Scan (or Reuse Cached ScanPlan) -> Disk Space Pre-check -> Crash-Safe Clone -> SHA-256 Verify -> Atomic Report -> ExitCode.
func (s *Session) Execute(ctx context.Context) (*model.JobOutcome, error) {
	outcome := &model.JobOutcome{
		Source:  s.Cfg.Source,
		Dest:    s.Cfg.Dest,
		LogPath: s.Log.Path(),
	}

	// 1. Source Scan (or automatic reuse of cached scan_plan.json.gz on interrupted resume)
	var plan *model.ScanPlan
	canReuseCache := !s.Cfg.Rescan && (s.Cfg.ReuseScan || s.Store.PreviousJobStatus() != "DONE")
	if canReuseCache {
		var cached model.ScanPlan
		ok, lerr := s.Store.LoadScanPlan(&cached)
		if lerr != nil {
			s.Log.Warn("이전 스캔 캐시 로드 실패 (새로 스캔 진행): %v", lerr)
		} else if ok && cached.Source == s.Cfg.Source && cached.Dest == s.Cfg.Dest && (len(cached.Files) > 0 || len(cached.Dirs) > 0) {
			plan = &cached
			outcome.ScanCached = true
			s.Stats.SetScanTotals(int64(len(plan.Files)), int64(len(plan.Dirs)), int64(len(plan.Symlinks)), plan.TotalBytes)
			s.Log.State("[스캔 캐시 재사용] 이전 스캔 정보 로드 완료 (시각: %s, 파일 %d개, 폴더 %d개, %s) — 스캔 생략 후 즉시 이어서 진행합니다 (강제 재스캔: --rescan)",
				plan.ScannedAt.Format("2006-01-02 15:04:05"),
				len(plan.Files), len(plan.Dirs), sysinfo.FormatBytes(uint64(plan.TotalBytes)))
		}
	}

	if plan == nil {
		var err error
		plan, err = s.Scanner.ScanSource(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				s.Stats.SetPhase(model.PhaseCancelled)
				outcome.Cancelled = true
				outcome.ExitCode = 130
				return outcome, err
			}
			s.Stats.SetPhase(model.PhaseFailed)
			outcome.HasErrors = true
			outcome.ExitCode = 1
			return outcome, fmt.Errorf("소스 스캔 실패: %w", err)
		}
		if serr := s.Store.SaveScanPlan(plan); serr != nil {
			s.Log.Warn("스캔 캐시 저장 실패 (작업 계속 진행): %v", serr)
		} else {
			s.Log.Info("스캔 캐시 저장 완료 (중단 후 재실행 시 스캔 자동 생략)")
		}
	}
	outcome.Plan = plan

	// 2. Space Check (instant O(N) RAM check against WAL) + Crash-Safe Clone (unless VerifyOnly)
	if !s.Cfg.VerifyOnly {
		var completedInWAL func(model.FileEntry) bool
		if s.Store.PreviousCompletedCount() > 0 {
			completedInWAL = func(f model.FileEntry) bool {
				e, ok := s.Store.GetCompleted(f.RelPath)
				return ok && e.Size == f.Size
			}
		}
		if err := s.Scanner.CheckDiskSpace(plan, completedInWAL); err != nil {
			s.Stats.SetPhase(model.PhaseFailed)
			s.Log.Error("%v", err)
			outcome.HasErrors = true
			outcome.ExitCode = 1
			return outcome, err
		}

		cloneRes, err := s.Cloner.Execute(ctx, plan)
		outcome.CloneResult = cloneRes
		if err != nil {
			if errors.Is(err, context.Canceled) {
				s.Stats.SetPhase(model.PhaseCancelled)
				outcome.Cancelled = true
				outcome.ExitCode = 130
				return outcome, err
			}
			s.Stats.SetPhase(model.PhaseFailed)
			outcome.HasErrors = true
			outcome.ExitCode = 1
			return outcome, err
		}
	}

	// 3. Full SHA-256 Post-Copy Verification (unless SkipVerify)
	if !s.Cfg.SkipVerify {
		verifyRep, err := s.Verifier.Execute(ctx, plan)
		outcome.VerifyReport = verifyRep
		if err != nil && errors.Is(err, context.Canceled) {
			s.Stats.SetPhase(model.PhaseCancelled)
			outcome.Cancelled = true
			outcome.ExitCode = 130
			return outcome, err
		}
	}

	// 4. Persist detailed report inside destination folder
	if outcome.VerifyReport != nil {
		reportText := outcome.VerifyReport.FormatFullReport(outcome.CloneResult)
		if p, werr := logger.WriteReport(s.Cfg.Dest, reportText); werr == nil {
			outcome.ReportPath = p
			s.Log.Info("최종 검증 리포트 저장 완료: %s", p)
		} else {
			s.Log.Warn("최종 검증 리포트 저장 실패: %v", werr)
		}
	}

	// 5. Evaluate final business verdict, persist final job status, and set exit code
	hasErrors := (outcome.CloneResult != nil && len(outcome.CloneResult.FailedItems) > 0) ||
		(outcome.VerifyReport != nil && !outcome.VerifyReport.OK()) ||
		len(plan.ScanErrors) > 0

	outcome.HasErrors = hasErrors
	snap := s.Stats.Snapshot()
	if hasErrors {
		s.Stats.SetPhase(model.PhaseFailed)
		outcome.ExitCode = 2
		_ = s.Store.SaveJobState(checkpoint.JobState{
			Source:         s.Cfg.Source,
			Dest:           s.Cfg.Dest,
			Status:         "COMPLETED_WITH_ERRORS",
			StartedAt:      snap.StartedAt,
			TotalFiles:     snap.TotalFiles,
			TotalBytes:     snap.TotalBytes,
			CompletedFiles: snap.CompletedFiles,
			CompletedBytes: snap.CompletedBytes,
			FailedFiles:    snap.FailedFiles,
		})
	} else {
		s.Stats.SetPhase(model.PhaseDone)
		outcome.ExitCode = 0
		_ = s.Store.SaveJobState(checkpoint.JobState{
			Source:         s.Cfg.Source,
			Dest:           s.Cfg.Dest,
			Status:         "DONE",
			StartedAt:      snap.StartedAt,
			TotalFiles:     snap.TotalFiles,
			TotalBytes:     snap.TotalBytes,
			CompletedFiles: snap.CompletedFiles,
			CompletedBytes: snap.CompletedBytes,
			FailedFiles:    0,
		})
	}
	return outcome, nil
}
