package checkpoint

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"diskclone/internal/core/ioops"
	"diskclone/internal/core/sysinfo"
)

// CompletedEntry is appended to manifest.jsonl after each file is atomically finalized.
type CompletedEntry struct {
	RelPath         string    `json:"rel_path"`
	Size            int64     `json:"size"`
	ModTimeUnixNano int64     `json:"mtime_ns"`
	SHA256          string    `json:"sha256,omitempty"`
	CompletedAt     time.Time `json:"completed_at"`
}

// InProgressRecord persists exact intra-file copy offset and tail block checksum for crash recovery.
type InProgressRecord struct {
	RelPath         string    `json:"rel_path"`
	TotalSize       int64     `json:"total_size"`
	SourceModTimeNs int64     `json:"source_mtime_ns"`
	CopiedBytes     int64     `json:"copied_bytes"`
	TailOffset      int64     `json:"tail_offset"`
	TailLength      int64     `json:"tail_length"`
	TailSHA256      string    `json:"tail_sha256"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// JobState stores high-level session state in job_state.json.
type JobState struct {
	Source         string    `json:"source"`
	Dest           string    `json:"dest"`
	Status         string    `json:"status"`
	StartedAt      time.Time `json:"started_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	TotalFiles     int64     `json:"total_files"`
	TotalBytes     int64     `json:"total_bytes"`
	CompletedFiles int64     `json:"completed_files"`
	CompletedBytes int64     `json:"completed_bytes"`
	FailedFiles    int64     `json:"failed_files"`
}

// Store persists crash-safe WAL, atomic JSON checkpoints, and compressed scan-plan caches inside <dst>/.diskclone_state/.
type Store struct {
	mu             sync.Mutex
	stateDir       string
	manifestPath   string
	inProgressPath string
	jobStatePath   string
	scanPlanPath   string
	manifestFile   *os.File
	manifestBuf    *bufio.Writer
	pendingSyncs   int
	lastSync       time.Time
	completed      map[string]CompletedEntry
	inProgress     *InProgressRecord
	previousJob    *JobState
}

const (
	walSyncBatchCount    = 200
	walSyncBatchInterval = 2 * time.Second
)

// Open initializes or loads existing crash-recovery state from dstDir.
func Open(dstDir string) (*Store, error) {
	stateDir := filepath.Join(dstDir, sysinfo.StateDirName)
	if err := os.MkdirAll(sysinfo.LongPath(stateDir), 0o755); err != nil {
		return nil, fmt.Errorf("체크포인트 디렉터리 생성 실패: %w", err)
	}

	s := &Store{
		stateDir:       stateDir,
		manifestPath:   filepath.Join(stateDir, "manifest.jsonl"),
		inProgressPath: filepath.Join(stateDir, "inprogress.json"),
		jobStatePath:   filepath.Join(stateDir, "job_state.json"),
		scanPlanPath:   filepath.Join(stateDir, "scan_plan.json.gz"),
		completed:      make(map[string]CompletedEntry),
		lastSync:       time.Now(),
	}

	if err := s.loadManifest(); err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(sysinfo.LongPath(s.inProgressPath)); err == nil && len(data) > 0 {
		var rec InProgressRecord
		if err := json.Unmarshal(data, &rec); err == nil && rec.RelPath != "" {
			s.inProgress = &rec
		}
	}
	if data, err := os.ReadFile(sysinfo.LongPath(s.jobStatePath)); err == nil && len(data) > 0 {
		var js JobState
		if err := json.Unmarshal(data, &js); err == nil {
			s.previousJob = &js
		}
	}

	f, err := os.OpenFile(sysinfo.LongPath(s.manifestPath), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("manifest WAL 열기 실패: %w", err)
	}
	s.manifestFile = f
	s.manifestBuf = bufio.NewWriterSize(f, 256*1024)
	return s, nil
}

func (s *Store) loadManifest() error {
	f, err := os.Open(sysinfo.LongPath(s.manifestPath))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("manifest 읽기 실패: %w", err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var entry CompletedEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			// Safely tolerate truncated trailing WAL line after power loss.
			continue
		}
		if entry.RelPath != "" {
			s.completed[entry.RelPath] = entry
		}
	}
	return nil
}

