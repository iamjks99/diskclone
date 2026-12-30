package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"diskclone/internal/core/sysinfo"
)

// BatchConfigFile represents the JSON configuration file schema for multi-folder cloning.
type BatchConfigFile struct {
	Defaults *JobOptions `json:"defaults,omitempty"`
	Jobs     []JobSpec   `json:"jobs"`
}

// JobOptions holds optional settings shared in "defaults" or overridden per job.
type JobOptions struct {
	VerifyOnly        *bool    `json:"verify_only,omitempty"`
	SkipVerify        *bool    `json:"skip_verify,omitempty"`
	Rescan            *bool    `json:"rescan,omitempty"`
	ReuseScan         *bool    `json:"reuse_scan,omitempty"`
	ChunkMB           *int     `json:"chunk_mb,omitempty"`
	SyncMB            *int     `json:"sync_mb,omitempty"`
	Retries           *int     `json:"retries,omitempty"`
	IOTimeoutSec      *int     `json:"io_timeout_sec,omitempty"`
	ContinueOnError   *bool    `json:"continue_on_error,omitempty"`
	IncludeSystem     *bool    `json:"include_system,omitempty"`
	Exclude           []string `json:"exclude,omitempty"`
	ForceUnlock       *bool    `json:"force_unlock,omitempty"`
	SkipSpaceCheck    *bool    `json:"skip_space_check,omitempty"`
}

// JobSpec defines one source->destination pair in jobs.json.
type JobSpec struct {
	Name    string `json:"name,omitempty"`
	Src     string `json:"src"`
	Dst     string `json:"dst"`
	Enabled *bool  `json:"enabled,omitempty"`
	JobOptions
}

// ResolvedJob is a validated, fully merged job ready for execution.
type ResolvedJob struct {
	Index   int
	Total   int
	Name    string
	Config  Config
}

// Label returns a concise display label like "[1/3] 사진 백업".
func (r ResolvedJob) Label() string {
	return fmt.Sprintf("[%d/%d] %s", r.Index, r.Total, r.Name)
}

// CLIOverrides records flags explicitly passed on the command line so they can override jobs.json.
type CLIOverrides struct {
	Set map[string]bool
	Cfg Config
}

// ParseBatchConfig parses JSON (stripping UTF-8 BOM if saved by Windows Notepad),
// merges base config <- defaults <- per-job options <- explicit CLI flags, and returns enabled jobs.
func ParseBatchConfig(raw []byte, base Config, overrides CLIOverrides) ([]ResolvedJob, int, error) {
	// Strip UTF-8 BOM (0xEF, 0xBB, 0xBF) commonly added by Windows Notepad.
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})

	var doc BatchConfigFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, 0, fmt.Errorf("JSON 설정 파일 문법 오류: %w", err)
	}
	if len(doc.Jobs) == 0 {
		return nil, 0, errors.New("JSON 설정 파일의 \"jobs\" 배열이 비어 있습니다")
	}

	var enabledSpecs []JobSpec
	skippedDisabled := 0
	for i, spec := range doc.Jobs {
		if spec.Enabled != nil && !*spec.Enabled {
			skippedDisabled++
			continue
		}
		if strings.TrimSpace(spec.Src) == "" || strings.TrimSpace(spec.Dst) == "" {
			return nil, 0, fmt.Errorf("jobs[%d] (%s): \"src\"와 \"dst\" 경로가 모두 필요합니다", i, spec.Name)
		}
		enabledSpecs = append(enabledSpecs, spec)
	}
	if len(enabledSpecs) == 0 {
		return nil, skippedDisabled, errors.New("활성화된 작업(enabled: true)이 하나도 없습니다")
	}

	total := len(enabledSpecs)
	out := make([]ResolvedJob, 0, total)

	for idx, spec := range enabledSpecs {
		cfg := base
		applyJobOptions(&cfg, doc.Defaults)
		applyJobOptions(&cfg, &spec.JobOptions)
		applyCLIOverrides(&cfg, overrides)

		cfg.Source = strings.TrimSpace(spec.Src)
		cfg.Dest = strings.TrimSpace(spec.Dst)
		cfg.Normalize()

		name := strings.TrimSpace(spec.Name)
		if name == "" {
			name = fmt.Sprintf("작업 #%d", idx+1)
		}

		out = append(out, ResolvedJob{
			Index:  idx + 1,
			Total:  total,
			Name:   name,
			Config: cfg,
		})
	}

	return out, skippedDisabled, nil
}

