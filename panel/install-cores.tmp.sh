#!/usr/bin/env bash
set -euo pipefail
WORK=/tmp/cca80-cores-install
rm -rf "$WORK"
mkdir -p "$WORK"
cd "$WORK"

SB_VER="1.14.11"
SB_FILE="sing-box-${SB_VER}-linux-armv7.tar.gz"
SB_URL="https://github.com/SagerNet/sing-box/releases/download/v${SB_VER}/${SB_FILE}"
SB_SHA="a5ab2c914082f3f3c20fbb3608ffcc7fc13ca134889a0925dd46e0b64216e137"

XR_VER="v26.12.22"
XR_FILE="Xray-linux-arm32-v7a.zip"
XR_URL="https://github.com/XTLS/Xray-core/releases/download/${XR_VER}/${XR_FILE}"
XR_SHA="e3cc6a228c80c19083cb5a4499d84c060bfa27f8273af22ef88a74ca0aa3cfe6"

echo "=== download sing-box ${SB_VER} ==="
curl -fL --retry 3 --connect-timeout 15 --max-time 180 -o "$SB_FILE" "$SB_URL"
echo "${SB_SHA}  ${SB_FILE}" | sha256sum -c -
tar -xzf "$SB_FILE"
SB_BIN="$(find "$WORK" -type f -name sing-box | head -n 1)"
test -n "$SB_BIN"
install -o root -g root -m 0755 "$SB_BIN" /usr/local/bin/sing-box

echo "=== download xray ${XR_VER} ==="
curl -fL --retry 3 --connect-timeout 15 --max-time 180 -o "$XR_FILE" "$XR_URL"
echo "${XR_SHA}  ${XR_FILE}" | sha256sum -c -
unzip -l "$XR_FILE"
mkdir -p "$WORK/xray-extract"
unzip -q "$XR_FILE" -d "$WORK/xray-extract"
XR_BIN="$(find "$WORK/xray-extract" -type f -name xray | head -n 1)"
test -n "$XR_BIN"
install -o root -g root -m 0755 "$XR_BIN" /usr/local/bin/xray

echo "=== verify installed files ==="
ls -l /usr/local/bin/sing-box /usr/local/bin/xray
sha256sum /usr/local/bin/sing-box /usr/local/bin/xray
echo "=== verify as cca80 ==="
su -s /bin/sh cca80 -c '/usr/local/bin/sing-box version'
su -s /bin/sh cca80 -c '/usr/local/bin/xray version'

cd /
rm -rf "$WORK"
echo "=== temp cleaned ==="
test ! -e "$WORK" && echo "cleaned $WORK"