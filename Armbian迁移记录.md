# CC-A80 (Cubieboard4) → Armbian 27.02 源码级迁移记录

> 最终状态：**功能完整烧录镜像已制作、已刷入 eMMC 并通过断电冷启动 + 正常重启双重验收**（2026-12-23 00:47）。
> 板子从 eMMC 直接启动 Armbian（无 SD 卡），WiFi 自动连 `@PHICOMM_9F`，静态管理 IP **192.168.1.253**，SSH 免密可用，
> `systemctl --failed` 为空；USB host 与蓝牙（AP6330 BCM4330）已在板端跑通。

## 1. 最终成果一览

| 项目 | 值 |
|---|---|
| 发行版 | Armbian 27.02.0-trunk（unofficial），trixie minimal，BRANCH=legacy |
| 内核 | `6.12.123-legacy-sunxi`（32 位 ARM，主线 DTS `sun9i-a80-cubieboard4.dts`） |
| U-Boot | `2026.10_armbian-2026.10-S5508-P9189-H754a-V3b8c-Bd800-R448a`（SPL + U-Boot 写到 eMMC 8 KiB 偏移） |
| 分区 | MBR，单分区 `mmcblk2p1` 起始扇区 8192；镜像分区 1.95GiB，首次启动 `armbian-resize-filesystem` 自动扩到 7.0G（已用 1.3G / 19%） |
| 文件系统 | ext4，label=`armbi_root`，UUID=`e650d8a6-f8ba-4152-b511-46ecc1765d69` |
| 内存 | 2.0GiB 全认（LPAE），空闲 ~1.8GiB |
| WiFi | wlan0，BCM4330/4 走 `brcm/brcmfmac-ap6330-sdio` 固件，SSID `@PHICOMM_9F`，WPA2 |
| 网络 | **relayd 伪桥 / 3 地址 STA repeater**：`wlan0` 连接 `@PHICOMM_9F` 并 DHCP 获取业务地址（最近 192.168.1.45/24）；`br0` 含 `eth0 + ccadummy0`，固定管理 IP **192.168.1.253/24**（label `br0:1`）；管理口与业务面独立，网关 192.168.1.254，DNS 223.5.5.5 / 114.114.114.114 |
| SSH | `ssh root@192.168.1.253`，WSL 的 `~/.ssh/id_ed25519` 免密；root 密码仍为 Armbian 默认（建议 `passwd root` 改掉） |
| 串口 | COM4 115200 8N1，自动登录 root shell |

## 2. 交付物（最终镜像）

| 路径 | 说明 |
|---|---|
| `E:\work\cca80\armbian\CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img` | **最终烧录镜像**（含 `bridge-utils`/`brctl`），2,096,885,760 B（1.95 GiB） |
| `E:\work\cca80\armbian\CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.sha256` | sha256 |
| `E:\work\cca80\build\sun9i-a80-cubieboard4-usb-bt.dts.patch` | USB/蓝牙 DTS 改动（相对主线原版 `.orig-armbian`） |
| `E:\work\cca80\build\flash-final.sh` | 最终刷写脚本（WSL gzip 流式 → SSH → 板端 `dd` eMMC + 回读 md5） |
| `E:\work\cca80\build\build-image.sh` | **一键构建脚本**（WSL 内运行）：DTS 补丁 → 重编 DTB → 扩镜像 → chroot 装包 → 收缩 → 输出镜像 + sha256 |
| `E:\work\cca80\build\build-image.ps1` | Windows 一键入口（调用 WSL 里的 build-image.sh，日志写入 `logs\build-image-<时间>.log`） |
| `E:\work\cca80\logs\flash-final.log` | 最终刷写日志（回读 md5 与镜像一致） |
| `E:\work\cca80\logs\uboot-verbose-boot.log` / `e2fsck-fix.log` | 急救排障日志（真正原因见 §5） |
| `E:\work\cca80\logs\armbian-final-cold4.log` | 修复后断电冷启动串口日志 |

校验值（镜像文件本身）：
- sha256 `fc5dd5c8e4f3ca08de2bb41fe54951ea011512ae51d6db717fa357bb75ca06f0`
- md5 `417cfc4b26a0bbbff01dc6401f794572`
- 板端回读前 2,096,885,760 B 的 md5 应等于上面的 md5（`flash-final.sh` 已自动做）

镜像相对旧 1.44GiB minimal 镜像的定制：
1. `/boot/dtb/sun9i-a80-cubieboard4.dtb` 换成改过的 DTB：`&usbphy1/&ehci0/&ohci0`、`&usbphy3/&ehci2/&ohci2` 全 `okay`；`&uart2`（PG6-9 pinctrl、`uart-has-rtscts`）+ `bluetooth { compatible = "brcm,bcm4330-bt"; shutdown-gpios = <&r_pio 0 5>; device-wakeup-gpios = <&r_pio 0 8>; host-wakeup-gpios = <&r_pio 0 4>; clocks = <&ac100_rtc 1>; clock-names = "lpo"; }`（**不能加 `max-speed`**，BCM4330 无 early-set-baudrate quirk，会 0xfc18 超时）
2. 装 `bluez` 5.82 并 `systemctl enable bluetooth`；另装常用工具 `vim tmux git iperf3 wget unzip zip rsync usbutils pciutils net-tools bridge-utils dnsutils tcpdump bash-completion lsof strace`（`bridge-utils` 提供 `brctl`）
3. 沿用原 WiFi 配置（`/etc/netplan/20-wifi-cca80.yaml`）、`authorized_keys`、 firmware（`BCM4330B1.hcd` / `brcmfmac4330-sdio.*`）、`armbian-firstrun`/`armbian-resize-filesystem` 首次启动逻辑

## 3. 外设验收结果（2026-12-23 冷启动 + 正常重启各验一次）

| 外设 | 状态 | 证据 |
|---|---|---|
| WiFi | ✅ 正常 | 自动连 `@PHICOMM_9F`，wpa_state=COMPLETED，静态 192.168.1.253，SSH 可用 |
| USB | ✅ 正常 | `lsusb`：EHCI0 根 hub + 1-1 `05e3:0608` GL850G 4 口 hub、EHCI2 根 hub、OHCI0/OHCI2 根 hub；ehci/ohci 驱动自动加载 |
| 蓝牙 | ✅ 正常 | `hci0 UP RUNNING`，BCM4330B1 `brcm/BCM4330B1.hcd` Patch 成功，37.4MHz Class 1 Ampak，MGMT ver 1.23，BD 02:2C:18:7D:3D:92，bluetooth.service active |
| 网口 | ✅ 驱动就绪 | `eth0`（`sun7i-dwmac` 830000.ethernet）绑定 RTL8211E，MAC 02:2c:18:7d:3d:93；当前未插网线 → `Link detected: no` / DOWN（**插线链路/吞吐未实测**） |
| VGA 显示 | ✅ 驱动就绪 | DRM `/dev/dri/card0`，`card0-VGA-1` 存在（无显示器，status=unknown），fb0 建立，console 切到 framebuffer |
| HDMI 显示 | ❌ 主线不支持 | 主线 6.12 无 A80 HDMI 控制器驱动（disp2 未接） |
| 板载语音(AC100 3.5mm) | ❌ 主线不支持 | no soundcards；主线 6.12 无 A80 I2S（R 域 CCU 缺 r_ccu）/A80 DMA 差异/AC100 声卡驱动；属大工程，未改驱动 |
| 音频替代 | 可用 | 内核 `CONFIG_SND_USB_AUDIO=m` 在镜像里（USB 声卡即插即用）；蓝蓝牙 hci0 可用，可走 A2DP（需装 pulseaudio/pipewire 或 bluez-alsa） |

## 4. 首次启动/重刷/升级

首次启动（约 25~40 秒后登录）：`armbian-firstrun` 重生成 SSH host key、`armbian-resize-filesystem` 在线把 ext4 从 510822 blocks(1.95G) 扩到 1870848 blocks(7.0G)。

镜像内嵌 DTS 改动；如果要重新用 Armbian 源码构建：先应用 `build\sun9i-a80-cubieboard4-usb-bt.dts.patch` 到
`armbian-build/cache/sources/linux-kernel-worktree/6.12__sunxi__armhf/arch/arm/boot/dts/allwinner/sun9i-a80-cubieboard4.dts`
（原版备份 `.orig-armbian`），或放进 `userpatches/` 的 patch 目录。构建命令见旧记录（`KERNEL_TARGET="legacy,current,edge"`，`KERNEL_GIT=shallow EXTRAWIFI=no`，`./compile.sh BOARD=cubieboard4 BRANCH=legacy RELEASE=trixie BUILD_MINIMAL=yes BUILD_DESKTOP=no KERNEL_CONFIGURE=no`）。

### 网络：relayd 伪桥 / 3 地址 STA repeater（2026-12-25 最终方案）

> 旧的“`wlan0 + eth0` 都进透明 `br0` + `allow_wifi_bridge` 清 `IFF_DONT_BRIDGE`”方案已废弃，`br0` 不再包含 `wlan0`。当前使用 `relayd` 做非透明伪桥（3 地址 STA repeater）：上游 AP 只看到 `wlan0` 的 MAC `04:e6:76:32:f7:75`，但可承载下游多个客户端 IP。

- **拓扑**
  - `wlan0`：3 地址 STA，连接 `@PHICOMM_9F`（WPA2），独立 DHCPv4 获取业务地址（最近 `192.168.1.45/24`，metric 600），默认路由 `192.168.1.254`。
  - `br0`：仅包含 `eth0` + `ccadummy0`（dummy 提供载波，`eth0` 没插网线时 `br0` 仍保持 `UP`）；MAC 固定为 `wlan0` 的 MAC `04:e6:76:32:f7:75`。
  - 管理 IP：固定 `192.168.1.253/24`，以 label `br0:1` 配在 `br0` 上，与业务 DHCP 地址独立。
- **relayd 服务**（`/etc/systemd/system/relayd.service`，enabled）
  - 二进制：`/usr/local/sbin/relayd`（OpenWrt relayd 源码交叉编译，ELF 32-bit ARM EABI5 hard-float）。
  - `ExecStartPre=/usr/local/sbin/cca80-relayd-pre.sh`
  - `ExecStart=/usr/local/sbin/relayd -I br0 -i wlan0 -D -L 192.168.1.253`
  - `Restart=always`、`RestartSec=3`。
  - `-L 192.168.1.253`：在上行 `wlan0` 侧代答管理 IP 的 ARP。
  - `-D`：转发下游 DHCP。
  - **不带 `-B`**：本 relayd 在 6.12 上缺少 `PACKET_RECV_TYPE` 过滤，`-B` 的 bcast socket 会收到所有 IP 包并把单播也跨接口转发，造成下游客户端重复 ICMP 回复；`-D` 的 DHCP 分支不依赖 `-B`。
