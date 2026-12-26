#!/bin/bash
IMG=/home/hxp/cca80/armbian-build/output/images/Armbian-unofficial_27.02.0-trunk_Cubieboard4_trixie_legacy_6.12.123_minimal.img
SSH="ssh -F /home/hxp/.ssh/config -i /home/hxp/.ssh/id_ed25519 -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 root@192.168.1.45"
read -r -d '' RC <<'EOC'
sync
mount -o remount,ro /
echo "REMOUNT_RC=$?"
/tmp/busybox grep ' / ' /proc/mounts
/tmp/busybox dd of=/dev/mmcblk2 bs=4M conv=fsync 2>/tmp/dd.err
/tmp/busybox sync
echo DD_DONE
/tmp/busybox cat /tmp/dd.err
echo -n "board md5: "
/tmp/busybox dd if=/dev/mmcblk2 bs=4M count=368 2>/dev/null | /tmp/busybox md5sum
EOC
echo "host md5: $(md5sum "$IMG" | cut -d' ' -f1)"
echo "start $(date +%T)"
time $SSH "$RC" < "$IMG"
echo "rc=$? end $(date +%T)"