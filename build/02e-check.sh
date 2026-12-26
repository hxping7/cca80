#!/bin/bash
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
T=/home/hxp/cca80/buildroot/output/target
echo "=== bins"
for f in sbin/dropbear usr/sbin/dropbear usr/bin/dropbear sbin/resize2fs usr/sbin/resize2fs usr/sbin/e2fsck sbin/e2fsck usr/sbin/wpa_supplicant usr/sbin/wpa_cli usr/sbin/iw usr/bin/ssh usr/bin/scp usr/bin/nc usr/bin/ethtool usr/bin/lsusb bin/busybox bin/sh sbin/init; do
  if [ -e "$T/$f" ] || [ -L "$T/$f" ]; then ls -la "$T/$f"; fi
done
echo "=== etc"
ls -la $T/etc | head -40
echo "=== S40network"
cat $T/etc/init.d/S40network 2>/dev/null
echo "=== S50dropbear"
sed -n 1,45p $T/etc/init.d/S50dropbear 2>/dev/null
echo "=== fstab"
cat $T/etc/fstab
echo "=== passwd"
cat $T/etc/passwd
echo "=== libs"
ls $T/lib | tr '\n' ' '; echo
ls $T/lib/ld-* 2>/dev/null
echo "=== image"
ls -la /home/hxp/cca80/buildroot/output/images/
du -sh $T