#!/bin/bash
# =============================================================================
# bake-apps.sh — 将 FireRouter 平台应用（panel / firerouterIoT / relayd）预装进已挂载的目标 rootfs
#
# 用法（仅由 build-image.sh 以 root 在 WSL 中调用）:
#   bash build/bake-apps.sh <mounted-rootfs>
#
# 板级差异来自 boards/<board>/profile.json（可用 FIREROUTER_BOARD 或
# FIREROUTER_BOARD_PROFILE 指定）：架构校验、网络模式/relayd 是否启用、OTA
# boot_artifact 以及 boards/<board>/hook.sh 的板级钩子均由 profile 驱动。
#
# 默认从本仓库现有构建产物读取二进制（不入 Git）:
#   panel/dist/firerouter-panel, panel/dist/firerouter-panel-helper, panel/dist/firerouter-webdav
#   iot-gateway/dist/firerouter-iot, iot-gateway/deploy/firerouter-iot-helper
#   relayd/relayd
# 可用 PANEL_BIN / PANEL_HELPER_BIN / WEBDAV_BIN / IOT_BIN / RELAYD_BIN 环境变量覆盖。
#
# WiFi netplan（不再强制依赖构建者的真实 WiFi 凭据）:
#   - 默认使用 relayd/20-firerouter.yaml：不含 WiFi 凭据的通用首启模板，首次通过
#     网口 http://192.168.1.253/ 登录后按初始化向导配置 WiFi；
#   - 可选预置：显式设置 WIFI_NETPLAN=/path/to/netplan.yaml（需含真实 access-points），
#     或同时设置 FIREROUTER_WIFI_SSID / FIREROUTER_WIFI_PASSWORD 由 .example 模板生成；
#   - 预置时 relayd 开机直接启动；通用模板时 firerouter-setup-dhcp.service 提供网口
#     临时 DHCP，WiFi 在向导中配置并确认后自动切到 relayd + 上游 DHCP。
# =============================================================================
set -Eeuo pipefail

MNT="${1:?用法: bake-apps.sh <已挂载的 rootfs 目录>}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

PANEL_BIN="${PANEL_BIN:-$PROJECT_DIR/panel/dist/firerouter-panel}"
PANEL_HELPER_BIN="${PANEL_HELPER_BIN:-$PROJECT_DIR/panel/dist/firerouter-panel-helper}"
WEBDAV_BIN="${WEBDAV_BIN:-$PROJECT_DIR/panel/dist/firerouter-webdav}"
IOT_BIN="${IOT_BIN:-$PROJECT_DIR/iot-gateway/dist/firerouter-iot}"
RELAYD_BIN="${RELAYD_BIN:-$PROJECT_DIR/relayd/relayd}"
WIFI_NETPLAN_EXPLICIT="${WIFI_NETPLAN:-}"
# 管理 IP（br0 / br0:1）默认 192.168.1.253/24；可用 FIREROUTER_MGMT_CIDR 覆盖（如
# 192.168.10.253/24，配合与上行 WiFi 不同网段的局域网）。会写入
# 10-mgmt-label.conf 与 /etc/firerouter/relayd.env，并供 mgmt-ip/relayd 使用。
MGMT_CIDR="${FIREROUTER_MGMT_CIDR:-192.168.1.253/24}"
MGMT_IP="${MGMT_CIDR%/*}"
if ! printf '%s' "$MGMT_CIDR" | grep -Eq '^([0-9]{1,3}\.){3}[0-9]{1,3}/([1-9]|[12][0-9]|3[0-2])$'; then
    echo "[bake-apps][ERROR] FIREROUTER_MGMT_CIDR 非法: $MGMT_CIDR（应为 IPv4/prefix）" >&2
    exit 1
fi

PANEL_DEPLOY="$PROJECT_DIR/panel/deploy"
IOT_DEPLOY="$PROJECT_DIR/iot-gateway/deploy"
RELAYD_DIR="$PROJECT_DIR/relayd"
OTA_HOOK="$PROJECT_DIR/ota/initramfs/hook"
OTA_SCRIPT="$PROJECT_DIR/ota/initramfs/firerouter-ota"
BOARD_PROFILE="${FIREROUTER_BOARD_PROFILE:-$PROJECT_DIR/boards/${FIREROUTER_BOARD:-cubieboard4}/profile.json}"

log()  { echo "[bake-apps] $*"; }
warn() { echo "[bake-apps][WARN] $*" >&2; }
die()  { echo "[bake-apps][ERROR] $*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "请以 root 运行（由 build-image.sh 调用）"
[ -d "$MNT/etc" ] || die "根文件系统挂载目录无效: $MNT"
[ -f "$BOARD_PROFILE" ] || die "缺少板级 profile: $BOARD_PROFILE"
command -v python3 >/dev/null 2>&1 || die "缺少 python3（解析 board profile 需要）"

# 读取 board profile 字段：profile_get id / arch / features.relayd / ota.boot_artifact ...
profile_get() {
    python3 - "$BOARD_PROFILE" "$1" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
cur = d
for key in sys.argv[2].split("."):
    if not isinstance(cur, dict) or key not in cur:
        sys.exit(1)
    cur = cur[key]
if isinstance(cur, bool):
    print("1" if cur else "0")
elif isinstance(cur, list):
    print(" ".join(str(x) for x in cur))
elif cur is None:
    print("")
else:
    print(cur)
PY
}
BOARD_ID="$(profile_get id)" || die "board profile 缺少 id: $BOARD_PROFILE"
BOARD_ARCH="$(profile_get arch)" || die "board profile 缺少 arch: $BOARD_PROFILE"
FEATURE_WIFI="$(profile_get features.wifi 2>/dev/null || echo 0)"
FEATURE_RELAYD="$(profile_get features.relayd 2>/dev/null || echo 0)"
OTA_BOOT_ARTIFACT="$(profile_get ota.boot_artifact 2>/dev/null || true)"
[ -n "$OTA_BOOT_ARTIFACT" ] || OTA_BOOT_ARTIFACT="/boot/uInitrd"
BOARD_HOOK="$PROJECT_DIR/boards/$BOARD_ID/hook.sh"
log "board profile: id=$BOARD_ID arch=$BOARD_ARCH wifi=$FEATURE_WIFI relayd=$FEATURE_RELAYD ota_boot_artifact=$OTA_BOOT_ARTIFACT"
RELAYD_NOTE=""
if [ "$FEATURE_RELAYD" = "1" ]; then RELAYD_NOTE=" / relayd"; fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

ce() {
    chroot "$MNT" /usr/bin/env -i \
        PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
        HOME=/root LANG=C LC_ALL=C "$@"
}

# ---------------------------------------------------------------------------
# 0. 检查输入二进制与部署文件
# ---------------------------------------------------------------------------
elf_matches_board() {
    local bin="$1" desc
    desc="$(file -b "$bin" 2>/dev/null || true)"
    case "$BOARD_ARCH" in
        armv7|armhf) printf '%s' "$desc" | grep -q 'ELF 32-bit.*ARM' ;;
        arm64|aarch64) printf '%s' "$desc" | grep -qE 'ELF 64-bit.*(ARM aarch64|aarch64)' ;;
        amd64|x86_64) printf '%s' "$desc" | grep -q 'ELF 64-bit.*x86-64' ;;
        *) die "不支持的 board arch: $BOARD_ARCH" ;;
    esac
}
for b in "$PANEL_BIN" "$PANEL_HELPER_BIN" "$WEBDAV_BIN" "$IOT_BIN"; do
    [ -f "$b" ] || die "缺少应用二进制: $b（先构建 panel / iot-gateway）"
    elf_matches_board "$b" || die "二进制架构与 board profile ($BOARD_ID/$BOARD_ARCH) 不匹配: $b ($(file -b "$b"))"
