#!/usr/bin/env bash
# Build standalone CastDeck plugin archives and emit a release catalog (index.json).
#
# Usage: bash scripts/build_plugins.sh [OUT_DIR]
#   OUT_DIR defaults to <repo>/dist/plugins
#
# Environment:
#   RELEASE_TAG   Git tag of the plugin release (e.g. v0.1.0). When set, asset URLs
#                 point to that tag; otherwise they point to releases/latest.
#   PLUGIN_REPO   owner/repo that hosts plugin release assets.
#                 Default: lemonevo/CastDeck-plugins
#
# This script is designed to be run from a checkout of the MAIN CastDeck source
# repo (it builds ./cmd/plugins/*). The plugin-distribution repo's CI checks out
# the main repo and calls this to produce the archives it publishes.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_DIR="${1:-${ROOT_DIR}/dist/plugins}"
LDFLAGS="-s -w"
RELEASE_TAG="${RELEASE_TAG:-}"
PLUGIN_REPO="${PLUGIN_REPO:-lemonevo/CastDeck-plugins}"
CATALOG_SRC="${ROOT_DIR}/plugin-catalog/index.json"

HOST_OS="$(uname -s)"
HOST_ARCH="$(uname -m)"
if [[ "${HOST_ARCH}" == "arm64" ]]; then
  HOST_GOARCH="arm64"
else
  HOST_GOARCH="amd64"
fi

rm -rf "${OUT_DIR}"
mkdir -p "${OUT_DIR}"

PLUGIN_SPECS=(
  "bilibili:darwin/arm64,darwin/amd64,windows/amd64,linux/amd64,linux/arm64"
  "airplay:darwin/arm64,darwin/amd64,windows/amd64,linux/amd64,linux/arm64"
  "iina:darwin/arm64,darwin/amd64"
  "potplayer:windows/amd64"
  "live:darwin/arm64,darwin/amd64,windows/amd64,linux/amd64,linux/arm64"
  "web:darwin/arm64,darwin/amd64,windows/amd64,linux/amd64,linux/arm64"
  "pifm:linux/amd64,linux/arm64"
)

echo "Building CastDeck plugins into ${OUT_DIR}..."
cd "${ROOT_DIR}"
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
    stage_dir="${OUT_DIR}/.stage-${pid}-${goos}-${goarch}"
    rm -rf "${stage_dir}"
    mkdir -p "${stage_dir}"

    build_ldflags="${LDFLAGS}"
    if [[ "${goos}" == "windows" ]]; then
      build_ldflags="${LDFLAGS} -H=windowsgui"
    fi
    echo "  -> plugin ${pid} (${goos}/${goarch})"
    CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
      go build -trimpath -ldflags="${build_ldflags}" \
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

    archive="${OUT_DIR}/castdeck-plugin-${pid}-${goos}-${goarch}.tar.gz"
    tar -czf "${archive}" -C "${stage_dir}" .
    rm -rf "${stage_dir}"
  done
done

# Generate release index.json with real SHA256 checksums and sizes.
if command -v python3 >/dev/null 2>&1 && [[ -f "${CATALOG_SRC}" ]]; then
  RELEASE_TAG="${RELEASE_TAG}" PLUGIN_REPO="${PLUGIN_REPO}" CATALOG_SRC="${CATALOG_SRC}" PLUGIN_OUT="${OUT_DIR}" python3 - <<'PY'
import hashlib, json, os
from datetime import datetime, timezone

catalog_src = os.environ["CATALOG_SRC"]
plugin_out = os.environ["PLUGIN_OUT"]
tag = os.environ.get("RELEASE_TAG", "").strip()
repo = os.environ.get("PLUGIN_REPO", "lemonevo/CastDeck-plugins").strip()
if tag:
    base = f"https://github.com/{repo}/releases/download/{tag}"
else:
    base = f"https://github.com/{repo}/releases/latest/download"

with open(catalog_src, "r", encoding="utf-8") as f:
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

echo "Done. Plugin artifacts in ${OUT_DIR}:"
ls -lh "${OUT_DIR}"
