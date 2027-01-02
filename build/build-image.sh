#!/bin/bash
# =============================================================================
# FireRouter 平台烧录镜像构建脚本（Armbian 基线；板级参数来自 boards/<id>/image.env）
# 默认 --board cubieboard4（全志 A80 / Armbian 27.02 trixie legacy）；板级差异全部由
# boards/<id>/profile.json、image.env 与 hook.sh 提供。
# 应用二进制由各自 build.ps1 通过 -Board/--board 注入编译期 board profile；
# bake-apps.sh 按 profile 的 arch/features/ota 字段与 boards/<id>/hook.sh 安装。
#
# 产物: FIREROUTER_Armbian_27.02_trixie_linux-<ver>_wifi_usb_bt.img (+ .sha256)
#       FIREROUTER_Armbian_27.02_trixie_linux-<ver>_wifi_usb_bt.img.gz (+ .gz.sha256)  ← 面板「固件升级（OTA）」上传包
#       镜像内已预装 firerouter panel、firerouterIoT 网关、relayd 与 OTA initramfs 写盘钩子，
#       默认使用不含 WiFi 凭据的通用首启配置：首次经网口（br0 192.168.1.253）登录面板，
#       按初始化向导连接 WiFi；也可用 FIREROUTER_WIFI_SSID/PASSWORD 或 WIFI_NETPLAN 预置。
#       FIREROUTER_SKIP_OTA_GZ=1 可跳过生成 .img.gz。
# 流程:
#   1) 确保 Armbian build 框架 / cubieboard4 legacy 目标 / 内核源码树就绪
#      (基线 minimal.img 不存在或指定 --rebuild-base 时自动调用 ./compile.sh)
#   2) 给 sun9i-a80-cubieboard4.dts 打上 USB/蓝牙补丁并重新编译 dtb
#   3) 复制基线 minimal.img → 扩到 2GiB → 扩分区/ext4
#   4) loop 挂载: 替换 /boot/dtb 下的 dtb; chroot(qemu-arm) 安装 bluez/samba 及常用工具,
#      systemctl enable bluetooth; 调用 bake-apps.sh 预装 panel / firerouterIoT / relayd;
#      清理 apt 缓存/日志
#   5) 卸载 → e2fsck → resize2fs -M → 收缩分区 → 截断镜像 → 生成 sha256 → 拷贝输出
#      → 生成 .img.gz 与 .img.gz.sha256（OTA 上传包）
#
# 安全约定: 最终镜像不包含任何预置 SSH 授权公钥（/root/.ssh/authorized_keys 被清除），
#          SSH 公钥/端口/登录方式/服务开关/root 密码由面板「系统设置 → SSH 配置」管理。
#
# 用法 (WSL2 Ubuntu-22.04, root；在项目根目录执行):
#   bash build/build-image.sh
#   bash build/build-image.sh --rebuild-base     # 强制重跑 Armbian 编译
#   bash build/build-image.sh --help
# Windows 入口（在项目根目录执行）:
#   powershell -ExecutionPolicy Bypass -File .\build\build-image.ps1
#   powershell -ExecutionPolicy Bypass -File .\build\build-image.ps1 -RebuildBase
#
# 注意: 成品刷入 eMMC 后必须【断电冷启动】，不要 telinit 6 / reboot / poweroff
#       (旧 ext4 在 put_super 会回写旧超级块覆盖新镜像主超级块, 详见 Armbian迁移记录.md §5)
# =============================================================================
set -Eeuo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

BOARD_ID="${FIREROUTER_BOARD:-cubieboard4}"

# 构建缓存默认放在 WSL 原生文件系统（$HOME/.cache/firerouter），避免在 /mnt/<盘符> 上
# 跑 Armbian 编译和 loop 挂载；可用 FIREROUTER_BUILD_CACHE / ARMBIAN_DIR / WORK_DIR 覆盖。
# 兼容旧缓存目录 $HOME/.cache/cca80（只有新目录尚无有效 Armbian 基线时才回退使用）。
_HOME_CACHE="${HOME:-/root}/.cache"
if [ -n "${FIREROUTER_BUILD_CACHE:-}" ]; then
    BUILD_CACHE_ROOT="$FIREROUTER_BUILD_CACHE"
elif [ -d "$_HOME_CACHE/firerouter/armbian-build/output/images" ]; then
    BUILD_CACHE_ROOT="$_HOME_CACHE/firerouter"
elif [ -d "$_HOME_CACHE/cca80/armbian-build/output/images" ]; then
    BUILD_CACHE_ROOT="$_HOME_CACHE/cca80"
else
    BUILD_CACHE_ROOT="$_HOME_CACHE/firerouter"
fi
ARMBIAN_DIR="${ARMBIAN_DIR:-$BUILD_CACHE_ROOT/armbian-build}"
ARMBIAN_REPO="${ARMBIAN_REPO:-https://gitee.com/mirrors_Armbian/build}"
ARMBIAN_PIN="75472e6eb96f46129ff47a49059832d25ea64ce1"
WORKTREE="${WORKTREE:-}"
PATCH_FILE="${PATCH_FILE:-}"
KERNEL_PATCH="${KERNEL_PATCH:-}"
# 必须与基线镜像 /lib/modules 目录后缀一致；否则 uname -r 会变成 6.12.123-dirty 导致模块全部无法加载。
KERNEL_LOCALVERSION="${KERNEL_LOCALVERSION:-}"
OUT_DIR="${OUT_DIR:-$PROJECT_DIR/armbian}"
WORK_DIR="${WORK_DIR:-$BUILD_CACHE_ROOT/final}"
WORK_IMG="${WORK_IMG:-$WORK_DIR/firerouter-build.img}"
MNT="${MNT:-/mnt/firerouter-build-root}"

PACKAGES=(vim tmux git iperf3 wget unzip zip rsync usbutils pciutils net-tools bridge-utils dnsutils tcpdump bash-completion lsof strace samba samba-common-bin)
DTS_REL=""
DTB_REL=""
DTB_NAME=""
BASE_GLOB=""
ARMBIAN_BOARD=""
ARMBIAN_BRANCH=""
ARMBIAN_RELEASE=""
KERNEL_ARCH=""
KERNEL_CROSS_COMPILE=""
KERNEL_WORKTREE_GLOB=""

REBUILD_BASE=0
BASE_IMG=""
BASE_SPECIFIED=0
OUT_NAME=""
LOOP=""
DTB=""
DTB_MD5=""
DTB_SIZE=""
KERNEL_IMAGE=""
KERNEL_MD5=""
KERNEL_SIZE=""
KERNEL_RELEASE=""
EXPECT_BLOCKS=""

