#!/bin/sh
# WiFi 配置探测：设备 profile 指定的 netplan 是否包含真实 access-points。
# 退出 0 = 已配置至少一个 WiFi SSID；退出 1 = 未配置（空/{} /占位符/无 access-points）。
# 被 systemd ExecCondition（relayd.service、firerouter-setup-dhcp.service）与 relayd/helper 共用。
# netplan 文件名优先取 FIREROUTER_NETPLAN_FILE 覆盖，其次 /etc/firerouter/relayd.env 的 NETPLAN_FILE。
if [ -z "${FIREROUTER_NETPLAN_FILE+x}" ] && [ -r /etc/firerouter/relayd.env ]; then
    # shellcheck disable=SC1090
    . /etc/firerouter/relayd.env
fi
NETPLAN_FILE="${FIREROUTER_NETPLAN_FILE:-${NETPLAN_FILE:-20-firerouter.yaml}}"
case "$NETPLAN_FILE" in
    /*) ;;
    *) NETPLAN_FILE="/etc/netplan/$NETPLAN_FILE" ;;
esac
[ -r "$NETPLAN_FILE" ] || exit 1

awk '
function indent(s) {
    match(s, /^[ \t]*/)
    return RLENGTH
}
BEGIN { in_ap = 0; ap_indent = -1; found = 0 }
{
    line = $0
    if (line ~ /^[ \t]*(#.*)?$/) next
    ind = indent(line)
    t = line
    sub(/^[ \t]+/, "", t)
    if (in_ap == 0) {
        if (t ~ /^access-points:[ \t]*\{\}[ \t]*(#.*)?$/) next
        if (t ~ /^access-points:[ \t]*(#.*)?$/) {
            in_ap = 1
            ap_indent = ind
            next
        }
        next
    }
    if (ind <= ap_indent) {
        in_ap = 0
        next
    }
    if (t ~ /^\{[ \t]*\}[ \t]*(#.*)?$/) {
        in_ap = 0
        next
    }
    if (t ~ /YOUR_WIFI_(SSID|PASSWORD)/) {
        in_ap = 0
        next
    }
    if (t ~ /^[^:#]+:/) {
        found = 1
        exit 0
    }
}
END { exit found ? 0 : 1 }
' "$NETPLAN_FILE"