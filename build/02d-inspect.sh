#!/bin/bash
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
B=/home/hxp/cca80
IMG=$B/buildroot/output/images/rootfs.ext2
echo "=== tune2fs"
tune2fs -l $IMG 2>/dev/null | grep -E "Filesystem volume name|Filesystem features|Filesystem state|Block count|Block size"
echo "=== target boot"
ls -la $B/buildroot/output/target/boot $B/buildroot/output/target/boot/extlinux 2>&1
echo "=== target firmware"
ls -la $B/buildroot/output/target/lib/firmware/brcm 2>&1
echo "=== target init"
ls -la $B/buildroot/output/target/sbin/init $B/buildroot/output/target/bin/busybox $B/buildroot/output/target/sbin/wpa_supplicant $B/buildroot/output/target/usr/sbin/wpa_supplicant $B/buildroot/output/target/usr/sbin/wpa_cli $B/buildroot/output/target/sbin/dropbear $B/buildroot/output/target/usr/sbin/iw $B/buildroot/output/target/usr/sbin/resize2fs 2>&1
echo "=== init scripts"
ls -la $B/buildroot/output/target/etc/init.d/ 2>&1
echo "=== inittab"
cat $B/buildroot/output/target/etc/inittab 2>&1 | head -30
echo "=== root ssh"
ls -la $B/buildroot/output/target/root/.ssh 2>&1
echo "=== wpa conf"
cat $B/buildroot/output/target/etc/wpa_supplicant.conf
echo "=== S40wifi head"
head -5 $B/buildroot/output/target/etc/init.d/S40wifi
grep -n "EXT2_LABEL" $B/buildroot/build/.config $B/buildroot/fs/ext2/Config.in 2>/dev/null | head -5