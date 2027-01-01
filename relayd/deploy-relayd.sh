#!/bin/sh
# Run on CC-A80 as root. Stage dir defaults to /root/firerouter-relayd.
set -u
SRC=${1:-/root/firerouter-relayd}
BACKUP=/root/firerouter-relayd-backup
LOG=/root/firerouter-relayd-deploy.log
exec >>"$LOG" 2>&1
echo "=== $(date) deploy relayd from $SRC ==="

mkdir -p "$BACKUP"
mkdir -p "$BACKUP/pre-mgmt-dynamic"
for f in /etc/systemd/system/relayd.service /usr/local/sbin/firerouter-relayd-pre.sh \
         /usr/local/sbin/firerouter-relayd-guard.sh /etc/firerouter/relayd.env; do
    [ -f "$f" ] && [ ! -f "$BACKUP/pre-mgmt-dynamic/$(basename "$f")" ] && \
        cp -a "$f" "$BACKUP/pre-mgmt-dynamic/"
done
if [ ! -f "$BACKUP/20-firerouter.yaml" ]; then
    cp -a /etc/netplan/20-firerouter.yaml "$BACKUP/"
fi
if [ ! -f "$BACKUP/10-mgmt-label.conf" ]; then
    cp -a /etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf "$BACKUP/"
fi
if [ ! -f "$BACKUP/allow_wifi_bridge.conf" ]; then
    cp -a /etc/modules-load.d/allow_wifi_bridge.conf "$BACKUP/" 2>/dev/null || true
fi
if [ ! -f "$BACKUP/ip_forward" ]; then
    cat /proc/sys/net/ipv4/ip_forward > "$BACKUP/ip_forward" 2>/dev/null || echo 0 > "$BACKUP/ip_forward"
fi

install -m 0755 "$SRC/relayd" /usr/local/sbin/relayd
install -m 0755 "$SRC/firerouter-relayd-pre.sh" /usr/local/sbin/firerouter-relayd-pre.sh
install -m 0644 "$SRC/relayd.service" /etc/systemd/system/relayd.service
install -m 0644 "$SRC/99-firerouter-relayd.conf" /etc/sysctl.d/99-firerouter-relayd.conf
install -m 0755 "$SRC/rollback-relayd.sh" /usr/local/sbin/firerouter-relayd-rollback.sh
install -m 0755 "$SRC/firerouter-relayd-guard.sh" /usr/local/sbin/firerouter-relayd-guard.sh
install -m 0644 "$SRC/firerouter-relayd-guard.service" /etc/systemd/system/firerouter-relayd-guard.service
install -m 0644 "$SRC/firerouter-relayd-guard.timer" /etc/systemd/system/firerouter-relayd-guard.timer
install -m 0600 "$SRC/20-relayd.yaml" /etc/netplan/20-firerouter.yaml

# 当前管理 IP（10-mgmt-label.conf）与 relayd env 可能在面板中被用户修改：
# 重新部署时绝不使用旧备份覆盖已存在文件，只在文件不存在时初始化。
MGMT_LABEL=/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf
ENV_FILE=/etc/firerouter/relayd.env
mkdir -p /etc/systemd/network/10-netplan-br0.network.d /etc/default
if [ ! -f "$MGMT_LABEL" ]; then
    if [ -f "$BACKUP/10-mgmt-label.conf" ]; then
        install -m 0644 "$BACKUP/10-mgmt-label.conf" "$MGMT_LABEL"
    else
        printf '[Address]\nAddress=192.168.1.253/24\nLabel=br0:1\n' > "$MGMT_LABEL"
        chmod 0644 "$MGMT_LABEL"
    fi
fi
if [ ! -f "$ENV_FILE" ]; then
    MGMT_CIDR=$(sed -n -E 's/^[[:space:]]*Address=([^[:space:]]+).*/\1/p' "$MGMT_LABEL" | head -n 1)
    [ -n "$MGMT_CIDR" ] || MGMT_CIDR=192.168.1.253/24
    MGMT_IP=${MGMT_CIDR%%/*}
    printf 'MGMT_IP=%s\nMGMT_CIDR=%s\n' "$MGMT_IP" "$MGMT_CIDR" > "$ENV_FILE"
    chmod 0644 "$ENV_FILE"
fi
# shellcheck disable=SC1090
. "$ENV_FILE"
if [ -z "${MGMT_IP:-}" ] || [ -z "${MGMT_CIDR:-}" ]; then
    echo "ERROR: $ENV_FILE missing MGMT_IP/MGMT_CIDR" >&2
    exit 1
fi
mkdir -p /etc/systemd/network/10-netplan-wlan0.network.d
install -m 0644 "$SRC/10-wlan0-promisc.conf" /etc/systemd/network/10-netplan-wlan0.network.d/10-promisc.conf

sysctl -q -p /etc/sysctl.d/99-firerouter-relayd.conf || true
rm -f /etc/modules-load.d/allow_wifi_bridge.conf
systemctl daemon-reload
netplan generate

rm -f /run/firerouter-relayd-commit
systemd-run --unit=firerouter-relayd-rollback --on-active=300s --collect \
    /bin/sh /usr/local/sbin/firerouter-relayd-rollback.sh || true

# Apply network configuration. This may briefly drop SSH as wlan0 leaves br0.
netplan apply

# Wait for wlan0 DHCP and br0 current management address (from env, not hardcoded).
i=0
while [ "$i" -lt 60 ]; do
    if ip -4 addr show dev wlan0 2>/dev/null | grep -q 'inet ' && \
       ip -4 addr show dev br0 2>/dev/null | grep -Fq "inet $MGMT_CIDR "; then
        break
    fi
    i=$((i + 1))
    sleep 1
done
echo "=== current management: $MGMT_CIDR ($MGMT_IP) ==="

rmmod allow_wifi_bridge 2>/dev/null || true
systemctl enable relayd.service
systemctl enable --now firerouter-relayd-guard.timer
systemctl restart relayd.service
sleep 3
echo "=== relayd status ==="
systemctl is-active relayd.service
ip -br link show br0
ip -br link show wlan0
ip -br addr show br0
ip -br addr show wlan0
bridge link show
ip rule
ip route