# firerouter · Armbian 设备管理控制台

> 用户可见品牌为 **firerouter**，副标题统一为 **Armbian 设备管理控制台**。平台应用统一使用 `firerouter-*` 运行时命名空间（用户、路径、二进制、systemd 单元、环境变量 `FIREROUTER_*`）；板型差异由 `boards/<id>/profile.json` 与编译期 profile 注入控制，默认板型为全志 A80 Cubieboard4（`cubieboard4`）。

FireRouter 通用多板管理平台：Go 单二进制（`CGO_ENABLED=0`，仅额外依赖 `golang.org/x/net/webdav`）+ 内嵌 Vue3 PWA + 受限 root helper + 统一共享 WebDAV 服务 `firerouter-webdav`。默认板型 CC-A80（Cubieboard4，armv7l，2GB RAM / 7GB eMMC）采用 `wlan0 STA + relayd 伪桥 + br0:1 管理 IP` 拓扑；管理 IP 默认 `192.168.1.253/24`，可在「网络与 WiFi」页通过两阶段待确认（180 秒）+ 自动回滚安全修改（relayd 从 `/etc/firerouter/relayd.env` 动态读取当前管理 IP）。

- **访问地址**：
  - 管理面板：<http://192.168.1.253/>（**仅监听 80 端口**；8080 不监听、不保留旧入口跳转）
  - firerouterIoT 统一入口：<http://192.168.1.253/iot/devices>（`/iot`、`/iot/` 与旧 `/iot/#/login` 均落到面板 SPA `/iot/devices`；**单登录**：未登录访问 `/iot`、`/iot/`、`/iot/devices` 由面板 302 到 `/login?redirect=%2Fiot%2Fdevices`，面板登录一次后进入内嵌 firerouterIoT 视图，面板退出后立即重新要求登录。firerouterIoT 已内嵌进面板 SPA（侧栏“firerouterIoT”分组 + 磁贴桌面“IoT 网关”磁贴），80 端口不再提供独立 IoT 前端；旧独立 IoT 静态 URL `/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js/*` 无论是否登录均返回 404 JSON `not_found`（`Cache-Control: no-store`），不返回 SPA HTML、不 302。`/iot/api/*` 仍经面板会话门禁 + HMAC SSO 反代到本机回环 `127.0.0.1:8090`；`8090` 仅作 API/SSE 回环上游、不对外；8080 不监听）
- **默认账号**：面板 `admin` / `firerouter-admin`（首次登录后请在右上角修改密码；部署前可通过 `/etc/firerouter/panel/panel.env` 的 `FIREROUTER_ADMIN_PASSWORD` 指定首启密码）；IoT 不再单独登录：Web 页面由面板 SPA 提供，`/iot/api/*` 代理用面板会话向 IoT 注入 `X-FireRouter-User` / `X-FireRouter-Auth`（HMAC-SHA256），IoT 侧不再需要旧 IoT 账号/登录页；IoT 数据库与密码不在面板侧修改/重置。
- **管理面保护**：管理 IP（`br0:1`，当前 `192.168.1.253/24`）可在面板配置，走两阶段校验 + 180 秒自动回滚（systemd timer 独立触发，即使面板/旧地址失联也能恢复）；WiFi 与额外 IP 变更同样两阶段校验 + 120 秒自动回滚。relayd 的 systemd unit / pre / guard 从 `/etc/firerouter/relayd.env` 动态读取 `MGMT_IP`/`MGMT_CIDR`，不再写死 `.253`；relayd 伪桥规则仍不直接修改。
- **后台端口**：`firerouter-iot` 的 HTTP `8090` **仅监听 `127.0.0.1` 回环，不对外**，作为面板 `/iot/api/*`（含 SSE）反代的本机上游（公网/局域网用户入口只有面板 80 的内嵌 SPA 与 `/iot/api/*`）；旧 8090 控制台入口已移除，根路径不再提供独立 UI。MQTT `1883` 保持独立监听，不受面板迁到 80 的影响；8080 仍彻底关闭。

## 品牌与图标（firerouter）

- 用户可见品牌统一为 `firerouter`（登录页/侧栏字标 `fire` 暖橙渐变 + `router` 浅色），副标题统一为 `Armbian 设备管理控制台`；浏览器标题为 `firerouter · 页面名`（基础标题 `firerouter · Armbian 设备管理控制台`）。
- 品牌资产保留在 `docs/brand/`：`firerouter-mark.svg`（图标）、`firerouter-lockup.svg`、`firerouter-lockup.png`（1200×360）、`icon-512.png`（512×512）、`icon-192.png`（192×192）、`icon-180.png`（180×180）。
- 前端静态资产：`web/public/icons/firerouter-mark.svg`（登录页/侧栏 logo 与 SVG favicon）、`web/public/icons/icon-512.png`（512×512）、`icon-192.png`（192×192）、`icon-180.png`（180×180，apple-touch-icon）。
- `web/index.html` 标题/description/favicon/apple-touch 与 `web/public/manifest.webmanifest`（`name`/`short_name` = `firerouter`）已同步；`web/public/sw.js` 缓存名升级为 `firerouter-v1`，激活时清理旧 `firerouter-panel-*` 缓存，并且不拦截、不缓存 `/iot`、`/iot/`、`/iot/api/*`（面板 80 端口 `/iot/api/*` 直通反代与 SSE，页面由面板 SPA 提供）。
- **统一技术命名空间**：系统账号/组 `firerouter`、`firerouter-iot`、`firerouter-sso`；二进制 `firerouter-panel`、`firerouter-panel-helper`、`firerouter-webdav`、`firerouter-iot`、`firerouter-iot-helper`；路径 `/opt/firerouter/{panel,iot}`、`/etc/firerouter/{panel,iot,shares,ota}`、`/var/lib/firerouter/{panel,iot,ota,shares}`；systemd 单元 `firerouter-*.service`、`firerouter-relayd-guard.timer`；环境变量 `FIREROUTER_*`。硬件型号 `CC-A80` 仅作为默认板型名保留。旧 `cca80-*` 配置/数据由 `firerouter-panel-helper migrate-legacy`（启动单元 `firerouter-legacy-migrate.service` + 安装脚本）无损迁移；`CCA80_*` 环境变量保留只读兼容回退。

## 功能一览