log()  { printf '\n[\033[1;32m%s\033[0m] %s\n' "$(date +%H:%M:%S)" "$*"; }
info() { printf '    %s\n' "$*"; }
warn() { printf '[\033[1;33mWARN\033[0m] %s\n' "$*" >&2; }
die()  { printf '[\033[1;31mERROR\033[0m] %s\n' "$*" >&2; exit 1; }

usage() {
    sed -n '2,28p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
    cat <<'EOF'
选项:
  --board <id>        板型 id（默认 cubieboard4；读取 boards/<id>/profile.json 与 image.env）
  --rebuild-base      强制重新执行 Armbian ./compile.sh 生成基线 minimal.img（耗时很长）
  --base <img>        指定基线 minimal.img（默认自动查找 output/images 下最新的）
  --out-dir <dir>     成品输出目录（默认 <项目目录>/armbian）
  --name <file>       成品镜像文件名（默认 FIREROUTER_Armbian_27.02_trixie_linux-<ver>_wifi_usb_bt.img）
  --work-img <file>   中间工作镜像（默认 $HOME/.cache/firerouter/final/firerouter-build.img）
  -h, --help          显示帮助
环境变量: ARMBIAN_DIR / WORKTREE / PATCH_FILE / WORK_DIR / OUT_DIR / FIREROUTER_BUILD_CACHE
          FIREROUTER_BOARD / FIREROUTER_BOARD_PROFILE（板型与 profile 覆盖）
          WIFI_NETPLAN（可选，指定预置 WiFi 的完整 netplan 文件）
          FIREROUTER_WIFI_SSID / FIREROUTER_WIFI_PASSWORD（可选，预置 WiFi；不设则生成通用首启镜像）
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --board)        BOARD_ID="${2:?--board 需要板型 id}"; shift 2 ;;
        --rebuild-base) REBUILD_BASE=1; shift ;;
        --base)         BASE_IMG="${2:?--base 需要路径}"; BASE_SPECIFIED=1; shift 2 ;;
        --out-dir)      OUT_DIR="${2:?--out-dir 需要目录}"; shift 2 ;;
        --name)         OUT_NAME="${2:?--name 需要文件名}"; shift 2 ;;
        --work-img)     WORK_IMG="${2:?--work-img 需要路径}"; shift 2 ;;
        -h|--help)      usage; exit 0 ;;
        *)              die "未知参数: $1（--help 查看用法）" ;;
    esac
done

BOARD_DIR="$PROJECT_DIR/boards/$BOARD_ID"
BOARD_PROFILE="${FIREROUTER_BOARD_PROFILE:-$BOARD_DIR/profile.json}"
[ -f "$BOARD_PROFILE" ] || die "缺少 board profile: $BOARD_PROFILE"
[ -f "$BOARD_DIR/image.env" ] || die "板型 $BOARD_ID 缺少镜像构建参数: $BOARD_DIR/image.env"
# shellcheck disable=SC1090
. "$BOARD_DIR/image.env"
# 兼容两种基线镜像 glob 变量名（image.env 可用 BASE_GLOB 或 ARMBIAN_BASE_GLOB）。
BASE_GLOB="${BASE_GLOB:-${ARMBIAN_BASE_GLOB:-}}"
[ -n "$ARMBIAN_BOARD" ] && [ -n "$ARMBIAN_BRANCH" ] && [ -n "$ARMBIAN_RELEASE" ] || die "$BOARD_DIR/image.env 缺少 Armbian 构建参数"
[ -n "$KERNEL_ARCH" ] && [ -n "$KERNEL_CROSS_COMPILE" ] && [ -n "$KERNEL_LOCALVERSION" ] || die "$BOARD_DIR/image.env 缺少内核构建参数"
[ -n "$DTS_REL" ] && [ -n "$DTB_REL" ] && [ -n "$DTB_NAME" ] && [ -n "$BASE_GLOB" ] && [ -n "$KERNEL_WORKTREE_GLOB" ] || die "$BOARD_DIR/image.env 缺少 DTS/DTB/基线参数"

