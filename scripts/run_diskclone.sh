#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "${ARCH}" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)
    echo "[오류] 지원되지 않는 CPU 아키텍처입니다: ${ARCH}" >&2
    exit 1
    ;;
esac

BIN="${SCRIPT_DIR}/diskclone-${OS}-${ARCH}"
if [[ ! -x "${BIN}" ]]; then
  if [[ -x "${SCRIPT_DIR}/diskclone" ]]; then
    BIN="${SCRIPT_DIR}/diskclone"
  else
    echo "[오류] 실행파일을 찾을 수 없습니다: ${BIN}" >&2
    echo "먼저 ./build.sh 를 실행하여 바이너리를 빌드하세요." >&2
    exit 1
  fi
fi

exec "${BIN}" "$@"