| 模块 | 能力 |
|---|---|
| Web 磁贴桌面 / 鉴权 | 登录、HttpOnly Cookie 会话（12h）、Bearer 兼容、改密、按 IP 登录限速；登录页用户名 `type="text"` 与密码框统一盒模型（同宽高/字号/内边距/边框/圆角/背景/focus），标签左对齐、按钮同宽，桌面与 390px 移动端不溢出；登录成功后（默认 redirect `/`）先探测 `GET /api/setup/status`，`setup_required` 时跳 `/setup` 首启向导（探测异常不阻塞登录）；磁贴桌面聚合系统/网络/蓝牙/NatHub/代理/站点/音乐关键状态，并提供 **firerouterIoT** 磁贴（`/iot/devices`，同源 `GET /iot/api/healthz` 展示运行中/离线与版本号，失败优雅降级）；侧栏提供 `firerouterIoT` 分组（设备/规则/日志/设置/系统 5 个 SPA 入口）；「系统设置」作为可折叠分组，含子菜单「网络与 WiFi」「蓝牙」「⌨ SSH 配置」「✨ 初始化向导」「⤴ 固件升级」；侧栏另有顶层「🗂 共享管理」 |
| 首启初始化向导（`/setup`） | 通用镜像首次启动（网络未就绪）时自动进入的三步向导：① 管理员密码（提示默认 `admin / firerouter-admin`，可立即改密或跳过）；② **连接网络**（先选模式：WiFi 上行 STA + relayd，或 有线网口上行 + WiFi AP；AP+STA 并发与多网口路由模式按 profile 能力显示禁用说明；见下节“首启向导‘连接网络’与网络模式”）；③ 完成页按当前模式核对网络/管理地址/DHCP/服务状态，当前模式就绪且无待确认变更才能完成，支持重新检查/暂时跳过。`GET /api/setup/status`（鉴权）合并 helper `setup-status` 与 `setup-done` 标记返回 `helper_available/setup_required/setup_completed/wifi_configured/wifi_connected/ssid/wifi_ip/management_ip/management_cidr/setup_dhcp_active/relayd_active/network_mode/ap_*` 等；`POST /api/setup/complete`（鉴权+CSRF）幂等原子写 `<data>/setup-done`，返回 `{ok:true, setup_completed:true}`。网络已就绪且未完成向导时才弹向导 |
| 系统状态 | 主机、系统、内核、架构、uptime、负载、温度、内存/交换/磁盘、面板版本/PID、relayd/networkd/bluetooth/proxy 服务状态 |
| 设备配置 · WiFi | 状态（SSID/BSSID/信号/频段/IP/网关/DNS）；`iw` 扫描周边（扫描前自动 `ip link set wlan0 up`，通用首启下 wlan0 可能为 DOWN）；连接表单（支持隐藏 SSID）；两阶段确认/回滚；支持无 `wifis` 的通用首启 netplan 模板（保留 br0 静态管理 IP，自动补全 `wifis.wlan0` dhcp4/CN/DNS）；连接时先 `netplan generate` 候选校验 → 停 `firerouter-setup-dhcp.service` → `netplan apply` → 重置并后台重启 `relayd.service` → 最长约 30s 轮询 SSID+管理面（br0 CIDR/relayd/rules）校验；失败回滚，若回滚后仍无 WiFi 则停 relayd 并重启首启 DHCP；WiFi 未配置时 `extra-set`/`mgmt-set` 返回 `wifi_not_configured` |
| 设备配置 · 蓝牙 | 控制器状态、电源开关、扫描周边设备、已配对/已连接标记；**设备表操作列**：未配对显示「配对」，已配对未连接显示「连接」+「移除配对」，已连接显示「断开」+「移除配对」；按钮在控制器不可用/未开启/扫描中/操作中禁用，当前设备显示「处理中…」防重复点击；成功 toast 并用返回 `devices/status` 刷新，失败 `errToast` 展示后端原因；移除配对前 `confirm()` 确认。`POST /api/bluetooth/{pair,connect,disconnect,remove}`（body `{mac}`，auth/CSRF 同 power/scan）：MAC 必须 6 组十六进制（大小写兼容规范大写，拒绝空/非法/广播），非法 400 `invalid_argument`、控制器不可用/配对/连接/断开/移除失败 409 可读错误（不存在/未扫描 MAC 预检直接 409，不等 12s 超时）；helper `bt-pair` 先 `pairable on` 再 `bluetoothctl --agent NoInputNoOutput --timeout 12 pair`，不仅看退出码，解析输出 + `bluetoothctl info` 的 `Paired/Connected/Trusted` 判定成功，配对成功自动 `trust` 并返回 `status.paired:true`；需要输入配对码/人工确认的设备失败后按提示用 SSH `bluetoothctl` 交互配对；`Service.opMu` 串行化 Power/Scan/Pair/Connect/Disconnect/Remove。真实配对需用户用真实蓝牙设备在页面点击验证（自动化只用 mock 设备验证按钮，不配对未知设备） |
| 固件升级 · OTA（`/ota`） | **四种升级方式（2026-12-27）**：按上传文件名识别 `*.img.gz`=整盘（raw bootloader+MBR+p1）、`*.rootfs.img.gz`=仅 rootfs p1（保留 MBR/U-Boot）、`*.kernel.tar.gz`=仅内核（替换 `/boot` 内核/DTB/initrd 与 `/lib/modules/<rel>`，旧内核保留）、`*.boot.img.gz`=仅 bootloader（sector 16..8191，保留 MBR）；同一时间只保留一个暂存包，切换类型自动清理其他类型旧文件；整盘/rootfs 写前 `ota-snapshot`、写后 `ota-restore` 保留用户配置，kernel/boot 完全不改 rootfs 与配置、失败回滚并启动旧系统。以下为整盘模式细节：通过 Web 上传 `.img.gz` 固件包写入 eMMC：① 流式上传（最大 1.5 GiB，XHR 上传进度）到暂存目录：优先使用独立数据分区 p2 的 `/mnt/firerouter-data/ota/firmware.img.gz`（4 GB 级可用空间，重启后保留），目录不存在时回退 `/var/lib/firerouter/ota/firmware.img.gz`（p1 兼容布局），服务端流式 gunzip 校验大小（解压后 512 MiB–4 GiB）、MBR 0x55AA、p1 起点 8192/类型 0x83、ext4 魔数 0xEF53 + 卷标 `armbi_root`、gzip sha256 与解压后镜像 sha256/大小，失败保留旧暂存文件；② `/ota` 页面为一键升级：选择升级包后点击「升级」，前端自动上传并显示阶段进度（上传 %→板端解压校验 %→准备升级→重启中→写入中），校验通过后自动调用 `POST /api/ota/flash`（内部携带 `confirm:"UPGRADE"`，无需用户输入口令或手动确认/重启）；③ 面板写升级标记并约 1.5 秒后调用 helper `ota-reboot` 触发 `systemctl reboot --no-block`（`ota-arm` 在板端重算数 GB 暂存包 sha256，面板调用超时设为 6 分钟）；设备离线写入期间页面自动轮询等待，新系统上线并产生新的 `last_restore` 后自动跳到登录页并显示升级完成提示；④ initramfs `scripts/local-top/firerouter-ota` 在挂载根前动态识别 eMMC（扫描 `/sys/block/mmcblk*/device/type == MMC`，兼容 `mmcblk1`/`mmcblk2` 两种枚举，排除 SD 卡与 boot 分区），`mount -t ext4 -o ro` 挂 p1 只读（initramfs 的 klibc `mount` 不会自动探测文件系统，必须显式 `-t ext4`，否则挂载失败并跳过写盘）；随后若存在 p2 则只读挂载并从 `/ota/<filename>` 读取暂存包（缺失或旧布局回退 p1 `/var/lib/firerouter/ota/<filename>` 与旧路径）复制到 RAM，卸载 p2 暂存挂载后校验 sha256、用 `gzip -dc | dd of=<eMMC> bs=1048576` 流式写整盘校验与恢复完成后卸载并 `exit 0` 交回 initramfs-tools `switch_root` 直接启动新系统（不再依赖 initramfs 内 `reboot -f` 硬复位；实测该路径在 CC-A80 会卡在 `reboot: Restarting system`）；失败时把 pending 改名 `.failed` 并继续启动旧系统。**不丢配置（2026-12-27）**：initrd 除 `gzip/sha256sum` 外还拷入静态 `firerouter-panel-helper`；写盘前 `mount -t ext4 -o ro,noload` 挂旧 p1 只读并调用 `ota-snapshot --root <oldroot> --out /firerouter-ota-config.tar.gz` 把白名单用户配置快照到 RAM（快照 helper 缺失/失败则中止 OTA，不动 eMMC）；写盘后重新挂载新 p1 rw（最多重试 10×0.5s），调用 `ota-restore --root <newroot> --in <cfg>` 在新系统首次启动前恢复配置并写 `/var/lib/firerouter/ota/restore-result.json`；`ota-status` 返回 `last_restore`，`/ota` 页面展示上次恢复结果与边界。保留范围：WiFi/netplan、管理 IP/网络、面板账号与 `data.json`、root/共享用户账号表（旧 root 口令沿用、旧用户追加、新镜像新服务账号保留）、SSH 配置与 `/root/.ssh`、共享配置与 Samba passdb、IoT 配置与数据库、代理配置与核心（存在时）、NatHub/站点/音乐配置、蓝牙配对、有线 AP 模式 `hostapd.conf` 与 `firerouter-ap.service` 自启链接；**用户数据无损（独立数据分区 p2）**：eMMC 3 GiB 起划出 ext4 数据分区（卷标 `firerouter-data`）保存共享目录 `/srv/shares`、站点附件 `site/`、音乐音频 `music/`、备份 `backups/`、代理运行数据 `proxy/{configs,runtime}`；full/rootfs 只覆写前 2 GiB 系统区，p2 数据块不动；首次从旧单分区布局升级时 initramfs 离线 e2fsck+resize2fs 缩小旧 p1、改写 MBR 新增 p2、格式化并复制数据（pending 卷标保护中途失败可重来，unknown/重叠布局拒绝改动），之后升级直接复用，新系统启动时通过 `/etc/fstab` 挂载 p2 并把各数据目录 bind mount 回原路径（`ota-restore --data-mnt --data-uuid` 自动写入）；`restore-result.json` 增加 `data_preserved`/`data_mount`。新镜像自带 `sso.key`/`device.json`/`panel.env`/`initrd-ready` 保持新版。首次从旧版升级前需先热部署新版 panel/helper 与 initrd（`install-board.sh` 会安装 OTA hook/local-top——含 `e2fsck/resize2fs/mke2fs/tune2fs` 与 `mke2fs.conf`——并 `update-initramfs -u -k all`）。API：`GET /api/ota/status`（合并 helper `ota-status` 的 `supported/pending_armed/free_bytes/disk_bytes/last_restore` 与本地 staged meta）、`POST /api/ota/upload`（multipart 字段 `file`，可选 `?sha256=`）、`POST /api/ota/flash`（body `{sha256,img_sha256,confirm:"UPGRADE"}`；有未确认网络变更 409 `network_pending`）、`POST /api/ota/disarm`、`DELETE /api/ota/firmware`（已 arm 时 409 `ota_pending_armed`）。**单分区无 A/B 回滚**，页面明示断电/镜像异常风险；`supported=false`（旧镜像缺 initramfs 钩子）时显示提示并禁用上传。构建脚本自动生成 `.img.gz`、`.rootfs.img.gz`、`.kernel.tar.gz`、`.boot.img.gz` 及各自 `.sha256` 供上传 |
| 共享管理（`/shares`，Samba + WebDAV 统一配置） | **一次配置同时作用于 Samba（SMB）与 WebDAV**：统一用户（同一用户名/密码同时写入 Samba passdb 与 WebDAV Basic 认证）、统一共享目录（同一共享名即 SMB 共享名与 WebDAV URL 路径，同一 ACL 同时控制只读/读写）与协议开关（启用 Samba / 启用 WebDAV / WebDAV 端口默认 8081）。页面：协议与运行状态卡（Samba/WebDAV 支持/运行/启用徽章与不可用提示）、共享用户卡（添加/重置密码/删除，密码 ≥8 位两次确认、不回显）、共享目录卡（名称、路径、备注、按用户勾选无权限/只读/读写，自动生成默认路径 `/srv/shares/<名称>`，展示 `\\<host>\<共享名>` 与 `http://<host>:<端口>/<共享名>/` 地址）。配置存 `/etc/firerouter/shares/config.json`（root:root 0640，只存加盐 100000 次 SHA-256 密码哈希，不存明文）；helper 生成托管 `/etc/samba/smb.conf`（SMB2_02+、445 only、禁匿名/来宾、禁 symlink 跟随、`testparm` 预检、失败回滚配置并恢复旧服务）并在 `/etc/firerouter/shares/config.json` 配置变更后启用/重启或停用 `smbd.service`、`firerouter-webdav.service`；共享用户为受限系统账户（`firerouter-share` GECOS、nologin、无 home），冲突系统账户拒绝；`firerouter-webdav` 独立进程（默认端口 8081）按共享名路由、HTTP Basic 认证、只读用户仅允许 `OPTIONS/GET/HEAD/PROPFIND`、读写全方法，`os.OpenRoot` + 禁止符号链接防目录逃逸，配置热更新、禁用/损坏/缺失返回 503。API：`GET /api/shares/status`、`PUT /api/shares/settings`、`POST /api/shares/users`、`PUT|DELETE /api/shares/users/{username}`、`POST /api/shares`、`PUT|DELETE /api/shares/{id}`；helper：`share-init/share-status/share-settings-set/share-user-set/share-user-delete/share-set/share-delete`；镜像 `PACKAGES` 已加入 `samba samba-common-bin`，bake 初始化共享配置与托管 smb.conf 并 enable `smbd.service`、`firerouter-webdav.service` |
| SSH 配置（`/ssh`） | **镜像不预置任何 SSH 授权公钥**（构建时清空 `/root/.ssh` 及 `/home/*/.ssh/authorized_keys`，并删除仓库 `build/overlay/root/.ssh/authorized_keys`）。侧栏「系统设置 → ⌨ SSH 配置」：① 状态卡展示 sshd 是否可用、`ssh.service` 运行/开机自启、当前端口、配置是否由面板 drop-in 接管、root 登录策略/密码登录/公钥登录/root 密码是否已设置、SSH 主机密钥指纹、`/root/.ssh/authorized_keys` 公钥列表（类型/位数/SHA256 指纹/注释）；② 服务操作：启动 / 停止 / 重启 / 设为或取消开机自启；③ 配置表单：端口（1–65535，拒绝 80/1883/8090 冲突端口）、`PermitRootLogin`（`prohibit-password` 推荐 / `yes` / `no`）、`PasswordAuthentication`、`PubkeyAuthentication`；保存写入 `/etc/ssh/sshd_config.d/10-firerouter-panel.conf` → `sshd -t` 校验 → 失败自动恢复原配置 → 重启 `ssh.service`；未添加公钥且关闭密码登录、禁止 root 登录时页面给出登录风险提示；④ 授权公钥：粘贴多行标准 OpenSSH 公钥或上传 `.pub` 文件，严格校验类型/Base64/结构并计算 SHA256 指纹，重复自动跳过，删除前确认，文件写入 `/root/.ssh/authorized_keys`（目录 0700/文件 0600）；⑤ root 密码：8–128 位、两次确认，调用 `chpasswd` 更新（用于 SSH 密码登录/串口，不改面板密码，不回显不写日志）。API：`GET /api/ssh/status`、`PUT /api/ssh/config`、`POST/DELETE /api/ssh/authorized-keys`、`POST /api/ssh/service`、`POST /api/ssh/root-password`；helper：`ssh-status/ssh-config-set/ssh-authorized-add/ssh-authorized-remove/ssh-service/ssh-root-password` |
| 设备配置 · 网卡/IP | 接口/地址/路由/DNS/relayd 健康展示；**管理 IP（`br0` 主地址）独立配置卡**：显示当前管理 CIDR、可输入裸 IPv4（默认 `/24`）或跨网段 CIDR（如 `192.168.10.253/24`），保存后 180 秒两阶段确认（需从新地址访问面板登录并点击「确认保持」，否则自动回滚到原管理 IP）；`br0` 额外 IPv4 静态地址（0–4 个 CIDR，不能与当前管理 IP 重复、不重复）安全配置；两阶段确认 + 自动回滚 |
| NatHub 管理入口 | 配置 NatHub Web/API 地址、3s 连通性检测（状态/延迟/错误）、新窗口打开、可达时 iframe 内嵌 |
| 代理管理（类 v2rayN） | 订阅 URL 拉取 + 文本/base64 导入；vmess/vless/trojan/shadowsocks 必需、hysteria2/tuic 可选解析；节点增删改/激活/TCP 测速；分流规则（domain/domain_suffix/ip_cidr/port × direct/proxy/block）；生成 sing-box 与 xray 配置预览/落盘；启动/停止/重启（经受限 helper 写 systemd 单元）。**空库空状态安全**：`GET /api/proxy/overview` 的 `subscriptions`/`nodes`/`rules` 始终返回 `[]` 而非 `null`，前端 `Proxy.vue`/`Dashboard.vue` 再做数组归一化，空数据不会白屏；板端已安装 `sing-box 1.14.11` 与 `Xray 26.12.22`（armv7 单文件，见“代理核心”节） |
| 个人站点 | 页面（slug/title/发布态/HTML）CRUD；静态文件上传/列表/删除；公开访问 `/site/`、`/site/{slug}`、`/site-files/{name}`（支持 Range、安全响应头） |
| 音乐与自建电台 | 本地 `<data>/music` 与 USB 挂载曲库扫描（mp3/flac/wav/ogg/m4a/aac/opus，ID3v2 标签）；**浏览器上传音频到本地曲库**（按钮 + 拖拽、多选、上传进度、逐文件成败反馈；单文件 ≤100MB、单次 ≤20 个，文件名清洗/防穿越，同名自动加后缀，上传后立即入库）；曲目流（Range）；播放列表 CRUD/曲目管理；**自建电台（主入口）**：绑定一个/多个播放列表或全部曲库，顺序循环/随机/单曲循环，启停与持久化（重启自动恢复），服务端统一时间线（当前曲目/进度/下一首/待播队列/历史/听众数），多听众共享同一 MP3 连续流 `audio/mpeg`（ICY 名称/now-playing、自动下一首与循环、中途加入对齐）；公开入口 `/radio/:id/stream`、`stream.m3u`、`status`、HTML 播放页；非 MP3 曲目在创建/更新/启动时过滤并提示；浏览器全局播放条支持自建电台断流自动重连；原公网电台代理折叠为兼容入口；输出模式探测（浏览器 / USB 声卡 / 蓝牙 A2DP） |
| firerouterIoT（内嵌面板 SPA + `/iot/api/*` 反代与 SSO） | 取消 80 端口独立 IoT 前端，设备/规则/日志/设置/系统 5 视图内嵌为面板 Vue SPA 路由（`/iot/devices|rules|logs|settings|system`，品牌统一 `firerouterIoT`，`Layout.vue` 仅在 IoT 路由挂载 SSE，离开/`pagehide` 关闭、`pageshow.persisted` 重连，避免同源连接池耗尽）。`GET /iot`、`/iot/` 已登录 302 `/iot/devices`、未登录 302 `/login?redirect=%2Fiot%2Fdevices`（`no-store`）；真实 SPA 路由已登录 200 面板 HTML、未登录 302 面板登录；非 GET 非 API 真实路由 405 JSON（`Allow: GET`）。旧独立 IoT 静态路径 `/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js`、`/iot/js/`、`/iot/js/*`（含查询串）在泛匹配前按精确路由处理，**匿名/已登录、任意方法均直接 404 JSON** `{"error":{"code":"not_found","message":"旧独立 IoT 静态资源已下线，请使用面板入口"}}`，`Content-Type: application/json; charset=utf-8`、`Cache-Control: no-store`，不 302、不返回 SPA HTML、不连上游；面板 `GET /manifest.webmanifest` 仍 200 JSON（`name:"firerouter"`）。`/iot/api` 与 `/iot/api/*` 所有方法继续原样（不 StripPrefix、保留查询串）反向代理到 `http://127.0.0.1:8090`：**每个请求先校验面板会话**（`firerouter_session` Cookie 或面板 `Authorization: Bearer`）；未登录 API 返回 `401 {"error":{"code":"sso_required","message":"请先登录 firerouter"}}`（`no-store`），不连上游；已登录转发前剥除所有大小写伪造 `X-FireRouter-User`/`X-FireRouter-Auth`、`Authorization`（面板 Bearer 不透传）与 Cookie 中 `firerouteriot_session`，注入 `X-FireRouter-User: <面板会话用户名>` 与 `X-FireRouter-Auth: lowercase_hex(HMAC-SHA256(key, username))`；密钥取 `/etc/firerouter/sso.key`（64 位 hex，`root:firerouter-sso 0640`，可用 `FIREROUTER_IOT_SSO_KEY_FILE` 覆盖），密钥缺失/不可读/非法时 **fail-closed** 返回 `503 {"error":{"code":"sso_unavailable","message":"SSO 密钥不可用"}}`（不降级未鉴权透传、不回落旧 IoT 登录）。保留 SSE `FlushInterval=-1`、不压缩、上游不可达 `502 iot_unavailable`；面板 Cookie-only 登出后 `/iot` 页面立即 302 登录、`/iot/api/*` 401 |

