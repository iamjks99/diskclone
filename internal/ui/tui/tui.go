package tui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"diskclone/internal/biz/model"
	"diskclone/internal/core/controller"
	"diskclone/internal/core/logger"
	"diskclone/internal/core/sysinfo"
	"diskclone/internal/core/term"
)

const (
	ansiReset   = "\x1b[0m"
	ansiBold    = "\x1b[1m"
	ansiDim     = "\x1b[2m"
	ansiRed     = "\x1b[31m"
	ansiGreen   = "\x1b[32m"
	ansiYellow  = "\x1b[33m"
	ansiCyan    = "\x1b[36m"
	ansiWhite   = "\x1b[37m"
	ansiBgRed   = "\x1b[41m"
	ansiBgGreen = "\x1b[42m"
	ansiBgYel   = "\x1b[43m"
	ansiBgBlue  = "\x1b[44m"
	ansiClear   = "\x1b[2J\x1b[H"
	ansiHome    = "\x1b[H"
	ansiClrEOL  = "\x1b[K"
	ansiHideCur = "\x1b[?25l"
	ansiShowCur = "\x1b[?25h"
)

// PromptPaths runs an interactive drive & folder selector when --src/--dst are omitted.
func PromptPaths(in io.Reader, out io.Writer) (string, string, error) {
	reader := bufio.NewReader(in)

	fmt.Fprintln(out, "======================================================================")
	fmt.Fprintln(out, "        DISKCLONE — HDD/폴더 정밀 복제 및 SHA-256 검증 프로그램")
	fmt.Fprintln(out, "======================================================================")

	drives, err := sysinfo.ListDrives()
	if err == nil && len(drives) > 0 {
		fmt.Fprintln(out, "\n[감지된 드라이브 / 볼륨 목록]")
		for i, d := range drives {
			label := d.Label
			if label == "" {
				label = "-"
			}
			fmt.Fprintf(out, "  [%d] %-18s (%s, %s)  전체: %-10s | 여유: %s\n",
				i+1, d.Path, label, d.FSType,
				sysinfo.FormatBytes(d.TotalBytes), sysinfo.FormatBytes(d.FreeBytes))
		}
	} else {
		fmt.Fprintln(out, "\n(드라이브 자동 목록 조회를 건너뛰고 직접 경로를 입력받습니다)")
	}

	fmt.Fprintln(out, "\n번호를 입력하거나 폴더/드라이브 경로를 직접 입력하세요 (예: D:\\ 또는 /mnt/hdd1/data).")

	pickPath := func(prompt string) (string, error) {
		for {
			fmt.Fprintf(out, "\n%s: ", prompt)
			line, err := reader.ReadString('\n')
			if err != nil && len(line) == 0 {
				return "", err
			}
			input := strings.TrimSpace(line)
			input = strings.Trim(input, `"'`)
			if input == "" {
				fmt.Fprintln(out, "  -> 경로를 입력해 주세요.")
				continue
			}
			if idx, numErr := strconv.Atoi(input); numErr == nil && idx >= 1 && idx <= len(drives) {
				chosen := drives[idx-1].Path
				fmt.Fprintf(out, "  -> 선택됨: %s\n", chosen)
				return chosen, nil
			}
			return input, nil
		}
	}

	src, err := pickPath("소스(원본) 폴더 또는 드라이브")
	if err != nil {
		return "", "", err
	}
	dst, err := pickPath("대상(복사본) 폴더 또는 드라이브")
	if err != nil {
		return "", "", err
	}
	return src, dst, nil
}

// Dashboard renders live progress bars and dispatches keyboard Stop/Start commands.
type Dashboard struct {
	stats       *model.StatsTracker
	ctrl        *controller.Controller
	log         *logger.Logger
	interactive bool
	cancelFunc  context.CancelFunc
	doneCh      chan struct{}
}

// NewDashboard constructs a presentation Dashboard bound to business stats and core controller.
func NewDashboard(stats *model.StatsTracker, ctrl *controller.Controller, log *logger.Logger, interactive bool, cancel context.CancelFunc) *Dashboard {
	return &Dashboard{
		stats:       stats,
		ctrl:        ctrl,
		log:         log,
		interactive: interactive,
		cancelFunc:  cancel,
		doneCh:      make(chan struct{}),
	}
}

