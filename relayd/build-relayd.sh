#!/bin/bash
# Build OpenWrt relayd (with minimal libubox uloop) for CC-A80 armhf.
# Run inside WSL (root): bash build/relayd/build-relayd.sh
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
BASE="${RELAYD_BUILD_DIR:-${HOME:-/root}/.cache/firerouter/relayd-build}"
OUT="${RELAYD_OUT:-$PROJECT_DIR/relayd/relayd}"
mkdir -p "$BASE" "$(dirname "$OUT")"
cd "$BASE"
command -v arm-linux-gnueabihf-gcc >/dev/null 2>&1 || { echo "ERROR: 缺少 arm-linux-gnueabihf-gcc（apt-get install gcc-arm-linux-gnueabihf）" >&2; exit 1; }

[ -d relayd-src ] || git clone --depth 1 https://github.com/openwrt/relayd.git relayd-src
[ -d libubox-src ] || git clone --depth 1 https://github.com/openwrt/libubox.git libubox-src

rm -rf build
mkdir -p build/include
ln -s "$BASE/libubox-src" build/include/libubox

arm-linux-gnueabihf-gcc -Os -Wall -std=gnu99 -I"$BASE/build/include" \
  relayd-src/main.c relayd-src/dhcp.c relayd-src/route.c libubox-src/uloop.c \
  -o build/relayd

cp build/relayd "$OUT"
ls -l "$OUT"
file "$OUT"