## 多板通用平台（编译期 Board Profile）

平台应用不再硬编码 CC-A80：每块板子提供 `boards/<id>/profile.json`、`boards/<id>/image.env` 与可选 `boards/<id>/hook.sh`：

- **profile.json**：`id/display_name/arch/features{bluetooth,wifi,relayd,audio}/network/ota.boot_artifact` 等；panel/iot 构建时由 `build.ps1 -Board <id>`（或 `FIREROUTER_BOARD`）把 profile Base64 通过 `-ldflags -X ...BuildProfileB64=...` 注入二进制（`deviceprofile.Builtin()` / `boardprofile.Builtin()`），运行时仍可用 `/etc/firerouter/device.json` 与 `FIREROUTER_DEVICE_PROFILE` 覆盖。
- **image.env**：Armbian 基线、内核/DTS/DTB、交叉/qemu 包、OTA boot 扇区范围、输出镜像名等板级构建参数；`build/build-image.sh --board <id>` 读取。
- **hook.sh**：可选 `board_apply_kernel_patch`、`board_apply_dts_patch`、`board_post_bake` 钩子函数，平台脚本在对应阶段调用，不写板级分支。
- **功能裁剪**：`features.relayd=false` 时 `build-image.sh`/`build-image.ps1`/`bake-apps.sh` 不要求也不安装 relayd、hostapd、dnsmasq 与相关 systemd 单元。
- **旧命名空间迁移**：`migrate-legacy` 在开机早期（`Before=network-pre.target`）或热部署安装时把 `/etc/cca80-*`、`/var/lib/cca80-*`、`/etc/cca80/{setup-dnsmasq.conf,hostapd.conf}`、`/etc/default/cca80-{relayd,dhcp}`、旧 netplan/systemd 单元及数据合并到新路径，并保留未部署新单元对应的旧服务；新镜像另保留 `CCA80_*` 环境变量与 MQTT `cca80/<device>/...` 主题兼容。

## 多设备平台化（Phase 0，2026-12-27）

面板不再是“CC-A80 专用硬编码”，设备差异集中到 **device profile**，网络运行参数集中到 **统一网络设置**：

- **设备 profile**：仓库 `boards/cubieboard4/profile.json`，构建时安装到 `/etc/firerouter/device.json`（缺失/非法时回退内置 CC-A80 profile）。字段包含 `id/display_name/arch/features`、上行口（WiFi/以太网、接口名、可选固定网关）、LAN/桥接口、管理接口与标签、策略路由表号与 metric、首启 DHCP 默认值、netplan 文件名。代码：`panel/internal/deviceprofile`；环境变量 `FIREROUTER_DEVICE_PROFILE` 可覆盖路径。无 WiFi 的 profile 不阻塞首启向导，`setup_required` 基于 `network_ready` 而非强制 WiFi。
- **统一网络设置**：权威文件 `/etc/firerouter/panel/network.json`（`management_cidr`、`extra_addresses`、`dhcp_server{enabled,auto,start,end,gateway,dns}`）；由 helper 渲染出 `/etc/firerouter/relayd.env`、`/etc/firerouter/dhcp.env`、`/etc/firerouter/setup-dnsmasq.conf`、管理地址 drop-in `10-mgmt-label.conf` 与额外地址 drop-in `20-panel-extra.conf`。`panel/internal/networkcfg` 负责校验/迁移/渲染；旧镜像分散配置在首次读取时自动迁移。DHCP 语义：`enabled=false` 永不启动；`enabled=true,auto=true` 仅初始化期运行（`setup-done` 或需求 WiFi 的设备配置好 WiFi 后自动停止）；`enabled=true,auto=false` 显式常驻。改管理 IP 自动重算失效地址池；地址池不得包含网关、管理 IP 或额外静态 IP。
- **helper 新子命令**：`net-init [--mgmt-cidr CIDR] [--force]`（镜像 bake 调用，首次生成全部派生配置；已有设置默认保留）、`dhcp-set --enabled true|false [--start IP --end IP]`（临时 dnsmasq 语法校验 + 写文件 + 重启服务，失败回滚）、`dhcp-reconcile`（向导完成后收敛 auto DHCP）。`setup-status` 新增 `profile_id/profile_display_name/wifi_required/network_ready/management_interface/relayd_mode/dhcp_server`。
- **API/UI**：新增 `PUT /api/network/dhcp`（`{enabled,start?,end?}`），`GET /api/network/overview` 新增 `profile_id/profile_name/management_interface/management_label/bridge_interface/uplink_interface/wifi_interface/relayd_mode/dhcp_server` 及路由 `table` 字段；`/network` 增加 DHCP 服务器配置卡并动态显示管理接口/WiFi 卡；`/setup` 第二步顶部增加“管理地址与 DHCP”卡，WiFi 卡按 profile 能力显示，HTTPS/HTTP 管理地址切换仍为两阶段确认 + 自动回滚。
- **relayd 去硬编码**：`firerouter-relayd-pre.sh`/`firerouter-relayd-guard.sh`/`firerouter-mgmt-ip.sh`/`firerouter-setup-dhcp-pre.sh`/`firerouter-wifi-configured.sh`/`relayd.service` 全部从 `/etc/firerouter/relayd.env` 读取接口、表号、metric、管理标签、promisc、网关策略（`UPLINK_GATEWAY=from-dhcp` 时运行时读取上行默认路由）；静态 `relayd/setup-dnsmasq.conf` 已移除，改由 `networkcfg.RenderDNSMasq` 生成。
- **构建/部署**：`build/bake-apps.sh` 安装 profile 并通过 chroot `helper net-init` 生成网络配置与校验 dnsmasq；`panel/deploy/install-board.sh` 预检/postflight 对旧配置/未配置 WiFi/relayd inactive 仅告警不阻断。新增单测：`deviceprofile/profile_test.go`、`networkcfg/networkcfg_test.go`、helper dispatch 白名单与网络 API 集成测试。

## 首启向导“连接网络”与网络模式（2026-12-27）

首启向导第二步由“连接 WiFi”改为 **连接网络**，支持按设备能力选择工作模式；`/network` 页面同步提供模式与 AP 配置（两阶段确认，180 秒未确认自动回滚）：

- **WiFi 上行（STA + relayd）**：既有模式（`wifi_sta_relayd`）。`wlan0` 作 STA 连接上级 WiFi；当前 WiFi 芯片不支持 4 地址，下游网口经 relayd 3 地址伪桥共享上行。
- **有线网口上行 + WiFi AP**（`wired_ap`）：CC-A80 单网口设备可用。`eth0` 接上级路由器 LAN 口；`wlan0` 由新增 `firerouter-ap.service`（hostapd，`bridge=br0`）作为 AP 提供下游 SSID；`br0`（eth0+ccadummy0+wlan0）走 DHCP 从上游获取地址，管理静态 IP 仍绑定 br0（`10-mgmt-label.conf`）。切换到 AP 时移除 netplan `wifis` 块、设置 br0 `dhcp4: yes`、停 relayd、生成 `/etc/firerouter/hostapd.conf`（WPA2-PSK/CCMP，SSID 1–32 字节、密码 8–63 位可打印 ASCII、信道 1–13）；自动模式 DHCP 在 AP 模式下停用以免与上游冲突（显式常驻 DHCP 仍允许但 UI 警告冲突风险）。从 AP 切回 STA 通过 `wifi-connect` 自动完成（`RenderNetplanSTA` 恢复 br0 `dhcp4: no`，停用 AP 服务并重启 relayd）。
- **WiFi STA + AP 同时（AP+STA）**：**当前 CC-A80/AP6330 不支持**。实测 `iw dev wlan0 interface add uap0 type __ap` 返回 `Operation not supported (-95)`；板端固件 `brcmfmac-ap6330-sdio.bin 5.90.195.114` 无 `interface_create/apsta/mbss` 字符串，`brcmfmac4330-sdio.bin 5.90.195.89` 仅有 `apsta` 无 `interface_create`；Linux 6.12 brcmfmac 对 BCM4330 清 `BRCMF_FEAT_MBSS`，`add_iface` 走固件 `interface_create`。profile 中声明 `ap_sta_concurrent:false` 与说明；向导/网络页展示禁用卡片并说明原因（`iw list` 的 managed+AP 组合是驱动通用宣告，不能作为依据）。
- **路由模式（多网口 WAN/LAN 分流）**：当前 CC-A80 仅 1 个有线网口，只能使用有线 AP 模式；多网口设备后端路由模式（NAT/WAN-LAN）**尚未实现**，profile 暴露 `ethernet_ports`，UI 仅展示禁用卡片与说明（`router_mode_supported:false`）。
- **设备 profile 扩展**：`network.wifi{interface,sta,ap,ap_sta_concurrent,ap_sta_note,ap_channel_default,ap_channel_max,ap_country_code}` 与 `network.ethernet_ports`；缺失 `wifi` 块时保守回退为仅 STA。`networkcfg` 新增 `mode`、`wifi_ap{ssid,password,hidden,channel,country_code}`、`RenderHostAPD`、`RenderRelaydEnv` 的 `PANEL_NETWORK_MODE`；helper 新增 `net-mode-set`（仅 `wired_ap`，校验→备份 netplan/network.json/relayd.env/dhcp.env/dnsmasq/hostapd→临时 netplan 校验→写配置→arm 180s 回滚 timer→停 relayd/自动 DHCP→netplan apply→对齐桥 MAC→启动 `firerouter-ap.service`→等待 active+管理地址+`iw` type AP→失败自动回滚）。`wifi-status`/`setup-status` 增加 `network_mode/ap_*/supported_modes/wifi_ap_supported/ap_sta_supported/ap_sta_note/ethernet_ports/...`。
- **API/UI**：新增 `POST /api/network/mode` body `{mode:"wired_ap",ssid,password,hidden?,channel?}`（SSID/密码/信道校验，信道 1–13；`wifi_ap_unsupported/wired_port_missing/ap_unsupported` → 409），pending `action:"mode"` 复用确认/回滚/倒计时；`GET /api/network/overview` 增加 `network_mode/ap_supported/ap_sta_supported/ap_sta_note/ap_active/ap_configured/ap_ssid/ap_channel/ap_hidden/ethernet_ports`。`/setup` 第二步模式选择卡片（WiFi 上行 relayd / 有线网口上行 + AP / AP+STA 禁用说明 / 路由模式禁用说明）+ 对应状态与表单（WiFi 表单或 AP SSID/密码/信道/隐藏表单）+ 管理地址与 DHCP 卡；`/network` 增加网络模式与 AP 配置卡，WiFi 状态/连接卡在 AP 模式下切换为 AP 状态与「切换到 WiFi STA（relayd）」表单。
- **构建**：`build/build-image.sh` PACKAGES 增加 `hostapd`；`build/bake-apps.sh` 安装 `firerouter-ap.service`/`firerouter-ap-pre.sh`、断言 `/usr/sbin/hostapd` 存在、禁用 `firerouter-ap.service` 并 mask 发行版 `hostapd.service`；`firerouter-mgmt-ip.service` 在 `firerouter-ap.service` 之前执行，`firerouter-ap.service` After/Wants `firerouter-mgmt-ip.service`。**尚未在开发板实机验证 AP 模式（切换会断开当前唯一 WiFi SSH 链路，需网口直连/串口配合，刷机或重启需授权）**。