# 板级可选项默认值（image.env 可按板覆盖）
QEMU_ARCH="${QEMU_ARCH:-arm}"
QEMU_BINARY="${QEMU_BINARY:-qemu-${QEMU_ARCH}-static}"
CROSS_PACKAGE="${CROSS_PACKAGE:-gcc-arm-linux-gnueabihf}"
QEMU_PACKAGE="${QEMU_PACKAGE:-qemu-user-static}"
KERNEL_BUILD_TARGET="${KERNEL_BUILD_TARGET:-zImage}"
KERNEL_IMAGE_REL="${KERNEL_IMAGE_REL:-arch/arm/boot/zImage}"
DTB_MAKE_TARGET="${DTB_MAKE_TARGET:-allwinner/$DTB_NAME}"
OTA_BOOT_SKIP_SECTORS="${OTA_BOOT_SKIP_SECTORS:-0}"
OTA_BOOT_COUNT_SECTORS="${OTA_BOOT_COUNT_SECTORS:-0}"
# 板级补丁路径：image.env 中的相对路径以 build/ 目录为基准
if [ -z "$PATCH_FILE" ] && [ -n "${DTS_PATCH:-}" ]; then
    case "$DTS_PATCH" in /*) PATCH_FILE="$DTS_PATCH" ;; *) PATCH_FILE="$SCRIPT_DIR/$DTS_PATCH" ;; esac
fi
if [ -n "${KERNEL_PATCH:-}" ]; then
    case "$KERNEL_PATCH" in /*) ;; *) KERNEL_PATCH="$SCRIPT_DIR/$KERNEL_PATCH" ;; esac
fi

# 读取 board profile 的特性开关，决定 chroot 内安装哪些板级软件包。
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
else:
    print(cur)
PY
}
PROFILE_ID="$(profile_get id || true)"
[ -n "$PROFILE_ID" ] || die "board profile 缺少 id: $BOARD_PROFILE"
[ "$PROFILE_ID" = "$BOARD_ID" ] || die "board profile id ($PROFILE_ID) 与 --board ($BOARD_ID) 不一致: $BOARD_PROFILE"
FEATURE_BLUETOOTH="$(profile_get features.bluetooth 2>/dev/null || echo 1)"
FEATURE_WIFI="$(profile_get features.wifi 2>/dev/null || echo 1)"
FEATURE_RELAYD="$(profile_get features.relayd 2>/dev/null || echo 1)"
if [ "$FEATURE_BLUETOOTH" = "1" ]; then PACKAGES+=(bluez); fi
if [ "$FEATURE_WIFI" = "1" ] || [ "$FEATURE_RELAYD" = "1" ]; then PACKAGES+=(dnsmasq-base hostapd); fi

# 板级钩子（可选函数 board_apply_kernel_patch / board_apply_dts_patch / board_post_bake）
if [ -f "$BOARD_DIR/hook.sh" ]; then
    # shellcheck disable=SC1090
    . "$BOARD_DIR/hook.sh"
fi

export FIREROUTER_BOARD="$BOARD_ID"
export FIREROUTER_BOARD_PROFILE="$BOARD_PROFILE"

cleanup() {
    set +e
    if [ -n "${LOOP:-}" ]; then
        local d
        for d in "$MNT/dev/pts" "$MNT/dev" "$MNT/proc" "$MNT/sys" "$MNT"; do
            if mountpoint -q "$d" 2>/dev/null; then umount "$d" 2>/dev/null; fi
        done
        partx -d "$LOOP" >/dev/null 2>&1
        losetup -d "$LOOP" 2>/dev/null
        LOOP=""
    fi
}
trap cleanup EXIT INT TERM

# ---------------------------------------------------------------------------
# 0. 环境检查
# ---------------------------------------------------------------------------
check_prereqs() {
    log "[0/7] 环境检查"
    [ "$(id -u)" -eq 0 ] || die "请以 root 运行（wsl.exe -d Ubuntu-22.04 -u root ...）"
    local missing=() c p crossc
    crossc="${KERNEL_CROSS_COMPILE}gcc"
    for c in parted e2fsck resize2fs dumpe2fs losetup partx mountpoint mount umount chroot \
             sha256sum md5sum make git python3 file; do
        command -v "$c" >/dev/null 2>&1 || missing+=("$c")
    done
    command -v "$crossc" >/dev/null 2>&1 || missing+=("$crossc")
    command -v "$QEMU_BINARY" >/dev/null 2>&1 || missing+=("$QEMU_BINARY")
    if [ "${#missing[@]}" -gt 0 ]; then
        warn "缺少工具: ${missing[*]}，尝试 apt-get 安装..."
        export DEBIAN_FRONTEND=noninteractive
        apt-get update -qq
        apt-get install -y -qq parted e2fsprogs util-linux mount kmod coreutils file \
            make python3 "$CROSS_PACKAGE" git "$QEMU_PACKAGE" binfmt-support >/dev/null
    fi
    for c in parted e2fsck resize2fs dumpe2fs losetup partx mountpoint chroot sha256sum md5sum make git python3 file; do
        command -v "$c" >/dev/null 2>&1 || die "缺少必要工具: $c"
    done
    command -v "$crossc" >/dev/null 2>&1 || die "缺少交叉编译器: $crossc（包: $CROSS_PACKAGE）"
    command -v "$QEMU_BINARY" >/dev/null 2>&1 || die "缺少 qemu 用户态模拟器: $QEMU_BINARY（包: $QEMU_PACKAGE）"
    # qemu binfmt（chroot 运行目标架构 apt/dpkg 用）
    if [ ! -e "/proc/sys/fs/binfmt_misc/qemu-$QEMU_ARCH" ]; then
        modprobe binfmt_misc 2>/dev/null || true
        [ -d /proc/sys/fs/binfmt_misc ] && update-binfmts --enable "qemu-$QEMU_ARCH" 2>/dev/null || true
    fi
    [ -e "/proc/sys/fs/binfmt_misc/qemu-$QEMU_ARCH" ] || die "qemu-$QEMU_ARCH binfmt 未启用，无法 chroot 执行目标架构程序（apt-get install -y $QEMU_PACKAGE binfmt-support && update-binfmts --enable qemu-$QEMU_ARCH）"
    info "WSL 内核 $(uname -r)，$(nproc) 核，可用内存 $(free -g | awk '/^Mem:/{print $7}') GiB"
    info "tools: ok, ${QEMU_BINARY} binfmt: ok"
}

# ---------------------------------------------------------------------------
# 1. Armbian build 框架 + 基线 minimal.img
# ---------------------------------------------------------------------------
ensure_armbian_repo() {
    if [ ! -d "$ARMBIAN_DIR/.git" ]; then
        log "[1/7] 克隆 Armbian build 框架（固定 commit ${ARMBIAN_PIN:0:10}）"
        mkdir -p "$(dirname "$ARMBIAN_DIR")"
        git init -q "$ARMBIAN_DIR"
        git -C "$ARMBIAN_DIR" remote add origin "$ARMBIAN_REPO"
        if git -C "$ARMBIAN_DIR" fetch --depth 1 origin "$ARMBIAN_PIN" 2>/dev/null; then
            git -C "$ARMBIAN_DIR" checkout -q FETCH_HEAD
        else
            warn "按 commit 拉取失败，回退为拉取默认分支 main"
            git -C "$ARMBIAN_DIR" fetch --depth 1 origin main
            git -C "$ARMBIAN_DIR" checkout -q FETCH_HEAD
        fi
    else
        info "Armbian 框架: $ARMBIAN_DIR @ $(git -C "$ARMBIAN_DIR" rev-parse --short HEAD)"
    fi
    # 板级配置（来自 boards/<id>/image.env）默认 KERNEL_TARGET 可能需包含 legacy，按 BRANCH 调整
    local csc="$ARMBIAN_DIR/config/boards/${ARMBIAN_BOARD}.csc"
    [ -f "$csc" ] || die "找不到板级配置: $csc"
    if ! grep -q '^KERNEL_TARGET=.*legacy' "$csc"; then
        log "修改 ${ARMBIAN_BOARD}.csc: KERNEL_TARGET 加入 legacy"
        sed -i 's/^KERNEL_TARGET=.*/KERNEL_TARGET="legacy,current,edge"/' "$csc"
    fi
}

run_compile() {
    log "[1/7] 调用 Armbian ./compile.sh 构建基线 minimal 镜像（耗时较长，请耐心等待）"
    (
        cd "$ARMBIAN_DIR"
        ./compile.sh BOARD="$ARMBIAN_BOARD" BRANCH="$ARMBIAN_BRANCH" RELEASE="$ARMBIAN_RELEASE" \
            BUILD_MINIMAL=yes BUILD_DESKTOP=no KERNEL_CONFIGURE=no SHARE_LOG=no \
            EXTRAWIFI=no KERNEL_GIT=shallow
    ) || die "Armbian compile.sh 构建失败，查看 $ARMBIAN_DIR/output/logs/ 下最新日志"
}

