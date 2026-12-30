<#
.SYNOPSIS
  DISKCLONE v1.3.0 — Windows 로컬 배포 및 개발 환경 설치·빌드 스크립트
.DESCRIPTION
  - 사전 요구사항(Go 1.24+) 점검 및 winget 자동 설치 지원
  - 오프라인 단위/통합 테스트 실행
  - Windows 64-bit 단독 실행파일(diskclone-windows-amd64.exe) 빌드 및 dist\ 구성
  - 선택적으로 사용자 PATH에 dist\ 등록 (-AddToPath)
.EXAMPLE
  powershell -ExecutionPolicy Bypass -File .\scripts\setup_local_windows.ps1
  powershell -ExecutionPolicy Bypass -File .\scripts\setup_local_windows.ps1 -InstallGo -AddToPath
#>

param(
    [switch]$InstallGo,
    [switch]$AddToPath,
    [switch]$SkipTests
)

$ErrorActionPreference = "Stop"
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RootDir   = Split-Path -Parent $ScriptDir
$DistDir   = Join-Path $RootDir "dist"

Write-Host "========================================================================" -ForegroundColor Cyan
Write-Host "  DISKCLONE v1.3.0 — Windows 로컬 배포 환경 설치 및 빌드" -ForegroundColor Cyan
Write-Host "========================================================================" -ForegroundColor Cyan
Write-Host "[안내] 배포된 diskclone-windows-amd64.exe 만 사용할 경우 추가 설치가 불필요합니다."
Write-Host "[안내] 개발 소스에서 직접 빌드/수정하려면 Go 1.24 이상이 필요합니다."
Write-Host ""

# 1. Go 설치 여부 및 버전 점검
Write-Host "--- [1/4] Go 컴파일러 점검 ---" -ForegroundColor Yellow
$goCmd = Get-Command go -ErrorAction SilentlyContinue
if (-not $goCmd) {
    if ($InstallGo) {
        $winget = Get-Command winget -ErrorAction SilentlyContinue
        if (-not $winget) {
            Write-Host "[오류] winget을 찾을 수 없습니다. https://go.dev/dl/ 에서 Go 1.24+ MSI를 직접 설치하세요." -ForegroundColor Red
            exit 1
        }
        Write-Host "[설치] winget으로 GoLang.Go 설치 중..."
        winget install -e --id GoLang.Go --accept-source-agreements --accept-package-agreements
        $env:Path = [System.Environment]::GetEnvironmentVariable("Path", "Machine") + ";" + [System.Environment]::GetEnvironmentVariable("Path", "User")
        $goCmd = Get-Command go -ErrorAction SilentlyContinue
    }
    if (-not $goCmd) {
        Write-Host "[필요] Go 1.24 이상이 설치되어 있지 않습니다." -ForegroundColor Red
        Write-Host "       자동 설치: .\scripts\setup_local_windows.ps1 -InstallGo"
        Write-Host "       수동 설치: https://go.dev/dl/ (go1.24.x.windows-amd64.msi)"
        exit 1
    }
}

$goVerText = (& go version)
Write-Host "[OK] 확인됨: $goVerText" -ForegroundColor Green
if ($goVerText -match "go1\.(\d+)") {
    $minor = [int]$Matches[1]
    if ($minor -lt 24) {
        Write-Host "[경고] Go 1.24 이상을 권장합니다 (현재: $goVerText)." -ForegroundColor Yellow
    }
}

# 2. 단위/통합 테스트
Write-Host ""
Write-Host "--- [2/4] 단위 및 통합 테스트 실행 ---" -ForegroundColor Yellow
Push-Location $RootDir
try {
    if ($SkipTests) {
        Write-Host "[건너뜀] -SkipTests 옵션으로 테스트 생략"
    } else {
        & go test ./...
        if ($LASTEXITCODE -ne 0) {
            throw "테스트 실패 (종료 코드: $LASTEXITCODE)"
        }
        Write-Host "[OK] 전체 테스트 통과" -ForegroundColor Green
    }

    # 3. Windows / Linux 실행파일 빌드
    Write-Host ""
    Write-Host "--- [3/4] 실행파일 빌드 (dist\) ---" -ForegroundColor Yellow
    New-Item -ItemType Directory -Force -Path $DistDir | Out-Null
    New-Item -ItemType Directory -Force -Path (Join-Path $DistDir "docs") | Out-Null

    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"
    $winExe = Join-Path $DistDir "diskclone-windows-amd64.exe"
    Write-Host "[BUILD] windows/amd64 -> $winExe"
    & go build -trimpath -ldflags="-s -w" -o $winExe ./cmd/diskclone
    if ($LASTEXITCODE -ne 0) { throw "Windows 빌드 실패" }

    $env:GOOS = "linux"
    $env:GOARCH = "amd64"
    $linBin = Join-Path $DistDir "diskclone-linux-amd64"
    Write-Host "[BUILD] linux/amd64   -> $linBin"
    & go build -trimpath -ldflags="-s -w" -o $linBin ./cmd/diskclone
    if ($LASTEXITCODE -ne 0) { throw "Linux 빌드 실패" }

    # 환경 변수 원복
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue

    # 부속 파일 복사
    Copy-Item (Join-Path $RootDir "scripts\run_diskclone.bat") $DistDir -Force
    Copy-Item (Join-Path $RootDir "scripts\run_diskclone.sh")  $DistDir -Force
    Copy-Item (Join-Path $RootDir "scripts\jobs.sample.json")  $DistDir -Force
    Copy-Item (Join-Path $RootDir "README.md")                 $DistDir -Force
    Copy-Item (Join-Path $RootDir "docs\*") (Join-Path $DistDir "docs") -Force

    # 4. 선택적 사용자 PATH 등록
    Write-Host ""
    Write-Host "--- [4/4] 배포 마무리 ---" -ForegroundColor Yellow
    if ($AddToPath) {
        $userPath = [System.Environment]::GetEnvironmentVariable("Path", "User")
        if ($userPath -notlike "*$DistDir*") {
            [System.Environment]::SetEnvironmentVariable("Path", "$userPath;$DistDir", "User")
            Write-Host "[OK] 사용자 PATH에 $DistDir 등록 완료 (새 터미널부터 적용)" -ForegroundColor Green
        } else {
            Write-Host "[OK] 이미 PATH에 등록되어 있습니다." -ForegroundColor Green
        }
    }

    & $winExe --version
    Write-Host ""
    Write-Host "========================================================================" -ForegroundColor Green
    Write-Host "  Windows 로컬 빌드 및 배포 준비 완료!" -ForegroundColor Green
    Write-Host "  실행파일: $winExe"
    Write-Host "  간편실행: $(Join-Path $DistDir 'run_diskclone.bat')"
    Write-Host "========================================================================" -ForegroundColor Green
} finally {
    Pop-Location
}
