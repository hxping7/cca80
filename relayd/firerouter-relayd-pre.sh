#!/bin/sh
# relayd ExecStartPre: wait until the bridge and uplink exist with matching MAC
# (when BRIDGE_MAC_MODE=uplink), the bridge holds MGMT_CIDR and the uplink has an
# IPv4 address, then install persistent policy routes and runtime state.
#
# Interface names, policy tables, metrics and gateway are read from
# /etc/firerouter/relayd.env (rendered from device profile + panel settings).
ENV_FILE=/etc/firerouter/relayd.env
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
BRIDGE_IF="${BRIDGE_IF:-br0}"
UPLINK_IF="${UPLINK_IF:-wlan0}"
# Old env files (pre device-profile) did not set BRIDGE_MAC_MODE; keep old CC-A80
# behaviour by defaulting to uplink-MAC alignment, while an explicit empty value
# (from other profiles) disables the alignment.
if [ -z "${BRIDGE_MAC_MODE+x}" ]; then BRIDGE_MAC_MODE=uplink; fi
UPLINK_PROMISC="${UPLINK_PROMISC:-1}"
POLICY_TABLE_MAIN="${POLICY_TABLE_MAIN:-16800}"
POLICY_TABLE_UPSTREAM="${POLICY_TABLE_UPSTREAM:-16801}"
POLICY_TABLE_LAN="${POLICY_TABLE_LAN:-16802}"
ROUTE_METRIC_DEFAULT="${ROUTE_METRIC_DEFAULT:-100}"
ROUTE_METRIC_LINK="${ROUTE_METRIC_LINK:-150}"
UPLINK_GATEWAY="${UPLINK_GATEWAY:-from-dhcp}"
STATE_FILE=/run/firerouter/relayd-state.env

