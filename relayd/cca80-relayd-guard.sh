#!/bin/sh
# Guard relayd's policy rules and persistent metric 100 routes.
# A `networkctl reload` / `netplan apply` reconfigures links via networkd and
# can flush the `ip rule` entries relayd created while leaving relayd active
# without rules; restart relayd to recreate them.
# Current management IP is read from /etc/default/cca80-relayd (never hardcoded).
set -u
ENV_FILE=/etc/default/cca80-relayd
if [ -r "$ENV_FILE" ]; then
    # shellcheck disable=SC1090
    . "$ENV_FILE"
fi
MGMT_IP="${MGMT_IP:-}"
[ -n "$MGMT_IP" ] || { logger -t cca80-relayd-guard "missing MGMT_IP in $ENV_FILE"; exit 0; }
ACTIVE=$(systemctl is-active relayd.service 2>/dev/null || true)
[ "$ACTIVE" = "active" ] || exit 0

# A two-phase network change (mgmt IP / extra IP / WiFi) owns relayd during its
# pending window: the helper arms a cca80-netrollback-*.timer before applying
# and restarts relayd itself. Do not race it mid-reconfigure; resume once the
# timer/pending is gone.
if [ -f /run/cca80-panel-net.json ]; then exit 0; fi
if systemctl list-units --type=timer --state=active --no-legend 'cca80-netrollback-*.timer' 2>/dev/null | grep -q .; then exit 0; fi

need_restart=0
RULES=$(ip rule 2>/dev/null || true)
echo "$RULES" | grep -q 'lookup 16800' || need_restart=1
echo "$RULES" | grep -q 'lookup 16801' || need_restart=1
echo "$RULES" | grep -q 'lookup 16802' || need_restart=1
R16800=$(ip route show table 16800 2>/dev/null || true)
# 默认路由允许带 src $MGMT_IP（管理 IP 与上行同网段）或不带 src（管理 IP 在其他网段时
# 本机出网由内核选择 wlan0 DHCP 地址）；管理网段路由仍以 src $MGMT_IP metric 150 校验。
echo "$R16800" | grep -q 'default via 192.168.1.254.*dev wlan0.*metric 100' || need_restart=1
echo "$R16800" | grep -Fq "192.168.1.0/24 dev wlan0" || need_restart=1
echo "$R16800" | grep -Fq "src $MGMT_IP metric 150" || need_restart=1
ip route show table 16802 2>/dev/null | grep -q 'default via 192.168.1.254.*metric 100' || need_restart=1

if [ "$need_restart" = "1" ]; then
    logger -t cca80-relayd-guard "relayd rules/routes missing or stale (mgmt $MGMT_IP); restarting relayd"
    systemctl restart relayd.service
fi
exit 0