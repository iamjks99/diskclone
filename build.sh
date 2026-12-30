#!/usr/bin/env bash
set -euo pipefail

APP_NAME="diskclone"
VERSION="1.3.0"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DIST_DIR="${ROOT_DIR}/dist"

echo "============================================================"
echo "  DISKCLONE v${VERSION} 크로스 플랫폼 빌드 및 배포 패키지 생성"
echo "============================================================"

rm -rf "${DIST_DIR}"
mkdir -p "${DIST_DIR}"

cd "${ROOT_DIR}"

build_target() {
  local goos="$1"
  local goarch="$2"
  local ext="$3"
  local out="${DIST_DIR}/${APP_NAME}-${goos}-${goarch}${ext}"
  echo "[BUILD] ${goos}/${goarch} -> ${out}"
  CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
    go build -trimpath -ldflags="-s -w" -o "${out}" ./cmd/diskclone
}

build_target linux amd64 ""
build_target linux arm64 ""
build_target windows amd64 ".exe"
build_target darwin arm64 ""

cp "${ROOT_DIR}/scripts/run_diskclone.sh" "${DIST_DIR}/run_diskclone.sh"
chmod +x "${DIST_DIR}/run_diskclone.sh"
cp "${ROOT_DIR}/scripts/run_diskclone.bat" "${DIST_DIR}/run_diskclone.bat"
cp "${ROOT_DIR}/scripts/jobs.sample.json" "${DIST_DIR}/jobs.sample.json"
cp "${ROOT_DIR}/README.md" "${DIST_DIR}/README.md"
mkdir -p "${DIST_DIR}/docs"
cp "${ROOT_DIR}/docs/"*.md "${ROOT_DIR}/docs/"*.html "${DIST_DIR}/docs/"

# Generate SHA-256 checksums for all release binaries
(
  cd "${DIST_DIR}"
  sha256sum ${APP_NAME}-* run_diskclone.sh run_diskclone.bat jobs.sample.json > SHA256SUMS.txt
)

# Package Linux amd64 tar.gz bundle
LINUX_STAGE="${DIST_DIR}/pkg_linux"
mkdir -p "${LINUX_STAGE}/docs"
cp "${DIST_DIR}/${APP_NAME}-linux-amd64" "${LINUX_STAGE}/"
cp "${DIST_DIR}/run_diskclone.sh" "${LINUX_STAGE}/"
cp "${DIST_DIR}/jobs.sample.json" "${LINUX_STAGE}/"
cp "${DIST_DIR}/README.md" "${LINUX_STAGE}/"
cp "${DIST_DIR}/docs/"* "${LINUX_STAGE}/docs/"
tar -czf "${DIST_DIR}/${APP_NAME}-v${VERSION}-linux-amd64.tar.gz" -C "${LINUX_STAGE}" .
rm -rf "${LINUX_STAGE}"

# Package Windows amd64 zip bundle (via python3 stdlib zipfile for portability)
WIN_STAGE="${DIST_DIR}/pkg_windows"
mkdir -p "${WIN_STAGE}/docs"
cp "${DIST_DIR}/${APP_NAME}-windows-amd64.exe" "${WIN_STAGE}/"
cp "${DIST_DIR}/run_diskclone.bat" "${WIN_STAGE}/"
cp "${DIST_DIR}/jobs.sample.json" "${WIN_STAGE}/"
cp "${DIST_DIR}/README.md" "${WIN_STAGE}/"
cp "${DIST_DIR}/docs/"* "${WIN_STAGE}/docs/"
python3 - "${WIN_STAGE}" "${DIST_DIR}/${APP_NAME}-v${VERSION}-windows-amd64.zip" <<'PYEOF'
import os, sys, zipfile
src_dir, out_zip = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out_zip, "w", zipfile.ZIP_DEFLATED) as zf:
    for root, _, files in os.walk(src_dir):
        for name in sorted(files):
            full = os.path.join(root, name)
            rel = os.path.relpath(full, src_dir)
            zf.write(full, arcname=rel)
