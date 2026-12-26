#!/bin/bash
# 02: build rootfs (Buildroot 2025.02.9 + Bootlin armv7-eabihf glibc toolchain)
set -e
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export FORCE_UNSAFE_CONFIGURE=1
B=/home/hxp/cca80
P=/mnt/e/work/cca80

# --- prepare overlay (native linux fs so permissions are sane) ---
rm -rf $B/overlay
cp -a $P/build/overlay $B/overlay
chmod 700 $B/overlay/root/.ssh
chmod 600 $B/overlay/root/.ssh/authorized_keys
chmod 755 $B/overlay/etc/init.d/S20resizefs $B/overlay/etc/init.d/S40wifi $B/overlay/etc/udhcpc-simple.sh

# --- kernel artifacts into /boot (p1 FAT16 12MiB is too small for 12MB zImage) ---
mkdir -p $B/overlay/boot/extlinux
cp $B/linux-6.12.y/arch/arm/boot/zImage $B/overlay/boot/zImage
cp $B/linux-6.12.y/arch/arm/boot/dts/allwinner/sun9i-a80-cubieboard4.dtb $B/overlay/boot/sun9i-a80-cubieboard4.dtb
cp $B/initramfs.cpio.gz $B/overlay/boot/initramfs.cpio.gz
cp $P/build/extlinux.conf $B/overlay/boot/extlinux/extlinux.conf
ls -la $B/overlay/boot

# --- WiFi firmware (AP6330 -> brcmfmac4330-sdio) ---
FW=$B/overlay/lib/firmware/brcm
mkdir -p $FW
cp $P/backup/fw_ap6330/fw_bcm40183b2_ag.bin $FW/brcmfmac4330-sdio.bin
for n in brcmfmac4330-sdio.txt \
         brcmfmac4330-sdio.cubietech,a80-cubieboard4.txt \
         brcmfmac4330-sdio.allwinner,sun9i-a80.txt \
         brcmfmac4330-sdio.brcm,bcm4329-fmac.txt ; do
	cp $P/backup/fw_ap6330/nvram_ap6330.txt "$FW/$n"
done
ls -la $FW

# --- buildroot ---
cd $B/buildroot
cp $P/build/buildroot_cca80_defconfig $B/cca80_defconfig
cp /home/hxp/.ssh/id_ed25519 2>/dev/null || true
make BR2_DEFCONFIG=$B/cca80_defconfig defconfig >/dev/null
make -j$(nproc) > $B/buildroot-build.log 2>&1
echo "BR_BUILD_RC=$?"
ls -la $B/buildroot/output/images/