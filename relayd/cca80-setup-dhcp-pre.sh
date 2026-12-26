#!/bin/sh
# cca80-setup-dhcp.service 的 ExecCondition：
#   退出 0 -> WiFi 尚未配置且 br0 管理 IP 已就绪，启动临时 DHCP 供网口首次登录；
#   退出 1 -> WiFi 已配置（或 br0 超时未就绪），systemd 跳过该单元且不标为失败。
if /usr/local/sbin/cca80-wifi-configured; then
    exit 1
fi

i=0
while [ "$i" -lt 30 ]; do
    if ip -4 addr show dev br0 2>/dev/null | grep -q 'inet '; then
        exit 0
    fi
    i=$((i + 1))
    sleep 1
done

echo "cca80-setup-dhcp: br0 管理地址未就绪，跳过首启 DHCP" >&2
exit 1