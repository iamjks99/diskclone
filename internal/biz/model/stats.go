package model

import (
	"sync"
	"time"

	"diskclone/internal/core/controller"
)

// Phase represents the lifecycle state of a clone/verify business job.
type Phase string

const (
	PhaseInit      Phase = "INIT"
	PhaseScanning  Phase = "SCANNING"
	PhaseCloning   Phase = "CLONING"
	PhasePaused    Phase = "PAUSED"
	PhaseVerifying Phase = "VERIFYING"
	PhaseDone      Phase = "DONE"
	PhaseFailed    Phase = "FAILED"
	PhaseCancelled Phase = "CANCELLED"
)

// ProgressSnapshot is an immutable snapshot of real-time job metrics for presentation layers.
type ProgressSnapshot struct {
	JobLabel         string
	Phase            Phase
	PreviousPhase    Phase
	StatusDetail     string
	PauseReason      string
	Source           string
	Dest             string
	IsResumedSession bool
	StartedAt        time.Time
	Elapsed          time.Duration
	ETA              time.Duration
	SpeedBytesPerSec float64

	// Clone stage metrics
	TotalFiles        int64
	TotalDirs         int64
	TotalSymlinks     int64
	CompletedFiles    int64
	SkippedFiles      int64
	FailedFiles       int64
	RetryCount        int64
	TotalBytes        int64
	CompletedBytes    int64
	SessionBytes      int64
	CurrentFile       string
	CurrentFileSize   int64
	CurrentFileCopied int64

	// Verify stage metrics
	VerifyTotalFiles  int64
	VerifyDoneFiles   int64
	VerifyTotalBytes  int64
	VerifyDoneBytes   int64
	VerifyCurrentFile string
	VerifyMismatchCnt int64
}

type speedSample struct {
	t     time.Time
	bytes int64
}

// StatsTracker tracks live job progress, smoothed rolling transfer speed, and ETA.
type StatsTracker struct {
	mu             sync.Mutex
	snap           ProgressSnapshot
	ctrl           *controller.Controller
	samples        []speedSample
	activeFileBase int64
}

// NewStatsTracker creates a StatsTracker linked to a pause/resume controller.
func NewStatsTracker(src, dst string, ctrl *controller.Controller) *StatsTracker {
	return &StatsTracker{
		ctrl: ctrl,
		snap: ProgressSnapshot{
			Phase:     PhaseInit,
			Source:    src,
			Dest:      dst,
			StartedAt: time.Now(),
			ETA:       -1,
		},
		samples: make([]speedSample, 0, 64),
	}
}

func (s *StatsTracker) SetJobLabel(label string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.JobLabel = label
}

func (s *StatsTracker) SetPhase(p Phase) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p == PhasePaused && s.snap.Phase != PhasePaused {
		s.snap.PreviousPhase = s.snap.Phase
	}
	s.snap.Phase = p
	if p != PhasePaused {
		s.snap.PauseReason = ""
	}
	if p != PhaseCloning && p != PhaseScanning {
		s.snap.StatusDetail = ""
	}
}

func (s *StatsTracker) SetStatusDetail(detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.StatusDetail = detail
}

func (s *StatsTracker) SetPaused(paused bool, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if paused {
		if s.snap.Phase != PhasePaused {
			s.snap.PreviousPhase = s.snap.Phase
		}
		s.snap.Phase = PhasePaused
		s.snap.PauseReason = reason
		s.samples = s.samples[:0]
		s.snap.SpeedBytesPerSec = 0
	} else {
		if s.snap.Phase == PhasePaused {
			if s.snap.PreviousPhase != "" {
				s.snap.Phase = s.snap.PreviousPhase
			} else {
				s.snap.Phase = PhaseCloning
			}
		}
		s.snap.PauseReason = ""
		s.samples = s.samples[:0]
	}
}

func (s *StatsTracker) SetResumedSession(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.IsResumedSession = v
}

func (s *StatsTracker) SetScanTotals(files, dirs, symlinks, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.TotalFiles = files
	s.snap.TotalDirs = dirs
	s.snap.TotalSymlinks = symlinks
	s.snap.TotalBytes = bytes
}

func (s *StatsTracker) AddScanProgress(files, dirs, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.TotalFiles += files
	s.snap.TotalDirs += dirs
	s.snap.TotalBytes += bytes
}