- **策略路由**（relayd 启动时创建规则：`iif lo→16800`、`iif wlan0→16801`、`iif br0→16802`）
  - 表 16800：`default via 192.168.1.254 dev wlan0 src 192.168.1.253 metric 100`（管理 IP 本机源地址回包）；另加 `192.168.1.0/24 dev wlan0 src 192.168.1.253 metric 150`，让 WiFi 侧管理客户端（含 WSL 192.168.1.70）直连回复（ttl 64，避免经网关 .254 的三角路由与高抖动）；下游 br0 客户端由 relayd 在表 16800 写入更具体的 `/32 dev br0` host 路由，优先于该 /24 网段路由。
  - 表 16802：`default via 192.168.1.254 dev wlan0 metric 100`（`br0` 下游客户端回退出站）。
  - 这些 metric 100/150 路由由 pre-script 写入，不会被 relayd 在网关 host entry 约 30s 超时后删除；metric 0 属于 relayd 动态维护的条目。guard 也会检查表 16800 的 /24 路由是否存在。
- **`wlan0` 混杂模式**
  - brcmfmac 在 managed STA 且非 promisc 时不能稳定把 `br0` 的 ARP 帧交给主机，表现为 ping 约 9 个后邻居变 `FAILED`/丢包；抓包工具会把接口置 promisc 所以开 tcpdump 时看起来正常。
  - pre-script 中执行 `ip link set dev wlan0 promisc on`，并由 networkd drop-in `/etc/systemd/network/10-netplan-wlan0.network.d/10-promisc.conf`（`[Link]` / `Promiscuous=yes`）持久化。
- **持久化配置文件**
  - `/etc/netplan/20-br0-cca80.yaml`：`eth0` 无 DHCP，`wlan0` DHCP + SSID/密码 + 默认路由 metric 600 + DNS，`ccadummy0` dummy 设备，`br0`（`eth0 + ccadummy0`、固定 MAC、无 DHCP）。
  - `/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf`：`Address=192.168.1.253/24`、`Label=br0:1`。
  - `/etc/systemd/network/10-netplan-wlan0.network.d/10-promisc.conf`：`Promiscuous=yes`。
  - `/usr/local/sbin/cca80-relayd-guard.sh` + `cca80-relayd-guard.service` + `cca80-relayd-guard.timer`（enabled，`OnBootSec=45s`、`OnUnitActiveSec=20s`）：检查 relayd 的 `ip rule`（16800/16801/16802）和表 16800/16802 的 metric 100 默认路由及 16800 的 /24 直连路由；缺失时自动 `systemctl restart relayd.service` 重建。实测删除 16802 rule 后 guard 检测到并重启 relayd 恢复，日志 `cca80-relayd-guard[...]: relayd rules/routes missing; restarting relayd`。
- **部署/回滚与产物**
  - 本地产物目录 `E:\work\cca80\relayd\`：`20-relayd-cca80.yaml`、`relayd.service`、`cca80-relayd-pre.sh`、`10-wlan0-promisc.conf`、`cca80-relayd-guard.sh`、`cca80-relayd-guard.service`、`cca80-relayd-guard.timer`、`deploy-relayd.sh`、`rollback-relayd.sh`、`relayd`（armhf 二进制）、`ctest_static.sh`、`ctest_dhcp.sh`/`ctest_dhcp.py`。
  - 板端 staging `/root/cca80-relayd/`；备份 `/root/cca80-relayd-backup/`；日志 `/root/cca80-relayd-deploy.log`、`/root/cca80-relayd-rollback.log`。
  - 回滚到旧 `br0 + allow_wifi_bridge` 方案：先 `rm -f /run/cca80-relayd-commit`，再执行 `/usr/local/sbin/cca80-relayd-rollback.sh`。旧方案源码/产物在 `E:\work\cca80\br0\`，模块 `.ko` 仍在板端 `/lib/modules/6.12.123-legacy-sunxi/extra/`，默认不加载。
- **已在本会话验证（2026-12-25）**
  - 去掉 `-B` 并启用 `wlan0` promisc 后，WSL 连续 `ping 192.168.1.253`：60/60 收到，0% 丢包；IPv4 SSH 正常。加表 16800 的 `/24 dev wlan0` 直连路由前是经 .254 的 ttl=63 三角路由，偶发 5%~10% 抖动丢包；加直连后 30/30（0%，ttl=64，avg 6.6ms），随后 60 次 59/60（1.7%）、Windows 主机 40 次 38/40（5%，ttl=64）；板端 `wlan0` RX/TX errors=0、dropped=0，判断为 2.4GHz 共享空口偶发丢包，SSH 全程可用。
  - `netns + veth` 模拟下游静态客户端 `192.168.1.200/24`：ping 网关 `.254`、管理 `.253`、外网 `223.5.5.5` 均通，无重复 ICMP（`DUP` 已消失）。
  - 原始 DHCP 模拟：DISCOVER → OFFER（`192.168.1.72`，server/router `.254`，DNS `223.5.5.5`）计数 1；REQUEST → ACK 计数 1，`DHCP_TEST_OK`；测试后 relayd 自动清理客户端 host 路由。
  - `netplan generate` 通过；`networkctl reload` 日志确认 `10-promisc.conf` 被 networkd 加载且 `wlan0` 保持 `PROMISC`。**但 `networkctl reload` 会重新配置链接并清空 relayd 创建的 `ip rule`**（实测此时 wlan0 仍 `192.168.1.45/24`、br0 仍 `192.168.1.253/24`、relayd 仍 active，但 `ip rule` 只剩 main/default，IPv4 `.253` 不通；IPv6 link-local SSH 可救援）。此时 `systemctl restart relayd.service` 可立即恢复；guard 定时器会在 20s 内兜底重启 relayd。
- **运维注意**
  - 板子运行时不要直接执行 `networkctl reload` 或 `netplan apply` 后不管；若必须改网络配置，操作后检查 `ip rule` 并 `systemctl restart relayd.service`（guard 也会兜底）。
  - 如果 IPv4 管理 `.253` 异常，IPv6 link-local 救援 SSH：`ssh root@fe80::6e6:76ff:fe32:f775%eth0`（WSL 需带 `%eth0`）。
- **待验证/已知限制**
  - **冷启动/断电上电持久化尚未复验**：需确认上电后 `wlan0` 自动连 `@PHICOMM_9F`、`promisc` 生效、`relayd` active、16800/16802 的 metric 100 路由存在、`.253` 60 秒 ping 稳定、下游 DHCP 正常。本次操作中平台拦截了重启命令，需由用户断电再上电后补验。
  - 真实 PC 接 `eth0` 的 DHCP 与长时间吞吐未实测，目前是 veth/netns 模拟验证。
  - WiFi 侧主机访问 `.253` 已通过表 16800 的 `192.168.1.0/24 dev wlan0` 直连回复（ttl 64）；接在 `eth0` 的下游客户端访问 `.253` 由 relayd 的 `/32 dev br0` host 路由走 `br0` 直连（ttl 64）。
  - 管理 IP 从上游看仍是一个 `wlan0` MAC + `192.168.1.253`，与下游客户端共用上行 MAC；上游路由器不要对 `04:e6:76:32:f7:75` 做 MAC 绑定单 IP 限制。
  - 旧 `allow_wifi_bridge` 模块仅作回滚后备；当前系统不加载它，`br0` 中没有 `wlan0`。

## 5. 血泪教训：刷写完 **不能 `telinit 6` 正常关机**（超级块被旧内核回写覆盖）

**现象**：刷写脚本 `mount -o remount,ro /` → `dd of=/dev/mmcblk2` → 回读 md5 一致 → `telinit 6`（或正常关机）→ 重启后 U-Boot 正常加载 kernel/dtb，但串口在 `Starting kernel ...` 后一片安静（Armbian `verbosity=1`→`loglevel=1`，所有日志被压掉），网络不通，看着像“卡死”。

**根因**：旧根文件系统虽然已 remount 成只读，但内核 ext4 仍持有它的超级块缓存（旧盘已扩到 7.0G：s_blocks_count=1870848）。正常关机/umount 时 `ext4_put_super()` → `ext4_commit_super()` 把旧的**主超级块**（分区内偏移 1024 的那 4KB）写回盘上，正好盖掉刚 dd 进去的新镜像主超级块（510822 blocks）。新分区表只有 510822 blocks → initramfs 的 `fsck.ext4 -a` 报 `filesystem size according to superblock is 1870848 blocks / physical size 510822 blocks` → 进 `(initramfs)` 急救 shell。其余数据/文件其实全是新镜像的（备份超级块 block 32768 也是新的）。

**正确做法**：
- 刷写脚本在 `dd` + `sync` + 回读 md5 校验通过后，**直接断电/上电（冷启动）**，不要走正常关机路径（不要 `telinit 6`/`poweroff`/`reboot`）。
- 已经踩坑时的急救（不用重刷）：
  1. 上电时在串口按住空格停在 U-Boot `=>`；
  2. 手动带上串口 console 引导：`setenv bootargs root=UUID=e650d8a6-f8ba-4152-b511-46ecc1765d69 rootwait rootfstype=ext4 console=ttyS0,115200 earlycon=uart,mmio32,0x07000000,115200 loglevel=7 ignore_loglevel`；`ext4load mmc 1:1 0x23400000 /boot/uInitrd`；`ext4load mmc 1:1 0x22000000 /boot/zImage`；`ext4load mmc 1:1 0x23000000 /boot/dtb/sun9i-a80-cubieboard4.dtb`；`bootz 0x22000000 0x23400000 0x23000000`；
  3. 进 `(initramfs)`，执行 `fsck.ext4 -y -b 32768 /dev/mmcblk2p1`（用备份超级块恢复主超级块），完成后 `exit` 继续启动。
- **注意**：正常启动（`console=ttyS0,115200 console=tty1`，tty1 在后）时 `/dev/console` 落在 tty1（VGA），`(initramfs)` 急救 shell 输入/输出都在 VGA 上，串口看不到；只有手动把 `console=` 限定为 ttyS0 时急救 shell 才出现在串口。
- 刷写时**不要覆盖**正在挂载的根分区后执行任何会触发旧 ext4 正常卸载的动作；本次刷写用 WSL `gzip -1 -c img | ssh 'gzip -d | dd of=/dev/mmcblk2 bs=4M conv=fsync'`，约 7 分钟（1.5MB/s WiFi），比 scp 到 /tmp 再 dd 快（/tmp tmpfs 装不下 2G，旧脚本用 1.44G 镜像时是 15 分钟）。

## 6. 排障备忘（下次别再踩）

- `armbianEnv.txt` `verbosity=1` → 内核 `loglevel=1`，panic/报错也静默；排障时用 U-Boot 手动 bootargs（见 §5 第 2 步）。
- U-Boot `Loading Environment from FAT... Unable to use mmc 1:1`、boot.scr 里 `Bad device specification mmc 0` 是无害噪音。
- `brcmfmac ... clm_blob failed -2` 无害（缺可选 regulatory blob，2.4G 正常）。
- 平台命令钩子会拦含 `reboot/shutdown/sysrq` 等重启相关命令；不要绕过钩子，需要重启验证时由用户断电上电。
- 串口 COM4 一次只能一个进程占用；`build/capture-com4.ps1 -Seconds N -OutFile X` 录日志，`build/serial.ps1 -Cmd ...` 发命令，`build/uboot-hold.ps1` 空格抓停 U-Boot（**必须在用户断电之前启动**，脚本窗口要 > 用户动作迟延）。
- 首次启动（全新刷写后第一个 boot）时蓝牙偶发 `BCM: Reset failed (-110)`（probe 与 firstrun/udev 冷插设备风暴并发时固件加载慢），正常重启后稳定成功；如需彻底避免可在首启后再 `telinit 6` 重启一次。
- 外设已验证项：WiFi/USB/蓝牙/VGA/网口驱动。**板载音频与 HDMI 输出受主线 6.12 驱动缺失限制，无法在镜像里解决**。

## 7. 硬件与关键事实备忘

- 串口：UART0 PH12(TX)/PH13(RX)/GND，3.3V TTL，CH341 枚举为 COM4，115200 8N1
- eMMC：7.3GiB（NCard，`device/type=MMC`）；**设备名随 MMC 控制器探测顺序变化**：早期记录为 `/dev/mmcblk2`，2026-12-26 实测当前启动为 `/dev/mmcblk1`（根分区 `/dev/mmcblk1p1`）；刷写与 OTA 一律动态识别（运行中根分区反推整盘 / initramfs 扫描 `device/type == MMC`），不得写死 `mmcblk2`。SD 卡槽 `mmc0` 空。
- WiFi：SDIO `mmc1:0001:1`，芯片 BCM4330/4（AP6330 模组），固件 5.90.195.114
- 蓝牙：UART2 PG6-9（`ttyS1`），BCM4330B1 固件 `/lib/firmware/brcm/BCM4330B1.hcd`（54593B），LPO 时钟 `<&ac100_rtc 1>`，GPIO PL5=BT_REG_ON、PL8=BT_WAKE、PL4=BT_HOST_WAKE
- USB：EHCI0/OHCI0+PHY1 与 EHCI2/OHCI2+PHY3；外接 GL850G 4 口 hub（05e3:0608）
- 供电 5V/2.5A DC 口；板子无 SD 卡，全部靠 eMMC

## 8. 一键构建脚本（重新出镜像）

**用法（Windows 一键，推荐）**

```powershell
powershell -ExecutionPolicy Bypass -File .\build\build-image.ps1
# 可选: -BuildApps    强制重建 panel / iot-gateway / relayd 后再打包（缺失时自动构建）
#        -RebuildBase  强制重跑 Armbian ./compile.sh 生成基线镜像（耗时很长）
#        -OutDir <目录> -Name <文件名>   改输出位置/文件名
#        -Base <基线img>                 指定基线 minimal.img
```

等价 WSL 命令（在项目根目录执行）：`wsl.exe -d Ubuntu-22.04 -u root -- bash build/build-image.sh`

路径约定：脚本根据自身位置定位项目目录，输出默认写到 `<项目目录>/armbian/`；Armbian 框架、内核源码树和中间镜像默认放在 WSL 原生缓存目录 `$HOME/.cache/cca80/`（可通过 `CCA80_BUILD_CACHE`、`ARMBIAN_DIR`、`WORK_DIR`、`OUT_DIR` 覆盖），不再写死 `/home/hxp/...`。

应用预装（`build/bake-apps.sh`，由 `build-image.sh` 自动调用）：镜像内预装并 enable `cca80-panel`、`cca80-iot`（firerouterIoT）与 `relayd`，写入用户/组、sudoers、SSO 密钥、systemd 单元、`/etc/default/cca80-relayd`、管理 IP 标签及 netplan（替换基线镜像原来的 `20-wifi-cca80.yaml` / `10-dhcp-all-interfaces.yaml`）。

**通用首启（推荐，不依赖任何构建者的真实 WiFi 凭据）**：默认安装公开模板 `relayd/20-br0-cca80.yaml`（无 `wifis` 块，`br0 = eth0 + ccadummy0`，管理 IP `192.168.1.253/24`），并安装/enable `cca80-setup-dhcp.service`（首启无 WiFi 时在 eth0/br0 上给下游电脑分 `192.168.1.200-240/24` 临时 DHCP，`relayd.service` 由 `ExecCondition=/usr/local/sbin/cca80-wifi-configured` 跳过启动、不循环重启）。首次启动流程：电脑接网口拿到临时地址 → 浏览器打开 `http://192.168.1.253/` → `admin / cca80-admin` 登录 → 自动进入 `/setup` 初始化向导（可改管理员密码 → 扫描并连接 WiFi 并做 120s 确认 → 核对状态完成）；连接成功后 helper 停用 setup DHCP、应用 netplan 并启动 relayd。已配置 WiFi 的旧板/预置 WiFi 镜像启动后直接正常工作，不触发向导。

