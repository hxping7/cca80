#!/bin/bash
# install-board.sh — install / upgrade cca80-iot on the CC-A80 board.
#
# Runs as root ON THE BOARD. Inputs are staged in $STAGE (default
# /tmp/cca80-iot-deploy): cca80-iot (linux/arm binary), cca80-iot-helper,
# cca80-iot.service, cca80-iot.sudoers, config.json, setup-sso-key.sh.
#
# Hard safety contract:
#   - never reboots / powers off the board
#   - never touches relayd, cca80-panel, netplan, systemd-networkd,
#     wpa_supplicant, br0/wlan0/eth0 or the management IP
#   - only creates the cca80-iot user, installs files, enables & starts
#     cca80-iot.service (restarting only cca80-iot itself on upgrade), and
#     migrates http_bind -> 127.0.0.1 in an existing /etc/cca80-iot/config.json
#     (backup kept; DB, admin password, MQTT settings untouched)
#   - panel-proxy SSO plumbing is additive & idempotent (deploy/setup-sso-key.sh):
#     system group firerouter-sso (+ members cca80, cca80-iot),
#     /etc/firerouter (root:root 0755) and the shared secret
#     /etc/firerouter/sso.key (root:firerouter-sso 0640, 64 hex chars). An
#     existing key is reused, never overwritten. SSO_KEY_FILE overrides the
#     key path (tests), SSO_GROUP / SSO_USERS likewise.
set -euo pipefail

STAGE="${STAGE:-/tmp/cca80-iot-deploy}"
ADMIN_PASSWORD="${ADMIN_PASSWORD:-}"
SERVICE=cca80-iot.service
# Panel-proxy SSO shared secret (see deploy/setup-sso-key.sh); env override for tests.
SSO_KEY_FILE="${SSO_KEY_FILE:-/etc/firerouter/sso.key}"
SSO_GROUP="${SSO_GROUP:-firerouter-sso}"
SSO_USERS="${SSO_USERS:-cca80 cca80-iot}"

log() { echo "[install] $*"; }
die() { echo "[install] ERROR: $*" >&2; exit 1; }

[ "$(id -u)" = "0" ] || die "must run as root on the board"

BIN="$STAGE/cca80-iot"
HELPER="$STAGE/cca80-iot-helper"
UNIT="$STAGE/cca80-iot.service"
SUDOERS="$STAGE/cca80-iot.sudoers"
CONFIG="$STAGE/config.json"
SSO_SETUP="$STAGE/setup-sso-key.sh"
for f in "$BIN" "$HELPER" "$UNIT" "$SUDOERS" "$CONFIG" "$SSO_SETUP"; do
	[ -f "$f" ] || die "missing staged file: $f"
done

# --- 0. sanity: refuse to install if ports are already held by someone else ---
if ss -ltn 2>/dev/null | awk '{print $4}' | grep -qE '(:8090)$' && ! systemctl is-active --quiet "$SERVICE"; then
	die "port 8090 is already in use by another process"
fi
if ss -ltn 2>/dev/null | awk '{print $4}' | grep -qE '(:1883)$' && ! systemctl is-active --quiet "$SERVICE"; then
	die "port 1883 is already in use by another process"
fi

# Record the pre-install state of services we must NOT disturb.
PRE_PANEL="$(systemctl is-active cca80-panel.service 2>/dev/null || true)"
PRE_RELAYD="$(systemctl is-active relayd.service 2>/dev/null || true)"
log "pre-install: cca80-panel=$PRE_PANEL relayd=$PRE_RELAYD port8080=$(ss -ltn | grep -c ':8080 ' || true)"

# --- 1. dedicated low-privilege system user --------------------------------
if ! id cca80-iot >/dev/null 2>&1; then
	useradd --system --home-dir /var/lib/cca80-iot --shell /usr/sbin/nologin --user-group cca80-iot
	log "created system user cca80-iot"
else
	log "system user cca80-iot already exists"
fi
if getent group bluetooth >/dev/null 2>&1; then
	usermod -aG bluetooth cca80-iot
	log "cca80-iot added to group bluetooth"
else
	log "WARN: group bluetooth missing; BLE D-Bus access may be denied"
fi

# --- 2. directories ----------------------------------------------------------
install -d -m 0750 -o cca80-iot -g cca80-iot /opt/cca80-iot
install -d -m 0750 -o cca80-iot -g cca80-iot /var/lib/cca80-iot
install -d -m 0755 -o root -g root /etc/cca80-iot

# --- 2b. panel-proxy SSO secret (idempotent: group, dir, key, permissions) ---
# Runs before the unit is installed/started: the unit lists firerouter-sso in
# SupplementaryGroups and only reads the key (never writes it).
SSO_KEY_FILE="$SSO_KEY_FILE" SSO_GROUP="$SSO_GROUP" SSO_USERS="$SSO_USERS" bash "$SSO_SETUP"

# --- 3. stop only cca80-iot (if upgrading), install binary ------------------
if systemctl is-active --quiet "$SERVICE" 2>/dev/null; then
	log "stopping existing $SERVICE for upgrade"
	systemctl stop "$SERVICE"
fi
install -m 0755 -o root -g root "$BIN" /opt/cca80-iot/cca80-iot
log "installed binary: $(/opt/cca80-iot/cca80-iot -version 2>/dev/null || echo unknown)"

# --- 4. root helper + narrow sudoers whitelist -------------------------------
install -d -m 0755 -o root -g root /usr/local/libexec
install -m 0755 -o root -g root "$HELPER" /usr/local/libexec/cca80-iot-helper
install -m 0440 -o root -g root "$SUDOERS" /etc/sudoers.d/cca80-iot
if command -v visudo >/dev/null 2>&1; then
	visudo -cf /etc/sudoers.d/cca80-iot >/dev/null || die "sudoers syntax check failed"