done
if [ "$FEATURE_RELAYD" = "1" ]; then
    [ -f "$RELAYD_BIN" ] || die "缺少应用二进制: $RELAYD_BIN"
    elf_matches_board "$RELAYD_BIN" || die "relayd 架构与 board profile ($BOARD_ID/$BOARD_ARCH) 不匹配: $RELAYD_BIN"
fi
DEPLOY_FILES=(
    "$PANEL_DEPLOY/firerouter-panel.service" "$PANEL_DEPLOY/firerouter-webdav.service" "$PANEL_DEPLOY/firerouter-legacy-migrate.service" "$PANEL_DEPLOY/panel.env.example" "$PANEL_DEPLOY/firerouter-panel.sudoers"
    "$IOT_DEPLOY/firerouter-iot.service" "$IOT_DEPLOY/firerouter-iot-helper" "$IOT_DEPLOY/firerouter-iot.sudoers"
    "$IOT_DEPLOY/config.example.json" "$IOT_DEPLOY/setup-sso-key.sh"
    "$OTA_HOOK" "$OTA_SCRIPT" "$BOARD_PROFILE"
)
if [ "$FEATURE_RELAYD" = "1" ]; then
    DEPLOY_FILES+=(
        "$RELAYD_DIR/relayd.service" "$RELAYD_DIR/firerouter-relayd-pre.sh" "$RELAYD_DIR/firerouter-relayd-guard.sh"
        "$RELAYD_DIR/firerouter-relayd-guard.service" "$RELAYD_DIR/firerouter-relayd-guard.timer"
        "$RELAYD_DIR/rollback-relayd.sh" "$RELAYD_DIR/99-firerouter-relayd.conf" "$RELAYD_DIR/10-wlan0-promisc.conf"
        "$RELAYD_DIR/20-firerouter.yaml" "$RELAYD_DIR/firerouter-wifi-configured.sh"
        "$RELAYD_DIR/firerouter-setup-dhcp-pre.sh" "$RELAYD_DIR/firerouter-setup-dhcp.service"
        "$RELAYD_DIR/firerouter-mgmt-ip.sh" "$RELAYD_DIR/firerouter-mgmt-ip.service"
        "$RELAYD_DIR/firerouter-ap-pre.sh" "$RELAYD_DIR/firerouter-ap.service"
    )
fi
for f in "${DEPLOY_FILES[@]}"; do
    [ -f "$f" ] || die "缺少部署文件: $f"
done

# ---------------------------------------------------------------------------
# 1. WiFi / relayd netplan 配置（默认通用首启模板，不写入/不需要真实凭据）
# ---------------------------------------------------------------------------
WIFI_PRECONFIGURED=0
if [ "$FEATURE_RELAYD" = "1" ] && [ "$FEATURE_WIFI" = "1" ]; then
if [ -n "$WIFI_NETPLAN_EXPLICIT" ]; then
    WIFI_NETPLAN="$WIFI_NETPLAN_EXPLICIT"
    [ -f "$WIFI_NETPLAN" ] || die "指定的 WIFI_NETPLAN 不存在: $WIFI_NETPLAN"
elif [ -n "${FIREROUTER_WIFI_SSID:-}" ] || [ -n "${FIREROUTER_WIFI_PASSWORD:-}" ]; then
    if [ -z "${FIREROUTER_WIFI_SSID:-}" ] || [ -z "${FIREROUTER_WIFI_PASSWORD:-}" ]; then
        die "预置 WiFi 时必须同时设置 FIREROUTER_WIFI_SSID 与 FIREROUTER_WIFI_PASSWORD；不设置则使用通用首启模板（首次网口向导配置）"
    fi
    [ -f "$RELAYD_DIR/20-relayd.yaml.example" ] || die "缺少模板 relayd/20-relayd.yaml.example"
    command -v python3 >/dev/null 2>&1 || die "生成 WiFi 配置需要 python3"
    WIFI_NETPLAN="$TMP_DIR/20-relayd.yaml"
    python3 - "$RELAYD_DIR/20-relayd.yaml.example" "$WIFI_NETPLAN" "$FIREROUTER_WIFI_SSID" "$FIREROUTER_WIFI_PASSWORD" <<'PY'
import json, sys
src, dst, ssid, password = sys.argv[1:5]
text = open(src, encoding="utf-8").read()
text = text.replace('"YOUR_WIFI_SSID"', json.dumps(ssid, ensure_ascii=False))
text = text.replace('"YOUR_WIFI_PASSWORD"', json.dumps(password, ensure_ascii=False))
open(dst, "w", encoding="utf-8").write(text)
PY
else
    WIFI_NETPLAN="$RELAYD_DIR/20-firerouter.yaml"
fi
if grep -qE 'YOUR_WIFI_(SSID|PASSWORD)' "$WIFI_NETPLAN"; then
    die "WiFi netplan 仍包含占位符: $WIFI_NETPLAN"
fi
if FIREROUTER_NETPLAN_FILE="$WIFI_NETPLAN" bash "$RELAYD_DIR/firerouter-wifi-configured.sh"; then
    WIFI_PRECONFIGURED=1
    log "WiFi 配置：使用预置 SSID（构建后开机直连）"
