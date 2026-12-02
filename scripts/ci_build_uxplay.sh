#!/usr/bin/env bash
# Build UxPlay from source on a macOS GitHub runner and install it to a prefix
# so scripts/build_go.sh can bundle it into the .app/DMG.
#
# Usage: scripts/ci_build_uxplay.sh <install_prefix>
set -euo pipefail

PREFIX="${1:-/opt/homebrew}"
UXPLAY_REF="${UXPLAY_REF:-v1.73.7}"

echo "Installing UxPlay build dependencies via Homebrew..."
brew install cmake pkg-config libplist openssl@3 gstreamer

WORK="$(mktemp -d)"
trap 'rm -rf "${WORK}"' EXIT
cd "${WORK}"

echo "Cloning UxPlay (${UXPLAY_REF})..."
git clone --depth 1 --branch "${UXPLAY_REF}" https://github.com/FDH2/UxPlay.git
cd UxPlay
mkdir -p build && cd build
cmake -DCMAKE_INSTALL_PREFIX="${PREFIX}" \
      -DOPENSSL_ROOT_DIR="$(brew --prefix openssl@3)" ..
make -j"$(sysctl -n hw.ncpu)"
make install

echo "Installed uxplay:"
"${PREFIX}/bin/uxplay" -h 2>&1 | head -3 || true
