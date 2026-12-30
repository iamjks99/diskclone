package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"diskclone/internal/biz/job"
	"diskclone/internal/biz/model"
	"diskclone/internal/core/controller"
	"diskclone/internal/core/sysinfo"
	"diskclone/internal/ui/tui"
)

const AppVersion = "1.3.0"

func main() {
	os.Exit(run())
}

func run() int {
	var (
		srcPath        string
		dstPath        string
		configPath     string
		initConfigPath string
		verifyOnly     bool
		skipVerify     bool
		rescan         bool
		reuseScan      bool
		chunkMB        int
		syncIntervalMB int
		maxRetries     int
		ioTimeoutSec   int
		excludeRaw     string
		includeSystem  bool
		stopOnError    bool
		forceUnlock    bool
		skipSpaceCheck bool
		noTUI          bool
		listDrives     bool
		showVersion    bool
	)

	flag.StringVar(&srcPath, "src", "", "소스(원본) 폴더 또는 드라이브 경로 (예: D:\\ 또는 /mnt/hdd1)")
	flag.StringVar(&dstPath, "dst", "", "대상(복사본) 폴더 또는 드라이브 경로 (예: E:\\backup 또는 /mnt/hdd2)")
	flag.StringVar(&configPath, "config", "", "다중 소스/대상 폴더를 정의한 JSON 설정 파일 경로 (예: jobs.json)")
	flag.StringVar(&initConfigPath, "init-config", "", "다중 작업용 샘플 JSON 설정 파일을 지정 경로에 생성 후 종료 (예: --init-config jobs.json)")
	flag.BoolVar(&verifyOnly, "verify-only", false, "복사를 건너뛰고 소스와 대상의 SHA-256 정밀 비교 검증만 수행")
	flag.BoolVar(&skipVerify, "skip-verify", false, "복사 완료 후 SHA-256 검증 단계를 생략 (권장하지 않음)")
	flag.BoolVar(&rescan, "rescan", false, "저장된 스캔 캐시를 무시하고 소스 폴더를 처음부터 다시 스캔")
	flag.BoolVar(&reuseScan, "reuse-scan", false, "이전 작업 완료 여부와 관계없이 저장된 스캔 캐시를 강제로 재사용")
	flag.IntVar(&chunkMB, "chunk-mb", 4, "I/O 청크 버퍼 크기 (MB, 기본 4MB — HDD 순차 I/O 최적화)")
	flag.IntVar(&syncIntervalMB, "sync-mb", 16, "중단 복구용 fsync 체크포인트 저장 주기 (MB, 기본 16MB)")
	flag.IntVar(&maxRetries, "retries", 5, "일시적 I/O 오류 발생 시 최대 재시도 횟수")
	flag.IntVar(&ioTimeoutSec, "io-timeout", 30, "단일 읽기/쓰기 I/O 응답 시간 초과 기준 (초)")
	flag.StringVar(&excludeRaw, "exclude", "", "제외할 파일/폴더 패턴 (쉼표 구분, 예: *.tmp,node_modules)")
	flag.BoolVar(&includeSystem, "include-system", false, "OS 보호 시스템 파일($RECYCLE.BIN, System Volume Information 등)도 포함")
	flag.BoolVar(&stopOnError, "stop-on-error", false, "개별 파일/작업 실패 시 계속 진행하지 않고 즉시 중단")
	flag.BoolVar(&forceUnlock, "force-unlock", false, "대상 폴더에 남은 이전 잠금(.lock) 파일을 강제 해제")
	flag.BoolVar(&skipSpaceCheck, "skip-space-check", false, "복제 시작 전 대상 디스크 여유 공간 사전 점검 생략")
	flag.BoolVar(&noTUI, "no-tui", false, "인터랙티브 화면(TUI) 대신 일반 텍스트 진행 로그 출력")
	flag.BoolVar(&listDrives, "list-drives", false, "시스템에 연결된 드라이브/볼륨 목록을 출력하고 종료")
	flag.BoolVar(&showVersion, "version", false, "프로그램 버전 출력")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "DISKCLONE v%s — HDD/폴더 정밀 복제 및 SHA-256 검증 프로그램\n\n", AppVersion)
		fmt.Fprintf(os.Stderr, "사용법:\n")
		fmt.Fprintf(os.Stderr, "  diskclone                                        (대화형 드라이브/폴더 선택 모드)\n")
		fmt.Fprintf(os.Stderr, "  diskclone --src <원본경로> --dst <대상경로> [옵션]\n")
		fmt.Fprintf(os.Stderr, "  diskclone --config jobs.json [옵션]              (JSON 다중 폴더 일괄 복제/검증)\n")
		fmt.Fprintf(os.Stderr, "  diskclone --init-config jobs.json                (샘플 jobs.json 생성)\n\n")
		fmt.Fprintf(os.Stderr, "실행 중 제어 키 (TUI 모드):\n")
		fmt.Fprintf(os.Stderr, "  [S] 또는 [Space]  : STOP(일시정지) / START(이어서 재개) 전환\n")
		fmt.Fprintf(os.Stderr, "  [P] / [R]         : STOP(일시정지) / START(재개)\n")
		fmt.Fprintf(os.Stderr, "  [Q] 또는 [Ctrl+C] : 현재 바이트 체크포인트 저장 후 안전 종료 (재실행 시 이어쓰기)\n\n")
		fmt.Fprintf(os.Stderr, "옵션:\n")
		flag.PrintDefaults()
	}

	flag.Parse()

	if showVersion {
		fmt.Printf("diskclone v%s\n", AppVersion)
		return 0
	}
	if listDrives {
		printDrives()
		return 0
	}
	if strings.TrimSpace(initConfigPath) != "" {
		if err := job.WriteSampleConfig(initConfigPath); err != nil {
			fmt.Fprintf(os.Stderr, "[오류] 샘플 설정 파일 생성 실패: %v\n", err)
			return 1
		}
		fmt.Printf("[완료] 샘플 다중 작업 설정 파일이 생성되었습니다: %s\n", initConfigPath)
		fmt.Println("파일을 열어 src / dst 경로를 수정한 뒤 아래 명령으로 실행하세요:")
		fmt.Printf("  diskclone --config \"%s\"\n", initConfigPath)
		return 0
	}

	// Track which CLI flags were explicitly supplied so they can override jobs.json when combined with --config.
	explicitFlags := make(map[string]bool)
	flag.Visit(func(f *flag.Flag) {
		explicitFlags[f.Name] = true
	})

	var excludePatterns []string
	if strings.TrimSpace(excludeRaw) != "" {
		for _, p := range strings.Split(excludeRaw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				excludePatterns = append(excludePatterns, p)
			}
		}
	}

	if chunkMB < 1 {
		chunkMB = 4
	}
	if syncIntervalMB < chunkMB {
		syncIntervalMB = chunkMB * 4
	}

	baseCfg := model.Config{
		Source:            srcPath,
		Dest:              dstPath,
		VerifyOnly:        verifyOnly,
		SkipVerify:        skipVerify,
		Rescan:            rescan,
		ReuseScan:         reuseScan,
		ChunkSize:         int64(chunkMB) * 1024 * 1024,
		SyncIntervalBytes: int64(syncIntervalMB) * 1024 * 1024,
		MaxRetries:        maxRetries,
		IOTimeout:         time.Duration(ioTimeoutSec) * time.Second,
		ContinueOnError:   !stopOnError,
		IncludeSystem:     includeSystem,
		ExcludePatterns:   excludePatterns,
		ForceUnlock:       forceUnlock,
		SkipSpaceCheck:    skipSpaceCheck,
	}

	// Multi-job JSON config mode (--config jobs.json)
	if strings.TrimSpace(configPath) != "" {
		return runBatchMode(configPath, baseCfg, model.CLIOverrides{Set: explicitFlags, Cfg: baseCfg}, stopOnError, noTUI)
	}

	// Single-job mode (CLI flags or interactive prompt)
	if strings.TrimSpace(baseCfg.Source) == "" || strings.TrimSpace(baseCfg.Dest) == "" {
		var err error
		baseCfg.Source, baseCfg.Dest, err = tui.PromptPaths(os.Stdin, os.Stdout)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[오류] 경로 입력 취소 또는 실패: %v\n", err)
			return 1
		}
	}

	session, err := job.Prepare(baseCfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[오류] %v\n", err)
		return 1
	}
	defer session.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case sig := <-sigCh:
			session.Log.State("시스템 종료 신호(%v) 수신: 현재 체크포인트를 저장하고 안전하게 중단합니다...", sig)
			session.Ctrl.Start()
			cancel()
		case <-ctx.Done():
		}
	}()

	dash := tui.NewDashboard(session.Stats, session.Ctrl, session.Log, !noTUI, cancel)
	stopUI := dash.Start(ctx)

	outcome, execErr := session.Execute(ctx)
	stopUI()

	if outcome.Cancelled {
		fmt.Println("\n======================================================================")
		fmt.Println("  [안전 중단 완료] 현재 복사 위치가 체크포인트에 저장되었습니다.")
		fmt.Printf("  로그 파일: %s\n", outcome.LogPath)
		fmt.Println("  동일한 명령으로 다시 실행하면 중단된 파일·바이트 지점부터 이어집니다.")
		fmt.Println("======================================================================")
		return outcome.ExitCode
	}
	if execErr != nil {
		fmt.Fprintf(os.Stderr, "\n[오류] 작업 실행 실패: %v\n", execErr)
		fmt.Fprintf(os.Stderr, "상세 로그: %s\n", outcome.LogPath)
		return outcome.ExitCode
	}

	printFinalSummary(outcome)
	return outcome.ExitCode
}

