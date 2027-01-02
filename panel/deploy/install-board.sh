#!/bin/bash
# FireRouter management panel installer (run as root on the board).
# Reads staging directory layout:
#   ./firerouter-panel ./firerouter-panel-helper ./firerouter-webdav
#   ./deploy/firerouter-panel.service ./deploy/firerouter-webdav.service ./deploy/panel.env.example ./deploy/firerouter-panel.sudoers
set -euo pipefail

STAGE="$(cd "$(dirname "$0")/.." && pwd)"
PANEL_BIN="$STAGE/firerouter-panel"
HELPER_BIN="$STAGE/firerouter-panel-helper"
WEBDAV_BIN="$STAGE/firerouter-webdav"
UNIT_SRC="$STAGE/deploy/firerouter-panel.service"
WEBDAV_UNIT_SRC="$STAGE/deploy/firerouter-webdav.service"
MIGRATE_UNIT_SRC="$STAGE/deploy/firerouter-legacy-migrate.service"
ENV_SRC="$STAGE/deploy/panel.env.example"
SUDOERS_SRC="$STAGE/deploy/firerouter-panel.sudoers"

log() { echo "[install] $*"; }
fail() { echo "[install][ERROR] $*" >&2; exit 1; }

# 校验 /boot/uInitrd（uImage legacy 头 + gzip cpio）完整性，并确认内嵌 OTA 脚本存在。
# 必须在 sync + drop_caches 后从存储重新读取再校验一次，防止页缓存中“看似成功”但断电后 U-Boot 读到残缺文件。
verify_uinitrd_artifact() {
  local path="$1" real
  real="$(readlink -f "$path" 2>/dev/null || echo "$path")"
  [ -f "$real" ] || { echo "verify_uinitrd: missing $path -> $real" >&2; return 1; }
  python3 - "$real" <<'PY'
import gzip, struct, sys, zlib
p = sys.argv[1]
b = open(p, 'rb').read()
if len(b) < 64:
    sys.exit('uInitrd too short: %s' % p)
magic, hcrc = struct.unpack('>II', b[:8])
if magic != 0x27051956:
    sys.exit('uInitrd bad legacy magic: %08x' % magic)
size = struct.unpack('>I', b[12:16])[0]
dcrc = struct.unpack('>I', b[24:28])[0]
if len(b) != 64 + size:
    sys.exit('uInitrd size mismatch: file=%d header=%d' % (len(b), 64 + size))
hdr = bytearray(b[:64])
hdr[4:8] = b'\0\0\0\0'
hc = zlib.crc32(hdr) & 0xffffffff
if hc != hcrc:
    sys.exit('uInitrd header CRC mismatch: stored=%08x calc=%08x' % (hcrc, hc))
dc = zlib.crc32(b[64:]) & 0xffffffff
if dc != dcrc:
    sys.exit('uInitrd data CRC mismatch: stored=%08x calc=%08x' % (dcrc, dc))
try:
    raw = gzip.decompress(b[64:])
except Exception as e:
    sys.exit('uInitrd gzip decompress failed: %s' % e)
off = 0
found = False
count = 0
while off + 110 <= len(raw):
    h = raw[off:off + 110]
    if not h.startswith(b'070701'):
        break
    try:
        filesize = int(h[54:62], 16)
        namesize = int(h[94:102], 16)
    except ValueError:
        sys.exit('uInitrd malformed cpio header')
    off += 110
    name = raw[off:off + namesize - 1].decode('utf-8', 'replace').lstrip('./')
    off = (off + namesize + 3) & ~3
    body = raw[off:off + filesize]
    off = (off + filesize + 3) & ~3
    count += 1
    if name == 'scripts/local-top/firerouter-ota':
        found = True
        if b'ota-data-partition' not in body or b'ota-restore' not in body:
            sys.exit('uInitrd OTA script missing required hooks')
    if name == 'TRAILER!!!':
        break
if not found:
    sys.exit('uInitrd OTA script missing')
print('uInitrd OK: %s size=%d dcrc=%08x entries=%d' % (p, len(b), dcrc, count))
PY
}

[ "$(id -u)" -eq 0 ] || fail "must run as root"
for f in "$PANEL_BIN" "$HELPER_BIN" "$WEBDAV_BIN" "$UNIT_SRC" "$WEBDAV_UNIT_SRC" "$ENV_SRC" "$SUDOERS_SRC"; do
  [ -f "$f" ] || fail "missing staging file: $f"
