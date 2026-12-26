#!/bin/bash
# 01: patch DT (WiFi node) + configure + build Linux 6.12.y for CC-A80
set -e
cd /home/hxp/cca80/linux-6.12.y
export ARCH=arm CROSS_COMPILE=arm-linux-gnueabihf-

DTS=arch/arm/boot/dts/allwinner/sun9i-a80-cubieboard4.dts
if ! grep -q 'wifi@1' "$DTS"; then
	cat >> "$DTS" <<'EOF'

/*
 * AP6330 (BCM4330) SDIO WiFi on mmc1. No OOB interrupt line described,
 * so brcmfmac uses SDIO in-band / polling operation.
 */
&mmc1 {
	wifi@1 {
		reg = <1>;
		compatible = "brcm,bcm4329-fmac";
	};
};
EOF
fi

make multi_v7_defconfig >/dev/null
scripts/kconfig/merge_config.sh -m .config /mnt/e/work/cca80/build/cca80.fragment | tail -3
make olddefconfig >/dev/null
echo "=== key config ==="
grep -E "^(CONFIG_ARM_LPAE|CONFIG_MACH_SUN9I|CONFIG_ARCH_SUNXI|CONFIG_ARCH_SUNXI_MC_SMP|CONFIG_BRCMFMAC|CONFIG_BRCMFMAC_SDIO|CONFIG_DWMAC_SUNXI|CONFIG_STMMAC_ETH|CONFIG_RTC_DRV_AC100|CONFIG_MFD_AC100|CONFIG_SUNXI_RSB|CONFIG_SERIAL_8250_DW|CONFIG_DRM_SUN4I|CONFIG_BLK_DEV_INITRD|CONFIG_RD_GZIP|CONFIG_PINCTRL_SUN9I_A80|CONFIG_MFD_AXP20X_RSB|CONFIG_REGULATOR_AXP20X|CONFIG_PHY_SUN4I_USB|CONFIG_EXT4_FS|CONFIG_DEVTMPFS_MOUNT)=" .config || true
make -j$(nproc) zImage dtbs > /home/hxp/cca80/kernel-build.log 2>&1
echo "KERNEL_BUILD_RC=$?"
ls -la arch/arm/boot/zImage arch/arm/boot/dts/allwinner/sun9i-a80-cubieboard4.dtb