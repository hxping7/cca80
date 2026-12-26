#!/bin/sh
# CC-A80 首启兜底：确保 br0 上持有当前管理地址（来自 /etc/default/cca80-relayd 的 MGMT_CIDR）。
# 正常情况下 systemd-networkd 通过 10-netplan-br0.network.d/10-mgmt-label.conf 下发管理地址；
# 若 drop-in 未生效或 br0 就绪较慢，本脚本在 cca80-setup-dhcp / relayd 之前直接补齐地址，
# 保证首次启动时网口 http://192.168.1.253/ 可达（之后 panel 的 mgmt-set 仍以
# 10-mgmt-label.conf 为权威，并同步更新 /etc/default/cca80-relayd）。
set -u

ENV_FILE=/etc/default/cca80-relayd
CIDR=""
if [ -r "$ENV_FILE" ]; then
    # shellcheck disable=SC1090
    . "$ENV_FILE"
fi
CIDR="${MGMT_CIDR:-}"
if [ -z "$CIDR" ]; then
    CIDR="${MGMT_IP:-192.168.1.253}/24"
fi

i=0
while [ "$i" -lt 30 ]; do
    if ip link show dev br0 >/dev/null 2>&1; then
        break
    fi
    i=$((i + 1))
    sleep 1
done

if ! ip link show dev br0 >/dev/null 2>&1; then
    echo "cca80-mgmt-ip: br0 未出现，无法添加管理地址 $CIDR" >&2
    exit 1
fi

if ip -4 addr show dev br0 2>/dev/null | grep -Fq "inet $CIDR "; then
    exit 0
fi

ip addr replace "$CIDR" dev br0 label br0:1
echo "cca80-mgmt-ip: added $CIDR on br0"