## 架构

```
浏览器 (Vue3 PWA, 嵌入二进制)
        │  HTTP :80（仅 80；Cookie/Bearer 鉴权）
        ▼
firerouter-panel (Go, user=cca80, systemd AmbientCapabilities=CAP_NET_BIND_SERVICE, 无 CGO, 常驻 RSS <30MB)
  ├── /iot/api/*  ──原样反向代理（不 StripPrefix，SSE flush）──► http://127.0.0.1:8090（firerouter-iot：本机回环上游，保留 API/SSE；MQTT 1883 独立）
  ├── /iot、/iot/* 页面 ── 面板 SPA（内嵌 firerouterIoT）；旧独立静态 URL 精确 404 JSON
  ├── internal/app        路由、鉴权中间件、处理器、静态 PWA、公开站点、IoT 反代
  ├── internal/store      data.json 原子持久化（0600）、密码哈希
  ├── internal/proxy      分享链接解析、订阅/节点/规则、sing-box/xray 配置生成、测速
  ├── internal/music      曲库扫描/ID3、上传落盘、Range 流、播放列表、自建电台调度/MP3 探测/连续流、公网电台反代（兼容）、输出探测
  ├── internal/site       页面/文件校验与存储
  ├── internal/netcfg / bluetooth / nathub / sysinfo / ota / sshcfg
  ├── internal/sharecfg   统一共享配置模型/校验/密码哈希/托管 smb.conf 渲染
  ├── internal/shares     面板共享服务（串行化调用 helper share-*）
  ├── internal/sharedav   统一共享 WebDAV 服务（Basic 认证/ACL/安全文件系统）
  └── helperclient ── sudo -n ──► /usr/local/libexec/firerouter-panel-helper (root, 受限子命令)
                                      ├── netplan 校验/两阶段 apply/自动回滚（wifi/extra 120s，mgmt 180s；systemd-run AccuracySec=1s）
                                      ├── 管理 IP（mgmt-set）：动态读写 10-mgmt-label.conf + /etc/firerouter/relayd.env，networkctl reload + 重启 relayd 并校验
                                      ├── networkd 额外地址 drop-in（通用校验 + 与当前管理 IP 冲突检查）+ 校验回滚
                                      ├── iw / wpa_cli / bluetoothctl
                                      ├── proxy systemd 单元管理
                                      ├── OTA（ota-status/ota-arm/ota-disarm/ota-reboot/ota-snapshot/ota-restore/ota-kernel-apply/ota-boot-apply）：校验暂存固件 sha256、按 full/rootfs/kernel/boot 写 /etc/firerouter/ota/pending、解除标记、触发重启；initramfs 对 full/rootfs 写盘前快照用户配置（白名单 tar.gz 至 RAM）、写盘后在新 rootfs 恢复（账号表合并）并写 restore-result.json；kernel/boot 只替换对应组件、保留配置并清理 pending 标记
                                      ├── SSH（ssh-status/ssh-config-set/ssh-authorized-add/ssh-authorized-remove/ssh-service/ssh-root-password）：读取有效 sshd 配置与主机密钥、校验并写入 10-firerouter-panel.conf（sshd -t 失败回滚并重启 ssh.service）、管理 /root/.ssh/authorized_keys、启停/自启 ssh.service、chpasswd 设置 root 密码
                                      └── 共享管理（share-init/share-status/share-settings-set/share-user-set/share-user-delete/share-set/share-delete）：统一 config.json（只存加盐哈希）、托管 smb.conf + testparm 预检、受限 Unix/Samba 账户、按 ACL 渲染 smb.conf、启停/重启 smbd.service 与 firerouter-webdav.service，失败回滚配置与服务
```

- **数据目录**：`/var/lib/firerouter/panel`（属主 `cca80:cca80`）：
  - `data.json`：账号哈希、NatHub、代理订阅/节点/规则、站点页面、播放列表、自建电台（`music.stations`）、旧公网电台（`music.radios`，兼容）、输出偏好
  - `site/files/`：站点静态文件
  - `music/`：本地曲库（含浏览器上传的音频文件）
  - `proxy/configs/`、`proxy/runtime/`：生成配置与运行配置
  - `backups/`：网络变更备份（`net-<id>/`）、共享配置变更备份（`shares/<时间戳>/`）与安装备份
- **共享配置**：`/etc/firerouter/shares/config.json`（`root:root 0640`，统一用户/Samba+WebDAV 共享目录/ACL）；默认共享根目录 `/srv/shares`；托管 `/etc/samba/smb.conf`；WebDAV 服务单元 `firerouter-webdav.service`（`/opt/firerouter/panel/firerouter-webdav`，默认监听 8081）。
- **代码结构**：见 `CONTRACT.md`；核心接口契约（请求/响应/错误码/helper 协议）均记录在 `CONTRACT.md`。
- **安全**：
  - 面板以普通用户 `cca80` 运行；仅通过 systemd `AmbientCapabilities=CAP_NET_BIND_SERVICE` 获得绑定 80 端口的能力（不设 `CapabilityBoundingSet`，避免影响经 sudo 调用的受限 helper）；sudoers 仅放行精确 helper 路径；
  - helper 对子命令与参数白名单校验，所有外部命令参数直传、无 shell 拼接；
  - 密码随机盐 + 100000 次 SHA-256 迭代；会话内存存储，重启失效；
  - 站点页面/文件名校验、大小上限、CSP/nosniff；代理配置 0600；
  - `/api/**` 除登录外全部鉴权；公开范围仅 `/healthz`、`/`（前端壳）、`/site/**`、`/site-files/**`、`/assets/**`、`/icons/**`、`/manifest.webmanifest`、`/sw.js`。`/iot` 与 `/iot/**` 不走面板 `/api/**` 中间件，但由 `/iot` 代理自身做面板会话门禁与 SSO HMAC 注入（未登录不转发到上游）；
  - 面板进程 `firerouter-panel.service` 增加 `SupplementaryGroups=firerouter-sso` 以只读方式读取 `/etc/firerouter/sso.key`（`root:firerouter-sso 0640`，64 位 hex，由 IoT 侧创建；`install-board.sh` 幂等确保 `firerouter-sso` 组存在并加入 `cca80`、目录 `0755`，文件不存在时以 `set -C`/noclobber 原子生成，已有 key 永不覆盖）；密钥不可用时 fail-closed 503，不回退未鉴权透传。

## 目录

```
panel/
├── cmd/firerouter-panel/            面板服务入口
├── cmd/firerouter-panel-helper/     受限 root helper 入口
├── cmd/firerouter-webdav/           统一共享 WebDAV 服务入口
├── internal/                   后端各模块（含 Go 单测 *_test.go）
├── web/                        Vue3 + Vite PWA 前端源码，构建产物 web/dist 嵌入二进制
├── tests/                      黑盒集成/契约测试（node:test）
├── deploy/                     systemd 单元、sudoers、panel.env 模板、install-board.sh
├── scripts/                    构建/部署/板端探测与验收脚本
├── docs/                       验收报告等
├── CONTRACT.md                 总工定稿接口契约
└── README.md
```

## 构建

前置（Windows 开发机/WSL 均可）：Go 1.27+、Node 24+、npm（前端依赖 vue 3.5 / vue-router 4.6 / vite 6.4）。

```powershell
# 一键构建（前端 → Windows 测试二进制 → linux/arm/v7 面板、helper 与 firerouter-webdav → 部署 staging）
powershell -ExecutionPolicy Bypass -File E:\work\cca80\panel\scripts\build.ps1 -Version 1.0.2 -Board cubieboard4
```

或手动：

```bash
cd web && npm install && npm run build && cd ..
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-s -w -X main.version=1.0.2" -o dist/firerouter-panel ./cmd/firerouter-panel
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-s -w" -o dist/firerouter-panel-helper ./cmd/firerouter-panel-helper
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-s -w" -o dist/firerouter-webdav ./cmd/firerouter-webdav
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=1.0.2" -o dist/firerouter-panel.exe ./cmd/firerouter-panel
```

## 测试

```powershell
# 后端单测 + vet
& "C:\Program Files\Go\bin\go.exe" test -count=1 ./...
& "C:\Program Files\Go\bin\go.exe" vet ./...

# 黑盒集成/契约测试（自动起临时面板进程，fake helper，不依赖外网）
$env:FIREROUTER_BIN = "E:\work\cca80\panel\dist\firerouter-panel.exe"
& "C:\Program Files\nodejs\node.exe" --test tests/intg-api.test.cjs

# 前端字节单位换算回归测试（系统状态页 内存/磁盘 显示）
& "C:\Program Files\nodejs\node.exe" --test tests/format.test.mjs
```

已部署板端的真机验收（2026-12-26 最新一轮（蓝牙页面配对/连接/断开/移除 + firerouterIoT 内嵌 + 旧独立 IoT 静态 URL 404 + 管理 IP 可配置）：Go 单测全部 ok、`go vet` 无告警；黑盒集成 17/17；80 端口 + `/iot` SSO/legacy 静态 404 专项 48/48；浏览器 UI 验收 42/42 `fail=0`、`consoleErrors=[]`（`expectedLegacyProbes=3`）；蓝牙板端验证：非法/广播/空 MAC 400、未知 MAC 的 pair/connect/disconnect/remove 均快速 409 可读错误且不改变配对状态；管理 IP 真机流程 A（同网段 `.253↔.252` 确认保持）与流程 B（不确认等待 180s systemd timer 自动回滚）均通过；跨网段 `192.168.10.253/24` 仅单测/校验通过并在报告注明豁免；真实蓝牙配对需用户用真实设备在页面点击验证。详见 `docs/acceptance-report.md` 6.9/6.10/6.11/6.12 节。验收脚本默认 URL 均为 `http://192.168.1.253`，可用 `FIREROUTER_BASE` / `-Base` / `FIREROUTER_HOST` 覆盖；面板账号默认 admin / firerouter-admin 可用 `FIREROUTER_USER`/`FIREROUTER_PASS` 覆盖，不重置密码）：