else
    if [ -n "$WIFI_NETPLAN_EXPLICIT" ]; then
        warn "指定 netplan 未包含真实 access-points，按通用首启模板处理: $WIFI_NETPLAN"
    elif [ -n "${FIREROUTER_WIFI_SSID:-}" ]; then
        die "生成的 WiFi netplan 未通过校验（未识别到 access-points）: $WIFI_NETPLAN"
    fi
    log "WiFi 配置：通用首启模板（无 WiFi 凭据，首次网口登录后按向导配置）"
fi
fi

# ---------------------------------------------------------------------------
# 2. 系统用户、组与 SSO 共享密钥
# ---------------------------------------------------------------------------
log "创建系统组与运行用户（firerouter / firerouter-iot / firerouter-sso）"
if ! ce getent group firerouter-sso >/dev/null 2>&1; then
    ce groupadd --system firerouter-sso
fi
if ! ce getent group bluetooth >/dev/null 2>&1; then
    ce groupadd --system bluetooth
fi
if ! ce id firerouter >/dev/null 2>&1; then
    ce useradd --system --home-dir /var/lib/firerouter/panel --shell /usr/sbin/nologin --user-group firerouter
fi
if ! ce id firerouter-iot >/dev/null 2>&1; then
    ce useradd --system --home-dir /var/lib/firerouter/iot --shell /usr/sbin/nologin --user-group firerouter-iot
fi
for g in audio bluetooth firerouter-sso; do
    if ce getent group "$g" >/dev/null 2>&1; then
        ce usermod -aG "$g" firerouter
    fi
done
for g in bluetooth firerouter-sso; do
    if ce getent group "$g" >/dev/null 2>&1; then
        ce usermod -aG "$g" firerouter-iot
    fi
done

log "生成 /etc/firerouter/sso.key（panel <-> firerouterIoT 单登录密钥）"
install -m 0755 "$IOT_DEPLOY/setup-sso-key.sh" "$MNT/tmp/setup-sso-key.sh"
ce env SSO_KEY_FILE=/etc/firerouter/sso.key SSO_GROUP=firerouter-sso SSO_USERS="firerouter firerouter-iot" \
    /bin/bash /tmp/setup-sso-key.sh >/dev/null
rm -f "$MNT/tmp/setup-sso-key.sh"
if ! tr -d '\r\n' < "$MNT/etc/firerouter/sso.key" 2>/dev/null | grep -Eq '^[0-9a-f]{64}$'; then
    die "镜像内 /etc/firerouter/sso.key 不是 64 位小写 hex"
fi
[ "$(stat -c '%u:%g %a' "$MNT/etc/firerouter/sso.key")" = "0:$(ce getent group firerouter-sso | cut -d: -f3) 640" ] \
    || die "sso.key 属主/权限不正确"
[ "$(stat -c '%u:%g %a' "$MNT/etc/firerouter")" = "0:0 755" ] || die "/etc/firerouter 属主/权限不正确"

# ---------------------------------------------------------------------------
# 2.5 清理镜像中预置的 SSH 授权公钥（改由面板 /ssh 页面管理）
# ---------------------------------------------------------------------------
log "清理镜像内预置的 SSH 授权公钥（/root/.ssh/authorized_keys 等）"
rm -rf "$MNT/root/.ssh"
if [ -d "$MNT/home" ]; then
    find "$MNT/home" -path '*/.ssh/authorized_keys' -delete 2>/dev/null || true
fi
ssh_left="$(find "$MNT/root" "$MNT/home" -name authorized_keys 2>/dev/null || true)"
[ -z "$ssh_left" ] || die "镜像内仍存在预置 SSH 公钥: $ssh_left"

# ---------------------------------------------------------------------------
# 2.6 关闭 Armbian 首次登录向导并预置 root 密码
#     不处理会让首次 SSH/串口登录强制进入 armbian-firstlogin（要求重新设置 root
#     密码、创建用户、甚至用 Armbian 方式改 netplan），对 appliance 镜像不可接受。
# ---------------------------------------------------------------------------
log "关闭 Armbian 首次登录向导并设置 root 密码（默认 123456，可用 FIREROUTER_ROOT_PASSWORD 覆盖）"
ROOT_PW="${FIREROUTER_ROOT_PASSWORD:-123456}"
[ -n "$ROOT_PW" ] || die "FIREROUTER_ROOT_PASSWORD 不能为空"
rm -f "$MNT/root/.not_logged_in_yet" "$MNT/etc/profile.d/armbian-check-first-login.sh"
printf 'root:%s\n' "$ROOT_PW" | ce chpasswd || die "设置 root 密码失败"
ce passwd -u root >/dev/null 2>&1 || true
ce chage -E -1 -M 99999 -m 0 -W 7 root >/dev/null 2>&1 || true
root_status="$(ce passwd -S root 2>/dev/null || true)"
printf '%s\n' "$root_status" | grep -q '^root P ' || die "root 密码状态异常（应为可用 P）：$root_status"
if ! ce perl -e 'my $h=""; open my $f,"<","/etc/shadow" or exit 2; while(<$f>){ my @a=split(/:/); if($a[0] eq "root"){$h=$a[1]; last} } exit((crypt($ARGV[0],$h) eq $h) ? 0 : 1);' "$ROOT_PW"; then
    die "root 密码哈希校验失败（chpasswd 结果与预期不一致）"
fi
[ ! -e "$MNT/root/.not_logged_in_yet" ] || die "首次登录向导标记仍然存在"
[ ! -e "$MNT/etc/profile.d/armbian-check-first-login.sh" ] || die "首次登录向导 profile 钩子仍然存在"
grep -Eq '^[[:space:]]*PermitRootLogin[[:space:]]+yes' "$MNT/etc/ssh/sshd_config" || die "sshd_config 未允许 root 登录"

# ---------------------------------------------------------------------------
# 3. 目录结构
# ---------------------------------------------------------------------------
log "创建应用目录"
ce install -d -m 0755 -o root -g root /opt/firerouter/panel /etc/firerouter/panel /etc/firerouter /etc/firerouter/ota /usr/local/libexec /usr/local/sbin /etc/default /etc/sysctl.d \
    /etc/initramfs-tools/hooks /etc/initramfs-tools/scripts/local-top
