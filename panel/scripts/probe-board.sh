#!/bin/bash
echo ===DATE===; date
echo ===OS===; grep PRETTY /etc/os-release
echo ===MEM===; free -m
echo ===DISK===; df -h /
echo ===TOOLS===
for c in nmcli iw wpa_cli wpa_supplicant netplan bluetoothctl aplay pactl mpv ffplay xray sing-box ufw nft iptables curl jq sqlite3 gcc systemd-run sudo; do printf "%-16s" "$c"; command -v "$c" || echo -; done
echo ===NET===; ls -l /etc/netplan
for f in /etc/netplan/*.yaml; do echo "### $f"; cat "$f"; done
echo ===DROPINS===
find /etc/systemd/network -maxdepth 2 -type f -name '*.conf' -print -exec cat {} \;
echo ===BT===; bluetoothctl show 2>&1 | head -15
echo ===SOUND===; cat /proc/asound/cards 2>&1; ls -l /dev/snd 2>&1 || true
echo ===USB===; lsblk -o NAME,SIZE,MOUNTPOINT,FSTYPE
echo ===PORTS===; ss -lntp | head -20
echo ===SVC===; systemctl is-active relayd firerouter-relayd-guard.timer
echo ===MEM===; cat /proc/meminfo | head -6
echo ===CPU===; cat /proc/loadavg; cat /sys/class/thermal/thermal_zone0/temp 2>/dev/null || true
echo ===USBINFO===; lsusb
echo ===USERS===; id cca80 2>/dev/null || true
echo ===DONE===