#!/bin/bash
cd /home/hxp/cca80/u-boot
ls -la u-boot.dtb
for n in /soc@20000/mmc@1c0f000 /soc@20000/mmc@1c10000 /soc@20000/mmc@1c11000; do
  echo "== $n"
  fdtget -p u-boot.dtb $n 2>&1 | tr '\n' ' '; echo
  for p in status non-removable bus-width vmmc-supply cd-gpios pinctrl-0; do
    v=$(fdtget u-boot.dtb $n $p 2>/dev/null) && echo "  $p = $v"
  done
done
echo "=== node names under /soc@20000 matching mmc"
fdtget -l u-boot.dtb /soc@20000 | grep mmc