// Start launches the live UI refresh loop and raw keyboard reader (when attached to a TTY).
func (d *Dashboard) Start(ctx context.Context) func() {
	restoreVT := term.EnableVirtualTerminal()

	restoreKeys := func() {}
	var keyCh <-chan term.KeyEvent

	if d.interactive && term.IsTTY() {
		ch, r, err := term.StartKeyReader(ctx)
		if err == nil {
			keyCh = ch
			restoreKeys = r
		}
		fmt.Print(ansiHideCur + ansiClear)
	}

	uiCtx, uiCancel := context.WithCancel(ctx)

	go func() {
		defer close(d.doneCh)
		ticker := time.NewTicker(200 * time.Millisecond)
		if !d.interactive || !term.IsTTY() {
			ticker.Reset(2 * time.Second)
		}
		defer ticker.Stop()

		for {
			select {
			case <-uiCtx.Done():
				if d.interactive && term.IsTTY() {
					d.renderInteractive()
				}
				return
			case ev, ok := <-keyCh:
				if !ok {
					keyCh = nil
					continue
				}
				d.handleKey(ev)
				if d.interactive && term.IsTTY() {
					d.renderInteractive()
				}
			case <-ticker.C:
				if d.interactive && term.IsTTY() {
					d.renderInteractive()
				} else {
					d.renderPlainLine()
				}
			}
		}
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			uiCancel()
			<-d.doneCh
			restoreKeys()
			if d.interactive && term.IsTTY() {
				fmt.Print(ansiShowCur + "\n")
			}
			restoreVT()
		})
	}
}

func (d *Dashboard) handleKey(ev term.KeyEvent) {
	switch ev {
	case term.KeyToggleStopStart:
		d.ctrl.Toggle("사용자 키 입력(S/Space)으로 일시정지됨")
	case term.KeyStop:
		d.ctrl.Stop("사용자 키 입력(P)으로 일시정지됨")
	case term.KeyStart:
		d.ctrl.Start()
	case term.KeyQuit:
		d.log.State("사용자 종료 요청(Q/Ctrl+C): 현재 청크 및 체크포인트 저장 후 안전하게 종료합니다...")
		d.ctrl.Start()
		if d.cancelFunc != nil {
			d.cancelFunc()
		}
	}
}

