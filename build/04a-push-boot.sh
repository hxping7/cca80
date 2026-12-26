#!/bin/bash
# 04a: push kernel artifacts to the board's old rootfs (/boot on eMMC p2, ext4)
set -e
B=/home/hxp/cca80
P=/mnt/e/work/cca80
SSH="ssh -F /home/hxp/.ssh/config -i /home/hxp/.ssh/id_ed25519 -o IdentitiesOnly=yes -o ConnectTimeout=10 cc80"

$SSH 'mkdir -p /boot/extlinux /cca80; df -h / | tail -1'
$SSH 'cat > /boot/zImage'                         < $B/linux-6.12.y/arch/arm/boot/zImage
$SSH 'cat > /boot/sun9i-a80-cubieboard4.dtb'      < $B/linux-6.12.y/arch/arm/boot/dts/allwinner/sun9i-a80-cubieboard4.dtb
$SSH 'cat > /boot/initramfs.cpio.gz'              < $B/initramfs.cpio.gz
$SSH 'cat > /boot/extlinux/extlinux.conf'         < $P/build/extlinux.conf
$SSH 'cat > /cca80/u-boot-sunxi-with-spl.bin'     < $B/u-boot/u-boot-sunxi-with-spl.bin
$SSH 'sync; ls -la /boot /boot/extlinux /cca80; md5sum /boot/zImage /boot/sun9i-a80-cubieboard4.dtb /boot/initramfs.cpio.gz /cca80/u-boot-sunxi-with-spl.bin'
echo === local md5
md5sum $B/linux-6.12.y/arch/arm/boot/zImage $B/linux-6.12.y/arch/arm/boot/dts/allwinner/sun9i-a80-cubieboard4.dtb $B/initramfs.cpio.gz $B/u-boot/u-boot-sunxi-with-spl.bin