PYEOF
rm -rf "${WIN_STAGE}"

# Package clean local-deployment SOURCE archives into release/
RELEASE_DIR="${ROOT_DIR}/release"
rm -rf "${RELEASE_DIR}"
mkdir -p "${RELEASE_DIR}"
SRC_STAGE="${RELEASE_DIR}/${APP_NAME}"
mkdir -p "${SRC_STAGE}"
cp "${ROOT_DIR}/go.mod" "${ROOT_DIR}/build.sh" "${ROOT_DIR}/README.md" "${SRC_STAGE}/"
cp -R "${ROOT_DIR}/cmd" "${ROOT_DIR}/internal" "${ROOT_DIR}/scripts" "${ROOT_DIR}/docs" "${SRC_STAGE}/"
chmod +x "${SRC_STAGE}/build.sh" "${SRC_STAGE}/scripts/run_diskclone.sh" "${SRC_STAGE}/scripts/setup_local_linux.sh"

tar -czf "${RELEASE_DIR}/${APP_NAME}-v${VERSION}-source.tar.gz" -C "${RELEASE_DIR}" "${APP_NAME}"
python3 - "${SRC_STAGE}" "${RELEASE_DIR}/${APP_NAME}-v${VERSION}-source.zip" "${APP_NAME}" <<'PYEOF'
import os, sys, zipfile
src_dir, out_zip, prefix = sys.argv[1], sys.argv[2], sys.argv[3]
with zipfile.ZipFile(out_zip, "w", zipfile.ZIP_DEFLATED) as zf:
    for root, _, files in os.walk(src_dir):
        for name in sorted(files):
            full = os.path.join(root, name)
            rel = os.path.join(prefix, os.path.relpath(full, src_dir))
            zf.write(full, arcname=rel)
PYEOF
rm -rf "${SRC_STAGE}"

# Package docs-only deliverable archives into release/
DOCS_STAGE="${RELEASE_DIR}/${APP_NAME}-v${VERSION}-docs"
mkdir -p "${DOCS_STAGE}"
for f in FINAL_DELIVERABLE.md FINAL_DELIVERABLE.html USER_MANUAL.md USER_MANUAL.html OPERATOR_MANUAL.md OPERATOR_MANUAL.html TECH_STACK.md TECH_STACK.html; do
  cp "${ROOT_DIR}/docs/${f}" "${DOCS_STAGE}/${f}"
done
tar -czf "${RELEASE_DIR}/${APP_NAME}-v${VERSION}-docs.tar.gz" -C "${RELEASE_DIR}" "${APP_NAME}-v${VERSION}-docs"
python3 - "${DOCS_STAGE}" "${RELEASE_DIR}/${APP_NAME}-v${VERSION}-docs.zip" "${APP_NAME}-v${VERSION}-docs" <<'PYEOF'
import os, sys, zipfile
src_dir, out_zip, prefix = sys.argv[1], sys.argv[2], sys.argv[3]
with zipfile.ZipFile(out_zip, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as zf:
    for name in sorted(os.listdir(src_dir)):
        zf.write(os.path.join(src_dir, name), arcname=os.path.join(prefix, name))
PYEOF
rm -rf "${DOCS_STAGE}"

(
  cd "${RELEASE_DIR}"
  sha256sum ${APP_NAME}-v${VERSION}-* > SHA256SUMS.txt
)

echo ""
echo "============================================================"
echo "  빌드 완료! 바이너리 배포 산출물 (${DIST_DIR}):"
echo "============================================================"
ls -lh "${DIST_DIR}"
echo ""
echo "============================================================"
echo "  로컬 배포용 개발 소스 압축 산출물 (${RELEASE_DIR}):"
echo "============================================================"
ls -lh "${RELEASE_DIR}"
