#!/bin/sh
# Roll back to the previous br0 (wlan0+eth0 + allow_wifi_bridge) configuration.
[ -e /run/firerouter-relayd-commit ] && exit 0
BACKUP=/root/firerouter-relayd-backup
LOG=/root/firerouter-relayd-rollback.log
exec >>"$LOG" 2>&1
echo "=== $(date) rollback relayd ==="
set -x

systemctl disable --now relayd.service 2>/dev/null || true
systemctl disable --now firerouter-relayd-guard.timer 2>/dev/null || true
rm -f /etc/systemd/system/relayd.service
rm -f /etc/systemd/system/firerouter-relayd-guard.service /etc/systemd/system/firerouter-relayd-guard.timer
rm -f /usr/local/sbin/firerouter-relayd-guard.sh
rm -f /etc/sysctl.d/99-firerouter-relayd.conf
rm -f /etc/modules-load.d/allow_wifi_bridge.conf
rm -f /etc/systemd/network/10-netplan-wlan0.network.d/10-promisc.conf

[ -f "$BACKUP/20-firerouter.yaml" ] && \
    install -m 0600 "$BACKUP/20-firerouter.yaml" /etc/netplan/20-firerouter.yaml
[ -f "$BACKUP/10-mgmt-label.conf" ] && \
    install -m 0644 "$BACKUP/10-mgmt-label.conf" /etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf
[ -f "$BACKUP/allow_wifi_bridge.conf" ] && \
    install -m 0644 "$BACKUP/allow_wifi_bridge.conf" /etc/modules-load.d/allow_wifi_bridge.conf

modprobe allow_wifi_bridge 2>/dev/null || true
if [ -f "$BACKUP/ip_forward" ]; then
    sysctl -q -w "net.ipv4.ip_forward=$(cat "$BACKUP/ip_forward")" 2>/dev/null || true
fi
systemctl daemon-reload
netplan generate && netplan apply
ip link del ccadummy0 2>/dev/null || true
echo "=== rollback applied ==="