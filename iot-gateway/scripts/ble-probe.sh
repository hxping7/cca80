#!/bin/sh
# ble-probe.sh — upload the cross-compiled bleprobe to the board and run it.
# Requires a previously built .scratch/bleprobe-armv7 (GOOS=linux GOARCH=arm GOARM=7).
#
# Usage:
#   BLE_HOST=192.168.1.253 ./scripts/ble-probe.sh status
#   ./scripts/ble-probe.sh scan -sec 8
#   ./scripts/ble-probe.sh read 20:23:07:38:EB:5B
set -u

BLE_HOST=${BLE_HOST:-192.168.1.253}
BLE_USER=${BLE_USER:-root}
REPO=/mnt/e/work/cca80/iot-gateway
BIN="$REPO/.scratch/bleprobe-armv7"

action=${1:-status}
shift || true

wsl -d Ubuntu-22.04 -- bash -lc "scp -i ~/.ssh/id_ed25519 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null '$BIN' ${BLE_USER}@${BLE_HOST}:/tmp/bleprobe" || exit 1
wsl -d Ubuntu-22.04 -- bash -lc "ssh -i ~/.ssh/id_ed25519 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null ${BLE_USER}@${BLE_HOST} '/tmp/bleprobe -${action} $*'"