func (d *Dashboard) renderInteractive() {
	snap := d.stats.Snapshot()
	var b strings.Builder

	b.WriteString(ansiHome)
	b.WriteString(ansiBold + ansiCyan + "================================================================================" + ansiReset + ansiClrEOL + "\n")
	b.WriteString(ansiBold + "  DISKCLONE — HDD/폴더 정밀 복제 및 SHA-256 검증 프로그램" + ansiReset)
	if snap.JobLabel != "" {
		b.WriteString("  " + ansiCyan + ansiBold + snap.JobLabel + ansiReset)
	}
	if snap.IsResumedSession {
		b.WriteString("  " + ansiYellow + ansiBold + "[이어쓰기 복구]" + ansiReset)
	}
	b.WriteString(ansiClrEOL + "\n")
	b.WriteString(ansiBold + ansiCyan + "================================================================================" + ansiReset + ansiClrEOL + "\n")

	b.WriteString(fmt.Sprintf("  상태      : %s%s\n", statusBadge(snap.Phase), ansiClrEOL))
	if snap.Phase == model.PhasePaused && snap.PauseReason != "" {
		b.WriteString(fmt.Sprintf("  정지 사유 : %s%s%s%s\n", ansiYellow, snap.PauseReason, ansiReset, ansiClrEOL))
	} else if snap.StatusDetail != "" {
		b.WriteString(fmt.Sprintf("  세부 작업 : %s%s%s%s\n", ansiCyan, snap.StatusDetail, ansiReset, ansiClrEOL))
	} else {
		b.WriteString(ansiClrEOL + "\n")
	}

	b.WriteString(fmt.Sprintf("  소스 경로 : %s%s\n", truncateMiddle(snap.Source, 64), ansiClrEOL))
	b.WriteString(fmt.Sprintf("  대상 경로 : %s%s\n", truncateMiddle(snap.Dest, 64), ansiClrEOL))
	b.WriteString(fmt.Sprintf("  로그 위치 : %s%s\n", truncateMiddle(d.log.Path(), 64), ansiClrEOL))
	b.WriteString("--------------------------------------------------------------------------------" + ansiClrEOL + "\n")

	if snap.Phase == model.PhaseVerifying {
		pct := calcPercent(snap.VerifyDoneBytes, snap.VerifyTotalBytes)
		if snap.VerifyTotalBytes == 0 && snap.VerifyTotalFiles > 0 {
			pct = calcPercent(snap.VerifyDoneFiles, snap.VerifyTotalFiles)
		}
		bar := renderBar(pct, 36)
		b.WriteString(fmt.Sprintf("  %s[SHA-256 검증 진행률]%s %s %6.2f%%%s\n", ansiBold, ansiReset, bar, pct, ansiClrEOL))
		b.WriteString(fmt.Sprintf("  검증 용량 : %-12s / %-12s   파일: %d / %d   이상감지: %d건%s\n",
			sysinfo.FormatBytes(uint64(snap.VerifyDoneBytes)),
			sysinfo.FormatBytes(uint64(snap.VerifyTotalBytes)),
			snap.VerifyDoneFiles, snap.VerifyTotalFiles, snap.VerifyMismatchCnt, ansiClrEOL))
		b.WriteString(fmt.Sprintf("  검증 파일 : %s%s\n", truncateMiddle(snap.VerifyCurrentFile, 64), ansiClrEOL))
		b.WriteString(ansiClrEOL + "\n")
	} else {
		pct := calcPercent(snap.CompletedBytes, snap.TotalBytes)
		if snap.TotalBytes == 0 && snap.TotalFiles > 0 {
			pct = calcPercent(snap.CompletedFiles, snap.TotalFiles)
		}
		bar := renderBar(pct, 36)
		b.WriteString(fmt.Sprintf("  %s[전체 복제 진행률]%s    %s %6.2f%%%s\n", ansiBold, ansiReset, bar, pct, ansiClrEOL))
		b.WriteString(fmt.Sprintf("  복제 용량 : %-12s / %-12s   파일: %d / %d (건너뜀: %d, 실패: %d)%s\n",
			sysinfo.FormatBytes(uint64(snap.CompletedBytes)),
			sysinfo.FormatBytes(uint64(snap.TotalBytes)),
			snap.CompletedFiles, snap.TotalFiles, snap.SkippedFiles, snap.FailedFiles, ansiClrEOL))

		filePct := calcPercent(snap.CurrentFileCopied, snap.CurrentFileSize)
		fileBar := renderBar(filePct, 24)
		b.WriteString(fmt.Sprintf("  현재 파일 : %s%s\n", truncateMiddle(snap.CurrentFile, 64), ansiClrEOL))
		b.WriteString(fmt.Sprintf("  파일 진행 : %s %6.2f%% (%s / %s)%s\n",
			fileBar, filePct,
			sysinfo.FormatBytes(uint64(snap.CurrentFileCopied)),
			sysinfo.FormatBytes(uint64(snap.CurrentFileSize)), ansiClrEOL))
	}

	b.WriteString("--------------------------------------------------------------------------------" + ansiClrEOL + "\n")
	b.WriteString(fmt.Sprintf("  전송 속도 : %-14s  경과 시간: %-10s  남은 예상(ETA): %-10s  I/O 재시도: %d회%s\n",
		sysinfo.FormatSpeed(snap.SpeedBytesPerSec),
		sysinfo.FormatDuration(snap.Elapsed),
		sysinfo.FormatDuration(snap.ETA),
		snap.RetryCount, ansiClrEOL))
	b.WriteString("--------------------------------------------------------------------------------" + ansiClrEOL + "\n")

	b.WriteString(ansiBold + "  [최근 로그 기록]" + ansiReset + ansiClrEOL + "\n")
	recent := d.log.Recent(6)
	for i := 0; i < 6; i++ {
		if i < len(recent) {
			e := recent[i]
			col := ansiDim
			switch e.Level {
			case logger.LevelWarn:
				col = ansiYellow
			case logger.LevelError:
				col = ansiRed
			case logger.LevelState:
				col = ansiCyan
			}
			line := fmt.Sprintf("  %s[%s] %-5s%s %s", col, e.Time.Format("15:04:05"), e.Level, ansiReset, truncateEnd(e.Message, 62))
			b.WriteString(line + ansiClrEOL + "\n")
		} else {
			b.WriteString(ansiClrEOL + "\n")
		}
	}

	b.WriteString("================================================================================" + ansiClrEOL + "\n")
	if snap.Phase == model.PhasePaused {
		b.WriteString(fmt.Sprintf("  %s[S / Space / R]%s START (이어서 재개)   |   %s[Q / Ctrl+C]%s 안전 중단 및 종료%s\n",
			ansiGreen+ansiBold, ansiReset, ansiRed+ansiBold, ansiReset, ansiClrEOL))
	} else {
		b.WriteString(fmt.Sprintf("  %s[S / Space / P]%s STOP (일시정지)       |   %s[Q / Ctrl+C]%s 안전 중단 및 종료%s\n",
			ansiYellow+ansiBold, ansiReset, ansiRed+ansiBold, ansiReset, ansiClrEOL))
	}
	b.WriteString("================================================================================" + ansiClrEOL + "\n")

	fmt.Print(b.String())
}