# 统一共享管理：/etc/firerouter/shares/config.json（root 0640），默认共享根目录 /srv/shares
ce install -d -m 0750 -o root -g root /etc/firerouter/shares
ce install -d -m 0775 -o root -g root /srv/shares
ce install -d -m 0750 -o firerouter-iot -g firerouter-iot /opt/firerouter/iot /var/lib/firerouter/iot
ce install -d -m 0755 -o root -g root /etc/firerouter/iot
ce install -d -m 0750 -o firerouter -g firerouter \
    /var/lib/firerouter/panel /var/lib/firerouter/panel/site /var/lib/firerouter/panel/site/files \
    /var/lib/firerouter/panel/music /var/lib/firerouter/panel/proxy /var/lib/firerouter/panel/proxy/configs \
    /var/lib/firerouter/panel/proxy/runtime /var/lib/firerouter/panel/backups /var/lib/firerouter/ota

# ---------------------------------------------------------------------------
# 4. 安装 fireRouter 面板（panel）
# ---------------------------------------------------------------------------
log "安装 firerouter 面板二进制、服务、配置与 sudoers"
install -m 0755 "$PANEL_BIN" "$MNT/opt/firerouter/panel/firerouter-panel"
install -m 0755 "$PANEL_HELPER_BIN" "$MNT/usr/local/libexec/firerouter-panel-helper"
install -m 0755 "$WEBDAV_BIN" "$MNT/opt/firerouter/panel/firerouter-webdav"
install -m 0644 "$PANEL_DEPLOY/firerouter-webdav.service" "$MNT/etc/systemd/system/firerouter-webdav.service"
install -m 0644 "$PROJECT_DIR/panel/README.md" "$MNT/opt/firerouter/panel/README.md"
install -m 0640 "$PANEL_DEPLOY/panel.env.example" "$MNT/etc/firerouter/panel/panel.env"
ce chown root:firerouter /etc/firerouter/panel/panel.env
ce chmod 0640 /etc/firerouter/panel/panel.env
install -m 0440 "$PANEL_DEPLOY/firerouter-panel.sudoers" "$MNT/etc/sudoers.d/firerouter-panel"
ce visudo -cf /etc/sudoers.d/firerouter-panel >/dev/null || die "panel sudoers 校验失败"
install -m 0644 "$PANEL_DEPLOY/firerouter-panel.service" "$MNT/etc/systemd/system/firerouter-panel.service"
install -m 0644 "$PANEL_DEPLOY/firerouter-legacy-migrate.service" "$MNT/etc/systemd/system/firerouter-legacy-migrate.service"

# ---------------------------------------------------------------------------
# 5. 安装 firerouterIoT 网关（iot-gateway）
# ---------------------------------------------------------------------------
log "安装 firerouterIoT 网关二进制、服务、配置与 sudoers"
install -m 0755 "$IOT_BIN" "$MNT/opt/firerouter/iot/firerouter-iot"
install -m 0755 "$IOT_DEPLOY/firerouter-iot-helper" "$MNT/usr/local/libexec/firerouter-iot-helper"
install -m 0644 "$PROJECT_DIR/iot-gateway/README.md" "$MNT/opt/firerouter/iot/README.md"
install -m 0640 "$IOT_DEPLOY/config.example.json" "$MNT/etc/firerouter/iot/config.json"
ce chown root:firerouter-iot /etc/firerouter/iot/config.json
ce chmod 0640 /etc/firerouter/iot/config.json
install -m 0440 "$IOT_DEPLOY/firerouter-iot.sudoers" "$MNT/etc/sudoers.d/firerouter-iot"
ce visudo -cf /etc/sudoers.d/firerouter-iot >/dev/null || die "firerouter-iot sudoers 校验失败"
install -m 0644 "$IOT_DEPLOY/firerouter-iot.service" "$MNT/etc/systemd/system/firerouter-iot.service"

# ---------------------------------------------------------------------------
# 6. 安装 relayd 及网络配置
# ---------------------------------------------------------------------------
if [ "$FEATURE_RELAYD" = "1" ]; then
log "安装 relayd 二进制、systemd 单元、netplan 与管理 IP 配置"
install -m 0755 "$RELAYD_BIN" "$MNT/usr/local/sbin/relayd"
install -m 0755 "$RELAYD_DIR/firerouter-relayd-pre.sh" "$MNT/usr/local/sbin/firerouter-relayd-pre.sh"
install -m 0755 "$RELAYD_DIR/firerouter-relayd-guard.sh" "$MNT/usr/local/sbin/firerouter-relayd-guard.sh"
install -m 0755 "$RELAYD_DIR/rollback-relayd.sh" "$MNT/usr/local/sbin/firerouter-relayd-rollback.sh"
install -m 0755 "$RELAYD_DIR/firerouter-wifi-configured.sh" "$MNT/usr/local/sbin/firerouter-wifi-configured"
install -m 0755 "$RELAYD_DIR/firerouter-setup-dhcp-pre.sh" "$MNT/usr/local/sbin/firerouter-setup-dhcp-pre"
install -m 0755 "$RELAYD_DIR/firerouter-mgmt-ip.sh" "$MNT/usr/local/sbin/firerouter-mgmt-ip.sh"
install -m 0644 "$RELAYD_DIR/firerouter-mgmt-ip.service" "$MNT/etc/systemd/system/firerouter-mgmt-ip.service"
install -m 0644 "$RELAYD_DIR/relayd.service" "$MNT/etc/systemd/system/relayd.service"
install -m 0644 "$RELAYD_DIR/firerouter-relayd-guard.service" "$MNT/etc/systemd/system/firerouter-relayd-guard.service"
install -m 0644 "$RELAYD_DIR/firerouter-relayd-guard.timer" "$MNT/etc/systemd/system/firerouter-relayd-guard.timer"
install -m 0644 "$RELAYD_DIR/firerouter-setup-dhcp.service" "$MNT/etc/systemd/system/firerouter-setup-dhcp.service"
install -m 0644 "$RELAYD_DIR/99-firerouter-relayd.conf" "$MNT/etc/sysctl.d/99-firerouter-relayd.conf"
# 有线 AP 模式：hostapd 在 helper net-mode-set 中按需 enable/start；镜像默认禁用。
install -m 0755 "$RELAYD_DIR/firerouter-ap-pre.sh" "$MNT/usr/local/sbin/firerouter-ap-pre.sh"
install -m 0644 "$RELAYD_DIR/firerouter-ap.service" "$MNT/etc/systemd/system/firerouter-ap.service"
[ -x "$MNT/usr/sbin/dnsmasq" ] || die "镜像内缺少 /usr/sbin/dnsmasq（需在 build-image.sh 的 PACKAGES 中包含 dnsmasq-base）"
[ -x "$MNT/usr/sbin/hostapd" ] || die "镜像内缺少 /usr/sbin/hostapd（需在 build-image.sh 的 PACKAGES 中包含 hostapd）"
ce systemctl disable firerouter-ap.service >/dev/null 2>&1 || true
# 屏蔽发行版自带 hostapd.service，避免开机与 firerouter-ap.service 争用 wlan0；AP 模式只由 firerouter-ap.service 管理。
ce systemctl mask hostapd.service >/dev/null 2>&1 || true
[ -L "$MNT/etc/systemd/system/hostapd.service" ] || die "未能 mask 发行版 hostapd.service（会与 firerouter-ap.service 冲突）"
fi

