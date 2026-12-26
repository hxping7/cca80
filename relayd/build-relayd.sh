#!/bin/bash
# Build OpenWrt relayd (with minimal libubox uloop) for CC-A80 armhf.
# Run inside WSL: bash /mnt/e/work/cca80/relayd/build-relayd.sh
set -euo pipefail

BASE=/home/hxp/relayd-build
OUT=/mnt/e/work/cca80/relayd/relayd
mkdir -p "$BASE"
cd "$BASE"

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