func (s *StatsTracker) BeginFile(relPath string, size int64, resumedOffset int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activeFileBase = s.snap.CompletedBytes
	s.snap.CurrentFile = relPath
	s.snap.CurrentFileSize = size
	s.snap.CurrentFileCopied = resumedOffset
	s.snap.CompletedBytes = s.activeFileBase + resumedOffset
}

func (s *StatsTracker) UpdateFileProgress(copiedBytes int64, deltaWritten int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.CurrentFileCopied = copiedBytes
	s.snap.CompletedBytes = s.activeFileBase + copiedBytes
	if deltaWritten > 0 {
		s.snap.SessionBytes += deltaWritten
		s.recordSpeedSampleLocked(deltaWritten)
	}
}

func (s *StatsTracker) FinishFile(size int64, skipped bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if skipped {
		s.snap.SkippedFiles++
		s.snap.CompletedFiles++
		s.snap.CompletedBytes += size
	} else {
		s.snap.CompletedFiles++
		s.snap.CompletedBytes = s.activeFileBase + size
	}
	s.activeFileBase = s.snap.CompletedBytes
	s.snap.CurrentFileCopied = size
}

func (s *StatsTracker) FailFile(relPath string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.FailedFiles++
	s.snap.CompletedBytes = s.activeFileBase
	s.snap.CurrentFile = relPath
}

func (s *StatsTracker) IncRetry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.RetryCount++
}

func (s *StatsTracker) StartVerify(totalFiles, totalBytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.Phase = PhaseVerifying
	s.snap.VerifyTotalFiles = totalFiles
	s.snap.VerifyTotalBytes = totalBytes
	s.snap.VerifyDoneFiles = 0
	s.snap.VerifyDoneBytes = 0
	s.snap.VerifyCurrentFile = ""
	s.samples = s.samples[:0]
	s.snap.SpeedBytesPerSec = 0
}

func (s *StatsTracker) SetVerifyFile(relPath string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.VerifyCurrentFile = relPath
}

func (s *StatsTracker) AddVerifyBytes(delta int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if delta > 0 {
		s.snap.VerifyDoneBytes += delta
		s.recordSpeedSampleLocked(delta)
	}
}

func (s *StatsTracker) FinishVerifyFile(mismatch bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap.VerifyDoneFiles++
	if mismatch {
		s.snap.VerifyMismatchCnt++
	}
}

func (s *StatsTracker) recordSpeedSampleLocked(delta int64) {
	now := time.Now()
	s.samples = append(s.samples, speedSample{t: now, bytes: delta})
	cutoff := now.Add(-5 * time.Second)
	idx := 0
	for idx < len(s.samples) && s.samples[idx].t.Before(cutoff) {
		idx++
	}
	if idx > 0 {
		s.samples = append(s.samples[:0], s.samples[idx:]...)
	}
}

// Snapshot returns a thread-safe snapshot with smoothed rolling speed and ETA.
func (s *StatsTracker) Snapshot() ProgressSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := s.snap
	now := time.Now()
	pausedDur := time.Duration(0)
	if s.ctrl != nil {
		pausedDur = s.ctrl.TotalPausedDuration()
	}
	elapsed := now.Sub(snap.StartedAt) - pausedDur
	if elapsed < 0 {
		elapsed = 0
	}
	snap.Elapsed = elapsed

	cutoff := now.Add(-5 * time.Second)
	var windowBytes int64
	var earliest time.Time
	for _, sm := range s.samples {
		if !sm.t.Before(cutoff) {
			if earliest.IsZero() {
				earliest = sm.t
			}
			windowBytes += sm.bytes
		}
	}
	if snap.Phase == PhasePaused {
		snap.SpeedBytesPerSec = 0
		snap.ETA = -1
	} else if windowBytes > 0 {
		dur := now.Sub(earliest).Seconds()
		if dur < 0.25 {
			dur = 0.25
		}
		snap.SpeedBytesPerSec = float64(windowBytes) / dur

		var remaining int64
		if snap.Phase == PhaseVerifying {
			remaining = snap.VerifyTotalBytes - snap.VerifyDoneBytes
		} else {
			remaining = snap.TotalBytes - snap.CompletedBytes
		}
		if remaining < 0 {
			remaining = 0
		}
		if snap.SpeedBytesPerSec > 0 {
			snap.ETA = time.Duration(float64(remaining)/snap.SpeedBytesPerSec) * time.Second
		} else {
			snap.ETA = -1
		}
	} else {
		snap.SpeedBytesPerSec = 0
		snap.ETA = -1
	}

	return snap
}
