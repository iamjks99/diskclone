package model

import (
	"fmt"
	"io/fs"
	"strings"
	"time"

	"diskclone/internal/core/sysinfo"
)

const (
	DefaultChunkSize         = 4 * 1024 * 1024  // 4 MiB sequential HDD-friendly buffer
	DefaultSyncIntervalBytes = 16 * 1024 * 1024 // Persist byte checkpoint every 16 MiB
	DefaultMaxRetries        = 5
	DefaultIOTimeout         = 30 * time.Second
)

// Config holds business and runtime parameters for a disk cloning & verification job.
type Config struct {
	Source            string
	Dest              string
	VerifyOnly        bool
	SkipVerify        bool
	Rescan            bool
	ReuseScan         bool
	ChunkSize         int64
	SyncIntervalBytes int64
	MaxRetries        int
	IOTimeout         time.Duration
	ContinueOnError   bool
	IncludeSystem     bool
	ExcludePatterns   []string
	ForceUnlock       bool
	SkipSpaceCheck    bool
}

// Normalize applies safe production defaults for unset parameters.
func (c *Config) Normalize() {
	if c.ChunkSize <= 0 {
		c.ChunkSize = DefaultChunkSize
	}
	if c.SyncIntervalBytes <= 0 {
		c.SyncIntervalBytes = DefaultSyncIntervalBytes
	}
	if c.MaxRetries <= 0 {
		c.MaxRetries = DefaultMaxRetries
	}
	if c.IOTimeout <= 0 {
		c.IOTimeout = DefaultIOTimeout
	}
}

// FileEntry describes a scanned directory, symlink, or regular file in the source tree.
type FileEntry struct {
	RelPath       string      `json:"r"`
	SrcPath       string      `json:"s"`
	DstPath       string      `json:"d"`
	Size          int64       `json:"z,omitempty"`
	Mode          fs.FileMode `json:"m,omitempty"`
	ModTime       time.Time   `json:"t"`
	IsDir         bool        `json:"dir,omitempty"`
	IsSymlink     bool        `json:"sym,omitempty"`
	SymlinkTarget string      `json:"st,omitempty"`
}

// ScanPlan is the deterministic cloning & verification plan built from the source tree.
type ScanPlan struct {
	Source         string      `json:"source"`
	Dest           string      `json:"dest"`
	ScannedAt      time.Time   `json:"scanned_at"`
	Dirs           []FileEntry `json:"dirs"`
	Symlinks       []FileEntry `json:"symlinks,omitempty"`
	Files          []FileEntry `json:"files"`
	TotalBytes     int64       `json:"total_bytes"`
	SkippedSpecial int64       `json:"skipped_special,omitempty"`
	ScanErrors     []string    `json:"scan_errors,omitempty"`
}

// FailedItem records a file or directory that failed cloning after exhausting retries.
type FailedItem struct {
	RelPath string
	Reason  string
}

// CloneResult summarizes the cloning stage.
type CloneResult struct {
	Plan           *ScanPlan
	CompletedFiles int64
	SkippedFiles   int64
	ResumedFiles   int64
	FailedItems    []FailedItem
	TotalBytes     int64
	CopiedBytes    int64
	Elapsed        time.Duration
	Cancelled      bool
}

// IssueType categorizes a post-copy verification discrepancy.
type IssueType string

const (
	IssueMissing         IssueType = "누락(MISSING)"
	IssueExtra           IssueType = "추가파일(EXTRA)"
	IssueSizeMismatch    IssueType = "크기불일치(SIZE)"
	IssueHashMismatch    IssueType = "해시불일치(SHA256)"
	IssueTypeMismatch    IssueType = "유형불일치(TYPE)"
	IssueSymlinkMismatch IssueType = "심볼릭링크불일치(SYMLINK)"
	IssueIOError         IssueType = "읽기오류(IO_ERROR)"
)

// VerifyIssue describes a single discrepancy between source and destination.
type VerifyIssue struct {
	Type    IssueType
	RelPath string
	Detail  string
}

// VerifyReport holds the full post-copy comparison and SHA-256 verification outcome.
type VerifyReport struct {
	Source            string
	Dest              string
	StartedAt         time.Time
	Elapsed           time.Duration
	TotalSourceFiles  int64
	TotalTargetFiles  int64
	VerifiedFiles     int64
	VerifiedBytes     int64
	MissingCount      int64
	ExtraCount        int64
	SizeMismatchCount int64
	HashMismatchCount int64
	TypeMismatchCount int64
	SymlinkMismatch   int64
	IOErrorCount      int64
	Cancelled         bool
	Issues            []VerifyIssue
}

// OK reports whether source and destination matched 100% with zero issues.
func (r *VerifyReport) OK() bool {
	return !r.Cancelled && len(r.Issues) == 0
}

