#!/bin/bash
# CC-A80 management panel installer (run as root on the board).
# Reads staging directory layout:
#   ./cca80-panel ./cca80-panel-helper ./cca80-webdav
#   ./deploy/cca80-panel.service ./deploy/cca80-webdav.service ./deploy/panel.env.example ./deploy/cca80-panel.sudoers
set -euo pipefail

STAGE="$(cd "$(dirname "$0")/.." && pwd)"
PANEL_BIN="$STAGE/cca80-panel"
HELPER_BIN="$STAGE/cca80-panel-helper"
WEBDAV_BIN="$STAGE/cca80-webdav"
UNIT_SRC="$STAGE/deploy/cca80-panel.service"
WEBDAV_UNIT_SRC="$STAGE/deploy/cca80-webdav.service"
ENV_SRC="$STAGE/deploy/panel.env.example"
SUDOERS_SRC="$STAGE/deploy/cca80-panel.sudoers"

log() { echo "[install] $*"; }
fail() { echo "[install][ERROR] $*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || fail "must run as root"
for f in "$PANEL_BIN" "$HELPER_BIN" "$WEBDAV_BIN" "$UNIT_SRC" "$WEBDAV_UNIT_SRC" "$ENV_SRC" "$SUDOERS_SRC"; do
  [ -f "$f" ] || fail "missing staging file: $f"
done

log "preflight: checking management plane (informational; install only replaces panel/helper/webdav binaries)"
MGMT_CONF="${MGMT_CONF:-/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf}"
RELAYD_ENV="${RELAYD_ENV:-/etc/default/cca80-relayd}"
NETWORK_SETTINGS="${NETWORK_SETTINGS:-/etc/cca80-panel/network.json}"
MGMT_CIDR=""
if [ -r "$NETWORK_SETTINGS" ]; then
  MGMT_CIDR="$(sed -n -E 's/.*"management_cidr"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' "$NETWORK_SETTINGS" | head -n 1)"
fi
if [ -z "$MGMT_CIDR" ] && [ -r "$MGMT_CONF" ]; then
  MGMT_CIDR="$(sed -n -E 's/^[[:space:]]*Address=([^[:space:]]+).*/\1/p' "$MGMT_CONF" | head -n 1)"
fi
if [ -z "$MGMT_CIDR" ] && [ -r "$RELAYD_ENV" ]; then
  MGMT_CIDR="$( ( . "$RELAYD_ENV" >/dev/null 2>&1 || true; printf '%s' "${MGMT_CIDR:-}" ) )"
fi
if [ -n "$MGMT_CIDR" ]; then
  log "current management CIDR: $MGMT_CIDR"
  if ip -4 addr show dev br0 2>/dev/null | grep -Fq "inet ${MGMT_CIDR}"; then
    log "br0 holds ${MGMT_CIDR}"
  else
    log "WARN: br0 does not currently hold ${MGMT_CIDR} (continuing; panel install does not change network config)"
  fi
else
  log "WARN: cannot determine current management CIDR yet; continuing install (profile/network settings may be initialized by image bake or first-boot helper net-init)"
fi
if systemctl is-active --quiet relayd.service; then
  if ! ip rule show | grep -q '16802'; then
    log "WARN: ip rule 16802 not found (relayd guard may restore it); continuing install only (no network changes)"
  fi
else
  log "WARN: relayd.service is not active (expected on first boot before WiFi is configured); continuing install only"
fi

TS="$(date +%Y%m%d-%H%M%S)"
DATA_DIR="/var/lib/cca80-panel"
ENV_FILE="/etc/cca80-panel/panel.env"
BACKUP_DIR="$DATA_DIR/backups/install-$TS"
mkdir -p "$BACKUP_DIR"

log "creating system user cca80"
if ! id cca80 >/dev/null 2>&1; then
  useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin --user-group cca80
fi
# Optional groups for future audio inspection; ignore if absent.
for grp in audio bluetooth; do
  if getent group "$grp" >/dev/null 2>&1; then usermod -aG "$grp" cca80 || true; fi
done

# --- firerouter-sso: shared secret for panel /iot single sign-on (idempotent) ---
# Contract: /etc/firerouter/sso.key root:firerouter-sso 0640, 64 lowercase hex chars;
# group firerouter-sso contains cca80 (panel) and cca80-iot (gateway).
# Existing non-empty key is NEVER overwritten; new key creation uses noclobber (set -C)
# so a concurrent creator (IoT installer) wins cleanly and both sides reuse its key.
SSO_GROUP="${SSO_GROUP:-firerouter-sso}"
SSO_KEY_FILE="${SSO_KEY_FILE:-/etc/firerouter/sso.key}"
SSO_DIR="$(dirname "$SSO_KEY_FILE")"
log "provisioning SSO group/key (idempotent)"
if getent group "$SSO_GROUP" >/dev/null 2>&1; then
  log "group $SSO_GROUP already exists"
else
  groupadd --system "$SSO_GROUP" || fail "failed to create system group $SSO_GROUP"
  log "created system group $SSO_GROUP"
fi
if id -nG cca80 2>/dev/null | tr ' ' '\n' | grep -qx "$SSO_GROUP"; then
  log "user cca80 already in group $SSO_GROUP"
else
  usermod -aG "$SSO_GROUP" cca80 || fail "failed to add cca80 to $SSO_GROUP"
  log "user cca80 added to group $SSO_GROUP"
fi
if [ ! -d "$SSO_DIR" ]; then
  install -d -m 0755 -o root -g root "$SSO_DIR"
  log "created directory $SSO_DIR (root:root 0755)"
else
  chown root:root "$SSO_DIR" && chmod 0755 "$SSO_DIR"
fi
if [ ! -s "$SSO_KEY_FILE" ]; then
  sso_tmp_key="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"
  if ( umask 077; set -C; printf '%s\n' "$sso_tmp_key" > "$SSO_KEY_FILE" ) 2>/dev/null; then
    log "created SSO key $SSO_KEY_FILE (noclobber atomic create)"
  else
    log "SSO key $SSO_KEY_FILE exists or was created concurrently; reusing it (never overwritten)"
  fi
  unset sso_tmp_key
else
  log "existing SSO key $SSO_KEY_FILE reused (never overwritten)"
fi
chown root:"$SSO_GROUP" "$SSO_KEY_FILE" 2>/dev/null || true
chmod 0640 "$SSO_KEY_FILE" 2>/dev/null || true
if [ -r "$SSO_KEY_FILE" ] && tr -d '\r\n' < "$SSO_KEY_FILE" 2>/dev/null | grep -Eq '^[0-9a-f]{64}$'; then
  log "sso key: $(stat -c '%U:%G %a' "$SSO_KEY_FILE") 64-hex ok"
else
  log "WARN: sso key $SSO_KEY_FILE missing/unreadable or not 64 lowercase hex (left untouched; panel /iot will fail-closed 503)"
fi

log "preparing directories"
install -d -m 0755 -o root -g root /opt/cca80-panel /etc/cca80-panel /usr/local/libexec
install -d -m 0750 -o cca80 -g cca80 "$DATA_DIR" "$DATA_DIR/site" "$DATA_DIR/site/files" "$DATA_DIR/music" \
  "$DATA_DIR/proxy" "$DATA_DIR/proxy/configs" "$DATA_DIR/proxy/runtime" "$DATA_DIR/backups" \
  /var/lib/cca80-ota
# 统一共享管理配置目录与默认共享根目录（已有用户配置不会被覆盖，share-init 幂等）
install -d -m 0750 -o root -g root /etc/cca80-shares
install -d -m 0775 -o root -g root /srv/shares

log "backing up existing binaries (if any)"
[ -f /opt/cca80-panel/cca80-panel ] && cp -a /opt/cca80-panel/cca80-panel "$BACKUP_DIR/cca80-panel" || true
[ -f /opt/cca80-panel/cca80-webdav ] && cp -a /opt/cca80-panel/cca80-webdav "$BACKUP_DIR/cca80-webdav" || true
[ -f /usr/local/libexec/cca80-panel-helper ] && cp -a /usr/local/libexec/cca80-panel-helper "$BACKUP_DIR/cca80-panel-helper" || true
if [ -f /etc/systemd/system/cca80-panel.service ]; then cp -a /etc/systemd/system/cca80-panel.service "$BACKUP_DIR/cca80-panel.service"; fi
if [ -f /etc/systemd/system/cca80-webdav.service ]; then cp -a /etc/systemd/system/cca80-webdav.service "$BACKUP_DIR/cca80-webdav.service"; fi
if [ -f "$ENV_FILE" ]; then cp -a "$ENV_FILE" "$BACKUP_DIR/panel.env"; fi

log "installing binaries"
install -m 0755 -o root -g root "$HELPER_BIN" /usr/local/libexec/cca80-panel-helper.new
mv -f /usr/local/libexec/cca80-panel-helper.new /usr/local/libexec/cca80-panel-helper
install -m 0755 -o root -g root "$PANEL_BIN" /opt/cca80-panel/cca80-panel.new
mv -f /opt/cca80-panel/cca80-panel.new /opt/cca80-panel/cca80-panel
install -m 0755 -o root -g root "$WEBDAV_BIN" /opt/cca80-panel/cca80-webdav.new
mv -f /opt/cca80-panel/cca80-webdav.new /opt/cca80-panel/cca80-webdav

log "installing env file (preserving existing settings)"
if [ ! -f "$ENV_FILE" ]; then
  install -m 0640 -o root -g cca80 "$ENV_SRC" "$ENV_FILE"
else
  log "existing $ENV_FILE kept"
  chown root:cca80 "$ENV_FILE" && chmod 0640 "$ENV_FILE"
fi
# 健康检查端口按 panel.env 中的 CCA80_ADDR 推导（默认 80）
PANEL_PORT="$(sed -n -E 's/^[[:space:]]*CCA80_ADDR=.*:([0-9]+)[[:space:]]*$/\1/p' "$ENV_FILE" | tail -n 1)"
[ -n "$PANEL_PORT" ] || PANEL_PORT=80
log "panel health check port: $PANEL_PORT"

log "installing sudoers rule"
TMP_SUDO="/etc/sudoers.d/.cca80-panel.tmp"
install -m 0440 -o root -g root "$SUDOERS_SRC" "$TMP_SUDO"
if ! visudo -cf "$TMP_SUDO" >/dev/null; then
  rm -f "$TMP_SUDO"
  fail "sudoers syntax check failed"
fi
mv -f "$TMP_SUDO" /etc/sudoers.d/cca80-panel
chmod 0440 /etc/sudoers.d/cca80-panel

log "installing systemd unit"
install -m 0644 -o root -g root "$UNIT_SRC" /etc/systemd/system/cca80-panel.service
install -m 0644 -o root -g root "$WEBDAV_UNIT_SRC" /etc/systemd/system/cca80-webdav.service
systemctl daemon-reload
systemctl enable cca80-panel.service >/dev/null

# Hot-deploy the config-preserving OTA initramfs hook/script so the board can
# keep its configuration on the next /ota upgrade without re-flashing first.
OTA_HOOK_SRC="$STAGE/deploy/ota/hook"
OTA_SCRIPT_SRC="$STAGE/deploy/ota/cca80-ota"
if [ -f "$OTA_HOOK_SRC" ] && [ -f "$OTA_SCRIPT_SRC" ]; then
  log "installing OTA initramfs hook/script and rebuilding initramfs (config-preserving OTA)"
  install -d -m 0755 -o root -g root /etc/initramfs-tools/hooks /etc/initramfs-tools/scripts/local-top /etc/cca80-ota
  [ -f /etc/initramfs-tools/scripts/local-top/cca80-ota ] && cp -a /etc/initramfs-tools/scripts/local-top/cca80-ota "$BACKUP_DIR/ota-cca80-ota" || true
  [ -f /etc/initramfs-tools/hooks/cca80-ota ] && cp -a /etc/initramfs-tools/hooks/cca80-ota "$BACKUP_DIR/ota-hook" || true
  install -m 0755 -o root -g root "$OTA_HOOK_SRC" /etc/initramfs-tools/hooks/cca80-ota
  install -m 0755 -o root -g root "$OTA_SCRIPT_SRC" /etc/initramfs-tools/scripts/local-top/cca80-ota
  if ! update-initramfs -u -k all; then
    fail "update-initramfs failed while installing config-preserving OTA hook/script"
  fi
  [ -e /boot/uInitrd ] || fail "update-initramfs did not produce /boot/uInitrd"
  date -u +%Y-%m-%dT%H:%M:%SZ > /etc/cca80-ota/initrd-ready
  chmod 0644 /etc/cca80-ota/initrd-ready
  ota_status_out="$(/usr/local/libexec/cca80-panel-helper ota-status 2>/dev/null || true)"
  printf '%s\n' "$ota_status_out" | grep -q '"supported":true' || fail "helper ota-status not supported after initramfs rebuild: $ota_status_out"
  log "OTA initramfs updated (config-preserving OTA enabled)"
else
  log "WARN: OTA initramfs source not staged; skipping OTA initramfs update"
fi

log "starting/restarting cca80-panel.service"
systemctl restart cca80-panel.service

healthy=0
for i in $(seq 1 30); do
  if curl -fsS --max-time 2 "http://127.0.0.1:${PANEL_PORT}/healthz" >/tmp/cca80-health.json 2>/dev/null; then
    healthy=1
    break
  fi
  sleep 0.5
done
if [ "$healthy" -ne 1 ]; then
  log "ERROR: health check failed on port ${PANEL_PORT}; rolling back to backup if available"
  systemctl stop cca80-panel.service || true
  if [ -f "$BACKUP_DIR/cca80-panel" ]; then
    install -m 0755 -o root -g root "$BACKUP_DIR/cca80-panel" /opt/cca80-panel/cca80-panel
  fi
  if [ -f "$BACKUP_DIR/cca80-panel.service" ]; then
    install -m 0644 -o root -g root "$BACKUP_DIR/cca80-panel.service" /etc/systemd/system/cca80-panel.service
  fi
  if [ -f "$BACKUP_DIR/panel.env" ]; then
    install -m 0640 -o root -g cca80 "$BACKUP_DIR/panel.env" "$ENV_FILE"
  fi
  systemctl daemon-reload
  systemctl start cca80-panel.service || true
  journalctl -u cca80-panel.service -n 40 --no-pager >&2 || true
  exit 1
fi

log "healthz: $(cat /tmp/cca80-health.json)"

log "post-install: unified share management (Samba + WebDAV)"
if ! command -v smbd >/dev/null 2>&1 && command -v apt-get >/dev/null 2>&1; then
  log "samba not found; installing samba samba-common-bin (best effort)"
  timeout 120 apt-get update -qq || log "WARN: apt-get update failed (offline?)"
  timeout 180 env DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends samba samba-common-bin || log "WARN: samba install failed; Samba sharing will stay unavailable until installed"
fi
share_init_out="$(/usr/local/libexec/cca80-panel-helper share-init 2>&1 || true)"
if ! printf '%s\n' "$share_init_out" | grep -q '"ok":true'; then
  fail "helper share-init failed: $share_init_out"
fi
log "helper share-init: ok"
if grep -Eq '"samba_enabled"[[:space:]]*:[[:space:]]*true' /etc/cca80-shares/config.json; then
  if command -v smbd >/dev/null 2>&1; then
    systemctl enable smbd.service >/dev/null 2>&1 || true
    systemctl restart smbd.service || log "WARN: smbd.service restart failed (check 'journalctl -u smbd')"
  else
    log "WARN: config enables Samba but samba is not installed; Samba share page will report unsupported"
  fi
fi
if grep -Eq '"webdav_enabled"[[:space:]]*:[[:space:]]*true' /etc/cca80-shares/config.json; then
  systemctl enable cca80-webdav.service >/dev/null 2>&1 || true
  systemctl restart cca80-webdav.service || log "WARN: cca80-webdav.service restart failed (check 'journalctl -u cca80-webdav')"
fi
if systemctl is-active --quiet smbd.service; then log "smbd.service active (SMB port 445)"; else log "WARN: smbd.service not active"; fi
if systemctl is-active --quiet cca80-webdav.service; then log "cca80-webdav.service active"; else log "WARN: cca80-webdav.service not active"; fi
log "service status:"
systemctl --no-pager --full status cca80-panel.service | head -n 18 || true
PID="$(systemctl show -p MainPID --value cca80-panel.service)"
if [ -n "$PID" ] && [ "$PID" != "0" ] && [ -r "/proc/$PID/status" ]; then
  log "RSS: $(grep -E '^(VmRSS|VmHWM):' /proc/$PID/status | tr '\n' ' ')"
fi

log "postflight: management plane (informational)"
ip -4 -br addr show dev br0 || true
ip rule show | grep -E '1680[0-9]' || log "WARN: relayd ip rules missing (only relevant after WiFi is configured; guard timer restores them)"
if systemctl is-active relayd.service >/dev/null 2>&1; then
  log "relayd.service active"
else
  log "relayd.service inactive (normal on first boot before WiFi is configured)"
fi
if ss -ltn 2>/dev/null | grep -Eq ':8080[[:space:]]'; then
  log "WARN: port 8080 still has a listener"
else
  log "port 8080: no listener (only 80 is exposed by cca80-panel)"
fi

PANEL_URL_HOST="${MGMT_CIDR%%/*}"
if [ -n "$PANEL_URL_HOST" ]; then
  log "done. Panel URL: http://${PANEL_URL_HOST}/ (default admin / cca80-admin unless panel.env changed)"
else
  log "done. Panel listens on port ${PANEL_PORT} (default admin / cca80-admin unless panel.env changed)"
fi