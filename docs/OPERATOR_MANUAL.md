# DISKCLONE 운영자 매뉴얼 (Operator Manual)

> **대상 독자**: 로컬 배포·빌드, 정기 백업 자동화, 모니터링 및 장애 복구를 담당하는 시스템 운영자·개발자  
> **문서 버전**: `v1.3.0`  
> **관련 문서**: [최종 산출물 보고서](FINAL_DELIVERABLE.md) · [사용자 매뉴얼](USER_MANUAL.md) · [기술 스택](TECH_STACK.md)

---

## 1. 배포 방식별 사전 요구사항

| 배포 방식 | 필수 설치 항목 | 비고 |
|---|---|---|
| **A. 실행파일 패키지 배포 (`dist/`)** | **없음 (0개)** | Go 런타임·외부 DLL 불필요, 압축 해제 즉시 실행 |
| **B. 개발 소스 로컬 빌드 배포 (`release/`)** | **Go 1.24 이상** | `go.mod` 외부 패키지 0개 — **오프라인/폐쇄망 빌드 100% 가능** |
| **선택 도구 (패키징/레이스 테스트)** | `gcc`(Linux `-race`), `tar`, `sha256sum`, `python3`(Win `.zip` 생성) | Linux 크로스 패키징(`build.sh`) 시 사용 |

---

## 2. 로컬 배포 및 설치 스크립트 절차

소스 압축 파일(`diskclone-v1.3.0-source.zip` 또는 `.tar.gz`)을 대상 머신에 압축 해제한 뒤 OS별 설치 스크립트를 실행합니다.

### 2.1 Linux / macOS 로컬 설치 및 빌드
```bash
tar -xzf diskclone-v1.3.0-source.tar.gz
cd diskclone

# 1) 사전 환경 점검 + 전체 테스트 + 크로스 플랫폼 빌드
chmod +x scripts/setup_local_linux.sh
./scripts/setup_local_linux.sh

# 2) Go 1.24 미설치 Linux 서버에서 Go 자동 설치 포함
./scripts/setup_local_linux.sh --install-go

# 3) /usr/local/bin/diskclone 전역 명령 등록 포함
./scripts/setup_local_linux.sh --install-bin
```

### 2.2 Windows 로컬 설치 및 빌드
1. `diskclone-v1.3.0-source.zip` 압축 해제
2. PowerShell(또는 `scripts\setup_local_windows.bat` 더블클릭) 실행:
   ```powershell
   # 기본 점검 + 테스트 + dist\diskclone-windows-amd64.exe 빌드
   powershell -ExecutionPolicy Bypass -File .\scripts\setup_local_windows.ps1

   # Go 미설치 환경에서 winget 자동 설치 + 사용자 PATH 등록 포함
   powershell -ExecutionPolicy Bypass -File .\scripts\setup_local_windows.ps1 -InstallGo -AddToPath
   ```

### 2.3 오프라인/폐쇄망 배포 검증 체크리스트
1. `SHA256SUMS.txt` 무결성 대조:
   ```bash
   # Linux
   cd dist && sha256sum -c SHA256SUMS.txt
   ```
   ```powershell
   # Windows PowerShell
   Get-FileHash .\dist\diskclone-windows-amd64.exe -Algorithm SHA256
   ```
2. 버전 및 드라이브 인식 확인:
   ```bash
   ./dist/run_diskclone.sh --version
   ./dist/run_diskclone.sh --list-drives
   ```

---

## 3. 자동화 및 정기 스케줄링 운영 (`--no-tui` + 종료 코드)

무인 서버 백업이나 야간 스케줄 작업에서는 **`--no-tui`** 옵션과 **`--config jobs.json`**을 조합해 종료 코드로 결과를 모니터링합니다.

### 3.1 표준 종료 코드 규약
| 종료 코드 | 상태 | 운영 조치 |
|---|---|---|
| **`0`** | 정상 완료 (SHA-256 100% 일치) | 정상 처리 완료 |
| **`1`** | 치명적 오류 (경로 오류, 공간 부족, JSON 문법, 잠금 충돌) | 즉시 알람 발송 및 원인 점검 |
| **`2`** | 이상 발견 (복제 실패 파일 또는 SHA-256/누락/크기/추가 불일치) | 리포트(`diskclone_report.txt` / `diskclone_batch_report.txt`) 확인 후 재복제 |
| **`130`** | 시그널 중단 (`SIGINT`/`SIGTERM`/`Q`) | 체크포인트·스캔 캐시 저장됨 — 다음 주기 자동 이어쓰기 |

