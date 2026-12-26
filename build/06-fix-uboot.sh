#!/bin/bash
set -e
cd /home/hxp/cca80/u-boot
cp -n drivers/mmc/sunxi_mmc.c drivers/mmc/sunxi_mmc.c.orig
sed -i 's/IS_ENABLED(CONFIG_MACH_SUN9I_A80)/IS_ENABLED(CONFIG_MACH_SUN9I)/' drivers/mmc/sunxi_mmc.c
grep -n "MACH_SUN9I)" drivers/mmc/sunxi_mmc.c
grep -n "USE_BOOTCOMMAND\|CONFIG_BOOTCOMMAND\|BOOTDELAY" .config || true
# set bootcommand: boot extlinux from eMMC (mmc dev 1, part 2, /boot)
sed -i 's|^CONFIG_BOOTCOMMAND=.*|CONFIG_BOOTCOMMAND="setenv devtype mmc; setenv devnum 1; setenv distro_bootpart 2; setenv prefix /boot/; run boot_extlinux"|' .config
grep -n "CONFIG_BOOTCOMMAND\|USE_BOOTCOMMAND" .config || true