done
[ -f "$MIGRATE_UNIT_SRC" ] || log "WARN: firerouter-legacy-migrate.service not staged; skip installing legacy migration unit"

log "preflight: checking management plane (informational; install only replaces panel/helper/webdav binaries)"
MGMT_CONF="${MGMT_CONF:-/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf}"
RELAYD_ENV="${RELAYD_ENV:-/etc/firerouter/relayd.env}"
NETWORK_SETTINGS="${NETWORK_SETTINGS:-/etc/firerouter/panel/network.json}"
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
DATA_DIR="/var/lib/firerouter/panel"
ENV_FILE="/etc/firerouter/panel/panel.env"
BACKUP_DIR="$DATA_DIR/backups/install-$TS"
mkdir -p "$BACKUP_DIR"

log "creating system user firerouter"
if ! id firerouter >/dev/null 2>&1; then
  useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin --user-group firerouter
fi
# Optional groups for future audio inspection; ignore if absent.
for grp in audio bluetooth; do
  if getent group "$grp" >/dev/null 2>&1; then usermod -aG "$grp" firerouter || true; fi
done

# --- firerouter-sso: shared secret for panel /iot single sign-on (idempotent) ---
# Contract: /etc/firerouter/sso.key root:firerouter-sso 0640, 64 lowercase hex chars;
# group firerouter-sso contains firerouter (panel) and firerouter-iot (gateway).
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
if id -nG firerouter 2>/dev/null | tr ' ' '\n' | grep -qx "$SSO_GROUP"; then
  log "user firerouter already in group $SSO_GROUP"
else
  usermod -aG "$SSO_GROUP" firerouter || fail "failed to add firerouter to $SSO_GROUP"
  log "user firerouter added to group $SSO_GROUP"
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
install -d -m 0755 -o root -g root /opt/firerouter/panel /etc/firerouter/panel /usr/local/libexec
install -d -m 0750 -o firerouter -g firerouter "$DATA_DIR" "$DATA_DIR/site" "$DATA_DIR/site/files" "$DATA_DIR/music" \
  "$DATA_DIR/proxy" "$DATA_DIR/proxy/configs" "$DATA_DIR/proxy/runtime" "$DATA_DIR/backups" \
  /var/lib/firerouter/ota
# 独立数据分区 p2 上的 OTA 暂存目录：面板大固件包优先上传到这里，避免写满 2 GiB 的 p1 rootfs。
if grep -qs ' /mnt/firerouter-data ' /proc/mounts; then
  install -d -m 0750 -o firerouter -g firerouter /mnt/firerouter-data/ota
fi
# 统一共享管理配置目录与默认共享根目录（已有用户配置不会被覆盖，share-init 幂等）
install -d -m 0750 -o root -g root /etc/firerouter/shares
install -d -m 0775 -o root -g root /srv/shares

log "backing up existing binaries (if any)"
[ -f /opt/firerouter/panel/firerouter-panel ] && cp -a /opt/firerouter/panel/firerouter-panel "$BACKUP_DIR/firerouter-panel" || true
[ -f /opt/firerouter/panel/firerouter-webdav ] && cp -a /opt/firerouter/panel/firerouter-webdav "$BACKUP_DIR/firerouter-webdav" || true
[ -f /usr/local/libexec/firerouter-panel-helper ] && cp -a /usr/local/libexec/firerouter-panel-helper "$BACKUP_DIR/firerouter-panel-helper" || true
if [ -f /etc/systemd/system/firerouter-panel.service ]; then cp -a /etc/systemd/system/firerouter-panel.service "$BACKUP_DIR/firerouter-panel.service"; fi
if [ -f /etc/systemd/system/firerouter-webdav.service ]; then cp -a /etc/systemd/system/firerouter-webdav.service "$BACKUP_DIR/firerouter-webdav.service"; fi
if [ -f "$ENV_FILE" ]; then cp -a "$ENV_FILE" "$BACKUP_DIR/panel.env"; fi

