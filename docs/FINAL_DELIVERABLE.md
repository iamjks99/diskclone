# DISKCLONE 최종 산출물 보고서 (Final Deliverable)

> **프로젝트명**: DISKCLONE — HDD-to-HDD 정밀 복제 및 SHA-256 검증 프로그램  
> **최종 버전**: `v1.3.0`  
> **작성일**: 2026-12-30  
> **지원 플랫폼**: Windows (`amd64`), Linux (`amd64`, `arm64`), macOS (`arm64`)  
> **문서 구성**: 최종 산출물 보고서(`FINAL_DELIVERABLE`), 사용자 매뉴얼(`USER_MANUAL`), 운영자 매뉴얼(`OPERATOR_MANUAL`), 기술 스택 문서(`TECH_STACK`) — 각 Markdown(`.md`) 및 오프라인 HTML(`.html`) 제공

---

## 1. 개발 정의 (Project Definition)

**DISKCLONE**은 기계식 하드디스크(HDD) 간 대용량 데이터 마이그레이션 및 다중 폴더 백업을 안전하게 수행하기 위해 개발된 **크로스 플랫폼 단독 실행형(Zero-Dependency) 디스크·폴더 복제 및 무결성 검증 솔루션**입니다.

단순 파일 복사를 넘어, **실시간 진행률 시각화**, **실행 중 STOP/START 일시정지·재개**, **정전·강제 종료 시 바이트 단위 이어쓰기 및 스캔 캐시 재사용**, **대상 폴더 실시간 로깅**, **복사 완료 후 100% SHA-256 전수 정밀 검증**, **JSON 기반 다중 폴더 일괄 백업**까지 단일 실행파일(~2.9 MB)로 제공합니다.

---

## 2. 개발 배경 (Background)

실제 운영 및 개인 환경에서 수백 GB ~ 수 TB 규모(수십만~백만 개 파일)의 HDD 데이터를 다른 HDD로 복제할 때, 기존 OS 기본 복사(Windows 탐색기 Copy & Paste)나 단순 스크립트에는 다음과 같은 치명적인 한계가 존재합니다.

1. **중단 복구 불가**: 수 시간 복사 중 정전·케이블 분리·재부팅이 발생하면 어디까지 복사되었는지 알 수 없고 처음부터 다시 시작해야 함.
2. **침묵 손상(Silent Corruption) 미탐지**: 노후 HDD의 배드섹터, USB 컨트롤러 오류, 메모리 비트 반전 등으로 파일이 1바이트 손상되어도 단순 복사는 오류 없이 통과함.
3. **오류 내역 추적 불가**: 접근 거부·잠긴 파일·260자 초과 긴 경로(`MAX_PATH`) 오류 발생 시 전체 복사가 중단되거나 누락 파일 목록이 남지 않음.
4. **기계식 HDD 대량 소용량 파일 병목**: 30만 개 폴더·100만 개 소용량 파일 환경에서 사전 폴더 일괄 생성이나 파일당 무분별한 `fsync`/메타데이터 재조회는 수 시간의 정체를 유발함.
5. **실행 제어 및 다중 폴더 자동화 부족**: 작업 중 일시정지(STOP) 후 재개(START)하거나 여러 소스/대상 폴더를 설정 파일로 일괄 관리·리포트화하기 어려움.

---

## 3. 개발 목적 및 핵심 목표 (Objectives)