如需预置默认 WiFi（可选，适合自用批量镜像）：显式设置 `WIFI_NETPLAN=<带真实 SSID 的完整 yaml>`，或同时设置 `CCA80_WIFI_SSID` 和 `CCA80_WIFI_PASSWORD`（只设其一会报错，占位符会拒绝）。公开仓库只含 `.example`/通用模板，真实 WiFi 配置（`relayd/20-relayd-cca80.yaml`、`relayd/20-br0-cca80.yaml` 若含凭据的本地版）已被 `.gitignore` 排除，不会随仓库发布。首次启动时面板 `admin / cca80-admin` 可用；IoT 网关通过面板 `/iot/` 单登录访问，不再单独设置默认管理密码（如需直连密码，首次启动后见 `/var/lib/cca80-iot/initial-admin-password.txt`）。

**流程（默认走已有基线 + 内核源码树，约 3 分钟）**

1. 环境检查（root、parted/e2fsprogs/util-linux、arm 交叉工具链、qemu-arm binfmt）；缺工具自动 apt 安装。
2. 确认 `armbian-build` 框架（缺失则按固定 commit `75472e6` 克隆 gitee 镜像仓库）并确保 `config/boards/cubieboard4.csc` 的 `KERNEL_TARGET` 含 `legacy`。
3. 基线 image 不存在或带 `--rebuild-base` 时执行：
   `./compile.sh BOARD=cubieboard4 BRANCH=legacy RELEASE=trixie BUILD_MINIMAL=yes BUILD_DESKTOP=no KERNEL_CONFIGURE=no SHARE_LOG=no EXTRAWIFI=no KERNEL_GIT=shallow`
   产物 `output/images/Armbian-unofficial_*_Cubieboard4_trixie_legacy_*_minimal.img`。
4. DTS 补丁（幂等：已打则跳过；`.orig-armbian` 为原版备份；补丁文件 `build/sun9i-a80-cubieboard4-usb-bt.dts.patch`）→
   `make ARCH=arm CROSS_COMPILE=arm-linux-gnueabihf- -j$(nproc) allwinner/sun9i-a80-cubieboard4.dtb`
   → 36642 B，md5 `1ac821e4b672ada7a97bf71bed18e961`。
5. 复制基线 → `truncate -s 2G` → `parted resizepart` → loop 挂载 → `resize2fs` 扩到 523008 blocks → 覆盖镜像内 `/boot/dtb/sun9i-a80-cubieboard4.dtb`（校验 md5）。
6. chroot（qemu-arm，临时写 `policy-rc.d`、在镜像 `/run/systemd/resolve/stub-resolv.conf` 放宿主 DNS）：
   `apt-get install -y --no-install-recommends bluez dnsmasq-base vim tmux git iperf3 wget unzip zip rsync usbutils pciutils net-tools bridge-utils dnsutils tcpdump bash-completion lsof strace`
   → `systemctl enable bluetooth`（bluez postinst 实际已建好 `dbus-org.bluez.service` 与 `bluetooth.target.wants/bluetooth.service` 两个 symlink）→
   `bash build/bake-apps.sh "$MNT"` 预装 panel / firerouterIoT / relayd / 通用首启模板 / `cca80-setup-dhcp.service` / OTA initramfs 钩子与写盘脚本（用户/组、SSO key、sudoers、systemd、netplan、管理 IP 配置；重建 initramfs 并校验 OTA 组件、镜像内 `ota-status`、`netplan generate` 校验）→
   清理 apt lists/archives、`/var/log/{btmp,lastlog,wtmp}`、`/root/.cache`、`/tmp/*`、`/run/adduser`、`/run/systemd`。
7. 卸载 → `e2fsck -f -y` → `resize2fs -M` → 分离 loop → `parted resizepart 1 <8192+blocks*8-1>s` → `truncate` 到 `(end+1)*512` →
   只读 loop `e2fsck -fn` + block 数/文件大小校验 → 原子拷贝到 `armbian/<name>` 并生成 `<name>.sha256` → 默认再生成 `<name>.gz`（`gzip -1`，`.img.gz` OTA 上传包）与 `<name>.gz.sha256`。

**注意**

- 中间工作镜像默认 `$HOME/.cache/cca80/final/cca80-build.img`（每次重建覆盖），**不会碰已验收的 `cca80-work.img`**；`--work-img` 可改。
- 输出默认覆盖 `E:\work\cca80\armbian\CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`（先写隐藏临时文件再 mv），测试时用 `-OutDir` 另指目录。
- 自测（2026-12-23，`--out-dir` 临时目录）：仅系统/蓝牙基线阶段一次跑通，~2.5 分钟。
- 预装应用后重建（2026-12-26 首启向导版，最终产物 `CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`）：**2,128,039,936 B（1.98 GiB，518517 blocks）**，sha256 `ed29ef549b93baf4ed1b95cd144ef21b10b16ac0ee28a288a9f50715181f68ca`，md5 `4fc10d6a2d66da4cb2c4c11683456a7d`；DTB md5 `1ac821e4b672ada7a97bf71bed18e961`（36642 B）。
  - 镜像内默认是**通用首启模板**：`/etc/netplan/20-br0-cca80.yaml` 无 `access-points`/`wifis`、无 `@PHICOMM_9F` 等真实凭据；`br0=eth0+ccadummy0`，管理 IP `192.168.1.253/24`（`10-mgmt-label.conf`）。
  - 已离线挂载只读校验（`logs/verify-image-firstboot.log`，`VERIFY_RESULT fail=0`）：`cca80-wifi-configured` 在 chroot 返回 1（识别为未配置 WiFi）；`dnsmasq --test --conf-file=/etc/cca80/setup-dnsmasq.conf` → `syntax check OK`；chroot 直接运行镜像内 `cca80-panel-helper setup-status` 返回 `{"ok":true,"wifi_configured":false,"wifi_connected":false,"management_cidr":"192.168.1.253/24",...}`；`cca80-panel / cca80-iot / relayd / cca80-setup-dhcp` 及 `cca80-relayd-guard.timer` 均已 enable，`relayd.service` 的 `ExecCondition=/usr/local/sbin/cca80-wifi-configured` 与 `cca80-setup-dhcp.service` 的 `ExecCondition=/usr/local/sbin/cca80-setup-dhcp-pre` 目标均存在可执行；`panel.service` 的 `After=` 不再依赖 relayd；镜像内 `cca80-panel` 已嵌入最新 Setup.vue，helper 含 `setup-status`/`wifi_not_configured`。
  - 镜像内关键二进制 sha256：`cca80-panel fd4dc70367f7749656fc9df30dd28af0d98816b8fc32a5a72bd2456e278c3426`、`cca80-panel-helper e927e3d19719974235ba7ffd47236ad689d029daa456444aeb2bd9ba99a485d4`、`cca80-iot de8b2d707c33f3e092136bc8d1bceb5b499be2afef57df49a418b029848084bf`、`cca80-iot-helper d1d5ca736f10b57f08bbd1f5c032078c0a9538cd364b8fbea308f5532417cb14`、`relayd f4edc77d09b16f0a291f1a1833ccaed249ef520689a7187dc60f87b7c3e6fa31`。
  - **未刷机、未真机冷启动/首启向导/网口 DHCP/WiFi 实连验证**；开发板当前仍运行上一版二进制（SSH 密钥本轮无法登录，COM4 被 MobaXterm 占用，未部署新面板）。
  - 注意：该版镜像内 `/root/.ssh/authorized_keys` 仍保留仓库 `build/overlay/root/.ssh/authorized_keys` 的 `cca80` 公钥（1 行，基线既有行为）；**已在后续「SSH 配置版」移除：仓库文件删除、构建时清空 `/root/.ssh`，SSH 公钥改由面板 `/ssh` 管理，见文末最新段落**。