// SummaryMessage returns a clear Korean verdict banner.
func (r *VerifyReport) SummaryMessage() string {
	if r.Cancelled {
		return "[검증 중단] 사용자 요청으로 검증이 중단되었습니다."
	}
	if r.OK() {
		return fmt.Sprintf("[검증 완료 - 이상 없음] 소스와 대상 폴더가 100%% 일치합니다. (총 %d개 파일, %s, SHA-256 전수 일치)",
			r.VerifiedFiles, sysinfo.FormatBytes(uint64(r.VerifiedBytes)))
	}
	return fmt.Sprintf("[검증 경고 - 이상 발견!] 총 %d건의 이상이 감지되었습니다. (누락:%d, 크기불일치:%d, SHA-256불일치:%d, 추가파일:%d, 유형/링크:%d, I/O오류:%d)",
		len(r.Issues), r.MissingCount, r.SizeMismatchCount, r.HashMismatchCount,
		r.ExtraCount, r.TypeMismatchCount+r.SymlinkMismatch, r.IOErrorCount)
}

// FormatFullReport builds a detailed Korean summary report for diskclone_report.txt.
func (r *VerifyReport) FormatFullReport(cloneRes *CloneResult) string {
	var b strings.Builder
	b.WriteString("====================================================================\n")
	b.WriteString("                  DISKCLONE 복제 및 정밀 검증 리포트\n")
	b.WriteString("====================================================================\n")
	b.WriteString(fmt.Sprintf("생성 시각   : %s\n", time.Now().Format("2006-01-02 15:04:05")))
	b.WriteString(fmt.Sprintf("소스 경로   : %s\n", r.Source))
	b.WriteString(fmt.Sprintf("대상 경로   : %s\n", r.Dest))
	b.WriteString("--------------------------------------------------------------------\n")
	if cloneRes != nil {
		b.WriteString("[1. 복제 단계 요약]\n")
		b.WriteString(fmt.Sprintf("  - 전체 파일 수        : %d개 (%s)\n", len(cloneRes.Plan.Files), sysinfo.FormatBytes(uint64(cloneRes.TotalBytes))))
		b.WriteString(fmt.Sprintf("  - 복제 완료 파일      : %d개 (이전 완료 건너뜀: %d개, 부분 이어쓰기: %d개)\n",
			cloneRes.CompletedFiles, cloneRes.SkippedFiles, cloneRes.ResumedFiles))
		b.WriteString(fmt.Sprintf("  - 복제 실패 파일      : %d개\n", len(cloneRes.FailedItems)))
		b.WriteString(fmt.Sprintf("  - 복제 소요 시간      : %s\n", sysinfo.FormatDuration(cloneRes.Elapsed)))
		if len(cloneRes.FailedItems) > 0 {
			b.WriteString("  - 복제 실패 목록:\n")
			for _, fi := range cloneRes.FailedItems {
				b.WriteString(fmt.Sprintf("      * %s : %s\n", fi.RelPath, fi.Reason))
			}
		}
		b.WriteString("--------------------------------------------------------------------\n")
	}

	b.WriteString("[2. SHA-256 정밀 비교 검증 요약]\n")
	b.WriteString(fmt.Sprintf("  - 판정 결과           : %s\n", r.SummaryMessage()))
	b.WriteString(fmt.Sprintf("  - 소스 파일 수        : %d개\n", r.TotalSourceFiles))
	b.WriteString(fmt.Sprintf("  - 대상 파일 수        : %d개\n", r.TotalTargetFiles))
	b.WriteString(fmt.Sprintf("  - 검증 완료 파일/용량 : %d개 (%s)\n", r.VerifiedFiles, sysinfo.FormatBytes(uint64(r.VerifiedBytes))))
	b.WriteString(fmt.Sprintf("  - 검증 소요 시간      : %s\n", sysinfo.FormatDuration(r.Elapsed)))
	b.WriteString(fmt.Sprintf("  - 세부 이상 항목      : 누락=%d, 크기불일치=%d, SHA-256불일치=%d, 추가파일=%d, 유형불일치=%d, 링크불일치=%d, I/O오류=%d\n",
		r.MissingCount, r.SizeMismatchCount, r.HashMismatchCount,
		r.ExtraCount, r.TypeMismatchCount, r.SymlinkMismatch, r.IOErrorCount))

	if len(r.Issues) > 0 {
		b.WriteString("\n[3. 감지된 이상 항목 상세 목록]\n")
		for i, iss := range r.Issues {
			b.WriteString(fmt.Sprintf("  %3d. [%s] %s — %s\n", i+1, iss.Type, iss.RelPath, iss.Detail))
		}
	}
	b.WriteString("====================================================================\n")
	return b.String()
}

// JobOutcome aggregates the final result of a complete clone + verify business workflow.
type JobOutcome struct {
	Source       string
	Dest         string
	LogPath      string
	ReportPath   string
	Plan         *ScanPlan
	ScanCached   bool
	CloneResult  *CloneResult
	VerifyReport *VerifyReport
	Cancelled    bool
	HasErrors    bool
	ExitCode     int
}
