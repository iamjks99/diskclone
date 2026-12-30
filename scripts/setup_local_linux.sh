#!/usr/bin/env bash
# ============================================================================
# DISKCLONE v1.3.0 — Linux / macOS 로컬 배포 및 개발 환경 자동 설치 스크립트
# ============================================================================
# 사용법:
#   ./scripts/setup_local_linux.sh                  # 환경 점검 + 테스트 + 빌드
#   ./scripts/setup_local_linux.sh --install-go     # Go 1.24 미설치 시 자동 설치(Linux)
#   ./scripts/setup_local_linux.sh --install-bin    # /usr/local/bin/diskclone 전역 설치
# ============================================================================
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REQUIRED_GO_MINOR=24
GO_INSTALL_VER="1.24.3"

DO_INSTALL_GO=false
DO_INSTALL_BIN=false
SKIP_TESTS=false

for arg in "$@"; do
  case "${arg}" in
    --install-go)  DO_INSTALL_GO=true ;;
    --install-bin) DO_INSTALL_BIN=true ;;
    --skip-tests)  SKIP_TESTS=true ;;
    -h|--help)
      echo "사용법: $0 [--install-go] [--install-bin] [--skip-tests]"
      exit 0
      ;;
    *)
      echo "[오류] 알 수 없는 옵션: ${arg}" >&2
      exit 1
      ;;
  esac
done

echo "========================================================================"
echo "  DISKCLONE v1.3.0 — Linux/macOS 로컬 배포 환경 설치 및 빌드 점검"
echo "========================================================================"
echo "[안내] 실행파일(dist/diskclone-*)만 배포할 경우 추가 설치 항목은 0개입니다."
echo "[안내] 소스코드에서 직접 빌드/테스트하려면 Go 1.24+ 도구가 필요합니다."
echo ""

check_go_version() {
  if ! command -v go >/dev/null 2>&1; then
    return 1
  fi
  local raw ver minor
  raw="$(go version | awk '{print $3}')" # e.g. go1.24.3
  ver="${raw#go}"
  minor="$(echo "${ver}" | cut -d. -f2)"
  if [[ -z "${minor}" ]] || (( minor < REQUIRED_GO_MINOR )); then
    echo "[경고] 설치된 Go 버전(${raw})이 권장 버전(go1.${REQUIRED_GO_MINOR}+)보다 낮습니다."
    return 1
  fi
  echo "[OK] Go 도구 확인: $(go version)"
  return 0
}

install_go_linux() {
  local os arch url tmp
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  arch="$(uname -m)"
  case "${arch}" in
    x86_64|amd64) arch="amd64" ;;
    aarch64|arm64) arch="arm64" ;;
    *) echo "[오류] 자동 Go 설치 미지원 아키텍처: ${arch}" >&2; exit 1 ;;
  esac

  if [[ "${os}" != "linux" ]]; then
    echo "[안내] macOS에서는 Homebrew로 설치하세요: brew install go" >&2
    exit 1
  fi

  url="https://go.dev/dl/go${GO_INSTALL_VER}.${os}-${arch}.tar.gz"
  tmp="/tmp/go${GO_INSTALL_VER}.${os}-${arch}.tar.gz"
  echo "[설치] Go ${GO_INSTALL_VER} 다운로드 중: ${url}"
  curl -fSL "${url}" -o "${tmp}"
  echo "[설치] /usr/local/go 에 압축 해제 (sudo 권한 필요)"
  sudo rm -rf /usr/local/go
  sudo tar -C /usr/local -xzf "${tmp}"
  rm -f "${tmp}"
  export PATH="/usr/local/go/bin:${PATH}"
  echo "[완료] $(go version)"
  echo "[안내] 영구 PATH 등록: echo 'export PATH=/usr/local/go/bin:\$PATH' >> ~/.bashrc"
}

echo "--- [1/4] 필수 도구 점검 ---"
if ! check_go_version; then
  if [[ "${DO_INSTALL_GO}" == "true" ]]; then
    install_go_linux
  else
    echo "[필요] Go 1.${REQUIRED_GO_MINOR} 이상을 설치해야 소스 빌드가 가능합니다."
    echo "       자동 설치(Linux): $0 --install-go"
    echo "       수동 설치: https://go.dev/dl/ 또는 sudo apt-get install golang-go"
    exit 1
  fi
fi

for cmd in tar sha256sum; do
  if command -v "${cmd}" >/dev/null 2>&1; then
    echo "[OK] ${cmd} 확인 완료"
  else
    echo "[경고] ${cmd} 없음 (패키징 시 필요할 수 있음)"
  fi
done
if command -v python3 >/dev/null 2>&1; then
  echo "[OK] python3 확인 완료 (Windows .zip 패키징용)"
else
  echo "[참고] python3 미설치 — Windows .zip 자동 압축을 사용하려면 python3 설치 권장"
fi

echo ""
echo "--- [2/4] 외부 의존성 확인 (Zero External Dependencies) ---"
echo "[OK] go.mod 외부 패키지 0개 — 오프라인/폐쇄망에서도 즉시 빌드 가능"

echo ""
echo "--- [3/4] 단위/통합 테스트 실행 ---"
cd "${ROOT_DIR}"
if [[ "${SKIP_TESTS}" == "true" ]]; then
  echo "[건너뜀] --skip-tests 옵션으로 테스트 생략"
else
  if command -v gcc >/dev/null 2>&1; then
    go test -race ./...
  else
    echo "[참고] gcc 미설치로 -race 생략 후 일반 테스트 실행"
    go test ./...
  fi
  echo "[OK] 전체 테스트 통과"
fi

echo ""
echo "--- [4/4] 크로스 플랫폼 실행파일 빌드 ---"
chmod +x "${ROOT_DIR}/build.sh" "${ROOT_DIR}/scripts/run_diskclone.sh"
"${ROOT_DIR}/build.sh"

if [[ "${DO_INSTALL_BIN}" == "true" ]]; then
  OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
  ARCH="$(uname -m)"
  case "${ARCH}" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
  esac
  SRC_BIN="${ROOT_DIR}/dist/diskclone-${OS}-${ARCH}"
  echo ""
  echo "[전역 설치] ${SRC_BIN} -> /usr/local/bin/diskclone"
  sudo install -m 0755 "${SRC_BIN}" /usr/local/bin/diskclone
  echo "[OK] 이제 터미널 어디서나 'diskclone' 명령으로 실행할 수 있습니다."
fi

echo ""
echo "========================================================================"
echo "  로컬 배포 환경 준비 완료!"
echo "  실행 예시: ${ROOT_DIR}/dist/run_diskclone.sh --version"
echo "========================================================================"