i=0
while [ "$i" -lt 90 ]; do
    br_mac=$(cat "/sys/class/net/$BRIDGE_IF/address" 2>/dev/null)
    wl_mac=$(cat "/sys/class/net/$UPLINK_IF/address" 2>/dev/null)
    mac_ok=1
    if [ "$BRIDGE_MAC_MODE" = "uplink" ]; then
        if [ -n "$br_mac" ] && [ -n "$wl_mac" ]; then
            if [ "$br_mac" != "$wl_mac" ]; then
                ip link set dev "$BRIDGE_IF" address "$wl_mac" 2>/dev/null || true
                br_mac=$(cat "/sys/class/net/$BRIDGE_IF/address" 2>/dev/null)
            fi
            [ "$br_mac" = "$wl_mac" ] || mac_ok=0
        else
            mac_ok=0
        fi
    fi
    if [ "$mac_ok" = "1" ] && [ -n "$br_mac" ] && [ -n "$wl_mac" ] && \
       ip -4 addr show dev "$BRIDGE_IF" 2>/dev/null | grep -Fq "inet $MGMT_CIDR " && \
       ip -4 addr show dev "$UPLINK_IF" 2>/dev/null | grep -q 'inet '; then
        # Some WiFi drivers (e.g. brcmfmac) do not reliably deliver ARP frames
        # for the bridge IP unless the uplink is in promiscuous mode.
        if [ "$UPLINK_PROMISC" = "1" ]; then
            ip link set dev "$UPLINK_IF" promisc on 2>/dev/null || true
        fi
        # Disable ICMP redirects on the actual interfaces.
        [ -w "/proc/sys/net/ipv4/conf/$BRIDGE_IF/send_redirects" ] && echo 0 > "/proc/sys/net/ipv4/conf/$BRIDGE_IF/send_redirects"
        [ -w "/proc/sys/net/ipv4/conf/$UPLINK_IF/send_redirects" ] && echo 0 > "/proc/sys/net/ipv4/conf/$UPLINK_IF/send_redirects"

        # Resolve upstream gateway: explicit profile value or learned from the
        # uplink's DHCP default route at runtime.
        GW=""
        if [ -n "$UPLINK_GATEWAY" ] && [ "$UPLINK_GATEWAY" != "from-dhcp" ]; then
            GW="$UPLINK_GATEWAY"
        else
            GW=$(ip -4 route show default dev "$UPLINK_IF" 2>/dev/null | \
                awk '{for (i = 1; i <= NF; i++) if ($i == "via") {print $(i + 1); exit}}')
        fi
        if [ -z "$GW" ]; then
            i=$((i + 1))
            sleep 1
            continue
        fi

        # Populate the upstream gateway's neighbor entry before relayd starts.
        ping -c 2 -W 1 -I "$UPLINK_IF" "$GW" >/dev/null 2>&1 || true

        # Persistent fallback default routes in relayd's policy tables.
        # relayd's own gateway route is tied to a host entry that expires after
        # ~30s idle; metric routes survive relayd's metric-0 route deletion.
        #
        # Main policy table serves locally originated traffic (rule iif lo):
        # - management address in the same subnet as uplink: keep src $MGMT_IP
        #   on the default route;
        # - management address in another subnet: do not force src $MGMT_IP on
        #   the default route, let the kernel pick the uplink DHCP address; add
        #   an explicit management-subnet route via the bridge instead.
        MGMT_NET=$(ip -4 route show dev "$BRIDGE_IF" scope link 2>/dev/null | \
            awk -v ip="$MGMT_IP" '$0 ~ ("src " ip "( |$)") {print $1; exit}')
        UP_NET=$(ip -4 route show dev "$UPLINK_IF" scope link 2>/dev/null | awk '{print $1; exit}')
        if [ -n "$MGMT_NET" ] && [ "$MGMT_NET" = "$UP_NET" ]; then
            ip route replace default via "$GW" dev "$UPLINK_IF" src "$MGMT_IP" metric "$ROUTE_METRIC_DEFAULT" table "$POLICY_TABLE_MAIN"
            ip route replace "$UP_NET" dev "$UPLINK_IF" src "$MGMT_IP" metric "$ROUTE_METRIC_LINK" table "$POLICY_TABLE_MAIN"
        else
            ip route replace default via "$GW" dev "$UPLINK_IF" metric "$ROUTE_METRIC_DEFAULT" table "$POLICY_TABLE_MAIN"
            if [ -n "$UP_NET" ]; then
                ip route replace "$UP_NET" dev "$UPLINK_IF" metric "$ROUTE_METRIC_LINK" table "$POLICY_TABLE_MAIN"
            fi
            if [ -n "$MGMT_NET" ]; then
                ip route replace "$MGMT_NET" dev "$BRIDGE_IF" src "$MGMT_IP" metric "$ROUTE_METRIC_LINK" table "$POLICY_TABLE_MAIN"
            fi
        fi
        ip route replace default via "$GW" dev "$UPLINK_IF" metric "$ROUTE_METRIC_DEFAULT" table "$POLICY_TABLE_LAN"

        # Persist effective runtime values for the guard script.
        {
            echo "UPLINK_GW=$GW"
            echo "UP_NET=$UP_NET"
            echo "MGMT_NET=$MGMT_NET"
            echo "UPLINK_IF=$UPLINK_IF"
            echo "BRIDGE_IF=$BRIDGE_IF"
            echo "MGMT_IP=$MGMT_IP"
            echo "POLICY_TABLE_MAIN=$POLICY_TABLE_MAIN"
            echo "POLICY_TABLE_UPSTREAM=$POLICY_TABLE_UPSTREAM"
            echo "POLICY_TABLE_LAN=$POLICY_TABLE_LAN"
            echo "ROUTE_METRIC_DEFAULT=$ROUTE_METRIC_DEFAULT"
            echo "ROUTE_METRIC_LINK=$ROUTE_METRIC_LINK"
        } > "$STATE_FILE"
        exit 0
    fi
    i=$((i + 1))
    sleep 1
done
echo "relayd precheck: $BRIDGE_IF/$UPLINK_IF not ready (mgmt $MGMT_CIDR)" >&2
exit 1