#!/bin/bash
# Flash a CC-A80 image to eMMC over SSH.
#
# IMPORTANT: after the board readback md5 matches the image md5, cut power and
# re-power (cold boot). DO NOT run telinit 6 / poweroff / reboot after dd: the
# old mounted ext4 commits its stale superblock on put_super and clobbers the
# freshly written primary superblock (initramfs fsck then fails with
# 'superblock ... vs device ...').
#
# The eMMC device name is detected from the running root filesystem
# (/dev/mmcblk1p1 or /dev/mmcblk2p1 depending on MMC probe order); do not
# hardcode it.
#
# Usage:
#   [IMG=/path/to/cca80.img] [BOARD=root@192.168.1.253] \
#   [SSH_KEY=~/.ssh/id_ed25519] [SSH_CONFIG=~/.ssh/config] \
#   bash build/flash-final.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
IMG="${IMG:-$ROOT/armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img}"
BOARD="${BOARD:-root@192.168.1.253}"
SSH_KEY="${SSH_KEY:-$HOME/.ssh/id_ed25519}"
SSH_CONFIG="${SSH_CONFIG:-$HOME/.ssh/config}"

[ -f "$IMG" ] || { echo "FLASH_ERROR image not found: $IMG (set IMG=...)" >&2; exit 1; }
[ -f "$SSH_KEY" ] || { echo "FLASH_ERROR ssh key not found: $SSH_KEY (set SSH_KEY=...)" >&2; exit 1; }

SIZE=$(stat -c %s "$IMG")
EXPECT_MD5=$(md5sum "$IMG" | cut -d' ' -f1)
echo "IMG=$IMG"
echo "IMG_SIZE=$SIZE"
echo "IMG_MD5=$EXPECT_MD5"

SSH_OPTS=(-i "$SSH_KEY" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no \
  -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 -o ServerAliveInterval=15)
if [ -f "$SSH_CONFIG" ]; then
  SSH_OPTS=(-F "$SSH_CONFIG" "${SSH_OPTS[@]}")
fi

REMOTE=$(cat <<'EOS'
set -u
ROOT=$(findmnt -no SOURCE / 2>/dev/null || true)
case "$ROOT" in
  /dev/mmcblk*p[0-9]*) EMMC=${ROOT%p[0-9]*} ;;
  *) echo "FLASH_ERROR unexpected root device: $ROOT"; exit 1 ;;
esac
[ -b "$EMMC" ] || { echo "FLASH_ERROR eMMC block device missing: $EMMC"; exit 1; }
echo "ROOT_DEV=$ROOT"
echo "EMMC_DEV=$EMMC"
# Open write handles on / (e.g. cca80-iot sqlite WAL / panel data) make
# remount read-only fail with "mount point is busy". Stop those services first.
for svc in cca80-iot.service cca80-panel.service; do
  systemctl stop "$svc" 2>/dev/null || true
done
sync
sleep 1
mount -o remount,ro / || { echo "FLASH_ERROR remount ro failed"; exit 1; }
echo SRC_REMOUNT_RO=0
gzip -dc | dd of="$EMMC" bs=4M conv=fsync
DD_RC=$?
echo "DD_RC=$DD_RC"
sync
echo WRITE_DONE
[ "$DD_RC" -eq 0 ] || exit 1
head -c __SIZE__ "$EMMC" | md5sum | sed "s/^/BOARD_READBACK_MD5=/"
EOS
)
REMOTE="${REMOTE/__SIZE__/$SIZE}"

TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT
set -o pipefail
echo "start $(date +%T)"
if ! gzip -1 -c "$IMG" | ssh "${SSH_OPTS[@]}" "$BOARD" "$REMOTE" | tee "$TMP"; then
  echo "FLASH_ERROR ssh/dd pipeline failed" >&2
  exit 1
fi
echo "end $(date +%T)"

GOT_MD5=$(sed -n 's/^BOARD_READBACK_MD5=\([0-9a-fA-F]*\).*/\1/p' "$TMP" | tail -n 1 | tr 'A-F' 'a-f')
if [ "$GOT_MD5" != "$EXPECT_MD5" ]; then
  echo "FLASH_ERROR readback md5 mismatch: got '${GOT_MD5:-<none>}', want $EXPECT_MD5" >&2
  exit 1
fi
echo "FLASH_OK readback md5 matches $EXPECT_MD5"
echo "NOW CUT POWER AND REPOWER (cold boot). Do NOT run reboot/poweroff/telinit 6."