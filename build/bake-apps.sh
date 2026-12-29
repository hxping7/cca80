#!/bin/bash
# =============================================================================
# bake-apps.sh — 将 panel / firerouterIoT / relayd 预装进已挂载的 CC-A80 根文件系统
#
# 用法（仅由 build-image.sh 以 root 在 WSL 中调用）:
#   bash build/bake-apps.sh <mounted-rootfs>
#
# 默认从本仓库现有构建产物读取二进制（不入 Git）:
#   panel/dist/cca80-panel, panel/dist/cca80-panel-helper, panel/dist/cca80-webdav
#   iot-gateway/dist/cca80-iot, iot-gateway/deploy/cca80-iot-helper
#   relayd/relayd
# 可用 PANEL_BIN / PANEL_HELPER_BIN / WEBDAV_BIN / IOT_BIN / RELAYD_BIN 环境变量覆盖。
#
# WiFi netplan（不再强制依赖构建者的真实 WiFi 凭据）:
#   - 默认使用 relayd/20-br0-cca80.yaml：不含 WiFi 凭据的通用首启模板，首次通过
#     网口 http://192.168.1.253/ 登录后按初始化向导配置 WiFi；
#   - 可选预置：显式设置 WIFI_NETPLAN=/path/to/netplan.yaml（需含真实 access-points），
#     或同时设置 CCA80_WIFI_SSID / CCA80_WIFI_PASSWORD 由 .example 模板生成；
#   - 预置时 relayd 开机直接启动；通用模板时 cca80-setup-dhcp.service 提供网口
#     临时 DHCP，WiFi 在向导中配置并确认后自动切到 relayd + 上游 DHCP。
# =============================================================================
set -Eeuo pipefail

MNT="${1:?用法: bake-apps.sh <已挂载的 rootfs 目录>}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

PANEL_BIN="${PANEL_BIN:-$PROJECT_DIR/panel/dist/cca80-panel}"
PANEL_HELPER_BIN="${PANEL_HELPER_BIN:-$PROJECT_DIR/panel/dist/cca80-panel-helper}"
WEBDAV_BIN="${WEBDAV_BIN:-$PROJECT_DIR/panel/dist/cca80-webdav}"
IOT_BIN="${IOT_BIN:-$PROJECT_DIR/iot-gateway/dist/cca80-iot}"
RELAYD_BIN="${RELAYD_BIN:-$PROJECT_DIR/relayd/relayd}"
WIFI_NETPLAN_EXPLICIT="${WIFI_NETPLAN:-}"
# 管理 IP（br0 / br0:1）默认 192.168.1.253/24；可用 CCA80_MGMT_CIDR 覆盖（如
# 192.168.10.253/24，配合与上行 WiFi 不同网段的局域网）。会写入
# 10-mgmt-label.conf 与 /etc/default/cca80-relayd，并供 mgmt-ip/relayd 使用。
MGMT_CIDR="${CCA80_MGMT_CIDR:-192.168.1.253/24}"
MGMT_IP="${MGMT_CIDR%/*}"
if ! printf '%s' "$MGMT_CIDR" | grep -Eq '^([0-9]{1,3}\.){3}[0-9]{1,3}/([1-9]|[12][0-9]|3[0-2])$'; then
    echo "[bake-apps][ERROR] CCA80_MGMT_CIDR 非法: $MGMT_CIDR（应为 IPv4/prefix）" >&2
    exit 1
fi

PANEL_DEPLOY="$PROJECT_DIR/panel/deploy"
IOT_DEPLOY="$PROJECT_DIR/iot-gateway/deploy"
RELAYD_DIR="$PROJECT_DIR/relayd"
OTA_HOOK="$PROJECT_DIR/ota/initramfs/hook"
OTA_SCRIPT="$PROJECT_DIR/ota/initramfs/cca80-ota"
BOARD_PROFILE="${FIREROUTER_BOARD_PROFILE:-$PROJECT_DIR/boards/cubieboard4/profile.json}"