func runBatchMode(configPath string, baseCfg model.Config, overrides model.CLIOverrides, stopOnError, noTUI bool) int {
	jobs, disabledCount, err := job.LoadBatchConfig(configPath, baseCfg, overrides)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[오류] %v\n", err)
		return 1
	}

	fmt.Println("======================================================================")
	fmt.Printf("  DISKCLONE v%s — JSON 다중 작업 모드 (%d개 활성 작업, %d개 비활성)\n", AppVersion, len(jobs), disabledCount)
	fmt.Printf("  설정 파일: %s\n", configPath)
	fmt.Println("======================================================================")
	for _, j := range jobs {
		fmt.Printf("  %s  %s  ->  %s\n", j.Label(), j.Config.Source, j.Config.Dest)
	}
	fmt.Println("----------------------------------------------------------------------")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var activeCtrlMu sync.Mutex
	var activeCtrl *controller.Controller

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		select {
		case <-sigCh:
			activeCtrlMu.Lock()
			if activeCtrl != nil {
				activeCtrl.Start()
			}
			activeCtrlMu.Unlock()
			cancel()
		case <-ctx.Done():
		}
	}()

	hooks := job.BatchHooks{
		OnSessionStart: func(rj model.ResolvedJob, sess *job.Session) func() {
			activeCtrlMu.Lock()
			activeCtrl = sess.Ctrl
			activeCtrlMu.Unlock()

			if noTUI {
				fmt.Printf("\n>>> %s 시작: %s -> %s\n", rj.Label(), sess.Cfg.Source, sess.Cfg.Dest)
			}
			dash := tui.NewDashboard(sess.Stats, sess.Ctrl, sess.Log, !noTUI, cancel)
			stopUI := dash.Start(ctx)
			return func() {
				stopUI()
				activeCtrlMu.Lock()
				activeCtrl = nil
				activeCtrlMu.Unlock()
			}
		},
	}

	batch := job.ExecuteBatch(ctx, configPath, jobs, disabledCount, stopOnError, hooks)
	printBatchSummary(batch)
	return batch.ExitCode
}

