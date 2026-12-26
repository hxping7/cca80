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
        ip route replace default via 192.168.1.254 dev wlan0 src "$MGMT_IP" metric 100 table 16800
        ip route replace default via 192.168.1.254 dev wlan0 metric 100 table 16802
        # WiFi-side hosts in the upstream LAN are on-link via wlan0. Without
        # this route, replies from the management address to WiFi clients
        # are sent via the gateway .254 (triangle routing, ttl 63). Downstream
        # br0 clients get more-specific /32 dev br0 host routes from relayd,
        # which take precedence over this /24 route.
        ip route replace 192.168.1.0/24 dev wlan0 src "$MGMT_IP" metric 150 table 16800
        exit 0
    fi
    i=$((i + 1))
    sleep 1
done
echo "relayd precheck: br0/wlan0 not ready (mgmt $MGMT_CIDR)" >&2
exit 1