log "installing binaries"
install -m 0755 -o root -g root "$HELPER_BIN" /usr/local/libexec/firerouter-panel-helper.new
mv -f /usr/local/libexec/firerouter-panel-helper.new /usr/local/libexec/firerouter-panel-helper
install -m 0755 -o root -g root "$PANEL_BIN" /opt/firerouter/panel/firerouter-panel.new
mv -f /opt/firerouter/panel/firerouter-panel.new /opt/firerouter/panel/firerouter-panel
install -m 0755 -o root -g root "$WEBDAV_BIN" /opt/firerouter/panel/firerouter-webdav.new
mv -f /opt/firerouter/panel/firerouter-webdav.new /opt/firerouter/panel/firerouter-webdav

if [ -d /etc/cca80-panel ] || [ -d /var/lib/cca80-panel ] || [ -d /etc/cca80-shares ] || [ -d /etc/cca80-iot ]; then
  log "migrating legacy CC-A80 config/data paths into FireRouter namespace"
  systemctl stop cca80-panel.service cca80-webdav.service 2>/dev/null || true
  systemctl disable cca80-panel.service cca80-webdav.service 2>/dev/null || true
  if /usr/local/libexec/firerouter-panel-helper migrate-legacy >/tmp/firerouter-migrate-legacy.json; then
    log "legacy migration: $(cat /tmp/firerouter-migrate-legacy.json)"
  else
    fail "legacy migration failed: $(cat /tmp/firerouter-migrate-legacy.json 2>/dev/null || true)"
  fi
fi
# 迁移后旧 cca80 数据文件属主仍是旧 uid/gid；新面板以 firerouter 用户运行，递归修正属主。
if [ -d "$DATA_DIR" ]; then
  chown -R firerouter:firerouter "$DATA_DIR" 2>/dev/null || true
fi

log "installing env file (preserving existing settings)"
if [ ! -f "$ENV_FILE" ]; then
  install -m 0640 -o root -g firerouter "$ENV_SRC" "$ENV_FILE"
else
  log "existing $ENV_FILE kept"
  chown root:firerouter "$ENV_FILE" && chmod 0640 "$ENV_FILE"
fi
# 健康检查端口按 panel.env 中的 FIREROUTER_ADDR 推导（默认 80）
PANEL_PORT="$(sed -n -E 's/^[[:space:]]*FIREROUTER_ADDR=.*:([0-9]+)[[:space:]]*$/\1/p' "$ENV_FILE" | tail -n 1)"
[ -n "$PANEL_PORT" ] || PANEL_PORT=80
log "panel health check port: $PANEL_PORT"

log "installing sudoers rule"
TMP_SUDO="/etc/sudoers.d/.firerouter-panel.tmp"
install -m 0440 -o root -g root "$SUDOERS_SRC" "$TMP_SUDO"
if ! visudo -cf "$TMP_SUDO" >/dev/null; then
  rm -f "$TMP_SUDO"
  fail "sudoers syntax check failed"
fi
mv -f "$TMP_SUDO" /etc/sudoers.d/firerouter-panel
chmod 0440 /etc/sudoers.d/firerouter-panel

log "installing systemd unit"
install -m 0644 -o root -g root "$UNIT_SRC" /etc/systemd/system/firerouter-panel.service
install -m 0644 -o root -g root "$WEBDAV_UNIT_SRC" /etc/systemd/system/firerouter-webdav.service
if [ -f "$MIGRATE_UNIT_SRC" ]; then
  install -m 0644 -o root -g root "$MIGRATE_UNIT_SRC" /etc/systemd/system/firerouter-legacy-migrate.service
fi
systemctl daemon-reload
systemctl enable firerouter-panel.service >/dev/null
if [ -f /etc/systemd/system/firerouter-legacy-migrate.service ]; then systemctl enable firerouter-legacy-migrate.service >/dev/null 2>&1 || true; fi

