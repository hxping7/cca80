#!/bin/bash
# IMPORTANT: after verify passes, cut power and re-power (cold boot). DO NOT telinit 6 / poweroff after dd:
# old mounted ext4 commits its stale superblock on put_super and clobbers the freshly written primary superblock
# (initramfs fsck then fails with 'superblock 1870848 vs device 510822'). Recovery: U-Boot console=ttyS0 manual boot + fsck.ext4 -y -b 32768 /dev/mmcblk2p1
set -uo pipefail
IMG=/home/hxp/cca80/final/cca80-work.img
SSH="ssh -F /home/hxp/.ssh/config -i /home/hxp/.ssh/id_ed25519 -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 -o ServerAliveInterval=15 root@192.168.1.253"
SIZE=$(stat -c %s $IMG); echo "IMG size=$SIZE md5=$(md5sum $IMG | cut -d' ' -f1)"
echo "start $(date +%T)"
set -o pipefail
gzip -1 -c "$IMG" | $SSH 'sync; mount -o remount,ro /; echo REMOUNT_RC=$?; gzip -d | dd of=/dev/mmcblk2 bs=4M conv=fsync 2>/tmp/dd.err; echo DD_RC=$?; cat /tmp/dd.err; rm -f /tmp/dd.err; sync; echo WRITE_DONE; ( dd if=/dev/mmcblk2 bs=1M count=1999 2>/dev/null; dd if=/dev/mmcblk2 bs=512 skip=4093952 count=816 2>/dev/null ) | md5sum | sed "s/^/BOARD_READBACK_MD5=/"'
echo "FLASH_PIPE_RC=$? end $(date +%T)"