func applyJobOptions(dst *Config, opts *JobOptions) {
	if opts == nil {
		return
	}
	if opts.VerifyOnly != nil {
		dst.VerifyOnly = *opts.VerifyOnly
	}
	if opts.SkipVerify != nil {
		dst.SkipVerify = *opts.SkipVerify
	}
	if opts.Rescan != nil {
		dst.Rescan = *opts.Rescan
	}
	if opts.ReuseScan != nil {
		dst.ReuseScan = *opts.ReuseScan
	}
	if opts.ChunkMB != nil && *opts.ChunkMB >= 1 {
		dst.ChunkSize = int64(*opts.ChunkMB) * 1024 * 1024
	}
	if opts.SyncMB != nil && *opts.SyncMB >= 1 {
		dst.SyncIntervalBytes = int64(*opts.SyncMB) * 1024 * 1024
	}
	if opts.Retries != nil && *opts.Retries > 0 {
		dst.MaxRetries = *opts.Retries
	}
	if opts.IOTimeoutSec != nil && *opts.IOTimeoutSec > 0 {
		dst.IOTimeout = time.Duration(*opts.IOTimeoutSec) * time.Second
	}
	if opts.ContinueOnError != nil {
		dst.ContinueOnError = *opts.ContinueOnError
	}
	if opts.IncludeSystem != nil {
		dst.IncludeSystem = *opts.IncludeSystem
	}
	if len(opts.Exclude) > 0 {
		// Append unique patterns without mutating shared slice.
		merged := make([]string, 0, len(dst.ExcludePatterns)+len(opts.Exclude))
		seen := make(map[string]bool)
		for _, p := range dst.ExcludePatterns {
			if p = strings.TrimSpace(p); p != "" && !seen[p] {
				seen[p] = true
				merged = append(merged, p)
			}
		}
		for _, p := range opts.Exclude {
			if p = strings.TrimSpace(p); p != "" && !seen[p] {
				seen[p] = true
				merged = append(merged, p)
			}
		}
		dst.ExcludePatterns = merged
	}
	if opts.ForceUnlock != nil {
		dst.ForceUnlock = *opts.ForceUnlock
	}
	if opts.SkipSpaceCheck != nil {
		dst.SkipSpaceCheck = *opts.SkipSpaceCheck
	}
}

func applyCLIOverrides(dst *Config, ov CLIOverrides) {
	if len(ov.Set) == 0 {
		return
	}
	if ov.Set["verify-only"] {
		dst.VerifyOnly = ov.Cfg.VerifyOnly
	}
	if ov.Set["skip-verify"] {
		dst.SkipVerify = ov.Cfg.SkipVerify
	}
	if ov.Set["rescan"] {
		dst.Rescan = ov.Cfg.Rescan
	}
	if ov.Set["reuse-scan"] {
		dst.ReuseScan = ov.Cfg.ReuseScan
	}
	if ov.Set["chunk-mb"] {
		dst.ChunkSize = ov.Cfg.ChunkSize
	}
	if ov.Set["sync-mb"] {
		dst.SyncIntervalBytes = ov.Cfg.SyncIntervalBytes
	}
	if ov.Set["retries"] {
		dst.MaxRetries = ov.Cfg.MaxRetries
	}
	if ov.Set["io-timeout"] {
		dst.IOTimeout = ov.Cfg.IOTimeout
	}
	if ov.Set["stop-on-error"] {
		dst.ContinueOnError = ov.Cfg.ContinueOnError
	}
	if ov.Set["include-system"] {
		dst.IncludeSystem = ov.Cfg.IncludeSystem
	}
	if ov.Set["force-unlock"] {
		dst.ForceUnlock = ov.Cfg.ForceUnlock
	}
	if ov.Set["skip-space-check"] {
		dst.SkipSpaceCheck = ov.Cfg.SkipSpaceCheck
	}
	if ov.Set["exclude"] && len(ov.Cfg.ExcludePatterns) > 0 {
		dst.ExcludePatterns = append([]string(nil), ov.Cfg.ExcludePatterns...)
	}
}

// BatchJobResult records the execution result of one job inside a batch run.
type BatchJobResult struct {
	Index    int
	Name     string
	Source   string
	Dest     string
	Status   string // "OK", "VERIFY_WARN", "FAILED", "CANCELLED", "SKIPPED"
	ExitCode int
	Elapsed  time.Duration
	ErrMsg   string
	Outcome  *JobOutcome
}

