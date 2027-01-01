#!/bin/sh
# firerouter-ap.service 的 ExecStartPre：等待管理桥接口出现后再启动 hostapd。
set -u
ENV_FILE=/etc/firerouter/relayd.env
BRIDGE_IF=""
if [ -r "$ENV_FILE" ]; then
    # shellcheck disable=SC1090
    . "$ENV_FILE"
fi
BRIDGE_IF="${BRIDGE_IF:-br0}"
i=0
while [ "$i" -lt 40 ]; do
    if ip link show dev "$BRIDGE_IF" >/dev/null 2>&1; then
        exit 0
    fi
    i=$((i + 1))
    sleep 0.5
done
echo "firerouter-ap-pre: bridge $BRIDGE_IF not found" >&2
exit 1