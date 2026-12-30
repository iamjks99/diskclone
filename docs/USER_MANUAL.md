# DISKCLONE 사용자 매뉴얼 (User Manual)

> **대상 독자**: HDD·외장하드·폴더 데이터를 직접 복제 및 검증하는 일반 사용자  
> **문서 버전**: `v1.3.0`  
> **관련 문서**: [최종 산출물 보고서](FINAL_DELIVERABLE.md) · [운영자 매뉴얼](OPERATOR_MANUAL.md) · [기술 스택](TECH_STACK.md)

---

## 1. 시작하기 전 준비

**DISKCLONE**은 별도의 프로그램(Python, Java 등)을 설치할 필요 없이, 압축을 풀고 바로 실행할 수 있습니다.

| 사용 중인 PC | 사용할 배포 파일 | 실행 파일 |
|---|---|---|
| **Windows (64-bit)** | `diskclone-v1.3.0-windows-amd64.zip` | `run_diskclone.bat` (더블클릭) 또는 `diskclone-windows-amd64.exe` |
| **Linux (x86_64)** | `diskclone-v1.3.0-linux-amd64.tar.gz` | `./run_diskclone.sh` 또는 `./diskclone-linux-amd64` |
| **macOS (Apple Silicon)** | `diskclone-darwin-arm64` | `./run_diskclone.sh` 또는 `./diskclone-darwin-arm64` |

> **Linux/macOS 최초 1회 실행 권한 부여**:
> ```bash
> chmod +x run_diskclone.sh diskclone-linux-amd64
> ```

---

## 2. 가장 쉬운 실행 방법 (대화형 모드)

명령어를 외우지 않아도 연결된 드라이브 목록을 보고 번호만 입력하면 바로 복제가 시작됩니다.

1. **Windows**: `run_diskclone.bat` 더블클릭 (Linux/macOS: `./run_diskclone.sh`)
2. 화면에 현재 연결된 드라이브/볼륨 목록이 표시됩니다:
   ```text
   [감지된 드라이브 / 볼륨 목록]
     [1] C:\                (OS, NTFS)        전체: 476.00 GB  | 여유: 120.50 GB
     [2] D:\                (DATA_HDD, NTFS)  전체: 3.64 TB    | 여유: 1.12 TB
     [3] E:\                (NEW_HDD, NTFS)   전체: 3.64 TB    | 여유: 3.63 TB

   소스(원본) 폴더 또는 드라이브: 2
   대상(복사본) 폴더 또는 드라이브: E:\HomeHDD.Backup
   ```
3. 번호(`2`)를 입력하거나 폴더 경로(`D:\My Document\개인자료`)를 직접 입력하고 엔터를 누르면 복제가 시작됩니다.

---

## 3. 명령줄(CLI)로 단일 폴더·드라이브 복제

### 3.1 드라이브 전체 복제
```cmd
:: Windows
diskclone-windows-amd64.exe --src "D:\" --dst "E:\HomeHDD.Backup"
```
```bash
# Linux / macOS
./diskclone-linux-amd64 --src /mnt/old_hdd --dst /mnt/new_hdd
```

### 3.2 특정 폴더 복제 + 임시/캐시 파일 제외
경로에 띄어쓰기가 있으면 반드시 큰따옴표(`"..."`)로 감싸주세요.
```cmd
diskclone-windows-amd64.exe --src "D:\My Document\개인자료" --dst "E:\Backup\개인자료" --exclude "*.tmp,*.bak,node_modules"
```

---

## 4. 여러 폴더를 한 번에 복제하기 (JSON 설정 파일)

복사할 폴더가 여러 개라면 `jobs.json` 파일에 목록을 적어 한 번에 순차 복제·검증할 수 있습니다.

### 4.1 샘플 파일 생성
```cmd
diskclone-windows-amd64.exe --init-config jobs.json
```
*(또는 배포 폴더에 들어있는 `jobs.sample.json`을 `jobs.json`으로 복사해 메모장으로 여세요. Windows 메모장의 UTF-8 BOM 저장도 완벽히 지원합니다.)*

