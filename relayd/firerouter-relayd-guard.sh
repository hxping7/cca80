#!/bin/sh
# Guard relayd's policy rules and persistent default routes.
# A `networkctl reload` / `netplan apply` reconfigures links via networkd and
# can flush the `ip rule` entries relayd created while leaving relayd active
# without rules; restart relayd to recreate them.
# All topology/table/gateway values come from /etc/firerouter/relayd.env
# (generated from device profile + panel settings) and /run/firerouter/relayd-state.env.
set -u
ENV_FILE=/etc/firerouter/relayd.env
if [ -r "$ENV_FILE" ]; then
    # shellcheck disable=SC1090
    . "$ENV_FILE"
fi
STATE_FILE=/run/firerouter/relayd-state.env
MGMT_IP="${MGMT_IP:-}"
[ -n "$MGMT_IP" ] || { logger -t firerouter-relayd-guard "missing MGMT_IP in $ENV_FILE"; exit 0; }
ACTIVE=$(systemctl is-active relayd.service 2>/dev/null || true)
[ "$ACTIVE" = "active" ] || exit 0

# A two-phase network change (mgmt IP / extra IP / WiFi) owns relayd during its
# pending window: the helper arms a firerouter-netrollback-*.timer before applying
# and restarts relayd itself. Do not race it mid-reconfigure; resume once the
# timer/pending is gone.
if [ -f /run/firerouter/panel-net.json ]; then exit 0; fi
if systemctl list-units --type=timer --state=active --no-legend 'firerouter-netrollback-*.timer' 2>/dev/null | grep -q .; then exit 0; fi

BRIDGE_IF="${BRIDGE_IF:-br0}"
UPLINK_IF="${UPLINK_IF:-wlan0}"
POLICY_TABLE_MAIN="${POLICY_TABLE_MAIN:-16800}"
POLICY_TABLE_UPSTREAM="${POLICY_TABLE_UPSTREAM:-16801}"
POLICY_TABLE_LAN="${POLICY_TABLE_LAN:-16802}"
ROUTE_METRIC_DEFAULT="${ROUTE_METRIC_DEFAULT:-100}"
ROUTE_METRIC_LINK="${ROUTE_METRIC_LINK:-150}"
UPLINK_GATEWAY="${UPLINK_GATEWAY:-from-dhcp}"

if [ ! -r "$STATE_FILE" ]; then
    logger -t firerouter-relayd-guard "runtime state $STATE_FILE missing; restarting relayd"
    systemctl restart relayd.service
    exit 0
fi
# shellcheck disable=SC1090
. "$STATE_FILE"

need_restart=0

# Resolve current upstream gateway (from runtime state, explicit profile value,
# or the uplink's current default route). If it changed, restart relayd so pre
# regenerates routes using the new gateway.
CUR_GW=""
if [ -n "$UPLINK_GATEWAY" ] && [ "$UPLINK_GATEWAY" != "from-dhcp" ]; then
    CUR_GW="$UPLINK_GATEWAY"
else
    CUR_GW=$(ip -4 route show default dev "$UPLINK_IF" 2>/dev/null | \
        awk '{for (i = 1; i <= NF; i++) if ($i == "via") {print $(i + 1); exit}}')
fi
if [ -z "${UPLINK_GW:-}" ] || [ -z "$CUR_GW" ] || [ "$UPLINK_GW" != "$CUR_GW" ]; then
    need_restart=1
fi

RULES=$(ip rule 2>/dev/null || true)
echo "$RULES" | grep -q "lookup $POLICY_TABLE_MAIN" || need_restart=1
echo "$RULES" | grep -q "lookup $POLICY_TABLE_UPSTREAM" || need_restart=1
echo "$RULES" | grep -q "lookup $POLICY_TABLE_LAN" || need_restart=1

route_has_default() {
    # $1: route table output, $2: gateway, $3: device, $4: metric
    printf '%s\n' "$1" | awk -v gw="$2" -v dev="$3" -v metric="$4" '
        $1 == "default" {
            hasvia = 0; hasdev = 0; hasmetric = 0
            for (i = 1; i <= NF; i++) {
                if ($i == "via" && $(i + 1) == gw) hasvia = 1
                if ($i == "dev" && $(i + 1) == dev) hasdev = 1
                if ($i == "metric" && $(i + 1) == metric) hasmetric = 1
            }
            if (hasvia && hasdev && hasmetric) found = 1
        }
        END { exit found ? 0 : 1 }'
}

RMAIN=$(ip route show table "$POLICY_TABLE_MAIN" 2>/dev/null || true)
if [ -n "${UPLINK_GW:-}" ]; then
    route_has_default "$RMAIN" "$UPLINK_GW" "$UPLINK_IF" "$ROUTE_METRIC_DEFAULT" || need_restart=1
else
    need_restart=1
fi
if [ -n "${UP_NET:-}" ]; then
    printf '%s\n' "$RMAIN" | grep -Fq "$UP_NET dev $UPLINK_IF" || need_restart=1
fi
# Management-subnet route with src $MGMT_IP metric 150 is required whenever the
# management subnet is not identical to the uplink subnet (MGMT_NET non-empty).
if [ -n "${MGMT_NET:-}" ]; then
    printf '%s\n' "$RMAIN" | grep -Fq "src $MGMT_IP metric $ROUTE_METRIC_LINK" || need_restart=1
fi

RLAN=$(ip route show table "$POLICY_TABLE_LAN" 2>/dev/null || true)
if [ -n "${UPLINK_GW:-}" ]; then
    route_has_default "$RLAN" "$UPLINK_GW" "$UPLINK_IF" "$ROUTE_METRIC_DEFAULT" || need_restart=1
else
    need_restart=1
fi

if [ "$need_restart" = "1" ]; then
    logger -t firerouter-relayd-guard "relayd rules/routes missing or stale (mgmt $MGMT_IP, gw ${UPLINK_GW:-none}); restarting relayd"
    systemctl restart relayd.service
fi
exit 0