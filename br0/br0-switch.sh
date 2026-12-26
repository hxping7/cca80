#!/bin/bash
# Installed at /tmp/br0-switch.sh and run by systemd-run so it survives SSH loss.
# A separate rollback timer (/tmp/br0-rollback.sh, 90s) is armed before starting.
exec > /tmp/br0-switch.log 2>&1
echo "=== br0 switch start $(date) ==="
set -x

BACKUP=/root/cca80-net-backup
if [ ! -f "$BACKUP/20-wifi-cca80.yaml" ]; then
  echo "missing backup in $BACKUP; abort"
  exit 1
fi

# make sure module is loaded and wlan0 can be enslaved
insmod /lib/modules/6.12.123-legacy-sunxi/extra/allow_wifi_bridge.ko 2>/dev/null || true
lsmod | grep allow_wifi_bridge
echo "allow_wifi_bridge" > /etc/modules-load.d/allow_wifi_bridge.conf
chmod 644 /etc/modules-load.d/allow_wifi_bridge.conf

# install netplan + drop-in
cp -a /tmp/20-br0-cca80.yaml /etc/netplan/20-br0-cca80.yaml
chmod 600 /etc/netplan/20-br0-cca80.yaml
rm -f /etc/netplan/10-dhcp-all-interfaces.yaml /etc/netplan/20-wifi-cca80.yaml
mkdir -p /etc/systemd/network/10-netplan-br0.network.d
cp -a /tmp/10-mgmt-label.conf /etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf
chmod 644 /etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf

echo "--- netplan generate ---"
netplan generate; rc=$?; echo "generate_rc=$rc"
if [ $rc -ne 0 ]; then
  echo "netplan generate failed; restoring backup"
  cp -a "$BACKUP"/10-dhcp-all-interfaces.yaml "$BACKUP"/20-wifi-cca80.yaml /etc/netplan/
  rm -f /etc/netplan/20-br0-cca80.yaml
  netplan generate
  exit 1
fi
echo "--- generated wlan0/br0 ---"
cat /run/systemd/network/10-netplan-wlan0.network
echo ---
cat /run/systemd/network/10-netplan-br0.network
echo ---
cat /run/systemd/network/10-netplan-br0.netdev

echo "--- netplan apply ---"
netplan apply
echo "apply_rc=$?"
sleep 12

echo "--- after apply ---"
ip -br a
bridge link show
ip -o addr show dev br0
ip route
iw dev wlan0 link | head -5
ping -c 2 -W 2 192.168.1.254; echo "ping_gw=$?"
getent hosts baidu.com; echo "dns_rc=$?"
echo "=== br0 switch end $(date) ==="