- 固件升级 OTA 版镜像（2026-12-26 晚；历史产物，已被后续 SSH 配置版/共享管理版取代）：
  - 构建命令不变：`powershell -ExecutionPolicy Bypass -File E:\work\cca80\build\build-image.ps1`（日志 `logs/build-image-20261226-191808.log`，`BUILD OK`）。`bake-apps.sh` 在 chroot 中额外安装 `/etc/initramfs-tools/hooks/cca80-ota` 与 `scripts/local-top/cca80-ota`（拷入 `gzip`/`sha256sum`）、执行 `update-initramfs -u -k all`、用内嵌 Python 解析 `/boot/uInitrd` 的 gzip+newc cpio 校验 OTA 组件、写 `/etc/cca80-ota/initrd-ready`，并在 chroot 跑 helper `ota-status` 断言 `"supported":true`；`deliver_image()` 在生成 `.img` + `.img.sha256` 后默认用 `gzip -1` 生成 `.img.gz` + `.img.gz.sha256`（`CCA80_SKIP_OTA_GZ=1` 可跳过，压缩约 1–2 分钟）。
  - 新产物：
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,128,318,464 B**（518585 blocks），sha256 `f8786061df7388fe23c2fa522c234052d5987723a40fdb133aadbd099cae9cb3`，md5 `214757964ef8422c7ecb121d3ccfea0f`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.gz`（**OTA 上传包**）：**745,311,586 B（0.69 GiB）**，sha256 `e8c76518846726ced2d551f0e44a071513abe9e394599b899a1d79ed2c40d20c`；解压后 sha256 与 `.img` 完全一致，`gzip -t` 通过，MBR p1 类型 0x83 起始扇区 8192，ext4 魔数 0xEF53 卷标 `armbi_root`、518585 blocks×4096 = 2,124,124,160 B 在分区内。
  - 镜像内二进制 sha256：`cca80-panel 7c95b28fd2d8c8d4edb59a61735e2f6ef86a5a39ac9341f6b0bbe4e931551ef9`、`cca80-panel-helper 0652dd5b8130625c9602cfef839276c54038a9815f2c7afcac88debe4f56c8ea`（与本地 `panel/dist` 一致）；本地 Windows 测试二进制 `cca80-panel.exe B17D4C72DC486966BE9461C9E44301EBD2D1385FCE1EA42EFC60F39A02A8CD06`。
  - 离线校验（`logs/verify-image-ota.sh` → `logs/verify-image-ota.log`，`VERIFY_OTA_RESULT fail=0`）：`/etc/cca80-ota/initrd-ready` 存在、无 pending、`/var/lib/cca80-ota` 为 `cca80:cca80 0750`；chroot helper `ota-status` 返回 `{"supported":true,"pending_armed":false,...}`；`/boot/uInitrd`（14,605,778 B，gzip 偏移 64，416 个 cpio 条目）含 `scripts/local-top/cca80-ota` 以及 `gzip/sha256sum/umount/dd/mount/sync/sleep/mv/cat`；解包 initrd 后以 chroot/qemu 实跑 `gzip 1.13` 与 `sha256sum` 成功、klibc `/bin/sh -n` 解析 OTA 脚本通过；initrd 无 `rm/tr/chmod` 且脚本不依赖；镜像内 panel 含 `/ota` 页面字符串，README 已含 OTA 章节。
  - **OTA 工作方式与限制**：网页 `/ota` 上传 `.img.gz`（最大 1.5GiB，流式解压校验 MBR/p1/ext4/卷标与双 sha256）→ 写 `/var/lib/cca80-ota/firmware.img.gz` + `meta.json` → 用户输入 `UPGRADE` 确认 → helper `ota-arm` 校验并写 `/etc/cca80-ota/pending` → 约 1.5s 后 `ota-reboot` 重启 → initramfs `local-top` 把 gz 复制到 RAM、校验 sha256 后 `gzip -dc | dd of=/dev/mmcblk2 bs=1048576` 写整盘、`sync`、`reboot -f`；sha 不符则把 pending 改名为 `.failed` 并继续启动旧系统。**单分区无 A/B 回滚**，写入中断电/镜像异常将无法启动需 FEL 重刷；旧镜像（无 initrd-ready）页面显示 `supported=false` 禁用上传。
  - **未刷机、未真机 OTA、未部署新面板到板端**：本轮仅构建新镜像并离线校验；真实 OTA（上传→arm→重启→initramfs 写盘→进入新系统）与首次冷启动/首启向导需用户先刷入新镜像后实测。首次刷入仍按 §5（`flash-final.sh` 或同法 dd 到 `/dev/mmcblk2` 后断电冷启动；禁止 `telinit 6`/`reboot` 触发旧内核回写 ext4 超级块）。
- SSH 配置版镜像（2026-12-26 晚，含 OTA 动态识别 eMMC 修复；历史产物，已刷入 eMMC 待冷启动）：
  - 变更：仓库删除 `build/overlay/root/.ssh/authorized_keys`；`bake-apps.sh` 构建时清空镜像 `/root/.ssh` 与 `/home/*/.ssh/authorized_keys` 并断言无残留、`/root/.ssh` 不存在、`sshd_config` 在全局选项前 Include `/etc/ssh/sshd_config.d/*.conf`、`/usr/sbin/sshd` 存在、chroot helper `ssh-status` 返回 `supported=true` 且 `authorized_keys=[]`；面板「系统设置 → ⌨ SSH 配置」可查看 sshd/服务/端口/登录策略/主机指纹/root 密码状态、启停/自启 ssh.service、修改端口与登录策略（写入 `/etc/ssh/sshd_config.d/10-cca80-panel.conf`，`sshd -t` 失败回滚）、管理 root 授权公钥（`/root/.ssh/authorized_keys` 0700/0600，严格校验指纹、重复跳过、删除确认）、设置 root 密码（`chpasswd`，8–128 位，不回显）；镜像不再包含任何 SSH 授权公钥，首次需在面板添加公钥或设置 root 密码后 SSH 登录。
  - 动态 eMMC 修复（同版合入）：`ota/initramfs/cca80-ota` 与 helper `ota-status` 不再写死 `/dev/mmcblk2`，按 `/sys/block/mmcblk*/device/type == MMC` 动态识别 eMMC 整盘（兼容 `mmcblk1`/`mmcblk2`，排除 SD 卡与 boot）；`build/flash-final.sh` 从运行中根分区反推 eMMC 整盘、刷前停止 `cca80-panel`/`cca80-iot` 再 `mount -o remount,ro /`、写后回读 md5 校验。
  - 构建命令不变：`powershell -ExecutionPolicy Bypass -File E:\work\cca80\build\build-image.ps1`（最终重建日志 `logs/build-image-20261226-212612.log`，`BUILD OK`，含 `.img.gz`）。
  - 新产物：
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,128,461,824 B**（519644 blocks），sha256 `c0fb76a7df1ae9bfcc569cef0d6ef8de8b2c293ab5c1fbe600f9261752ae56a9`，md5 `7a59b26f5a246bef5710cb13a2cab78c`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.gz`（**OTA 上传包**）：**745,478,034 B（0.69 GiB）**，sha256 `ff86aaa3278bcc83459fad6c80b9c80a2f596ef3bfb3f0afeaec8f344ead3fd3`，md5 `a97f868a0f8f3b3384ea6b7268000676`；解压后 sha256 与 `.img` 完全一致。
  - 镜像内二进制 sha256：`cca80-panel 1b7d4ed0bb5fc77804d23a343d90054a727de8d129e0b71f36ee46b0f451c546`（10,879,136 B）、`cca80-panel-helper 9128b532ec9091297d3d8d442d8c10598697d6c092179f28239eb27a13bca4e7`（3,735,712 B）（与本地 `panel/dist` 一致）；本地 Windows 测试二进制 `cca80-panel.exe aba5458b7a18ef7da21ab556ede94fb06c5cf4f668c21d8888c9cd646ea73ee4`。
  - 离线校验（`logs/verify-image-ota-devfix.log`、`logs/verify-image-ssh-devfix.log`，均 `fail=0`）：OTA 侧确认 uInitrd 含动态 eMMC 选择（`device/type`，无写死 `/dev/mmcblk2`）、klibc `sh -n` 通过、qemu 实跑 gzip/sha256sum 成功、helper `ota-status supported=true`；SSH 侧确认 `/root/.ssh` 不存在、`/root` 与 `/home` 下无任何 `authorized_keys`、`/root` 无密钥样式字符串、`/usr/sbin/sshd` 存在、`sshd_config` 含 Include、`ssh.service` 已 enable、chroot `ssh-status` 返回 `supported:true`/`port:22`/`password_authentication:true`/`pubkey_authentication:true`/`root_password_set:true`/`authorized_keys:[]`/3 个主机指纹；临时 bind-mount 面板 drop-in 后 chroot `sshd -t` 通过且 `ssh-status` 读取为 `managed:true`/`port:2222`/`permit_root_login:"prohibit-password"`/`password_authentication:false`；`.img.gz` sha256/gzip 完整性/解压后 sha256==`.img` 均通过。
  - 自动测试：`go vet`/`go test ./...` 全包通过（含 `ota_common_test.go`）、`intg 24/24`、`ui-ssh-smoke 14/14`、`ui-ota-smoke 10/10`、`ui-setup-smoke 9/9`、`format 2/2`、WSL loop 模拟 OTA `SIMULATE_OTA_OK`。
  - **已刷入 eMMC（2026-12-26 21:40–21:50），尚未冷启动；真机 SSH/改端口/root 密码、OTA 全链路、首启向导仍未验证**：首刷尝试因 `mount -o remount,ro /` 被 `cca80-iot` 的 `/var/lib/cca80-iot/iot.db-wal` 可写句柄占用报 `mount point is busy`，脚本在 `dd` 前安全退出（未写盘）；停止 `cca80-iot`/`cca80-panel` 后 remount ro 成功，`gzip -dc | dd of=/dev/mmcblk1 bs=4M conv=fsync` 写入 2,128,461,824 B（563.755 s，3.8 MB/s），回读 `BOARD_READBACK_MD5=7a59b26f5a246bef5710cb13a2cab78c` 与镜像 md5 一致，`FLASH_OK`（日志 `logs/flash-final-20261226b.log`）。**必须由用户直接断电再上电冷启动，禁止 reboot/poweroff/telinit 6**。冷启动后：网线接 eth0 → DHCP 192.168.1.200-240 → `http://192.168.1.253/` 登录 `admin / cca80-admin` → `/setup` 配置 WiFi/静态 IP/DHCP；进入「系统设置 → ⌨ SSH 配置」验证状态/添加公钥/设置 root 密码/改端口；进入「系统设置 → 固件升级」确认 eMMC 容量非 0 后再做真机 OTA 验收（单分区无 A/B，风险见 6.13）；首次启动 `armbian-firstrun` 会重生成 SSH host key，主机指纹以页面实时显示为准。