```powershell
# 80 端口单入口 + /iot SSO/legacy 静态 404 专项（未登录 /iot 302 面板登录、/iot/api/* 401 sso_required、旧 /iot/manifest.webmanifest|sw.js|styles.css|favicon.svg|js/app.js 无论登录均 404 JSON 且 no-store、已登录 /iot/devices 200 面板 SPA、面板 /manifest.webmanifest 200 JSON、SSE hello、Cookie-only 登出后 302/401、8080 无监听、8090 外部拒绝、MQTT 1883 可达、构建产物无 8080/8090 入口）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\accept-port80-live.mjs

# 真机 API 验收（默认账号 admin / firerouter-admin；电台流用例需板端 127.0.0.1:18099 临时上游）
powershell -ExecutionPolicy Bypass -File E:\work\cca80\panel\scripts\accept-live.ps1

# 音乐上传真机验收（登录→multipart 多文件上传→曲库出现→Range/完整流播放→同名后缀→非法拒绝）
# 如已改默认密码，用 $env:FIREROUTER_PASS 传入当前密码；不会重置密码
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\accept-upload-live.mjs

# 自建电台真机验收（上传 3 首真实 MP3→建歌单→建电台→两路并发流/自动下一首/循环/历史/Chrome 自动续播与截图）
# 依赖 @breezystack/lamejs（默认 C:\Users\Administrator\AppData\Local\Temp\cca80-lame\node_modules\@breezystack\lamejs\dist\lamejs.js，可用 FIREROUTER_LAMEJS 覆盖）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\accept-station-live.mjs

# 无头 Chrome UI 验收（当前 42/42：面板 7 路由 + 内嵌 /iot 设备/规则/日志/设置/系统 视图 + 品牌/登录/退出/SSE 连接池回归 + 管理 IP 配置卡/额外 IP 新提示/旧“受保护不可填写”消失断言 + 匿名与已登录旧 IoT 静态 URL 404 JSON/面板 manifest 200 JSON + 蓝牙设备操作列（CDP mock 三态设备断言 配对/连接/断开/移除配对 按钮与说明文案、390px 页面不溢出）；输出 docs/ui-dashboard.png、ui-login.png、ui-login-mobile.png、ui-network.png、ui-iot-devices.png、ui-iot-devices-mobile.png、ui-iot-rules.png、ui-iot-settings.png）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-smoke.mjs

# 首启向导专项本地 UI 验收（9/9；自动起隔离 panel.exe + fake helper，FIREROUTER_FAKE_WIFI_CONFIGURED=0 模拟首启无 WiFi；真实无头 Chrome 从 /login 提交 → 自动跳 /setup：第 1 步改密/跳过、第 2 步 WiFi 表单/首启 DHCP 提示、390px 无页面溢出、直接刷新仍留在向导；输出 dist/ui-setup-step1.png、ui-setup-step2.png）
$env:FIREROUTER_BIN = "E:\work\cca80\panel\dist\firerouter-panel.exe"
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-setup-smoke.mjs

# 固件升级 OTA 专项本地 UI 验收（10/10；隔离 panel.exe + 临时 OTA 目录 + fake helper；真实无头 Chrome：/ota 渲染支持状态/空间/风险提示、非法 .img.gz 上传报错、合法合成 .img.gz 上传后展示暂存 sha 并可点写入、确认弹窗 UPGRADE 门禁/取消不触发 ota-arm、390px 弹窗与页面不溢出、不支持状态警告并禁用上传；输出 dist/ui-ota.png、ui-ota-mobile.png）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-ota-smoke.mjs

# SSH 配置专项本地 UI 验收（14/14；隔离 panel.exe + 持久 fake SSH state；真实无头 Chrome：/ssh 初始状态/空公钥/主机指纹/系统设置子菜单、修改端口与登录方式保存、端口 80 报错且生效配置不变、添加/重复/删除公钥（含指纹校验与删除确认）、root 密码不一致拦截与设置成功、服务启停/开机自启、390px 无页面溢出且公钥表格内部滚动、不支持 sshd 时禁用控件；输出 dist/ui-ssh.png、ui-ssh-mobile.png）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-ssh-smoke.mjs

# 共享管理专项本地 UI 验收（17/17；隔离 panel.exe + 持久 fake 共享 state；真实无头 Chrome：/shares 初始状态、协议设置保存/保留端口 80 拦截、用户添加/密码不一致/重复/重置、共享新建默认路径/URL/ACL/重名/编辑、删除用户与共享确认、390px 页面无溢出且表格内部滚动、Samba/WebDAV 均不可用状态禁用控件；输出 dist/ui-shares.png、ui-shares-mobile.png）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-shares-smoke.mjs
```

首启向导/通用镜像一轮（2026-12-26 晚）：`go vet ./...` 0 告警；`go test -count=1 ./...` 全包通过（含新增 `TestSetupStatusDispatchAllowed` 回归 helper 白名单）；黑盒集成 `tests/intg-api.test.cjs` **19/19**（setup 首启状态/幂等 complete/已配置 WiFi 不触发向导，以及既有 wifi/蓝牙/代理等）；本地首启向导 UI 专项 `scripts/ui-setup-smoke.mjs` **9/9**（发现并修复两处真实问题：① `helper.go` 外层白名单漏 `setup-status` 导致实机 `/api/setup/status` 必然 502；② Setup 首屏在较慢的 `wifiStatus` 返回后把用户已点的“跳过”重置回第 1 步）；`scripts/ui-smoke.mjs` 已新增 `/setup` 首启 mock 用例（1 条路由渲染 + 1 条向导步骤/390px），但本轮未在开发板重跑（开发板上仍是旧二进制，且 WSL 当前 SSH 密钥被板端拒绝，未部署），历史 42/42 为上一轮结果。新镜像离线校验与 sha256 见 `../Armbian迁移记录.md` §8；该轮未刷机，后续最新镜像已刷入 eMMC 待冷启动，首启向导真机验证仍待冷启动后执行。

固件升级 OTA 一轮（2026-12-26 晚，未部署到开发板、未刷机）：`go vet ./...` 0 告警；`go test -count=1 ./...` 全包通过（新增 `internal/ota/ota_test.go` 与 helper OTA 白名单/参数校验单测）；黑盒集成 `tests/intg-api.test.cjs` **22/22**（含 OTA 未登录 5 端点 401、上传校验/flash 口令与 helper 参数/延迟 `ota-reboot`/disarm/delete、不支持与 armed 拒绝）；本地 OTA UI 专项 `scripts/ui-ota-smoke.mjs` **10/10**（真实无头 Chrome：/ota 渲染、非法与合法 `.img.gz` 上传、暂存 sha 展示、确认弹窗必须输入 `UPGRADE`/取消不 arm、390px 不溢出、不支持状态禁用上传）；首启向导回归 `scripts/ui-setup-smoke.mjs` **9/9**；`tests/format.test.mjs` 2/2；initramfs `scripts/local-top/firerouter-ota` 在 WSL loop 设备模拟 3 场景（正常流式写整盘+新 rootfs 标记+ram 文件截断、gz sha 不符移除 pending 不改盘、无 pending no-op）通过；`panel/scripts/build.ps1` 成功（ARM panel 10,879,136B / helper 3,604,640B / Windows exe 11,466,752B）；新镜像 `build-image.ps1` 成功并在 chroot 校验 `helper ota-status` 为 `supported=true`，离线校验 `/boot/uInitrd` 包含 `scripts/local-top/firerouter-ota` 与 `gzip/sha256sum/umount/dd`、initrd 内 gzip/sha256sum 经 qemu 实跑通过、initrd 无 `rm/tr/chmod` 而脚本不依赖它们；镜像内 `/var/lib/firerouter/ota` 为 `cca80:cca80 0750`、无 pending；自动生成的 `.img.gz` 745,311,586B（sha256 `e8c76518…`，解压后 sha256 与 `.img` `f8786061…` 一致）；新镜像 sha256 见 `../Armbian迁移记录.md`。**未在真机执行 OTA 升级**（该版构建之后又合入动态 eMMC 修复并重建，当前最新镜像已刷入 eMMC 待冷启动；单分区无 A/B，冷启动后通过页面实际上传升级验证；断电风险已写入页面与文档）。

SSH 配置/清除预置公钥一轮（2026-12-27 凌晨，未部署到开发板、未刷机）：按用户要求「固件镜像内不要存在 `build/overlay/root/.ssh/authorized_keys`，Web 增加系统设置下 SSH 配置」：① `build/bake-apps.sh` 新增 2.5 节清空镜像 `/root/.ssh` 与 `/home/*/.ssh/authorized_keys`、断言无残留与 `/root/.ssh` 不存在、断言 `sshd_config` 在全局选项前 `Include /etc/ssh/sshd_config.d/*.conf`、`/usr/sbin/sshd` 存在，并运行 chroot helper `ssh-status` 断言 `supported=true` 且 `authorized_keys=[]`；② 删除仓库 `build/overlay/root/.ssh/authorized_keys`（`git rm`），`build/02-rootfs.sh` 改为 `rm -rf $B/overlay/root/.ssh` 不再 chmod 缺失文件；③ 新增 `internal/sshcfg`、`handlers_ssh.go`、helper `ssh_common.go`/`ssh_linux.go` 与前端 `Ssh.vue`（侧栏系统设置子菜单 SSH 配置）；④ 新增 `ssh_common_test.go` 单测与 `dispatch_test.go` 白名单回归（覆盖端口/保留端口、`PermitRootLogin` 归一化、drop-in 格式、`sshd -T` 解析、root 密码校验、Ed25519 公钥解析/指纹/非法输入拒绝）。测试：`go vet ./...` 0 告警；`go test -count=1 ./...` 全包通过；黑盒集成 `tests/intg-api.test.cjs` **24/24**（新增 2 项 SSH：6 端点未登录 401、非法端口/缺布尔/非法 PermitRootLogin/非法公钥/短密码本地 400 不调用 helper、合法保存/添加/重复跳过/删除/启停/自启/root 密码参数精确断言与状态持久化、`ssh_validation_failed`→409、响应与 helper 日志不含明文密码；不支持 sshd 状态 409 `ssh_unsupported`）；本地 SSH UI 专项 `scripts/ui-ssh-smoke.mjs` **14/14**（真实无头 Chrome：/ssh 初始状态/空公钥/主机指纹/系统设置导航、保存端口 2222+仅公钥+关闭密码登录、端口 80 报错且生效配置不变、添加/重复/删除公钥（删除确认含指纹）、root 密码不一致拦截与设置成功、服务停止/启动/取消自启/启用自启、390px 无页面溢出且公钥表格内部滚动、不支持 sshd 禁用控件；截图 `dist/ui-ssh.png`、`ui-ssh-mobile.png`）；OTA 回归 `ui-ota-smoke` **10/10**、首启向导回归 `ui-setup-smoke` **9/9**、`format.test.mjs` 2/2；新镜像构建与离线校验见 `../Armbian迁移记录.md`。**未在开发板真实测试 SSH 登录/改端口/改密码**：新镜像（含 SSH 页、去预置公钥、OTA 动态识别 eMMC）已于 2026-12-26 刷入板端 eMMC 并通过回读 md5 校验（`FLASH_OK`），**尚未断电冷启动**；新镜像离线 chroot 已验证 `ssh-status supported=true`、无 authorized_keys、sshd 接受面板 drop-in 配置；真实 SSH 登录/首启向导/真机 OTA 需冷启动后验证（见 `../Armbian迁移记录.md` 最新段与 `docs/acceptance-report.md` 6.16）。

多模式 OTA（2026-12-27，按分区/组件升级，未真机 OTA）：`full`（`.img.gz` 整盘）、`rootfs`（`.rootfs.img.gz` 只写 p1，保留 MBR 与 raw U-Boot 区）、`kernel`（`.kernel.tar.gz` 只替换 `/boot` 与 `/lib/modules/<rel>`，旧内核保留，符号链接原子切换）、`boot`（`.boot.img.gz` 只写 sector 16..8191，保留 sector 0 MBR）；`full/rootfs` 继续写前快照/写后恢复配置，`kernel/boot` 不改 rootfs/配置且成功后把 pending 改名 `pending.done`。测试：`go vet ./...` 0 告警、`go test -count=1 ./...` 全包通过；`logs/simulate-ota-modes.sh` 在 WSL loop 设备上覆盖 R1（仅 rootfs 保留 U-Boot/MBR/配置）、K1/K2（内核成功/坏包回滚）、B1/B2（bootloader 成功/坏包拒绝）全部通过（`SIMULATE_OTA_MODES_OK`），既有整盘仿真 `logs/simulate-ota-preserve.sh` 通过；`tests/intg-api.test.cjs` **29/29**、`scripts/ui-ota-smoke.mjs` **10/10**；`panel/scripts/build.ps1` 构建成功。镜像与组件包哈希见 `../Armbian迁移记录.md` 最新段与 `docs/acceptance-report.md` 6.20。

