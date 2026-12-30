# DISKCLONE 사용 가이드 (User Guide)

`DISKCLONE`은 HDD-to-HDD 대용량 복제 및 폴더 백업을 안전하게 수행하고, 중단 시 이어쓰기와 복사 후 100% SHA-256 정밀 검증을 제공하는 단독 실행 프로그램입니다.

---

## 1. 준비 및 설치 방법

별도 런타임(Python, Java, .NET 등) 설치가 필요 없습니다. 사용 중인 OS에 맞는 배포 파일만 원하는 위치에 복사하면 바로 실행됩니다.

| 운영체제 | 배포 패키지 | 실행 파일 / 런처 |
|---|---|---|
| **Windows (64-bit)** | `diskclone-v1.0.0-windows-amd64.zip` | `run_diskclone.bat` 또는 `diskclone-windows-amd64.exe` |
| **Linux (x86_64)** | `diskclone-v1.0.0-linux-amd64.tar.gz` | `./run_diskclone.sh` 또는 `./diskclone-linux-amd64` |
| **Linux (ARM64)** | `diskclone-linux-arm64` | `./run_diskclone.sh` 또는 `./diskclone-linux-arm64` |
| **macOS (Apple Silicon)** | `diskclone-darwin-arm64` | `./run_diskclone.sh` 또는 `./diskclone-darwin-arm64` |

> **Linux/macOS 최초 실행 권한 부여**:
> ```bash
> chmod +x run_diskclone.sh diskclone-linux-amd64
> ```

---

## 2. 기본 사용 예시

### 예시 1) 대화형 모드 — 드라이브 목록에서 번호로 선택 (가장 쉬움)

인자 없이 실행하면 현재 연결된 드라이브/볼륨 목록을 자동으로 보여줍니다.

- **Windows**: `run_diskclone.bat` 더블클릭 (또는 CMD에서 `diskclone-windows-amd64.exe`)
- **Linux/macOS**:
  ```bash
  ./run_diskclone.sh
  ```

**실행 화면 예시:**
```text
======================================================================
        DISKCLONE — HDD/폴더 정밀 복제 및 SHA-256 검증 프로그램
======================================================================

[감지된 드라이브 / 볼륨 목록]
  [1] C:\                (OS, NTFS)        전체: 476.00 GB  | 여유: 120.50 GB
  [2] D:\                (DATA_HDD, NTFS)  전체: 3.64 TB    | 여유: 1.12 TB
  [3] E:\                (NEW_HDD, NTFS)   전체: 3.64 TB    | 여유: 3.63 TB

번호를 입력하거나 폴더/드라이브 경로를 직접 입력하세요 (예: D:\ 또는 /mnt/hdd1/data).

소스(원본) 폴더 또는 드라이브: 2
  -> 선택됨: D:\

대상(복사본) 폴더 또는 드라이브: 3
  -> 선택됨: E:\
```

---

### 예시 2) HDD 전체 복제 (명령줄 직접 지정)

- **Windows (`D:` 드라이브 전체 → `E:\HDD_Backup` 폴더로 복제)**
  ```cmd
  diskclone-windows-amd64.exe --src "D:\" --dst "E:\HDD_Backup"
  ```
- **Linux (`/mnt/old_hdd` → `/mnt/new_hdd` 복제)**
  ```bash
  ./diskclone-linux-amd64 --src /mnt/old_hdd --dst /mnt/new_hdd
  ```

---

### 예시 3) 특정 폴더 복제 + 불필요한 임시/캐시 파일 제외

`--exclude` 옵션에 쉼표(`,`)로 제외할 패턴을 지정할 수 있습니다.

```bash
./diskclone-linux-amd64 \
  --src /mnt/hdd1/projects \
  --dst /mnt/hdd2/projects_backup \
  --exclude "*.tmp,*.bak,node_modules,.cache"
```

```cmd
diskclone-windows-amd64.exe --src "D:\Work" --dst "E:\Backup\Work" --exclude "*.tmp,*.log,node_modules"
```

---