- 共享管理版镜像（2026-12-26 深夜，Samba + WebDAV 统一配置；**当前仓库最新产物**，未刷机）：
  - 变更：面板新增「🗂 共享管理」`/shares` 页面（Samba + WebDAV 一次配置统一用户/密码/共享目录/ACL/协议开关，统一配置存 `/etc/cca80-shares/config.json`，root:root 0640，仅存加盐 100000 次 SHA-256 哈希）；新增 helper `share-init/share-status/share-settings-set/share-user-set/share-user-delete/share-set/share-delete` 生成托管 `/etc/samba/smb.conf`（SMB2_02+、仅 445、禁匿名/来宾、禁 symlink 跟随、`testparm` 预检、失败回滚）并启用/重启或停用 `smbd.service`；新增独立 WebDAV 服务 `/opt/cca80-panel/cca80-webdav`（`cca80-webdav.service`，默认 8081，Basic 认证复用同一密码哈希，只读仅安全方法，`os.OpenRoot`+禁符号链接防穿越）；共享用户为受限 Unix 账户（`firerouter-share` GECOS、nologin、无 home）并写入 Samba passdb。`build-image.sh` 的 `PACKAGES` 已加入 `samba samba-common-bin`（修复 trixie 的 `smbpasswd`/`pdbedit` 位于 `/usr/bin` 而非 `/usr/sbin` 的断言）；`bake-apps.sh` 安装 webdav/unit、创建 `/etc/cca80-shares`（0750）与 `/srv/shares`（0775）、chroot `share-init`/`share-status` 断言、托管 smb.conf 断言并 enable `cca80-webdav.service` 与 `smbd.service`；`install-board.sh` 同步 webdav/初始化共享配置/缺 samba 时 best-effort apt 安装/按配置启停服务。
  - 构建命令不变：`powershell -ExecutionPolicy Bypass -File E:\work\cca80\build\build-image.ps1`（日志 `logs/build-image-20261226-224217.log`，`BUILD OK`，含 `.img.gz`）。
  - 新产物：
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,146,435,072 B（2.00 GiB，523008 blocks）**，sha256 `e8625dc09c5ba8ecb6a182e57b388b85f14ee223039a5ddb0c1164c3bbd212cc`，md5 `e395b068a43164d4529c4c0d34822b39`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.gz`（**OTA 上传包**）：**794,934,951 B（0.74 GiB）**，sha256 `8246553ae8cf5853b196e104f63d35913680668c4a0d2b08155de2b87d9b6e50`，md5 `f4479fc372ff71787b0c71e4112d30d3`；`gzip -t` 通过，解压后 sha256 与 `.img` 完全一致。
  - 镜像内二进制 sha256（只读挂载校验，与本地 `panel/dist` 一致）：`cca80-panel f80c2fc7bbe71bb9de14abeb9f693df9d31af383cebf029e53db50b7db45a051`（11,010,208 B）、`cca80-panel-helper aea8b7fecfb1a2f259243070188a069affce6be0db8462dc3619d38874e7378b`（3,866,784 B）、`cca80-webdav b473d5a21cd8d24e42a7bd416521b615d41fc2e0bf6d84b4806e8c956360d741`（7,274,656 B）；本地 Windows 测试二进制 `cca80-panel.exe c6a63886de66c8aa11cb4df6de48fcf34319468de84f431970f60e24086d6113`。
  - 镜像离线校验：`/etc/cca80-shares` `0:0 750`、`/etc/cca80-shares/config.json` `0:0 640`（`samba_enabled:true, webdav_enabled:true, webdav_port:8081, users:[], shares:[]`，无 `password_hash`/`"password"` 明文）、`/srv/shares` `0:0 775`；`/etc/samba/smb.conf` 含 `# Managed by firerouter panel (/shares); DO NOT EDIT MANUALLY.`、`map to guest = never`、`smb ports = 445`、`server min protocol = SMB2_02`；`multi-user.target.wants` 下 `cca80-webdav.service` 与 `smbd.service -> /usr/lib/systemd/system/smbd.service` 软链均在；`cca80-webdav.service` 有 `Environment=CCA80_SHARES_CONFIG=/etc/cca80-shares/config.json`/`ExecStart=/opt/cca80-panel/cca80-webdav`/`Restart=on-failure`/`ProtectSystem=full`；镜像内 panel 含 `data-shares-page`；仍无 `/root/.ssh` 与任何 `authorized_keys`。
  - 自动测试：`go vet` 0 告警、`go test -count=1 ./...` 全包通过、`intg 26/26`、`ui-shares-smoke 17/17`；离线 chroot（qemu-arm）真实 helper CRUD + `pdbedit -L` + `testparm -s` + `cca80-webdav` 真实进程（401/207/201/200、只读 PUT/DELETE 403、穿越 404、符号链接 GET 404）+ `smbd` 真实进程（测试副本端口 1445，因 WSL 宿主 445 被占用）+ `smbclient -m SMB3`（alice rw put/get 成功、bob ro get 成功但 put `NT_STATUS_ACCESS_DENIED`、错密码失败、落盘文件 0664）通过。
  - **未刷机、未部署到板端、未在真实开发板走网络访问 Samba 445/WebDAV 8081**：板端 eMMC 当前仍是上一版 SSH 配置镜像（c0fb76a7…）且尚未冷启动；本轮未动板子。chroot 用 fake `systemctl`，真实 systemd 重启/开机自启与 `ProtectSystem=full` 下自定义路径写入（`/etc`、`/usr`、`/boot` 只读，建议共享目录选 `/srv` 等）需冷启动/刷机后验证。可将本版 `.img.gz` 经面板 OTA 或重新 `flash-final.sh` 写入后，在 `/shares` 创建用户/共享，用电脑 SMB 访问 `\\<管理IP>\<共享名>`、浏览器/客户端访问 `http://<管理IP>:8081/<共享名>/` 验证读写权限。