log "安装设备 profile 到 /etc/firerouter/device.json"
install -m 0644 "$BOARD_PROFILE" "$MNT/etc/firerouter/device.json"
ce test -r /etc/firerouter/device.json || die "镜像内缺少设备 profile /etc/firerouter/device.json"

# 用 profile 驱动的 netplan 替换基线镜像里的网络配置，避免多个 netplan 文件争用接口
mkdir -p "$MNT/etc/netplan"
if [ "$FEATURE_RELAYD" = "1" ] && [ "$FEATURE_WIFI" = "1" ]; then
    find "$MNT/etc/netplan" -maxdepth 1 -type f \( -name '*.yaml' -o -name '*.yml' \) -delete
    install -m 0600 "$WIFI_NETPLAN" "$MNT/etc/netplan/20-firerouter.yaml"
    ce install -d -m 0755 -o root -g root /etc/systemd/network/10-netplan-br0.network.d /etc/systemd/network/10-netplan-wlan0.network.d
    install -m 0644 "$RELAYD_DIR/10-wlan0-promisc.conf" "$MNT/etc/systemd/network/10-netplan-wlan0.network.d/10-promisc.conf"
fi
rm -f "$MNT/etc/modules-load.d/allow_wifi_bridge.conf" "$MNT/etc/netplan/20-wifi-cca80.yaml" "$MNT/etc/netplan/10-dhcp-all-interfaces.yaml"

# 按设备 profile + FIREROUTER_MGMT_CIDR 生成统一网络设置、mgmt drop-in、relayd/DHCP env 与 dnsmasq 配置。
net_init_out="$(ce /usr/local/libexec/firerouter-panel-helper net-init --mgmt-cidr "$MGMT_CIDR" 2>&1 || true)"
printf '%s\n' "$net_init_out" | grep -q '"ok":true' || die "镜像内 helper net-init 失败: $net_init_out"
log "helper net-init: ${net_init_out}"
for f in /etc/firerouter/panel/network.json /etc/firerouter/dhcp.env /etc/firerouter/setup-dnsmasq.conf; do
    ce test -s "$f" || die "helper net-init 未生成 $f"
done
if [ "$FEATURE_RELAYD" = "1" ]; then
    for f in /etc/firerouter/relayd.env /etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf; do
        ce test -s "$f" || die "helper net-init 未生成 $f"
    done
    grep -Fq "Address=$MGMT_CIDR" "$MNT/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf" \
        || die "mgmt drop-in 中的管理地址与 FIREROUTER_MGMT_CIDR ($MGMT_CIDR) 不一致"
    grep -Fq "MGMT_CIDR=$MGMT_CIDR" "$MNT/etc/firerouter/relayd.env" || die "relayd env 中的 MGMT_CIDR 与 FIREROUTER_MGMT_CIDR 不一致"
    grep -Fq "BRIDGE_IF=br0" "$MNT/etc/firerouter/relayd.env" || die "relayd env 缺少 BRIDGE_IF=br0"
fi
ce dnsmasq --test --conf-file=/etc/firerouter/setup-dnsmasq.conf >/dev/null 2>&1 || die "镜像内 dnsmasq 配置语法校验失败"

# 板级钩子：板子特有的清理/校验（如 cubieboard4 旧 VGA 黑名单清理）
if [ -f "$BOARD_HOOK" ]; then
    # shellcheck disable=SC1090
    . "$BOARD_HOOK"
    if declare -F board_post_bake >/dev/null 2>&1; then
        board_post_bake "$MNT" "$BOARD_ID"
    fi
fi

# ---------------------------------------------------------------------------
# 6.5 安装 OTA（initramfs 写入钩子 + local-top 刷写脚本）并重建 initramfs
# ---------------------------------------------------------------------------
log "安装 OTA initramfs 钩子与写入脚本，并重建 initramfs（含 gzip/sha256sum/helper）"
# initramfs 里是 klibc mount：不传 -t 不会自动探测文件系统，只会打印 usage 并返回 1。
# 回归断言：remove_flag/只读挂载/恢复挂载/p2 暂存读取/数据分区迁移与恢复等八处都必须显式带 -t ext4 -o。
# 不得使用 noload：断电后旧 rootfs 的 ext4 journal 可能需要内核回放，加 noload 会挂载失败并阻断升级。
ota_mount_checks="$(grep -c -- '-t ext4 -o ' "$OTA_SCRIPT" || true)"
[ "$ota_mount_checks" -eq 8 ] || die "OTA initramfs 脚本必须八处显式使用 -t ext4 -o（当前 $ota_mount_checks 处）"
if grep -q -- 'noload' "$OTA_SCRIPT"; then
    die "OTA initramfs 脚本禁止使用 noload：断电后需允许内核回放 ext4 journal"
fi
grep -Fq 'ota-snapshot' "$OTA_SCRIPT" && grep -Fq 'ota-restore' "$OTA_SCRIPT" || die "OTA initramfs 脚本缺少配置快照/恢复调用"
for need in ota-data-info ota-data-partition ota-data-copy; do
    grep -Fq "$need" "$OTA_SCRIPT" || die "OTA initramfs 脚本缺少用户数据无损迁移调用: $need"
done
grep -Fq 'copy_exec /usr/local/libexec/firerouter-panel-helper /bin' "$OTA_HOOK" || die "OTA initramfs hook 未拷入 firerouter-panel-helper"
for tool in e2fsck resize2fs mke2fs tune2fs; do
    grep -Fq "/usr/sbin/$tool" "$OTA_HOOK" || die "OTA initramfs hook 未拷入数据分区迁移工具: $tool"
