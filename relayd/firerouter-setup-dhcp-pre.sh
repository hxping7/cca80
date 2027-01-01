#!/bin/sh
# firerouter-setup-dhcp.service 的 ExecCondition：
#   exit 0 -> 启动 DHCP；
#   exit 1 -> 跳过该单元（systemd 不标为失败）。
#
# 策略由 /etc/firerouter/dhcp.env（helper 生成）与设备 profile 派生：
#   DHCP_ENABLED=0                 -> 永不启动；
#   DHCP_ENABLED=1,DHCP_AUTO=1     -> 仅初始化期自动运行：已完成向导（setup-done）
#                                     或（需要 WiFi 的设备）WiFi 已配置时跳过；
#   DHCP_ENABLED=1,DHCP_AUTO=0     -> 用户显式常驻开启，忽略 WiFi / setup-done 状态。
set -u
RELAYD_ENV=/etc/firerouter/relayd.env
if [ -r "$RELAYD_ENV" ]; then
    # shellcheck disable=SC1090
    . "$RELAYD_ENV"
fi
DHCP_ENV=/etc/firerouter/dhcp.env
if [ -r "$DHCP_ENV" ]; then
    # shellcheck disable=SC1090
    . "$DHCP_ENV"
fi
DHCP_ENABLED="${DHCP_ENABLED:-1}"
DHCP_AUTO="${DHCP_AUTO:-1}"
DHCP_IF="${DHCP_IF:-${BRIDGE_IF:-br0}}"
SETUP_REQUIRES_WIFI="${SETUP_REQUIRES_WIFI:-0}"
PANEL_NETWORK_MODE="${PANEL_NETWORK_MODE:-}"

if [ "$DHCP_ENABLED" != "1" ]; then
    exit 1
fi

if [ "$DHCP_AUTO" = "1" ]; then
    # 有线 AP 桥接模式与上级路由器同一二层网络，自动 DHCP 会与上游冲突，始终跳过。
    if [ "$PANEL_NETWORK_MODE" = "wired_ap" ]; then
        exit 1
    fi
    if [ -f /var/lib/firerouter/panel/setup-done ]; then
        exit 1
    fi
    if [ "$SETUP_REQUIRES_WIFI" = "1" ] && /usr/local/sbin/firerouter-wifi-configured; then
        exit 1
    fi
fi

i=0
while [ "$i" -lt 45 ]; do
    if ip -4 addr show dev "$DHCP_IF" 2>/dev/null | grep -q 'inet '; then
        exit 0
    fi
    i=$((i + 1))
    sleep 1
done

echo "firerouter-setup-dhcp: $DHCP_IF has no IPv4 address, skipping DHCP" >&2
exit 1