# Hot-deploy the config-preserving OTA initramfs hook/script so the board can
# keep its configuration on the next /ota upgrade without re-flashing first.
OTA_HOOK_SRC="$STAGE/deploy/ota/hook"
OTA_SCRIPT_SRC="$STAGE/deploy/ota/firerouter-ota"
if [ -f "$OTA_HOOK_SRC" ] && [ -f "$OTA_SCRIPT_SRC" ]; then
  log "installing OTA initramfs hook/script and rebuilding initramfs (config-preserving OTA)"
  install -d -m 0755 -o root -g root /etc/initramfs-tools/hooks /etc/initramfs-tools/scripts/local-top /etc/firerouter/ota
  [ -f /etc/initramfs-tools/scripts/local-top/firerouter-ota ] && cp -a /etc/initramfs-tools/scripts/local-top/firerouter-ota "$BACKUP_DIR/ota-firerouter-ota" || true
  [ -f /etc/initramfs-tools/hooks/firerouter-ota ] && cp -a /etc/initramfs-tools/hooks/firerouter-ota "$BACKUP_DIR/ota-hook" || true
  # 重建 initramfs 前先备份当前可启动的 uInitrd/initrd.img；校验失败可原样恢复，避免断电后无法启动。
  BOOT_BACKUP_DIR="$BACKUP_DIR/boot-initrd"
  mkdir -p "$BOOT_BACKUP_DIR"
  UINITRD_REAL="$(readlink -f /boot/uInitrd 2>/dev/null || true)"
  INITRD_IMG_REAL="$(readlink -f "/boot/initrd.img-$(uname -r)" 2>/dev/null || true)"
  if [ -n "$UINITRD_REAL" ] && [ -f "$UINITRD_REAL" ]; then cp -a "$UINITRD_REAL" "$BOOT_BACKUP_DIR/uInitrd.backup"; fi
  if [ -n "$INITRD_IMG_REAL" ] && [ -f "$INITRD_IMG_REAL" ]; then cp -a "$INITRD_IMG_REAL" "$BOOT_BACKUP_DIR/initrd.backup"; fi
  restore_boot_artifacts() {
    if [ -f "$BOOT_BACKUP_DIR/uInitrd.backup" ] && [ -n "$UINITRD_REAL" ]; then
      cp -a "$BOOT_BACKUP_DIR/uInitrd.backup" "$UINITRD_REAL"
      log "restored previous boot initrd: $UINITRD_REAL"
    fi
    if [ -f "$BOOT_BACKUP_DIR/initrd.backup" ] && [ -n "$INITRD_IMG_REAL" ]; then
      cp -a "$BOOT_BACKUP_DIR/initrd.backup" "$INITRD_IMG_REAL"
    fi
    sync
  }
  install -m 0755 -o root -g root "$OTA_HOOK_SRC" /etc/initramfs-tools/hooks/firerouter-ota
  install -m 0755 -o root -g root "$OTA_SCRIPT_SRC" /etc/initramfs-tools/scripts/local-top/firerouter-ota
  # 移除旧 CC-A80 命名时代的 OTA initramfs 钩子/脚本，避免旧脚本残留进 initrd。
  for legacy_ota in /etc/initramfs-tools/hooks/cca80-ota /etc/initramfs-tools/scripts/local-top/cca80-ota; do
    if [ -f "$legacy_ota" ]; then
      cp -a "$legacy_ota" "$BACKUP_DIR/legacy-$(basename "$legacy_ota")-$(basename "$(dirname "$legacy_ota")")" || true
      rm -f "$legacy_ota"
    fi
  done
  if ! update-initramfs -u -k all; then
    restore_boot_artifacts
    fail "update-initramfs failed while installing config-preserving OTA hook/script"
  fi
  if [ ! -e /boot/uInitrd ]; then
    restore_boot_artifacts
    fail "update-initramfs did not produce /boot/uInitrd"
  fi
  if ! verify_uinitrd_artifact /boot/uInitrd; then
    restore_boot_artifacts
    fail "uInitrd verification failed after update-initramfs; previous initrd restored"
  fi
  # 强制落盘并丢弃页缓存后，再从存储读回完整校验一次；失败同样回滚旧 initrd。
  sync
  ( echo 3 > /proc/sys/vm/drop_caches ) 2>/dev/null || true
  sync
  if ! verify_uinitrd_artifact /boot/uInitrd; then
    restore_boot_artifacts
    fail "uInitrd readback verification failed after sync; previous initrd restored"
  fi
  date -u +%Y-%m-%dT%H:%M:%SZ > /etc/firerouter/ota/initrd-ready
  chmod 0644 /etc/firerouter/ota/initrd-ready
  sync
  ota_status_out="$(/usr/local/libexec/firerouter-panel-helper ota-status 2>/dev/null || true)"
  printf '%s\n' "$ota_status_out" | grep -q '"supported":true' || fail "helper ota-status not supported after initramfs rebuild: $ota_status_out"
  log "OTA initramfs updated and verified (config-preserving OTA enabled)"
