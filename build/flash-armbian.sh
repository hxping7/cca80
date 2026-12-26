#!/bin/bash
IMG=/home/hxp/cca80/armbian-build/output/images/Armbian-unofficial_27.02.0-trunk_Cubieboard4_trixie_legacy_6.12.123_minimal.img
echo "host md5: $(md5sum "$IMG" | cut -d' ' -f1)"
echo "start $(date +%T)"
time ssh -F /home/hxp/.ssh/config -i /home/hxp/.ssh/id_ed25519 -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o ConnectTimeout=10 root@192.168.1.44 '
mount -o remount,ro / 2>&1
echo "root mount: $(grep " / " /proc/mounts | cut -d" " -f1-4)"
dd of=/dev/mmcblk2 bs=4M conv=fsync 2>/tmp/dd.err
sync
echo DD_DONE
cat /tmp/dd.err
echo "board md5: $(dd if=/dev/mmcblk2 bs=4M count=368 2>/dev/null | md5sum | cut -d" " -f1)"
' < "$IMG"
echo "rc=$? end $(date +%T)"