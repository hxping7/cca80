#!/bin/bash
set -e
ARMBIAN_DIR="${ARMBIAN_DIR:-${HOME:-/root}/.cache/cca80/armbian-build}"
cd "$ARMBIAN_DIR"
sed -i 's/^KERNEL_TARGET="current,edge"/KERNEL_TARGET="legacy,current,edge"/' config/boards/cubieboard4.csc
grep -n '^KERNEL_TARGET' config/boards/cubieboard4.csc
unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY all_proxy ALL_PROXY no_proxy NO_PROXY
export KERNEL_GIT=shallow EXTRAWIFI=no MAINLINE_MIRROR=tuna UBOOT_MIRROR=gitee DOWNLOAD_MIRROR=china GHCR_MIRROR=nju
exec ./compile.sh BOARD=cubieboard4 BRANCH=legacy RELEASE=trixie BUILD_MINIMAL=yes BUILD_DESKTOP=no KERNEL_CONFIGURE=no SHARE_LOG=no