else
  log "WARN: OTA initramfs source not staged; skipping OTA initramfs update"
fi

log "starting/restarting firerouter-panel.service"
systemctl restart firerouter-panel.service

healthy=0
for i in $(seq 1 30); do
  if curl -fsS --max-time 2 "http://127.0.0.1:${PANEL_PORT}/healthz" >/tmp/firerouter-health.json 2>/dev/null; then
    healthy=1
    break
  fi
  sleep 0.5
done
if [ "$healthy" -ne 1 ]; then
  log "ERROR: health check failed on port ${PANEL_PORT}; rolling back to backup if available"
  systemctl stop firerouter-panel.service || true
  if [ -f "$BACKUP_DIR/firerouter-panel" ]; then
    install -m 0755 -o root -g root "$BACKUP_DIR/firerouter-panel" /opt/firerouter/panel/firerouter-panel
  fi
  if [ -f "$BACKUP_DIR/firerouter-panel.service" ]; then
    install -m 0644 -o root -g root "$BACKUP_DIR/firerouter-panel.service" /etc/systemd/system/firerouter-panel.service
  fi
  if [ -f "$BACKUP_DIR/panel.env" ]; then
    install -m 0640 -o root -g firerouter "$BACKUP_DIR/panel.env" "$ENV_FILE"
  fi
  systemctl daemon-reload
  systemctl start firerouter-panel.service || true
  journalctl -u firerouter-panel.service -n 40 --no-pager >&2 || true
  exit 1
fi

log "healthz: $(cat /tmp/firerouter-health.json)"

log "post-install: unified share management (Samba + WebDAV)"
if ! command -v smbd >/dev/null 2>&1 && command -v apt-get >/dev/null 2>&1; then
  log "samba not found; installing samba samba-common-bin (best effort)"
  timeout 120 apt-get update -qq || log "WARN: apt-get update failed (offline?)"
  timeout 180 env DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends samba samba-common-bin || log "WARN: samba install failed; Samba sharing will stay unavailable until installed"
fi
share_init_out="$(/usr/local/libexec/firerouter-panel-helper share-init 2>&1 || true)"
if ! printf '%s\n' "$share_init_out" | grep -q '"ok":true'; then
  fail "helper share-init failed: $share_init_out"
fi
log "helper share-init: ok"
if grep -Eq '"samba_enabled"[[:space:]]*:[[:space:]]*true' /etc/firerouter/shares/config.json; then
  if command -v smbd >/dev/null 2>&1; then
    systemctl enable smbd.service >/dev/null 2>&1 || true
    systemctl restart smbd.service || log "WARN: smbd.service restart failed (check 'journalctl -u smbd')"
  else
    log "WARN: config enables Samba but samba is not installed; Samba share page will report unsupported"
  fi
fi
if grep -Eq '"webdav_enabled"[[:space:]]*:[[:space:]]*true' /etc/firerouter/shares/config.json; then
  systemctl enable firerouter-webdav.service >/dev/null 2>&1 || true
  systemctl restart firerouter-webdav.service || log "WARN: firerouter-webdav.service restart failed (check 'journalctl -u firerouter-webdav')"
fi
if systemctl is-active --quiet smbd.service; then log "smbd.service active (SMB port 445)"; else log "WARN: smbd.service not active"; fi
if systemctl is-active --quiet firerouter-webdav.service; then log "firerouter-webdav.service active"; else log "WARN: firerouter-webdav.service not active"; fi
log "service status:"
systemctl --no-pager --full status firerouter-panel.service | head -n 18 || true
PID="$(systemctl show -p MainPID --value firerouter-panel.service)"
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
  log "port 8080: no listener (only 80 is exposed by firerouter-panel)"
fi

PANEL_URL_HOST="${MGMT_CIDR%%/*}"
if [ -n "$PANEL_URL_HOST" ]; then
  log "done. Panel URL: http://${PANEL_URL_HOST}/ (default admin / firerouter-admin unless panel.env changed)"
else
  log "done. Panel listens on port ${PANEL_PORT} (default admin / firerouter-admin unless panel.env changed)"
fi