func (d *Dashboard) renderPlainLine() {
	snap := d.stats.Snapshot()
	if snap.Phase == model.PhaseVerifying {
		pct := calcPercent(snap.VerifyDoneBytes, snap.VerifyTotalBytes)
		fmt.Printf("[%s] [검증] %6.2f%% (%s/%s) 파일 %d/%d 속도 %s ETA %s\n",
			time.Now().Format("15:04:05"), pct,
			sysinfo.FormatBytes(uint64(snap.VerifyDoneBytes)),
			sysinfo.FormatBytes(uint64(snap.VerifyTotalBytes)),
			snap.VerifyDoneFiles, snap.VerifyTotalFiles,
			sysinfo.FormatSpeed(snap.SpeedBytesPerSec),
			sysinfo.FormatDuration(snap.ETA))
		return
	}
	pct := calcPercent(snap.CompletedBytes, snap.TotalBytes)
	fmt.Printf("[%s] [%s] %6.2f%% (%s/%s) 파일 %d/%d 속도 %s ETA %s 실패 %d\n",
		time.Now().Format("15:04:05"), snap.Phase, pct,
		sysinfo.FormatBytes(uint64(snap.CompletedBytes)),
		sysinfo.FormatBytes(uint64(snap.TotalBytes)),
		snap.CompletedFiles, snap.TotalFiles,
		sysinfo.FormatSpeed(snap.SpeedBytesPerSec),
		sysinfo.FormatDuration(snap.ETA),
		snap.FailedFiles)
}

func statusBadge(p model.Phase) string {
	switch p {
	case model.PhaseScanning:
		return ansiBgBlue + ansiWhite + ansiBold + " 스캔 중 (SCANNING) " + ansiReset
	case model.PhaseCloning:
		return ansiBgGreen + ansiWhite + ansiBold + " 복제 중 (CLONING) " + ansiReset
	case model.PhasePaused:
		return ansiBgYel + ansiBold + " 일시정지 (STOPPED) " + ansiReset
	case model.PhaseVerifying:
		return ansiBgBlue + ansiWhite + ansiBold + " SHA-256 정밀 검증 중 (VERIFYING) " + ansiReset
	case model.PhaseDone:
		return ansiBgGreen + ansiWhite + ansiBold + " 완료 (DONE) " + ansiReset
	case model.PhaseCancelled:
		return ansiBgYel + ansiBold + " 안전 중단됨 (INTERRUPTED) " + ansiReset
	case model.PhaseFailed:
		return ansiBgRed + ansiWhite + ansiBold + " 오류 발생 (FAILED) " + ansiReset
	default:
		return ansiCyan + string(p) + ansiReset
	}
}

func renderBar(pct float64, width int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int((pct / 100.0) * float64(width))
	if filled > width {
		filled = width
	}
	return "[" + ansiGreen + strings.Repeat("█", filled) + ansiReset + ansiDim + strings.Repeat("░", width-filled) + ansiReset + "]"
}

func calcPercent(done, total int64) float64 {
	if total <= 0 || done >= total {
		return 100.0
	}
	return (float64(done) / float64(total)) * 100.0
}

func truncateMiddle(s string, maxRunes int) string {
	if s == "" {
		return "-"
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 5 {
		return string(r[:maxRunes])
	}
	left := (maxRunes - 3) / 2
	right := maxRunes - 3 - left
	return string(r[:left]) + "..." + string(r[len(r)-right:])
}

func truncateEnd(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-3]) + "..."
}
