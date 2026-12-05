#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO_DIR="${ROOT_DIR}"
OUT_DIR="${1:-${ROOT_DIR}/dist/go}"
VERSION="${MACAST_GO_VERSION:-0.0.1}"
LDFLAGS="-s -w"

mkdir -p "${OUT_DIR}"

TARGETS=(
  "darwin/arm64/castdeck-darwin-arm64"
  "darwin/amd64/castdeck-darwin-amd64"
  "windows/amd64/castdeck-windows-amd64.exe"
  "linux/amd64/castdeck-linux-amd64"
  "linux/arm64/castdeck-linux-arm64"
)

echo "Building CastDeck Go (${VERSION}) into ${OUT_DIR}..."
cd "${GO_DIR}"

HOST_OS="$(uname -s)"
HOST_ARCH="$(uname -m)"
if [[ "${HOST_ARCH}" == "arm64" ]]; then
  HOST_GOARCH="arm64"
  MAC_BIN="${OUT_DIR}/castdeck-darwin-arm64"
else
  HOST_GOARCH="amd64"
  MAC_BIN="${OUT_DIR}/castdeck-darwin-amd64"
fi

for entry in "${TARGETS[@]}"; do
  IFS='/' read -r goos goarch outname <<< "${entry}"
  cgo=0
  if [[ "${HOST_OS}" == "Darwin" && "${goos}" == "darwin" && "${goarch}" == "${HOST_GOARCH}" ]]; then
    cgo=1
  fi
  build_ldflags="${LDFLAGS}"
  if [[ "${goos}" == "windows" ]]; then
    build_ldflags="${LDFLAGS} -H=windowsgui"
  fi
  echo "  -> ${goos}/${goarch} (${outname}, CGO=${cgo})"
  CGO_ENABLED="${cgo}" GOOS="${goos}" GOARCH="${goarch}" \
    go build -trimpath -ldflags="${build_ldflags}" -o "${OUT_DIR}/${outname}" ./cmd/castdeck
done

APP_DIR="${OUT_DIR}/CastDeck.app"
if [[ -f "${MAC_BIN}" ]]; then
  rm -rf "${APP_DIR}"
  mkdir -p "${APP_DIR}/Contents/MacOS" "${APP_DIR}/Contents/Resources"
  cp "${MAC_BIN}" "${APP_DIR}/Contents/MacOS/CastDeck"
  chmod +x "${APP_DIR}/Contents/MacOS/CastDeck"
  app_icon="${ROOT_DIR}/internal/server/web/assets/icon.icns"
  if [[ -f "${app_icon}" ]]; then
    cp "${app_icon}" "${APP_DIR}/Contents/Resources/icon.icns"
  fi
  cat > "${APP_DIR}/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key>
  <string>CastDeck</string>
  <key>CFBundleIconFile</key>
  <string>icon.icns</string>
  <key>CFBundleIdentifier</key>
  <string>com.lemonevo.castdeck</string>
  <key>CFBundleName</key>
  <string>CastDeck</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
  <key>LSUIElement</key>
  <true/>
</dict>
</plist>
EOF
  touch "${APP_DIR}"
  echo "  -> slim core macOS app bundle (DLNA + MPV): ${APP_DIR}"

  # Ad-hoc sign the bundle so downloaded DMGs don't report "damaged"; users can
  # still approve via System Settings > Privacy & Security > "Open Anyway".
  codesign --force --deep --sign - "${APP_DIR}"

  # Package a distributable DMG (host macOS only; hdiutil is always present).
  if [[ "${HOST_OS}" == "Darwin" ]] && command -v hdiutil >/dev/null 2>&1; then
    DMG_STAGE="${OUT_DIR}/dmg-stage"
    rm -rf "${DMG_STAGE}"
    mkdir -p "${DMG_STAGE}"
    cp -R "${APP_DIR}" "${DMG_STAGE}/"
    ln -s /Applications "${DMG_STAGE}/Applications"
    DMG_NAME="CastDeck-${VERSION}-macos-${HOST_GOARCH}.dmg"
    rm -f "${OUT_DIR}/${DMG_NAME}"
    hdiutil create -volname "CastDeck" -srcfolder "${DMG_STAGE}" \
      -ov -format UDZO "${OUT_DIR}/${DMG_NAME}" >/dev/null
    rm -rf "${DMG_STAGE}"
    echo "  -> DMG: ${OUT_DIR}/${DMG_NAME}"
  fi
fi

echo "Done. Artifacts:"
ls -lh "${OUT_DIR}"