resolve_base_image() {
    if [ "$BASE_SPECIFIED" -eq 1 ]; then
        [ "$REBUILD_BASE" -eq 1 ] && die "--base 与 --rebuild-base 不能同时使用"
        [ -f "$BASE_IMG" ] || die "指定的基线镜像不存在: $BASE_IMG"
    else
        if [ "$REBUILD_BASE" -eq 1 ]; then
            run_compile
        fi
        if [ -z "$BASE_IMG" ]; then
            BASE_IMG="$(ls -1t "$ARMBIAN_DIR"/output/images/$BASE_GLOB 2>/dev/null | head -1 || true)"
        fi
        if [ -z "$BASE_IMG" ]; then
            run_compile
            BASE_IMG="$(ls -1t "$ARMBIAN_DIR"/output/images/$BASE_GLOB 2>/dev/null | head -1 || true)"
        fi
    fi
    [ -n "$BASE_IMG" ] && [ -f "$BASE_IMG" ] || die "找不到基线 minimal 镜像（$ARMBIAN_DIR/output/images/$BASE_GLOB）"
    log "[1/7] 基线镜像: $BASE_IMG"
    info "大小: $(stat -c %s "$BASE_IMG") 字节"

    # 推导内核版本与默认输出文件名
    local bn; bn="$(basename "$BASE_IMG")"
    local kver=""
    if [[ "$bn" =~ _([0-9]+\.[0-9]+\.[0-9]+)_minimal\.img$ ]]; then kver="${BASH_REMATCH[1]}"; fi
    [ -n "$kver" ] || kver="6.12.x"
    [ -n "$OUT_NAME" ] || OUT_NAME="FIREROUTER_Armbian_27.02_trixie_linux-${kver}_wifi_usb_bt.img"
}

# ---------------------------------------------------------------------------
# 2. 内核源码树 + DTS 补丁 + 编译 DTB
# ---------------------------------------------------------------------------
apply_dts_and_build_dtb() {
    if [ -z "$WORKTREE" ]; then
        WORKTREE="$ARMBIAN_DIR/cache/sources/linux-kernel-worktree/$KERNEL_WORKTREE_GLOB"
        if [ ! -d "$WORKTREE" ]; then
            local cand
            cand="$(ls -d "$ARMBIAN_DIR"/cache/sources/linux-kernel-worktree/6.12__sunxi__* 2>/dev/null | head -1 || true)"
            [ -n "$cand" ] && WORKTREE="$cand"
        fi
    fi
    [ -d "$WORKTREE" ] || die "找不到内核源码树（$ARMBIAN_DIR/cache/sources/linux-kernel-worktree/$KERNEL_WORKTREE_GLOB）；请先运行一次 --rebuild-base"
    local dts="$WORKTREE/$DTS_REL"
    DTB="$WORKTREE/$DTB_REL"
    [ -f "$dts" ] || die "找不到 DTS: $dts"
    [ -f "$WORKTREE/.config" ] || die "内核源码树缺少 .config（需先完成一次 Armbian 编译）: $WORKTREE"

    log "[2/7] 编译内核（board=$BOARD_ID target=$KERNEL_BUILD_TARGET）"
    if declare -F board_apply_kernel_patch >/dev/null 2>&1; then
        info "应用板级内核补丁（board=$BOARD_ID）"
        board_apply_kernel_patch "$WORKTREE" || die "板级内核补丁应用失败（board=$BOARD_ID）"
    fi
    make -C "$WORKTREE" ARCH="$KERNEL_ARCH" CROSS_COMPILE="$KERNEL_CROSS_COMPILE" LOCALVERSION="$KERNEL_LOCALVERSION" -j"$(nproc)" \
        "$KERNEL_BUILD_TARGET" >/tmp/firerouter-kernel-make.log 2>&1 || { tail -80 /tmp/firerouter-kernel-make.log; die "$KERNEL_BUILD_TARGET 编译失败"; }
    KERNEL_IMAGE="$WORKTREE/$KERNEL_IMAGE_REL"
    [ -s "$KERNEL_IMAGE" ] || die "内核编译产物不存在: $KERNEL_IMAGE"
    KERNEL_RELEASE="$(make -s -C "$WORKTREE" ARCH="$KERNEL_ARCH" CROSS_COMPILE="$KERNEL_CROSS_COMPILE" LOCALVERSION="$KERNEL_LOCALVERSION" kernelrelease)"
    [ -n "$KERNEL_RELEASE" ] || die "无法获取内核 release"
    KERNEL_MD5="$(md5sum "$KERNEL_IMAGE" | awk '{print $1}')"
    KERNEL_SIZE="$(stat -c %s "$KERNEL_IMAGE")"
    info "内核镜像: $KERNEL_SIZE 字节, md5=$KERNEL_MD5, release=$KERNEL_RELEASE"

    log "[2/7] DTS 补丁 + 编译 $DTB_NAME"
    if declare -F board_apply_dts_patch >/dev/null 2>&1; then
        info "应用板级 DTS 补丁（board=$BOARD_ID）"
        board_apply_dts_patch "$dts" || die "DTS 补丁应用失败（board=$BOARD_ID）"
    fi
    rm -f "$DTB"
    make -C "$WORKTREE" ARCH="$KERNEL_ARCH" CROSS_COMPILE="$KERNEL_CROSS_COMPILE" LOCALVERSION="$KERNEL_LOCALVERSION" -j"$(nproc)" \
        "$DTB_MAKE_TARGET" >/tmp/firerouter-dtb-make.log 2>&1 || { cat /tmp/firerouter-dtb-make.log; die "DTB 编译失败"; }
    [ -s "$DTB" ] || die "DTB 编译产物不存在: $DTB"
    DTB_MD5="$(md5sum "$DTB" | awk '{print $1}')"
    DTB_SIZE="$(stat -c %s "$DTB")"
    info "DTB: $DTB_SIZE 字节, md5=$DTB_MD5"
}

# ---------------------------------------------------------------------------
# 3~6. 组装最终镜像
# ---------------------------------------------------------------------------
attach_loop() {   # $1=image (默认 rw)
    LOOP="$(losetup -f --show "$1")"
    partx -a "$LOOP" >/dev/null 2>&1 || true
    local i
    for i in $(seq 1 25); do [ -b "${LOOP}p1" ] && return 0; sleep 0.2; done
    die "loop 分区节点 ${LOOP}p1 未出现"
}
detach_loop() {
    [ -n "${LOOP:-}" ] || return 0
    partx -d "$LOOP" >/dev/null 2>&1 || true
    losetup -d "$LOOP" 2>/dev/null || true
    LOOP=""
}
run_fsck() {      # e2fsck -f -y，rc<=1 视为成功（1=已修复）
    local rc=0
    e2fsck -f -y "$1" || rc=$?
    [ "$rc" -le 1 ] || die "e2fsck 失败 (rc=$rc): $1"
}

