#!/bin/bash
# 03: static busybox + stage-2 initramfs (cpio.gz)
set -e
B=/home/hxp/cca80
P=/mnt/e/work/cca80
cd $B
if [ ! -d busybox-1_36_1 ]; then
	curl -sL -o busybox.tar.gz https://github.com/mirror/busybox/archive/refs/tags/1_36_1.tar.gz
	tar xzf busybox.tar.gz
	rm -f busybox.tar.gz
fi
cd $B/busybox-1_36_1
export ARCH=arm CROSS_COMPILE=arm-linux-gnueabihf-
make defconfig >/dev/null
sed -i 's/^# CONFIG_STATIC is not set/CONFIG_STATIC=y/' .config
sed -i 's/^CONFIG_TC=y/# CONFIG_TC is not set/' .config
make oldconfig </dev/null >/dev/null 2>&1 || true
grep -E "^CONFIG_STATIC=" .config
make -j$(nproc) >/dev/null 2>&1
file busybox | cut -c1-120

rm -rf $B/initramfs-root
mkdir -p $B/initramfs-root/bin
cp busybox $B/initramfs-root/bin/busybox
cp $P/build/initramfs/init $B/initramfs-root/init
chmod 755 $B/initramfs-root/init $B/initramfs-root/bin/busybox
cd $B/initramfs-root
find . | cpio -o -H newc 2>/dev/null | gzip -9 > $B/initramfs.cpio.gz
ls -la $B/initramfs.cpio.gz