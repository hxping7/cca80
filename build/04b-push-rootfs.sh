#!/bin/bash
# 04b: label the rootfs image, compress, push to board (/cca80/rootfs.ext4), verify
set -e
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
B=/home/hxp/cca80
IMG=$B/buildroot/output/images/rootfs.ext2
SSH="ssh -F /home/hxp/.ssh/config -i /home/hxp/.ssh/id_ed25519 -o IdentitiesOnly=yes -o ConnectTimeout=10 cc80"

echo "=== interfaces on target (sanity)"
cat $B/buildroot/output/target/etc/network/interfaces 2>/dev/null || true
ls -la $B/buildroot/output/target/sbin/ifup $B/buildroot/output/target/sbin/ifdown 2>&1 || true

echo "=== label image"
e2label $IMG cca80root
tune2fs -l $IMG | grep -E "Filesystem volume name|Filesystem state|Block count|Block size"
e2fsck -fn $IMG >/dev/null 2>&1 && echo "e2fsck -fn: clean"

echo "=== compress"
gzip -1 -c $IMG > $B/rootfs.ext4.gz
ls -la $B/rootfs.ext4.gz
MD5RAW=$(md5sum $IMG | awk '{print $1}')
MD5GZ=$(md5sum $B/rootfs.ext4.gz | awk '{print $1}')
echo "RAW_MD5=$MD5RAW"
echo "GZ_MD5=$MD5GZ"
echo "$MD5RAW" > $B/rootfs.ext4.md5

echo "=== push to board:/cca80/rootfs.ext4.gz"
$SSH 'cat > /cca80/rootfs.ext4.gz' < $B/rootfs.ext4.gz
$SSH "sync; ls -la /cca80/rootfs.ext4.gz; md5sum /cca80/rootfs.ext4.gz"

echo "=== expand on board"
$SSH "rm -f /cca80/rootfs.ext4; gzip -dc /cca80/rootfs.ext4.gz > /cca80/rootfs.ext4 && sync && ls -la /cca80/rootfs.ext4 && md5sum /cca80/rootfs.ext4 && df -h / | tail -1"
echo "expected raw md5: $MD5RAW"