// HasPriorProgress reports whether checkpoint data exists from an earlier session.
func (s *Store) HasPriorProgress() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.completed) > 0 || s.inProgress != nil || s.previousJob != nil
}

// PreviousCompletedCount returns the number of completed entries recovered from WAL.
func (s *Store) PreviousCompletedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.completed)
}

// GetCompleted looks up a previously completed file record.
func (s *Store) GetCompleted(relPath string) (CompletedEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.completed[relPath]
	return e, ok
}

// GetInProgress returns the recovered in-progress byte checkpoint if it matches relPath.
func (s *Store) GetInProgress(relPath string) *InProgressRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inProgress != nil && s.inProgress.RelPath == relPath {
		cp := *s.inProgress
		return &cp
	}
	return nil
}

// RecordCompleted appends a completed file entry to the WAL.
// When syncNow is false (small files), flushes & fsyncs in batches (every 200 files or 2s)
// to prevent HDD platter flush thrashing on hundreds of thousands of small files.
func (s *Store) RecordCompleted(entry CompletedEntry, syncNow bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry.CompletedAt = time.Now()
	s.completed[entry.RelPath] = entry

	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if s.manifestBuf != nil {
		if _, err := s.manifestBuf.Write(data); err != nil {
			return err
		}
		s.pendingSyncs++
		if syncNow || s.pendingSyncs >= walSyncBatchCount || time.Since(s.lastSync) >= walSyncBatchInterval {
			return s.flushLocked()
		}
	}
	return nil
}

// Flush flushes buffered WAL records and fsyncs manifest.jsonl to disk.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

func (s *Store) flushLocked() error {
	if s.manifestBuf != nil {
		if err := s.manifestBuf.Flush(); err != nil {
			return err
		}
	}
	if s.manifestFile != nil && s.pendingSyncs > 0 {
		if err := s.manifestFile.Sync(); err != nil {
			return err
		}
		s.pendingSyncs = 0
		s.lastSync = time.Now()
	}
	return nil
}

// SaveInProgress atomically persists the active file's byte-level checkpoint.
func (s *Store) SaveInProgress(rec InProgressRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec.UpdatedAt = time.Now()
	cp := rec
	s.inProgress = &cp
	return ioops.AtomicWriteJSON(s.inProgressPath, rec)
}

// ClearInProgress removes the in-progress checkpoint only when one is actually present.
func (s *Store) ClearInProgress() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.inProgress == nil {
		return nil
	}
	s.inProgress = nil
	err := os.Remove(sysinfo.LongPath(s.inProgressPath))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// SaveJobState atomically saves overall session progress.
func (s *Store) SaveJobState(js JobState) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	js.UpdatedAt = time.Now()
	return ioops.AtomicWriteJSON(s.jobStatePath, js)
}

// PreviousJobStatus returns the status string from the prior session's job_state.json (or empty string).
func (s *Store) PreviousJobStatus() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.previousJob == nil {
		return ""
	}
	return s.previousJob.Status
}

// SaveScanPlan atomically writes a gzip-compressed JSON scan plan to scan_plan.json.gz.
func (s *Store) SaveScanPlan(v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(gz)
	if err := enc.Encode(v); err != nil {
		_ = gz.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return ioops.AtomicWriteBytes(s.scanPlanPath, buf.Bytes())
}

// LoadScanPlan loads and decompresses scan_plan.json.gz into out if it exists and is valid.
func (s *Store) LoadScanPlan(out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := os.Open(sysinfo.LongPath(s.scanPlanPath))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return false, err
	}
	defer gz.Close()

	if err := json.NewDecoder(gz).Decode(out); err != nil {
		return false, err
	}
	return true, nil
}

// Close flushes and closes the WAL handle.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.manifestFile == nil {
		return nil
	}
	_ = s.flushLocked()
	err := s.manifestFile.Close()
	s.manifestFile = nil
	s.manifestBuf = nil
	return err
}
