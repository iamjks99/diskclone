@echo off
chcp 65001 >nul
setlocal

set "SCRIPT_DIR=%~dp0"
set "BIN=%SCRIPT_DIR%diskclone-windows-amd64.exe"

if not exist "%BIN%" (
    if exist "%SCRIPT_DIR%diskclone.exe" (
        set "BIN=%SCRIPT_DIR%diskclone.exe"
    ) else (
        echo [오류] 실행파일을 찾을 수 없습니다: %BIN%
        pause
        exit /b 1
    )
)

"%BIN%" %*
set "EXIT_CODE=%ERRORLEVEL%"

echo.
if "%EXIT_CODE%"=="0" (
    echo [정상 완료] 종료 코드: 0
) else if "%EXIT_CODE%"=="130" (
    echo [안전 중단됨] 다시 실행하면 중단 지점부터 이어서 복제합니다. ^(종료 코드: 130^)
) else (
    echo [주의/오류] 종료 코드: %EXIT_CODE% - 대상 폴더의 diskclone.log 및 diskclone_report.txt 를 확인하세요.
)

if "%~1"=="" pause
exit /b %EXIT_CODE%