# 裁剪 rootfs 中与 CC-A80 运行无关的内容：
# - 保留 brcm（板载 AP6330 WiFi/BT）及通用 WiFi/USB/平台固件；
# - 移除非本板平台的大体积固件（高通 qcom、ath12k/ath11k PCIe WiFi、Rockchip rkwifi、Intel、高通 adsp）；
# - 移除文档、手册、非英文 locale、i18n 源码、vim 帮助/教程/语言包。
# 面板/IoT/relayd、内核/模块、/boot 与 OTA 组件均不受影响。
trim_rootfs() {
    local root="$1"
    [ -n "$root" ] && [ -d "$root" ] || die "trim_rootfs: 无效根目录"
    local before after saved
    before="$(du -smx "$root" | awk '{print $1}')"
    local fwdir="$root/usr/lib/firmware"
    local fw
    for fw in qcom ath12k ath11k rkwifi intel; do
        rm -rf "$fwdir/$fw"
    done
    # 高通 ADSP 固件（根目录下的 adsp.b*），与 sunxi 音频无关
    rm -f "$fwdir"/adsp.b*
    local share="$root/usr/share"
    rm -rf "$share/doc" "$share/man" "$share/info" "$share/i18n"
    if [ -d "$share/locale" ]; then
        # 保留 locale.alias 等根文件及英文目录
        find "$share/locale" -mindepth 1 -maxdepth 1 -type d \
            ! -name 'en' ! -name 'en_*' -prune -exec rm -rf {} + 2>/dev/null || true
    fi
    if [ -d "$share/vim" ]; then
        find "$share/vim" -type d \( -name doc -o -name tutor -o -name lang \) -prune -exec rm -rf {} + 2>/dev/null || true
    fi
    after="$(du -smx "$root" | awk '{print $1}')"
    saved=$((before - after))
    info "rootfs 裁剪: ${before} MiB -> ${after} MiB（减少 ${saved} MiB）"
}