### 4.2 `jobs.json` 작성 예시
> **주의**: Windows 경로의 역슬래시(`\`)는 JSON 규칙상 반드시 **`\\`처럼 2번** 적어야 합니다.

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
      "name": "이번에는 건너뛸 폴더",
      "src": "D:\\Temp",
      "dst": "E:\\Backup\\Temp",
      "enabled": false
    }
  ]
}
```

### 4.3 다중 작업 실행 및 통합 검증
```cmd
:: 등록된 모든 활성 폴더 순차 복제 + SHA-256 검증
diskclone-windows-amd64.exe --config jobs.json

:: JSON을 수정하지 않고 등록된 모든 폴더의 SHA-256 검증만 일괄 실행
diskclone-windows-amd64.exe --config jobs.json --verify-only
```
완료되면 `jobs.json`과 같은 위치에 **`diskclone_batch_report.txt`** 통합 리포트가 생성됩니다.

---

## 5. 실행 화면 안내 및 STOP ↔ START 키보드 제어

복제 또는 검증 중에는 실시간 화면에서 진행률, 전송 속도(MB/s), 남은 예상 시간(ETA), 최근 로그를 확인할 수 있으며 키보드로 즉시 제어할 수 있습니다.

| 단축키 | 기능 | 설명 |
|---|---|---|
| **`S`** 또는 **`Space`** | **STOP ↔ START 전환** | 실행 중이면 즉시 일시정지, 정지 중이면 즉시 재개 |
| **`P`** | **STOP (일시정지)** | 현재 청크를 안전 저장 후 디스크 I/O 완전 정지 (HDD 발열·소음 감소) |
| **`R`** | **START (재개)** | 멈춘 바이트 위치에서 즉시 이어서 진행 |
| **`Q`** 또는 **`Ctrl+C`** | **안전 중단 후 종료** | 현재 체크포인트와 스캔 캐시를 저장하고 종료 (재실행 시 이어쓰기) |

---

## 6. 중단 후 이어쓰기 및 스캔 캐시 재사용

정전, USB 분리, PC 재부팅 또는 `Q`로 중단했더라도 **처음부터 다시 복사하지 않습니다.**

1. 이전에 실행했던 **동일한 소스/대상 경로**로 다시 실행하세요.
2. 화면 상단에 **`[이어쓰기 복구]`** 표시가 뜨고, 저장된 스캔 캐시(`scan_plan.json.gz`)를 불러와 **1~2초 만에 스캔을 건너뛰고** 중단 지점부터 바로 이어서 복제합니다.
3. 이미 복사가 끝난 파일은 자동 건너뛰기, 복사 도중이던 대용량 파일은 중단된 바이트 지점부터 이어씁니다.
4. 만약 중단 사이에 원본 폴더에 새 파일이 추가되어 처음부터 다시 목록을 읽고 싶다면 `--rescan` 옵션을 붙여 실행하세요:
   ```cmd
   diskclone-windows-amd64.exe --src "D:\" --dst "E:\HomeHDD.Backup" --rescan
   ```

---

## 7. 복사 후 검증 결과 및 로그 확인 방법

복사가 끝나면 자동으로 소스와 대상의 모든 파일을 **SHA-256 해시로 100% 대조**합니다.

- **정상 판정 예시**:
  ```text
  [검증 완료 - 이상 없음] 소스와 대상 폴더가 100% 일치합니다. (총 1,520개 파일, 258.53 GB, SHA-256 전수 일치)
  ```
- **이상 발견 판정 예시**:
  ```text
  [검증 경고 - 이상 발견!] 총 1건의 이상이 감지되었습니다. (누락:0, 크기불일치:0, SHA-256불일치:1, ...)
    - [해시불일치(SHA256)] media/video.mp4 (...)
  ```
- **대상 폴더에 저장되는 결과 파일**:
  - `<대상폴더>\diskclone.log`: 전체 진행·일시정지·오류 상세 로그
  - `<대상폴더>\diskclone_report.txt`: 복제 및 SHA-256 검증 최종 리포트

> **검증을 나중에 따로 하고 싶을 때**: 복사가 100% 끝난 뒤 검증 단계에서 `Q`로 종료하셔도 복사된 파일은 안전합니다. 여유 있을 때 아래 명령으로 검증만 다시 실행할 수 있습니다.
> ```cmd
> diskclone-windows-amd64.exe --src "D:\" --dst "E:\HomeHDD.Backup" --verify-only
> ```

---

## 8. 사용자 자주 묻는 질문 (FAQ)

- **Q. 복사 도중 "대상 디스크 공간 부족" 메시지와 함께 멈췄습니다.**  
  A. 데이터가 깨지지 않도록 자동 일시정지(STOP)된 것입니다. 대상 드라이브에서 불필요한 파일을 지워 여유 공간을 확보한 뒤 키보드 **`S`**를 누르면 바로 이어서 복사됩니다.
- **Q. 복사 도중 실수로 검은 콘솔 창을 마우스로 클릭했더니 화면이 멈춘 것 같습니다.**  
  A. Windows 터미널의 빠른 편집 모드 때문입니다. **`Enter`** 또는 **`Esc`**를 누르면 화면 갱신이 즉시 재개됩니다.
- **Q. "이미 다른 복제 작업이 실행 중이거나 잠금 파일이 남아 있습니다" 오류가 뜹니다.**  
  A. 다른 창에서 실행 중이 아닌데 강제 종료로 잠금이 남아 있다면 `--force-unlock`을 붙여 다시 실행하세요.
- **Q. 복사 완료 후 대상 폴더의 `.diskclone_state` 폴더를 지워도 되나요?**  
  A. 모든 복사와 SHA-256 검증이 `이상 없음`으로 완전히 끝난 뒤에는 지우셔도 무방합니다. 단, 나중에 이어쓰기나 스캔 캐시 재사용을 하려면 유지하는 것이 좋습니다.
