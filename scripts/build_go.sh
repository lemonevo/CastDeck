#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO_DIR="${ROOT_DIR}"
OUT_DIR="${1:-${ROOT_DIR}/dist/go}"
VERSION="${MACAST_GO_VERSION:-0.8.0-go-alpha}"
LDFLAGS="-s -w"

mkdir -p "${OUT_DIR}"

TARGETS=(
  "darwin/arm64/macast-go-darwin-arm64"
  "darwin/amd64/macast-go-darwin-amd64"
  "windows/amd64/macast-go-windows-amd64.exe"
  "linux/amd64/macast-go-linux-amd64"
  "linux/arm64/macast-go-linux-arm64"
)

echo "Building CastDeck Go (${VERSION}) into ${OUT_DIR}..."
cd "${GO_DIR}"

HOST_OS="$(uname -s)"
HOST_ARCH="$(uname -m)"
if [[ "${HOST_ARCH}" == "arm64" ]]; then
  HOST_GOARCH="arm64"
  MAC_BIN="${OUT_DIR}/macast-go-darwin-arm64"
else
  HOST_GOARCH="amd64"
  MAC_BIN="${OUT_DIR}/macast-go-darwin-amd64"
fi

for entry in "${TARGETS[@]}"; do
  IFS='/' read -r goos goarch outname <<< "${entry}"
  cgo=0
  if [[ "${HOST_OS}" == "Darwin" && "${goos}" == "darwin" && "${goarch}" == "${HOST_GOARCH}" ]]; then
    cgo=1
  fi
  echo "  -> ${goos}/${goarch} (${outname}, CGO=${cgo})"
  CGO_ENABLED="${cgo}" GOOS="${goos}" GOARCH="${goarch}" \
    go build -trimpath -ldflags="${LDFLAGS}" -o "${OUT_DIR}/${outname}" ./cmd/macast
done

APP_DIR="${OUT_DIR}/CastDeck.app"
if [[ -f "${MAC_BIN}" ]]; then
  rm -rf "${APP_DIR}"
  mkdir -p "${APP_DIR}/Contents/MacOS" "${APP_DIR}/Contents/Resources" "${APP_DIR}/Contents/Helpers"
  cp "${MAC_BIN}" "${APP_DIR}/Contents/MacOS/CastDeck"
  chmod +x "${APP_DIR}/Contents/MacOS/CastDeck"
  if [[ "${HOST_OS}" == "Darwin" && -f "${ROOT_DIR}/scripts/darwin_accessory.m" ]]; then
    clang -shared -fobjc-arc -framework Cocoa -lobjc \
      -arch arm64 -arch x86_64 \
      -o "${APP_DIR}/Contents/Helpers/libuxplay_accessory.dylib" \
      "${ROOT_DIR}/scripts/darwin_accessory.m"
  fi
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
  echo "  -> macOS app bundle: ${APP_DIR}"

  # Provide a hidden background .app wrapper for uxplay. A bare binary that
  # creates a window registers as a Foreground app and shows a generic "exec"
  # icon in the Dock; running it as an LSUIElement .app avoids that while still
  # letting AppKit create the mirror window.
  UXP_REAL="$(command -v uxplay || true)"
  WRAP_DIR="${APP_DIR}/Contents/Helpers/UxPlay.app"
  if [[ -n "${UXP_REAL}" ]]; then
    mkdir -p "${WRAP_DIR}/Contents/MacOS"
    # Copy the real binary (not a symlink): AppKit only honors LSUIElement in the
    # Info.plist for a real executable inside the bundle, not a symlink out of it.
    cp -f "${UXP_REAL}" "${WRAP_DIR}/Contents/MacOS/uxplay"
    chmod +x "${WRAP_DIR}/Contents/MacOS/uxplay"
    cat > "${WRAP_DIR}/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key>
  <string>uxplay</string>
  <key>CFBundleIdentifier</key>
  <string>com.lemonevo.castdeck.uxplay</string>
  <key>CFBundleName</key>
  <string>UxPlay</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSUIElement</key>
  <true/>
</dict>
</plist>
PLIST
    echo "  -> uxplay helper app: ${WRAP_DIR} (-> ${UXP_REAL})"
  else
    echo "  !! uxplay not found on build host; AirPlay helper app not bundled"
  fi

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