compose_image() {
    mkdir -p "$WORK_DIR" "$MNT" "$(dirname "$WORK_IMG")"

    # --- 3. 复制基线 → 扩到 2GiB → 扩分区/ext4 ---
    log "[3/7] 复制基线并扩展到 2GiB"
    rm -f "$WORK_IMG"
    cp --sparse=auto "$BASE_IMG" "$WORK_IMG"
    truncate -s 2G "$WORK_IMG"
    local target_end=$(( $(stat -c %s "$WORK_IMG") / 512 - 1 - 2048 ))   # 末尾留 1MiB
    local plog=/tmp/firerouter-parted-grow.log
    if ! printf 'Yes\n' | parted ---pretend-input-tty "$WORK_IMG" resizepart 1 "${target_end}s" >"$plog" 2>&1; then
        cat "$plog"; die "parted 扩展分区失败"
    fi
    attach_loop "$WORK_IMG"
    run_fsck "${LOOP}p1"
    resize2fs "${LOOP}p1" >/tmp/firerouter-resize-grow.log 2>&1 || { cat /tmp/firerouter-resize-grow.log; die "resize2fs 扩展失败"; }
    info "$(grep -E 'The filesystem on|blocks long' /tmp/firerouter-resize-grow.log | tail -1 || tail -1 /tmp/firerouter-resize-grow.log)"

    # --- 4. 挂载、替换 DTB、chroot 安装软件包 ---
    log "[4/7] 挂载镜像并注入 DTB + chroot 安装软件包"
    mount "${LOOP}p1" "$MNT"
    mount --bind /dev "$MNT/dev"
    mount --bind /dev/pts "$MNT/dev/pts"
    mount --bind /proc "$MNT/proc"
    mount --bind /sys "$MNT/sys"

    # 4.1 DTB（/boot/dtb 是指向 /boot/dtb-<ver> 的符号链接，两个路径都写一遍）
    local dtb_dst="$MNT/boot/dtb/$DTB_NAME" dtb_real=""
    [ -e "$dtb_dst" ] || die "基线镜像内不存在 $dtb_dst"
    cp -f "$DTB" "$dtb_dst"
    for dtb_real in "$MNT"/boot/dtb-*/"$DTB_NAME"; do
        [ -f "$dtb_real" ] && cp -f "$DTB" "$dtb_real"
    done
    [ "$(md5sum "$dtb_dst" | awk '{print $1}')" = "$DTB_MD5" ] || die "镜像内 DTB md5 与编译产物不一致"
    info "DTB 已写入镜像并校验 md5=$DTB_MD5"

    # 4.1b 替换内核 zImage（/boot/zImage 是指向 vmlinuz-<ver> 的符号链接）
    local zimg_link="$MNT/boot/zImage" kimg_base kimg_real kmap_real
    [ -L "$zimg_link" ] || [ -f "$zimg_link" ] || die "基线镜像内缺少 /boot/zImage"
    kimg_base="$(basename "$(readlink -f "$zimg_link")")"
    kimg_real="$MNT/boot/$kimg_base"
    [ -f "$kimg_real" ] || die "基线镜像内缺少 $kimg_real"
    kver="${kimg_base#vmlinuz-}"
    [ "$kver" = "$KERNEL_RELEASE" ] || die "内核 release 不一致: 镜像 /boot/$kimg_base，实际编译为 $KERNEL_RELEASE（检查 LOCALVERSION）"
    [ -d "$MNT/usr/lib/modules/$kver" ] || [ -d "$MNT/lib/modules/$kver" ] || die "镜像内缺少 /lib/modules/$kver，内核模块将无法加载"
    cp -f "$KERNEL_IMAGE" "$kimg_real"
    chmod 0644 "$kimg_real"
    [ "$(md5sum "$kimg_real" | awk '{print $1}')" = "$KERNEL_MD5" ] || die "镜像内 zImage md5 与编译产物不一致"
    if [ -f "$WORKTREE/System.map" ]; then
        kmap_real="$MNT/boot/System.map-${kimg_base#vmlinuz-}"
        [ -f "$kmap_real" ] && cp -f "$WORKTREE/System.map" "$kmap_real"
    fi
    info "内核已写入镜像 ($kimg_base) 并校验 md5=$KERNEL_MD5"

    # 4.2 chroot 环境: DNS（/etc/resolv.conf -> /run/systemd/resolve/stub-resolv.conf）、policy-rc.d
    mkdir -p "$MNT/run/systemd/resolve"
    cp -L /etc/resolv.conf "$MNT/run/systemd/resolve/stub-resolv.conf"
    cat > "$MNT/usr/sbin/policy-rc.d" <<'EOF'
#!/bin/sh
exit 101
EOF
    chmod +x "$MNT/usr/sbin/policy-rc.d"

    chroot "$MNT" /usr/bin/dpkg --version >/dev/null 2>&1 || die "chroot 内 ${QEMU_BINARY} 执行 dpkg 失败，请检查 binfmt_misc/${QEMU_BINARY}"
    local envp="PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin DEBIAN_FRONTEND=noninteractive LANG=C LC_ALL=C"

    info "apt-get update && apt-get install: ${PACKAGES[*]}"
    chroot "$MNT" /usr/bin/env -i $envp /bin/bash -c \
        "apt-get update -qq && apt-get install -y -qq --no-install-recommends -o Dpkg::Options::=--force-confold ${PACKAGES[*]}" \
        || die "chroot 内 apt 安装软件包失败"

    # 4.3 启用 bluetooth.service（仅 profile.features.bluetooth=true）
    if [ "$FEATURE_BLUETOOTH" = "1" ]; then
        if ! chroot "$MNT" /usr/bin/env -i $envp /bin/systemctl enable bluetooth >/tmp/firerouter-systemctl.log 2>&1; then
            warn "systemctl enable bluetooth 返回非 0，手工创建 symlink"
            mkdir -p "$MNT/etc/systemd/system/bluetooth.target.wants"
            ln -sf /usr/lib/systemd/system/bluetooth.service "$MNT/etc/systemd/system/bluetooth.target.wants/bluetooth.service"
            ln -sf /usr/lib/systemd/system/bluetooth.service "$MNT/etc/systemd/system/dbus-org.bluez.service"
        fi
        # 注意: 镜像内该文件是符号链接，不能用 [ -e ] 从宿主机判（绝对路径会指向宿主机根）
        if [ ! -L "$MNT/etc/systemd/system/bluetooth.target.wants/bluetooth.service" ] && \
           [ ! -e "$MNT/etc/systemd/system/bluetooth.target.wants/bluetooth.service" ]; then
            die "bluetooth.service 未能 enable"
        fi
        [ -f "$MNT/usr/lib/systemd/system/bluetooth.service" ] || die "镜像内缺少 bluetooth.service 单元文件"
    fi

    # 4.4 镜像内验证
    if [ "$FEATURE_BLUETOOTH" = "1" ]; then
        chroot "$MNT" /usr/bin/env -i $envp /usr/bin/dpkg-query -W -f='${Status}' bluez | grep -q 'install ok installed' || die "bluez 未安装成功"
    fi
    chroot "$MNT" /usr/bin/env -i $envp /usr/bin/dpkg-query -W -f='${Status}' bridge-utils | grep -q 'install ok installed' || die "bridge-utils 未安装成功"
    chroot "$MNT" /usr/bin/env -i $envp /usr/bin/dpkg-query -W -f='${Status}' samba | grep -q 'install ok installed' || die "samba 未安装成功"
    chroot "$MNT" /usr/bin/env -i $envp /usr/bin/dpkg-query -W -f='${Status}' samba-common-bin | grep -q 'install ok installed' || die "samba-common-bin 未安装成功"
    [ -x "$MNT/usr/sbin/smbd" ] || die "镜像内缺少 /usr/sbin/smbd"
    [ -x "$MNT/usr/sbin/smbpasswd" ] || [ -x "$MNT/usr/bin/smbpasswd" ] || die "镜像内缺少 smbpasswd（/usr/sbin 或 /usr/bin）"
    [ -x "$MNT/usr/sbin/pdbedit" ] || [ -x "$MNT/usr/bin/pdbedit" ] || die "镜像内缺少 pdbedit（/usr/sbin 或 /usr/bin）"
    [ -x "$MNT/usr/bin/testparm" ] || [ -x "$MNT/usr/sbin/testparm" ] || die "镜像内缺少 testparm"
    [ -x "$MNT/usr/sbin/brctl" ] || die "镜像内缺少 /usr/sbin/brctl"
    [ -f "$MNT/etc/netplan/20-wifi.yaml" ] || warn "未找到 /etc/netplan/20-wifi.yaml（基线镜像应已内置）"
    info "bridge-utils(brctl) 已安装, samba/samba-common-bin 已安装；bluez=$FEATURE_BLUETOOTH；基线预置 authorized_keys 将由 bake 清理"

    # 4.45 预装 panel / firerouterIoT / relayd（替换基线 WiFi netplan，写入服务与配置）
    log "[4.6/7] 预装 firerouter panel / firerouterIoT / relayd"
    bash "$SCRIPT_DIR/bake-apps.sh" "$MNT" || die "预装 panel / firerouterIoT / relayd 失败"

    # 4.46 裁剪 rootfs 体积（移除无关平台固件/文档/翻译，保留板载与运行功能）
    log "[4.6/7] 裁剪 rootfs 体积"
    trim_rootfs "$MNT"

    # 4.5 chroot 内清理
    chroot "$MNT" /usr/bin/env -i $envp /bin/bash -c '
        apt-get clean
        rm -rf /var/lib/apt/lists/* /var/lib/apt/lists/partial
        rm -rf /var/cache/apt/archives/*.deb /var/cache/apt/archives/partial/*
        rm -f  /var/log/btmp /var/log/lastlog /var/log/wtmp
        rm -rf /root/.cache /tmp/* /run/adduser
    ' || die "chroot 清理失败"
    rm -f "$MNT/usr/sbin/policy-rc.d"
    rm -rf "$MNT/run/systemd"
    sync

    local umount_try
    for umount_try in $(seq 1 10); do
        for d in "$MNT/dev/pts" "$MNT/dev" "$MNT/proc" "$MNT/sys"; do
            if mountpoint -q "$d" 2>/dev/null; then umount "$d" 2>/dev/null || true; fi
        done
        if umount "$MNT" 2>/dev/null; then break; fi
        sync
        sleep 1
    done
    if mountpoint -q "$MNT" 2>/dev/null; then
        die "无法卸载构建根文件系统 $MNT（可能仍有进程占用）"
    fi
    info "已卸载镜像"

    # --- 5. 收缩文件系统与分区 ---
    # 注意：Ubuntu 22.04 的 e2fsprogs 1.46.5 对含 flex_bg 的 ext4 执行 `resize2fs -M`
    # 会误报 “already N blocks long. Nothing to do!”（估算最小尺寸偏大），导致镜像
    # 一直保持 2 GiB。这里按 ext4 实际已用块数 + 64 MiB 留白显式计算目标块数并强制收缩。
    log "[5/7] e2fsck + 收缩 ext4 + 收缩分区"
    run_fsck "${LOOP}p1"
    local blocks_before free_before bsize used target align
    blocks_before="$(dumpe2fs -h "${LOOP}p1" 2>/dev/null | awk -F: '/^Block count:/{gsub(/ /,"",$2); print $2}')"
    free_before="$(dumpe2fs -h "${LOOP}p1" 2>/dev/null | awk -F: '/^Free blocks:/{gsub(/ /,"",$2); print $2}')"
    bsize="$(dumpe2fs -h "${LOOP}p1" 2>/dev/null | awk -F: '/^Block size:/{gsub(/ /,"",$2); print $2}')"
    [ -n "$blocks_before" ] && [ -n "$free_before" ] && [ -n "$bsize" ] || die "无法读取 ext4 块统计"
    used=$((blocks_before - free_before))
    align=$(( (1024 * 1024) / bsize ))
    [ "$align" -ge 1 ] || align=1
    target=$(( used + (64 * 1024 * 1024) / bsize ))
    target=$(( (target + align - 1) / align * align ))
    if [ "$target" -lt "$blocks_before" ]; then
        if ! resize2fs -f "${LOOP}p1" "$target" >/tmp/firerouter-resize-shrink.log 2>&1; then
            # 64 MiB 留白不足时退到 128 MiB 再试一次
            target=$(( used + (128 * 1024 * 1024) / bsize ))
            target=$(( (target + align - 1) / align * align ))
            resize2fs -f "${LOOP}p1" "$target" >/tmp/firerouter-resize-shrink.log 2>&1 \
                || { cat /tmp/firerouter-resize-shrink.log; die "resize2fs 显式收缩失败 (target=${target} blocks)"; }
        fi
        run_fsck "${LOOP}p1"
    fi
    local blocks
    blocks="$(dumpe2fs -h "${LOOP}p1" 2>/dev/null | awk -F: '/^Block count:/{gsub(/ /,"",$2); print $2}')"
    [ -n "$blocks" ] || die "无法读取 ext4 block 数"
    EXPECT_BLOCKS="$blocks"
    info "收缩后: ${blocks} blocks (原 ${blocks_before}) x ${bsize} B"
    detach_loop

    local pstart end
    pstart="$(parted -s "$WORK_IMG" unit s print | awk '$1=="1"{gsub(/s/,"",$2); print $2}')"
    [ -n "$pstart" ] || die "无法解析分区 1 起始扇区"
    end=$(( pstart + blocks * (bsize / 512) - 1 ))
    local plog2=/tmp/firerouter-parted-shrink.log
    if ! printf 'Yes\n' | parted ---pretend-input-tty "$WORK_IMG" resizepart 1 "${end}s" >"$plog2" 2>&1; then
        cat "$plog2"; die "parted 收缩分区失败"
    fi
    truncate -s $(( (end + 1) * 512 )) "$WORK_IMG"
    info "分区 1: start=${pstart}s end=${end}s；镜像文件 $(stat -c %s "$WORK_IMG") 字节"

    # --- 6. 校验成品 ---
    log "[6/7] 校验成品镜像"
    LOOP="$(losetup -f --show -r "$WORK_IMG")"
    partx -a "$LOOP" >/dev/null 2>&1 || true
    local i; for i in $(seq 1 25); do [ -b "${LOOP}p1" ] && break; sleep 0.2; done
    [ -b "${LOOP}p1" ] || die "只读校验时 loop 分区节点未出现"
    local rc=0
    e2fsck -fn "${LOOP}p1" >/tmp/firerouter-fsck-final.log 2>&1 || rc=$?
    if [ "$rc" -ne 0 ]; then cat /tmp/firerouter-fsck-final.log; die "成品 e2fsck -fn 校验失败 (rc=$rc)"; fi
    local blocks2; blocks2="$(dumpe2fs -h "${LOOP}p1" 2>/dev/null | awk -F: '/^Block count:/{gsub(/ /,"",$2); print $2}')"
    [ "$blocks2" = "$EXPECT_BLOCKS" ] || die "成品 block 数不一致: $blocks2 != $EXPECT_BLOCKS"
    local fsize psize
    fsize="$(stat -c %s "$WORK_IMG")"
    psize=$(( (end + 1) * 512 ))
    [ "$fsize" -eq "$psize" ] || die "镜像文件大小($fsize) 与分区末尾($psize) 不一致"
    detach_loop
    info "e2fsck -fn 干净；${blocks2} blocks；文件大小 ${fsize} 字节"
}

# ---------------------------------------------------------------------------
# 7. 输出到项目 armbian/ 目录并生成 sha256 与 OTA 组件包
# ---------------------------------------------------------------------------
make_artifact_sha() {
    local name="$1"
    ( cd "$OUT_DIR" && sha256sum "$name" > "$name.sha256" )
    awk '{print $1}' "$OUT_DIR/$name.sha256"
}

deliver_image() {
    log "[7/7] 输出成品到 $OUT_DIR/$OUT_NAME"
    mkdir -p "$OUT_DIR"
    local tmp="$OUT_DIR/.${OUT_NAME}.tmp.$$"
    cp "$WORK_IMG" "$tmp" || { rm -f "$tmp"; die "复制成品到输出目录失败"; }
    mv -f "$tmp" "$OUT_DIR/$OUT_NAME"
    ( cd "$OUT_DIR" && sha256sum "$OUT_NAME" > "$OUT_NAME.sha256" )
    local sha md5
    sha="$(awk '{print $1}' "$OUT_DIR/$OUT_NAME.sha256")"
    md5="$(md5sum "$OUT_DIR/$OUT_NAME" | awk '{print $1}')"
    local fsize; fsize="$(stat -c %s "$OUT_DIR/$OUT_NAME")"

    local base="${OUT_NAME%.img}"
    local gz_name="${OUT_NAME}.gz" gz_sha="" gz_size=""
    local rootfs_name="${base}.rootfs.img.gz" rootfs_sha="" rootfs_size=""
    local kernel_name="${base}.kernel.tar.gz" kernel_sha="" kernel_size="" kernel_rel=""
    local boot_name="${base}.boot.img.gz" boot_sha="" boot_size=""

    if [ "${FIREROUTER_SKIP_OTA_GZ:-0}" = "1" ]; then
        warn "FIREROUTER_SKIP_OTA_GZ=1：跳过生成 OTA 升级包（.img.gz 及组件包）"
    else
        # 7.1 整盘镜像 .img.gz（兼容旧全量 OTA）
        log "[7/7] 生成 OTA 整盘升级包 $gz_name（gzip -1，约 1–2 分钟）"
        local gz_tmp="$OUT_DIR/.${gz_name}.tmp.$$"
        if gzip -1 -c "$OUT_DIR/$OUT_NAME" > "$gz_tmp"; then
            mv -f "$gz_tmp" "$OUT_DIR/$gz_name"
            gz_sha="$(make_artifact_sha "$gz_name")"
            gz_size="$(stat -c %s "$OUT_DIR/$gz_name")"
        else
            rm -f "$gz_tmp"
            warn "生成 ${gz_name} 失败（可手动执行 gzip -1 -c ${OUT_NAME} > ${gz_name}）"
        fi

        # 7.2 挂载新镜像 p1（只读）以生成 rootfs / kernel / boot 组件包
        log "[7/7] 生成 OTA 组件包：仅 rootfs / 仅 kernel / 仅 bootloader"
        local art_mnt="/mnt/firerouter-ota-artifacts"
        local manifest_dir="$OUT_DIR/.ota-manifest.$$"
        local loop_ok=0
        mkdir -p "$art_mnt" "$manifest_dir"
        if LOOP="$(losetup -f --show -r "$OUT_DIR/$OUT_NAME")"; then
            partx -a "$LOOP" >/dev/null 2>&1 || true
            local i
            for i in $(seq 1 25); do [ -b "${LOOP}p1" ] && break; sleep 0.2; done
            if [ -b "${LOOP}p1" ] && mount -t ext4 -o ro "${LOOP}p1" "$art_mnt"; then
                loop_ok=1
                # 仅 rootfs：p1 纯 ext4 分区镜像（不含 MBR/U-Boot），initramfs 只写 p1
                local rootfs_tmp="$OUT_DIR/.${rootfs_name}.tmp.$$"
                if dd if="${LOOP}p1" bs=4M status=none | gzip -1 > "$rootfs_tmp" && [ -s "$rootfs_tmp" ]; then
                    mv -f "$rootfs_tmp" "$OUT_DIR/$rootfs_name"
                    rootfs_sha="$(make_artifact_sha "$rootfs_name")"
                    rootfs_size="$(stat -c %s "$OUT_DIR/$rootfs_name")"
                else
                    rm -f "$rootfs_tmp"
                    warn "生成 ${rootfs_name} 失败"
                fi

                # 仅 kernel：manifest.json + /boot 内核/DTB/initrd + /lib/modules/<kver>
                local vmlinuz
                vmlinuz="$(ls -1 "$art_mnt"/boot/vmlinuz-* 2>/dev/null | head -1 || true)"
                if [ -n "$vmlinuz" ]; then
                    kernel_rel="$(basename "$vmlinuz")"
                    kernel_rel="${kernel_rel#vmlinuz-}"
                fi
                if [ -n "$kernel_rel" ] && [ -f "$art_mnt/boot/vmlinuz-$kernel_rel" ] && \
                   [ -f "$art_mnt/boot/uInitrd-$kernel_rel" ] && \
                   [ -f "$art_mnt/boot/initrd.img-$kernel_rel" ] && \
                   [ -d "$art_mnt/boot/dtb-$kernel_rel" ] && \
                   [ -d "$art_mnt/lib/modules/$kernel_rel" ]; then
                    printf '{\n  "format": 1,\n  "kind": "kernel",\n  "board": "$BOARD_ID",\n  "kernel_release": "%s"\n}\n' "$kernel_rel" > "$manifest_dir/manifest.json"
                    local kernel_tmp="$OUT_DIR/.${kernel_name}.tmp.$$"
                    if (
                        tar -cf - -C "$manifest_dir" manifest.json \
                            -C "$art_mnt" \
                            "boot/vmlinuz-$kernel_rel" "boot/zImage" \
                            "boot/uInitrd-$kernel_rel" "boot/uInitrd" \
                            "boot/initrd.img-$kernel_rel" \
                            "boot/dtb-$kernel_rel" "boot/dtb" \
                            "boot/System.map-$kernel_rel" "boot/config-$kernel_rel" \
                            "lib/modules/$kernel_rel" 2>/dev/null
                    ) | gzip -1 > "$kernel_tmp" && [ -s "$kernel_tmp" ]; then
                        mv -f "$kernel_tmp" "$OUT_DIR/$kernel_name"
                        kernel_sha="$(make_artifact_sha "$kernel_name")"
                        kernel_size="$(stat -c %s "$OUT_DIR/$kernel_name")"
                    else
                        rm -f "$kernel_tmp"
                        warn "生成 ${kernel_name} 失败"
                    fi
                else
                    warn "发现内核版本 ${kernel_rel:-<none>} 但 /boot 或 /lib/modules 文件不完整，跳过 ${kernel_name}"
                fi

                umount "$art_mnt" || warn "卸载 $art_mnt 失败"
                rmdir "$art_mnt" 2>/dev/null || true
            else
                warn "挂载新镜像 p1 失败，跳过 rootfs/kernel 组件包"
            fi
            detach_loop
        else
            warn "无法以只读 loop 打开成品镜像，跳过 rootfs/kernel 组件包"
        fi
        rm -rf "$manifest_dir"

        # 7.3 仅 bootloader：按 board profile/image.env 提供的 raw 扇区范围生成（0 表示跳过）
        if [ "$OTA_BOOT_COUNT_SECTORS" -gt 0 ]; then
            local boot_tmp="$OUT_DIR/.${boot_name}.tmp.$$"
            if dd if="$OUT_DIR/$OUT_NAME" bs=512 skip="$OTA_BOOT_SKIP_SECTORS" count="$OTA_BOOT_COUNT_SECTORS" status=none | gzip -1 > "$boot_tmp" && [ -s "$boot_tmp" ]; then
                mv -f "$boot_tmp" "$OUT_DIR/$boot_name"
                boot_sha="$(make_artifact_sha "$boot_name")"
                boot_size="$(stat -c %s "$OUT_DIR/$boot_name")"
            else
                rm -f "$boot_tmp"
                warn "生成 ${boot_name} 失败"
            fi
        else
            warn "board $BOARD_ID 未配置 OTA_BOOT_COUNT_SECTORS，跳过仅 bootloader 组件包"
        fi
    fi

    echo
    echo "=================================================================="
    echo " FireRouter Armbian 烧录镜像构建完成 (board=$BOARD_ID)"
    echo "------------------------------------------------------------------"
    echo " 镜像    : $OUT_DIR/$OUT_NAME"
    echo " sha256  : $OUT_DIR/$OUT_NAME.sha256"
    echo " 大小    : $fsize 字节 ($(awk -v s="$fsize" 'BEGIN{printf "%.2f GiB", s/1073741824}'))"
    echo " md5     : $md5"
    echo " sha256  : $sha"
    echo " DTB     : $DTB_MD5 ($DTB_SIZE 字节)"
    echo " 内核    : $KERNEL_RELEASE (基线 $(basename "$BASE_IMG"))"
    echo " 软件包  : ${PACKAGES[*]}"
    echo " 应用    : firerouter panel + firerouterIoT + relayd（已预装并设为开机自启）"
    echo " OTA     : initramfs 多模式升级钩子 + /ota 页面（整盘/仅 rootfs/仅 kernel/仅 bootloader）"
    if [ -n "$gz_sha" ]; then
        echo " 整盘包  : $OUT_DIR/$gz_name ($gz_size 字节, sha256 $gz_sha)"
    fi
    if [ -n "$rootfs_sha" ]; then
        echo " rootfs  : $OUT_DIR/$rootfs_name ($rootfs_size 字节, sha256 $rootfs_sha)"
    fi
    if [ -n "$kernel_sha" ]; then
        echo " kernel  : $OUT_DIR/$kernel_name ($kernel_size 字节, kernel_release=$kernel_rel, sha256 $kernel_sha)"
    fi
    if [ -n "$boot_sha" ]; then
        echo " boot    : $OUT_DIR/$boot_name ($boot_size 字节, sha256 $boot_sha)"
    fi
    echo "------------------------------------------------------------------"
    echo " 下一步  : bash build/flash-final.sh 刷入 eMMC 后，必须【断电冷启动】！"
    echo "           切勿 telinit 6 / reboot / poweroff（旧 ext4 会回写旧超级块覆盖新镜像）"
    echo "=================================================================="
}

check_prereqs
ensure_armbian_repo
resolve_base_image
apply_dts_and_build_dtb
compose_image
deliver_image