- 首次启动修复 + 跨网段管理路由 + 共享管理实机（2026-12-27 凌晨，**当前仓库最新产物**，未刷机）：
  - 修复问题：旧镜像保留 Armbian firstlogin 标记，冷启动后 SSH root 被要求重设密码（基线默认密码非 `123456`）；firstlogin 把 WiFi 写到 `30-wifis-dhcp.yaml`，`cca80-wifi-configured` 只认 `20-br0-cca80.yaml` 的 `access-points`，导致 relayd 被 `ExecCondition` 跳过、`eth0` 无 carrier 时 `192.168.1.253` 不通。
  - `build/bake-apps.sh`：删除 `/root/.not_logged_in_yet` 与 `/etc/profile.d/armbian-check-first-login.sh`；chroot `chpasswd` 设 root 密码 `123456`（`CCA80_ROOT_PASSWORD` 可覆盖），`passwd -u`/`chage`/shadow crypt 校验/`passwd -S root=P`/`PermitRootLogin yes` 断言；新增 `CCA80_MGMT_CIDR`（默认 `192.168.1.253/24`，如 `192.168.10.253/24`）写入 `10-mgmt-label.conf` 与 `/etc/default/cca80-relayd`；新增 `relayd/cca80-mgmt-ip.sh` + `cca80-mgmt-ip.service`（br0 地址兜底，`setup-dhcp` `After/Wants` 它，pre 等待 45 次）。
  - 跨网段路由修复：`relayd/cca80-relayd-pre.sh` 在管理地址与上行 WiFi 不同网段时不再给 table 16800 默认路由强制 `src $MGMT_IP`（否则本机出网源地址是上游不可回程的 `.10.253`，导致 ping/DNS/apt 全失败），改为无 src 的 default + `UP_NET dev wlan0` + `MGMT_NET dev br0 src $MGMT_IP metric 150`；`relayd/cca80-relayd-guard.sh` 同步允许 default 带/不带 src，避免每分钟误重启 relayd。
  - 共享管理实机修复：`panel/internal/helper/share_linux.go` 新增 `enableShareUnitIfNeeded`（已 enabled 时跳过 `systemctl enable smbd.service`，未启用时 30s 超时；此前板端该命令约 10.5s 超过 10s 超时导致共享配置整体回滚）。
  - 实机（COM4 + SSH `root@192.168.1.45`，未重启）：root 密码已设 `123456`、firstlogin 已清；WiFi 已迁入 `20-br0-cca80.yaml`（经 helper `wifi-connect` + `net-confirm`），`relayd` active；持久化 `br0:1=192.168.10.253/24`、`/etc/default/cca80-relayd` 同步；实机验证出网/DNS/curl、共享 WebDAV（OPTIONS 200/PUT 201/GET 200）与 Windows SMB `net use` 读取 `hello.txt` 成功并清理临时用户/共享；实机 `/root/.ssh/authorized_keys` 仅为本机调试公钥，**通用镜像不预置公钥**。
  - 新产物（`logs/build-image-20261227-001316.log`；apt/samba/bake 成功，末尾 WSL `cp` 到 `/mnt/e` 报 `Cannot allocate memory`，已用 `dd bs=4M conv=fsync` 手工交付）：
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,146,435,072 B（2.00 GiB，523008 blocks）**，sha256 `f21494b88a1af806f25a0368ce44ef679b6abdfc5ade756e9f6ea64970e8a20e`，md5 `a508559ee08f25ce9fba9e38b595bac0`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.gz`（**OTA 上传包**）：**801,171,176 B**，sha256 `01d224b2bf23fa0d1abaf6dd347151050cfd9e3b9ef9eeae6cb9048a794afdcb`；`gzip -t` 通过，解压 sha256 与 `.img` 一致。
  - 镜像内二进制 sha256：`cca80-panel d3d611703efad84d695eb9c5ed3e7bf914689c9956525428f9aea5ecf93b211d`、`cca80-panel-helper 61723d33364af2dc2ecac21d5955cc1290bb8d22cf5e73096791fa34b5686a57`、`cca80-webdav 11440c625ec4b0de91847edfa4a332c6720427222298fe080380a1c9c484d2fd`、`cca80-iot de8b2d707c33f3e092136bc8d1bceb5b499be2afef57df49a418b029848084bf`、`relayd f4edc77d09b16f0a291f1a1833ccaed249ef520689a7187dc60f87b7c3e6fa31`。
  - 离线校验：`logs/verify-image-firstboot-v2.sh` → `logs/verify-image-firstboot-v2.log`，**33 pass / 0 fail**（无 firstlogin/无 `/root/.ssh`/无 authorized_keys、root `P` 且 shadow 哈希匹配 `123456`、mgmt 默认 `.1.253/24`、mgmt-ip service enabled、setup-dhcp 依赖、relayd-pre/guard 修复、通用 netplan 唯一无 WiFi、chroot 运行 `/usr/libexec/netplan/generate` 生成 `10-netplan-br0.network` 且 drop-in 含 `Address=192.168.1.253/24`/`Label=br0:1`、共享配置与 smbd/webdav enabled、helper `share-status supported=true`、二进制与 dist 一致、OTA initrd-ready）。说明：chroot 内 `netplan generate` CLI 因 `systemctl` 返回 127 是 chroot 限制，改为直接运行 systemd 启动生成器验证。
  - **未验证**：实机冷启动持久化未实测（`reboot` 被安全层拦截，未执行）；PC 经 eth0 访问 `192.168.10.253` 未物理实测（eth0 无 carrier）；新镜像未刷机、未 OTA。若后续刷通用新镜像，板端 WiFi 与 `.10.253` 会重置为“无 WiFi / `192.168.1.253`”（除非用 `CCA80_WIFI_SSID/PASSWORD` 与 `CCA80_MGMT_CIDR=192.168.10.253/24` 自定义构建；不要提交个人 WiFi 凭据）。
- Windows 包装脚本对 Windows PowerShell 5.1 有兼容处理（临时把 `$ErrorActionPreference` 调为 Continue 避免 native stderr 触发 NativeCommandError；按 `$LASTEXITCODE` 判成败）；日志 UTF-8 写入 `logs\build-image-<yyyyMMdd-HHmmss>.log`。
- 拿到成品后刷写仍按 §5：`flash-final.sh`（或同法 gzip 流式 dd）→ 回读 md5 → **断电冷启动**。
- OTA initramfs 挂载修复 + 自动重启加固（2026-12-27 下午，**当前仓库最新产物**）：
  - 根因：initramfs 内是 klibc `mount`，不会自动探测文件系统类型；`ota/initramfs/cca80-ota` 原调用 `mount -o ro,noload ...` 缺 `-t ext4`，klibc 直接打印 usage 返回 1（stderr 被重定向到 `/dev/null`），脚本静默 `exit 0` 跳过写盘，pending 标记保留，重启后仍是旧系统并继续提示「已写入待执行标记」。
  - 修复：`ota/initramfs/cca80-ota` 两处挂载（`remove_flag` 的 rw cleanup 与主流程 ro 挂载）改为显式 `mount -t ext4 -o ...noload`，并保留 mount stderr 便于串口定位；`build/bake-apps.sh` 增加回归断言（两处必须显式 `-t ext4 -o ...noload`）。`handlers_ota.go` 在 arm 后自动触发 `ota-reboot` 失败会记录日志并重试一次；helper `cmdOtaReboot` 在 `systemctl reboot --no-block` 失败时 `sync` 后以 `syscall.Reboot(LINUX_REBOOT_CMD_RESTART)` 兜底，确保确认写入镜像后自动重启。
  - 验证：抽取板端 `/boot/uInitrd` 的真实 klibc 用户态（chroot 进 initramfs，`/dev/loop0` 模拟 eMMC + 40MiB ext4 测试盘）实跑修后脚本，`script_rc=0`、`CCA80_OTA_TEST_DONE`、写入后的测试盘 sha256 与目标镜像完全一致（未触碰真实 eMMC、未触发系统重启）；`go test ./...` 全包通过；`GOOS=linux GOARCH=arm GOARM=7 go vet ./...` 与交叉编译通过；`node --test format + intg` 27/27；完整镜像构建 `logs/build-image-20261227-144051.log` 成功（bake 断言 + initramfs OTA 组件校验通过）。
  - 新产物：
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,146,435,072 B（2.00 GiB）**，sha256 `f7e471e7b9fcb1002a18c9a01259d0420767680148001bfa2a7256ee71f8ec60`，md5 `f6169b885966dbde47161cfb19e2dcd8`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.gz`（**OTA 上传包**）：**803,447,578 B（0.75 GiB）**，sha256 `cbe08c3e6b32fe20ebbdcded6dddb3f6a8a60d0bb05ef273d16610cf2d62a6c9`。
  - 镜像内二进制 sha256：`cca80-panel ea7e8b931697356e8d6fac241bbaa918b63bde44dee91db1776e7b8d1e6e824e`、`cca80-panel-helper 031679323440f4e8378437bf3d0103c3e057b4ee21533d4c2dc31b758bf21356`、`cca80-webdav ccc9a7be20ad4cf9a0be0cdb8fdd2dfd2a630047a0278d8b53283add86d14d63`。
  - 板端热修复（未重启）：已把修后的 `cca80-ota` 部署到当前运行板 `/etc/initramfs-tools/scripts/local-top/cca80-ota` 并执行 `update-initramfs -u -k all` 重建 `/boot/uInitrd`（抽包校验两处 `-t ext4 -o` 已在）。板端当前仍有一个 12:10 写入的 pending 标记，对应的暂存固件是旧镜像 `f21494…`（不含多设备平台化 Phase 0）；需在页面点「解除写入标记」→ 上传本版 `.img.gz` → 点「写入 eMMC 并重启…」确认；确认后由面板自动重启，initramfs 写盘成功后再次自动重启进入新系统，无需手动断电或再次点按钮。