func printBatchSummary(batch *model.BatchOutcome) {
	fmt.Println()
	fmt.Println("========================================================================")
	fmt.Println("              DISKCLONE 다중 작업(JSON) 최종 통합 결과")
	fmt.Println("========================================================================")
	fmt.Printf("  설정 파일   : %s\n", batch.ConfigPath)
	if batch.ReportPath != "" {
		fmt.Printf("  통합 리포트 : %s\n", batch.ReportPath)
	}
	fmt.Printf("  총 소요시간 : %s\n", sysinfo.FormatDuration(batch.Elapsed))
	fmt.Printf("  결과 요약   : 전체 %d건 (정상:%d, 검증이상:%d, 실패:%d, 미실행:%d, 비활성:%d)\n",
		len(batch.Results), batch.SucceededCount, batch.WarnCount, batch.FailedCount, batch.SkippedCount, batch.DisabledCount)
	fmt.Println("------------------------------------------------------------------------")

	for _, r := range batch.Results {
		color := "\x1b[1;32m"
		if r.ExitCode == 130 {
			color = "\x1b[1;33m"
		} else if r.ExitCode != 0 {
			color = "\x1b[1;31m"
		}
		fmt.Printf("  [%d] %-20s %s%-12s\x1b[0m  (소요: %s)\n",
			r.Index, r.Name, color, r.Status, sysinfo.FormatDuration(r.Elapsed))
		fmt.Printf("      %s -> %s\n", r.Source, r.Dest)
		if r.ErrMsg != "" {
			fmt.Printf("      오류: %s\n", r.ErrMsg)
		} else if r.Outcome != nil && r.Outcome.VerifyReport != nil {
			fmt.Printf("      %s\n", r.Outcome.VerifyReport.SummaryMessage())
		}
	}
	fmt.Println("========================================================================")
}

