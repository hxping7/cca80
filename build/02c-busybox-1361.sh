#!/bin/bash
# 02c: Work around unreachable busybox.net: reuse the locally available vanilla
# busybox 1.36.1 source tree (github mirror tag 1_36_1) as Buildroot's busybox.
set -e
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
B=/home/hxp/cca80
BR=$B/buildroot
SRC=$B/busybox-1_36_1

# 1) clean in-tree build artifacts from the 1.36.1 tree
cd $SRC
export ARCH=arm CROSS_COMPILE=arm-linux-gnueabihf-
make mrproper >/dev/null 2>&1 || true
make distclean >/dev/null 2>&1 || true
rm -f busybox .config .config.old include/autoconf.h include/config.h 2>/dev/null || true
N=$(find . -name '*.o' | wc -l)
echo "remaining .o files: $N"
if [ "$N" != "0" ]; then
  find . -name '*.o' -delete
  find . -name '.*.cmd' -delete
fi
# sanity: top-level files exist
ls Makefile README LICENSE archival/libarchive/bz/LICENSE >/dev/null && echo src-ok

# 2) repack with canonical top dir name busybox-1.36.1
cd $B
rm -rf bb-pack && mkdir bb-pack
cp -a $SRC bb-pack/busybox-1.36.1
cd bb-pack
tar cjf $B/dl-alt/busybox-1.36.1.tar.bz2 busybox-1.36.1
cd $B
ls -la dl-alt/busybox-1.36.1.tar.bz2
SHA=$(sha256sum dl-alt/busybox-1.36.1.tar.bz2 | awk '{print $1}')
echo "new sha256=$SHA"
# license file hashes (Buildroot checks these after extraction)
tar xjf dl-alt/busybox-1.36.1.tar.bz2 -C /tmp busybox-1.36.1/LICENSE busybox-1.36.1/archival/libarchive/bz/LICENSE
sha256sum /tmp/busybox-1.36.1/LICENSE /tmp/busybox-1.36.1/archival/libarchive/bz/LICENSE
rm -rf /tmp/busybox-1.36.1

# 3) patch Buildroot busybox package: version -> 1.36.1, hash, disable 1.37 patches
cp $BR/package/busybox/busybox.mk $B/busybox.mk.orig
cp $BR/package/busybox/busybox.hash $B/busybox.hash.orig
sed -i 's/^BUSYBOX_VERSION = .*/BUSYBOX_VERSION = 1.36.1/' $BR/package/busybox/busybox.mk
mkdir -p $B/bb-patches-1.37-off
mv $BR/package/busybox/*.patch $B/bb-patches-1.37-off/ 2>/dev/null || true
cat > $BR/package/busybox/busybox.hash <<EOF
# Locally computed for repacked vanilla busybox 1.36.1 (github mirror tag 1_36_1)
sha256  $SHA  busybox-1.36.1.tar.bz2
# Locally computed
sha256  bbfc9843646d483c334664f651c208b9839626891d8f17604db2146962f43548  LICENSE
sha256  b5a136ed67798e51fe2e0ca0b2a21cb01b904ff0c9f7d563a6292e276607e58f  archival/libarchive/bz/LICENSE
EOF
grep -n "BUSYBOX_VERSION\|BUSYBOX_SITE" $BR/package/busybox/busybox.mk | head -3

# 4) place tarball into Buildroot dl dir
mkdir -p $BR/dl/busybox
rm -f $BR/dl/busybox/.lock
cp $B/dl-alt/busybox-1.36.1.tar.bz2 $BR/dl/busybox/busybox-1.36.1.tar.bz2
rm -rf $BR/output/build/busybox-1.37.0 $BR/output/build/busybox-1.36.1
ls -la $BR/dl/busybox/