### 3.2 Linux `cron` 야간 다중 백업 예시
`/etc/cron.d/diskclone-backup`:
```cron
# 매일 새벽 02:00 JSON 다중 백업 실행 및 로그 기록
0 2 * * * root /opt/diskclone/run_backup.sh >> /var/log/diskclone_cron.log 2>&1
```
`/opt/diskclone/run_backup.sh`:
```bash
#!/usr/bin/env bash
set -u
/usr/local/bin/diskclone --config /opt/diskclone/jobs.json --no-tui --retries 8 --io-timeout 45
RC=$?
case "$RC" in
  0)   echo "[$(date '+%F %T')] OK: 모든 백업 및 SHA-256 검증 통과" ;;
  2)   echo "[$(date '+%F %T')] WARN: 검증 이상 감지 (/opt/diskclone/diskclone_batch_report.txt 확인)" >&2 ;;
  130) echo "[$(date '+%F %T')] INFO: 안전 중단됨 (체크포인트 보존)" ;;
  *)   echo "[$(date '+%F %T')] ERROR: 치명적 오류 (RC=$RC)" >&2 ;;
esac
exit "$RC"
```

### 3.3 Windows 작업 스케줄러 (Task Scheduler) 등록 예시
- **프로그램/스크립트**: `C:\Tools\diskclone\diskclone-windows-amd64.exe`
- **인수 추가**: `--config "C:\Tools\diskclone\jobs.json" --no-tui`
- **시작 위치**: `C:\Tools\diskclone`
- **권한**: "가장 높은 수준의 권한으로 실행" 체크(읽기 권한 제한 폴더 접근 시 유용)

---

## 4. 내부 상태 파일 및 로그 구조

| 파일 경로 | 형식 | 용도 및 운영 관리 주의사항 |
|---|---|---|
| `<dst>/diskclone.log` | UTF-8 텍스트 (Append) | 세션별 전체 타임스탬프 로그. 장기 운영 시 주기적 아카이빙 권장 |
| `<dst>/diskclone_report.txt` | UTF-8 텍스트 (Atomic) | 최근 단일 작업의 복제·SHA-256 검증 최종 리포트 |
| `<config_dir>/diskclone_batch_report.txt` | UTF-8 텍스트 (Atomic) | `--config` 실행 시 모든 작업의 통합 결과 리포트 |
| `<dst>/.diskclone_state/manifest.jsonl` | JSON Lines (WAL) | 완료 파일 기록(배치 200건/2초 `fsync`). 불완전 끝줄 자동 무시 |
| `<dst>/.diskclone_state/inprogress.json` | Atomic JSON | 대용량 파일(≥16 MiB) 바이트 오프셋 + 꼬리 1 MiB SHA-256 |
| `<dst>/.diskclone_state/job_state.json` | Atomic JSON | 작업 상태(`CLONING` / `INTERRUPTED` / `DONE` / `COMPLETED_WITH_ERRORS`) |
| `<dst>/.diskclone_state/scan_plan.json.gz` | Gzip JSON | 스캔 결과 캐시. 중단 재실행 시 자동 로드, `DONE` 이후 다음 백업 시 자동 갱신 |
| `<dst>/.diskclone_state/diskclone.lock` | 텍스트 (`pid`, `time`) | 중복 실행 방지 잠금. 죽은 PID는 자동 회수, 수동 해제는 `--force-unlock` |

> 위 파일 및 폴더는 `core/sysinfo.IsInternalMeta()`에 의해 비교 검증 시 자동으로 제외됩니다.

---

## 5. 워크로드별 성능 및 I/O 튜닝 가이드