fi
log "installed helper + sudoers whitelist"

# --- 5. config (preserve an existing one; migrate http_bind to loopback) ----
if [ ! -f /etc/cca80-iot/config.json ]; then
	install -m 0640 -o root -g cca80-iot "$CONFIG" /etc/cca80-iot/config.json
	log "installed /etc/cca80-iot/config.json"
else
	log "kept existing /etc/cca80-iot/config.json"
fi

# The public console entry is the management panel on port 80 (reverse proxy
# /iot/* -> 127.0.0.1:8090), so the gateway's own HTTP listener must stay on
# loopback. Existing board configs carry the old default
# "http_bind": "0.0.0.0": rewrite just that value (mqtt_bind, ports, BLE and
# everything else stay byte-for-byte), keep a timestamped backup, validate the
# JSON, and leave the database/passwords untouched.
CFG=/etc/cca80-iot/config.json
CUR_BIND="$(sed -nE 's/^[[:space:]]*"http_bind"[[:space:]]*:[[:space:]]*"([^"]*)".*/\1/p' "$CFG" | head -n1)"
if [ -z "$CUR_BIND" ]; then
	log "WARN: no http_bind key in $CFG; built-in default 127.0.0.1 applies"
elif [ "$CUR_BIND" != "127.0.0.1" ]; then
	BAK="$CFG.bak-$(date -u +%Y%m%dT%H%M%SZ)"
	cp -p "$CFG" "$BAK"
	TMP="$CFG.tmp.$$"
	sed -E 's/^([[:space:]]*"http_bind"[[:space:]]*:[[:space:]]*)"[^"]*"/\1"127.0.0.1"/' "$CFG" > "$TMP"
	if command -v python3 >/dev/null 2>&1 && ! python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$TMP"; then
		rm -f "$TMP"
		die "config migration produced invalid JSON; original left untouched (backup $BAK)"
	fi
	chown root:cca80-iot "$TMP"
	chmod 0640 "$TMP"
	mv -f "$TMP" "$CFG"
	log "migrated http_bind in $CFG: '$CUR_BIND' -> '127.0.0.1' (backup $BAK)"
else
	log "config http_bind already 127.0.0.1"
fi

# --- 6. systemd unit ---------------------------------------------------------
install -m 0644 -o root -g root "$UNIT" /etc/systemd/system/cca80-iot.service
systemctl daemon-reload
systemctl enable "$SERVICE" >/dev/null 2>&1 || true

# --- 7. first-start admin bootstrap -----------------------------------------
if [ -n "$ADMIN_PASSWORD" ]; then
	runuser -u cca80-iot -- env CCA80_IOT_ADMIN_PASSWORD="$ADMIN_PASSWORD" CCA80_IOT_DATA_DIR=/var/lib/cca80-iot \
		/opt/cca80-iot/cca80-iot -config /etc/cca80-iot/config.json -init-admin
fi

# --- 8. start + verify -------------------------------------------------------
systemctl start "$SERVICE"
for i in $(seq 1 20); do
	if systemctl is-active --quiet "$SERVICE"; then break; fi
	sleep 0.5
done
systemctl is-active --quiet "$SERVICE" || { journalctl -u "$SERVICE" -n 40 --no-pager; die "$SERVICE failed to start"; }
sleep 1
log "status: $(systemctl is-active "$SERVICE")"
ss -ltn | grep -E ':(8090|1883) ' || true
# Listener contract: HTTP on loopback only (panel :80 proxies /iot/ to it),
# MQTT on all interfaces for devices.
GW_HTTP_ADDR="$(ss -ltn | awk '$4 ~ /:8090$/ {print $4}' | head -n1)"
GW_MQTT_ADDR="$(ss -ltn | awk '$4 ~ /:1883$/ {print $4}' | head -n1)"
log "listeners: http=$GW_HTTP_ADDR mqtt=$GW_MQTT_ADDR"
if [ "$GW_HTTP_ADDR" != "127.0.0.1:8090" ]; then
	log "WARN: http listener is '$GW_HTTP_ADDR', expected loopback 127.0.0.1:8090 (check http_bind / CCA80_IOT_HTTP_BIND)"
fi
case "$GW_MQTT_ADDR" in
*:1883) ;;
*) log "WARN: mqtt listener is '$GW_MQTT_ADDR', expected *:1883 / 0.0.0.0:1883" ;;
esac

# --- 9. post-install safety checks ------------------------------------------
log "sso: key=$SSO_KEY_FILE ($(stat -c '%U:%G %a' "$SSO_KEY_FILE" 2>/dev/null || echo missing)) dir=$(stat -c '%U:%G %a' "$(dirname "$SSO_KEY_FILE")" 2>/dev/null || echo missing)"
log "sso: cca80-iot groups=$(id -nG cca80-iot 2>/dev/null | tr ' ' ',')  unit=$(systemctl show -p SupplementaryGroups --value "$SERVICE" 2>/dev/null || echo '?')"
POST_PANEL="$(systemctl is-active cca80-panel.service 2>/dev/null || true)"
POST_RELAYD="$(systemctl is-active relayd.service 2>/dev/null || true)"
log "post-install: cca80-panel=$POST_PANEL relayd=$POST_RELAYD"
[ "$PRE_PANEL" = "$POST_PANEL" ] || log "WARN: cca80-panel state changed during install ($PRE_PANEL -> $POST_PANEL)"
[ "$PRE_RELAYD" = "$POST_RELAYD" ] || log "WARN: relayd state changed during install ($PRE_RELAYD -> $POST_RELAYD)"
log "done"