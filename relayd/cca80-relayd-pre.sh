#!/bin/sh
# Wait until br0 and wlan0 exist with the expected shared MAC, br0 has the current
# management address (from /etc/default/cca80-relayd) and wlan0 has its DHCP IPv4 address.
ENV_FILE=/etc/default/cca80-relayd
if [ -r "$ENV_FILE" ]; then
    # shellcheck disable=SC1090
    . "$ENV_FILE"
fi
MGMT_IP="${MGMT_IP:-}"
MGMT_CIDR="${MGMT_CIDR:-}"
if [ -z "$MGMT_IP" ] || [ -z "$MGMT_CIDR" ]; then
    echo "relayd precheck: missing MGMT_IP/MGMT_CIDR in $ENV_FILE" >&2
    exit 1
fi

i=0
while [ "$i" -lt 90 ]; do
    br_mac=$(cat /sys/class/net/br0/address 2>/dev/null)
    wl_mac=$(cat /sys/class/net/wlan0/address 2>/dev/null)
    if [ "$br_mac" = "04:e6:76:32:f7:75" ] && [ "$wl_mac" = "04:e6:76:32:f7:75" ] && \
       ip -4 addr show dev br0 2>/dev/null | grep -Fq "inet $MGMT_CIDR " && \
       ip -4 addr show dev wlan0 2>/dev/null | grep -q 'inet '; then
        # brcmfmac firmware does not reliably pass ARP frames for br0's IP to
        # the host when wlan0 is in managed mode and not promiscuous; keep
        # wlan0 promiscuous (the old bridge setup did this implicitly).
        ip link set dev wlan0 promisc on
        # Disable ICMP redirects on the actual interfaces (also set for future boots).
        [ -w /proc/sys/net/ipv4/conf/br0/send_redirects ] && echo 0 > /proc/sys/net/ipv4/conf/br0/send_redirects
        [ -w /proc/sys/net/ipv4/conf/wlan0/send_redirects ] && echo 0 > /proc/sys/net/ipv4/conf/wlan0/send_redirects
        # Populate the upstream gateway's neighbor entry before relayd starts.
        ping -c 2 -W 1 -I wlan0 192.168.1.254 >/dev/null 2>&1 || true
        # Persistent fallback default routes in relayd's policy tables.
        # relayd's own gateway route is tied to a host entry that expires after
        # ~30s idle; metric 100 routes survive relayd's metric-0 route deletion
        # and keep management (current $MGMT_IP) and br0 clients reachable.
        #
        # table 16800 同时服务本机发起流量（rule iif lo lookup 16800）：
        # - 管理地址与上行 WiFi 同网段时保留 src $MGMT_IP（原有行为，管理 IP
        #   可直接被上游与 WiFi 客户端访问）。
        # - 管理地址位于其他网段（例如 192.168.10.253/24，上行仍是 192.168.1.0/24）时，
        #   默认路由不能强制 src $MGMT_IP，否则本机出网（apt/DNS/NTP/面板外呼）的
        #   源地址是上游无法回程的 192.168.10.253；改由内核自动选 wlan0 的 DHCP 地址。
        #   同时给管理网段补一条 dev br0 路由，确保有线 PC 以 192.168.10.x 访问
        #   管理地址时回包走 br0。
        MGMT_NET=$(ip -4 route show dev br0 scope link 2>/dev/null | \
            awk -v ip="$MGMT_IP" '$0 ~ ("src " ip "( |$)") {print $1; exit}')
        UP_NET=$(ip -4 route show dev wlan0 scope link 2>/dev/null | awk '{print $1; exit}')
        if [ -n "$MGMT_NET" ] && [ "$MGMT_NET" = "$UP_NET" ]; then
            ip route replace default via 192.168.1.254 dev wlan0 src "$MGMT_IP" metric 100 table 16800
            ip route replace "$UP_NET" dev wlan0 src "$MGMT_IP" metric 150 table 16800
        else
            ip route replace default via 192.168.1.254 dev wlan0 metric 100 table 16800
            if [ -n "$UP_NET" ]; then
                ip route replace "$UP_NET" dev wlan0 metric 150 table 16800
            fi
            if [ -n "$MGMT_NET" ]; then
                ip route replace "$MGMT_NET" dev br0 src "$MGMT_IP" metric 150 table 16800
            fi
        fi
        ip route replace default via 192.168.1.254 dev wlan0 metric 100 table 16802
        # WiFi-side hosts in the upstream LAN are on-link via wlan0. Without
        # this route, replies to WiFi clients are sent via the gateway .254
        # (triangle routing, ttl 63). Downstream br0 clients get more-specific
        # /32 dev br0 host routes from relayd, which take precedence over this
        # /24 route.
        exit 0
    fi
    i=$((i + 1))
    sleep 1
done
echo "relayd precheck: br0/wlan0 not ready (mgmt $MGMT_CIDR)" >&2
exit 1