- 首启向导“连接网络” + 网络模式（WiFi STA relayd / 有线 AP）版镜像（2026-12-27 下午，**当前仓库最新产物**，未刷机）：
  - 需求/改造：首启向导第二步由“连接 WiFi”改为 **连接网络**，支持 WiFi STA 上行（`wifi_sta_relayd`，wlan0 STA + relayd 3 地址伪桥）与有线网口上行 + WiFi AP（`wired_ap`：eth0 接上级路由器，wlan0 由 `cca80-ap.service`/hostapd `bridge=br0` 提供下游 SSID，br0 从上游 DHCP 取地址，静态管理 IP 仍绑 br0）；单网口 CC-A80 未实现多网口路由模式（UI 禁用卡片说明：`router_mode_supported:false`）。切换走 `POST /api/network/mode` + `net-mode-set` 两阶段 pending（`action:"mode"`，180s 自动回滚），AP→STA 经 `wifi-connect` 自动恢复 relayd。AP 模式自动 DHCP 跳过（显式常驻允许但 UI 警告冲突）；`/network` 同步增加网络模式/AP 配置卡与手动输入切换 STA；`/setup` 按模式展示状态/表单/完成条件。
  - AP+STA 并发调研硬结论：**CC-A80 的 AP6330 当前固件/驱动不支持 AP+STA 并发**——实测 `iw dev wlan0 interface add uap0 type __ap` 返回 `Operation not supported (-95)`；`brcmfmac-ap6330-sdio.bin 5.90.195.114` 无 `interface_create/apsta/mbss` 字符串（`brcmfmac4330-sdio.bin 5.90.195.89` 仅有 `apsta` 无 `interface_create`）；Linux 6.12 brcmfmac 对 BCM4330 清 `BRCMF_FEAT_MBSS`，`add_iface` 走固件 `interface_create`。profile 声明 `ap_sta_concurrent:false` + 说明，向导/网络页显示禁用卡片（`iw list` 的 managed+AP 组合只是驱动通用宣告，不可作为依据）。
  - 构建：`build/build-image.sh` PACKAGES 增加 `hostapd`；`build/bake-apps.sh` 安装 `cca80-ap.service`/`cca80-ap-pre.sh`、断言 `/usr/sbin/hostapd` 存在、禁用 `cca80-ap.service` 并 `systemctl mask hostapd.service`（断言 `/etc/systemd/system/hostapd.service -> /dev/null`）。`relayd/cca80-mgmt-ip.service` Before 增加 `cca80-ap.service`；`cca80-ap.service` `After/Wants=cca80-mgmt-ip.service`，pre 脚本最多等 20s 桥接口。同时当前工作区包含 OTA 配置快照/恢复改动（`ota-snapshot`/`ota-restore`），本镜像已一并烘焙；OTA 保留白名单补充 `etc/cca80/hostapd.conf` 与 `etc/systemd/system/multi-user.target.wants/cca80-ap.service`，避免 AP 模式配置跨升级丢失。
  - 构建命令不变：`powershell -ExecutionPolicy Bypass -File E:\work\cca80\build\build-image.ps1`（本轮成功日志 `logs/build-image-20261227-152853.log` 遭遇并发构建争用失败，最终成功日志 `logs/build-image-20261227-ota-preserve-3.log`，`BUILD_EXIT=0`，含 `.img.gz`）。
  - 新产物：
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,146,435,072 B（2.00 GiB，523008 blocks）**，sha256 `ee568d4f0847d9de17f4817009142f8d11dbe2989adba62b5b799691a8c662f8`，md5 `2f234933178740b058300e860d2b60df`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.gz`（**OTA 上传包**）：**803,116,661 B（0.75 GiB）**，sha256 `50c790d8cdd61d0803bb0b965ace4a391c127719ab46fabff89d90a663b857e4`；`gzip -t` 通过，解压后 sha256 与 `.img` 一致。
  - 镜像内二进制 sha256：`cca80-panel ccf39b29bc77da3bcc56ce2b0f38c6e4f672eddc388fcecbdebd2d43f37cbd56`、`cca80-panel-helper b2d63d5f48f2becbc4f1a93f7c11db93a1c67425ddc9b61fdd388cc7fb69efd3`、`cca80-webdav 60d626fbd91019a6d531c294f31dd18e9c40a5adac32aa12dc9178a8495dbb03`（与本地 `panel/dist` 一致）；本地 Windows 测试二进制 `cca80-panel.exe 0524cb611a24767bc1b1c8d6b9391fbbe98dac96c1a76dbeda3827cf40b97fc0`。
  - 自动测试：`gofmt`、`go test -count=1 ./...` 全包通过、`GOOS=linux GOARCH=arm GOARM=7 go vet ./...` 通过；`intg-api` 29/29（含 wired_ap 切换/确认/回滚与 AP 不支持 409 两个新用例）、`ui-setup-smoke` 13/13（含 AP 模式向导/完成页与 `/network` 模式卡、桌面与 390px 无溢出），fake-helper 支持 `net-mode-set` 与 AP 状态模拟。
  - 镜像离线校验：`logs/verify-image-netmode.sh` → `logs/verify-image-netmode.log`，**`VERIFY_NETMODE_RESULT pass=30 fail=0`**：镜像内 `/usr/sbin/hostapd` 存在且 chroot/qemu 运行输出版本 `hostapd v2.10`、`/usr/local/sbin/cca80-ap-pre.sh` 可执行、`/etc/systemd/system/cca80-ap.service` 已安装且 `ExecStart=/usr/sbin/hostapd /etc/cca80/hostapd.conf`、默认未 enable、发行版 `hostapd.service -> /dev/null` 已 mask、`/etc/default/cca80-relayd` 含 `PANEL_NETWORK_MODE`、`/etc/firerouter/device.json` 声明 `wifi.sta/ap=true, ap_sta_concurrent=false, ap_channel_default=6, ap_channel_max=13, ap_country_code=CN, ethernet_ports=[eth0]`、`/etc/cca80-panel/network.json` 默认 `mode=wifi_sta_relayd`、默认无 `hostapd.conf`；chroot helper `setup-status` 实际返回 `supported_modes=["wifi_sta_relayd","wired_ap"]`、`ap_sta_supported=false`、`ap_sta_note` 含 AP6330 实测说明、`ethernet_ports=["eth0"]`、`router_mode_supported=false`；镜像内 panel/helper/webdav 与 `panel/dist` sha256 一致；panel 二进制含 `wired_ap`/`data-setup-mode-card`/`data-setup-mode-info`/`data-net-mode-card`/`data-ap-form`/`AP+STA`/`路由模式`/`/api/network/mode`，helper 含 `net-mode-set`/`hostapd.conf`/`cca80-ap.service`/`PANEL_NETWORK_MODE`/`wifi_ap_unsupported`；烘焙 README 含网络模式章节。OTA 侧同步复验 `logs/verify-image-ota-20261227.log`：**`VERIFY_OTA_RESULT fail=0`**（img/gz sha256、gzip 解压一致、ext4、initrd 417 条目含 helper 与 OTA 脚本、chroot `ota-status supported=true pending_armed=false`、二进制与 dist 一致）。
  - **未实机验证**：未刷机、未热部署到当前运行板、未重启；AP 模式的 hostapd 启动/桥接转发/上游 DHCP/管理地址持久化/切换与 180s 回滚全链路仅通过单元测试、fake-helper API 集成、UI smoke 与离线镜像校验，尚未在真机跑。切换 AP 会立刻断开当前唯一 wlan0 SSH 管理链路，实机验证需网口直连与 COM4 串口配合（刷机/重启/改网需用户授权）。
- 多模式 OTA 版镜像（2026-12-27 晚，**当前仓库最新产物**，未刷机/未真机 OTA）：支持按分区/组件升级，bootloader 不必每次升级：
  - 四种模式按上传文件名识别：`*.img.gz` 整盘（raw bootloader+MBR+p1，沿用配置快照/恢复）；`*.rootfs.img.gz` 仅 p1 rootfs（`dd of=${DEV}p1`，保留 MBR 与 raw U-Boot/SPL 区，写前快照/写后恢复配置）；`*.kernel.tar.gz` 仅替换 `/boot` 内核/DTB/initrd 与 `/lib/modules/<rel>`（`manifest.json` 首个 tar 条目，含三个必需符号链接；旧内核文件保留、失败回滚、不改配置）；`*.boot.img.gz` 仅 raw bootloader（sector 16..8191，4,186,112 B，偏移 4 为 `eGON.BT0`；保留 sector 0 MBR 与 p1/配置）。暂存文件按类型区分并共用 `meta.json`，上传新类型会清理其他类型旧文件；`ota-arm` 新增 `--kind`/`--kernel-release`，pending 记录 `kind=`，kernel/boot 成功后改名 `pending.done`、失败改名 `pending.failed` 并启动旧系统；initrd 新增 `ota-kernel-apply`/`ota-boot-apply` 调用。
  - 构建命令不变：`wsl.exe -d Ubuntu-22.04 -u root -- bash /mnt/e/work/cca80/build/build-image.sh`（日志 `logs/build-multimode-20261227.log`）。`deliver_image()` 现在一次生成四类包及各自 `.sha256`：
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,146,435,072 B（2.00 GiB，523008 blocks）**，sha256 `a4aee7527c81a5a1f515203507f3677e3e310ecba1e2e3532a33251ead48a9eb`，md5 `57c185ae677d17673ee0523c416e0115`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.gz`（整盘 OTA）：**802,072,198 B**，sha256 `d58cfbce014facf9e4ed3fdc5d059dba150c026477c5b2c1a7d04aaf342506c5`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.rootfs.img.gz`（仅 rootfs，p1 ext4 2,142,240,768 B）：**801,698,090 B**，sha256 `09c62014ca5b00d31dd5960dc844347b74d2c4d25e92ddd7c56809334042e4f8`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.kernel.tar.gz`（仅 kernel，`6.12.123-legacy-sunxi`，3987 tar 条目）：**96,036,881 B**，sha256 `03201a0b5189903bed692157946c5b9cc1ab839e3287df6f14103ae6909fc462`。
    - `armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.boot.img.gz`（仅 bootloader，解压 4,186,112 B，`eGON.BT0`）：**350,541 B**，sha256 `1c8fa5c8f5d8800ed234b542ebca21c1659740363b2ba0edf67494b753dce0d1`。
  - 镜像内二进制 sha256：`cca80-panel 4962ff5d187d9201e69fa90b0ed0732806c028308316070a9b518c4eca710d28`、`cca80-panel-helper c3c0307f0de0c3ece1b06b2701855d8ce1d5aaebe506f61d07f8ebc491c630e1`（与本地 `panel/dist` 一致）；baked README 含四模式说明。
  - 测试与离线校验：`go vet ./...` 0 告警、`go test -count=1 ./...` 全包通过；`intg-api` 29/29、`ui-ota-smoke` 10/10；WSL loop 仿真 `logs/simulate-ota-modes.sh` → `SIMULATE_OTA_MODES_OK`（R1 仅 rootfs、K1/K2 内核成功/坏包回滚、B1/B2 bootloader 成功/坏包拒绝），旧整盘仿真 `SIMULATE_OTA_PRESERVE_OK`；离线校验 `logs/verify-image-ota.sh` → `logs/verify-image-ota-multimode-20261227.log`，**`VERIFY_OTA_RESULT fail=0`**（initrd 含 `ota-kernel-apply`/`ota-boot-apply`、chroot `ota-status supported=true pending_armed=false`、四个包 sha256/gzip/结构/大小/内容校验通过、rootfs 解压大小=2142240768 与 p1 一致、boot 载荷 4186112 B 且 `eGON.BT0` 与镜像逐字节一致、kernel manifest 首条格式/板型/release/文件/符号链接齐全）。
  - 限制/未验证：未刷机、未重启、未热部署到当前开发板，真机 OTA 全链路仍未实测；单分区无 A/B，kernel/boot 失败会尝试回滚但若新内核/引导自身无法启动仍需 FEL/串口恢复；首次从旧固件升级前需先部署新版 panel/helper + 新 initramfs（`install-board.sh` 热部署并重建 initrd），旧 initrd 不认识新 `kind` 与 rootfs/kernel/boot 暂存文件，无法执行多模式升级。
- **1.0.2 版本发布（2027-01-02，当前仓库最新产物）**：
  - 版本统一：`panel/scripts/build.ps1`、`panel/scripts/deploy.ps1` 默认 `-Version` 由 `1.0.0` 改为 `1.0.2`；`panel/web/package.json` / `package-lock.json` 版本号同步 `1.0.2`；`boards/README.md`、`panel/README.md`、`panel/CONTRACT.md` 示例同步。面板构建产物为 `1.0.2`，`/healthz` 返回 `version:"1.0.2"`。
  - 面板产物 sha256：`firerouter-panel b79655147f46492e800bd9edf8c6db895f1d71240949ff6706b8d030365929b0`（11,272,352 B，ELF32 ARM）、`firerouter-panel-helper 9d7368a667b7bc6a5a17aaf268f69b68032779162ea53de425d8d6c8690390ac`（4,587,680 B）、`firerouter-webdav d9382a240a59fd8e2202c04413d89cf7f76e2e95e42ce57cf3e84ce42977e08f`（7,274,656 B）、Windows 测试二进制 `firerouter-panel.exe e105f75a5657b6b7fffd69d202a15fb8c657e018161ffd2e8ad57ff8781d2819`（11,832,320 B）。
  - 构建命令：`powershell -ExecutionPolicy Bypass -File E:\work\cca80\panel\scripts\build.ps1 -Version 1.0.2 -Board cubieboard4`；完整镜像 `wsl.exe -d Ubuntu-22.04 -u root -- bash /mnt/e/work/cca80/build/build-image.sh`（成功日志 `logs/build-image-1.0.2.log`，`BUILD_EXIT=0`）。镜像包含独立数据分区 p2 无损 OTA、多模式升级、OTA initramfs 末尾 `exit 0` 交回 switch_root（不再 `reboot -f`）及 uInitrd CRC 校验/失败回滚。镜像产物维持 `FIREROUTER_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.*` 命名。
  - 新产物（`E:\work\cca80\armbian\`，所有 `.sha256` 经 `sha256sum -c` 通过，`.img.gz` 经 `gzip -t` 通过）：
    - `FIREROUTER_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,146,435,072 B（2.00 GiB）**，sha256 `8d5ea4a19d30311eae1dfa73b420b1bef126723788e863ab6a5b685f4ce7bd13`，md5 `3e19bb4554925149f71e204f5a93c1aa`。
    - `FIREROUTER_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img.gz`（整盘 OTA 上传包）：**807,452,390 B**，sha256 `98ad54148b7b8cd0038519275abca8e1910066595cecab924b08277322c21768`。
    - `FIREROUTER_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.rootfs.img.gz`（仅 rootfs）：**807,127,006 B**，sha256 `bbd44cf2e0334b1f8878dfeb8878d53ccb522665b72a1368c28f9babc8bb5dc0`。
    - `FIREROUTER_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.kernel.tar.gz`（仅 kernel，`6.12.123-legacy-sunxi`）：**96,717,891 B**，sha256 `406f523f67b48b17dae77ad772ee1b28f050de3c26bee82d569a68c39380b8ef`。
    - `FIREROUTER_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.boot.img.gz`（仅 bootloader）：**350,541 B**，sha256 `1c8fa5c8f5d8800ed234b542ebca21c1659740363b2ba0edf67494b753dce0d1`。
  - 校验：`go vet ./...` 通过，`go test -count=1 ./...` 全包通过；只读挂载镜像校验 `opt/firerouter/panel/firerouter-panel` 与本地 dist 一致且含版本 `1.0.2`，helper/webdav 与本地 dist 一致；`/etc/initramfs-tools/scripts/local-top/firerouter-ota` sha256 `dc34a8cf38011f5f579f80caf1cae0ac762cedcf5e7ce6b031d4ba9d6c7bd626`（末尾 `exit 0`，源码中仅注释提及 `reboot -f`）；`/boot/uInitrd` 16,782,205 B，header CRC `241638fa`、data CRC `13c2cd20`、gzip 解包 422 条目、脚本 sha256 同源码。
  - 板端热部署（未重启、未刷机）：已将 1.0.2 面板二进制部署到运行板 `/opt/firerouter/panel/firerouter-panel`（sha256 `b7965514…`），旧版备份在 `/var/backups/firerouter-panel-1.0.1/firerouter-panel`，`firerouter-panel` active，`curl http://127.0.0.1/healthz` 返回 `{"ok":true,...,"version":"1.0.2"}` 且首页 HTTP 200。板端仍运行 1.0.1 基础 rootfs/helper/webdav（仅面板二进制换到 1.0.2）；完整 1.0.2 镜像尚未刷机/OTA，下一次升级可用本版 `.img.gz` 或组件包。