共享管理（Samba + WebDAV 统一配置）一轮（2026-12-26 深夜，未部署到开发板、未刷机）：新增 `internal/sharecfg`、`internal/sharedav`、`cmd/firerouter-webdav`、`internal/shares`、`handlers_shares.go`、helper `share_linux.go`（7 个子命令）、`Shares.vue` 与 `api.js/router/Layout/Dashboard` 入口；`build.ps1` 构建并校验 `firerouter-webdav`（ELF32 ARM），`build-image.sh` 的 `PACKAGES` 加入 `samba samba-common-bin`，`bake-apps.sh` 安装 webdav/unit、创建 `/etc/firerouter/shares` 与 `/srv/shares`、chroot `share-init`/`share-status` 断言、托管 smb.conf 断言并 enable `firerouter-webdav.service` 与 `smbd.service`，`install-board.sh` 同步 webdav/初始化/按配置启停服务。测试：`go vet ./...` 0 告警；`go test -count=1 ./...` 全包通过（含 `sharecfg`、`sharedav`、helper 白名单/参数校验）；黑盒集成 `tests/intg-api.test.cjs` **26/26**（新增 2 个 shares 用例）；本地共享管理 UI 专项 `scripts/ui-shares-smoke.mjs` **17/17**（真实无头 Chrome：初始状态、协议保存、端口 80 拦截、用户添加/重复/重置密码、共享默认路径/URL/ACL/重名/编辑/删除、删除用户同步 ACL、390px 无溢出且表格内部滚动、不支持状态禁用控件；截图 `dist/ui-shares.png`、`ui-shares-mobile.png`）。**离线 chroot 真实行为验证（qemu-arm，WSL）**：在挂载的镜像 rootfs 内用 fake `systemctl` 驱动 helper 完整 CRUD 成功；`pdbedit -L` 显示 `alice:1000:firerouter-share`/`bob:1001:firerouter-share`；`testparm -s` 通过；`firerouter-webdav` 真实进程验证 401 未认证、alice PROPFIND 207、alice PUT 201 + GET 200、bob（只读）GET 200 但 PUT/DELETE 403、`../` 穿越 404、符号链接文件 GET 404；`smbd` 真实进程（因 WSL 宿主 445 被占用，仅测试副本改 `smb ports=1445`）用 `smbclient -m SMB3` 验证 alice put/get 成功、bob get 成功但 put `NT_STATUS_ACCESS_DENIED`、错误密码 `NT_STATUS_LOGON_FAILURE`、落盘文件为 root:root 0664。构建期发现并修复：Debian trixie 的 `smbpasswd`/`pdbedit` 位于 `/usr/bin`（非 `/usr/sbin`），`build-image.sh`/`bake-apps.sh` 断言改为两路径兼容（helper `findShareTool` 原本已兼容）。新镜像离线校验/哈希见 `../Armbian迁移记录.md`；真机 Samba 445 访问与 WebDAV 8081 访问待刷机冷启动后验证。

## 部署到 CC-A80

前置：WSL Ubuntu-22.04 中 `root@<当前管理 IP>` 免密 SSH 可用（部署前可通过 `$env:FIREROUTER_HOST` 或 `deploy.ps1 -TargetHost` 覆盖，默认 `192.168.1.253`）；板端已运行 relayd 且 `br0` 持有当前管理 CIDR（从 `/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf` 或 `/etc/firerouter/relayd.env` 动态读取，不再写死 `.253`）。

```powershell
powershell -ExecutionPolicy Bypass -File E:\work\cca80\panel\scripts\deploy.ps1 -Version 1.0.2
# 或跳过重构建： scripts\deploy.ps1 -SkipBuild
# 改了管理 IP 后： $env:FIREROUTER_HOST = "192.168.10.253"; scripts\deploy.ps1 -SkipBuild
# 或： scripts\deploy.ps1 -SkipBuild -TargetHost 192.168.10.253
```

部署脚本会：校验管理面 → 流式上传 staging → 板端安装脚本：
1. 预检从 `10-mgmt-label.conf`（回退 `/etc/firerouter/relayd.env`）读取当前管理 CIDR，校验 `br0` 上存在该 CIDR 与 `relayd.service` active（不满足直接中止，不做任何网络改动）；
2. 创建系统用户 `cca80` 与数据目录，备份旧二进制/旧 unit/旧 `panel.env`；
3. 安装 `/opt/firerouter/panel/firerouter-panel`、`/usr/local/libexec/firerouter-panel-helper`；
4. 安装 `/etc/firerouter/panel/panel.env`：首次使用模板（`FIREROUTER_ADDR=0.0.0.0:80`）；已有文件保留不覆盖，权限 `root:cca80 0640`；写入并 `visudo -cf` 校验 `/etc/sudoers.d/firerouter-panel`；
5. **SSO 读取权限（幂等）**：确保系统组 `firerouter-sso` 存在并包含 `cca80`（IoT 侧 `firerouter-iot` 亦在组内）；`/etc/firerouter` 为 `root:root 0755`；`/etc/firerouter/sso.key` 不存在时以 `umask 077; set -C`（noclobber）原子生成 64 位 hex 密钥（若 IoT 已创建则直接复用，**永不覆盖已有 key**），权限 `root:firerouter-sso 0640`，仅校验格式/权限、日志不打印密钥内容；
6. 安装带 `AmbientCapabilities=CAP_NET_BIND_SERVICE` 与 `SupplementaryGroups=firerouter-sso` 的 `firerouter-panel.service`，重启后等待本机 `80/healthz`；失败自动回退旧二进制/旧 unit/旧 env；
7. 复核 `br0`、relayd、ip rule、服务 RSS 与 `8080` 无监听；从 WSL 再次请求当前管理 IP 的 `/healthz`。

**不重启板子、不改 WiFi/netplan 配置、不改 `firerouter-iot` 代码/服务/数据库/密码及其 8090/1883 端口**（8090 仅为板端 `127.0.0.1` 回环上游，不对外）。升级只需重新执行 deploy 脚本（保留 `data.json`、站点、曲库、登录密码、`/etc/firerouter/sso.key` 与 `panel.env` 中其他配置）。

**relayd 动态配置（管理 IP 支持）**：仓库 `E:\work\cca80\relayd\{relayd.service,firerouter-relayd-pre.sh,firerouter-relayd-guard.sh,deploy-relayd.sh}` 已改为从 `/etc/firerouter/relayd.env`（`MGMT_IP`/`MGMT_CIDR`）读取当前管理 IP；`relayd.service` 使用 `EnvironmentFile=` + `-L ${MGMT_IP}`，pre 检查 br0 持有 `$MGMT_CIDR`，guard 动态检查 `src $MGMT_IP` 路由并在两阶段 pending/回滚定时器活动期间让位（不与 helper 抢重启 relayd）。首次部署需把这三个文件安装到板端 `/etc/systemd/system/relayd.service`、`/usr/local/sbin/firerouter-relayd-pre.sh`、`/usr/local/sbin/firerouter-relayd-guard.sh`，并以当前管理 IP 初始化 `/etc/firerouter/relayd.env`（0644）后 `daemon-reload` + 重启 relayd 一次验证。`relayd/deploy-relayd.sh` 仍会执行 `netplan apply`（可能扰动 WiFi），变更管理 IP 或仅更新 relayd 脚本时不要运行它，改用上述手工安装 + 重启 relayd；该脚本已改为不覆盖现有 `10-mgmt-label.conf` / env，仅在缺失时从当前 label 初始化。

运维命令（板端）：

```bash
systemctl status firerouter-panel
journalctl -u firerouter-panel -f
systemctl restart firerouter-panel
curl -s http://127.0.0.1/healthz
ss -lntp | grep -E ':(80|8080|8090|1883)\b'   # 仅 0.0.0.0:80、127.0.0.1:8090、*:1883；8080 无监听
```

### 端口（仅 80）

- 主入口：`FIREROUTER_ADDR` 默认 `0.0.0.0:80`；服务仍以 `User=cca80` 运行，unit 仅添加 `AmbientCapabilities=CAP_NET_BIND_SERVICE`。
- **8080 不监听**：面板进程只启动一个 HTTP listener（80），不包含旧 8080 跳转/兼容监听逻辑，也没有 `FIREROUTER_REDIRECT_ADDR` 配置；访问 8080 会连接失败。
- **firerouterIoT 内嵌 SPA + `/iot/api/*` 反代与面板 SSO 门禁**：面板在 `GET /{path...}` 兜底之前注册 `/iot` 相关路由。
  - **页面路由**：`GET /iot`、`GET /iot/` 已登录 302 `/iot/devices`，未登录 302 到 `/login?redirect=%2Fiot%2Fdevices`（`Cache-Control: no-store`）；`/iot/devices`、`/iot/rules`、`/iot/logs`、`/iot/settings`、`/iot/system` 等真实 SPA 路由已登录直接返回面板 firerouter SPA（200 HTML，内嵌 firerouterIoT 视图），未登录 302 面板登录；非 GET 且非 `/iot/api` 的真实 SPA 路由返回 `405` JSON `method_not_allowed`（`Allow: GET`）。`/iotx` 等非 `/iot` 子树仍走面板 SPA。
  - **旧独立 IoT 静态 URL 下线**：`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js`、`/iot/js/`、`/iot/js/*`（含查询串）在泛匹配 `GET /iot/{rest...}` 之前按 `GET/POST/PUT/DELETE/PATCH/OPTIONS` 精确注册；**无论是否登录、任意方法**一律直接返回 `404` JSON `{"error":{"code":"not_found","message":"旧独立 IoT 静态资源已下线，请使用面板入口"}}`，`Content-Type: application/json; charset=utf-8`、`Cache-Control: no-store`、无 `Location`；不 302 登录、不返回面板 SPA HTML、不命中 IoT 上游。面板自身 `GET /manifest.webmanifest` 仍返回 200 JSON（`name:"firerouter"`）。
  - **`/iot/api/*` 反向代理 + SSO**：`/iot/api` 与 `/iot/api/*` 所有方法继续原样保留路径（不 StripPrefix）与查询串反向代理到 `http://127.0.0.1:8090`。鉴权与注入契约：
    - **会话门禁**：先用面板会话校验（`firerouter_session` Cookie 或面板 `Authorization: Bearer <token>`；失效 Cookie + 有效 Bearer 仍通过）。
    - **未登录 API**：`/iot/api/...` 返回 `401` JSON `{"error":{"code":"sso_required","message":"请先登录 firerouter"}}`，带 `Cache-Control: no-store`；不会连上游。
    - **已登录转发前清洗**：剥除客户端所有大小写 `X-FireRouter-User` / `X-FireRouter-Auth` 伪造头（含多值）；剥除客户端 `Authorization`（面板 Bearer 不透传，旧 IoT token 也不需要）；从 `Cookie` 中移除 `firerouteriot_session`（保留 `firerouter_session`、`X-CSRF`、其余 Cookie/查询串/路径）；客户端 `X-Forwarded-*` / `Forwarded` 保留。
    - **注入 SSO 头**：`X-FireRouter-User: <面板会话用户名>`、`X-FireRouter-Auth: lowercase_hex(HMAC-SHA256(key, username))`（key 为 `/etc/firerouter/sso.key` trim 后的原始字节，username 为 UTF-8 字节；与 IoT `iot-gateway/internal/api/sso.go` 算法一致）。
    - **密钥读取/fail-closed**：每次请求从 `FIREROUTER_IOT_SSO_KEY_FILE`（默认 `/etc/firerouter/sso.key`）读取，要求 64 位 hex；文件缺失/不可读/格式非法时返回 `503 {"error":{"code":"sso_unavailable","message":"SSO 密钥不可用"}}`（`Cache-Control: no-store`），**不降级未鉴权透传或旧 IoT 登录**。生产通过 `SupplementaryGroups=firerouter-sso` 只读访问 `root:firerouter-sso 0640` 密钥。
    - **响应/流式**：响应头与 `Set-Cookie`、`Location`（`/iot/...`）原样回传；关闭上游自动压缩；SSE `/iot/api/events/stream` 以 `FlushInterval=-1` 逐事件 flush（面板 `http.Server.WriteTimeout=0`），不截断；请求体 ≥1MiB 原样转发（不设面板层 body 上限）；上游不可达返回 `502 {"error":{"code":"iot_unavailable","message":"IoT 服务暂不可用"}}`。
    - **单登录配合**：面板 `Login.vue` 登录成功且 `redirect` 指向站内 `/iot` 时使用整页 `window.location.assign(redirect)`（避免被 Vue 通配路由吞回首页），其他站内 redirect 仍 `router.push` 并校验拒绝外站/`//`/反斜杠/控制字符/`/login`；`Layout.vue` 仅在 IoT 路由挂载 SSE，离开/`pagehide` 关闭、`pageshow.persisted` 重连。面板同源 Cookie-only `POST /api/auth/logout` 无 CSRF/Content-Type 要求，登出清除会话后 `/iot` 页面立即 302 回面板登录、`/iot/api/*` 立即 401 `sso_required`，旧独立静态路径仍直接 404 JSON。
- 电台 `.m3u`、播放页地址与状态链接均按请求 `Host`/`X-Forwarded-Proto` 或相对地址生成；前端使用 `location.origin` 与相对路径，不写死端口。
- **面板入口 UI**：侧栏 `firerouterIoT` 分组（设备/规则/日志/设置/系统 5 个 SPA 入口）与磁贴桌面 `firerouterIoT` 磁贴（`/iot/devices`，同源 `GET /iot/api/healthz` 展示运行中/离线与版本号，未登录 401 时显示离线不影响其他磁贴）；统一入口为 `http://192.168.1.253/iot/devices`，`/iot`、`/iot/` 与旧 `/iot/#/login` 已登录均落到 `/iot/devices`。
- **IoT 上游只在本机回环**：`firerouter-iot` HTTP 仅绑定 `127.0.0.1:8090`，不对外，保留 `/iot/api/*` 与 SSE 的本机回环上游（面板 80 为唯一用户入口，页面由面板 SPA 提供）；旧 8090 独立控制台入口已移除，根路径不再提供独立前端 UI；`1883` MQTT 独立保留，面板不修改其服务、数据与监听。`accept-port80-live.mjs` 从工作站验证 80 页面/API/SSO/legacy 静态 404 与 MQTT `1883` 可达，并以负向断言确认 8090 外部连接被拒绝。