| 목표 영역 | 세부 달성 목표 |
|---|---|
| **데이터 무결성** | 복사 완료 후 소스와 대상을 독립적으로 병렬 읽어 파일 수·구조·크기·심볼릭 링크·**SHA-256 해시 100% 대조** 및 이상 유무 명확 판정 |
| **장애 복구 내성** | 완료 파일 WAL(`manifest.jsonl`), 대용량 파일 바이트 체크포인트(`inprogress.json` + 1 MiB 꼬리 검증), **스캔 캐시(`scan_plan.json.gz`)**로 중단 시 1~2초 내 이어쓰기 재개 |
| **I/O 오류 예방** | 30초 I/O 타임아웃 워치독, 지수 백오프 5회 재시도, `ENOSPC`(디스크 공간 부족) 자동 STOP 일시정지, `\\?\` 긴 경로, 경로 무한재귀 차단, PID 잠금, FIFO/시스템 폴더 제외 |
| **사용자 제어 편의** | 드라이브 자동 탐색 대화형 모드, 실시간 진행률·속도·ETA 대시보드, 키보드 `S`/`Space` STOP↔START 전환, JSON 다중 폴더 일괄 실행(`--config`) |
| **유지보수성 및 배포성** | **Core / Business / UI 3계층 단방향 분리**(역방향 의존 0건), 외부 의존성 0개, Windows `.exe` / Linux / macOS 단독 실행파일 및 로컬 설치 스크립트 제공 |

---

## 4. 요구사항 추적 매트릭스 및 버전 이력

### 4.1 요구사항 충족 현황
| No | 요구사항 | 구현 모듈 및 방식 | 상태 |
|---|---|---|---|
| 1 | HDD-to-HDD 및 소스/대상 폴더·드라이브 지정 | `core/sysinfo`(Win32/Linux 드라이브 탐색), `ui/tui.PromptPaths`, `--src`/`--dst` | 완료 |
| 2 | 복제 진행률 표기 | `biz/model.StatsTracker`(5초 이동평균 속도·ETA), `ui/tui.Dashboard`(전체/개별 진행률 바) | 완료 |
| 3 | 복제 중 STOP → START 제어 | `core/controller`(채널 게이트), `core/term`(Win32/Termios Raw 키 입력: `S`/`Space`/`P`/`R`) | 완료 |
| 4 | 로그 기록을 대상 폴더에 저장 | `core/logger` → `<대상>/diskclone.log` 실시간 동기화 + `<대상>/diskclone_report.txt` | 완료 |
| 5 | 갑작스러운 중단 시 중단된 곳부터 이어쓰기 | `core/checkpoint`(WAL + Atomic JSON) + `biz/cloner`(2단계 바이트 복구 + 1 MiB 꼬리 SHA-256 대조) | 완료 |
| 6 | 복사 후 소스·대상 비교 및 이상 유무 메시지 | `biz/verifier`(4-Way + 병렬 SHA-256 전수 검증), 종료 코드(`0`=정상, `2`=이상 발견) | 완료 |
| 7 | I/O 관련 오류 철저 예방 | `core/ioops`(30초 워치독, 원자적 교체), `biz/scanner`(무한재귀/FIFO/`found.NNN` 차단), `biz/cloner`(재시도·`ENOSPC` 자동 STOP) | 완료 |
| 8 | 배포 가능한 실행파일·쉘 수준 산출물 | `build.sh`, `dist/`(Windows `.exe`/`.bat`/`.zip`, Linux/macOS 바이너리/`.sh`/`.tar.gz`), `SHA256SUMS.txt` | 완료 |
| 9 | 코어/비즈니스 로직 분리 및 문서화 | `internal/core/*` vs `internal/biz/*` vs `internal/ui/*` 3계층 분리, MD/HTML 문서 | 완료 |
| 10 | 대량 폴더·파일 HDD 최적화 및 스캔 캐시 | 온디맨드 폴더 생성, 4 MiB 단일 버퍼 재사용, WAL 배치 플러시, `de.Info()` 캐시, `scan_plan.json.gz` 자동 재사용 | 완료 |
| 11 | JSON 다중 소스/대상 폴더 지정 | `biz/model/batch.go`, `biz/job/batch.go` (`--config jobs.json`, `--init-config`, 통합 리포트) | 완료 |

### 4.2 버전 진화 이력
- **`v1.0.0`**: 초기 HDD 복제·STOP/START·바이트 이어쓰기·SHA-256 검증·크로스 플랫폼 빌드 구현
- **`v1.0.x` (리팩토링)**: `internal/core/*`, `internal/biz/*`, `internal/ui/*` 3계층 아키텍처 분리 및 기술 스택/사용 가이드 문서화
- **`v1.1.0`**: 실전 258GB(95만 파일·30만 폴더) HDD 프로파일링 반영 — 온디맨드 폴더 생성, 4 MiB 버퍼 재사용, 소용량 파일 WAL 배치 플러시, Windows `de.Info()` 0-syscall 스캔, `found.000`~`999` 제외
- **`v1.2.0`**: gzip 압축 스캔 결과 캐시(`scan_plan.json.gz`) 자동 재사용, `--rescan`/`--reuse-scan` 플래그, 메모리 기반 즉시 잔여 용량 점검
- **`v1.3.0`**: JSON 다중 소스/대상 폴더 일괄 실행(`--config`, `--init-config`, UTF-8 BOM 지원, `diskclone_batch_report.txt`), 로컬 배포 설치 스크립트, 최종 산출물·사용자/운영자 매뉴얼(MD·HTML) 완비

---

## 5. 프로젝트 디렉터리 구조

```text
diskclone/
├── go.mod                              # Go 1.24 모듈 정의 (외부 의존성 0개)
├── build.sh                            # 크로스 플랫폼(Win/Linux/macOS) 빌드 및 배포 패키징 스크립트
├── README.md                           # 프로젝트 요약 안내
├── cmd/
│   └── diskclone/
│       └── main.go                     # [Entrypoint 계층] CLI 플래그 파싱, 시그널 처리, 단일/JSON 배치 진입
├── internal/
│   ├── core/                           # [Core 계층] 도메인 정책 없는 저수준 OS/I/O 인프라 (역방향 의존 0건)
│   │   ├── sysinfo/
│   │   │   ├── sysinfo.go              # 공통 메타/오류 분류, PID 잠금 파일(LockFile), 단위 포맷터
│   │   │   ├── sysinfo_linux.go        # Linux /proc/mounts, syscall.Statfs, SyncDir, Kill(0)
│   │   │   ├── sysinfo_windows.go      # Win32 kernel32.dll 드라이브/여유공간, \\?\ 긴 경로, OpenProcess
│   │   │   ├── sysinfo_other.go        # macOS/BSD 폴백 구현
│   │   │   └── sysinfo_test.go         # 코어 메타·잠금 단위 테스트
│   │   ├── ioops/
│   │   │   └── ioops.go                # 30초 타임아웃 I/O, 병렬 SHA-256 해싱, 1 MiB 꼬리 대조, 원자적 교체/JSON 쓰기
│   │   ├── checkpoint/
│   │   │   └── checkpoint.go           # manifest.jsonl 배치 WAL, inprogress/job_state JSON, scan_plan.json.gz
│   │   ├── controller/
│   │   │   └── controller.go           # 채널 브로드캐스트 STOP/START 일시정지 게이트 및 누적 정지 시간
│   │   ├── logger/
│   │   │   └── logger.go               # 대상 폴더 diskclone.log 실시간 로거, 링버퍼, 리포트 원자적 저장
│   │   └── term/
│   │       ├── term.go                 # 키보드 이벤트 매핑
│   │       ├── term_linux.go           # Linux Termios Raw 단일 키 입력
│   │       ├── term_windows.go         # Win32 Console VT100 활성화 및 ReadConsoleInputW Raw 입력
│   │       └── term_other.go           # 기타 Unix 폴백
│   ├── biz/                            # [Business Logic 계층] 도메인 모델·정책·워크플로 오케스트레이션
│   │   ├── model/
│   │   │   ├── types.go                # Config, FileEntry, ScanPlan, CloneResult, VerifyReport, JobOutcome
│   │   │   ├── stats.go                # 5초 이동평균 속도, ETA, 세부 작업 상태, 배치 라벨 트래커
│   │   │   └── batch.go                # JSON 다중 작업 스키마, UTF-8 BOM 파서, 우선순위 병합, 통합 리포트
│   │   ├── scanner/
│   │   │   ├── scanner.go              # 경로 안전성/무한재귀 차단, 제외 정책, de.Info() 스캔, RAM 용량 점검
│   │   │   └── scanner_test.go         # 경로 안전성·제외 정책 단위 테스트
│   │   ├── cloner/
│   │   │   └── cloner.go               # 온디맨드 폴더 생성, 파일 건너뛰기, 2단계 바이트 이어쓰기, 재시도/ENOSPC 정책
│   │   ├── verifier/
│   │   │   └── verifier.go             # 4-Way 비교 + 병렬 SHA-256 검증 규칙 및 한국어 판정
│   │   └── job/
│   │       ├── service.go              # 단일 작업 오케스트레이터 (Prepare → Scan/Cache → Clone → Verify → Report)
│   │       ├── batch.go                # 다중 JSON 작업 순차 실행기 (ExecuteBatch) 및 통합 리포트 생성
│   │       ├── service_test.go         # 통합 테스트 7종 (복제·검증·STOP/START·강제종료·비트변조·FIFO·스캔캐시)
│   │       └── batch_test.go           # JSON 배치 통합 테스트 3종 (BOM·우선순위·통합리포트·장애격리)
│   └── ui/
│       └── tui/
│           └── tui.go                  # [Presentation 계층] 대화형 드라이브 선택기 및 200ms ANSI 대시보드
├── scripts/
│   ├── run_diskclone.sh                # Linux/macOS 아키텍처 자동 감지 실행 런처
│   ├── run_diskclone.bat               # Windows UTF-8 간편 실행 배치 런처
│   ├── jobs.sample.json                # 다중 폴더 백업용 샘플 JSON 설정 파일
│   ├── setup_local_linux.sh            # Linux/macOS 로컬 배포·설치·테스트·빌드 자동화 스크립트
│   ├── setup_local_windows.ps1         # Windows PowerShell 로컬 설치·테스트·빌드 스크립트
│   └── setup_local_windows.bat         # Windows 더블클릭 설치·빌드 래퍼
├── docs/
│   ├── FINAL_DELIVERABLE.md / .html    # 최종 산출물 보고서 (Markdown / HTML)
│   ├── USER_MANUAL.md / .html          # 사용자 매뉴얼 (Markdown / HTML)
│   ├── OPERATOR_MANUAL.md / .html      # 운영자 매뉴얼 (Markdown / HTML)
│   ├── TECH_STACK.md / .html           # 기술 스택 및 아키텍처 문서 (Markdown / HTML)
│   └── USER_GUIDE.md                   # 요약 사용 가이드 (하위 호환 유지)
├── dist/                               # 빌드된 플랫폼별 실행파일 및 바이너리 배포 패키지
└── release/                            # 로컬 배포용 전체 개발 소스 압축 파일 (.zip, .tar.gz, SHA256SUMS)
```

---

## 6. 기술 스택 및 아키텍처 요약

| 분류 | 채택 기술 | 선정 배경 및 역할 |
|---|---|---|
| **언어 / 런타임** | **Go 1.24** (`CGO_ENABLED=0`) | 외부 런타임 없이 2.6~2.9 MB 단일 정적 바이너리 크로스 컴파일, Goroutine/Channel 기반 안전한 동시성 제어 |
| **외부 패키지** | **0개 (Go 표준 라이브러리 전용)** | 오프라인/폐쇄망 빌드 100% 보장, 공급망 보안 위험 제거 |
| **OS 네이티브 API** | **Linux**: `syscall.Statfs`, `/proc/mounts`, `Termios ioctl`, `fsync`<br>**Windows**: `kernel32.dll` (`GetLogicalDrives`, `GetDiskFreeSpaceExW`, `SetConsoleMode`, `ReadConsoleInputW`) | OS별 드라이브 탐색, 여유 용량 점검, `\\?\` 260자 초과 긴 경로, 엔터 없는 단일 키 제어 |
| **무결성 / 압축** | `crypto/sha256`, `compress/gzip` | 듀얼 HDD 병렬 SHA-256 해싱, 1 MiB 꼬리 블록 검증, 스캔 캐시(`scan_plan.json.gz`) 압축 저장 |
| **영속성 / 복구** | Append-Only WAL(`manifest.jsonl`), Atomic JSON(`inprogress.json`, `job_state.json`) | 임시파일→`fsync`→원자적 `rename` 패턴으로 정전·크래시 시 데이터 무손실 이어쓰기 |
| **아키텍처 원칙** | **3계층 단방향 분리 (`UI → Biz → Core`)** | `internal/core/*`는 비즈니스·UI 역방향 의존 0건으로 재사용성과 테스트 독립성 극대화 |
| **품질 검증** | `go test -v -race ./...` (14개 자동화 테스트) | 데이터 레이스 검출기 기반 동시성·장애복구·비트변조·특수파일·배치 검증 |

---

## 7. 테스트 및 품질 검증 결과

모든 핵심 기능과 장애 시나리오를 `go test -v -race ./...`로 검증하여 **14개 테스트 전원 통과 (데이터 레이스 0건)**를 확인했습니다.

| 패키지 | 테스트 항목 | 검증 내용 | 결과 |
|---|---|---|---|
| `core/sysinfo` | `TestIsInternalMeta`, `TestLockFileAcquireRelease` | 내부 메타 필터링, 동시 실행 잠금 획득·충돌 차단·해제 | PASS |
| `biz/scanner` | `TestValidatePathsSafety`, `TestExclusionPolicy` | 동일경로/하위폴더 무한재귀 차단, `$RECYCLE.BIN`·`found.000`·패턴 제외 | PASS |
| `biz/job` | `TestEndToEndJobCloneAndSHA256Verify` | 중첩 폴더·바이너리·0바이트·읽기전용 폴더·심볼릭 링크 복제 및 SHA-256 100% 일치 | PASS |
| `biz/job` | `TestStopStartPauseAndResume` | 복제 중 STOP 정지(진행 중단 확인) → START 재개 후 무결성 일치 | PASS |
| `biz/job` | `TestSuddenInterruptionAndByteLevelResume` | 강제종료 `.part` 끝부분 손상 + 잘린 WAL 복구 → 안전 경계 바이트 이어쓰기 | PASS |
| `biz/job` | `TestVerificationDetectsAllDiscrepancies` | 누락·크기불일치·**1비트 변조(SHA-256)**·추가파일 4종 탐지 및 종료코드 `2` | PASS |
| `biz/job` | `TestSkipsSpecialFIFOWithoutHanging` | POSIX FIFO 특수파일 무한대기 없이 자동 제외 | PASS |
| `biz/job` | `TestManySmallFilesAndEmptyDirs` | 500개 소용량 파일·50개 중첩 폴더·20개 빈 폴더 온디맨드 생성 및 100% 검증 | PASS |
| `biz/job` | `TestScanPlanCacheReuseAndForceRescan` | 중단 시 스캔 캐시 자동 재사용, 완료 후 자동 재스캔, `--rescan`/`--reuse-scan` | PASS |
| `biz/job` | `TestBatchConfigUTF8BOMAndOverrides` | Windows 메모장 UTF-8 BOM 파싱, `defaults`+작업별 병합, CLI 오버라이드 | PASS |
| `biz/job` | `TestExecuteBatchMultiFolderAndConsolidatedReport` | 다중 폴더 순차 복제·제외 패턴·비활성 건너뛰기·`diskclone_batch_report.txt` 생성 | PASS |
| `biz/job` | `TestExecuteBatchContinuesAfterSingleJobFailure` | 개별 작업 실패 시 나머지 작업 정상 수행 및 통합 종료코드 반환 | PASS |

---

## 8. 최종 배포 산출물 목록

| 구분 | 경로 | 설명 |
|---|---|---|
| **로컬 배포용 소스 압축** | `release/diskclone-v1.3.0-source.zip`<br>`release/diskclone-v1.3.0-source.tar.gz` | 전체 개발 소스, 테스트, 설치 스크립트, 모든 MD/HTML 문서 포함 |
| **로컬 환경 설치 스크립트** | `scripts/setup_local_linux.sh`<br>`scripts/setup_local_windows.ps1` / `.bat` | 사전 도구(Go 1.24+) 점검/설치, 테스트 실행, 바이너리 빌드 자동화 |
| **즉시 실행 배포 패키지** | `dist/diskclone-v1.3.0-windows-amd64.zip`<br>`dist/diskclone-v1.3.0-linux-amd64.tar.gz` | 런타임 설치 없이 복사 즉시 실행 가능한 단독 실행파일 + 런처 + 샘플 JSON + 문서 |
| **최종 산출물 보고서** | `docs/FINAL_DELIVERABLE.md` / `.html` | 프로젝트 정의·배경·목적·구조·기술 스택·테스트 결과 |
| **사용자 매뉴얼** | `docs/USER_MANUAL.md` / `.html` | 일반 사용자용 설치·실행·STOP/START·이어쓰기·JSON 다중 백업 가이드 |
| **운영자 매뉴얼** | `docs/OPERATOR_MANUAL.md` / `.html` | 운영/관리자용 빌드·배포·배치 자동화·내부 상태 파일·장애 대응 플레이북 |
| **기술 스택 문서** | `docs/TECH_STACK.md` / `.html` | 계층별 상세 기술 스택 및 아키텍처 명세 |
