# DISKCLONE 기술 스택 및 아키텍처 문서

> **버전**: v1.3.0  
> **프로젝트 경로**: `diskclone`  
> **대상 플랫폼**: Windows (`amd64`), Linux (`amd64`, `arm64`), macOS (`arm64`)

---

## 1. 기술 스택 요약 (Tech Stack Overview)

| 구분 | 채택 기술 | 선정 이유 및 역할 |
|---|---|---|
| **프로그래밍 언어** | **Go 1.24** (`go1.24.3`) | 정적 단일 바이너리 크로스 컴파일, Goroutine/Channel 기반 저오버헤드 동시성, 메모리 안전성 및 강력한 표준 라이브러리 |
| **외부 라이브러리** | **0개 (Zero External Dependencies)** | `go.mod`에 외부 의존성 없이 Go 표준 라이브러리만으로 구현하여 오프라인/폐쇄망 빌드, 공급망 보안, 2.6~2.9MB급 경량 배포 보장 |
| **OS / 저수준 API** | **Linux `syscall`** (`Statfs`, `Termios ioctl`, `/proc/mounts`, `fsync`)<br>**Windows `kernel32.dll`** (`GetLogicalDrives`, `GetDiskFreeSpaceExW`, `GetVolumeInformationW`, `ReadConsoleInputW`, `SetConsoleMode`) | 외부 CGO/DLL 없이 OS 네이티브 드라이브 탐색, 디스크 여유 공간 조회, 긴 경로(`\\?\`), 단일 키 입력(STOP/START) 구현 |
| **암호화 / 압축** | **`crypto/sha256`**, **`compress/gzip`** (표준 라이브러리) | 소스-대상 2개 물리 HDD 병렬 SHA-256 해시 대조, 1 MiB 꼬리 블록 검증, 스캔 결과 캐시(`scan_plan.json.gz`) 압축 저장 |
| **영속성 / 장애 복구** | **배치 WAL (`manifest.jsonl`)** + **Atomic JSON (`inprogress.json`, `job_state.json`)** + **JSON 다중 배치(`jobs.json`)** | 임시 파일 → `fsync` → 원자적 `rename` 패턴, 소용량 파일 200건/2초 배치 플러시, UTF-8 BOM 대응 JSON 다중 작업 일괄 실행 |
| **동시성 및 I/O 안전** | **Goroutine + Timer Watchdog** + **Channel Broadcast Gate** + **온디맨드 캐시 폴더 생성** | 배드섹터 I/O 30초 타임아웃, 지수 백오프 5회 재시도, CPU 0% Pause/Resume, 4 MiB 단일 버퍼 재사용, `de.Info()` 0-syscall 스캔 |
| **사용자 인터페이스** | **ANSI / VT100 인터랙티브 TUI** + **CLI (`flag`)** | Windows 10/11 Virtual Terminal 및 Linux TTY 네이티브 지원, 배치 라벨(`[1/3]`)·세부작업 표시, `--no-tui` 지원 |
| **테스트 / 품질 검증** | **`go test -race`**, 단위/통합 테스트 **14종** | 데이터 레이스 0건, 강제종료·비트손상·FIFO·500 소용량파일·스캔캐시·JSON BOM/배치 장애격리 자동화 검증 |
| **빌드 및 배포** | **`CGO_ENABLED=0` 크로스 컴파일** (`build.sh`), 로컬 설치 스크립트(`setup_local_*.sh/.ps1`), `tar.gz`, `zip`, `SHA256SUMS.txt` | 런타임 없는 실행파일 패키지 + 오프라인 로컬 빌드용 소스 압축 패키지 동시 생성 |

---

## 2. 계층형 아키텍처 (Core vs Business Logic 분리)

본 프로젝트는 **단방향 의존성 원칙(Presentation → Business → Core)**에 따라 3개 계층으로 엄격히 분리되어 있습니다.

```mermaid
flowchart TD
    subgraph Entry["표현 / 진입 계층 (Presentation & Entrypoint)"]
        CLI["cmd/diskclone/main.go\n(CLI 플래그 파싱 · 시그널 바인딩)"]
        TUI["internal/ui/tui\n(실시간 진행률 대시보드 · 드라이브 선택 UI)"]
    end

    subgraph Biz["비즈니스 로직 계층 (internal/biz/*)"]
        JOB["biz/job\n(작업 오케스트레이터: Prepare -> Execute)"]
        SCAN["biz/scanner\n(경로 안전성 · 제외 규칙 · 용량 점검 정책)"]
        CLONE["biz/cloner\n(건너뛰기 · 2단계 바이트 이어쓰기 · 재시도/ENOSPC 정책)"]
        VER["biz/verifier\n(4-Way 비교 · SHA-256 검증 규칙 · 리포트 생성)"]
        MODEL["biz/model\n(도메인 모델 · ProgressSnapshot · StatsTracker)"]
    end

    subgraph Core["코어 계층 (internal/core/*) — 역방향 의존성 0건"]
        SYS["core/sysinfo\n(OS 드라이브/용량 API · LongPath · SyncDir · LockFile)"]
        IO["core/ioops\n(타임아웃 I/O · 병렬 SHA-256 · 꼬리블록 검증 · Atomic Replace)"]
        CP["core/checkpoint\n(manifest.jsonl WAL · Atomic JSON 저장소)"]
        CTRL["core/controller\n(Stop/Start 동시성 게이트 · 일시정지 시간 추적)"]
        LOG["core/logger\n(대상 폴더 UTF-8 로거 · 링버퍼 · 리포트 저장)"]
        TERM["core/term\n(Linux Termios / Win32 Console Raw 입력 드라이버)"]
    end

    CLI --> JOB
    CLI --> TUI
    TUI --> MODEL
    TUI --> TERM
    TUI --> CTRL
    TUI --> LOG
    TUI --> SYS

    JOB --> SCAN
    JOB --> CLONE
    JOB --> VER
    JOB --> MODEL
    JOB --> CP
    JOB --> CTRL
    JOB --> LOG
    JOB --> SYS

    SCAN --> MODEL
    SCAN --> SYS
    SCAN --> CTRL
    SCAN --> LOG

    CLONE --> MODEL
    CLONE --> IO
    CLONE --> CP
    CLONE --> CTRL
    CLONE --> LOG
    CLONE --> SYS

    VER --> MODEL
    VER --> SCAN
    VER --> IO
    VER --> CTRL
    VER --> LOG
    VER --> SYS
```

### 계층별 책임 경계

#### 1) Core 계층 (`internal/core/*`) — 도메인 정책 없는 저수준 인프라
| 패키지 | 주요 파일 | 책임 및 제공 기능 |
|---|---|---|
| `internal/core/sysinfo` | `sysinfo.go`, `sysinfo_linux.go`, `sysinfo_windows.go`, `sysinfo_other.go` | OS별 드라이브/마운트 조회, 여유 용량(`Statfs`/`GetDiskFreeSpaceExW`), Windows `\\?\` 긴 경로 변환, 디렉터리 `fsync`, PID 기반 잠금 파일(`AcquireLock`), `ENOSPC`/일시 오류 분류, 바이트·속도 포맷터 |
| `internal/core/ioops` | `ioops.go` | 타임아웃 워치독 기반 읽기/쓰기/`fsync`, 1 MiB 꼬리 블록 대조(`VerifyBlockMatch`), 단일/병렬 파일 SHA-256 해싱(`HashPairParallel`), 원자적 파일 교체(`AtomicReplaceFile`) 및 JSON 기록(`AtomicWriteJSON`), 심볼릭 링크 복제 |
| `internal/core/checkpoint` | `checkpoint.go` | `<대상>/.diskclone_state/` 내 `manifest.jsonl` WAL(불완전 끝줄 자동 무시) 및 `inprogress.json`·`job_state.json` 원자적 영속화 |
| `internal/core/controller` | `controller.go` | `Stop()` / `Start()` / `Toggle()` / `WaitIfPaused(ctx)` 채널 브로드캐스트 게이트 및 누적 일시정지 시간 계산 |
| `internal/core/logger` | `logger.go` | 대상 폴더 `diskclone.log` 쓰레드 안전 기록(경고/오류/상태 즉시 `fsync`), TUI용 메모리 링버퍼, `diskclone_report.txt` 원자적 저장 |
| `internal/core/term` | `term.go`, `term_linux.go`, `term_windows.go`, `term_other.go` | TTY 감지, Windows 10/11 VT100 활성화, 엔터 없는 단일 키 입력(`termios` / `ReadConsoleInputW`) 스트리밍 |

#### 2) Business Logic 계층 (`internal/biz/*`) — 도메인 규칙 및 워크플로 오케스트레이션
| 패키지 | 주요 파일 | 책임 및 도메인 정책 |
|---|---|---|
| `internal/biz/model` | `types.go`, `stats.go` | `Config`, `ScanPlan`, `CloneResult`, `VerifyReport`, `JobOutcome` 도메인 엔티티, 5초 이동평균 속도 및 일시정지 제외 ETA 산출(`StatsTracker`) |
| `internal/biz/scanner` | `scanner.go` | 경로 유효성/무한재귀 차단(`ValidatePaths`), OS 보호 파일 및 사용자 제외 패턴 정책, 심볼릭 링크 비추적·특수파일(FIFO/소켓/장치) 제외, 이어쓰기 반영 잔여 필요 공간 사전 점검 |
| `internal/biz/cloner` | `cloner.go` | 파일 단위 건너뛰기 정책(WAL + FAT32 2초 mtime 허용오차), **2단계 바이트 이어쓰기 복구 정책**(Tier 1: `inprogress.json` 꼬리 해시 검증, Tier 2: 강제종료 `.part` 안전 경계 롤백), 지수 백오프 재시도(0.5s→8s), `ENOSPC` 자동 일시정지 정책, 하위→상위 디렉터리 권한 복원 |
| `internal/biz/verifier` | `verifier.go` | 4-Way 비교(누락, 추가 파일, 유형/링크, 크기) + 100% SHA-256 해시 대조 정책, 한국어 판정 메시지 및 상세 리포트 생성 |
| `internal/biz/job` | `service.go` | `Prepare()` → `Execute(ctx)` 전체 작업 수명주기 오케스트레이션 및 종료 코드(`0`/`1`/`2`/`130`) 판정 |

#### 3) Presentation & Entrypoint 계층 (`internal/ui/tui`, `cmd/diskclone`)
| 패키지 | 주요 파일 | 책임 |
|---|---|---|
| `internal/ui/tui` | `tui.go` | 대화형 드라이브/폴더 선택기(`PromptPaths`), 200ms 갱신 ANSI 대시보드(`Dashboard`), 키 이벤트를 `controller`에 전달 |
| `cmd/diskclone` | `main.go` | CLI 플래그 파싱, OS 종료 시그널(`SIGINT`/`SIGTERM`) 처리, `job.Prepare` / `session.Execute` 호출 및 최종 결과 출력 |

---

## 3. 데이터 안전 및 I/O 장애 예방 메커니즘

1. **HDD 순차 I/O 최적화**: 기본 4 MiB 청크 단위 순차 읽기/쓰기로 기계식 HDD 헤드 스래싱(Thrashing)을 방지하고, 검증 단계에서는 소스 HDD와 대상 HDD를 병렬 2스트림으로 읽어 처리량을 극대화합니다.
2. **원자적 파일 반영 파이프라인**: `파일.diskclone.part` 기록 → 주기적 `fsync`(16 MiB) + `inprogress.json` 원자적 갱신 → 완료 시 최종 `fsync` → `os.Rename` → 상위 디렉터리 `fsync` → `manifest.jsonl` WAL 기록.
3. **배드섹터/장치 지연 방어**: 모든 저수준 I/O에 30초 워치독 타임아웃을 적용하고, 일시 오류 발생 시 파일 핸들을 닫고 재오픈한 뒤 지수 백오프로 최대 5회 재시도합니다.
4. **디스크 용량 부족(`ENOSPC`) 무중단 대응**: 복사 중 대상 디스크가 가득 차면 작업이 깨지지 않고 즉시 체크포인트 저장 후 `STOPPED` 상태로 전환하여, 사용자가 용량을 확보하고 `[S]` 키로 재개할 수 있습니다.

---

## 4. 빌드 및 배포 파이프라인

- **빌드 스크립트**: `build.sh` (`CGO_ENABLED=0`, `-trimpath`, `-ldflags="-s -w"`)
- **산출물 (`dist/`)**:
  - `diskclone-windows-amd64.exe` + `run_diskclone.bat` → `diskclone-v1.0.0-windows-amd64.zip`
  - `diskclone-linux-amd64` / `diskclone-linux-arm64` + `run_diskclone.sh` → `diskclone-v1.0.0-linux-amd64.tar.gz`
  - `diskclone-darwin-arm64`
  - `SHA256SUMS.txt` (배포 바이너리 무결성 해시 목록)
