#!/bin/sh
# Early-boot fallback: ensure the management address (MGMT_CIDR from
# /etc/firerouter/relayd.env) exists on the profile bridge interface, and align
# the bridge MAC to the uplink MAC when BRIDGE_MAC_MODE=uplink.
# Normally systemd-networkd installs the address via the generated mgmt drop-in;
# this script only fills in the address if networkd was slow or the drop-in did
# not apply, before firerouter-setup-dhcp / relayd start.
set -u

ENV_FILE=/etc/firerouter/relayd.env
CIDR=""
if [ -r "$ENV_FILE" ]; then
    # shellcheck disable=SC1090
    . "$ENV_FILE"
fi
BRIDGE_IF="${BRIDGE_IF:-br0}"
UPLINK_IF="${UPLINK_IF:-wlan0}"
if [ -z "${BRIDGE_MAC_MODE+x}" ]; then BRIDGE_MAC_MODE=uplink; fi
if [ -z "${MGMT_LABEL+x}" ]; then MGMT_LABEL=br0:1; fi
CIDR="${MGMT_CIDR:-}"
if [ -z "$CIDR" ]; then
    CIDR="${MGMT_IP:-192.168.1.253}/24"
fi

i=0
while [ "$i" -lt 30 ]; do
    if ip link show dev "$BRIDGE_IF" >/dev/null 2>&1; then
        break
    fi
    i=$((i + 1))
    sleep 1
done

if ! ip link show dev "$BRIDGE_IF" >/dev/null 2>&1; then
    echo "firerouter-mgmt-ip: bridge $BRIDGE_IF not found, cannot add management address $CIDR" >&2
    exit 1
fi

if [ "$BRIDGE_MAC_MODE" = "uplink" ]; then
    i=0
    while [ "$i" -lt 30 ]; do
        br_mac=$(cat "/sys/class/net/$BRIDGE_IF/address" 2>/dev/null)
        up_mac=$(cat "/sys/class/net/$UPLINK_IF/address" 2>/dev/null)
        if [ -n "$br_mac" ] && [ -n "$up_mac" ]; then
            if [ "$br_mac" != "$up_mac" ]; then
                ip link set dev "$BRIDGE_IF" address "$up_mac" 2>/dev/null || true
                br_mac=$(cat "/sys/class/net/$BRIDGE_IF/address" 2>/dev/null)
            fi
            [ "$br_mac" = "$up_mac" ] && break
        fi
        i=$((i + 1))
        sleep 1
    done
fi

if ip -4 addr show dev "$BRIDGE_IF" 2>/dev/null | grep -Fq "inet $CIDR "; then
    exit 0
fi

if [ -n "$MGMT_LABEL" ]; then
    ip addr replace "$CIDR" dev "$BRIDGE_IF" label "$MGMT_LABEL"
else
    ip addr replace "$CIDR" dev "$BRIDGE_IF"
fi
echo "firerouter-mgmt-ip: added $CIDR on $BRIDGE_IF"