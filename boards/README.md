# FireRouter 多板 Board Profile

FireRouter 平台应用（panel / firerouterIoT / relayd / OTA initramfs）与安装脚本不再硬编码 CC-A80；
一块新板子只需要新增 `boards/<id>/` 三个文件（`hook.sh` 可选），无需改平台代码：

```
boards/<id>/
├── profile.json   # 板型标识、架构、功能开关、网络模型、OTA 产物路径（面板/网关编译期注入 + 镜像装配读取）
├── image.env      # Armbian 基线、内核/DTS/DTB、交叉工具链、qemu、OTA boot 扇区、输出镜像名
└── hook.sh        # 可选：board_apply_kernel_patch / board_apply_dts_patch / board_post_bake
```

## profile.json

关键字段（示例见 `boards/cubieboard4/profile.json`）：

- `id`：必须与目录名和 `--board` 完全一致（`build-image.sh` 会校验）。
- `display_name`：展示名。
- `arch`：`armv7` / `arm64` / `amd64`。构建脚本按此映射 `GOARCH`（`armv7` 为 `GOARCH=arm GOARM=7`）。
- `features`：`wifi` / `bluetooth` / `relayd` / `audio` / `hardware_keys`；`relayd=false` 时镜像构建不要求 relayd
  二进制，也不安装 hostapd/dnsmasq/relayd 相关 systemd 单元与 netplan。
- `network`：`mode`、`netplan_file`、`uplink`、`wifi_interface`、`wifi{sta,ap,ap_sta_concurrent,ap_ssid/ap_channel...}`、
  `ethernet_ports`、`lan{bridge,dummy,bridge_mac,uplink_promisc}`、`management{interface,label,default_cidr}`、
  `routing{tables,metrics}`、`first_boot_dhcp`。
- `ota.transport` / `ota.boot_artifact`：initramfs OTA 写入的 boot 产物路径（如 `/boot/uInitrd`）。

构建时 `panel/scripts/build.ps1 -Board <id>` 与 `iot-gateway/scripts/build.ps1 -Board <id>` 会把整份
`profile.json` Base64 后通过 ldflags 注入：
- panel：`firerouter-panel/internal/deviceprofile.BuildProfileB64`
- iot：`firerouter-iot/internal/boardprofile.BuildProfileB64`

运行时仍优先读取 `/etc/firerouter/device.json` / `FIREROUTER_DEVICE_PROFILE`（旧 `CCA80_DEVICE_PROFILE` 只读兼容），
未配置时回退编译期注入的 profile，最后回退内置默认（cubieboard4）。

## image.env

由 `build/build-image.sh --board <id>` 读取；`cubieboard4/image.env` 是完整示例。常用字段：

- Armbian：`ARMBIAN_BOARD` / `ARMBIAN_BRANCH` / `ARMBIAN_RELEASE`、`BASE_GLOB`（或 `ARMBIAN_BASE_GLOB`）基线镜像 glob。
- 内核/DTS：`KERNEL_ARCH`、`KERNEL_CROSS_COMPILE`、`KERNEL_LOCALVERSION`、`KERNEL_WORKTREE_GLOB`、
  `KERNEL_BUILD_TARGET`、`KERNEL_IMAGE_REL`、`DTS_REL`、`DTB_REL`、`DTB_NAME`、`DTB_MAKE_TARGET`、`DTS_PATCH`、`KERNEL_PATCH`。
- 交叉/qemu：`QEMU_ARCH`、`QEMU_BINARY`、`CROSS_PACKAGE`、`QEMU_PACKAGE`。
- OTA：`OTA_BOOT_SKIP_SECTORS`、`OTA_BOOT_COUNT_SECTORS`（0 表示不生成 bootloader 组件包）。
- 输出：`OUTPUT_IMAGE_NAME`。

## hook.sh

按需定义同名函数（只调用存在的函数）：

- `board_apply_kernel_patch <worktree>`
- `board_apply_dts_patch <dts>`
- `board_post_bake <mnt> <board_id>`

## 构建命令

```powershell
# 应用（ARM 二进制 + 编译期 profile 注入；默认 cubieboard4）
powershell -File panel\scripts\build.ps1 -Board <id> -Version 1.0.2
pwsh -File iot-gateway\scripts\build.ps1 -Board <id>

# 镜像（WSL root；可用 FIREROUTER_BUILD_CACHE 指定 Armbian 缓存目录）
bash build/build-image.sh --board <id>
```

镜像内运行时统一使用 `firerouter-*` 命名空间（用户/路径/二进制/单元/`FIREROUTER_*` 环境变量）。
旧 CC-A80 板升级时由 `firerouter-panel-helper migrate-legacy` / `firerouter-legacy-migrate.service`
无损迁移旧 `cca80-*` 配置与数据；协议兼容名（MQTT `cca80/<device>/...` 主题、设备 style `cca80`、
`CCA80_*` 环境变量只读回退）保留。