## 网络配置安全机制

- **配置来源**：当前管理 IP 以 `/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf` 的 `Address=` 为准（`Label=br0:1`）；relayd 读取 `/etc/firerouter/relayd.env`（`MGMT_IP`/`MGMT_CIDR`）。`overview` 返回 `management_ip`（兼容字段）+ `management_cidr`，`extra_addresses` 排除当前管理 IP（不再按 `.253` 硬编码分类）。额外地址在 `/etc/systemd/network/10-netplan-br0.network.d/20-panel-extra.conf`（0–4 个，不能与当前管理 IP 重复，不允许重复条目）。
- **校验**：
  - 管理 IP（`ValidateMgmtCIDR`）：支持裸 IPv4→默认 `/24`，前缀 1–32；前缀 <32 拒绝网络地址/广播地址；拒绝 `0.0.0.0/8`、`127/8`、`169.254/16`、`224/4` 及以上保留/组播/`255.255.255.255`；允许跨网段（如 `192.168.10.253/24`、`192.168.11.253/24`）及与当前相同（helper 返回 `unchanged:true` 幂等，不报错）；helper 层再检查不能与当前 `20-panel-extra.conf` 中额外地址重复。
  - 额外 IP（`ValidateExtraCIDRs`）：通用 IPv4 CIDR 校验，不再硬编码拒绝 `192.168.1.253`；是否与当前管理 IP 冲突由 helper 读取当前管理 IP 判定（管理 IP 仍是 `.253` 时重复拒绝；改成 `192.168.10.253` 后 `.253` 可作为额外静态 IP）。
- **备份**：每次变更前备份到 `/var/lib/firerouter/panel/backups/net-<id>/`（WiFi：`/etc/netplan/*.yaml`；额外 IP：`20-panel-extra.conf`/dropin 状态；管理 IP：`10-mgmt-label.conf` 与 `relayd.env`）。
- **两阶段确认与自动回滚**：
  - 变更类 helper（`mgmt-set`、`extra-set`、`wifi-connect`）在已有未过期 pending 时返回 `pending_exists`；先 `systemd-run --unit=firerouter-netrollback-<id> --on-active=<120|180>s --timer-property=AccuracySec=1s /usr/local/libexec/firerouter-panel-helper net-rollback --id <id>` 注册回滚定时器，再应用配置；`AccuracySec=1s` 避免 systemd 定时器默认 1 分钟松弛导致实际回滚晚于倒计时。
  - 管理 IP（`mgmt-set --cidr <CIDR>`，180s）：原子写 `10-mgmt-label.conf`（0644）与 `/etc/firerouter/relayd.env`（0644）→ `networkctl reload` + `systemctl restart relayd.service` → 轮询校验 `br0` 出现新 CIDR、旧管理 CIDR 消失、原有额外地址保留、relayd active 且进程参数含 `-L <newIP>`、`ip rule` 含 16800/16802、table 16800 路由 `src <newIP>`；失败立即恢复备份并停 timer。成功后写 `/run/firerouter-panel-net.json`（`action:"mgmt"`、`target:<CIDR>`、`expires_at`、`backup`）。
  - 额外 IP（`extra-set`，120s）：`networkctl reload` + 重启 relayd，轮询校验新地址生效、保留当前管理 IP 与 rules。WiFi（`wifi-connect`，120s）：候选配置先 `netplan generate --root-dir` 校验 → `netplan apply` → 校验连接目标 SSID。
  - 确认/回滚：页面顶部倒计时横幅（`pending.action` 为 `mgmt` 时显示「管理 IP」及目标地址）点击「确认保持」→ `net-confirm` 停 timer + 删 pending；点击「立即回滚」或超时未确认 → `net-rollback` 恢复备份（`mgmt` case 恢复 `10-mgmt-label.conf` 与 env → `networkctl reload` → 重启 relayd 并等待旧地址恢复；`extra` 恢复 drop-in；`wifi` 恢复 netplan），删除 pending。自动回滚由 systemd timer 触发，不依赖面板/浏览器连接。
  - `helperclient` 对客户端断开免疫：调用改为 `context.WithoutCancel(ctx)` + 独立 `WithTimeout(45s)`，浏览器因 IP 切换断开不会杀掉正在应用/校验/写 pending 的 helper 子进程。
- **保留**：relayd 伪桥拓扑与规则仍不直接修改（由 relayd 服务管理，helper 仅重启 relayd 让动态 env 生效）；`20-firerouter.yaml` 除 `wifis.wlan0.access-points` 外逐字节保留。
- **当前面板限制**：管理 IP 配置卡在存在未过期 pending 时禁用保存，必须先确认/回滚。修改管理 IP 会移除原地址并断开当前连接，新地址需当前电脑可达（同网段，或接入 `eth0` 所在网段）；提交后请在倒计时内从新地址访问面板并登录确认，否则自动回滚。
- **API 摘要**：`PUT /api/network/mgmt-ip`（沿用面板 auth/CSRF，body `{"cidr":"192.168.10.253/24"}`，裸 IPv4 自动补 `/24`）→ 校验后调用 helper `mgmt-set --cidr <规范化 CIDR>`；成功 `{ok:true,pending_id,expires_at,target,message}`，与当前相同返回 200 `{ok:true,unchanged:true,target,message}`，非法输入 400 `invalid_argument`，已有 pending 返回 `pending_exists`，helper 冲突/失败经 `writeHelperError` 返回。`GET /api/network/overview` 返回当前 `management_ip`、`management_cidr`、`extra_addresses` 与 `pending`（含 `action`、`expires_at`、可选 `target`）。

## 代理核心（Xray / sing-box）

面板负责订阅/节点/规则管理、配置生成与启停编排；核心二进制不嵌入面板，但 **CC-A80 板端已于 2026-12-25 从官方 GitHub Releases 安装 armv7 稳定版单文件客户端核心**（静态链接、`root:root 0755`）：

| 核心 | 版本 | 路径 | 文件大小 | 二进制 sha256 | 归档 sha256（官方资产） |
|---|---|---|---|---|---|
| sing-box（优先，支持全部 6 种协议） | `sing-box version 1.14.11`（`go1.26.12 linux/arm`，CGO disabled） | `/usr/local/bin/sing-box` | 66,453,630 B | `cebd529ac929eddf78360160ae9beb501a4164e33a491d15f76d432b1efea757` | `a5ab2c914082f3f3c20fbb3608ffcc7fc13ca134889a0925dd46e0b64216e137` |
| Xray（支持 vmess/vless/trojan/shadowsocks；hysteria2/tuic 提示改用 sing-box） | `Xray 26.12.22`（`go1.27.5 linux/arm`） | `/usr/local/bin/xray` | 35,717,244 B | `097d2bec557a9254e54fb326a1a7214644dfaa1d4bda0d8136fd1ca0c8da2e6a` | `e3cc6a228c80c19083cb5a4499d84c060bfa27f8273af22ef88a74ca0aa3cfe6` |

- 官方来源：sing-box <https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-linux-armv7.tar.gz>（GitHub API asset digest 与归档 sha256 一致）；Xray <https://github.com/XTLS/Xray-core/releases/download/v26.12.22/Xray-linux-arm32-v7a.zip>（官方 `.dgst` 的 SHA2-256 与 GitHub API asset digest 一致）。
- 已验证：以 `cca80` 用户执行 `/usr/local/bin/sing-box version` 与 `/usr/local/bin/xray version` 均正常快速输出；两者均为静态可执行（`ldd` 显示 `not a dynamic executable`），无架构/glibc/非法指令错误；下载包与临时目录已清理。
- 当前状态：**尚未配置订阅/节点/规则**，未启动真实外部代理；`GET /api/proxy/overview` 的 `cores.sing_box.installed` 与 `cores.xray.installed` 均为 `true` 并显示对应路径与版本。
- 面板检测 PATH 即 `/usr/local/bin/`；启动时 helper 把配置写到 `/etc/firerouter/panel/proxy/config.json` 并生成 `/etc/systemd/system/firerouter-proxy.service`（`ExecStart` 调对应核心）；本地入站：SOCKS5 `127.0.0.1:1080`、HTTP `127.0.0.1:1081`（可在页面修改端口）。

## 音频输出说明

- 主线 6.12 对 A80 板载 AC100 声卡无驱动（`/proc/asound/cards` 为空），板载 3.5mm 不可用；
- **浏览器播放**开箱可用：普通曲目经后端 Range 流；自建电台经服务端共享连续流 `/radio/<id>/stream`（`<audio>` 同源直接播放，自动续播）；旧公网电台经后端反代流（`<audio>` 同源 Cookie）在访问端浏览器播放；
- **USB 声卡 / 蓝牙 A2DP**：内核已带 `CONFIG_SND_USB_AUDIO`，插 USB 声卡即出现在 `/proc/asound`；蓝牙需 hci0 正常且系统有 A2DP sink（PipeWire/bluez-alsa）。面板的「输出模式」会探测声卡/蓝牙能力并展示真实状态；本机直出播放（`mpv`）为可选增强，当前未安装 mpv 时明确提示仅浏览器可用，不会假装成功。

## 已知限制与豁免记录

