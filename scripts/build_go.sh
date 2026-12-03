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
  echo "  -> ${goos}/${goarch} (${outname}, CGO=${cgo})"
  CGO_ENABLED="${cgo}" GOOS="${goos}" GOARCH="${goarch}" \
    go build -trimpath -ldflags="${LDFLAGS}" -o "${OUT_DIR}/${outname}" ./cmd/castdeck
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

# Build standalone downloadable plugin archives into ${OUT_DIR}/plugins/
PLUGIN_OUT="${OUT_DIR}/plugins"
rm -rf "${PLUGIN_OUT}"
mkdir -p "${PLUGIN_OUT}"

PLUGIN_SPECS=(
  "bilibili:darwin/arm64,darwin/amd64,windows/amd64,linux/amd64,linux/arm64"
  "airplay:darwin/arm64,darwin/amd64,windows/amd64,linux/amd64,linux/arm64"
  "iina:darwin/arm64,darwin/amd64"
  "potplayer:windows/amd64"
  "live:darwin/arm64,darwin/amd64,windows/amd64,linux/amd64,linux/arm64"
  "web:darwin/arm64,darwin/amd64,windows/amd64,linux/amd64,linux/arm64"
  "pifm:linux/amd64,linux/arm64"
)

echo "Building standalone CastDeck plugins into ${PLUGIN_OUT}..."
for spec in "${PLUGIN_SPECS[@]}"; do
  pid="${spec%%:*}"
  targets_csv="${spec#*:}"
  IFS=',' read -ra ptargets <<< "${targets_csv}"
  for t in "${ptargets[@]}"; do
    goos="${t%%/*}"
    goarch="${t#*/}"
    ext=""
    if [[ "${goos}" == "windows" ]]; then
      ext=".exe"
    fi
    bin_name="castdeck-plugin-${pid}${ext}"
    stage_dir="${PLUGIN_OUT}/.stage-${pid}-${goos}-${goarch}"
    rm -rf "${stage_dir}"
    mkdir -p "${stage_dir}"

    echo "  -> plugin ${pid} (${goos}/${goarch})"
    CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
      go build -trimpath -ldflags="${LDFLAGS}" \
      -o "${stage_dir}/${bin_name}" "./cmd/plugins/castdeck-plugin-${pid}"

    # Bundle macOS UxPlay helper app & accessory dylib inside the AirPlay plugin archive
    # so uninstalling the AirPlay plugin removes them completely and frees disk space.
    if [[ "${pid}" == "airplay" && "${goos}" == "darwin" && "${HOST_OS}" == "Darwin" ]]; then
      if [[ -f "${ROOT_DIR}/scripts/darwin_accessory.m" ]]; then
        clang -shared -fobjc-arc -framework Cocoa -lobjc \
          -arch arm64 -arch x86_64 \
          -o "${stage_dir}/libuxplay_accessory.dylib" \
          "${ROOT_DIR}/scripts/darwin_accessory.m"
      fi
      if [[ "${goarch}" == "${HOST_GOARCH}" ]]; then
        UXP_REAL="$(command -v uxplay || true)"
        if [[ -n "${UXP_REAL}" ]]; then
          WRAP_DIR="${stage_dir}/UxPlay.app"
          mkdir -p "${WRAP_DIR}/Contents/MacOS"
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
          echo "     + bundled UxPlay.app inside airplay plugin (${goos}/${goarch})"
        fi
      fi
    fi

    archive="${PLUGIN_OUT}/castdeck-plugin-${pid}-${goos}-${goarch}.tar.gz"
    tar -czf "${archive}" -C "${stage_dir}" .
    rm -rf "${stage_dir}"
  done
done

# Generate release plugins/index.json with real SHA256 checksums and sizes
if command -v python3 >/dev/null 2>&1 && [[ -f "${ROOT_DIR}/plugins/index.json" ]]; then
  RELEASE_TAG="${RELEASE_TAG:-}" ROOT_DIR="${ROOT_DIR}" PLUGIN_OUT="${PLUGIN_OUT}" python3 - <<'PY'
import hashlib, json, os
from datetime import datetime, timezone

root = os.environ["ROOT_DIR"]
plugin_out = os.environ["PLUGIN_OUT"]
tag = os.environ.get("RELEASE_TAG", "").strip()
scheme = "https"
host = "github.com"
if tag:
    base = f"{scheme}://{host}/lemonevo/CastDeck/releases/download/{tag}"
else:
    base = f"{scheme}://{host}/lemonevo/CastDeck/releases/latest/download"

with open(os.path.join(root, "plugins", "index.json"), "r", encoding="utf-8") as f:
    cat = json.load(f)

cat["updated_at"] = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
for p in cat.get("plugins", []):
    pid = p["id"]
    for key, asset in p.get("assets", {}).items():
        goos, goarch = key.split("/", 1)
        fname = f"castdeck-plugin-{pid}-{goos}-{goarch}.tar.gz"
        fpath = os.path.join(plugin_out, fname)
        asset["url"] = f"{base}/{fname}"
        if os.path.isfile(fpath):
            h = hashlib.sha256()
            with open(fpath, "rb") as af:
                for chunk in iter(lambda: af.read(65536), b""):
                    h.update(chunk)
            asset["sha256"] = h.hexdigest()
            asset["size"] = os.path.getsize(fpath)

out_index = os.path.join(plugin_out, "index.json")
with open(out_index, "w", encoding="utf-8") as f:
    json.dump(cat, f, ensure_ascii=False, indent=2)
    f.write("\n")
print("  -> generated plugin catalog:", out_index)
PY
fi

echo "Done. Artifacts:"
ls -lh "${OUT_DIR}"
ls -lh "${PLUGIN_OUT}"