done
install -m 0755 "$OTA_HOOK" "$MNT/etc/initramfs-tools/hooks/firerouter-ota"
install -m 0755 "$OTA_SCRIPT" "$MNT/etc/initramfs-tools/scripts/local-top/firerouter-ota"
rm -f "$MNT/etc/firerouter/ota/initrd-ready"
if ! ce update-initramfs -u -k all >"$MNT/tmp/firerouter-bake-update-initramfs.log" 2>&1; then
    cat "$MNT/tmp/firerouter-bake-update-initramfs.log" >&2 || true
    rm -f "$MNT/tmp/firerouter-bake-update-initramfs.log"
    die "镜像内 update-initramfs 失败（OTA initramfs 构建失败）"
fi
rm -f "$MNT/tmp/firerouter-bake-update-initramfs.log"
BOOT_ART_HOST="$MNT$OTA_BOOT_ARTIFACT"
[ -e "$BOOT_ART_HOST" ] || die "update-initramfs 后未找到 $OTA_BOOT_ARTIFACT"
if [ -L "$BOOT_ART_HOST" ]; then
    uinitrd_target="$(readlink "$BOOT_ART_HOST")"
    case "$uinitrd_target" in
        /*) uinitrd_real="$MNT$uinitrd_target" ;;
        *)  uinitrd_real="$MNT$(dirname "$OTA_BOOT_ARTIFACT")/$uinitrd_target" ;;
    esac
    [ -f "$uinitrd_real" ] || die "$OTA_BOOT_ARTIFACT 指向不存在的文件: $uinitrd_target"
fi
# 验证已生成的 uInitrd（64 字节 uImage 头 + gzip cpio）中确实带上了 OTA 脚本和所需工具。
if [[ "$OTA_BOOT_ARTIFACT" == *uInitrd ]]; then
python3 - "$BOOT_ART_HOST" <<'PY'
import gzip, struct, sys, zlib
raw_file = open(sys.argv[1], 'rb').read()
if len(raw_file) < 64:
    sys.exit('uInitrd: file too short')
magic, hcrc = struct.unpack('>II', raw_file[:8])
if magic != 0x27051956:
    sys.exit('uInitrd: bad legacy uImage magic %08x' % magic)
size = struct.unpack('>I', raw_file[12:16])[0]
dcrc = struct.unpack('>I', raw_file[24:28])[0]
if len(raw_file) != 64 + size:
    sys.exit('uInitrd: file size %d != 64 + header Data Size %d' % (len(raw_file), 64 + size))
hdr = bytearray(raw_file[:64])
hdr[4:8] = b'\0\0\0\0'
if (zlib.crc32(hdr) & 0xffffffff) != hcrc:
    sys.exit('uInitrd: header CRC mismatch (stored %08x calc %08x)' % (hcrc, zlib.crc32(hdr) & 0xffffffff))
data = raw_file[64:]
calc_dcrc = zlib.crc32(data) & 0xffffffff
if calc_dcrc != dcrc:
    sys.exit('uInitrd: data CRC mismatch (stored %08x calc %08x)' % (dcrc, calc_dcrc))
raw = gzip.decompress(data)
off = 0
names = set()
while off + 110 <= len(raw):
    hdr = raw[off:off + 110]
    if not hdr.startswith(b'070701'):
        break
    try:
        filesize = int(hdr[54:62], 16)
        namesize = int(hdr[94:102], 16)
    except ValueError:
        sys.exit('uInitrd: malformed cpio header')
    off += 110
    name = raw[off:off + namesize - 1].decode('utf-8', 'replace').lstrip('./')
    off = (off + namesize + 3) & ~3
    off = (off + filesize + 3) & ~3
    if name:
        names.add(name)
def has_tool(base):
    for n in names:
        parts = n.split('/')
        if parts and parts[-1] == base and len(parts) >= 2 and parts[-2] in ('bin', 'sbin'):
            return True
    return False
missing = []
if 'scripts/local-top/firerouter-ota' not in names:
    missing.append('scripts/local-top/firerouter-ota')
for tool in ('gzip', 'sha256sum', 'umount', 'dd', 'firerouter-panel-helper', 'e2fsck', 'resize2fs', 'mke2fs', 'tune2fs'):
    if not has_tool(tool):
        missing.append(tool)
if missing:
    sys.exit('uInitrd missing OTA components: ' + ','.join(sorted(missing)))
print('initramfs OTA 组件校验通过: uInitrd hcrc/dcrc/size OK; script+gzip+sha256sum+umount+dd+firerouter-panel-helper+e2fsck+resize2fs+mke2fs+tune2fs (entries=%d)' % len(names))
PY
fi
# 确保脚本可执行（hook 由 initramfs-tools 执行；local-top 由 init 脚本执行）。
chmod 0755 "$MNT/etc/initramfs-tools/hooks/firerouter-ota" "$MNT/etc/initramfs-tools/scripts/local-top/firerouter-ota"
date -u +%Y-%m-%dT%H:%M:%SZ > "$MNT/etc/firerouter/ota/initrd-ready"
chmod 0644 "$MNT/etc/firerouter/ota/initrd-ready"
ota_helper_out="$(ce /usr/local/libexec/firerouter-panel-helper ota-status 2>/dev/null || true)"
printf '%s\n' "$ota_helper_out" | grep -q '"supported":true' || die "镜像内 helper ota-status 未报告 supported=true: $ota_helper_out"
log "helper ota-status: ${ota_helper_out}"
ssh_helper_out="$(ce /usr/local/libexec/firerouter-panel-helper ssh-status 2>/dev/null || true)"
printf '%s\n' "$ssh_helper_out" | grep -q '"supported":true' || die "镜像内 helper ssh-status 未报告 supported=true: $ssh_helper_out"
printf '%s\n' "$ssh_helper_out" | grep -q '"authorized_keys":\[\]' || die "镜像内 helper ssh-status 报告存在预置授权公钥: $ssh_helper_out"
log "helper ssh-status supported=true, authorized_keys=[]"

# ---------------------------------------------------------------------------
# 6.8 初始化统一共享配置（Samba + WebDAV 共用）并生成托管 smb.conf
# ---------------------------------------------------------------------------
log "检查 Samba/WebDAV 共享依赖并初始化 /etc/firerouter/shares/config.json"
ce test -x /usr/sbin/smbd || die "镜像内缺少 /usr/sbin/smbd（需在 build-image.sh 的 PACKAGES 中包含 samba samba-common-bin）"
ce /bin/sh -c 'test -x /usr/sbin/smbpasswd || test -x /usr/bin/smbpasswd' || die "镜像内缺少 smbpasswd（/usr/sbin 或 /usr/bin，需安装 samba-common-bin）"
ce /bin/sh -c 'test -x /usr/sbin/pdbedit || test -x /usr/bin/pdbedit' || die "镜像内缺少 pdbedit（/usr/sbin 或 /usr/bin，需安装 samba）"
ce /bin/sh -c 'test -x /usr/bin/testparm || test -x /usr/sbin/testparm' || die "镜像内缺少 testparm（需安装 samba）"
ce test -x /opt/firerouter/panel/firerouter-webdav || die "镜像内缺少 /opt/firerouter/panel/firerouter-webdav"
share_init_out="$(ce /usr/local/libexec/firerouter-panel-helper share-init 2>&1 || true)"
printf '%s\n' "$share_init_out" | grep -q '"ok":true' || die "镜像内 helper share-init 失败: $share_init_out"
share_status_out="$(ce /usr/local/libexec/firerouter-panel-helper share-status 2>/dev/null || true)"
printf '%s\n' "$share_status_out" | grep -q '"samba_supported":true' || die "镜像内 helper share-status 未报告 samba_supported=true: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"webdav_supported":true' || die "镜像内 helper share-status 未报告 webdav_supported=true: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"samba_enabled":true' || die "共享默认配置未启用 Samba: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"webdav_enabled":true' || die "共享默认配置未启用 WebDAV: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"webdav_port":8081' || die "共享默认 WebDAV 端口不是 8081: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"users":\[\]' || die "镜像共享配置应初始为空用户: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"shares":\[\]' || die "镜像共享配置应初始为空共享目录: $share_status_out"
[ -f "$MNT/etc/firerouter/shares/config.json" ] || die "缺少 /etc/firerouter/shares/config.json"
[ "$(stat -c '%u:%g %a' "$MNT/etc/firerouter/shares/config.json")" = "0:0 640" ] || die "/etc/firerouter/shares/config.json 属主/权限应为 root:root 0640，实际 $(stat -c '%u:%g %a' "$MNT/etc/firerouter/shares/config.json")"
[ "$(stat -c '%u:%g %a' "$MNT/etc/firerouter/shares")" = "0:0 750" ] || die "/etc/firerouter/shares 属主/权限应为 root:root 0750"
if [ ! -s "$MNT/etc/firerouter/shares/config.json" ]; then die "共享配置为空"; fi
if grep -q '"password_hash"' "$MNT/etc/firerouter/shares/config.json"; then die "默认共享配置不应含用户密码哈希（应为空用户）"; fi
if grep -Eq '"password"[[:space:]]*:' "$MNT/etc/firerouter/shares/config.json"; then die "共享配置不得保存明文 password 字段"; fi
[ -f "$MNT/etc/samba/smb.conf" ] || die "helper share-init 未生成 /etc/samba/smb.conf"
grep -q '^# Managed by firerouter panel (/shares); DO NOT EDIT MANUALLY\.$' "$MNT/etc/samba/smb.conf" \
    || die "/etc/samba/smb.conf 不是面板托管配置"
grep -q '^   server min protocol = SMB2_02$' "$MNT/etc/samba/smb.conf" || die "smb.conf 缺少 SMB2_02 最小协议限制"
grep -q '^   map to guest = never$' "$MNT/etc/samba/smb.conf" || die "smb.conf 未禁止匿名/来宾访问"
grep -q '^   smb ports = 445$' "$MNT/etc/samba/smb.conf" || die "smb.conf 未限定 445 端口"
log "helper share-status: samba_supported=true, webdav_supported=true, webdav_port=8081, users=[], shares=[]；smb.conf 为托管配置"

# ---------------------------------------------------------------------------
# 7. 启用服务并做镜像内校验
# ---------------------------------------------------------------------------
log "启用 firerouter-panel / firerouter-iot / firerouter-webdav / smbd / relayd / firerouter-setup-dhcp / firerouter-relayd-guard.timer"
enable_unit() {
    local unit="$1" target="$2"
    ce systemctl enable "$unit" >/dev/null 2>&1 || true
    mkdir -p "$MNT/etc/systemd/system/$target.wants"
    ln -sfn "/etc/systemd/system/$unit" "$MNT/etc/systemd/system/$target.wants/$unit"
}
# 发行版自带的单元（如 smbd.service 位于 /usr/lib/systemd/system）需指向真实路径，不能指向 /etc/systemd/system。
enable_distro_unit() {
    local unit="$1" target="$2" rel="" p
    if [ -L "$MNT/etc/systemd/system/$target.wants/$unit" ] || [ -e "$MNT/etc/systemd/system/$target.wants/$unit" ]; then
        return 0
    fi
    for p in /etc/systemd/system /usr/lib/systemd/system /lib/systemd/system; do
        if [ -f "$MNT$p/$unit" ]; then rel="$p/$unit"; break; fi
    done
    [ -n "$rel" ] || die "镜像内找不到单元文件: $unit"
    mkdir -p "$MNT/etc/systemd/system/$target.wants"
    ln -sfn "$rel" "$MNT/etc/systemd/system/$target.wants/$unit"
}
enable_unit firerouter-legacy-migrate.service sysinit.target
enable_unit firerouter-panel.service multi-user.target
enable_unit firerouter-iot.service multi-user.target
enable_unit firerouter-webdav.service multi-user.target
enable_distro_unit smbd.service multi-user.target
if [ "$FEATURE_RELAYD" = "1" ]; then
    enable_unit relayd.service multi-user.target
    enable_unit firerouter-mgmt-ip.service multi-user.target
    enable_unit firerouter-setup-dhcp.service multi-user.target
    enable_unit firerouter-relayd-guard.timer timers.target
fi

log "镜像内验证：二进制、权限、systemd enable、netplan generate"
for f in /opt/firerouter/panel/firerouter-panel /opt/firerouter/panel/firerouter-webdav /opt/firerouter/iot/firerouter-iot /usr/local/libexec/firerouter-panel-helper \
         /usr/local/libexec/firerouter-iot-helper; do
    ce test -x "$f" || die "镜像内缺少可执行文件: $f"
done
if [ "$FEATURE_RELAYD" = "1" ]; then
    ce test -x /usr/local/sbin/relayd || die "镜像内缺少可执行文件: /usr/local/sbin/relayd"
fi
cmp -s "$PANEL_BIN" "$MNT/opt/firerouter/panel/firerouter-panel" || die "panel 二进制复制不一致"
cmp -s "$PANEL_HELPER_BIN" "$MNT/usr/local/libexec/firerouter-panel-helper" || die "panel helper 复制不一致"
cmp -s "$WEBDAV_BIN" "$MNT/opt/firerouter/panel/firerouter-webdav" || die "firerouter-webdav 二进制复制不一致"
cmp -s "$IOT_BIN" "$MNT/opt/firerouter/iot/firerouter-iot" || die "firerouter-iot 二进制复制不一致"
if [ "$FEATURE_RELAYD" = "1" ]; then
    cmp -s "$RELAYD_BIN" "$MNT/usr/local/sbin/relayd" || die "relayd 二进制复制不一致"
fi

CORE_LINKS=(
    etc/systemd/system/sysinit.target.wants/firerouter-legacy-migrate.service
    etc/systemd/system/multi-user.target.wants/firerouter-panel.service
    etc/systemd/system/multi-user.target.wants/firerouter-iot.service
    etc/systemd/system/multi-user.target.wants/firerouter-webdav.service
)
RELAYD_LINKS=(
    etc/systemd/system/multi-user.target.wants/relayd.service
    etc/systemd/system/multi-user.target.wants/firerouter-mgmt-ip.service
    etc/systemd/system/multi-user.target.wants/firerouter-setup-dhcp.service
    etc/systemd/system/timers.target.wants/firerouter-relayd-guard.timer
)
if [ "$FEATURE_RELAYD" = "1" ]; then CORE_LINKS+=("${RELAYD_LINKS[@]}"); fi
for link in "${CORE_LINKS[@]}"; do
    [ -L "$MNT/$link" ] || die "服务未 enable: /$link"
done
[ -L "$MNT/etc/systemd/system/multi-user.target.wants/smbd.service" ] || [ -e "$MNT/etc/systemd/system/multi-user.target.wants/smbd.service" ] \
    || die "smbd.service 未 enable"
if [ ! -f "$MNT/usr/lib/systemd/system/smbd.service" ] && [ ! -f "$MNT/lib/systemd/system/smbd.service" ] && [ ! -f "$MNT/etc/systemd/system/smbd.service" ]; then
    die "镜像内缺少 smbd.service 单元文件（samba 软件包异常）"
fi
ce test -f /etc/systemd/system/firerouter-webdav.service || die "镜像内缺少 firerouter-webdav.service 单元"
ce test -f /etc/systemd/system/firerouter-legacy-migrate.service || die "镜像内缺少 firerouter-legacy-migrate.service 单元"
log "服务已 enable：panel / iot / webdav / smbd${RELAYD_NOTE}"
if [ "$FEATURE_RELAYD" = "1" ]; then
    ce test -x /usr/local/sbin/firerouter-wifi-configured || die "镜像内缺少 firerouter-wifi-configured"
    ce test -x /usr/local/sbin/firerouter-setup-dhcp-pre || die "镜像内缺少 firerouter-setup-dhcp-pre"
    ce test -x /usr/local/sbin/firerouter-mgmt-ip.sh || die "镜像内缺少 firerouter-mgmt-ip.sh"
    ce sh -n /usr/local/sbin/firerouter-mgmt-ip.sh || die "firerouter-mgmt-ip.sh 语法错误"
    ce test -f /etc/systemd/system/firerouter-mgmt-ip.service || die "镜像内缺少 firerouter-mgmt-ip.service"
fi
ce test -f /etc/firerouter/setup-dnsmasq.conf || die "镜像内缺少 setup-dnsmasq.conf"
ce test -f /etc/initramfs-tools/hooks/firerouter-ota || die "镜像内缺少 OTA initramfs hook"
ce test -x /etc/initramfs-tools/scripts/local-top/firerouter-ota || die "镜像内缺少 OTA local-top 脚本"
ce test -f /etc/firerouter/ota/initrd-ready || die "镜像内缺少 OTA initrd-ready 标记"
ota_expect_owner="$(ce id -u firerouter):$(ce id -g firerouter)"
[ "$(stat -c '%u:%g %a' "$MNT/var/lib/firerouter/ota")" = "$ota_expect_owner 750" ] || die "/var/lib/firerouter/ota 属主/权限不正确（需 firerouter:firerouter 0750，实际 $(stat -c '%u:%g %a' "$MNT/var/lib/firerouter/ota")，期望 $ota_expect_owner 750）"
# 镜像不得包含预置 SSH 授权公钥；sshd 主配置必须在全局选项前 Include sshd_config.d。
ssh_left="$(find "$MNT/root" "$MNT/home" -name authorized_keys 2>/dev/null || true)"
[ -z "$ssh_left" ] || die "镜像内仍存在预置 SSH 公钥: $ssh_left"
[ ! -e "$MNT/root/.ssh" ] || die "镜像内不应存在 /root/.ssh 目录"
grep -Eq '^[[:space:]]*Include[[:space:]]+/etc/ssh/sshd_config\.d/\*\.conf' "$MNT/etc/ssh/sshd_config" \
    || die "sshd_config 缺少 Include /etc/ssh/sshd_config.d/*.conf，面板 SSH 配置无法接管"
ce test -x /usr/sbin/sshd || die "镜像内缺少 openssh-server（/usr/sbin/sshd）"
if [ "$FEATURE_RELAYD" = "1" ] && [ "$FEATURE_WIFI" = "1" ]; then
    if [ "$WIFI_PRECONFIGURED" = "1" ]; then
        ce sh /usr/local/sbin/firerouter-wifi-configured || die "预置 WiFi netplan 未被识别为已配置"
    else
        ce sh /usr/local/sbin/firerouter-wifi-configured && die "通用 netplan 不应预置 access-points" || true
    fi
    ce netplan generate >/tmp/firerouter-bake-netplan.log 2>&1 || { cat /tmp/firerouter-bake-netplan.log; die "镜像内 netplan generate 失败"; }
fi
ce /opt/firerouter/iot/firerouter-iot -version >/tmp/firerouter-bake-iot-version.txt 2>&1 || die "镜像内 firerouter-iot -version 运行失败"
info_iot_ver="$(tr -d '\r\n' < /tmp/firerouter-bake-iot-version.txt | head -c 200)"
log "firerouter-iot -version: ${info_iot_ver}"
printf '%s' "$info_iot_ver" | grep -Fq "board $BOARD_ID" \
    || die "firerouter-iot 编译期内置 board profile 不是 $BOARD_ID: ${info_iot_ver}（构建时需传入同一 board profile）"
log "用户组: firerouter=$(ce id -nG firerouter | tr ' ' ',') firerouter-iot=$(ce id -nG firerouter-iot | tr ' ' ',')"
log "完成：panel / firerouterIoT${RELAYD_NOTE} 已预装并设为开机自启（board=$BOARD_ID）"