| 项 | 现状 | 说明 |
|---|---|---|
| 代理核心 | 已安装并识别，未真机启动代理 | 板端已安装 `sing-box 1.14.11` 与 `Xray 26.12.22`（armv7 静态单文件，位于 `/usr/local/bin/`，版本/哈希见“代理核心”节）；`/api/proxy/overview` 实时探测两者 `installed:true`；当前无订阅/节点/规则，未启动真实代理，避免外部流量泄漏；配置生成由 Go 单测、黑盒集成与临时测试节点验证，helper 启停逻辑经代码审查与 fake-helper 测试 |
| 固件升级 OTA（`/ota`） | **代码、测试与新镜像构建/离线校验完成；新镜像已刷入 eMMC 待冷启动；未真机 OTA** | 后端 `internal/ota` 流式校验（gzip/MBR/p1 起点 8192+类型 0x83/ext4 魔数+卷标 `armbi_root`/解压大小与双 sha256）、helper `ota-status/ota-arm/ota-disarm/ota-reboot`、前端 `/ota` 页面、initramfs 钩子与 `local-top` 脚本已落地；测试：`go test`、`intg 22/22`、`ui-ota-smoke 10/10`、WSL loop 设备模拟 3 场景、新镜像离线校验（uInitrd 含脚本与 gzip/sha256sum 且可运行、helper `ota-status supported=true`）均通过。**未在开发板真实执行 Web 上传→重启→initramfs 写 eMMC→进入新系统全链路**；当前单分区无 A/B 回滚，写入中断电/镜像错误会导致系统不可启动需 FEL 重刷，页面与文档已明确风险；新镜像已写入 eMMC（回读 md5 一致，待断电冷启动），冷启动后再做真实 OTA 验证 |
| 共享管理（`/shares`，Samba + WebDAV 统一配置） | **代码、自动测试、离线 chroot 真实 smbd/WebDAV 验证完成；未刷机、未在真实开发板走网络访问** | 统一配置 `root:root 0640` 仅存加盐哈希；`go vet`/`go test ./...` 全通过；`intg 26/26`、`ui-shares-smoke 17/17`；离线 chroot（qemu-arm）真实 `smbpasswd`/`pdbedit`/`testparm`/`firerouter-webdav`/`smbd` + `smbclient -m SMB3` 验证用户 CRUD、读写 ACL（alice rw put/get、bob ro get 但 put 拒绝）、错误密码拒绝、WebDAV 401/207/201/403、`../` 与符号链接访问 404；镜像 bake 断言 `share-status` supported=true、`smb.conf` 托管头、config.json 0640 无明文、`smbd.service`/`firerouter-webdav.service` 已 enable。**限制**：WSL 宿主 445 被占用，SMB 在 chroot 以 `smb ports=1445` 测试副本验证（配置渲染仍为 445）；chroot 的 systemd 用 fake `systemctl` 代替，真实 `systemctl restart smbd/firerouter-webdav`、真实开机自启与板端 445/8081 网络访问待刷机冷启动后验证；`ProtectSystem=full` 下 `/etc`、`/usr`、`/boot` 只读，默认 `/srv/shares` 及其他 `/srv`、`/var`、`/home` 等路径可写，自定义共享路径应避开只读系统目录 |
| SSH 配置（`/ssh`）与镜像无预置公钥 | **代码、自动测试、新镜像离线校验完成；新镜像已刷入 eMMC 待冷启动；未真机 SSH 登录/改端口/改密码** | 镜像 `/root/.ssh` 整个清除、`/home/*/.ssh/authorized_keys` 清除，仓库 `build/overlay/root/.ssh/authorized_keys` 已删除；面板 `/ssh` 支持端口（拒 80/1883/8090）、`PermitRootLogin`、密码/公钥登录开关、`authorized_keys` 添加/重复跳过/删除（严格公钥解析 + SHA256 指纹）、root 密码设置、`ssh.service` 启停/自启；helper 写入 `/etc/ssh/sshd_config.d/10-firerouter-panel.conf` 后 `sshd -t` 校验失败自动恢复原配置并重启服务。测试：`go test` 全包通过、helper 纯函数单测（32 长 SHA 大小写/端口保留/公钥结构/密码校验）、`intg 24/24`、`ui-ssh-smoke 14/14`、`ui-ota-smoke 10/10`、`ui-setup-smoke 9/9`、`format 2/2`；新镜像离线校验无 authorized_keys、chroot `helper ssh-status supported=true` 且公钥列表空、chroot `sshd -t` 接受面板 drop-in。**未在开发板真实 SSH 登录、修改端口/服务或设置 root 密码**：新镜像已刷入 eMMC（2026-12-26 21:40–21:50，回读 md5 一致，尚未断电冷启动）；冷启动后需用网页添加公钥或设置 root 密码再 SSH 登录验证 |
| 管理 IP 可配置（`mgmt-set`） | **已真机验证（同网段 A/B + 跨网段校验）** | 2026-12-26 真机完成流程 A（`.253 → .252/24 → 确认 → .253/24 → 确认`，客户端 1.5s 断开后 helper 仍完成写 pending、`br0` 仅新地址、relayd `-L` 新 IP active、rules/routes `src` 新 IP）、流程 B（提交 `.252/24` 不确认，systemd timer `AccuracySec=1s` 按 `expires_at` 在 180s 自动回滚恢复 `.253/24`，pending/timer 清空，relayd/panel/iot 全 active）；`overview` 动态 `management_ip/management_cidr/extra_addresses`、`PUT /api/network/mgmt-ip` 非法输入 400、helper 冲突 502、同值幂等 200、额外 `.253` 冲突拒均实测；跨网段 `192.168.10.253/24`、`192.168.11.253/24` 仅单测/校验通过，未做真实跨网段等待回滚（避免失联窗口，按用户允许豁免）；最终已恢复 `192.168.1.253/24` 且无 pending |
| 真实 WiFi 切换 / 非空额外 IP apply | 未在管理链路真机执行 | 按安全约束仅做临时 root-dir `netplan generate` 校验、参数拒绝与单测/fake-helper 集成测试；真机上已实际触发 `extra-set` 空列表清空 + `rollback` 路径并通过（管理 IP/规则/relayd 保持正常）；非空额外地址和 WiFi 切换需在可接受断网时由用户验证 |
| 蓝牙控制器 | 当前 `hci0 UP RUNNING` | 2026-12-24 冷启动曾 `DOWN`，2026-12-25 最终复核已恢复可用（`bluetooth.service active`、`hciconfig` UP RUNNING）；面板按真实状态展示。`accept-live.ps1` 已按 `available` 状态自适应（可用时校验幂等电源 200，不可用时校验 409 `bluetooth_unavailable`），当前真机 48/48 通过 |
| 端口 80 非 root 绑定 | 已真机验证 | `firerouter-panel.service` 以 `User=cca80` + `AmbientCapabilities=CAP_NET_BIND_SERVICE` 绑定 `0.0.0.0:80`；`CapabilityBoundingSet` 保持完整未收紧，经 sudo 调用 helper 的 `/api/network/wifi/status`、`/api/bluetooth/status` 仍正常；面板进程仅监听 80，8080 无监听且访问失败 |
| firerouterIoT 内嵌 SPA + `/iot/api/*` 反代/SSO（现行） | 已真机验证（面板侧） | 80 端口不再提供独立 IoT 前端：`/iot`、`/iot/` 已登录 302 `/iot/devices`、`/iot/#/login` 落到 `/iot/devices`；`/iot/devices|rules|logs|settings|system` 返回面板 SPA（`firerouter` 壳 + 侧栏 `firerouterIoT` 分组 + SSE 已连接）；未登录 `/iot` 页面 302 面板登录、`/iot/api/*` 401 `sso_required`；已登录 `/iot/api/healthz` 200、`auth/me` `sso=true`、SSE 收到 `event: hello`；Cookie-only 登出后页面立即 302、API 401。Go 单测用 fake upstream 验证 HMAC 注入、伪造头剥除、`Authorization`/`firerouteriot_session` 不透传、密钥缺失/非法 fail-closed 503、`/iotx` 不误伤；板端 `/etc/firerouter/sso.key` 为 `root:firerouter-sso 0640` 64 位 hex，`firerouter-panel` 以 `SupplementaryGroups=firerouter-sso` 读取；未改 IoT 代码/服务/数据库/密码；8080 仍关闭。最新验收：`intg 17/17`、`accept-port80-live 48/48`、`ui-smoke 42/42 fail=0`（6.12 更新） |
| 蓝牙配对/连接/断开/移除（现行，6.12） | **已实现、部署并做安全真机验证** | 新 API `POST /api/bluetooth/{pair,connect,disconnect,remove}`、helper `bt-*`、`Bluetooth.vue` 操作列；`NormalizeBTMAC` 双端校验拒绝空/非法/广播；板端非法/广播/空 MAC 返回 400 `invalid_argument`，未知 MAC 的 pair/connect/disconnect/remove 在约 0.25s 内返回 409 可读原因（不挂起、不触发 `pairable on`/不产生缓存垃圾）；`hci0` 保持 `Powered: yes/Pairable: no/Discovering: no`、`bluetooth.service active`、已配对/已连接仍为 0；未配对未知设备；真实配对需用户用真实设备点击验证。测试：Go helper 单测（MAC/解析/错误原因）、`intg 17/17`、`accept-port80-live 48/48`、`ui-smoke 42/42 fail=0`（mock 三态设备按钮与 390px 不溢出） |
| 旧独立 IoT 静态 URL `/iot/manifest.webmanifest` 等（收尾 6.11） | **明确下线，返回 404 JSON** | 旧 `/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js/*` 在 `GET /iot/{rest...}` 前按精确路由注册，匿名/已登录/任意方法均返回 `404` JSON `{"error":{"code":"not_found","message":"旧独立 IoT 静态资源已下线，请使用面板入口"}}`、`Content-Type: application/json; charset=utf-8`、`Cache-Control: no-store`，无 `Location`，不返回 SPA HTML、不走登录重定向、不命中上游；面板自身 `/manifest.webmanifest` 仍 200 JSON（`firerouter`）。IoT 8090 回环 API/SSE 保留不变。证据：单测、`intg-api` 第 16 项、`accept-port80-live` 48/48、`ui-smoke`（6.11 时点 40/40，6.12 为 42/42）与板端 curl（匿名+已登录） |
| 后台端口 | 保持不动 | `firerouter-iot` 服务、数据未修改；HTTP `8090` 仅绑定 `127.0.0.1`（本机回环 API/SSE 上游，不对外，旧 8090 控制台入口已移除）；MQTT `1883` 仍监听且工作站可达；面板 80 为唯一用户入口；管理 IP 验收期间曾临时切换并已恢复 `192.168.1.253/24`；未重启板子、未改 WiFi/SSO/IoT DB；relayd 已升级为动态 env 读取当前管理 IP |
| 自建电台曲目格式 | 仅 MP3 连续流 | 电台仅接受可探测的 MP3（`audio/mpeg`），非 MP3（flac/wav/ogg/m4a/aac/opus）在创建/更新/启动时过滤并返回 `warnings`，过滤后无 MP3 返回 400 `no_mp3_tracks`；不混拼容器避免破音。MP3 时长按 Xing/Info/VBRI 或 CBR 估算，极端 VBR 无头文件时切歌点可能有秒级偏差 |
| 自建电台随机/单曲循环 | 语义经单测覆盖 | `random` 每轮洗牌、轮内不重复并避免跨轮首尾重复；`loop` 单曲循环；真机验收以 `sequential` 为主（两路并发、自动下一首、循环、历史、Chrome 自动续播），其余模式由 `internal/music/station_test.go` 与集成测试覆盖 |
| 本机 mpv 直出 | 未实现 | `local-play`/`local-stop` 固定返回 409 `local_player_unavailable`；浏览器播放、USB/BT 能力探测已实现 |
| USB 曲库 | 未插入 U 盘实测 | 扫描根目录 `/media`、`/mnt`、`/run/media` 与 `FIREROUTER_USB_DIRS`；逻辑已单测/支持配置 |
| 音乐上传 | 已真机验证 | 实测 multipart 多文件上传、路径穿越/大写扩展名清洗、非法格式拒绝、同名自动后缀、上传后曲库立即可见、WAV/MP3 完整流与 Range 206 均通过；测试曲目已清理。未在真机传输接近 100MB 的大文件（大小限制经单测 `TestSaveUploadErrors` 的 1KB 限额用例覆盖，总请求 512MB 上限未做真机大流量压测） |
| ID3 标签 | 基础 ID3v2.3/2.4 | 读取 TIT2/TPE1/TALB；失败回退文件名；电台 MP3 探测会解析帧头与时长（不解析封面；UTF-16 BOM 文本仅做去 BOM 处理，主要支持 Latin-1/UTF-8） |
| Windows 运行 | 仅测试用途 | sysinfo/netcfg/outputs 的 Windows 桩不采集真实系统数据；正式部署仅 linux/arm/v7 |
| 默认密码 | `firerouter-admin` | 局域网便利默认值；上线后请立即在面板顶部修改 |
| X-Forwarded-For | 不信任 | 登录限速按 TCP 源 IP；如前置反向代理需自行处理限速粒度 |

## 首次启动、SSH 与共享管理补充（2026-12-27）

- **首次启动**：镜像已移除 Armbian firstlogin 标记（`/root/.not_logged_in_yet`）与 `/etc/profile.d/armbian-check-first-login.sh`，root 系统密码预置为 **`123456`**（构建变量 `FIREROUTER_ROOT_PASSWORD` 可覆盖），`PermitRootLogin yes`，SSH 可直接 `root / 123456` 登录；镜像内**不预置任何 SSH 授权公钥**（`/root/.ssh` 不存在）。SSH 公钥、端口、登录策略、root 密码修改统一在面板「系统设置 → SSH 配置」操作。
- **网口管理地址**：通用镜像默认管理地址 `br0:1 = 192.168.1.253/24`（`/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf` + `/etc/firerouter/relayd.env`）；构建时可用 `FIREROUTER_MGMT_CIDR=192.168.10.253/24` 覆盖。`firerouter-mgmt-ip.service` 在 networkd drop-in 未生效时给 br0 兜底添加管理地址，并在 `firerouter-setup-dhcp.service`/`relayd.service` 之前运行。面板默认登录仍是 `admin / firerouter-admin`。
- **跨网段管理 IP**：当 `MGMT_IP`（如 `192.168.10.253`）与上行 WiFi 网段（如 `192.168.1.0/24`）不同，`relayd-pre` 生成的 table 16800 默认路由与上行直连路由不带 `src $MGMT_IP`，本机出网自动使用 `wlan0` DHCP 地址；只有管理网段路由 `MGMT_NET dev br0 src $MGMT_IP metric 150` 带管理源地址。`relayd-guard` 同步允许该形态，不再误重启 relayd。
- **共享管理（Samba + WebDAV）**：`/shares` 统一配置用户、密码、共享目录与只读/读写 ACL，一次配置同时作用于 Samba 445 与 WebDAV 8081；已在真实板端验证 WebDAV `OPTIONS/PUT/GET` 与 Windows SMB `net use` 读取成功（临时数据已清理）。helper 对已 enable 的 `smbd`/`firerouter-webdav` 服务跳过重复 `systemctl enable`，避免慢速板端触发 10s 超时回滚。
- **实机验证边界**：以上修复已在在线板端通过 COM4 + SSH 生效并持久化；**完整断电冷启动、PC 经 eth0 访问 `192.168.10.253`、新镜像重新刷机/OTA 尚未实测**。若刷入通用新镜像，原板端 WiFi 与 `.10.253` 配置需通过 `/setup` 向导或自定义构建重新写入。

## 接口与文档

- 契约：`CONTRACT.md`
- 验收记录：`docs/acceptance-report.md`
- 配置模板：`deploy/panel.env.example`
- 系统服务：`deploy/firerouter-panel.service`