func printDrives() {
	drives, err := sysinfo.ListDrives()
	if err != nil {
		fmt.Fprintf(os.Stderr, "드라이브 목록 조회 실패: %v\n", err)
		return
	}
	fmt.Println("번호 | 경로               | 레이블/장치          | FS     | 전체 용량  | 여유 공간")
	fmt.Println("-----+--------------------+----------------------+--------+------------+------------")
	for i, d := range drives {
		label := d.Label
		if label == "" {
			label = "-"
		}
		fmt.Printf("%4d | %-18s | %-20s | %-6s | %-10s | %s\n",
			i+1, d.Path, label, d.FSType,
			sysinfo.FormatBytes(d.TotalBytes), sysinfo.FormatBytes(d.FreeBytes))
	}
}

func printFinalSummary(outcome *model.JobOutcome) {
	fmt.Println()
	fmt.Println("======================================================================")
	fmt.Println("                    DISKCLONE 최종 실행 결과")
	fmt.Println("======================================================================")
	fmt.Printf("  소스 경로   : %s\n", outcome.Source)
	fmt.Printf("  대상 경로   : %s\n", outcome.Dest)
	fmt.Printf("  로그 파일   : %s\n", outcome.LogPath)
	if outcome.ReportPath != "" {
		fmt.Printf("  검증 리포트 : %s\n", outcome.ReportPath)
	}
	fmt.Println("----------------------------------------------------------------------")

	if outcome.CloneResult != nil {
		c := outcome.CloneResult
		fmt.Printf("  [복제 결과] 완료: %d개 (이어쓰기 건너뜀: %d개, 부분이어쓰기: %d개) / 실패: %d개 / 용량: %s / 소요: %s\n",
			c.CompletedFiles, c.SkippedFiles, c.ResumedFiles,
			len(c.FailedItems), sysinfo.FormatBytes(uint64(c.CopiedBytes)),
			sysinfo.FormatDuration(c.Elapsed))
	}

	if outcome.Plan != nil && len(outcome.Plan.ScanErrors) > 0 {
		fmt.Printf("  [스캔 경고] 소스 스캔 중 접근 오류 %d건 발생 (로그 참조)\n", len(outcome.Plan.ScanErrors))
	}

	if outcome.VerifyReport != nil {
		r := outcome.VerifyReport
		fmt.Println("----------------------------------------------------------------------")
		if !outcome.HasErrors && r.OK() {
			fmt.Printf("  \x1b[1;32m%s\x1b[0m\n", r.SummaryMessage())
		} else {
			fmt.Printf("  \x1b[1;31m%s\x1b[0m\n", r.SummaryMessage())
			limit := len(r.Issues)
			if limit > 15 {
				limit = 15
			}
			for i := 0; i < limit; i++ {
				iss := r.Issues[i]
				fmt.Printf("    - [%s] %s (%s)\n", iss.Type, iss.RelPath, iss.Detail)
			}
			if len(r.Issues) > limit {
				fmt.Printf("    ... 외 %d건 (상세 내용은 %s 확인)\n", len(r.Issues)-limit, outcome.ReportPath)
			}
		}
	} else {
		fmt.Println("  [안내] --skip-verify 옵션으로 SHA-256 검증이 생략되었습니다.")
	}
	fmt.Println("======================================================================")
}