- **1.0.2 OTA 暂存迁移到 p2（2027-01-02 修复重建）**：
  - 现象：在已升级的 1.0.2 板端通过 OTA 页面上传 1.0.2 `.img.gz`（807 MB）时报 `eMMC 剩余空间不足：可用 466 MB，需要约 896 MB`。原因：面板/helper/initramfs 仍把暂存包放在 p1 rootfs 的 `/var/lib/firerouter/ota`，p1 仅 2 GiB（剩余 466 MB），而 p2 数据分区 4.2 GiB 空闲 4.0 GiB 未被使用。
  - 不上传内存的原因：OTA 流程为上传→写 pending→重启进 initramfs→写盘，重启后 RAM/tmpfs 内容丢失，initramfs 无法读取；运行中 rootfs（p1）仍挂载使用，也不能安全直接覆盖。改为将上传包持久化存放到 p2 数据分区。
  - 实现：`panel/internal/ota` 新增 `DataStagingDir=/mnt/firerouter-data/ota`，`New` 启动时探测该目录可写则优先使用、否则回退 `/var/lib/firerouter/ota`；helper `otaStagingDir()` / `otaFreeBytes()` / `ota-arm` 使用相同优先规则（p2 存在时校验/读取 p2 暂存包）；`ota-restore` 在 p2 创建 `0750`、属主 `firerouter` 的 `ota/` 目录；`install-board.sh` 检测 p2 已挂载时创建该目录；initramfs `firerouter-ota` 优先只读挂载 p2 从 `/ota/<filename>` 读暂存包（缺失或首次迁移回退 p1 旧路径），复制到 RAM 后立即卸载 p2，写入并恢复成功后清空 p2 上的暂存包与 `meta.json`；`build/bake-apps.sh` 断言同步为 8 处 `-t ext4 -o`。上传前错误文案改为 `OTA 暂存空间不足`。
  - 板端热修复（未重启）：部署新版 panel `16b0b07a16b75c3aa8d6716e78cb067e1bc373dcd8311ef93f2b8a8b4ec1e18d`、helper `d7139e6abf1acb7fd13fca8957dc7b79f74722ee5f896b65fbfeb3d3b1021bda`、OTA 脚本 `39ad7320cca302a01f82010750430ece4070e2a40653403cf8ede403b90457aa`；创建 `/mnt/firerouter-data/ota`（firerouter:firerouter 0750）；重建 `/boot/uInitrd-6.12.123-legacy-sunxi` 19,872,811 B，header CRC `cd1d64e8`、data CRC `35a2b166`、924 entries、内嵌脚本 `39ad7320…`，sync+drop_caches 回读一致，uInitrd 文件 sha256 `7f03c1817c539518d6d51bf3aaf8866d1da7e7a2aeffa93fda2f9378a627bfee`；旧版备份 `/var/backups/firerouter-ota-p2-20261220-173653/`。helper `ota-status` 返回 `free_bytes=4188364800`（约 3.9 GiB，来自 p2），`/healthz` 1.0.2 HTTP 200。
  - 测试：`go vet ./...`、`go test -count=1 ./...` 全通过；WSL 环回盘仿真 `logs/simulate-ota-p2-stage.sh` 通过（仅 p2 有暂存包、p1 无包：从 p2 读取→卸载→full 写入→恢复配置→p2 用户数据保留→p2 暂存包/meta 清零 0 字节→p2 分区表条目保留→`P2_STAGING_SIM_PASS`）。
  - 重建后的 1.0.2 镜像（`logs/build-image-1.0.2-p2.log`，`BUILD_EXIT=0`；旧 1.0.2 镜像已被覆盖，旧哈希作废）：
    - `.img`：2,146,435,072 B，sha256 `05e819d2b6d0299715541463d572e1d12b1521bdfa17b0fe10b25fc0447b4ad4`，md5 `e654371d4565c5c6072ee0168516803c`。
    - `.img.gz`（整盘 OTA 上传包）：807,278,654 B，sha256 `a4520d55ce1c3ef1f7b13c5dd096843c308ce3f773d38564c13b5186a96c0983`。
    - `.rootfs.img.gz`：806,911,021 B，sha256 `baa5d1e2ad52db788b35a12154fb5b2b2b9628597c475df338d41c213a2d4b1b`。
    - `.kernel.tar.gz`：96,716,471 B，sha256 `23b41830b75d94a6fe8182ab7cd3dc3628eb5492e2af0844caab41b29357ee7b`。
    - `.boot.img.gz`：350,541 B，sha256 `1c8fa5c8f5d8800ed234b542ebca21c1659740363b2ba0edf67494b753dce0d1`。
  - 离线挂载校验：内嵌 panel `16b0b07a…`（版本 1.0.2）、helper `d7139e6a…`、webdav `53b73245…`、OTA 脚本 `39ad7320…`；内嵌 `/boot/uInitrd` 16,783,037 B，header CRC `3598503c`、data CRC `6b513c6c`、422 entries、脚本 sha 同源码；全部 `sha256sum -c` 通过。注意：旧 1.0.2 包内嵌旧 initrd/panel（回退 p1 暂存），不要再用旧包升级；需使用本次重建后的包。
- **1.0.2 镜像首轮裁剪（2027-01-02）**：
  - 构建流程：`build/build-image.sh` 新增 `trim_rootfs`（bake-apps 之后执行）：移除 `/usr/lib/firmware/{qcom,ath12k,ath11k,rkwifi,intel}` 与根目录 `adsp.b*`；移除 `/usr/share/{doc,man,info,i18n}`、非英文 locale 目录、vim 的 `doc/tutor/lang`。保留 `brcm`（AP6330 WiFi/BT）、bluez、samba、面板/IoT/relayd、内核与模块、`/boot/uInitrd`、OTA 脚本及全部运行依赖。rootfs `du -smx`：1583 MiB -> 996 MiB（减少 587 MiB）。
  - 分区收缩修复：Ubuntu 22.04 e2fsprogs 1.46.5 的 `resize2fs -M` 对含 `flex_bg` 的 ext4 误报 `already 523008 blocks long. Nothing to do!`，导致镜像一直保持 2 GiB。第 5 步改为按 `Block count - Free blocks + 64 MiB` 留白、按 1 MiB 对齐计算目标块数并执行 `resize2fs -f <device> <target>`；p1 从 523008 blocks 缩到 240640 blocks（940 MiB），镜像文件 989,855,744 B（0.92 GiB）。
  - OTA 最小镜像下限：`panel/internal/ota/ota.go` 的 `MinImageBytes` 由 1 GiB 下调为 512 MiB（裁剪后镜像 0.92 GiB，低于旧 1 GiB 下限）；`panel/CONTRACT.md`、`panel/README.md` 同步为 512 MiB–4 GiB。面板按 1.0.2 重建：panel `116f2ed9d6f27353b2b3e80c2f028d703a75502e97a704ebd06ce82b000faee7`、helper `36655c7e5b450d828c68a8484ac3817041226ddffc3e6b8872c19faa1cae0c01`、webdav `12359512a73eff787c1b3a5188bb1aa96720daade58377e7aa4fd6587efe76f8`。板端仅热替换新版 panel 并重启 `firerouter-panel` 服务（active，`/healthz` version 1.0.2），未重启系统/未刷机。
  - 新产物（`E:\work\cca80\armbian\`，`logs/build-image-trim.log`，`BUILD_EXIT=0`；全部 `.sha256` 通过，`.img.gz` `gzip -t` 与解压后 sha256 一致）：
    - `.img`：**989,855,744 B（0.92 GiB，240640 blocks）**，sha256 `b271029e82523e177e0700be6a082c8229a86747ff21a9e7c32d9560137509e0`，md5 `6bf554315c4cd3c4716a5ea63eef2ee9`。
    - `.img.gz`（整盘 OTA 上传包）：**387,961,925 B（原 807,278,654 B，缩小约 52%）**，sha256 `0619df75891aca2fa3f689813a82ec57863da1937eed1fc0de8aab0e93da6ad1`。
    - `.rootfs.img.gz`：**387,621,517 B**，sha256 `7387d336d0ad9d882902b0d32e5635c1d79094e85c7fe5d0c2d48cb3cf887b45`。
    - `.kernel.tar.gz`：**96,719,467 B**，sha256 `0c3d6814b41680504aa3a8352e3cf71cdac56385d3eb91d6fdf06a4f974bdcd9`。
    - `.boot.img.gz`：**350,541 B**，sha256 `1c8fa5c8f5d8800ed234b542ebca21c1659740363b2ba0edf67494b753dce0d1`。
  - 校验：`go vet ./...`、`go test -count=1 ./...` 全通过；只读挂载断言 20 个关键文件齐全（brcm 蓝牙/WiFi、samba、brctl、hostapd、dnsmasq、bluetoothd、面板/IoT/relayd、OTA 钩子、内核/DTB/uInitrd）；裁剪目录确认移除；内嵌 `/boot/uInitrd` 16,783,636 B，header CRC `323291d8`、data CRC `99b536f0`、422 entries、内嵌 OTA 脚本 sha256 `39ad7320…` 与源码一致。未刷机/未重启，真机 OTA/启动效果待用户验证。