### 예시 4) JSON 설정 파일로 여러 소스/대상 폴더 한 번에 복제 (`--config`)

여러 폴더 쌍을 한 번에 순차 복제·검증하고 통합 리포트(`diskclone_batch_report.txt`)를 받을 수 있습니다.

1. **샘플 설정 파일 생성** (Windows 메모장으로 열어도 UTF-8 BOM 자동 지원):
   ```cmd
   diskclone-windows-amd64.exe --init-config jobs.json
   ```
2. **`jobs.json` 편집 예시** *(Windows 경로의 `\`는 JSON 문법상 `\\`로 2번 입력합니다)*:
   ```json
   {
     "defaults": {
       "exclude": ["*.tmp", "node_modules"],
       "skip_verify": false,
       "retries": 5
     },
     "jobs": [
       {
         "name": "사진 백업",
         "src": "D:\\Photos",
         "dst": "E:\\Backup\\Photos",
         "enabled": true
       },
       {
         "name": "개인자료 백업",
         "src": "D:\\My Document\\개인자료",
         "dst": "E:\\Backup\\My Document\\개인자료",
         "exclude": ["*.bak"],
         "enabled": true
       },
       {
         "name": "임시 제외 예시",
         "src": "D:\\Temp",
         "dst": "E:\\Backup\\Temp",
         "enabled": false
       }
     ]
   }
   ```
3. **일괄 실행**:
   ```cmd
   diskclone-windows-amd64.exe --config jobs.json
   ```
   - `jobs.json`에 등록된 모든 작업을 **검증만 일괄 실행**하고 싶을 때:
     ```cmd
     diskclone-windows-amd64.exe --config jobs.json --verify-only
     ```

---

### 예시 5) 연결된 드라이브 및 여유 공간만 미리 조회

```bash
./run_diskclone.sh --list-drives
```

---

## 3. 실행 중 STOP ↔ START 일시정지 및 재개

복제 또는 SHA-256 검증이 진행 중일 때 키보드로 즉시 일시정지(STOP)하고 다시 시작(START)할 수 있습니다.

| 단축키 | 동작 |
|---|---|
| **`S`** 또는 **`Space`** | **STOP(일시정지) ↔ START(재개)** 전환 |
| **`P`** | **STOP(일시정지)** — 현재 4MB 청크를 `fsync`·체크포인트 저장 후 디스크 I/O 완전 정지 |
| **`R`** | **START(재개)** — 정지했던 정확한 바이트 위치에서 즉시 이어서 진행 |
| **`Q`** 또는 **`Ctrl+C`** | **안전 중단** — 체크포인트 저장 후 종료 (종료 코드 `130`) |

> **팁**: 일시정지 중에는 디스크 파일 핸들을 모두 닫아 HDD 소음/발열을 멈추며, 경과 시간과 ETA 계산에서도 정지 시간이 자동으로 제외됩니다.

---

## 4. 갑작스러운 중단(정전·강제종료) 후 이어쓰기 복구 예시

복사 도중 정전, USB 케이블 분리, PC 강제 종료 또는 `Q`/`Ctrl+C` 중단이 발생해도 **처음부터 다시 복사하지 않습니다.**

1. **중단 발생**: 예를 들어 50GB 대용량 파일의 22GB 복사 시점에 전원이 꺼짐
2. **동일한 명령으로 다시 실행**:
   ```bash
   ./diskclone-linux-amd64 --src /mnt/old_hdd --dst /mnt/new_hdd
   ```
3. **자동 복구 동작**:
   - 화면 상단에 **`[이어쓰기 복구]`** 배지가 표시됩니다.
   - 이미 완료된 파일은 `<대상>/.diskclone_state/manifest.jsonl` 기록을 확인해 즉시 건너뜁니다.
   - 복사 중이던 파일(`.diskclone.part`)은 마지막 1 MiB 꼬리 블록을 원본과 SHA-256 대조한 뒤 **정확히 22GB 지점부터 이어서 복사**합니다.
   - 모든 복사가 끝나면 이어쓰기한 파일까지 포함해 **전체 파일 100% SHA-256 정밀 검증**을 수행합니다.

---

## 5. 복사 없이 검증만 다시 실행 (`--verify-only`)

기존에 복제해 둔 디스크나 폴더가 원본과 100% 동일한지 나중에 다시 검사할 때 사용합니다.

```bash
./diskclone-linux-amd64 --src /mnt/old_hdd --dst /mnt/new_hdd --verify-only
```

- **이상 없음 판정 예시** (종료 코드 `0`):
  ```text
  [검증 완료 - 이상 없음] 소스와 대상 폴더가 100% 일치합니다. (총 1,520개 파일, 842.30 GB, SHA-256 전수 일치)
  ```
- **이상 발견 판정 예시** (종료 코드 `2`):
  ```text
  [검증 경고 - 이상 발견!] 총 2건의 이상이 감지되었습니다. (누락:1, 크기불일치:0, SHA-256불일치:1, 추가파일:0, 유형/링크:0, I/O오류:0)
    - [누락(MISSING)] photos/2025/img_0042.jpg (대상 파일이 누락되었습니다)
    - [해시불일치(SHA256)] videos/clip01.mp4 (SHA-256 불일치 ...)
  ```

---

## 6. 대상 폴더에 생성되는 로그 및 리포트 파일

대상 폴더(`<dst>`) 안에 아래 파일이 자동으로 기록되며, 검증 시 "추가 파일"로 오탐지되지 않도록 자동 제외됩니다.

| 파일/폴더 | 설명 |
|---|---|
| `<대상>/diskclone.log` | 세션별 타임스탬프가 포함된 전체 진행·재시도·일시정지·오류 실시간 로그 |
| `<대상>/diskclone_report.txt` | 복제 요약 + SHA-256 검증 결과 + 이상 항목 상세 목록 최종 리포트 |
| `<대상>/.diskclone_state/` | 이어쓰기용 WAL(`manifest.jsonl`), 바이트 체크포인트(`inprogress.json`), 스캔 캐시(`scan_plan.json.gz`), 잠금 파일(`diskclone.lock`) |

---

## 7. 자동화 스크립트 / 배치 작업 연동 예시 (`--no-tui` & 종료 코드)

서버 백업(`cron`)이나 Windows 작업 스케줄러처럼 터미널 화면 제어가 없는 환경에서는 `--no-tui` 옵션과 종료 코드를 활용하세요.

### 종료 코드 표
| 종료 코드 | 의미 |
|---|---|
| `0` | 복제 및 SHA-256 검증 **100% 정상 일치** |
| `1` | 경로 오류, 여유 공간 부족, 잠금 충돌 등 치명적 오류 |
| `2` | **이상 발견** (복제 실패 파일 존재 또는 SHA-256/누락/크기/추가 파일 불일치) |
| `130` | 사용자 중단 (`Q` / `Ctrl+C`, 체크포인트 저장됨) |

### Linux Bash 자동 백업 스크립트 예시
```bash
#!/usr/bin/env bash
/opt/diskclone/diskclone-linux-amd64 \
  --src /mnt/hdd_main \
  --dst /mnt/hdd_backup \
  --no-tui \
  --retries 8 \
  --io-timeout 45

RC=$?
if [[ $RC -eq 0 ]]; then
  echo "백업 및 SHA-256 검증 성공!"
elif [[ $RC -eq 2 ]]; then
  echo "[경고] 불일치 또는 실패 파일이 발견되었습니다: /mnt/hdd_backup/diskclone_report.txt 확인" >&2
  exit 2
else
  echo "[오류] 백업 비정상 종료 (코드: $RC)" >&2
  exit "$RC"
fi
```

### Windows Batch 자동 백업 예시
```bat
@echo off
chcp 65001 >nul
C:\Tools\diskclone-windows-amd64.exe --src "D:\" --dst "E:\Backup" --no-tui
if %ERRORLEVEL% EQU 0 (
    echo [성공] HDD 복제 및 SHA-256 검증 100%% 일치
) else if %ERRORLEVEL% EQU 2 (
    echo [경고] 이상 항목이 발견되었습니다. E:\Backup\diskclone_report.txt 를 확인하세요.
) else (
    echo [오류] 작업이 중단되었거나 실패했습니다. 종료 코드: %ERRORLEVEL%
)
```

---

## 8. 전체 옵션 레퍼런스

| 옵션 | 기본값 | 설명 |
|---|---|---|
| `--src <경로>` | 대화형 입력 | 소스(원본) 폴더 또는 드라이브 경로 |
| `--dst <경로>` | 대화형 입력 | 대상(복사본) 폴더 또는 드라이브 경로 |
| `--config <경로>` | `""` | 여러 소스/대상 폴더를 정의한 JSON 설정 파일 실행 (예: `jobs.json`) |
| `--init-config <경로>` | `""` | 샘플 JSON 설정 파일 생성 후 종료 |
| `--verify-only` | `false` | 복제를 건너뛰고 SHA-256 비교 검증만 수행 |
| `--skip-verify` | `false` | 복사 후 검증 단계 생략 (속도 우선 시, 권장하지 않음) |
| `--rescan` | `false` | 저장된 스캔 캐시(`scan_plan.json.gz`)를 무시하고 처음부터 다시 스캔 |
| `--reuse-scan` | `false` | 이전 작업 완료 여부와 관계없이 저장된 스캔 캐시를 강제로 재사용 |
| `--chunk-mb <N>` | `4` | 순차 I/O 청크 버퍼 크기 (MB) |
| `--sync-mb <N>` | `16` | 중단 복구 체크포인트 `fsync` 저장 주기 (MB) |
| `--retries <N>` | `5` | 일시적 I/O 오류 발생 시 최대 재시도 횟수 |
| `--io-timeout <초>` | `30` | 단일 읽기/쓰기 I/O 응답 시간 초과 기준 (초) |
| `--exclude <패턴>` | `""` | 제외할 파일/폴더 패턴 (쉼표 구분) |
| `--include-system` | `false` | `$RECYCLE.BIN`, `System Volume Information` 등 OS 시스템 항목 포함 |
| `--stop-on-error` | `false` | 개별 파일 실패 시 건너뛰지 않고 즉시 중단 |
| `--force-unlock` | `false` | 비정상 종료로 남은 잠금 파일 강제 해제 |
| `--skip-space-check` | `false` | 복제 시작 전 대상 디스크 여유 공간 사전 점검 생략 |
| `--no-tui` | `false` | 인터랙티브 화면 대신 일반 텍스트 진행률 출력 |
| `--list-drives` | `false` | 연결된 드라이브/볼륨 목록 출력 후 종료 |
| `--version` | `false` | 버전 정보 출력 |

---

## 9. 트러블슈팅 (자주 묻는 질문)

- **Q. 복제 도중 "대상 디스크 공간 부족" 메시지와 함께 일시정지(STOP)되었습니다.**  
  A. 정상적인 안전 보호 동작입니다. 대상 디스크에서 불필요한 파일을 정리해 공간을 확보한 뒤 키보드 **`S`**를 누르면 중단된 바이트 위치부터 바로 이어서 복제합니다.
- **Q. "이미 다른 복제 작업이 실행 중이거나 잠금 파일이 남아 있습니다" 오류가 납니다.**  
  A. 다른 창에서 `diskclone`이 실행 중인지 확인하세요. 실행 중인 프로세스가 없는데도 이전 강제 종료로 잠금이 남아 있다면 `--force-unlock` 옵션을 붙여 재실행하세요.
- **Q. 노후 HDD에서 간헐적으로 읽기 타임아웃이 발생합니다.**  
  A. 기본값으로 30초 타임아웃 후 핸들을 재연결해 최대 5회 재시도합니다. 상태가 매우 안 좋은 구형 HDD라면 `--io-timeout 60 --retries 10`처럼 여유 있게 지정해 복구율을 높일 수 있습니다.
