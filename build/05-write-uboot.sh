#!/bin/bash
# 05: write mainline U-Boot SPL+U-Boot to eMMC offset 8KiB, verify, leave board running vendor OS
set -e
B=/home/hxp/cca80
SSH="ssh -F /home/hxp/.ssh/config -i /home/hxp/.ssh/id_ed25519 -o IdentitiesOnly=yes -o ConnectTimeout=10 cc80"

echo "=== pre-flight"
$SSH 'ls -la /cca80/u-boot-sunxi-with-spl.bin /cca80/rootfs.ext4 /boot/zImage /boot/sun9i-a80-cubieboard4.dtb /boot/initramfs.cpio.gz /boot/extlinux/extlinux.conf; md5sum /cca80/u-boot-sunxi-with-spl.bin; cat /boot/extlinux/extlinux.conf; sync'

echo "=== write u-boot to /dev/mmcblk0 at 8KiB"
$SSH 'dd if=/cca80/u-boot-sunxi-with-spl.bin of=/dev/mmcblk0 bs=8k seek=1 conv=fsync 2>&1; sync; echo dd_rc=$?'

echo "=== verify readback (first 479240 bytes of eMMC == local file)"
LOCALMD5=$(md5sum $B/u-boot/u-boot-sunxi-with-spl.bin | awk '{print $1}')
echo "local md5: $LOCALMD5"
$SSH "dd if=/dev/mmcblk0 bs=8k skip=1 count=59 2>/dev/null | head -c 479240 | md5sum; echo expected $LOCALMD5"
echo "=== verify vendor u-boot area untouched (offset ~19.2MiB still has U-Boot 20 string)"
$SSH "dd if=/dev/mmcblk0 bs=1M skip=19 count=1 2>/dev/null | strings | grep -m2 -E 'U-Boot 20|eGON' || true"
echo "=== final staging listing"
$SSH 'ls -la /cca80 /boot /boot/extlinux; sync; echo STAGED-OK'