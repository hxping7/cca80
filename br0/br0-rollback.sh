#!/bin/bash
# Emergency rollback: restore original netplan + remove module load config.
exec >> /tmp/br0-switch.log 2>&1
echo "=== br0 ROLLBACK $(date) ==="

BACKUP=/root/cca80-net-backup
rm -f /etc/netplan/20-br0-cca80.yaml
cp -a "$BACKUP"/10-dhcp-all-interfaces.yaml "$BACKUP"/20-wifi-cca80.yaml /etc/netplan/ 2>/dev/null
chmod 600 /etc/netplan/*.yaml 2>/dev/null
rm -rf /etc/systemd/network/10-netplan-br0.network.d
rm -f /etc/modules-load.d/allow_wifi_bridge.conf
rm -f /lib/modules/6.12.123-legacy-sunxi/extra/allow_wifi_bridge.ko

ip link set dev wlan0 nomaster 2>/dev/null
ip link set dev eth0 nomaster 2>/dev/null
ip link del dev br0 2>/dev/null
rmmod allow_wifi_bridge 2>/dev/null

netplan generate 2>&1
netplan apply 2>&1
sleep 6
ip -br a
iw dev wlan0 link | head -5
echo "=== br0 ROLLBACK end $(date) ==="