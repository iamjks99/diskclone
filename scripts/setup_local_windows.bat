@echo off
chcp 65001 >nul
setlocal

echo ========================================================================
echo   DISKCLONE v1.3.0 — Windows 로컬 환경 점검 및 빌드 실행기
echo ========================================================================
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0setup_local_windows.ps1" %*
set "RC=%ERRORLEVEL%"

echo.
if not "%RC%"=="0" (
    echo [안내] Go가 미설치라면 아래 명령으로 자동 설치 후 빌드할 수 있습니다:
    echo        setup_local_windows.bat -InstallGo
)
pause
exit /b %RC%
