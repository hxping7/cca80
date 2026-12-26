#!/bin/bash
set -e
B=/home/hxp/cca80
P=/mnt/e/work/cca80
mkdir -p $B/overlay/boot/extlinux
cp $B/linux-6.12.y/arch/arm/boot/zImage $B/overlay/boot/zImage
cp $B/linux-6.12.y/arch/arm/boot/dts/allwinner/sun9i-a80-cubieboard4.dtb $B/overlay/boot/sun9i-a80-cubieboard4.dtb
cp $B/initramfs.cpio.gz $B/overlay/boot/initramfs.cpio.gz
cp $P/build/extlinux.conf $B/overlay/boot/extlinux/extlinux.conf
ls -la $B/overlay/boot $B/overlay/boot/extlinux
echo === fw/dirs
ls -la $B/overlay/lib/firmware/brcm $B/overlay/etc/init.d
echo ===BR
tail -3 $B/buildroot-build.log