| 시나리오 | 권장 옵션 | 설명 |
|---|---|---|
| **일반 HDD-to-HDD 대용량** | 기본값 (`--chunk-mb 4 --sync-mb 16`) | 4 MiB 순차 버퍼 + 소용량 WAL 배치 플러시 최적화 |
| **노후 HDD / 배드섹터 의심 디스크 구출** | `--io-timeout 60 --retries 10` | 응답 지연 허용 시간 확대 및 핸들 재연결 재시도 강화 |
| **초대용량 단일 파일(VM·DB 덤프 수백 GB)** | `--chunk-mb 8 --sync-mb 32` | 체크포인트 `fsync` 빈도를 줄여 순차 처리량 극대화 |
| **SSD-to-SSD 초고속 마이그레이션** | `--chunk-mb 16 --sync-mb 64` | 고속 NVMe/SSD 대역폭 활용 |
| **복사 우선 완료 후 야간 검증 분리** | 1차 `--skip-verify` → 2차 `--verify-only` | 업무 시간 내 복사 완료 후 유휴 시간에 SHA-256 전수 검증 |

---

## 6. 장애 대응 플레이북 (Incident Playbooks)

### 6.1 잠금 파일 충돌 (`diskclone.lock`)
- **증상**: `이미 다른 복제 작업이 대상 폴더에서 실행 중이거나 잠금 파일이 남아 있습니다.`
- **조치**:
  1. 실제 실행 중인 `diskclone` 프로세스 확인 (`ps aux | grep diskclone` 또는 Windows 작업 관리자).
  2. 프로세스가 없다면 `--force-unlock` 옵션을 붙여 재실행.

### 6.2 복사 중 대상 디스크 공간 부족 (`ENOSPC`)
- **증상**: 로그에 `대상 디스크 여유 공간 부족: 자동 일시정지됩니다` 기록 후 `STOPPED` 상태 전환.
- **조치**:
  1. 프로그램을 끄지 말고 대상 디스크의 불필요한 데이터 정리.
  2. 공간 확보 후 **`S`** 키를 눌러 즉시 이어서 복제 (무인 실행 중이면 `Q` 종료 후 공간 확보하여 재실행).

### 6.3 검증 단계에서 SHA-256 해시 불일치 발생 (종료 코드 `2`)
- **증상**: `[검증 이상] [해시불일치(SHA256)] <파일경로>`
- **원인 후보**: 복사 도중 원본 파일이 다른 앱에 의해 수정됨, HDD 배드섹터/SATA 케이블 불량, RAM 오류.
- **조치**:
  1. `diskclone_report.txt`에서 불일치 파일 목록 확인.
  2. 원본 파일이 사용 중인지 확인 후 대상의 손상된 파일만 삭제하고 동일 명령으로 재실행(해당 파일만 자동 재복사 및 재검증).
  3. 반복 발생 시 `SMART` 상태(`smartctl -a` / CrystalDiskInfo) 및 SATA/USB 케이블 교체 점검.

### 6.4 스캔 캐시가 최신 원본과 다를 때
- **조치**: `--rescan` 옵션을 지정해 `scan_plan.json.gz`를 강제 재생성.
- **완전 초기화 필요 시**: `<dst>/.diskclone_state/` 폴더를 삭제 후 재실행(기존 복사된 정상 파일은 크기·수정시각 대조로 여전히 건너뜀).

---

## 7. JSON 설정 스키마 레퍼런스 (`jobs.json`)

```json
{
  "defaults": {
    "verify_only": false,
    "skip_verify": false,
    "rescan": false,
    "reuse_scan": false,
    "chunk_mb": 4,
    "sync_mb": 16,
    "retries": 5,
    "io_timeout_sec": 30,
    "continue_on_error": true,
    "include_system": false,
    "exclude": ["*.tmp", "node_modules"],
    "force_unlock": false,
    "skip_space_check": false
  },
  "jobs": [
    {
      "name": "작업 표시 이름 (생략 시 작업 #N)",
      "src": "필수: 원본 경로",
      "dst": "필수: 대상 경로",
      "enabled": true
    }
  ]
}
```
- **옵션 적용 우선순위**: 기본값 < `defaults` < `jobs[i]` 개별 설정 < **명령줄 명시 CLI 플래그** (예: `--config jobs.json --verify-only` 실행 시 모든 작업에 `--verify-only` 일괄 적용).
