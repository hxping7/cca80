#!/bin/bash
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
BB=/home/hxp/cca80/buildroot/output/build/busybox-1.36.1
echo "=== busybox applets needed"
grep -E "^CONFIG_(IP|UDHCPC|UDHCPC_DEFAULT_SCRIPT|SEQ|KILLALL|GREP|SLEEP|MDEV|SYSLOGD|KLOGD|CROND|FIND|AWK|SED|CMP|MD5SUM|TAR|GZIP|HOSTNAME|IFCONFIG|ROUTE|PING|WGET|NPROC|DATE|DF|FREE|LS|CAT|ECHO|SED|DD|STAT|BLKID|SWITCH_ROOT)=" $BB/.config | sort
echo "=== target /etc/network"
find /home/hxp/cca80/buildroot/output/target/etc/network -maxdepth 2 | head -20
echo "=== target inittab tail"
tail -15 /home/hxp/cca80/buildroot/output/target/etc/inittab
echo "=== target default dropbear"
cat /home/hxp/cca80/buildroot/output/target/etc/default/dropbear 2>/dev/null
echo "=== target root dir"
ls -la /home/hxp/cca80/buildroot/output/target/root /home/hxp/cca80/buildroot/output/target/root/.ssh
echo "=== target shadow"
cat /home/hxp/cca80/buildroot/output/target/etc/shadow