// BatchOutcome aggregates results across all jobs defined in a JSON config file.
type BatchOutcome struct {
	ConfigPath      string
	ReportPath      string
	StartedAt       time.Time
	Elapsed         time.Duration
	DisabledCount   int
	SucceededCount  int
	WarnCount       int
	FailedCount     int
	SkippedCount    int
	Cancelled       bool
	ExitCode        int
	Results         []BatchJobResult
}

// FormatSummaryReport builds a consolidated Korean multi-job report for diskclone_batch_report.txt.
func (b *BatchOutcome) FormatSummaryReport() string {
	var sb strings.Builder
	sb.WriteString("========================================================================\n")
	sb.WriteString("              DISKCLONE 다중 작업(JSON) 통합 실행 리포트\n")
	sb.WriteString("========================================================================\n")
	sb.WriteString(fmt.Sprintf("생성 시각   : %s\n", time.Now().Format("2006-01-02 15:04:05")))
	sb.WriteString(fmt.Sprintf("설정 파일   : %s\n", b.ConfigPath))
	sb.WriteString(fmt.Sprintf("총 소요시간 : %s\n", sysinfo.FormatDuration(b.Elapsed)))
	sb.WriteString(fmt.Sprintf("작업 요약   : 전체 %d건 (성공:%d, 검증이상:%d, 오류:%d, 미실행:%d, 비활성:%d)\n",
		len(b.Results), b.SucceededCount, b.WarnCount, b.FailedCount, b.SkippedCount, b.DisabledCount))
	sb.WriteString("------------------------------------------------------------------------\n")

	for _, r := range b.Results {
		sb.WriteString(fmt.Sprintf("[%d] %s  |  상태: %s (종료코드: %d, 소요: %s)\n",
			r.Index, r.Name, r.Status, r.ExitCode, sysinfo.FormatDuration(r.Elapsed)))
		sb.WriteString(fmt.Sprintf("    소스: %s\n", r.Source))
		sb.WriteString(fmt.Sprintf("    대상: %s\n", r.Dest))
		if r.ErrMsg != "" {
			sb.WriteString(fmt.Sprintf("    사유: %s\n", r.ErrMsg))
		}
		if r.Outcome != nil {
			if r.Outcome.CloneResult != nil {
				c := r.Outcome.CloneResult
				sb.WriteString(fmt.Sprintf("    복제: 완료 %d개 (건너뜀 %d, 이어쓰기 %d, 실패 %d, %s)\n",
					c.CompletedFiles, c.SkippedFiles, c.ResumedFiles, len(c.FailedItems),
					sysinfo.FormatBytes(uint64(c.CopiedBytes))))
			}
			if r.Outcome.VerifyReport != nil {
				sb.WriteString(fmt.Sprintf("    검증: %s\n", r.Outcome.VerifyReport.SummaryMessage()))
			}
			if r.Outcome.ReportPath != "" {
				sb.WriteString(fmt.Sprintf("    리포트: %s\n", r.Outcome.ReportPath))
			}
		}
		sb.WriteString("\n")
	}
	sb.WriteString("========================================================================\n")
	return sb.String()
}

// SampleBatchConfigJSON returns a ready-to-edit JSON template for users.
func SampleBatchConfigJSON() string {
	return `{
  "defaults": {
    "exclude": ["*.tmp", "node_modules"],
    "skip_verify": false,
    "verify_only": false,
    "rescan": false,
    "continue_on_error": true,
    "chunk_mb": 4,
    "sync_mb": 16,
    "retries": 5,
    "io_timeout_sec": 30
  },
  "jobs": [
    {
      "name": "사진 백업",
      "src": "D:\\Photos",
      "dst": "E:\\Backup\\Photos",
      "enabled": true
    },
    {
      "name": "문서 및 자료 백업",
      "src": "D:\\My Document\\개인자료",
      "dst": "E:\\Backup\\My Document\\개인자료",
      "exclude": ["*.bak"],
      "enabled": true
    },
    {
      "name": "제외할 작업 예시 (enabled를 false로 설정)",
      "src": "D:\\Temp",
      "dst": "E:\\Backup\\Temp",
      "enabled": false
    }
  ]
}
`
}