log()  { echo "[bake-apps] $*"; }
warn() { echo "[bake-apps][WARN] $*" >&2; }
die()  { echo "[bake-apps][ERROR] $*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "请以 root 运行（由 build-image.sh 调用）"
[ -d "$MNT/etc" ] || die "根文件系统挂载目录无效: $MNT"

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
for b in "$PANEL_BIN" "$PANEL_HELPER_BIN" "$WEBDAV_BIN" "$IOT_BIN" "$RELAYD_BIN"; do
    [ -f "$b" ] || die "缺少应用二进制: $b（先构建 panel / iot-gateway，并把 relayd/relayd 放到指定位置）"
    file "$b" | grep -q 'ELF 32-bit.*ARM' || die "不是 32 位 ARM ELF: $b"
done
for f in \
    "$PANEL_DEPLOY/cca80-panel.service" "$PANEL_DEPLOY/cca80-webdav.service" "$PANEL_DEPLOY/panel.env.example" "$PANEL_DEPLOY/cca80-panel.sudoers" \
    "$IOT_DEPLOY/cca80-iot.service" "$IOT_DEPLOY/cca80-iot-helper" "$IOT_DEPLOY/cca80-iot.sudoers" \
    "$IOT_DEPLOY/config.example.json" "$IOT_DEPLOY/setup-sso-key.sh" \
    "$RELAYD_DIR/relayd.service" "$RELAYD_DIR/cca80-relayd-pre.sh" "$RELAYD_DIR/cca80-relayd-guard.sh" \
    "$RELAYD_DIR/cca80-relayd-guard.service" "$RELAYD_DIR/cca80-relayd-guard.timer" \
    "$RELAYD_DIR/rollback-relayd.sh" "$RELAYD_DIR/99-cca80-relayd.conf" "$RELAYD_DIR/10-wlan0-promisc.conf" \
    "$RELAYD_DIR/20-br0-cca80.yaml" "$RELAYD_DIR/cca80-wifi-configured.sh" \
    "$RELAYD_DIR/cca80-setup-dhcp-pre.sh" "$RELAYD_DIR/cca80-setup-dhcp.service" \
    "$OTA_HOOK" "$OTA_SCRIPT" "$BOARD_PROFILE"; do
    [ -f "$f" ] || die "缺少部署文件: $f"
done

# ---------------------------------------------------------------------------
# 1. WiFi / relayd netplan 配置（默认通用首启模板，不写入/不需要真实凭据）
# ---------------------------------------------------------------------------
WIFI_PRECONFIGURED=0
if [ -n "$WIFI_NETPLAN_EXPLICIT" ]; then
    WIFI_NETPLAN="$WIFI_NETPLAN_EXPLICIT"
    [ -f "$WIFI_NETPLAN" ] || die "指定的 WIFI_NETPLAN 不存在: $WIFI_NETPLAN"
elif [ -n "${CCA80_WIFI_SSID:-}" ] || [ -n "${CCA80_WIFI_PASSWORD:-}" ]; then
    if [ -z "${CCA80_WIFI_SSID:-}" ] || [ -z "${CCA80_WIFI_PASSWORD:-}" ]; then
        die "预置 WiFi 时必须同时设置 CCA80_WIFI_SSID 与 CCA80_WIFI_PASSWORD；不设置则使用通用首启模板（首次网口向导配置）"
    fi
    [ -f "$RELAYD_DIR/20-relayd-cca80.yaml.example" ] || die "缺少模板 relayd/20-relayd-cca80.yaml.example"
    command -v python3 >/dev/null 2>&1 || die "生成 WiFi 配置需要 python3"
    WIFI_NETPLAN="$TMP_DIR/20-relayd-cca80.yaml"
    python3 - "$RELAYD_DIR/20-relayd-cca80.yaml.example" "$WIFI_NETPLAN" "$CCA80_WIFI_SSID" "$CCA80_WIFI_PASSWORD" <<'PY'
import json, sys
src, dst, ssid, password = sys.argv[1:5]
text = open(src, encoding="utf-8").read()
text = text.replace('"YOUR_WIFI_SSID"', json.dumps(ssid, ensure_ascii=False))
text = text.replace('"YOUR_WIFI_PASSWORD"', json.dumps(password, ensure_ascii=False))
open(dst, "w", encoding="utf-8").write(text)
PY
else
    WIFI_NETPLAN="$RELAYD_DIR/20-br0-cca80.yaml"
fi
if grep -qE 'YOUR_WIFI_(SSID|PASSWORD)' "$WIFI_NETPLAN"; then
    die "WiFi netplan 仍包含占位符: $WIFI_NETPLAN"
fi
if CCA80_NETPLAN_FILE="$WIFI_NETPLAN" bash "$RELAYD_DIR/cca80-wifi-configured.sh"; then
    WIFI_PRECONFIGURED=1
    log "WiFi 配置：使用预置 SSID（构建后开机直连）"
else
    if [ -n "$WIFI_NETPLAN_EXPLICIT" ]; then
        warn "指定 netplan 未包含真实 access-points，按通用首启模板处理: $WIFI_NETPLAN"
    elif [ -n "${CCA80_WIFI_SSID:-}" ]; then
        die "生成的 WiFi netplan 未通过校验（未识别到 access-points）: $WIFI_NETPLAN"
    fi
    log "WiFi 配置：通用首启模板（无 WiFi 凭据，首次网口登录后按向导配置）"
fi

# ---------------------------------------------------------------------------
# 2. 系统用户、组与 SSO 共享密钥
# ---------------------------------------------------------------------------
log "创建系统组与运行用户（cca80 / cca80-iot / firerouter-sso）"
if ! ce getent group firerouter-sso >/dev/null 2>&1; then
    ce groupadd --system firerouter-sso
fi
if ! ce getent group bluetooth >/dev/null 2>&1; then
    ce groupadd --system bluetooth
fi
if ! ce id cca80 >/dev/null 2>&1; then
    ce useradd --system --home-dir /var/lib/cca80-panel --shell /usr/sbin/nologin --user-group cca80
fi
if ! ce id cca80-iot >/dev/null 2>&1; then
    ce useradd --system --home-dir /var/lib/cca80-iot --shell /usr/sbin/nologin --user-group cca80-iot
fi
for g in audio bluetooth firerouter-sso; do
    if ce getent group "$g" >/dev/null 2>&1; then
        ce usermod -aG "$g" cca80
    fi
done
for g in bluetooth firerouter-sso; do
    if ce getent group "$g" >/dev/null 2>&1; then
        ce usermod -aG "$g" cca80-iot
    fi
done

log "生成 /etc/firerouter/sso.key（panel <-> firerouterIoT 单登录密钥）"
install -m 0755 "$IOT_DEPLOY/setup-sso-key.sh" "$MNT/tmp/setup-sso-key.sh"
ce env SSO_KEY_FILE=/etc/firerouter/sso.key SSO_GROUP=firerouter-sso SSO_USERS="cca80 cca80-iot" \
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
log "关闭 Armbian 首次登录向导并设置 root 密码（默认 123456，可用 CCA80_ROOT_PASSWORD 覆盖）"
ROOT_PW="${CCA80_ROOT_PASSWORD:-123456}"
[ -n "$ROOT_PW" ] || die "CCA80_ROOT_PASSWORD 不能为空"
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
ce install -d -m 0755 -o root -g root /opt/cca80-panel /etc/cca80-panel /etc/cca80 /etc/cca80-ota /usr/local/libexec /usr/local/sbin /etc/default /etc/sysctl.d \
    /etc/initramfs-tools/hooks /etc/initramfs-tools/scripts/local-top
# 统一共享管理：/etc/cca80-shares/config.json（root 0640），默认共享根目录 /srv/shares
ce install -d -m 0750 -o root -g root /etc/cca80-shares
ce install -d -m 0775 -o root -g root /srv/shares
ce install -d -m 0750 -o cca80-iot -g cca80-iot /opt/cca80-iot /var/lib/cca80-iot
ce install -d -m 0755 -o root -g root /etc/cca80-iot
ce install -d -m 0750 -o cca80 -g cca80 \
    /var/lib/cca80-panel /var/lib/cca80-panel/site /var/lib/cca80-panel/site/files \
    /var/lib/cca80-panel/music /var/lib/cca80-panel/proxy /var/lib/cca80-panel/proxy/configs \
    /var/lib/cca80-panel/proxy/runtime /var/lib/cca80-panel/backups /var/lib/cca80-ota

# ---------------------------------------------------------------------------
# 4. 安装 fireRouter 面板（panel）
# ---------------------------------------------------------------------------
log "安装 firerouter 面板二进制、服务、配置与 sudoers"
install -m 0755 "$PANEL_BIN" "$MNT/opt/cca80-panel/cca80-panel"
install -m 0755 "$PANEL_HELPER_BIN" "$MNT/usr/local/libexec/cca80-panel-helper"
install -m 0755 "$WEBDAV_BIN" "$MNT/opt/cca80-panel/cca80-webdav"
install -m 0644 "$PANEL_DEPLOY/cca80-webdav.service" "$MNT/etc/systemd/system/cca80-webdav.service"
install -m 0644 "$PROJECT_DIR/panel/README.md" "$MNT/opt/cca80-panel/README.md"
install -m 0640 "$PANEL_DEPLOY/panel.env.example" "$MNT/etc/cca80-panel/panel.env"
ce chown root:cca80 /etc/cca80-panel/panel.env
ce chmod 0640 /etc/cca80-panel/panel.env
install -m 0440 "$PANEL_DEPLOY/cca80-panel.sudoers" "$MNT/etc/sudoers.d/cca80-panel"
ce visudo -cf /etc/sudoers.d/cca80-panel >/dev/null || die "panel sudoers 校验失败"
install -m 0644 "$PANEL_DEPLOY/cca80-panel.service" "$MNT/etc/systemd/system/cca80-panel.service"

# ---------------------------------------------------------------------------
# 5. 安装 firerouterIoT 网关（iot-gateway）
# ---------------------------------------------------------------------------
log "安装 firerouterIoT 网关二进制、服务、配置与 sudoers"
install -m 0755 "$IOT_BIN" "$MNT/opt/cca80-iot/cca80-iot"
install -m 0755 "$IOT_DEPLOY/cca80-iot-helper" "$MNT/usr/local/libexec/cca80-iot-helper"
install -m 0644 "$PROJECT_DIR/iot-gateway/README.md" "$MNT/opt/cca80-iot/README.md"
install -m 0640 "$IOT_DEPLOY/config.example.json" "$MNT/etc/cca80-iot/config.json"
ce chown root:cca80-iot /etc/cca80-iot/config.json
ce chmod 0640 /etc/cca80-iot/config.json
install -m 0440 "$IOT_DEPLOY/cca80-iot.sudoers" "$MNT/etc/sudoers.d/cca80-iot"
ce visudo -cf /etc/sudoers.d/cca80-iot >/dev/null || die "cca80-iot sudoers 校验失败"
install -m 0644 "$IOT_DEPLOY/cca80-iot.service" "$MNT/etc/systemd/system/cca80-iot.service"

# ---------------------------------------------------------------------------
# 6. 安装 relayd 及网络配置
# ---------------------------------------------------------------------------
log "安装 relayd 二进制、systemd 单元、netplan 与管理 IP 配置"
install -m 0755 "$RELAYD_BIN" "$MNT/usr/local/sbin/relayd"
install -m 0755 "$RELAYD_DIR/cca80-relayd-pre.sh" "$MNT/usr/local/sbin/cca80-relayd-pre.sh"
install -m 0755 "$RELAYD_DIR/cca80-relayd-guard.sh" "$MNT/usr/local/sbin/cca80-relayd-guard.sh"
install -m 0755 "$RELAYD_DIR/rollback-relayd.sh" "$MNT/usr/local/sbin/cca80-relayd-rollback.sh"
install -m 0755 "$RELAYD_DIR/cca80-wifi-configured.sh" "$MNT/usr/local/sbin/cca80-wifi-configured"
install -m 0755 "$RELAYD_DIR/cca80-setup-dhcp-pre.sh" "$MNT/usr/local/sbin/cca80-setup-dhcp-pre"
install -m 0755 "$RELAYD_DIR/cca80-mgmt-ip.sh" "$MNT/usr/local/sbin/cca80-mgmt-ip.sh"
install -m 0644 "$RELAYD_DIR/cca80-mgmt-ip.service" "$MNT/etc/systemd/system/cca80-mgmt-ip.service"
install -m 0644 "$RELAYD_DIR/relayd.service" "$MNT/etc/systemd/system/relayd.service"
install -m 0644 "$RELAYD_DIR/cca80-relayd-guard.service" "$MNT/etc/systemd/system/cca80-relayd-guard.service"
install -m 0644 "$RELAYD_DIR/cca80-relayd-guard.timer" "$MNT/etc/systemd/system/cca80-relayd-guard.timer"
install -m 0644 "$RELAYD_DIR/cca80-setup-dhcp.service" "$MNT/etc/systemd/system/cca80-setup-dhcp.service"
install -m 0644 "$RELAYD_DIR/99-cca80-relayd.conf" "$MNT/etc/sysctl.d/99-cca80-relayd.conf"
# 有线 AP 模式：hostapd 在 helper net-mode-set 中按需 enable/start；镜像默认禁用。
install -m 0755 "$RELAYD_DIR/cca80-ap-pre.sh" "$MNT/usr/local/sbin/cca80-ap-pre.sh"
install -m 0644 "$RELAYD_DIR/cca80-ap.service" "$MNT/etc/systemd/system/cca80-ap.service"
[ -x "$MNT/usr/sbin/dnsmasq" ] || die "镜像内缺少 /usr/sbin/dnsmasq（需在 build-image.sh 的 PACKAGES 中包含 dnsmasq-base）"
[ -x "$MNT/usr/sbin/hostapd" ] || die "镜像内缺少 /usr/sbin/hostapd（需在 build-image.sh 的 PACKAGES 中包含 hostapd）"
ce systemctl disable cca80-ap.service >/dev/null 2>&1 || true
# 屏蔽发行版自带 hostapd.service，避免开机与 cca80-ap.service 争用 wlan0；AP 模式只由 cca80-ap.service 管理。
ce systemctl mask hostapd.service >/dev/null 2>&1 || true
[ -L "$MNT/etc/systemd/system/hostapd.service" ] || die "未能 mask 发行版 hostapd.service（会与 cca80-ap.service 冲突）"

log "安装设备 profile 到 /etc/firerouter/device.json"
ce install -d -m 0755 -o root -g root /etc/firerouter
install -m 0644 "$BOARD_PROFILE" "$MNT/etc/firerouter/device.json"
ce test -r /etc/firerouter/device.json || die "镜像内缺少设备 profile /etc/firerouter/device.json"

# 用 relayd 的 20-br0 配置替换基线镜像里的 20-wifi / 10-dhcp，避免多个 netplan 文件争用 wlan0/eth0
mkdir -p "$MNT/etc/netplan"
find "$MNT/etc/netplan" -maxdepth 1 -type f \( -name '*.yaml' -o -name '*.yml' \) -delete
install -m 0600 "$WIFI_NETPLAN" "$MNT/etc/netplan/20-br0-cca80.yaml"
rm -f "$MNT/etc/modules-load.d/allow_wifi_bridge.conf" "$MNT/etc/netplan/20-wifi-cca80.yaml" "$MNT/etc/netplan/10-dhcp-all-interfaces.yaml"

ce install -d -m 0755 -o root -g root /etc/systemd/network/10-netplan-br0.network.d /etc/systemd/network/10-netplan-wlan0.network.d
install -m 0644 "$RELAYD_DIR/10-wlan0-promisc.conf" "$MNT/etc/systemd/network/10-netplan-wlan0.network.d/10-promisc.conf"

# 按设备 profile + CCA80_MGMT_CIDR 生成统一网络设置、mgmt drop-in、relayd/DHCP env 与 dnsmasq 配置。
net_init_out="$(ce /usr/local/libexec/cca80-panel-helper net-init --mgmt-cidr "$MGMT_CIDR" 2>&1 || true)"
printf '%s\n' "$net_init_out" | grep -q '"ok":true' || die "镜像内 helper net-init 失败: $net_init_out"
log "helper net-init: ${net_init_out}"
for f in /etc/cca80-panel/network.json /etc/default/cca80-relayd /etc/default/cca80-dhcp /etc/cca80/setup-dnsmasq.conf /etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf; do
    ce test -s "$f" || die "helper net-init 未生成 $f"
done
grep -Fq "Address=$MGMT_CIDR" "$MNT/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf" \
    || die "mgmt drop-in 中的管理地址与 CCA80_MGMT_CIDR ($MGMT_CIDR) 不一致"
grep -Fq "MGMT_CIDR=$MGMT_CIDR" "$MNT/etc/default/cca80-relayd" || die "relayd env 中的 MGMT_CIDR 与 CCA80_MGMT_CIDR 不一致"
grep -Fq "BRIDGE_IF=br0" "$MNT/etc/default/cca80-relayd" || die "relayd env 缺少 BRIDGE_IF=br0"
ce dnsmasq --test --conf-file=/etc/cca80/setup-dnsmasq.conf >/dev/null 2>&1 || die "镜像内 dnsmasq 配置语法校验失败"

# ---------------------------------------------------------------------------
# 6.1 规避 CC-A80 VGA 桥接模块冷插拔死锁
# ---------------------------------------------------------------------------
# 现象：systemd-udevd 冷插拔处理 vga-connector / vga-dac 时会加载 display-connector
# 与 simple-bridge，触发 sun4i-drm 绑定并切换 fbcon，板子硬死锁后约 16s 被看门狗复位，
# 冷启动循环。模块在 /etc/modprobe.d 中黑名单后 udev 不再加载，systemd 可正常启动。
log "安装 CC-A80 VGA 桥接模块黑名单（避免 udev 冷插拔触发 sun4i-drm/fbcon 死锁）"
install -d -m 0755 "$MNT/etc/modprobe.d"
cat > "$MNT/etc/modprobe.d/blacklist-cca80-vga.conf" <<'EOF'
# CC-A80: udev coldplug loading display-connector/simple-bridge triggers sun4i-drm
# bind + fbcon switch, which hard-locks the board and resets via watchdog.
blacklist display-connector
blacklist simple-bridge
EOF
chmod 0644 "$MNT/etc/modprobe.d/blacklist-cca80-vga.conf"
grep -qx 'blacklist display-connector' "$MNT/etc/modprobe.d/blacklist-cca80-vga.conf" \
    && grep -qx 'blacklist simple-bridge' "$MNT/etc/modprobe.d/blacklist-cca80-vga.conf" \
    || die "blacklist-cca80-vga.conf 内容不完整"

# ---------------------------------------------------------------------------
# 6.5 安装 OTA（initramfs 写入钩子 + local-top 刷写脚本）并重建 initramfs
# ---------------------------------------------------------------------------
log "安装 OTA initramfs 钩子与写入脚本，并重建 initramfs（含 gzip/sha256sum/helper）"
# initramfs 里是 klibc mount：不传 -t 不会自动探测文件系统，只会打印 usage 并返回 1。
# 回归断言：remove_flag/只读挂载/恢复挂载三处都必须显式带 -t ext4 -o ...noload。
ota_mount_checks="$(grep -c -- '-t ext4 -o .*noload' "$OTA_SCRIPT" || true)"
[ "$ota_mount_checks" -eq 3 ] || die "OTA initramfs 脚本必须三处显式使用 -t ext4 -o ...noload（当前 $ota_mount_checks 处）"
grep -Fq 'ota-snapshot' "$OTA_SCRIPT" && grep -Fq 'ota-restore' "$OTA_SCRIPT" || die "OTA initramfs 脚本缺少配置快照/恢复调用"
grep -Fq 'copy_exec /usr/local/libexec/cca80-panel-helper /bin' "$OTA_HOOK" || die "OTA initramfs hook 未拷入 cca80-panel-helper"
install -m 0755 "$OTA_HOOK" "$MNT/etc/initramfs-tools/hooks/cca80-ota"
install -m 0755 "$OTA_SCRIPT" "$MNT/etc/initramfs-tools/scripts/local-top/cca80-ota"
rm -f "$MNT/etc/cca80-ota/initrd-ready"
if ! ce update-initramfs -u -k all >"$MNT/tmp/cca80-bake-update-initramfs.log" 2>&1; then
    cat "$MNT/tmp/cca80-bake-update-initramfs.log" >&2 || true
    rm -f "$MNT/tmp/cca80-bake-update-initramfs.log"
    die "镜像内 update-initramfs 失败（OTA initramfs 构建失败）"
fi
rm -f "$MNT/tmp/cca80-bake-update-initramfs.log"
[ -e "$MNT/boot/uInitrd" ] || die "update-initramfs 后未找到 /boot/uInitrd"
if [ -L "$MNT/boot/uInitrd" ]; then
    uinitrd_target="$(readlink "$MNT/boot/uInitrd")"
    [ -f "$MNT/boot/$uinitrd_target" ] || die "/boot/uInitrd 指向不存在的文件: $uinitrd_target"
fi
# 验证已生成的 uInitrd（64 字节 uImage 头 + gzip cpio）中确实带上了 OTA 脚本和所需工具。
python3 - "$MNT/boot/uInitrd" <<'PY'
import gzip, sys
raw_file = open(sys.argv[1], 'rb').read()
idx = raw_file.find(b'\x1f\x8b')
if idx < 0:
    sys.exit('uInitrd: gzip magic not found')
raw = gzip.decompress(raw_file[idx:])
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
if 'scripts/local-top/cca80-ota' not in names:
    missing.append('scripts/local-top/cca80-ota')
for tool in ('gzip', 'sha256sum', 'umount', 'dd', 'cca80-panel-helper'):
    if not has_tool(tool):
        missing.append(tool)
if missing:
    sys.exit('uInitrd missing OTA components: ' + ','.join(sorted(missing)))
print('initramfs OTA 组件校验通过: script+gzip+sha256sum+umount+dd+cca80-panel-helper (entries=%d)' % len(names))
PY
# 确保脚本可执行（hook 由 initramfs-tools 执行；local-top 由 init 脚本执行）。
chmod 0755 "$MNT/etc/initramfs-tools/hooks/cca80-ota" "$MNT/etc/initramfs-tools/scripts/local-top/cca80-ota"
date -u +%Y-%m-%dT%H:%M:%SZ > "$MNT/etc/cca80-ota/initrd-ready"
chmod 0644 "$MNT/etc/cca80-ota/initrd-ready"
ota_helper_out="$(ce /usr/local/libexec/cca80-panel-helper ota-status 2>/dev/null || true)"
printf '%s\n' "$ota_helper_out" | grep -q '"supported":true' || die "镜像内 helper ota-status 未报告 supported=true: $ota_helper_out"
log "helper ota-status: ${ota_helper_out}"
ssh_helper_out="$(ce /usr/local/libexec/cca80-panel-helper ssh-status 2>/dev/null || true)"
printf '%s\n' "$ssh_helper_out" | grep -q '"supported":true' || die "镜像内 helper ssh-status 未报告 supported=true: $ssh_helper_out"
printf '%s\n' "$ssh_helper_out" | grep -q '"authorized_keys":\[\]' || die "镜像内 helper ssh-status 报告存在预置授权公钥: $ssh_helper_out"
log "helper ssh-status supported=true, authorized_keys=[]"

# ---------------------------------------------------------------------------
# 6.8 初始化统一共享配置（Samba + WebDAV 共用）并生成托管 smb.conf
# ---------------------------------------------------------------------------
log "检查 Samba/WebDAV 共享依赖并初始化 /etc/cca80-shares/config.json"
ce test -x /usr/sbin/smbd || die "镜像内缺少 /usr/sbin/smbd（需在 build-image.sh 的 PACKAGES 中包含 samba samba-common-bin）"
ce /bin/sh -c 'test -x /usr/sbin/smbpasswd || test -x /usr/bin/smbpasswd' || die "镜像内缺少 smbpasswd（/usr/sbin 或 /usr/bin，需安装 samba-common-bin）"
ce /bin/sh -c 'test -x /usr/sbin/pdbedit || test -x /usr/bin/pdbedit' || die "镜像内缺少 pdbedit（/usr/sbin 或 /usr/bin，需安装 samba）"
ce /bin/sh -c 'test -x /usr/bin/testparm || test -x /usr/sbin/testparm' || die "镜像内缺少 testparm（需安装 samba）"
ce test -x /opt/cca80-panel/cca80-webdav || die "镜像内缺少 /opt/cca80-panel/cca80-webdav"
share_init_out="$(ce /usr/local/libexec/cca80-panel-helper share-init 2>&1 || true)"
printf '%s\n' "$share_init_out" | grep -q '"ok":true' || die "镜像内 helper share-init 失败: $share_init_out"
share_status_out="$(ce /usr/local/libexec/cca80-panel-helper share-status 2>/dev/null || true)"
printf '%s\n' "$share_status_out" | grep -q '"samba_supported":true' || die "镜像内 helper share-status 未报告 samba_supported=true: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"webdav_supported":true' || die "镜像内 helper share-status 未报告 webdav_supported=true: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"samba_enabled":true' || die "共享默认配置未启用 Samba: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"webdav_enabled":true' || die "共享默认配置未启用 WebDAV: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"webdav_port":8081' || die "共享默认 WebDAV 端口不是 8081: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"users":\[\]' || die "镜像共享配置应初始为空用户: $share_status_out"
printf '%s\n' "$share_status_out" | grep -q '"shares":\[\]' || die "镜像共享配置应初始为空共享目录: $share_status_out"
[ -f "$MNT/etc/cca80-shares/config.json" ] || die "缺少 /etc/cca80-shares/config.json"
[ "$(stat -c '%u:%g %a' "$MNT/etc/cca80-shares/config.json")" = "0:0 640" ] || die "/etc/cca80-shares/config.json 属主/权限应为 root:root 0640，实际 $(stat -c '%u:%g %a' "$MNT/etc/cca80-shares/config.json")"
[ "$(stat -c '%u:%g %a' "$MNT/etc/cca80-shares")" = "0:0 750" ] || die "/etc/cca80-shares 属主/权限应为 root:root 0750"
if [ ! -s "$MNT/etc/cca80-shares/config.json" ]; then die "共享配置为空"; fi
if grep -q '"password_hash"' "$MNT/etc/cca80-shares/config.json"; then die "默认共享配置不应含用户密码哈希（应为空用户）"; fi
if grep -Eq '"password"[[:space:]]*:' "$MNT/etc/cca80-shares/config.json"; then die "共享配置不得保存明文 password 字段"; fi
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
log "启用 cca80-panel / cca80-iot / cca80-webdav / smbd / relayd / cca80-setup-dhcp / cca80-relayd-guard.timer"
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
enable_unit cca80-panel.service multi-user.target
enable_unit cca80-iot.service multi-user.target
enable_unit cca80-webdav.service multi-user.target
enable_distro_unit smbd.service multi-user.target
enable_unit relayd.service multi-user.target
enable_unit cca80-mgmt-ip.service multi-user.target
enable_unit cca80-setup-dhcp.service multi-user.target
enable_unit cca80-relayd-guard.timer timers.target

log "镜像内验证：二进制、权限、systemd enable、netplan generate"
for f in /opt/cca80-panel/cca80-panel /opt/cca80-panel/cca80-webdav /opt/cca80-iot/cca80-iot /usr/local/libexec/cca80-panel-helper \
         /usr/local/libexec/cca80-iot-helper /usr/local/sbin/relayd; do
    ce test -x "$f" || die "镜像内缺少可执行文件: $f"
done
cmp -s "$PANEL_BIN" "$MNT/opt/cca80-panel/cca80-panel" || die "panel 二进制复制不一致"
cmp -s "$PANEL_HELPER_BIN" "$MNT/usr/local/libexec/cca80-panel-helper" || die "panel helper 复制不一致"
cmp -s "$WEBDAV_BIN" "$MNT/opt/cca80-panel/cca80-webdav" || die "cca80-webdav 二进制复制不一致"
cmp -s "$IOT_BIN" "$MNT/opt/cca80-iot/cca80-iot" || die "cca80-iot 二进制复制不一致"
cmp -s "$RELAYD_BIN" "$MNT/usr/local/sbin/relayd" || die "relayd 二进制复制不一致"

for link in \
    etc/systemd/system/multi-user.target.wants/cca80-panel.service \
    etc/systemd/system/multi-user.target.wants/cca80-iot.service \
    etc/systemd/system/multi-user.target.wants/cca80-webdav.service \
    etc/systemd/system/multi-user.target.wants/relayd.service \
    etc/systemd/system/multi-user.target.wants/cca80-mgmt-ip.service \
    etc/systemd/system/multi-user.target.wants/cca80-setup-dhcp.service \
    etc/systemd/system/timers.target.wants/cca80-relayd-guard.timer; do
    [ -L "$MNT/$link" ] || die "服务未 enable: /$link"
done
[ -L "$MNT/etc/systemd/system/multi-user.target.wants/smbd.service" ] || [ -e "$MNT/etc/systemd/system/multi-user.target.wants/smbd.service" ] \
    || die "smbd.service 未 enable"
if [ ! -f "$MNT/usr/lib/systemd/system/smbd.service" ] && [ ! -f "$MNT/lib/systemd/system/smbd.service" ] && [ ! -f "$MNT/etc/systemd/system/smbd.service" ]; then
    die "镜像内缺少 smbd.service 单元文件（samba 软件包异常）"
fi
ce test -f /etc/systemd/system/cca80-webdav.service || die "镜像内缺少 cca80-webdav.service 单元"
log "服务已 enable：panel / iot / webdav / smbd / relayd / setup-dhcp / relayd-guard.timer"
ce test -x /usr/local/sbin/cca80-wifi-configured || die "镜像内缺少 cca80-wifi-configured"
ce test -x /usr/local/sbin/cca80-setup-dhcp-pre || die "镜像内缺少 cca80-setup-dhcp-pre"
ce test -x /usr/local/sbin/cca80-mgmt-ip.sh || die "镜像内缺少 cca80-mgmt-ip.sh"
ce sh -n /usr/local/sbin/cca80-mgmt-ip.sh || die "cca80-mgmt-ip.sh 语法错误"
ce test -f /etc/systemd/system/cca80-mgmt-ip.service || die "镜像内缺少 cca80-mgmt-ip.service"
ce test -f /etc/cca80/setup-dnsmasq.conf || die "镜像内缺少 setup-dnsmasq.conf"
ce test -f /etc/initramfs-tools/hooks/cca80-ota || die "镜像内缺少 OTA initramfs hook"
ce test -x /etc/initramfs-tools/scripts/local-top/cca80-ota || die "镜像内缺少 OTA local-top 脚本"
ce test -f /etc/cca80-ota/initrd-ready || die "镜像内缺少 OTA initrd-ready 标记"
ota_expect_owner="$(ce id -u cca80):$(ce id -g cca80)"
[ "$(stat -c '%u:%g %a' "$MNT/var/lib/cca80-ota")" = "$ota_expect_owner 750" ] || die "/var/lib/cca80-ota 属主/权限不正确（需 cca80:cca80 0750，实际 $(stat -c '%u:%g %a' "$MNT/var/lib/cca80-ota")，期望 $ota_expect_owner 750）"
# 镜像不得包含预置 SSH 授权公钥；sshd 主配置必须在全局选项前 Include sshd_config.d。
ssh_left="$(find "$MNT/root" "$MNT/home" -name authorized_keys 2>/dev/null || true)"
[ -z "$ssh_left" ] || die "镜像内仍存在预置 SSH 公钥: $ssh_left"
[ ! -e "$MNT/root/.ssh" ] || die "镜像内不应存在 /root/.ssh 目录"
grep -Eq '^[[:space:]]*Include[[:space:]]+/etc/ssh/sshd_config\.d/\*\.conf' "$MNT/etc/ssh/sshd_config" \
    || die "sshd_config 缺少 Include /etc/ssh/sshd_config.d/*.conf，面板 SSH 配置无法接管"
ce test -x /usr/sbin/sshd || die "镜像内缺少 openssh-server（/usr/sbin/sshd）"
if [ "$WIFI_PRECONFIGURED" = "1" ]; then
    ce sh /usr/local/sbin/cca80-wifi-configured || die "预置 WiFi netplan 未被识别为已配置"
else
    ce sh /usr/local/sbin/cca80-wifi-configured && die "通用 netplan 不应预置 access-points" || true
fi
ce netplan generate >/tmp/cca80-bake-netplan.log 2>&1 || { cat /tmp/cca80-bake-netplan.log; die "镜像内 netplan generate 失败"; }
ce /opt/cca80-iot/cca80-iot -version >/tmp/cca80-bake-iot-version.txt 2>&1 || die "镜像内 cca80-iot -version 运行失败"
info_iot_ver="$(tr -d '\r\n' < /tmp/cca80-bake-iot-version.txt | head -c 160)"
log "cca80-iot -version: ${info_iot_ver}"
log "用户组: cca80=$(ce id -nG cca80 | tr ' ' ',') cca80-iot=$(ce id -nG cca80-iot | tr ' ' ',')"
log "完成：panel / firerouterIoT / relayd 已预装并设为开机自启"