#!/bin/bash
# boards/cubieboard4/hook.sh — Cubieboard4 (全志 A80) 板级构建钩子。
# 通用平台（build/build-image.sh / build/bake-apps.sh）在对应阶段 source 本文件并按需调用：
#   board_apply_kernel_patch <worktree>   可选：应用板级内核补丁
#   board_apply_dts_patch <dts>           可选：应用板级 DTS 补丁
#   board_post_bake <mnt> <board_id>      可选：预装应用后的板级清理/校验
# 其他板子在自己的 boards/<id>/hook.sh 中实现同名函数即可，不需要修改平台脚本。

board_apply_kernel_patch() {
    local worktree="$1" p base
    local rel
    # 已包含补丁：sunxi_mbus 中不再有 display 节点，且 HDMI 驱动匹配与 DTS 节点存在。
    if ! grep -qE 'allwinner,sun9i-a80-display-(engine|backend)' "$worktree/drivers/soc/sunxi/sunxi_mbus.c" && \
       grep -q 'allwinner,sun9i-a80-dw-hdmi' "$worktree/drivers/gpu/drm/sun4i/sun8i_dw_hdmi.c" && \
       grep -q 'hdmi@3d00000' "$worktree/arch/arm/boot/dts/allwinner/sun9i-a80.dtsi"; then
        return 0
    fi
    [ -f "$KERNEL_PATCH" ] || { echo "[hook:cubieboard4][ERROR] 找不到内核补丁: $KERNEL_PATCH" >&2; return 1; }
    for rel in \
        drivers/soc/sunxi/sunxi_mbus.c \
        drivers/gpu/drm/sun4i/sun8i_dw_hdmi.c \
        arch/arm/boot/dts/allwinner/sun9i-a80.dtsi; do
        p="$worktree/$rel"
        [ -f "$p" ] || { echo "[hook:cubieboard4][ERROR] 找不到内核源码文件: $p" >&2; return 1; }
        base="$p.orig-firerouter"
        [ -f "$base" ] || cp -a "$p" "$base"
        cp -a "$base" "$p"
    done
    patch --batch --forward -p1 -d "$worktree" < "$KERNEL_PATCH" || return 1
    if grep -qE 'allwinner,sun9i-a80-display-(engine|backend)' "$worktree/drivers/soc/sunxi/sunxi_mbus.c"; then
        echo "[hook:cubieboard4][ERROR] 内核补丁未移除 A80 display-engine/backend 的 MBUS 偏移" >&2
        return 1
    fi
    grep -q 'allwinner,sun9i-a80-dw-hdmi' "$worktree/drivers/gpu/drm/sun4i/sun8i_dw_hdmi.c" || {
        echo "[hook:cubieboard4][ERROR] 内核补丁未加入 sun9i-a80-dw-hdmi 驱动匹配" >&2
        return 1
    }
    grep -q 'hdmi@3d00000' "$worktree/arch/arm/boot/dts/allwinner/sun9i-a80.dtsi" || {
        echo "[hook:cubieboard4][ERROR] 内核补丁未加入 A80 HDMI 节点" >&2
        return 1
    }
    return 0
}

board_apply_dts_patch() {
    local dts="$1"
    # 已打补丁：USB/蓝牙/HDMI 节点都存在时跳过。
    if grep -q 'uart2_pg_pins' "$dts" && grep -q 'hdmi-connector' "$dts" && grep -q 'hdmi_out_con' "$dts"; then
        return 0
    fi
    [ -f "$PATCH_FILE" ] || { echo "[hook:cubieboard4][ERROR] 找不到 DTS 补丁: $PATCH_FILE" >&2; return 1; }
    [ -f "$dts.orig-armbian" ] || cp -a "$dts" "$dts.orig-armbian"
    cp -a "$dts.orig-armbian" "$dts"
    patch --batch --forward -p0 -d "$(dirname "$dts")" < "$PATCH_FILE" || return 1
}

board_post_bake() {
    local mnt="$1"
    # 内核补丁已把 A80 display-engine/backend 从 sunxi_mbus 列表移除并启用 HDMI；
    # 旧镜像遗留的 VGA bridge 模块黑名单文件需要清理，避免继续屏蔽 simple-bridge。
    rm -f "$mnt/etc/modprobe.d/blacklist-cca80-vga.conf"
    [ ! -e "$mnt/etc/modprobe.d/blacklist-cca80-vga.conf" ] || {
        echo "[hook:cubieboard4][ERROR] 旧 VGA 黑名单文件未能清理" >&2
        return 1
    }
}
