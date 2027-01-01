# firerouter · Armbian 设备管理控制台 验收报告

> 用户可见品牌为 `firerouter`，副标题 `Armbian 设备管理控制台`；技术项目、服务名、二进制、路径、API 与硬件型号仍保留 `cca80-panel` / `CC-A80` 命名。
>
> **最新口径提示（2026-12-26）**：firerouterIoT 已内嵌进面板 SPA（取消 80 端口独立 IoT 前端），旧独立 IoT 静态 URL（`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js/*`）已在面板侧明确返回 404 JSON（6.11），管理 IP 已支持面板两阶段+自动回滚配置（当前基线 `192.168.1.253/24`）；蓝牙页面已支持设备表内配对/连接/断开/移除配对（6.12，API + helper + UI 操作列；真机仅验证非法/未知 MAC 的 400/409 与状态不变，真实配对需用户用真实设备点击验证）；已新增 Web 固件升级 OTA（6.13：`/ota` 页面 + `/api/ota/*` + helper `ota-*` + initramfs 写盘，代码/自动测试/新镜像构建与离线校验通过，**未部署到开发板、未真机 OTA**）；已新增「系统设置 → SSH 配置」（6.14：`/ssh` 页面 + `/api/ssh/*` + helper `ssh-*`，**镜像不再预置任何 SSH 授权公钥**、仓库 `build/overlay/root/.ssh/authorized_keys` 已删除，代码/自动测试/新镜像构建与离线校验通过，**未部署到开发板、未真机 SSH 登录/改端口/改密码**）；新镜像 `.img` 与 `.img.gz` 已生成，待刷入后验证；本报告顶部第 1–2 节及 6.8/7–11 节为早期阶段历史记录，凡与“管理 IP 固定受保护不可改”“`/iot` 独立页面/IoT manifest 告警/旧静态 URL 仍可访问”“蓝牙页面仅开关/扫描”“仓库无 OTA”“镜像预置 cca80 SSH 公钥/SSH 仅能手工改配置”相关表述均以 **6.9（firerouterIoT 内嵌）、6.10（管理 IP 可配置）、6.11（旧独立 IoT 静态 URL 404 收尾）、6.12（蓝牙配对/连接/断开/移除）、6.13（OTA 固件升级）与 6.14（SSH 配置与镜像去预置公钥）、6.17（共享管理：Samba + WebDAV 统一配置）** 为最新口径。

- 验收日期：2026-12-25（首轮 2026-12-24 19:55 UTC 左右；音乐上传增量验收 00:30–00:35 UTC；自建电台增量部署 01:47 UTC、初检 01:49 UTC；80 端口单入口 04:47 UTC；IoT 控制台 `/iot/` 80 端口反向代理部署 11:42 UTC、真机验收 11:43–11:45 UTC；**代理管理空状态修复 + 面板 IoT 统一入口 + 板端 sing-box/xray 核心安装及复核 13:14–13:27 UTC；登录页输入框对齐修复与复核 16:03 UTC；firerouter 品牌与 logo 集成 16:16 UTC 部署、16:17–16:20 UTC 验收；面板 `/iot` SSO 单登录代理与前端整页跳转 16:29–16:37 UTC 部署、16:37–16:41 UTC 全量验收（本地 12-26 00:29–00:41）**）
- 目标设备：CC-A80 / Cubieboard4，Armbian-unofficial 27.02.0-trunk trixie，内核 `6.12.123-legacy-sunxi`，armv7l，2GB RAM / 7GB eMMC
- 交付版本：`1.0.0`
- 访问地址：
  - 管理面板：<http://192.168.1.253/>（**仅监听 80 端口**；8080 不监听、不保留旧入口跳转）
  - **firerouterIoT 统一入口**：<http://192.168.1.253/iot/devices>（firerouterIoT 已内嵌进面板 SPA；`/iot`、`/iot/` 与旧 `/iot/#/login` 已登录均落到 `/iot/devices`，未登录访问 `/iot`、`/iot/`、`/iot/devices` 由面板 302 到 `/login?redirect=%2Fiot%2Fdevices`，面板登录一次后进入内嵌视图；旧独立 IoT 静态 URL `/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js/*` 无论是否登录均返回 404 JSON `not_found` + `no-store`；`/iot/api/*` 经面板会话门禁 + HMAC SSO 反代到本机回环 `127.0.0.1:8090`，8090 仅作 API/SSE 回环上游、不对外，MQTT 1883 独立）
- 默认账号：面板 `admin` / `cca80-admin`（截至本报告尚未修改、未重置；首次登录后请立即在右上角「修改密码」）；IoT 不再单独登录（Web 页面由面板 SPA 提供，`/iot/api/*` 代理注入 `X-FireRouter-User`/`X-FireRouter-Auth`），面板不修改/不重置 IoT 账号、数据库或服务

## 1. 结论

全部规划功能已开发完成、构建并部署到 CC-A80 实机；自动化测试、真机 API 验收、无头浏览器 UI 验收均通过。管理链路（`br0 192.168.1.253`、relayd、ip rule 16800/16801/16802、SSH、WiFi `@PHICOMM_9F`）在部署及验收后保持正常，未重启开发板，未修改 netplan/networkd/relayd 正式配置。

- 后端单测：10 个含测试的包全部 `ok`，0 失败；`go vet ./...` 无告警；`internal/app/iotproxy_test.go` 已重写为面板 SSO 测试（未登录 401/302、HMAC 注入、伪造头剥除、旧 `Authorization`/`cca80iot_session` 不透传、密钥缺失/非法 503 `sso_unavailable`、环境变量覆盖、SSE、502、面板 Cookie-only 登出后 302/401）
- 黑盒 API 集成测试：`tests/intg-api.test.cjs` 15/15 通过（SSO 版 Windows 测试二进制 `dist/cca80-panel.exe`，含音乐上传与自建电台用例）
- 真机验收：**80 端口单入口 + `/iot` SSO 专项 `scripts/accept-port80-live.mjs` 36/36 通过**（未登录 `/iot`/`/iot/` 302 到面板登录且 redirect 编码正确、`/iot/api/healthz` 与 SSE 未登录 401 `sso_required` + `no-store`、面板登录一次后携带 Cookie 访问 `/iot/` 200、`/iot/api/healthz` 200、`/iot/api/auth/me` 200 `sso=true username=admin`、含 `event: hello` SSE、静态资源 200、Cookie-only `POST /api/auth/logout` 200 后旧 Cookie 访问 `/iot/` 再 302 且 API 401、8080 无监听、8090 外部拒绝、MQTT 1883 可达、构建产物无 8080/8090 入口）；**自建电台专项 25/25 通过**；**音乐上传专项 13/13 通过**；**基础套件 `scripts/accept-live.ps1` 48/48 通过**（核心已安装时不再调用 `POST /api/proxy/start`，仅验证核心识别；临时回环电台上游已停止清理）
- 浏览器 UI 验收：`scripts/ui-smoke.mjs` **21/21** 通过（7 个面板桌面路由 + 品牌资源/manifest/sw.js + 首页 firerouter 品牌/232px 侧栏 + SW 缓存 `firerouter-v1`/旧缓存清理/排除 `/iot` + 首页 IoT 入口 + 点击磁贴整页跳转 `/iot/` 设备页 + `/music` 移动端 + `/login` 桌面/390px 测量 + **单登录全流程 5 项**：未登录 `/iot/` → `/login?redirect=%2Fiot%2F`；表单填 `admin/cca80-admin` 点击登录一次 → 整页进入 `/iot/` 设备页（`ssoReady=true`、`hash=#/devices`、正文含 `MQTT / BLE 设备列表`、无 `input[type=password]`、不出现“CC-A80 IoT 网关”登录页）；已登录访问 `/iot/#/login`（桌面与 390px）自动落到设备页；带面板 Cookie `/iot/api/healthz` 200；同源 Cookie-only `POST /api/auth/logout` 200 后 `/iot/` 立即回到面板登录页；`consoleErrors=[]`、`expectedAuthProbes=4`、`iotSSOReady=true`；IoT manifest 缺少 `crossorigin="use-credentials"` 导致的 6 条 `Manifest: Line: 1, column: 1, Syntax error` 归入 `knownErrors`，属 IoT 前端遗留项、非面板鉴权/JS 错误）；**`/login` 实测用户名/密码框桌面 326×40 px、移动端 296×40 px，字号 13.5px、padding 9px 11px、圆角 9px、按钮同宽，标签左对齐，无溢出；登录页 logo 56×56，侧栏 logo 34×34、232px 侧栏副标题不裁切；页面标题均为 `firerouter · 页面名`；旧 `A8` 品牌字样在面板 UI 中不再出现**；截图证据更新为 `docs/ui-dashboard.png`、`docs/ui-login.png`、`docs/ui-login-mobile.png`、`docs/ui-proxy-data.png`、`docs/ui-music-mobile.png`、`docs/ui-station-live.png`、`docs/ui-iot-sso.png`、`docs/ui-iot-sso-mobile.png`
- 端口与后台服务：`cca80-panel`（最终 PID 20705，SSO 单登录版）以 `User=cca80 Group=cca80` + `SupplementaryGroups=firerouter-sso` + `AmbientCapabilities=CAP_NET_BIND_SERVICE` **仅监听 `0.0.0.0:80`**；`/iot` 代理先校验面板会话并注入 SSO 头，未登录 302/401、密钥不可用 fail-closed 503；`ss -ltnp` 与工作站 `curl`/TCP 探测确认 8080 无监听且连接失败；`cca80-iot`（最终 PID 20177，IoT 团队新版 0.1.0，`build_time=2026-12-25T16:28:35Z`，面板侧未操作该服务）HTTP 仅监听 `127.0.0.1:8090`（工作站外部连接 `ECONNREFUSED`，仅本机回环）、MQTT `*:1883` 正常；`relayd`/`br0 192.168.1.253/24`/ip rule/SSH 正常；未重启板子
- 面板常驻内存：SSO 版部署重启后初查 `MemoryCurrent=1,757,184`（约 1.68 MB），16:44 UTC 最终复核 `MemoryCurrent=6,197,248`（约 5.9 MB），均远低于 30 MB 目标
- 板端代理核心：`/usr/local/bin/sing-box` 1.14.11 与 `/usr/local/bin/xray` 26.12.22（armv7 静态单文件，root:root 0755）保持不变；`/api/proxy/overview` 实时返回两者 `installed:true`、路径与版本；当前无订阅/节点/规则，未启动代理、未配置真实外部节点

## 2. 部署清单（板端实机）

| 项 | 路径/状态 |
|---|---|
| 面板二进制 | `/opt/cca80-panel/cca80-panel`，root:root 0755，10,616,992 B（**面板 `/iot` SSO 单登录版**），ELF32 ARM（EABI5）；sha256 `bed5508614f252ab04ccdead9b1d4d0d2e90a510db85a6948621f2c1c441142b`（与本地 `dist/cca80-panel`、`dist/stage/cca80-panel` 一致） |
| 受限 root helper | `/usr/local/libexec/cca80-panel-helper`，root:root 0755，3,342,496 B，ELF32 ARM（内容未变，sha256 `69fe883d6e58cd082e0ab9a17c5879d9a29b7f5fb006450996bbd40e4e667e39`） |
| systemd 服务 | `/etc/systemd/system/cca80-panel.service`，`active`、`enabled`，`User=cca80 Group=cca80`、`SupplementaryGroups=firerouter-sso`、`AmbientCapabilities=CAP_NET_BIND_SERVICE`（不收紧 CapabilityBoundingSet），启动经 `/etc/cca80-panel/panel.env`；unit 文件 sha256 `95b88e27ca7364b0aa5995d370757560824ff3a8b053a71e3c55d1779d1c0cf4` |
| 运行用户与 SSO 组 | `cca80`（uid 999，系统用户 nologin）；`getent group firerouter-sso` → `firerouter-sso:x:982:cca80,cca80-iot`；`id cca80` 含 `982(firerouter-sso)`；`cca80-iot` 亦在组内（面板侧未改 IoT 用户） |
| SSO 共享密钥 | `/etc/firerouter/sso.key`：`root:firerouter-sso 640`，65 B（64 位 hex + 换行），`64 lower_hex` 校验通过；由 IoT 团队先创建（16:29 UTC），面板 `install-board.sh` 复用且**未覆盖**（日志 `reused (never overwritten)`）；面板服务通过 `SupplementaryGroups=firerouter-sso` 只读；目录 `/etc/firerouter` 为 `root:root 755`；不打印密钥内容 |
| sudoers | `/etc/sudoers.d/cca80-panel`，0440，仅放行 `/usr/local/libexec/cca80-panel-helper`，经 `visudo -cf` 校验 |
| 数据目录 | `/var/lib/cca80-panel`（cca80:cca80 0750）；`data.json` 0600；子目录 `site/`、`music/`、`proxy/configs/`、`proxy/runtime/`、`backups/` |
| 环境文件 | `/etc/cca80-panel/panel.env`（root:cca80 0640）；`CCA80_ADDR=0.0.0.0:80`，其余配置保留；本轮未改动，sha256 保持 `9ff061fd54f7cacf6ae6f9fddb262751902a149c2cb61e803bce2ade27feaca5` |
| 面板监听 | `cca80-panel`（PID 20705）：**仅 `*:80`**；8080/1080/1081 无监听；80 端口 `/iot`、`/iot/` 面板会话门禁 + SSO HMAC 注入后反向代理到 `http://127.0.0.1:8090`；`cca80-iot`（PID 20177，IoT 团队新版 0.1.0 `build_time=2026-12-25T16:28:35Z`，面板侧未操作该服务）HTTP 仅监听 `127.0.0.1:8090`（本机回环上游，不对外；旧 8090 控制台入口已移除），MQTT `*:1883` 独立保留 |
| 代理核心 | `/usr/local/bin/sing-box` 1.14.11（66,453,630 B，sha256 `cebd529ac929eddf78360160ae9beb501a4164e33a491d15f76d432b1efea757`）与 `/usr/local/bin/xray` 26.12.22（35,717,244 B，sha256 `097d2bec557a9254e54fb326a1a7214644dfaa1d4bda0d8136fd1ca0c8da2e6a`），root:root 0755，静态 ELF32 ARM；来源与归档校验见 6.5 节 |
| 测试后数据状态 | `data.json` sha256 保持 `31ceb887dd58cf614f12601c0515be896c5c56ad8dbb168503c5a246b538af39`（部署与全量回归前后一致）：仅默认 `welcome` 页面；`music.playlists=0`、`radios=0`、`stations=0`；`music/` 目录为空；`proxy.subscriptions/nodes/rules` 均为空数组、无激活节点、`running=false`；`proxy/configs`、`proxy/runtime` 为空；测试创建的 `cca80-proxy.service` 单元/配置已清理；输出模式 `browser`；默认密码未重置；验收会话已 logout；IoT 代码/服务/数据库/密码未改动 |

板端服务状态（SSO 单登录版最终复核，2026-12-25 16:44 UTC / 本地 12-26 00:44）：

```
SYS host=cubieboard4 os=Armbian-unofficial 27.02.0-trunk trixie kernel=6.12.123-legacy-sunxi arch=armv7l
healthz={"ok":true,"version":"1.0.0"}（http://192.168.1.253/healthz）
services=cca80-panel active (PID 20705) / cca80-iot active (PID 20177) / relayd active / cca80-relayd-guard.timer active；无 cca80-proxy.service
listeners: *:80 cca80-panel(pid 20705)，127.0.0.1:8090 cca80-iot(pid 20177)，*:1883 cca80-iot(pid 20177)；8080/1080/1081 无监听
panel service: User=cca80 Group=cca80 SupplementaryGroups=firerouter-sso AmbientCapabilities=cap_net_bind_service MemoryCurrent=6197248 (~5.9 MB)
iot service: SupplementaryGroups=bluetooth firerouter-sso；iot healthz status=ok version=0.1.0 build_time=2026-12-25T16:28:35Z
sso key: /etc/firerouter root:root 755；/etc/firerouter/sso.key root:firerouter-sso 640 65B；64 lower_hex；group firerouter-sso:x:982:cca80,cca80-iot
unauth GET /iot/ → 302 Location: /login?redirect=%2Fiot%2F，Cache-Control: no-store
unauth GET /iot/api/healthz → 401 {"error":{"code":"sso_required","message":"请先登录 firerouter"}}，Cache-Control: no-store
panel logged-in: /iot/ 200 IoT 设备页；/iot/api/healthz 200；/iot/api/auth/me 200 {"sso":true,"sso_user":"admin","username":"admin",...}；SSE event: hello；Cookie-only logout 后 /iot/ 再 302、API 401
external 8090: 工作站 curl/TCP 连接失败（ECONNREFUSED）；8080 无监听，工作站访问失败
cores: /usr/local/bin/sing-box 1.14.11；/usr/local/bin/xray 26.12.22；overview cores.sing_box.installed=true / cores.xray.installed=true
brand: <title>firerouter · Armbian 设备管理控制台</title>；登录/侧栏 logo /icons/firerouter-mark.svg；页面标题 firerouter · 页面名；旧 A8 品牌不再出现
sw: CACHE=firerouter-v1；旧 cca80-panel-v1 已清理；不缓存 /iot、/iot/、/iot/api/*
br0=192.168.1.253/24；ip rule 16800/16801/16802 正常
panel.env sha256=9ff061fd...（未改）；data.json sha256=31ceb887...（未改）；面板二进制 sha256=bed55086...
```

## 3. 构建产物与校验

构建命令（总工执行）：

```powershell
powershell -ExecutionPolicy Bypass -File E:\work\cca80\panel\scripts\build.ps1 -Version 1.0.0
```

面板 `/iot` SSO 单登录版关键输出（二进制与前端产物）：

```
dist/index.html                     0.85 kB
dist/assets/index-KQ6qYz-m.css     18,100 B（gzip 4.37 kB）
dist/assets/index-C9AlG6Hx.js     209,713 B（gzip 70.93 kB）
OK cca80-panel: 10,616,992 bytes, ELF32 ARM
OK cca80-panel-helper: 3,342,496 bytes, ELF32 ARM
Test binary: 11,245,568 bytes
BUILD_OK version=1.0.0
```

产物位置：`E:\work\cca80\panel\dist\`（`cca80-panel`、`cca80-panel-helper`、`cca80-panel.exe`、`stage/`）。前端产物位于 `web/dist/` 并已嵌入面板二进制；构建产物中 `8090`/`:8080` 引用均为 0，`/iot/` 链接与 `/iot/api/healthz` 已打入 JS。

| 产物 | 字节数 | SHA-256 |
|---|---:|---|
| `dist/cca80-panel` = `dist/stage/cca80-panel` = 板端 `/opt/cca80-panel/cca80-panel` | 10,616,992 | `bed5508614f252ab04ccdead9b1d4d0d2e90a510db85a6948621f2c1c441142b` |
| `dist/cca80-panel.exe`（Windows 测试二进制） | 11,245,568 | `956e994007dc05eb7c9d65243a6fd392c37e2076ccb15e273192d8081ae00890` |
| `dist/cca80-panel-helper`（未变） | 3,342,496 | `69fe883d6e58cd082e0ab9a17c5879d9a29b7f5fb006450996bbd40e4e667e39` |
| `web/dist/assets/index-KQ6qYz-m.css` | 18,100 | `7dcb1e97dcd9458e4180533261cde02cc27158fb5ca60f1e5c4a3f0df521eea5` |
| `web/dist/assets/index-C9AlG6Hx.js` | 209,713 | `57f0f0cbc1beb4d420958aa11e5f4ccce742168bb3ea3f175c1277fdf75efcd2` |

## 4. 自动化测试结果

### 4.1 Go 单测与 vet

```powershell
cd E:\work\cca80\panel
& "C:\Program Files\Go\bin\go.exe" vet ./...
& "C:\Program Files\Go\bin\go.exe" test -count=1 ./...
```

结果（最新 SSO 版复跑，10 个含测试的包全部 ok，0 失败；`cmd/cca80-panel` 不再含旧入口跳转测试，其余 4 个包无测试文件）：

```
?   	cca80-panel/cmd/cca80-panel	[no test files]
?   	cca80-panel/cmd/cca80-panel-helper	[no test files]
ok  	cca80-panel/internal/app	9.922s
ok  	cca80-panel/internal/auth	1.233s
?   	cca80-panel/internal/bluetooth	[no test files]
ok  	cca80-panel/internal/helper	0.131s
ok  	cca80-panel/internal/helperclient	0.118s
ok  	cca80-panel/internal/music	4.064s
ok  	cca80-panel/internal/nathub	1.324s
ok  	cca80-panel/internal/netcfg	1.372s
ok  	cca80-panel/internal/proxy	1.825s
ok  	cca80-panel/internal/site	1.297s
ok  	cca80-panel/internal/store	1.443s
?   	cca80-panel/internal/sysinfo	[no test files]
?   	cca80-panel/web	[no test files]
```

`go vet ./...` 无输出、退出码 0。

### 4.2 黑盒 API 集成测试（Windows + fake helper）

```powershell
& "C:\Program Files\nodejs\node.exe" --test tests/intg-api.test.cjs
```

结果（15/15 通过）：

```
ℹ tests 15
ℹ pass 15
ℹ fail 0
```

覆盖：healthz、未鉴权 401、错误/正确登录、Cookie/Bearer、改密、系统状态、SPA/静态资源、NatHub 校验与连通性检测、代理六协议导入/激活/规则/配置生成/测速/无核心 409/级联删除、站点 CRUD/公开访问/文件上传下载/路径穿越、音乐本地扫描/Range 206/播放列表/电台反代/输出探测、**音乐 multipart 多文件上传（含穿越文件名清洗、非法扩展名、自动入库、Range 流、同名后缀）**、**自建电台（播放列表驱动共享时间线、两路并发 MP3 连续流、自动下一首+循环、历史、非 MP3 过滤拒绝、M3U/播放页/状态、清理）**、helper 参数转发与本地输入校验、登录限速 429。

Go 新增单测：`internal/music/music_test.go` 中 `TestSanitizeUploadName` / `TestSaveUploadAndRefresh` / `TestSaveUploadErrors` 覆盖文件名清洗（Windows/Unix 路径、穿越、控制字符、空名、隐藏点、大小写扩展名、超长截断、非法类型）与落盘（正常写入、同名不覆盖、穿越不越界、超限/空文件/非法类型清理、Refresh 后曲库与流路径）；`internal/app/api_test.go` 新增 `TestMusicUploadAPI`、`TestMusicUploadTooMany`（401/400/200 混合、20 个上限、Range 206）。`internal/music/station_test.go` 新增自建电台单测：MP3 探测（ID3v2/Xing/Info/CBR）、CRUD/校验/非 MP3 过滤 warnings、顺序时间线/历史/循环/停止、random 与 loop 确定性语义、双听众共享流与中途加入帧对齐、停播断流 503、重启恢复、旧 data.json 无 `stations` 字段兼容；`internal/app/station_api_test.go` 覆盖鉴权/创建/非 MP3 400/状态/列表/HEAD 流头/M3U 注入清洗/播放页转义与 CSP/更新/停止/重启/删除/旧 radios 回归。80 端口阶段保留 `internal/app/requesturl_test.go`（`requestBaseURL` 按请求 Host/`X-Forwarded-Proto` 生成，缺失/非法 Host 回退 `http://127.0.0.1`）；旧 8080 跳转实现及其 `legacy_redirect.go` / `legacy_redirect_test.go` / `cmd/cca80-panel/main_test.go` 已删除。**本轮（SSO 单登录）将 `internal/app/iotproxy_test.go` 整体重写为 fake upstream SSO 测试**：未登录 `/iot/api/...` 401 `sso_required` + `Cache-Control: no-store`；未登录 GET `/iot`/`/iot/` 302 且 `Location=/login?redirect=<QueryEscape(RequestURI)>` 编码正确（`%2Fiot%2F`、`%2Fiot`），未登录时 fake 上游命中数 0；已登录（Cookie 或 Bearer）转发注入正确 `X-FireRouter-User` 与 `lowercase_hex(HMAC-SHA256(key, username))`；客户端伪造的多值/大小写 `X-FireRouter-User`/`X-FireRouter-Auth` 全部剥除；面板 `Authorization: Bearer` 与旧 Cookie `cca80iot_session` 不透传，而 `cca80_session`、其他 Cookie、`X-CSRF`、查询串/路径、`X-Forwarded-*` 保留；失效 Cookie + 有效 Bearer 仍通过；密钥缺失/目录/空/非 64 位 hex 均 fail-closed 503 `sso_unavailable` 且上游 0 命中；`CCA80_IOT_SSO_KEY_FILE` 环境变量覆盖生效；`/iotx` 仍面板 SPA；带 SSO 的 SSE 实时收到 `event: hello`；上游不可达 502 `iot_unavailable`；面板 Cookie-only `POST /api/auth/logout` 后 `/iot/` 302 `/login?redirect=%2Fiot%2F` 且 API 401。黑盒集成/真机专项另由 `tests/intg-api.test.cjs` 15/15、`accept-port80-live.mjs` 36/36、`ui-smoke.mjs` 21/21 覆盖。

## 5. 真机 API 验收（基础套件 48/48 通过，80 端口）

执行脚本：`E:\work\cca80\panel\scripts\accept-live.ps1`（默认 `http://192.168.1.253` 即 80 端口；电台流测试在板端临时启动 `127.0.0.1:18099` Python HTTP 上游，测试后已停止并清理）。2026-12-25 02:46 UTC 在 80 端口统一版上重跑：**48/48 通过**，`ACCEPT_LIVE_DONE fail=0`。蓝牙断言已按板端实际状态自适应：当前 `hci0 UP RUNNING`，校验 `bt status 200`、`scan seconds=1` 参数 400、`power on=true` 幂等 200、`devices 200`（不执行真实扫描）；若控制器回到不可用状态则校验 409 `bluetooth_unavailable`。

通过项明细：

```
PASS  unauth api 401
PASS  login 200  token_len=64
PASS  me admin
PASS  bt status 200  available=True
PASS  bt scan invalid seconds 400
PASS  bt power available 200  status=200
PASS  bt devices 200
PASS  wifi connect invalid 400
PASS  extra invalid cidr 400
PASS  extra management ip rejected 400
PASS  network overview live  extra=
PASS  network br0 detail  mac=04:e6:76:32:f7:75 rx=395897 flags=BROADCAST,MULTICAST,UP,LOWER_UP
PASS  nathub invalid url 400
PASS  site page create  status=200
PASS  site public page 200  csp=True
PASS  site index lists page
PASS  site file upload json
PASS  site file public
PASS  site file delete
PASS  site file gone 404
PASS  site page delete
PASS  site page gone 404
PASS  proxy node add vmess link  status=200
PASS  proxy activate
PASS  proxy generate vmess both cores  selected='' sb=True xr=True
PASS  proxy start no core 409  status=409 code=core_not_installed
PASS  proxy rule add
PASS  proxy rule delete
PASS  proxy node delete
PASS  proxy node add hysteria2
PASS  proxy generate xray unsupported  xray_error=xray_unsupported_protocol
PASS  proxy sing-box hysteria2 config  type=hysteria2
PASS  proxy hysteria2 delete
PASS  proxy overview clean
PASS  playlist create + dedup  track_ids=aaaaaaaaaaaaaaaa
PASS  playlist update clear tracks
PASS  playlist delete
PASS  radio create
PASS  radio stream reverse proxy  status=200 ct=audio/mpeg bytes=8202 icy=ACC Upstream
PASS  radio delete
PASS  radios empty after cleanup
PASS  outputs put browser
PASS  local-play 409 local_player_unavailable  status=409
PASS  unknown api json 404
PASS  missing asset 404
PASS  spa fallback 200
PASS  manifest 200
PASS  sw 200
ACCEPT_LIVE_DONE fail=0
```

实测读取证据：

- WiFi 状态：`ssid=@PHICOMM_9F`，`bssid=76:7d:24:52:9a:a1`，`ip=192.168.1.45`，`gateway=192.168.1.254`，`freq_mhz=2437`，`signal_dbm=-49`
- WiFi 扫描：6 个网络，示例 `@PHICOMM_9F[-42dBm ch6 wpa2]`、`hxp[-53dBm ch6 wpa2]`、`@PHICOMM_9F_5G[-55dBm ch149 wpa2]`、`HUAWEI-K1FWE7[-63dBm ch6 wep]`、`ChinaNet-SMUE6S[-75dBm ch6 wpa2]`
- 网络概览：`br0` 地址 `192.168.1.253/24`（label `br0:1`），`mac=04:e6:76:32:f7:75`，`rx=395897`，`tx=525918`；`wlan0` 地址 `192.168.1.45/24`；DNS `223.5.5.5,114.114.114.114`；`relayd={active:true,rules_ok:true,route_ok:true}`；`extra_addresses=[]`；`pending=null`
- 蓝牙：`hci0 UP RUNNING`、`bluetooth.service active`、`/api/bluetooth/status` 为 `available=true,powered=true`；基础脚本已适配可用状态（不触发真实扫描）
- 音乐输出：`mode=browser`，浏览器可用；USB 无声卡；蓝牙可用状态随 `hci0` 实际状态展示；`local_player.note` 明示未安装 mpv 仅浏览器播放；`/api/network/wifi/status` 与 `/api/bluetooth/status` 经 sudo helper 正常返回（验证 AmbientCapabilities 未破坏 helper）
- 代理核心：`sing_box.installed=false`、`xray.installed=false`；生成 vmess 双核心配置成功；激活 hysteria2 后生成返回 `xray_error=xray_unsupported_protocol` 且 `xray.config=null`、sing-box outbound `type=hysteria2`；`start` 返回 409 `core_not_installed`
- 站点路由：`GET /site`（管理台 SPA）200、`GET /site/`（公开索引）200、`GET /site/welcome` 200 且带 CSP
- 面板常驻内存：部署时 VmRSS 约 9.0 MB；最终复核 `MemoryCurrent=6,569,984`（约 6.3 MB）

## 6. 浏览器 UI 验收（首轮 9/9；6.4 时点 11/11；6.5 时点 13/13；最新 14/14 见 6.6）

执行脚本：`scripts/ui-smoke.mjs`（默认 `http://192.168.1.253`，Node 24 + 本机 Chrome headless，通过 CDP 注入登录 Cookie，逐路由轮询等待渲染并读取 DOM，最长 8s 避免 A80 慢响应假失败）。

```
PASS  UI /  len=492
PASS  UI /system  len=202
PASS  UI /network  len=1149
PASS  UI /bluetooth  len=305
PASS  UI /proxy  len=161
PASS  UI /site  len=334
PASS  UI /music  len=907
PASS  UI /music (mobile 390px)  len=328  dropzone width=328px station=366px vw=390px scrollWidth=390px
PASS  UI /login  true
consoleErrors=[]
UI_SMOKE_DONE fail=0
```

说明：`/music` 断言已改为自建电台主入口（含“自建电台”“新建电台”“上传”“拖拽”“上传音乐到本地曲库”“公网电台代理”兼容折叠）；`/bluetooth` 断言改为适配可用状态（“蓝牙”“控制器状态”）；移动端检查 `.upload-drop` 与 `.station-main` 卡片宽度无横向溢出。截图：`docs/ui-dashboard.png`（磁贴桌面）、`docs/ui-music-mobile.png`（移动端音乐页）。

## 6.1 音乐上传增量验收（2026-12-25 补充）

需求：在 `/music` 增加浏览器上传，落盘到现有本地曲库并自动入库；保持扫描、播放列表、流播放不回归；保留现有数据与 `panel.env`、不重启板子、不动 relayd/netplan。

### 6.1.1 实现与限制

- 接口：`POST /api/music/upload`（需登录），`multipart/form-data`，字段 `files`（兼容 `file`），一次可多个。
- 限制：单文件 ≤100 MiB，单次 ≤20 个文件，单次请求总计 ≤512 MiB；扩展名 mp3/flac/wav/m4a/ogg/aac/opus（大小写不敏感）；空文件拒绝。
- 文件名安全：兼容 `C:\fakepath\...` 与 `../` 路径，仅取 basename；拒绝控制字符/空名/纯点号；扩展名小写化并截断到 ≤180 字节；落盘路径固定在 `<data>/music/<name>` 并再次做 `filepath.Rel` 越界校验。
- 落盘语义：先写 `.upload-*.tmp` 临时文件，再原子硬链接到目标名（不支持硬链接的文件系统回退 `O_EXCL` 复制）；同名不覆盖，自动追加 ` (1)`、` (2)`；失败自动清理临时文件。
- 入库：全部保存后调用 `music.Refresh()` 重新扫描并刷新缓存；响应 `{ok:true,uploaded:[{name,size,track}],errors:[{filename,code,message}]}`。部分成功返回 200 + `errors`；全部失败 400 `invalid_file`（仅单文件超限时 413 `too_large`）；请求总大小超限 413 `too_large`；非 multipart / 无文件字段 400 `bad_request`；未登录 401。
- 前端：页面头部「上传音乐」按钮 + 上传卡片拖拽/点击区（可多选、移动端可点选）；XHR 上传进度百分比与进度条；成功后展示成功数量、文件名徽章，失败逐条显示文件名与原因；上传完成自动清空筛选并刷新曲库。移动端修复了顶栏/网格最小宽度，390px 下 `scrollWidth=390` 无横向溢出。

### 6.1.2 真机 API 验收（13/13 通过）

执行脚本：`node scripts/accept-upload-live.mjs`（默认 `http://192.168.1.253` 即 80 端口；登录沿用现有密码 `cca80-admin`，未重置；2026-12-25 02:47:02 UTC 在 80 端口下重跑）：

```
LOGIN ok (existing password preserved)
PASS  unauth upload 401  status=401
PASS  multipart upload 200  status=200
PASS  uploaded 2 valid + 1 rejected  names=["live-upload.wav","现场上传测试.mp3"] errors=[{"code":"unsupported_type","filename":"not-audio.txt","message":"不支持的音频格式，仅支持 mp3/flac/wav/ogg/m4a/aac/opus"}]
PASS  sanitized names  ["live-upload.wav","现场上传测试.mp3"]
PASS  uploaded metadata
PASS  library lists uploaded wav  title=live-upload rel=live-upload.wav size=8044
PASS  library lists uploaded mp3 with ID3 title  title=现场上传测试 rel=现场上传测试.mp3 size=295
PASS  library counts include uploads  {"local":5,"usb":0,"total":5}
PASS  wav stream Range 206 (4 bytes)  status=206 bytes=4 magic="RIFF"
PASS  wav full stream matches upload  status=200 ct=audio/wav bytes=8044
PASS  mp3 full stream matches upload  status=200 ct=audio/mp3 bytes=295
PASS  duplicate name auto-suffixed  status=200 name=live-upload (1).wav
PASS  all-invalid upload 400 invalid_file  status=400 code=invalid_file
LIVE_UPLOAD_DONE fail=0
```

证据存档：`docs/live-upload-result.json`（`base=http://192.168.1.253`，含上传文件名、大小、track id 与 URL）。本次重跑时曲库中同时存在自建电台专项刚上传的 3 首 `station-live-*.mp3`，故 `local=5`；上传接口本身仍正确识别新增 2 首，测试后全部清理。测试要点：

- 上传文件名为 `../../live-upload.wav` 与 `现场上传测试.MP3`：分别清洗为 `live-upload.wav`、`现场上传测试.mp3`，均在 `<data>/music` 下，未写到父目录；中文 ID3v2 TIT2 `现场上传测试` 正确解析；
- 上传后**不传 `refresh=1`** 直接 `GET /api/music/library` 即返回 2 首新曲，`counts={local:2,usb:0,total:2}`，验证自动入库/刷新；
- 流播放：WAV `Range: bytes=0-3` → `206` + 4 字节 `RIFF`；WAV/MP3 完整流字节数与上传完全一致，`Content-Type` 分别为 `audio/wav`、`audio/mp3`；
- 同名再次上传 → `live-upload (1).wav`，原文件未被覆盖；
- 非法扩展名混合上传返回 200 + `errors`；全部非法返回 400 `invalid_file`；未登录返回 401。

验收后已清理 3 个测试文件（`live-upload.wav`、`live-upload (1).wav`、`现场上传测试.mp3`）并 `refresh=1`，板端最终 `LIB_FINAL total=0 local=0`，`<data>/music` 为空；上传前用户曲库即为空，无用户曲目被改动。

### 6.1.3 回归、UI 与保留项

- 原有 13 项黑盒测试全部保持通过（加入自建电台后共 15/15）：本地扫描、Range 206、播放列表 CRUD、电台反代、输出探测均无回归；
- `scripts/ui-smoke.mjs` 9/9 通过：`/music` 桌面端出现「上传音乐」「拖拽」「上传音乐到本地曲库」；移动端 390px 下 `dropzone width=328px, vw=390px, scrollWidth=390px`，无横向溢出；`consoleErrors=[]`；截图 `docs/ui-music-mobile.png`（另 `dist/ui-music-mobile.png`）；
- 部署后复核（音乐上传阶段记录；后续自建电台与 80 端口阶段见 6.2/6.3）：`panel.env` 保留（mtime 2026-12-24 19:46，内容与首次安装一致）、站点 `welcome` 页面保留、`br0 192.168.1.253/24` 正常、ip rule 16800/16801/16802 完整、`relayd.service` 与 `cca80-relayd-guard.timer` active；未重启开发板、未改 netplan/networkd/relayd；
- 构建产物（音乐上传阶段）：面板 arm ELF 8,323,232 B、helper 3,342,496 B；前端 `index-DRUd_Nvx.css` 14.12 kB、`index-CHuqZRoR.js` 192.35 kB；部署后 RSS 7.4 MB，验收后 `MemoryCurrent` 约 5.8 MB（最新构建/内存见第 3 节与 6.3）。

### 6.1.4 本次改动文件

- 后端：`internal/music/upload.go`（新增）、`internal/music/music.go`（`Refresh`）、`internal/app/handlers_music_upload.go`（新增）、`internal/app/app_routes.go`（注册 `POST /api/music/upload`）
- 前端：`web/src/api.js`（XHR 上传与进度）、`web/src/views/Music.vue`（上传入口/拖拽/进度/反馈/移动端）、`web/src/styles/global.css`（移动端网格/顶栏溢出修复）
- 测试与脚本：`internal/music/music_test.go`、`internal/app/api_test.go`、`tests/helpers/harness.cjs`（FormData）、`tests/intg-api.test.cjs`、`scripts/accept-upload-live.mjs`、`scripts/ui-smoke.mjs`
- 文档：`CONTRACT.md`、`README.md`、`docs/acceptance-report.md`、`docs/ui-music-mobile.png`、`docs/live-upload-result.json`

## 6.2 自建音乐电台增量验收（2026-12-25 补充）

需求澄清：不做公网电台源代理，而是**用曲库播放列表/全部曲库自建音乐电台**；服务端统一调度并共享时间线；提供可长期收听的稳定 MP3 连续流、`.m3u` 与播放页；UI 以自建电台为主入口，旧公网电台代理仅保留兼容；不破坏现有 `data.json`/曲库/播放列表/上传/旧 API，不重置密码；不重启板子、不改 relayd/netplan/networkd。

### 6.2.1 模型、调度与接口

- **模型与迁移**：`music.stations: [{id,name,description,source:"playlists"|"all",playlist_ids:[],mode:"sequential"|"random"|"loop",running,created_at,updated_at}]`。启动默认值阶段对旧 `data.json` 补 `stations: []` 并落盘（实测旧 922B → 942B，新增空数组）；旧 `music.radios` 保留不迁移、继续可用。
- **模式语义**：`sequential` 按播放列表顺序（多列表按选择顺序拼接去重；`all` 按曲库顺序）首尾循环；`random` 每轮洗牌、轮内不重复、跨轮避免首尾重复；`loop` 单曲循环。`running=true` 的电台在面板启动时自动恢复；恢复失败回退 `running=false` 并写入 `last_error`。
- **服务端统一时间线**：调度 goroutine 按 `current.started_at + duration` 到点推进并循环；状态包含当前曲目（标题/艺术家/专辑/时长/URL）、`started_at`、`progress_sec`、`duration_sec`、`remaining_sec`、`position`、`next`、`upcoming`（最多 5 首）、`history`（新→旧最多 20 条）、`listeners`、`queue_length`、`excluded_non_mp3`、`stream_url/m3u_url/page_url`、`server_time`。所有听众读取同一份状态，切歌自动推进。
- **非 MP3 策略（避免混合容器硬拼破音）**：电台**只接受 `.mp3` 且能被 MPEG Layer III 帧探测的曲目**（`internal/music/mp3probe.go`：ID3v2 偏移、MPEG Layer III 首帧、Xing/Info、VBRI；无 VBR 头按 CBR 估算）。其它扩展名或无法解析的 mp3 在创建/更新/启动时过滤，响应返回 `warnings`（“已忽略 N 首非 MP3 曲目…”/“无法解析…”）；过滤后无可用 MP3 返回 `400 no_mp3_tracks`。电台不混拼 flac/wav/ogg 等格式，M3U/播放页/状态只展示过滤后的有效 MP3。
- **MP3 连续流**：`GET /radio/:id/stream`（以及需登录的 `/api/music/stations/:id/stream`）返回 `audio/mpeg`，4KB 分块按 `started_at + bytesSent/BytesPerSec` 实时节流对齐共享时间线；中途加入按当前曲目字节偏移定位（CBR 帧对齐）；调度器通过运行时通知实现切歌续播、停播退出。响应头：`Cache-Control: no-store`、`icy-name`、`icy-description`、`icy-br`、`X-Now-Playing`、`Access-Control-Allow-Origin: *`；`HEAD` 返回 200 不占听众；停播后返回 503 `station_stopped`。ICY 中文头按 UTF-8 原字节发送。
- **公开入口（免登录）**：`GET /radio/:id/stream`、`GET /radio/:id/stream.m3u`（`audio/x-mpegurl`，绝对流地址并清洗 CR/LF）、`GET /radio/:id/status`、`GET /radio/:id`（HTML 播放页：`<audio>`、状态/进度/历史/待播/播放/复制/断流自动重连；`html/template` 转义，CSP `media-src 'self'`）。公开路由不以 `/api/` 开头，不改动鉴权中间件。
- **管理 API（需登录）**：`GET/POST /api/music/stations`、`PUT/DELETE /api/music/stations/:id`、`POST .../:id/start|stop`、`GET .../:id/status`、`GET .../:id/stream`。创建/更新 body `{name,description?,source?,playlist_ids?,mode?,autostart?}` → `{station,warnings}`；错误码 400 `invalid_name|invalid_mode|invalid_source|invalid_playlists|playlist_not_found|no_mp3_tracks`、404 `station_not_found`、503 `station_stopped`。
- **前端**：`/music` 以自建电台卡片为第一入口：新建/编辑（名称、来源 playlists/all、多选播放列表、模式、描述、创建后立即开播）；卡片显示运行态/模式/听众数/有效 MP3 数/忽略非 MP3 提示/正在播放与进度/下一首/待播队列/最近播出，提供站内播放、启停、复制流地址、下载 `.m3u`、播放页、编辑、删除与公开流地址；2s 轮询状态 + 500ms 进度刷新。`player.js` 新增 `playStation`（`kind:'station'`），断流 `ended/error` 自动重连续播；`PlayerBar` 显示“自建电台 · 正在广播”。原公网电台代理折叠到 `<details>`“兼容：公网电台代理（旧）”，不要求再填公网 URL。保留上传（按钮/拖拽/进度/提示）、曲库、播放列表与输出模式；移动端单列布局无横向溢出。
- **兼容性**：现有 `data.json`、曲库、播放列表、上传接口与原 API 均未改动语义；默认密码未重置；在 80 端口单入口改造中 `data.json` sha256 部署前后保持 `31ceb887dd58cf614f12601c0515be896c5c56ad8dbb168503c5a246b538af39`，`panel.env` 保留不覆盖、sha256 保持 `9ff061fd54f7cacf6ae6f9fddb262751902a149c2cb61e803bce2ade27feaca5`。

### 6.2.2 真机验收（`scripts/accept-station-live.mjs` 25/25 通过）

执行：`node scripts/accept-station-live.mjs`（默认 `http://192.168.1.253` 即 80 端口，现有 `admin / cca80-admin`；使用 `@breezystack/lamejs` 生成 3 首真实 3 秒 MP3 + 中文 ID3 标题；2026-12-25 04:49 UTC 在仅 80 端口版上重跑）。证据文件：`docs/live-station-result.json`（`base=http://192.168.1.253`，25 项 checks 与 evidence）、`docs/ui-station-live.png`（Chrome 真机播放截图）。

关键结果：

- 登录成功（未重置密码，`admin`）；上传 3 首真实 MP3（`station-live-a/b/c.mp3`，ID3 标题“实况 A/实况 B/实况 C”）、建 3 首歌单、创建电台顺序循环并自动开播：`id=5d2799b144f8e471f803ff3dbfb1413b`，初始 `current=实况 A`、`next=实况 B`、`position=1/3`。
- 公开 HEAD：`Content-Type: audio/mpeg`、`icy-name=CC-A80 实况电台`、`icy-desc=实况 A - CC-A80`、`icy-br=128`；`.m3u` 3 行且含绝对流地址 `http://192.168.1.253/radio/<id>/stream`（按请求 Host 生成，无 `:8080`）；播放页 10,014 字节，含 `<audio>` 与 CSP。
- 两路客户端并发连接公开流：状态 `listeners=2`、共享 `current=实况 A`；到点服务端自动推进到 `实况 B`（`pos=2`，`history=["实况 A"]`，`listeners=2`），两路流持续收到音频字节（各 51,745B）且当前曲目一致。
- 播完一轮自动循环回 `实况 A`（`history=["实况 C","实况 B","实况 A"]`、`listeners=2`），循环期间两路流不中断、字节持续增长至各 148,711B（`errors=null`）；断开后 `listeners=0`。
- Chrome 真机 `/music` 点击「站内播放」：PlayerBar 显示 `CC-A80 实况电台 | 自建电台 · 正在广播 | ⏸`，`<audio>` 发起 1 次流请求后由同一连续流自动续播；观测 UI 切歌序列 `["实况 B","实况 C","实况 A","实况 B"]`（起始为 B，依次自动下一首并完成循环回 B，`console_errors=[]`），截图已存档 `docs/ui-station-live.png`。
- API 停止电台后流入口返回 503。

验收后清理：上传的 3 首测试 MP3、测试歌单、电台与历史已全部删除；最终板端 `music.playlists=0, radios=0, stations=0`，`/var/lib/cca80-panel/music` 为空，`site.pages=["welcome"]`。

### 6.2.3 自动化、回归与保留项

- Go 单测：10 个含测试包全部 `ok`（含 `internal/music/station_test.go`、`internal/app/station_api_test.go` 自建电台用例与 `internal/app/requesturl_test.go` 请求地址生成用例）；`go vet` 无告警。
- 黑盒集成：`tests/intg-api.test.cjs` 15/15 通过（新增 8c 自建电台用例：播放列表驱动共享时间线、MP3 连续流自动下一首+循环、多听众、M3U/播放页/状态、非 MP3 拒绝、清理）。
- 真机回归（仅 80 端口版）：80 端口单入口专项 17/17；自建电台专项 25/25；音乐上传专项 13/13（测试后已删除 `live-upload*.wav`、`现场上传测试*.mp3` 并刷新曲库）；基础套件 48/48（含适配后的蓝牙断言、旧 `radios` 反代、播放列表 CRUD、代理、站点）；UI `ui-smoke.mjs` 9/9 通过。
- 构建/部署：`scripts/build.ps1 -Version 1.0.0` 成功（ARM 面板 10,354,848B，Windows 测试二进制 10,962,432B；前端 `index-CC_HFuC6.css` 17,208B、`index-BIIPnKAJ.js` 206,787B）；`scripts/deploy.ps1 -SkipBuild` 部署成功，`/healthz`（80）返回 `{"ok":true,"version":"1.0.0"}`；`cca80-panel`、`cca80-iot`、`relayd`、`cca80-relayd-guard.timer` 均 active；`br0 192.168.1.253/24`、ip rule 16800/16801/16802 正常；`MemoryCurrent≈6.3 MB`；未重启开发板、未改 netplan/networkd/relayd、未改 iot 服务与数据。
- UI 稳定性：`ui-smoke.mjs` 页面等待由固定 `sleep(2200)` 改为最长 8s 轮询期望文案（移动端检查同样轮询），解决 A80 偶发慢响应导致的假失败；`accept-station-live.mjs` 修正公开 API JSON 解析后稳定 25/25。

### 6.2.4 本次改动文件

- 后端：`internal/store/model.go`（`Station`、`MusicState.Stations`）、`internal/store/store.go`（旧 data.json 补 `stations` 并落盘）、`internal/music/mp3probe.go`（新增）、`internal/music/station.go`（新增）、`internal/music/station_stream.go`（新增）、`internal/music/music.go`（运行时电台状态与初始化）、`internal/app/handlers_station.go`（新增）、`internal/app/app_routes.go`（管理 API 与公开 `/radio/**` 路由）
- 前端：`web/src/views/Music.vue`（自建电台主入口/轮询/进度/移动端）、`web/src/state/player.js`（station 播放与断流重连）、`web/src/components/PlayerBar.vue`（自建电台标识）、`web/src/api.js`（电台 API 封装）
- 测试与脚本：`internal/music/station_test.go`、`internal/app/station_api_test.go`、`tests/helpers/harness.cjs`（流式 MP3 fixture）、`tests/intg-api.test.cjs`、`scripts/accept-station-live.mjs`、`scripts/ui-smoke.mjs`
- 文档与证据：`CONTRACT.md`、`README.md`、`docs/acceptance-report.md`、`docs/live-station-result.json`、`docs/ui-station-live.png`

## 6.3 仅 80 端口单入口增量验收（2026-12-25 补充，移除旧 8080 兼容）

> 本节记录上一轮（2026-12-25 04:47 UTC）“仅 80、移除 8080 兼容”的部署证据（当时 PID 8509、二进制 `880ad01a...`）；本轮新增 `/iot` 反向代理后的最新 PID、二进制哈希与监听见 6.4。

需求：管理面板统一到 **80 端口**（`http://192.168.1.253/`），后台服务继续保持多端口（`cca80-iot` 8090、MQTT 1883 等不变）；**开发阶段不保留旧 8080 跳转兼容**，彻底移除 8080 兼容逻辑、配置与监听；清理写死 8080 的地址/链接/生成内容；保留旧数据、登录密码、站点、曲库、播放列表、电台与 `panel.env`；重新构建部署并真机验收；不改 relayd/netplan/networkd/管理 IP，不重启板子。

### 6.3.1 实现与设计

- **仅 80 单监听与非 root 权限**：`cmd/cca80-panel/main.go` 的 `CCA80_ADDR` 默认值为 `0.0.0.0:80`，进程只启动一个 `http.Server`（`addr`，默认 80）；`deploy/cca80-panel.service` 保持 `User=cca80`/`Group=cca80`，仅增加 `AmbientCapabilities=CAP_NET_BIND_SERVICE`。**不设置 `CapabilityBoundingSet`**，避免限制经 sudo 调用的受限 root helper（真机 `CapabilityBoundingSet` 仍为完整集合，helper 只读调用 `/api/network/wifi/status`、`/api/bluetooth/status` 正常）。
- **彻底移除旧 8080 兼容**：删除 `internal/app/legacy_redirect.go`、`internal/app/legacy_redirect_test.go`、`cmd/cca80-panel/main_test.go`；`main.go` 删除 `legacyRedirectAddr`、`CCA80_REDIRECT_ADDR` 读取与 8080 redirect goroutine，不再保留任何 8080 监听或跳转逻辑；仍需要的 `requestScheme`/`validHostHeader`/`requestBaseURL` 迁到 `internal/app/requesturl.go`，测试收敛为 `internal/app/requesturl_test.go`（仅验证按请求 Host/协议生成地址与 `127.0.0.1` 回退，无 8080 逻辑）；`handlers_station.go` 删除旧 `requestBaseURL` 与多余 `strings` 导入。`deploy/panel.env.example` 不再包含 `CCA80_REDIRECT_ADDR` 与 308 说明。
- **硬编码 8080 清理**：
  - 电台 `.m3u`：`requestBaseURL` 按请求 `Host` + `X-Forwarded-Proto` 生成；Host 缺失/非法时回退 `http://127.0.0.1`（不带 8080）。
  - 播放页/状态/前端：继续使用相对路径与 `location.origin`；`web/vite.config.js` 本地 dev 代理目标为 `http://127.0.0.1`（支持 `VITE_API_TARGET` 覆盖）；UI 构建产物无 `:8080` 字面量。
  - 验收/运维脚本：`accept-live.ps1`、`accept-upload-live.mjs`、`accept-station-live.mjs`、`ui-smoke.mjs` 默认 URL 为 `http://192.168.1.253`；`accept-port80-live.mjs` 删除 `CCA80_LEGACY_BASE`/`legacy_base` 与 308 跳转断言，新增 `CCA80_CLOSED_PORT`（默认 8080）检查“8080 无监听、访问失败”，保留“构建产物无写死 :8080”的负向断言；`probe-netplan.sh` 仍将 80/8080/8090/1883 列入诊断端口（验证 8080 无监听）；`deploy.sh` 健康检查只请求 `http://$HOST/healthz`（80），删除 8080 legacy curl 输出。
- **部署脚本与 `panel.env` 保留**：模板 `panel.env.example` 默认 `CCA80_ADDR=0.0.0.0:80`（无 redirect 配置），文件头声明已有 `panel.env` 保留不覆盖。`install-board.sh` 不再迁移/改写已有 `panel.env`，仅保留或修正权限为 `root:cca80 0640`；安装后 healthz 失败自动回退旧二进制/旧 unit/旧 env；部署后额外用 `ss -ltn` 检查 `:8080` 无监听，记录 `port 8080: no listener (only 80 is exposed by cca80-panel)`。
- **数据与后台服务保留**：`data.json` 不迁移/不重置，部署前后 sha256 一致；`panel.env` 本轮未改动、sha256 一致；`cca80-iot.service`、其数据与 `8090`/`1883` 监听完全未触碰；`relayd`/`netplan`/`networkd`/管理 IP/ip rule 未改动。

### 6.3.2 真机验收结果

**A. 80 端口单入口专项（`scripts/accept-port80-live.mjs` 17/17 通过，04:48:34 UTC，`docs/port80-result.json`）**

```
PASS  80 首页 200（直接响应，无跳转）  status=200 ct=text/html; charset=utf-8
PASS  80 /healthz 200 + version  status=200 version=1.0.0
PASS  80 首页静态资源 200  /assets/index-BIIPnKAJ.js:200/206787B /assets/index-CC_HFuC6.css:200/17208B
PASS  80 静态资源 /manifest.webmanifest 200  status=200 bytes=659
PASS  80 静态资源 /sw.js 200  status=200 bytes=1877
PASS  80 静态资源 /icons/icon-192.png 200  status=200 bytes=4772
PASS  80 登录成功（沿用现有密码，未重置）  status=200
PASS  80 核心 API /api/auth/me 200  status=200
PASS  80 核心 API /api/system/status 200  status=200
PASS  80 核心 API /api/music/library 200  status=200
PASS  80 核心 API /api/music/stations 200  status=200
PASS  80 核心 API /api/site/overview 200  status=200
PASS  8080 端口无监听（TCP 未建立连接）  timeout
PASS  访问 8080 端口失败  ECONNREFUSED
PASS  后台 cca80-iot 192.168.1.253:8090 TCP 可达  connect ok
PASS  后台 MQTT 192.168.1.253:1883 TCP 可达  connect ok
PASS  80 页面与静态构建产物无写死 :8080
PORT80_LIVE_DONE total=17 passed=17 failed=0
```

说明：`docs/port80-result.json` 已更新为 `closed_port: 8080`，不再包含 `legacy_base`；8080 断言为“无监听且访问失败”，不是跳转。

**B. 自建电台在仅 80 端口下完整回归（`accept-station-live.mjs` 25/25 通过，04:49:25 UTC，`docs/live-station-result.json`）**

- 证据文件 `base` 为 `http://192.168.1.253`；M3U 断言中的绝对流地址为 `http://192.168.1.253/radio/<id>/stream`（无端口后缀，按请求 Host 生成）。
- 上传 3 首真实 MP3 → 歌单 → 电台顺序循环自动开播，公开 HEAD/ICY、播放页、两路并发流、自动下一首、循环、历史、听众数、Chrome 站内播放自动续播与循环截图均通过；停止后 503。测试后 3 首 MP3 与电台/歌单/历史全部清理。

**C. 其他回归（均在 80 端口执行）**

- `accept-live.ps1` **48/48**（04:49 左右在仅 80 端口版重跑；旧公网电台反代、播放列表、代理、站点、静态资源；蓝牙断言已按可用状态自适应）；
- `accept-upload-live.mjs` **13/13**（`docs/live-upload-result.json` base=`http://192.168.1.253`，04:49:49 UTC）；
- `ui-smoke.mjs` **9/9**（桌面 8 路由 + 390px 移动端 `/music`；`consoleErrors=[]`；截图 `docs/ui-dashboard.png`、`docs/ui-music-mobile.png` 已更新为仅 80 端口版本）；
- 本地：Go 10 个含测试包 ok、`go vet` 无告警、黑盒集成 15/15。

**D. 板端运行态证据（部署后 SSH 实测，新进程 PID 8509）**

```
listeners (ss -ltnp):
  *:80   cca80-panel pid=8509
  *:8090 cca80-iot   pid=29048（部署前后 PID 相同，服务/数据未动）
  *:1883 cca80-iot   pid=29048
  8080：无监听行
8080 check: 板端 curl http://127.0.0.1:8080/ → curl: (7) Failed to connect to 127.0.0.1 port 8080 ... Could not connect to server；Windows fetch → ECONNREFUSED
service: MainPID=8509 User=cca80 Group=cca80 ActiveState=active AmbientCapabilities=cap_net_bind_service
panel log: 仅 `cca80-panel 1.0.0 listening on 0.0.0.0:80 (data=/var/lib/cca80-panel)`，无 redirect 监听日志
install log: `port 8080: no listener (only 80 is exposed by cca80-panel)`
env: /etc/cca80-panel/panel.env 未改动（CCA80_ADDR=0.0.0.0:80，不含 CCA80_REDIRECT_ADDR），sha256=9ff061fd...
hashes: data.json=31ceb887...（部署前后一致）；面板二进制=880ad01a33e7895d71885841b8d93c76507e0b6468abcd516689f45fc30f6ab3
network: br0=192.168.1.253/24；ip rule 16800/16801/16802；relayd/守卫定时器 active；未重启板子
```

### 6.3.3 本次改动文件

- 后端：`cmd/cca80-panel/main.go`（删除 8080 redirect 与 `CCA80_REDIRECT_ADDR`，仅启动 80 服务）、`internal/app/requesturl.go`（新增，迁入 Host/协议 URL 生成与校验）、`internal/app/requesturl_test.go`（新增）、`internal/app/handlers_station.go`（移除旧 `requestBaseURL`/多余导入）；删除 `internal/app/legacy_redirect.go`、`internal/app/legacy_redirect_test.go`、`cmd/cca80-panel/main_test.go`
- 部署：`deploy/cca80-panel.service`（AmbientCapabilities）、`deploy/panel.env.example`（默认 80、无 redirect 配置）、`deploy/install-board.sh`（env 保留不覆盖、健康检查/回退、postflight 检查 8080 无监听）、`scripts/deploy.sh`（仅 80 健康检查，删除 legacy 输出）
- 脚本与构建：`scripts/accept-port80-live.mjs`（17 项：仅 80 入口 + 8080 无监听/访问失败）、`scripts/accept-live.ps1`、`scripts/accept-upload-live.mjs`、`scripts/accept-station-live.mjs`、`scripts/ui-smoke.mjs`、`scripts/probe-netplan.sh`、`web/vite.config.js`
- 文档与证据：`README.md`、`CONTRACT.md`、`docs/acceptance-report.md`、`docs/port80-result.json`、`docs/live-station-result.json`、`docs/live-upload-result.json`、`docs/ui-dashboard.png`、`docs/ui-music-mobile.png`、`docs/ui-station-live.png`

## 6.4 IoT 控制台 80 端口反向代理增量验收（2026-12-25 补充）

> 本节记录 11:43 UTC 时点的增量验收；后续 6.5 已修复代理空状态、补齐面板 web IoT 入口、安装核心，并将 IoT HTTP 8090 收敛为仅本机回环（旧 8090 控制台入口已移除）。当前状态以 6.5 为准。

需求：IoT 网关已在 8090 完成 `/iot/` 前缀挂载（根路径 `/` 与 `/iot/` 均可用，`/iot` → 301 `/iot/`，前端在 `/iot/` 下自动请求 `/iot/api/...`，直连 `http://192.168.1.253:8090/iot/#/login` 已验证）。本轮为管理面板 80 端口增加 IoT 反向代理：原样保留 `/iot` 前缀反代到 `http://127.0.0.1:8090`，不落入面板 SPA、不套面板鉴权；透传认证/Cookie/CSRF/X-Forwarded 头，支持 SSE 流式与 ≥1MiB 请求体；更新验收脚本与文档；**只重建/部署面板并重启面板服务**；不动 IoT 服务/数据库/密码、不改/重启板子、不改 relayd/netplan；8080 仍彻底关闭，用户访问 `http://192.168.1.253:8080/` 失败是上一轮移除 8080 兼容的预期行为，绝不恢复 8080 监听。

### 6.4.1 实现与设计

- **路由挂载（SPA 之前）**：`internal/app/app_routes.go` 在 `GET /` SPA 兜底之前注册 `/iot` 与 `/iot/`；由于 Go 1.22+ `ServeMux` 中 `GET /` 与无方法 `/iot/` 冲突，按方法显式注册 `GET/POST/PUT/DELETE/PATCH/OPTIONS`（`GET` 同时覆盖 `HEAD`）。`/iot` 精确匹配原样交给后端返回 301 `/iot/`；`/iot/...` 子树原样转发；`/iotx` 仍走面板 SPA，不会被误代理。
- **反向代理实现**：新增 `internal/app/iotproxy.go`（`newIoTProxy`），`Config.IoTUpstream` 仅测试可覆盖，生产为空默认 `http://127.0.0.1:8090`（空值静默使用默认，不输出警告）。`httputil.ReverseProxy` 使用 `Rewrite`：仅替换 `Scheme/Host`（目标 `127.0.0.1:8090`）与出站 `Host`，不改 `Path`/`RawPath`/`RawQuery`（**不 StripPrefix**，保留查询串）。
- **头与 Cookie**：`Rewrite` 模式会剔除客户端 `X-Forwarded-*`/`Forwarded`，代理先保存 `X-Forwarded-Host/Proto/Port/For` 与 `Forwarded`，调用 `SetXForwarded` 补默认后再还原客户端已有值（`X-Forwarded-For` 保留原链并追加对端地址）；`Authorization`、`Cookie`、`X-CSRF` 等普通请求头及 `Set-Cookie`/`Location` 等响应头由 `ReverseProxy` 原样透传。上游 `cca80-iot` 自身继续负责登录、Cookie `Path=/` 会话与 `X-CSRF` 校验。
- **SSE 与超时**：`FlushInterval: -1` 每次写入立即 flush；克隆的 `http.Transport` 设 `DisableCompression=true`、`ResponseHeaderTimeout=0`，避免压缩缓冲/长时间无响应头截断；`cmd/cca80-panel/main.go` 显式 `http.Server{WriteTimeout: 0}`（不限制写超时），保证 `/iot/api/events/stream` 的 `event: hello` 与后续事件实时到达。上游不可达返回 `502 {"error":{"code":"iot_unavailable","message":"IoT 服务暂不可用"}}`，不回退 SPA。
- **鉴权与请求体**：`authMiddleware` 仅拦截 `/api/`，`/iot/api/**` 不套面板登录鉴权（面板 token 不参与，IoT 自身 401/CSRF 生效）；代理不包 `MaxBytesReader`，面板中间件不限 body 大小，≥1MiB 请求体原样转发（单测覆盖 1.3MiB；IoT 自身 max body 由其决定）。
- **部署范围**：仅重新构建并部署 `cca80-panel`（安装脚本重启 `cca80-panel.service`），未重启 `cca80-iot`、未修改 IoT 数据/账号密码、未修改 `panel.env`/`data.json`、未重启板子、未改 relayd/netplan/networkd。

### 6.4.2 自动化测试与构建部署

- Go 单测（10 个含测试包全部 `ok`，`go vet` 无告警）：新增 `internal/app/iotproxy_test.go` 5 个用例全部通过——路径/查询串/请求头/响应头 + 1.3MiB body 透传、`/iot` 301 与 SPA 隔离、无面板 token 可达 IoT 且面板 `/api/` 仍 401、SSE 在上游结束前即收到 `event: hello`、上游不可达 502 `iot_unavailable`。
- 黑盒集成 `tests/intg-api.test.cjs`：15/15 通过。
- 构建（`scripts/build.ps1 -Version 1.0.0`，随后修掉默认 upstream 空值警告并以 `-SkipFrontend` 重建最终 ARM 二进制）：
  - ARM 面板 `10,420,384 B`，sha256 `1ff015b0f844496d8fb513ae99cec082b456295271a9e1d52e41b8b1f3350f09`（与板端一致）
  - helper `3,342,496 B`（内容未变）；Windows 测试二进制 `11,038,720 B`
  - 前端产物仍为 `index-CC_HFuC6.css` 17,208 B、`index-BIIPnKAJ.js` 206,787 B
- 部署（`scripts/deploy.ps1 -SkipBuild`）：`[install] existing /etc/cca80-panel/panel.env kept`、`port 8080: no listener`、`DEPLOY_OK http://192.168.1.253/`；面板日志仅 `cca80-panel 1.0.0 listening on 0.0.0.0:80 (data=/var/lib/cca80-panel)`，无 proxy/redirect 告警；部署 RSS `VmHWM/VmRSS 9212 kB`，验收后 `MemoryCurrent=5,869,568`（约 5.6 MB）。

### 6.4.3 真机验收结果

**A. 80 单入口 + IoT 反代专项（`scripts/accept-port80-live.mjs` 26/26 通过，11:43 UTC，`docs/port80-result.json`）**

```
PASS  80 首页 200（直接响应，无跳转）  status=200 ct=text/html; charset=utf-8
PASS  80 /healthz 200 + version  status=200 version=1.0.0
PASS  80 首页静态资源 200  /assets/index-BIIPnKAJ.js:200/206787B /assets/index-CC_HFuC6.css:200/17208B
PASS  80 静态资源 /manifest.webmanifest 200  status=200 bytes=659
PASS  80 静态资源 /sw.js 200  status=200 bytes=1877
PASS  80 静态资源 /icons/icon-192.png 200  status=200 bytes=4772
PASS  80 登录成功（沿用现有密码，未重置）  status=200
PASS  80 核心 API /api/auth/me 200  status=200
PASS  80 核心 API /api/system/status 200  status=200
PASS  80 核心 API /api/music/library 200  status=200
PASS  80 核心 API /api/music/stations 200  status=200
PASS  80 核心 API /api/site/overview 200  status=200
PASS  80 /iot → 301 /iot/（IoT 后端重定向，非面板 SPA）  status=301 location=/iot/
PASS  80 /iot/ 返回 IoT 控制台页面（非面板 SPA）  status=200 bytes=487 panel=false
PASS  80 /iot/ 静态资源 CSS/JS/favicon 200  styles.css:200/14502B favicon.svg:200/619B manifest.webmanifest:200/327B js/app.js:200/8910B
PASS  80 /iot/api/healthz 200 status=ok  status=200 version=0.1.0 status_field=ok
PASS  80 /iot/api/auth/login 200（沿用现有 IoT 密码，未重置）  status=200 token_len=64 cookie_path_root=true
PASS  80 /iot/api/auth/me 200（Authorization Bearer 透传）  status=200 username=admin
PASS  80 /iot/api/auth/me 200（Cookie 透传）  status=200 username=admin
PASS  80 /iot/api/events/stream SSE 收到 hello 事件  bytes=59 first=event: hello
PASS  80 /iot/api/auth/logout 200（验收 IoT 会话已注销）  logout=200 me_after=401
PASS  8080 端口无监听（TCP 未建立连接）  timeout
PASS  访问 8080 端口失败  ECONNREFUSED
PASS  后台 cca80-iot 192.168.1.253:8090 TCP 可达  connect ok
PASS  后台 MQTT 192.168.1.253:1883 TCP 可达  connect ok
PASS  80 页面与静态构建产物无写死 :8080
PORT80_LIVE_DONE total=26 passed=26 failed=0
```

`docs/port80-result.json` 记录 `closed_port: 8080`、`iot.console_url=http://192.168.1.253/iot/#/login`、`iot.reverse_proxy_prefix=/iot`、`iot.login_status=200`、`iot.session_cleaned=true`，无 `legacy_base`；其中 `iot.upstream=http://192.168.1.253:8090` 是脚本对后台 8090 监听可达性的探测记录，面板代理实际转发目标为 `http://127.0.0.1:8090`。

**B. 浏览器 UI 验收（`scripts/ui-smoke.mjs` 11/11 通过，`consoleErrors=[]`）**

- 面板桌面 7 路由（`/`、`/system`、`/network`、`/bluetooth`、`/proxy`、`/site`、`/music`）与 `/login` 全部通过；
- `/iot/#/login` 桌面端（6.4 首版旧 IoT 登录页；SSO 单登录后已自动落到设备页，截图已更新并改名）：当时正文为 `CC-A80 IoT 网关 用户名 密码 登 录`，不含面板文案 `磁贴桌面`/`CC-A80 面板`，location 位于 `/iot/`；现截图 `docs/ui-iot-sso.png`（见 6.8）；
- `/iot/#/login` 移动端 390px（6.4 首版旧 IoT 登录页；SSO 单登录后已自动落到设备页，截图已更新并改名）：当时 `card=350px vw=390px scrollWidth=390px`，无横向溢出，非面板页面；现截图 `docs/ui-iot-sso-mobile.png`（见 6.8）；
- 面板 `/music` 桌面与 390px 移动端（`dropzone width=328px station=366px vw=390px scrollWidth=390px`）保持通过；截图 `docs/ui-dashboard.png`、`docs/ui-music-mobile.png` 已更新；
- IoT 登录页启动时对 `/iot/api/auth/me` 的 2 次未登录 401 探测（属预期鉴权探测）单独记录为 `expectedAuthProbes=2`，不计入非预期控制台错误，且脚本在存在非预期 console error 时会失败。

**C. 其他面板回归（仅 80 端口版上执行）**

- `accept-live.ps1` **48/48**（旧公网电台反代使用板端临时 `127.0.0.1:18099` 上游，测试后进程 30269 已停止、`/tmp/acc_upstream.py` 已删除）；
- `accept-station-live.mjs` **25/25**（`docs/live-station-result.json`，11:45:06 UTC，base=`http://192.168.1.253`）；
- `accept-upload-live.mjs` **13/13**（`docs/live-upload-result.json`，11:44:32 UTC，base=`http://192.168.1.253`）；
- 本地 Go 10 包全部 `ok`、`go vet` 无告警、集成 15/15。

**D. 板端运行态与哈希（部署后 SSH 实测）**

```
panel: MainPID=29074 ActiveState=active User=cca80 Group=cca80 AmbientCapabilities=cap_net_bind_service MemoryCurrent=5869568
iot:   MainPID=10889 ActiveState=active（部署前后相同；IoT 服务/数据库/密码未由面板侧修改）
ss -ltnp: *:80 cca80-panel pid=29074；*:8090 cca80-iot pid=10889；*:1883 cca80-iot pid=10889；无 8080 监听
8080 check: curl http://127.0.0.1:8080/ → curl: (7) Failed to connect ... Could not connect to server
binary sha256: 1ff015b0f844496d8fb513ae99cec082b456295271a9e1d52e41b8b1f3350f09（板端 = 本地 dist/cca80-panel）
data.json sha256: 31ceb887dd58cf614f12601c0515be896c5c56ad8dbb168503c5a246b538af39（部署前后一致）
panel.env sha256: 9ff061fd54f7cacf6ae6f9fddb262751902a149c2cb61e803bce2ade27feaca5（未改）
relayd/guard timer active；br0 192.168.1.253/24；ip rule 16800/16801/16802 正常；未重启板子
```

**E. 验收数据清理**

- 面板库：`station-live-*.mp3`、`live-upload*.wav`、`现场上传测试*.mp3` 已删除，`/var/lib/cca80-panel/music` 为空；`/api/music/library?refresh=1` 后 `library total=0`，`stations=0`、`playlists=0`、`radios=0`；`data.json` sha256 未变。
- IoT：验收登录创建的会话已通过 `/iot/api/auth/logout` 注销（200），旧 token 访问 `/iot/api/auth/me` 返回 401；未改 IoT 密码、未修改其数据库业务数据（仅正常登录/注销审计记录）。

### 6.4.4 本次改动文件

- 后端：`internal/app/iotproxy.go`（新增）、`internal/app/iotproxy_test.go`（新增）、`internal/app/app.go`（`Config.IoTUpstream`、`App.iotProxy` 组装）、`internal/app/app_routes.go`（SPA 前按方法挂载 `/iot` 与 `/iot/`）、`cmd/cca80-panel/main.go`（显式 `WriteTimeout: 0` 注释保护 SSE）
- 脚本：`scripts/accept-port80-live.mjs`（新增 `/iot` 301/页面/静态资源/healthz/登录+me+Cookie/SSE hello/logout 清理检查，保留 8080 无监听并输出 `iot` 摘要）、`scripts/ui-smoke.mjs`（新增 `/iot/#/login` 桌面与 390px 移动端检查及截图，过滤预期 401 鉴权探测并让非预期 console error 导致失败）
- 文档与证据：`README.md`、`CONTRACT.md`、`docs/acceptance-report.md`、`docs/port80-result.json`、`docs/live-station-result.json`、`docs/live-upload-result.json`、`docs/ui-iot-sso.png`（原 `ui-iot-login.png`，现为 SSO 设备页）、`docs/ui-iot-sso-mobile.png`（原 `ui-iot-mobile.png`）、`docs/ui-dashboard.png`、`docs/ui-music-mobile.png`、`docs/ui-station-live.png`；`dist/stage/README.md` 同步

### 6.5 代理管理空状态修复 + 面板 IoT 统一入口 + 板端核心安装（2026-12-25 13:14–13:27 UTC，最新复核）

> 本节为最新状态，覆盖并取代 6.3/6.4 中关于“IoT 8090 对外可达”“8090 可作为入口”的旧描述。

**A. `/proxy` 无订阅时白屏（根因与修复）**

- 根因：空库 `data.json` 中 `Proxy.Subscriptions` 为 nil，`GET /api/proxy/overview` 将其序列化为 `"subscriptions": null`；`web/src/views/Proxy.vue` 模板直接访问 `ov.subscriptions.length`，Vue 渲染抛错，页面只剩侧栏/顶栏，正文全部消失。
- 后端：`internal/proxy/proxy.go` 的 `Overview()` 对 `subscriptions`/`nodes`/`rules` 做 nil→`[]` 归一化；`internal/proxy/crud.go` 的 `SubList`/`NodeList`/`RuleList` 同样保证空库返回 `[]`。新增 `internal/proxy/overview_test.go`：空库 `Overview()` 序列化后三字段必须为 `[]`；列表方法 JSON 同样为 `[]`。
- 前端：`Proxy.vue` 新增 `normalizeOverview()`（`subscriptions/nodes/rules` 非数组则 `[]`，`cores/status` 对象兜底），`ov` 初始即为规范化对象；模板不再对可能为 null 的集合取 `.length`；`Dashboard.vue` 对 `/api/proxy/overview` 同样用 `Array.isArray` 归一化，`status` 合并默认值。
- 真机验证：`GET /api/proxy/overview`（空库）返回 `subscriptions`/`nodes`/`rules` 均为 JSON 数组、长度 0，`cores.sing_box.installed=true`、`cores.xray.installed=true`。无头 Chrome 打开 `http://192.168.1.253/proxy`：正文包含 `运行状态与核心检测`、`订阅导入`、`节点列表`、`路由与核心设置`、`分流规则`、`配置生成与预览` 及空态 `暂无订阅`/`暂无节点`/`暂无分流规则`，`consoleErrors=[]`；有数据状态另以临时节点/规则验证（核心表显示 1.14.11/26.12.22、节点与规则表正常、设置 1080/1081、点击“生成配置”出现 sing-box/xray 预览，无报错），随后已清理临时数据与生成配置（截图见 `docs/ui-proxy-data.png`）。
- 空状态 `POST /api/proxy/generate` 返回 400 `no_active_node`（提示“请先激活一个节点”），不崩溃；有临时节点时生成成功，`selected_core=sing-box`，两核心配置均生成。

**B. 面板 web 的 IoT 统一入口**

- `web/src/components/Layout.vue` 侧栏新增“◈ IoT 网关”，使用普通 `<a href="/iot/">` 整页跳转（不走 Vue Router、不指向独立后端端口）。
- `web/src/views/Dashboard.vue` 磁贴桌面新增“IoT 网关”磁贴：普通 `<a href="/iot/" class="tile">`，通过 `web/src/api.js` 的 `iotApi.health()` 请求同源 `GET /iot/api/healthz`（不附带面板凭据、失败返回 null），显示“运行中/离线”和版本号；请求失败优雅降级不影响其他磁贴。
- 前端源码 `web/src` 与构建产物 `web/dist` 均无 `8090`/`:8080` 引用；构建产物含 `/iot/` 链接与 `/iot/api/healthz`。
- 真机：首页实际显示侧栏“IoT 网关”与磁贴“运行中 · 版本 0.1.0”；无头 Chrome 点击磁贴后 `location.pathname=/iot/`，页面为 `CC-A80 IoT 网关` 登录页而非面板 SPA；直开 `/iot/` 同样正常；390px 移动端 `/iot/#/login` 正常（`card=350px, scrollWidth=390px`）。

**C. 8090 收敛与验收脚本/文档清理**

- `cca80-iot` HTTP `8090` 当前仅监听 `127.0.0.1:8090`（本机回环上游，不对外），旧 8090 控制台入口已移除、根路径不再提供独立 UI；MQTT `*:1883` 保持独立。
- `scripts/accept-port80-live.mjs`：移除工作站直连 8090 可达断言，不再访问板端 8090 根页面；保留 80 `/iot/` 全链路；新增 8090 外部连接拒绝（真机 `ECONNREFUSED`）、MQTT 1883 可达、`/api/proxy/overview` 集合数组断言、构建产物无 8090 入口断言；最终 **28/28**。
- `README.md`、`CONTRACT.md` 与本报告统一描述为“IoT HTTP 8090 本机回环上游，不对外；旧 8090 控制台入口已移除；统一入口 `http://192.168.1.253/iot/`（面板 web 侧栏/磁贴入口）”。历史小节 6.3/6.4 中“8090 可达”为当时状态，已由本节取代。

**D. 板端 sing-box / xray 安装与校验**

目标板确认：`armv7l`，Armbian-unofficial 27.02.0-trunk trixie，内核 `6.12.123-legacy-sunxi`。两者均取自官方 GitHub Releases 的稳定版 armv7/armhf 单文件资产，下载压缩包按官方 SHA-256 校验后解压安装，临时目录 `/tmp/cca80-cores-install` 已删除。

| 核心 | 版本（`cca80` 用户实测输出） | 安装路径/权限/大小 | 二进制 sha256 | 官方来源与归档 sha256 |
|---|---|---|---|---|
| sing-box | `sing-box version 1.14.11`（`go1.26.12 linux/arm`，CGO disabled） | `/usr/local/bin/sing-box`，root:root 0755，66,453,630 B，静态 ELF32 ARM（`ldd: not a dynamic executable`） | `cebd529ac929eddf78360160ae9beb501a4164e33a491d15f76d432b1efea757` | `https://github.com/SagerNet/sing-box/releases/download/v1.14.11/sing-box-1.14.11-linux-armv7.tar.gz`；归档 sha256 `a5ab2c914082f3f3c20fbb3608ffcc7fc13ca134889a0925dd46e0b64216e137`（与 GitHub API asset digest 一致） |
| Xray | `Xray 26.12.22 (Xray, Penetrates Everything.) cb0b20e (go1.27.5 linux/arm)` | `/usr/local/bin/xray`，root:root 0755，35,717,244 B，静态 ELF32 ARM（`ldd: not a dynamic executable`） | `097d2bec557a9254e54fb326a1a7214644dfaa1d4bda0d8136fd1ca0c8da2e6a` | `https://github.com/XTLS/Xray-core/releases/download/v26.12.22/Xray-linux-arm32-v7a.zip`；归档 sha256 `e3cc6a228c80c19083cb5a4499d84c060bfa27f8273af22ef88a74ca0aa3cfe6`（与官方 `.dgst` 的 SHA2-256、GitHub API asset digest 一致） |

- 以 `cca80` 用户执行 `/usr/local/bin/sing-box version` 与 `/usr/local/bin/xray version` 均正常快速输出，无架构/glibc/非法指令错误。
- 面板实时检测：`GET /api/proxy/overview` 返回 `cores.sing_box={installed:true,path:/usr/local/bin/sing-box,version:"sing-box version 1.14.11"}`、`cores.xray={installed:true,path:/usr/local/bin/xray,version:"Xray 26.12.22 ..."}`，`core_selected=sing-box`，`status.running=false`。
- 当前未配置订阅/节点/规则，未启动真实外部代理。`accept-live.ps1` 在检测到核心已安装时**不调用** `POST /api/proxy/start`，改为仅验证核心识别；`proxy generate` 临时节点验证后已删除节点/规则并清空 `/var/lib/cca80-panel/proxy/configs` 与 `runtime`。验收过程中旧脚本曾因“无核心”假设误触发一次测试 `cca80-proxy.service`（配置为测试用 127.0.0.1 节点，因缺 TLS 启动失败、未建立 1080/1081 监听、未向外转发流量），已停止并删除该单元/配置/运行标记，`systemctl status cca80-proxy` 显示 unit 不存在；`data.json` 哈希保持不变。

**E. 本轮回归结果与最终板端状态**

| 项目 | 结果 |
|---|---:|
| `go test -count=1 ./...`（10 个含测试包） | 全部 ok |
| `go vet ./...` | 无告警 |
| `tests/intg-api.test.cjs` | 15/15 |
| `scripts/accept-port80-live.mjs` | **28/28** |
| `scripts/ui-smoke.mjs` | **13/13**，`consoleErrors=[]`，`expectedAuthProbes=3` |
| `scripts/accept-live.ps1`（已适配核心已安装场景） | **48/48** |
| `scripts/accept-station-live.mjs` | **25/25** |
| `scripts/accept-upload-live.mjs` | **13/13** |

- 最终面板：`cca80-panel` PID `4984`，`ActiveState=active`，`User=cca80 Group=cca80`，`AmbientCapabilities=cap_net_bind_service`，`MemoryCurrent=6,193,152`（约 5.9 MB，部署初查 2,072,576）；`*:80` 监听；日志仅 `cca80-panel 1.0.0 listening on 0.0.0.0:80 (data=/var/lib/cca80-panel)`。
- 最终监听：`*:80 cca80-panel(pid 4984)`、`127.0.0.1:8090 cca80-iot(pid 4632)`、`*:1883 cca80-iot(pid 4632)`；无 8080、无 1080/1081；`cca80-iot` 最终 PID 4632（面板侧未操作该服务）。
- 外部连通性：工作站 `curl http://192.168.1.253:8090/` 连接失败，TCP 探测 `ECONNREFUSED`；`192.168.1.253:1883` TCP 可达；8080 无监听且访问失败。
- 最终哈希：面板二进制 `/opt/cca80-panel/cca80-panel` = `dist/cca80-panel` = `49d39344c59566a489ba9db7e1059e051ddeda1a4df5c6e4ad09ab486fe73117`（10,420,384 B）；helper `3,342,496 B` 未变；`data.json` = `31ceb887dd58cf614f12601c0515be896c5c56ad8dbb168503c5a246b538af39`（未改）；`panel.env` = `9ff061fd54f7cacf6ae6f9fddb262751902a149c2cb61e803bce2ade27feaca5`（未改）。
- 清理后数据：`/var/lib/cca80-panel/music` 0 文件；`/var/lib/cca80-panel/proxy/configs`、`runtime` 各 0 文件；API `library total=0, stations=0, playlists=0, radios=0, pages=1`；代理 `subs=0, nodes=0, rules=0, active="", running=false`；IoT 验收会话已 logout（旧 token `/me` 401）；`/tmp/acc_upstream.*` 与临时验收脚本已删除。

### 6.6 登录页用户名/密码输入框对齐修复（2026-12-25 16:03 UTC / 本地 2026-12-26 00:03）

**根因**：`web/src/views/Login.vue` 用户名 `<input v-model="username" autocomplete="username">` 缺少 `type="text"`，而 `web/src/styles/global.css:134` 只匹配 `input[type="text"], input[type="password"], input[type="number"]...`，用户名框落回浏览器默认控件样式，导致宽度/高度/内边距/边框/背景与密码框不一致。

**修复**：
- `Login.vue` 用户名输入框补 `type="text"`，保留 `autocomplete="username"`、`required`、`autofocus`。
- `Login.vue` scoped 样式显式约束 `.login-card input`：`display:block; width:100%; box-sizing:border-box; height:40px; padding:9px 11px; border:1px solid var(--border); border-radius:9px; font-size:13.5px; line-height:20px; color/background` 与全局输入框一致；`:focus` 统一 `border-color: var(--accent-2)` + `box-shadow: 0 0 0 3px rgba(20,184,166,.18)`。
- 标签显式左对齐；登录按钮 `width:100%; box-sizing:border-box; min-height:40px` 与输入框同宽；底部 `.foot-hint` 居中、`line-height:1.65`、`overflow-wrap:anywhere` 处理窄屏换行。
- 卡片 `box-sizing:border-box`，390px 视口下页面 padding 20px、卡片 350px、内宽 296px，无横向溢出。

**`scripts/ui-smoke.mjs` 新增登录页测量**：清除 Cookie 后真实打开未登录 `/login`（此前已登录会被路由重定向到首页），通过 `getComputedStyle` + `getBoundingClientRect` 断言用户名/密码框宽度差 ≤1px、高度差 ≤1px 且 40px、字号一致、padding/border/radius/背景/focus 边框与焦点环一致、`autocomplete=username`、标签左对齐且与输入框左边对齐、按钮与输入框同宽、底部提示不横向溢出；390px 移动端重复测量并断言无横向溢出。面板 `/api/auth/me` 401 与 IoT `/iot/api/auth/me` 401 均记为 `expectedAuthProbes`，非预期 console error 仍使验收失败。

| 视口 | 用户名框 | 密码框 | 字号 | padding | 按钮宽 | 卡片宽 | 标签/输入框/按钮左边 | 横向溢出 |
|---|---|---|---:|---|---:|---:|---|---|
| 桌面 1280px | 326×40 px | 326×40 px | 13.5px | 9px 11px | 326px | 380px | 477 / 477 / 477 px | 无（scrollWidth=1280） |
| 移动 390px | 296×40 px | 296×40 px | 13.5px | 9px 11px | 296px | 350px | 47 / 47 / 47 px | 无（scrollWidth=390） |

- 两种视口下输入框 border 均为 `1px solid rgb(34, 48, 77)`、圆角 `9px`、背景色一致；focus 时边框与焦点环计算结果一致且与默认边框不同；底部提示单行居中显示（高 20px，`scrollWidth<=clientWidth`），390px 无截断。
- 截图证据：`docs/ui-login.png`（桌面，1280×900）、`docs/ui-login-mobile.png`（390×844，DPR 2）。

**回归结果（登录页修复版，仅重新构建并部署 `cca80-panel`）**
- `scripts/ui-smoke.mjs`：**14/14 通过**（7 面板路由 + 首页 IoT 侧栏/磁贴 + 点击磁贴跳转 `/iot/` + `/iot/` + 移动 `/music` + 移动 `/iot/#/login` + `/login` 桌面/移动测量），`consoleErrors=[]`，`expectedAuthProbes=5`。
- `scripts/accept-port80-live.mjs`：**28/28 通过**（80 首页/静态资源/登录/核心 API+代理空库数组、`/iot/` 全链路、8080 无监听/访问失败、8090 外部 `ECONNREFUSED`、MQTT 1883 可达、产物无 8080/8090 入口）。
- 最终面板：PID `15303`，`ActiveState=active`，`User=cca80 Group=cca80`，`AmbientCapabilities=cap_net_bind_service`，`MemoryCurrent=6,504,448`（约 6.2 MB）；仅 `0.0.0.0:80` 监听；服务正常启动并保持 `active`（验收期间日志出现一次既有 `superfluous response.WriteHeader` 提示，不影响任何接口/回归结果）。
- 板端二进制 sha256：`d32837d29f649b36e26a4b8babc842d7d6aa2c342246a7f861e352666cbf47c0`（大小 10,420,384 B，与 `dist/cca80-panel`、`dist/stage/cca80-panel` 一致）；helper `3,342,496 B` 未变。
- `data.json` sha256 `31ceb887dd58cf614f12601c0515be896c5c56ad8dbb168503c5a246b538af39` 未改；`panel.env` `9ff061fd...` 未改；`cca80-iot` PID `4632` 未由面板侧操作，`127.0.0.1:8090` + `*:1883` 监听不变；`relayd`/netplan/网络与板子未重启/未改动；music/proxy 测试目录仍为 0 文件。

### 6.7 firerouter 品牌与 logo 集成（2026-12-25 16:16 UTC / 本地 2026-12-26 00:16）

**品牌资产**
- 已从 `docs/brand/` 复制/替换到前端静态目录，`docs/brand/` 原样保留：
  - `web/public/icons/firerouter-mark.svg`（1310 B，viewBox `0 0 512 512`，深色底 + 橙红火焰 F + 青绿描边）
  - `web/public/icons/icon-512.png`（160759 B，实测 512×512）
  - `web/public/icons/icon-192.png`（33482 B，实测 192×192）
  - `web/public/icons/icon-180.png`（32448 B，实测 180×180）
- `docs/brand/firerouter-lockup.svg`（2376 B）、`firerouter-lockup.png`（170067 B，1200×360）作为品牌资产保留，未改为运行时资源。

**前端品牌替换（仅用户可见品牌，技术命名不变）**
- `web/src/views/Login.vue`：`A8` 文本块替换为 `<img class="brand-logo" src="/icons/firerouter-mark.svg" alt="firerouter logo" width="56" height="56" />`；`h1` 改为 `firerouter` 字标（`fire` 暖橙渐变 `#ffd166→#fb923c→#f43f5e` + `router` 浅色 `#eef4ff`，30px、700）；副标题保持 `Armbian 设备管理控制台`；输入框对齐样式保持不变。
- `web/src/components/Layout.vue`：侧栏 logo 换为同图标 `<img class="brand-logo" ... width="34" height="34" />`，`brand-name` = `firerouter`，`brand-sub` = `Armbian 设备管理控制台`；`web/src/styles/global.css` 增加 `.brand-text{min-width:0}`、`brand-sub` 10.5px 单行省略保护；232px 侧栏实测 `subClipped=false`，不挤压/不溢出。
- `web/src/views/Dashboard.vue`：副文案改为 `firerouter 设备总览 · 数据来自各状态接口`。
- `web/src/router/index.js`：`/login` 增加 `meta.title: '登录'`，`router.afterEach` 统一设置 `document.title = 'firerouter · 页面名'`（无页面名回退 `firerouter · Armbian 设备管理控制台`）。
- `web/index.html`：`<title>firerouter · Armbian 设备管理控制台</title>`，description 同步；新增 `<link rel="icon" type="image/svg+xml" href="/icons/firerouter-mark.svg">`，保留 `icon-192.png` favicon 与 `icon-180.png` apple-touch-icon。
- `web/public/manifest.webmanifest`：`name`/`short_name` = `firerouter`，description = `firerouter · Armbian 设备管理控制台`，icons 增加 SVG 图标并保留 192/512/180 PNG。
- `internal/store/store.go`：新建库默认 `welcome` 示例页正文改为 `欢迎使用 firerouter`（既有 `data.json` 未改动，历史示例页内容不迁移；见下方哈希保持）。
- `internal/app/iotproxy_test.go`：SPA 隔离断言由旧品牌 `CC-A80 面板` 更新为 `firerouter`（`/iot/` 不得包含面板品牌、`/iotx` 仍走面板 SPA）。
- **未改动**：systemd 服务 `cca80-panel`/`cca80-iot`、二进制 `cca80-panel`、helper、目录/路径、API 路径、硬件型号 `CC-A80`、IoT 控制台自身页面（`CC-A80 IoT 网关` 由 IoT 前端维护）。

**Service Worker（`web/public/sw.js`）**
- 缓存名升级为 `firerouter-v1`；`activate` 仅清理 `cca80-panel-*` 旧面板缓存并 `clients.claim()`，不误删同源 IoT 缓存；`install` 仍预缓存 `/` 并 `skipWaiting()`。
- `isExcluded()` 排除 `p === '/iot' || p.startsWith('/iot/')`（覆盖 `/iot`、`/iot/`、`/iot/api/*`），同时保留 `/api/`、`/site/`、`/site-files/`、`/healthz` 排除；非 GET、跨源请求直接放行。`/iotx` 不会被 `startsWith('/iot/')` 误伤。
- `scripts/ui-smoke.mjs` 使用无头 Chrome（`--unsafely-treat-insecure-origin-as-secure=http://192.168.1.253` 仅用于在局域网 HTTP 下验证 SW）：先在 `/healthz` 预置旧 `cca80-panel-v1` 缓存，进入首页让新 SW 安装接管并 reload，再断言：`controller=true`、`script=http://192.168.1.253/sw.js`、`caches.keys()=["firerouter-v1"]`（旧缓存已清）、`caches` 含 `/` 与 2 个 `/assets/*`、`/icons/firerouter-mark.svg` 已入缓存、`iotCached=[]`、`fetch('/iot/')=200`、`fetch('/iot/api/healthz')=200`。

**`scripts/ui-smoke.mjs` 品牌与对齐断言（17/17 通过）**
- 品牌资源/manifest/sw.js：`firerouter-mark.svg` 200 且 SVG content-type/包含火焰橙 `#fb923c` 与青绿描边 `#2dd4bf`；三个 PNG 200 且宽高实测 512/192/180；manifest `name/short_name=firerouter`、description 含 `Armbian 设备管理控制台`、含 SVG icon；`sw.js` 含 `const CACHE = 'firerouter-v1'`、`/iot` 排除、旧缓存清理；`/login` HTML 含新 title/description/SVG favicon/apple-touch-icon。
- 首页/侧栏：所有 7 个面板路由文档标题匹配 `firerouter · 页面名`；首页 `firerouter 设备总览`、侧栏 `firerouter` + `Armbian 设备管理控制台`、logo `34×34` 且 `naturalWidth>0`、侧栏宽 232px、副标题 `subClipped=false`、品牌区无溢出、正文不含旧 `A8`/`CC-A80 面板`。
- 登录页（清除 Cookie 后真实打开未登录 `/login`）：logo `56×56` 且加载成功、`h1=firerouter` 且 `.fire` 使用 `linear-gradient`、副标题精确、标题 `firerouter · 登录`、正文不含旧 `A8`/`CC-A80 面板`；用户名/密码框宽度差/高度差 ≤1px、高 40px、字号 13.5px、padding/border/radius/背景/focus 一致、`autocomplete=username`、标签左对齐、按钮同宽、底部提示不溢出、桌面与 390px 无横向溢出。

| 视口 | 用户名框 | 密码框 | 字号 | padding | 按钮宽 | 卡片宽 | 标签/输入框/按钮左边 | 登录 logo | 横向溢出 |
|---|---|---|---:|---|---:|---:|---|---|---|
| 桌面 1280px | 326×40 px | 326×40 px | 13.5px | 9px 11px | 326px | 380px | 477 / 477 / 477 px | 56×56 px | 无（scrollWidth=1280） |
| 移动 390px | 296×40 px | 296×40 px | 13.5px | 9px 11px | 296px | 350px | 47 / 47 / 47 px | 56×56 px | 无（scrollWidth=390） |

- 截图证据（更新）：`docs/ui-login.png`（桌面 1280×900，firerouter 字标 + logo + 对齐输入框）、`docs/ui-login-mobile.png`（390×844 DPR2）、`docs/ui-dashboard.png`（侧栏 firerouter + 新 logo）；`docs/ui-iot-sso.png`/`ui-iot-sso-mobile.png` 在 6.8 单登录后已更新为 IoT 设备页（原 `ui-iot-login.png`/`ui-iot-mobile.png` 改名）。

**回归结果与最终板端状态（firerouter 品牌版，仅重新构建并部署 `cca80-panel`）**

| 项目 | 结果 |
|---|---:|
| `go test -count=1 ./...`（10 个含测试包） | 全部 ok |
| `go vet ./...` | 无告警 |
| `tests/intg-api.test.cjs` | 15/15 |
| `scripts/accept-port80-live.mjs` | **31/31** |
| `scripts/ui-smoke.mjs` | **17/17**，`consoleErrors=[]`，`expectedAuthProbes=5` |
| `scripts/accept-live.ps1` | **48/48** |
| `scripts/accept-upload-live.mjs` | **13/13** |
| `scripts/accept-station-live.mjs` | **25/25** |

- 最终面板：`cca80-panel` PID `17501`，`ActiveState=active`，`User=cca80 Group=cca80`，`AmbientCapabilities=cap_net_bind_service`，`MemoryCurrent=6,746,112`（约 6.4 MB，部署初查 VmRSS 9332 kB）；仅 `*:80` 监听；`/healthz` `{ok:true,version:"1.0.0"}`；`/iot/api/healthz` `{status:"ok",version:"0.1.0"}`。
- 最终哈希：面板二进制 `/opt/cca80-panel/cca80-panel` = `dist/cca80-panel` = `dist/stage/cca80-panel` sha256 `89e82b36e1dc76148dbe02328d0598e8a21fb060477346d5353e0347281f3c3e`（10,616,992 B）；helper sha256 `69fe883d6e58cd082e0ab9a17c5879d9a29b7f5fb006450996bbd40e4e667e39`（3,342,496 B，未变）；Windows 测试二进制 `dist/cca80-panel.exe` 11,233,792 B，sha256 `5d7af2ace279751895a846cbaafb0d1f621072e019f3d57dfb32bae6cd60e259`。
- `data.json` sha256 `31ceb887dd58cf614f12601c0515be896c5c56ad8dbb168503c5a246b538af39`（未改）；`panel.env` sha256 `9ff061fd54f7cacf6ae6f9fddb262751902a149c2cb61e803bce2ade27feaca5`（未改）；`cca80-iot` PID `4632` 未由面板侧操作，`127.0.0.1:8090` + `*:1883` 监听不变；`relayd`/netplan/networkd/板子未重启/未改动；`music/`、`proxy/configs/`、`proxy/runtime/` 均 0 文件（验收临时电台上游已停止、测试曲目/歌单/电台/配置已清理）。
- 说明：`accept-live.ps1` 的旧公网电台反压用例使用板端临时 `127.0.0.1:18099` Python 上游（8192 B `audio/mpeg`，`icy-name: ACC-Upstream`），测试后进程与 `/tmp/acc_upstream.py` 已清理；`accept-port80-live.mjs` 结果保存 `docs/port80-result.json`（31/31，time `2026-12-25T16:17:07Z`）。

### 6.8 面板 `/iot` SSO 单登录（代理门禁 + HMAC 注入 + 前端整页跳转，2026-12-25 16:29–16:41 UTC / 本地 2026-12-26 00:29–00:41）— 历史阶段，IoT 页面口径已被 6.9 内嵌 SPA 取代

**背景与边界**
- 目标：彻底消除面板与 IoT 控制台的双重登录：用户只从 80 端口 `/iot/` 进入，只登录 firerouter 面板一次；面板 `/iot` 代理用面板会话向 `127.0.0.1:8090` 注入 SSO 头；已登录访问 `/iot/#/login` 自动落到 IoT 设备页；面板退出后 `/iot/` 立即重新要求登录。
- 固定契约未改 IoT 代码：密钥 `/etc/firerouter/sso.key`（64 位 hex，`root:firerouter-sso 0640`，IoT 侧创建）；面板服务加 `SupplementaryGroups=firerouter-sso`；`CCA80_IOT_SSO_KEY_FILE` 可覆盖密钥路径（默认 `/etc/firerouter/sso.key`）；只构建/部署/重启 `cca80-panel.service`，不改 IoT 代码/服务/数据库/密码/relayd/netplan，不重启板子。

**面板后端实现（`internal/app`）**
- `iotproxy.go` 重写为 `iotProxy`（`reverse`、`sessions`、`keyFile`）：
  - `resolveIoTSSOKeyFile`：显式 `Config.IoTSSOKeyFile`（单测）> 环境变量 `CCA80_IOT_SSO_KEY_FILE` > 默认 `/etc/firerouter/sso.key`。
  - `loadIoTSSOKey`：每次请求读取、trim 换行，要求恰好 64 位 hex（允许小写/大写 hex，按 trim 后原始字节做 HMAC key，与 IoT `internal/api/sso.go` 一致）；文件缺失/不可读/空/非法格式即错误。
  - `iotSSOMAC`：`HMAC-SHA256(key, username UTF-8)` 输出小写 hex。
  - 会话校验 `validatePanelSession`：先 `cca80_session` Cookie，再面板 `Authorization: Bearer` 回退（过期 Cookie + 有效 Bearer 仍通过）。
  - **未登录**：`/iot/api/...` 或非 GET 请求 → `401` JSON `{"error":{"code":"sso_required","message":"请先登录 firerouter"}}` + `Cache-Control: no-store`；GET 且路径非 `/iot/api/`（含 `/iot`、`/iot/`）→ `302` + `Location: /login?redirect=<url.QueryEscape(原 RequestURI)>` + `Cache-Control: no-store`；均不转发上游。
  - **已登录但密钥不可用**：`503` JSON `{"error":{"code":"sso_unavailable","message":"SSO 密钥不可用"}}` + `Cache-Control: no-store`（fail-closed，不降级未鉴权透传/旧 IoT 登录，不连上游）。
  - **已登录转发前清洗**（Rewrite）：删除所有大小写与多值 `X-FireRouter-*` 客户端头；删除 `Authorization`；从 `Cookie` 过滤 `cca80iot_session`，保留 `cca80_session`、其余 Cookie、`X-CSRF`、查询串、路径；保留客户端 `X-Forwarded-*`/`Forwarded`；注入 `X-FireRouter-User: <面板用户名>` 与 `X-FireRouter-Auth: <lowercase hex HMAC>`。
  - **保持原能力**：路径不 StripPrefix、查询串原样；`FlushInterval=-1`、`DisableCompression=true`、`ResponseHeaderTimeout=0`（SSE 不受压缩/超时缓冲）；不设面板层 body 上限；上游不可达 `502 iot_unavailable`。
- `app.go`：`Config.IoTSSOKeyFile` 接入并按 `cfg.IoTSSOKeyFile, cfg.IoTUpstream, a.auth` 构造代理；`app_routes.go` 仅更新 `/iot` 注册注释。

**前端实现（`web/src/views/Login.vue`）**
- 新增 `safeRedirect`：仅允许站内相对路径，拒绝外站 origin、`//`、反斜杠、控制字符与 `/login`（防循环/开放重定向）；新增 `isIoTLocation`：path 精确 `/iot` 或前缀 `/iot/`。
- 登录成功后：`redirect` 指向 `/iot`（`/iot`、`/iot/`、`/iot?...` 等站内相对地址）→ **整页 `window.location.assign(redirect)`**（避免被 Vue 通配路由吞回首页）；其他站内 redirect 仍 `router.push`。
- 面板登出核查：`POST /api/auth/logout` 为同源 Cookie-only 请求，无额外 CSRF 头/Content-Type/body 要求；Go 单测与真机/无头浏览器验证 200、清除 `cca80_session`、旧会话立即失效，随后 `/iot/` 立即 302 `/login?redirect=%2Fiot%2F`。

**部署配置与密钥权限**
- `deploy/cca80-panel.service` 新增 `SupplementaryGroups=firerouter-sso`；已安装到 `/etc/systemd/system/cca80-panel.service`（sha256 `95b88e27ca7364b0aa5995d370757560824ff3a8b053a71e3c55d1779d1c0cf4`）。
- `deploy/install-board.sh` 幂等 SSO 段：确保系统组 `firerouter-sso` 存在并加入 `cca80`；`/etc/firerouter` 为 `root:root 0755`；若 `sso.key` 不存在则 `umask 077; set -C`（noclobber）原子生成 64 位 hex；已有 key 永不覆盖，`chown root:firerouter-sso` + `chmod 0640`；仅校验 64 位 hex/权限并记录日志，不打印 key。`deploy/panel.env.example` 增加注释项 `CCA80_IOT_SSO_KEY_FILE`。
- 部署时 IoT 团队已先创建 `/etc/firerouter/sso.key`（16:29 UTC）；安装日志显示 `reused (never overwritten)`、`root:firerouter-sso 640 64-hex ok`。
- 最终板端：`/etc/firerouter` `root:root 755`；`/etc/firerouter/sso.key` `root:firerouter-sso 640 65 B`（64 hex + 换行，`64 lower_hex`）；`getent group firerouter-sso` → `firerouter-sso:x:982:cca80,cca80-iot`；`cca80-panel` PID 20705 `ActiveState=active User=cca80 Group=cca80 SupplementaryGroups=firerouter-sso`；`cca80-iot` PID 20177 `ActiveState=active SupplementaryGroups=bluetooth firerouter-sso`（面板侧未操作）；面板仅监听 `*:80`，IoT 仅 `127.0.0.1:8090` + `*:1883`，8080/1080/1081 无监听；未重启板子。
- 只部署 `cca80-panel`：二进制 sha256 `bed5508614f252ab04ccdead9b1d4d0d2e90a510db85a6948621f2c1c441142b`（10,616,992 B，与本地 `dist/cca80-panel`、`dist/stage/cca80-panel` 一致）；helper 未变 `69fe883d...`；`data.json` 保持 `31ceb887...`；`panel.env` 保持 `9ff061fd...`。

**IoT 侧先行上线与单登录端到端验证**
- 面板部署时 IoT 团队新版本已先行运行：`/opt/cca80-iot/cca80-iot`（PID 20177，version `0.1.0`，`build_time=2026-12-25T16:28:35Z`，`commit=nogit`）；`/iot/js/api.js` 含 `sso_required`/`panelLoginUrl`/`redirectToPanelLogin`。因此原本“等 IoT 上线后复跑”的单登录浏览器验收已当场执行（未改 IoT 代码）。
- 真机 `curl`：未登录 `GET /iot/` → `302 Location: /login?redirect=%2Fiot%2F` + `Cache-Control: no-store`；未登录 `GET /iot/api/healthz` → `401 {"error":{"code":"sso_required","message":"请先登录 firerouter"}}` + `no-store`。
- 面板 Cookie 登录后：`/iot/api/healthz` → 200 `{"status":"ok","version":"0.1.0",...}`；`/iot/api/auth/me` → 200 `{"expires_at":0,"must_change_password":false,"sso":true,"sso_user":"admin","username":"admin"}`；`/iot/api/events/stream` 收到 `event: hello`。

**测试结果（SSO 版全量）**

| 项目 | 结果 |
|---|---:|
| `go test -count=1 ./...`（10 个含测试包） | 全部 ok，0 失败 |
| `go vet ./...` | 无告警（退出码 0） |
| `tests/intg-api.test.cjs`（`dist/cca80-panel.exe`） | **15/15** |
| `scripts/accept-port80-live.mjs` | **36/36**（`docs/port80-result.json` 已更新） |
| `scripts/ui-smoke.mjs` | **21/21**，`consoleErrors=[]`，`expectedAuthProbes=4`，`iotSSOReady=true`，`knownErrors` 6（见下） |
| `scripts/accept-live.ps1` | **48/48** |
| `scripts/accept-upload-live.mjs` | **13/13**（已清理测试音频、刷新曲库） |
| `scripts/accept-station-live.mjs` | **25/25**（已清理测试文件，`data.json` 哈希保持） |

- `accept-port80-live.mjs` 单登录覆盖：未登录 `/iot` → `/login?redirect=%2Fiot`、`/iot/` → `/login?redirect=%2Fiot%2F`；`/iot/api/healthz` 与 `/iot/api/events/stream` 401 `sso_required`；面板登录 Cookie 后 `/iot` 301 `/iot/`、`/iot/` 200 IoT 页面非面板 SPA、静态资源 200、healthz 200、me 200 `sso=true username=admin`、SSE `event: hello`；Cookie-only `POST /api/auth/logout` 200 清 `cca80_session`，旧 Cookie 再访问 `/iot/` 302、访问 API 401；8080 无监听、8090 外部拒绝、MQTT 1883 可达、构建产物无 8080/8090 入口。
- `ui-smoke.mjs` 单登录覆盖（真实无头 Chrome）：先捕获面板 `cca80_session` 并用 Node 探针确认 `iotSSOReady=true`；点击 IoT 磁贴/已登录 `/iot/`/移动端 `/iot/#/login` 均严格断言 `ssoReady=true`、`path=/iot/`、`hash=#/devices`、正文含 `MQTT / BLE 设备列表`、无 `input[type=password]`、无 `CC-A80 IoT 网关` 登录页；新增 4 项面板单登录流程：① 未登录 `/iot/` → `/login?redirect=%2Fiot%2F`；② 页面表单填 `admin/cca80-admin` 点击登录一次 → 整页跳转 `/iot/` 设备页；③ 浏览器 Cookie 下 `/iot/api/healthz` 200；④ 同源 `fetch('/api/auth/logout',{method:'POST',credentials:'same-origin'})` 200 后 `/iot/` 立即回登录页。SW 断言保持：`keys=["firerouter-v1"]`、`iotCached=[]`、`/iot=200`、`/iot/api=200`。
- 截图证据（更新/改名）：`docs/ui-iot-sso.png`（已登录 `/iot/` 桌面设备页，原 `ui-iot-login.png` 改名，内容不再是旧 IoT 登录页）、`docs/ui-iot-sso-mobile.png`（已登录 `/iot/#/login` 390px 自动落到设备页，原 `ui-iot-mobile.png` 改名）；`docs/ui-login.png`/`ui-login-mobile.png`/`ui-dashboard.png`/`ui-music-mobile.png` 同步本轮刷新；脚本 `ui-smoke.mjs` 输出路径已改为新文件名。
- **已知遗留（IoT 前端侧，未改 IoT）**：IoT `index.html` 的 `<link rel="manifest" href="./manifest.webmanifest">` 缺少 `crossorigin="use-credentials"`，Chrome 按规范请求 manifest 时不带 Cookie，被面板 `/iot` 会话门禁 302 到 `/login`，把登录 HTML 当 manifest 解析，产生 6 条控制台错误 `Manifest: Line: 1, column: 1, Syntax error. http://192.168.1.253/iot/manifest.webmanifest`。本地对照实验已确认给该 `<link>` 加 `crossorigin="use-credentials"` 后 Chrome 会带 Cookie、manifest 200 且无报错；为不破坏固定契约未放宽 `/iot` 鉴权。`ui-smoke.mjs` 将该条归入 `knownErrors`（打印 `knownErrors=[...] count=6`，不计 `errors`/失败），待 IoT 团队补属性后自动消失。退出瞬间 IoT 在途请求 `/iot/api/rooms` 的 401 归入 `expectedAuthProbes=4`（预期鉴权探测），不计 console error。
- 本轮改动文件：`internal/app/iotproxy.go`、`internal/app/iotproxy_test.go`、`internal/app/app.go`、`internal/app/app_routes.go`、`web/src/views/Login.vue`、`deploy/cca80-panel.service`、`deploy/install-board.sh`、`deploy/panel.env.example`、`scripts/accept-port80-live.mjs`、`scripts/ui-smoke.mjs`、`README.md`、`CONTRACT.md`、`docs/acceptance-report.md`、截图/结果 JSON。
- 明确未改：IoT 代码/服务/数据库/密码、`relayd`/netplan/networkd/helper、8080/8090 外部入口；未重启板子。

## 6.9 firerouterIoT 内嵌整合与界面回归（2026-12-25 17:40–18:00 UTC 左右，最新口径）

> 本节为 80 端口 IoT 前端最新口径：6.8 中“`/iot/` 200 返回 IoT 独立页面/`#/devices`、IoT manifest 告警”为历史阶段记录，已被本节内嵌 firerouterIoT SPA 方案取代。

- **需求**：取消 80 端口独立 IoT 前端，将设备/规则/日志/设置/系统内嵌进面板 firerouter Vue SPA，品牌统一为 `firerouterIoT`；保持 `/iot/api/*` 面板会话门禁 + SSO HMAC 反向代理与 `/iot` 单登录。
- **实现**：
  - `internal/app/app_routes.go`：`GET /iot`、`/iot/` 已登录 302 `/iot/devices`，未登录 302 `/login?redirect=%2Fiot%2Fdevices`；`GET /iot/*` 非 API 返回面板 firerouter SPA（不再返回 IoT 独立页面）；`/iot/api` 与 `/iot/api/*` 全方法继续走受保护反代；非 GET 非 API 返回 JSON 405。
  - `web/src/views/iot/*` 内嵌设备/规则/日志/设置/系统 5 个视图，侧栏 `firerouterIoT` 分组，路由标题 `firerouter · firerouterIoT <页面>`；站点名称统一 `firerouterIoT`。
  - **SSE 连接池修复**：此前 `Layout.vue` 所有页面无条件建立 IoT SSE 且整页跳转/bfcache 不关闭，耗尽同源 HTTP/1.1 6 连接池导致 `/iot/api/devices` 排队卡“加载中”。现仅在 `/iot` 或 `/iot/*` 路由调用 `connectIoTSSE()`，离开即 `closeIoTSSE()`，监听 `pagehide` 关闭与 `pageshow.persisted` 重连，卸载移除监听。
- **测试结果**：
  - `scripts/accept-port80-live.mjs` **46/46**：未登录 `/iot`、`/iot/`、`/iot/devices` 302 面板登录且 redirect 正确；`/iot/api/healthz`、SSE 未登录 401 `sso_required`；已登录 `/iot`、`/iot/` 302 `/iot/devices`；`/iot/devices` 与旧 `/iot/js/app.js` 均返回面板 SPA；非 GET 非 API 405 JSON；`/iot/api/healthz|auth/me|events/stream|devices|rules|rule-logs|settings|system/status` 经代理正常（`settings.site_name="firerouterIoT"`，SSE `event: hello`）；Cookie-only 登出后 `/iot*` 立即 302 登录、API 401；8080 无监听、8090 外部拒绝、MQTT 1883 可达。
  - `scripts/ui-smoke.mjs` **38/38、`UI_SMOKE_DONE fail=0`**：面板 7 路由 + `/iot/devices|rules|logs|settings|system` 5 项（firerouter 壳 + 侧栏 + SSE 已连接 + 站点名 `firerouterIoT`）+ `/iot/`、`/iot/#/login` 已登录落到 `/iot/devices` + 移动端无溢出 + 面板表单登录一次 + 顶栏退出与退出后门禁；`consoleErrors=[]`、`expectedAuthProbes=6`、`iotSSOReady=true`；旧 manifest 告警已随独立 IoT 页面取消而消失。
  - `tests/intg-api.test.cjs` **15/15**；`go test -count=1 ./...` 全包 ok；`go vet ./...` 无告警。
- **截图**：`docs/ui-iot-devices.png`、`ui-iot-rules.png`、`ui-iot-settings.png`、`ui-iot-devices-mobile.png`、`ui-dashboard.png`、`ui-login.png`、`ui-login-mobile.png`、`ui-network.png`；旧 `ui-iot-sso.png`、`ui-iot-sso-mobile.png`、`ui-music-mobile.png` 已清理（不再对应当前页面）。
- **未回归**：`/iot` 代理与 SSO 契约不变，`cca80-iot` 服务/DB/WiFi/SSO 密钥未触碰。

## 6.10 br0 管理 IP 可配置（`mgmt-set` + 两阶段 180s + systemd timer 自动回滚，2026-12-25 18:03–18:19 UTC / 本地 2026-12-26 02:03–02:19）

- **需求**：管理 IP 不再固定受保护不可改；新增独立「管理 IP（br0 主地址）」配置卡、`PUT /api/network/mgmt-ip`、helper `mgmt-set --cidr`、动态 `overview`、额外 IP 通用化（不再硬编码拒 `.253`）、relayd/pre/guard 从 `/etc/default/cca80-relayd` 动态读取当前管理 IP；修改走 180s 两阶段待确认，超时由 systemd timer 自动回滚；最终恢复 `192.168.1.253/24`，不重启板子、不改 WiFi/SSO/IoT DB。
- **后端 / netcfg / helper**：
  - `internal/netcfg/netcfg.go`：新增 `ValidateMgmtCIDR`（裸 IPv4→`/24`；前缀 1–32；拒绝网络/广播/组播与保留段/`0.0.0.0/8`/`127/8`/`169.254/16`/`224/4` 及以上；允许跨网段与同值幂等）；`ValidateExtraCIDRs` 改为通用校验 + 拒绝重复条目、不再硬编码拒 `.253`；`Overview` 新增 `management_cidr`（保留 `management_ip`）；`Pending` 新增可选 `target`；`MgmtSet` 调用 `mgmt-set --cidr`。
  - `internal/netcfg/netcfg_linux.go`：`readConfiguredMgmtCIDR()` 从 `10-mgmt-label.conf` 读取当前管理 CIDR（回退 env / `br0:1` 标签），`extra_addresses` 按当前管理 IP 排除并始终为数组；Windows 桩返回空数组。
  - `internal/helper/helper.go` 白名单加入 `mgmt-set`；`internal/helper/netplan.go` 同步 `ValidateMgmtCIDR`/`ValidateExtraCIDR`；`internal/helper/helper_linux.go`：
    - `cmdMgmtSet`：校验 + pending 互斥（`pending_exists`）+ 与 `20-panel-extra.conf` 冲突检查 + 同值幂等；备份 `10-mgmt-label.conf` 与 `relayd.env` 到 `/var/lib/cca80-panel/backups/net-<id>/`；原子写 label（0644）与 `/etc/default/cca80-relayd`（0644，`MGMT_IP`/`MGMT_CIDR`）；**先** arm 180s timer 再 `networkctl reload` + `systemctl restart relayd.service`；最多 24×500ms 轮询校验 br0 新 CIDR 出现/旧 CIDR 消失/额外地址保留/relayd active 且 `-L <newIP>`/rules 16800+16802/table 16800 `src <newIP>`；失败恢复+停 timer+`validation_failed`；成功写 pending（`action:"mgmt"`、`target:<CIDR>`）。
    - `armRollbackTimer` 使用 `systemd-run --unit=cca80-netrollback-<id> --on-active=<120|180>s --timer-property=AccuracySec=1s`（首次真机发现默认 timer 松弛导致回滚晚约 20s，加入 `AccuracySec=1s` 后按 `expires_at` 秒级触发）。
    - `restoreBackup("mgmt")` 恢复 `10-mgmt-label.conf` 与 env → `networkctl reload` → 重启 relayd，最长 10s 等待旧 CIDR 恢复；`net-confirm` 仅停 timer/删 pending；`net-rollback` 按 pending.Action 恢复，由 systemd timer 独立执行。
    - `readMgmtInfo`/`checkMgmt`/`validateExtras`/`cmdExtraSet`/`cmdWifiConnect`/`waitForWifiConnect`/`readOverview` 全部改为学习当前管理 IP，移除硬编码 `192.168.1.253`。
  - `internal/helperclient/client.go`：`call` 改为 `context.WithoutCancel(ctx)` + 独立 `WithTimeout(45s)`，浏览器因 IP 切换断连不再杀 helper；新增 `TestCallSurvivesParentContextCancel` 单测。
  - `internal/app/handlers_net.go` 新增 `handleNetMgmtIP`（校验失败 400 `invalid_argument`，helper 错误 `writeHelperError`，成功/同值返回差异响应）；`app_routes.go` 注册 `PUT /api/network/mgmt-ip`。
- **前端**：
  - `web/src/views/Network.vue`：新增 `[data-mgmt-card]`「管理 IP（br0 主地址）」卡片，显示当前 `management_cidr`、可编辑 `[data-mgmt-input]`、`[data-mgmt-save]`「保存管理 IP（待确认）」，示例 `192.168.1.252/24`/`192.168.10.253/24`/`192.168.11.253/24`，裸 IPv4 默认 `/24`，说明修改会断连、180s 倒计时内需从新地址访问登录并点「确认保持」否则自动回滚、新地址需当前电脑可达；额外 IP 区改为「不能与当前管理 IP 重复 / 最多 4 个 / 不重复」，删除「管理地址 192.168.1.253 受保护不可填写」，`loadAll` 后回填 `extra_addresses`；pending 横幅兼容 `action:"mgmt"`（标签「管理 IP」并显示 `target`）；顶部受保护文案改为 relayd 伪桥规则不直接修改、管理 IP 受两阶段+自动回滚保护；mgmt 断连类错误不误报失败并提示「网络地址切换中，若当前页面失去连接请稍后尝试原/新地址」；有 pending 时变更按钮禁用。
  - `web/src/views/System.vue` relayd 说明改为「三地址伪桥 relayd（伪桥规则不直接修改；管理 IP 可在「网络与 WiFi」页配置）」；`web/src/api.js` 新增 `networkApi.setMgmtIP`。
  - `scripts/ui-smoke.mjs` `/network` 更新断言（管理 IP 卡/输入 `192.168.1.253/24`/按钮/额外 textarea 初始空/旧提示不存在/新提示存在/受保护文案），**38/38 通过**，截图 `docs/ui-network.png`。
- **relayd 动态配置与部署安全**：
  - `E:\work\cca80\relayd\relayd.service`：`EnvironmentFile=/etc/default/cca80-relayd` + `ExecStart=... -L ${MGMT_IP}`。
  - `cca80-relayd-pre.sh`：source env，检查 br0 `inet $MGMT_CIDR`，table 16800 路由 `src "$MGMT_IP"`；`cca80-relayd-guard.sh`：动态 `src $MGMT_IP` 校验，并在 `/run/cca80-panel-net.json` 或活跃 `cca80-netrollback-*.timer` 存在时让位（不与 helper 抢重启 relayd）。
  - `relayd/deploy-relayd.sh`：不再覆盖现有 `10-mgmt-label.conf`/env，仅缺失时初始化；仍含 `netplan apply`，本次未运行，改为手工备份安装 service/pre/guard/env 并 `daemon-reload` + `systemctl restart relayd.service`。
  - `panel/deploy/install-board.sh` 与 `scripts/deploy.sh` 预检改为读取当前管理 CIDR（缺失回退 env）校验 br0 持有该 CIDR 且 relayd active；`scripts/deploy.sh`/`deploy.ps1` 支持 `CCA80_HOST` / `-TargetHost` 覆盖默认 `192.168.1.253`。
- **部署记录**：
  - 备份（板端）：`deploy.ps1` 首次部署自动备份旧二进制/服务/env 到 `/var/lib/cca80-panel/backups/install-20261225-180227/`（旧 `cca80-panel` sha256 `b65a6ffec6f87120ad58e5707f5a32108858d9aff2ed2b3be9b2b8aa303f34f6`、旧 `cca80-panel-helper` `69fe883d6e58cd082e0ab9a17c5879d9a29b7f5fb006450996bbd40e4e667e39`、旧 unit、`panel.env`）；`10-mgmt-label.conf` 原值 `.253/24` 另见 `/root/cca80-relayd-backup/10-mgmt-label.conf`；旧 relayd service/pre/guard 上传暂存于 `/root/cca80-relayd-mgmt/`。说明：原计划的独立 `/root/cca80-mgmt-ip-backup-<ts>/` 目录未实际生成（`/root/cca80-mgmt-ip-backup.latest` 为空），实际依赖 deploy `install-*` 备份 + 当前配置核验；测试后临时目录/`net-*` 备份已清理。
  - 板端安装 `/etc/default/cca80-relayd`（`MGMT_IP=192.168.1.253`/`MGMT_CIDR=192.168.1.253/24` 0644）、新 service/pre/guard（`sh -n` 通过），重启 relayd 一次后 active、`-L 192.168.1.253`、rules 16800/16801/16802、table 16800 `src 192.168.1.253`。
  - `deploy.ps1 -SkipBuild` 部署 panel/helper 成功（最终一轮 18:13:23 UTC 重启 `cca80-panel`，healthz 200 version 1.0.0）；未重启 `cca80-iot`/DB/WiFi/SSO，未重启板子。
  - **最终 SHA-256（本地与板端一致）**：
    - `/opt/cca80-panel/cca80-panel`：`3cd4257a7347f678097387c4d2e94ded8dd1d4be4f38823492b0ad4230b3adfe`（10,748,064 B）
    - `/usr/local/libexec/cca80-panel-helper`：`e81f46355320ea2b379aa6f7dce2a9e0b03ca5bcea56f1a15ceeb062d0a3d3d9`（3,342,496 B）
    - 本地 `dist/cca80-panel.exe`：`45FC81FA74985D78CA0249C78DA6682170AD705903EF456F6937BAD19A9C7CAC`（11,344,896 B）
    - `/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf`：`ae10e6448800a10e7e886d61de312a04806d10cafdd358edce3cc74959d98d0a`
    - `/etc/default/cca80-relayd`：`f9757490faef53f4e8ca915fd596c312a1ebd070024bf3e620b0184d22ba7bfb`
    - `/usr/local/sbin/cca80-relayd-pre.sh`：`6f64f5142812b63f71732ccc6935d8a4ab04b81a6c27fe9aba69eae942c0033e`
    - `/usr/local/sbin/cca80-relayd-guard.sh`：`6496b82c845600c6da6dcc9dd5915f3de05c9714004c0f6512f79a52eb2821b1`
- **自动化测试**：
  - `go vet ./...` 0 告警；`go test -count=1 ./...` 全部包 ok（含 `internal/helperclient` 取消免疫、`internal/helper` `ValidateMgmtCIDR`/冲突、`internal/netcfg` 表驱动校验/动态 overview）。
  - `tests/intg-api.test.cjs` **15/15**（含 `PUT /api/network/mgmt-ip` 转发 `mgmt-set --cidr 192.168.10.253/24`、非法 mgmt 400 不调 helper、额外 `.253` helper 冲突 502）。
  - `scripts/accept-port80-live.mjs` **46/46**；`scripts/ui-smoke.mjs` **38/38 fail=0**。
- **真机 API 预检**（`docs/_mgmt_precheck.sh` 已跑并清理）：
  - `overview`：`management_ip=192.168.1.253`、`management_cidr=192.168.1.253/24`、`extra_addresses=[]`、`pending=null`、relayd `{active:true,rules_ok:true,route_ok:true}`。
  - `PUT /api/network/mgmt-ip {"cidr":"192.168.10.0/24"}` → 400 `invalid_argument`（网络地址）；`224.0.0.1/24` → 400（组播/保留）；同值 `192.168.1.253` → 200 `{ok:true,unchanged:true,target:"192.168.1.253/24"}`；额外 IP `.253` → 502 `invalid_argument`（当前管理 IP 冲突）；`/run/cca80-panel-net.json` 不存在。
- **真机流程 A（同网段切换 + 客户端断连 + 确认保持 + 恢复基线）**：使用 `curl --max-time 1.5` 发 `PUT /api/network/mgmt-ip` 模拟浏览器断连：
  1. `.253 → 192.168.1.252/24`：curl 1.5s 超时返回 `HTTP=000`（客户端断开）；约 2s 后 `http://192.168.1.252/healthz` 可达；新地址登录后 `overview` 返回 `management_ip=192.168.1.252`、`pending={action:"mgmt",target:"192.168.1.252/24",id:...,expires_at:...}`、relayd 全 true；SSH `.252` 核实 `10-mgmt-label.conf` 已写新 CIDR、env 已写 `MGMT_IP=192.168.1.252`、`br0` 仅 `192.168.1.252/24`（旧 `.253` 消失）、relayd `-L 192.168.1.252` active、rules 16800/16801/16802、table 16800 `src 192.168.1.252`、rollback timer 已 arm；在新地址调用 confirm 返回 `{"ok":true}`，`pending:null`，旧 `.253` 不可达，`cca80-panel/cca80-iot/relayd/guard` 全 active。
  2. `192.168.1.252/24 → 192.168.1.253/24`：同样 1.5s 断连后约 2s 新地址 `.253` 可达，pending `action:"mgmt" target:"192.168.1.253/24"`，`br0` 仅 `.253/24`、relayd `-L 192.168.1.253`、table 16800 `src 192.168.1.253`、timer 在；从 `.253` confirm 返回 `{"ok":true}`，pending `null`、timer 0、`.252` 不可达。
  - 最终部署后（含 timer/guard 微调）复跑流程 A 同样通过：`.253→.252→确认`、`.252→.253→确认` 均成功，最终基线恢复。
- **真机流程 B（不确认等待 systemd timer 自动回滚）**：
  - 首轮：提交 `.252/24` 不确认，timer 实际约 200s 才触发（晚约 20s，原因 systemd timer 默认 1 分钟 AccuracySec）；当时仍成功恢复 `.253/24`，但为与 180s 倒计时一致，helper `armRollbackTimer` 增加 `--timer-property=AccuracySec=1s`，guard 在 pending/timer 活动期间跳过重启 relayd。
  - 最终验证：提交 `.252/24`（`expires_at=2026-12-25T18:16:59Z`），客户端仍 1.5s 断连后 helper 完成；`br0=.252`、pending `action:"mgmt" target:"192.168.1.252/24"`；不确认等待，`journalctl` 显示 `cca80-netrollback-a85845fedbeff779.service` 于 `18:17:00 UTC` 启动（与 `expires_at` 秒级一致）；随后 `http://192.168.1.253/healthz` 恢复 200；SSH 核实 `br0` 仅 `192.168.1.253/24`、`10-mgmt-label.conf`/env 恢复 `.253`、relayd `-L 192.168.1.253` active、pending 文件不存在、timer 0、rules 16800/16801/16802、table 16800 `src 192.168.1.253`、`cca80-panel/cca80-iot/relayd/cca80-relayd-guard.timer` 全 active；`guard` 在 pending 期间仅 `Finished` 未重启 relayd，操作完成后按 20s 周期正常巡检。
  - 额外验证重启 relayd（不重启板子）：`systemctl restart relayd.service` 后 `ExecStartPre=/usr/local/sbin/cca80-relayd-pre.sh` 退出码 0，relayd active `-L 192.168.1.253`，rules/table 16800 `src 192.168.1.253` 正常；`sh -n` pre/guard 通过。
- **最终状态**：管理 IP `192.168.1.253/24`；`br0` 仅 `.253/24`；额外地址 `[]`；无 pending、无 rollback timer；`cca80-panel.service` active、`cca80-iot.service` active、`relayd.service` active、`cca80-relayd-guard.timer` active；`/iot` 与 SSO 不回归（`accept-port80-live` 46/46）；未重启板子，未改 WiFi/SSO/IoT DB。
- **豁免/遗留**：跨网段真实流程（如 `192.168.10.253/24` 提交后不确认等待回滚）未在真机执行（会失联 2–3 分钟；按用户允许豁免），仅单测/校验覆盖 `192.168.10.253/24`、`192.168.11.253/24` 及裸 IP→`/24`；同网段 A/B 与 relayd 动态重启均已真机验证。`relayd/deploy-relayd.sh` 未运行（仍含 `netplan apply` 会触 WiFi），已在文档注明管理 IP/relayd 更新使用手工安装 service/pre/guard/env + 重启 relayd。板端备份目录与 `/root/cca80-relayd-mgmt/`、`/root/cca80-panel-deploy/` 及测试产生的 `backups/net-*`、临时脚本已清理（保留最终基线二进制/配置）。
- **本轮改动文件**：`internal/netcfg/*`、`internal/helper/{helper.go,helper_linux.go,netplan.go,netplan_test.go}`、`internal/helperclient/{client.go,client_test.go}`、`internal/app/{handlers_net.go,app_routes.go}`、`web/src/{api.js,views/Network.vue,views/System.vue,components/Layout.vue}`、`tests/{helpers/fake-helper.cjs,intg-api.test.cjs}`、`scripts/{ui-smoke.mjs,deploy.sh,deploy.ps1,accept-port80-live.mjs}`、`deploy/install-board.sh`、`E:\work\cca80\relayd\{relayd.service,cca80-relayd-pre.sh,cca80-relayd-guard.sh,deploy-relayd.sh}`、`README.md`、`CONTRACT.md`、`docs/acceptance-report.md`。

## 6.11 旧独立 IoT 静态 URL 下线收尾（2026-12-26 02:45–02:50 UTC / 本地 10:45–10:50，最新口径）

- **背景**：firerouterIoT 内嵌后 `/iot/*` 非 API 路径由 `handleIoTShell` 当作 SPA 路由兜底，`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js/*` 在匿名/已登录下均会得到 200 面板 HTML；IoT 回环 `/iot/api/*` 与回环 manifest 本身正常。本轮仅在面板侧清理旧静态 URL，不影响正常功能。
- **实现**：
  - `internal/app/app_routes.go`：在泛匹配 `GET /iot/{rest...}` 之前，对 `GET/POST/PUT/DELETE/PATCH/OPTIONS` × 8 条旧静态精确路径（`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js`、`/iot/js/{$}`、`/iot/js/{rest...}`）注册 `handleIoTLegacyStaticGone`；避开 Go 1.22 ServeMux 与 `GET /iot/{rest...}` 的方法/路径特异性冲突（无 panic）。
  - `internal/app/iotproxy.go`：新增 `handleIoTLegacyStaticGone`，先设 `Cache-Control: no-store`，再 `WriteError(w, 404, "not_found", "旧独立 IoT 静态资源已下线，请使用面板入口")`（`WriteError`→`WriteJSON` 设 `Content-Type: application/json; charset=utf-8`）；无 `Location`、不 302 登录、不返回 SPA HTML、不访问 IoT 上游。
  - `internal/app/iotproxy_test.go`：`TestIoTSPARoutesServePanelSPAAndNoIoTIndependentFrontend` 覆盖匿名与带有效 `cca80_session` Cookie 两种场景：9 条旧路径（含查询串、`/iot/js`、`/iot/js/`、`/iot/index.html`）均 404 JSON、`application/json*`、`no-store`、无 `Location`、`code=not_found`、message 含「旧独立 IoT 静态资源已下线」、不含 SPA HTML；POST 旧 manifest 匿名/登录均 404；legacy 请求上游命中 0；`/manifest.webmanifest` 仍 200 且 `name=="firerouter"`；`/iot/devices` SPA 200 与 `/iot/api/healthz` 反代断言保留。
  - `tests/intg-api.test.cjs`：新增第 16 个 test，覆盖匿名与面板 Cookie 登录访问旧静态路径均 404 JSON/`no-store`/无 `Location`/不返回 SPA；已登录 `/iot/devices` 200 HTML；`/manifest.webmanifest` 200 JSON；`/iot/api/healthz` 匿名 401 `sso_required` + `no-store`。
  - `scripts/accept-port80-live.mjs`：文件头口径更新；新增面板 `/manifest.webmanifest` JSON 专项（`name=firerouter`、icons、content-type 含 json）；匿名块新增 5 条 legacy 路径（manifest/sw.js/styles.css/favicon.svg/js/app.js）404 JSON 检查；已登录块把原「旧 `/iot/js/app.js` 返回 SPA」替换为全部 legacy 路径 404 JSON 检查（46 → **48 项**）。
  - `scripts/ui-smoke.mjs`：静态段匿名检查 `/iot/manifest.webmanifest` 404 JSON；已登录浏览器 `fetch` 检查 `/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/js/app.js` 均 404 JSON、非 SPA HTML、不 redirect；`expectedLegacyProbes=3` 仅过滤这 3 条预期 404 探测（38 → **40 项**）。
- **自动化与构建**：
  - `go vet ./...` 无告警；`go test -count=1 ./...` 全包 ok（含 `internal/app`）。
  - `powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1 -Version 1.0.0` → `BUILD_OK`；新产物：`dist/cca80-panel` sha256 `6BF30E1A1F8AE5A7CC975EE3037A6EA4F8344DDEA352B79866C69CA136C2D7FC`（10,748,064 B，ELF32 ARM）、`dist/cca80-panel.exe` `6C59D4F7EDC40B0186DA997C1C27A54E52975888049286DF15F19C769F205736`（11,347,456 B）、`dist/cca80-panel-helper` 未变 `E81F46355320EA2B379AA6F7DCE2A9E0B03CA5BCEA56F1A15CEEB062D0A3D3D9`。
  - 本地黑盒集成 `tests/intg-api.test.cjs` **16/16** 通过（新 exe）；真机 `scripts/accept-port80-live.mjs` **48/48** 通过（`docs/port80-result.json` 更新）；真机 `scripts/ui-smoke.mjs` **40/40、`UI_SMOKE_DONE fail=0`**（`consoleErrors=[]`、`expectedAuthProbes=6`、`expectedLegacyProbes=3`、`iotSSOReady=true`）。
- **部署与板端 curl 验证**：
  - `deploy.ps1 -Version 1.0.0 -SkipBuild` → `DEPLOY_OK`，仅重启 `cca80-panel.service`（未重启 `cca80-iot`/relayd/板子，未改 WiFi/netplan/SSO/IoT DB）；板端 `/opt/cca80-panel/cca80-panel` sha256 `6bf30e1a1f8ae5a7cc975ee3037a6ea4f8344ddea352b79866c69ca136c2d7fc` 与本地一致，healthz 200 version `1.0.0`。
  - 板端 `curl`（匿名与面板登录 Cookie 两轮）：`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/js/app.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html` 均 `HTTP=404`、`Content-Type: application/json; charset=utf-8`、`Cache-Control: no-store`、无 `Location`，body 为 `{"error":{"code":"not_found","message":"旧独立 IoT 静态资源已下线，请使用面板入口"}}`；匿名 `/iot/devices` 302 `/login?redirect=%2Fiot%2Fdevices`；已登录 `/iot/devices` `200 text/html`（面板 SPA），`/iot` 302 `/iot/devices`；匿名/已登录 `/manifest.webmanifest` 均 `200 application/manifest+json`（`name:"firerouter"`）；匿名 `/iot/api/healthz` 401 `sso_required` + `no-store`，已登录 200 `{"status":"ok",...}`（IoT 回环代理与 SSO 未回归）。
  - 最终状态：管理 IP `192.168.1.253/24`（`br0` 仅 `192.168.1.253/24`）；无 pending、无 rollback timer；`cca80-panel.service`、`cca80-iot.service`、`relayd.service`、`cca80-relayd-guard.timer` 均 `active`。
- **改动文件**：`internal/app/{app_routes.go,iotproxy.go,iotproxy_test.go}`、`tests/intg-api.test.cjs`、`scripts/{accept-port80-live.mjs,ui-smoke.mjs}`、`CONTRACT.md`、`README.md`、`docs/acceptance-report.md`、`dist/{cca80-panel,cca80-panel.exe,stage/*}`。
- **保留行为**：`/manifest.webmanifest` 200 JSON；`/iot`、`/iot/` 302 `/iot/devices`（匿名 302 面板登录）；`/iot/devices` 等真实 SPA 路由 200 HTML；`/iot/api/*` 反代与 SSO 不变；IoT 8090 回环 API/SSE 保留；`/iotx` 仍面板 SPA。

## 6.12 蓝牙页面配对 / 连接 / 断开 / 移除（2026-12-26 06:20–06:46 UTC / 本地 14:20–14:46，最新口径）

- **需求与安全边界**：在面板 `/bluetooth` 增加设备操作按钮（配对/连接/断开/移除配对），解决用户问“蓝牙如何配对”时当前只有开关/扫描的问题。真机不配对未知邻居设备、不修改既有配对状态；真实 happy-path 需用户用真实设备点击验证，报告明确记录。
- **helper（`internal/helper/helper.go` 分发 + `helper_linux.go` + `bt_common.go`）**：
  - 新增 `bt-pair` / `bt-connect` / `bt-disconnect` / `bt-remove`，参数严格为 `--mac MAC`，`exec.Command("bluetoothctl", ...)` 直传不拼 shell；`NormalizeBTMAC` 要求 6 组十六进制（大小写兼容→大写），拒绝空/非法/广播 `FF:FF:FF:FF:FF:FF`，helper 层再校验一次（handler 层也校验返回 400 `invalid_argument`）。
  - `bt-pair`：先检查 `bluetoothctl show` 可用且 `Powered: yes`（否则 `bluetooth_unavailable`）；`bluetoothctl info MAC` 预检设备已扫描到（未扫描/不存在直接可读 `bluetooth_pair_failed`，不等 12s）；先 `pairable on`，再 `bluetoothctl --agent NoInputNoOutput --timeout 12 pair MAC`（`runCmd` 总超时 20s）；**不信退出码**，清理 ANSI/CR 后解析输出并 `bluetoothctl info MAC` 确认 `Paired: yes`；成功后 `bluetoothctl trust MAC` 自动信任；返回刷新后的 `devices` + `status`（`paired:true`）+ message「配对成功，已自动信任」（trust 失败时提示自动信任失败）；失败 `bluetooth_pair_failed`，从非噪声输出提取原因（Device not available / AuthenticationFailed / timeout 等）转中文并附「需要输入配对码/人工确认的设备请用 SSH bluetoothctl 交互配对」。
  - `bt-connect`：`bluetoothctl --timeout 12 connect MAC`，`info` 校验 `Connected: yes`；失败 `bluetooth_connect_failed`。`bt-disconnect`：`bluetoothctl --timeout 10 disconnect MAC`，`info` 校验已断开；失败 `bluetooth_disconnect_failed`。`bt-remove`：预检设备存在且已配对，`bluetoothctl remove MAC` 后刷新 `devices` 确认无该 MAC；失败 `bluetooth_remove_failed`。四者统一成功 `{ok:true,devices,status,message?}`、失败 `{ok:false,error:{code,message}}`，共享 `listBTDevices()` 与 `parseBTInfo` 解析 `Paired:`/`Connected:`/`Trusted:`，清理 ANSI/CR。
  - `parseBTShow` 顺带解析 `Controller <MAC>` 作为 status.address；单测新增 `internal/helper/bt_common_test.go`（MAC 校验表驱动、ANSI/CR 与 info/show/devices 解析、not available/AuthenticationFailed/ConnectionFailed 原因与 SSH 提示文案）。
- **Service / API / 前端**：
  - `internal/bluetooth/bluetooth.go`：`Service` 增加 `opMu sync.Mutex`，串行化 `Power/Scan/Pair/Connect/Disconnect/Remove`；新增 `OperationResult{devices,status,message}` 与 `Pair/Connect/Disconnect/Remove`，成功后更新 cache；`Status` 增加可选 `paired`。
  - `handlers_bt.go` + `app_routes.go`：新增 `POST /api/bluetooth/{pair,connect,disconnect,remove}`（body `{mac}`，沿用 auth/CSRF）；handler 用 `helper.NormalizeBTMAC` 校验非法 MAC 返回 400 `invalid_argument`（helper 0 调用）；成功 200 `{ok:true,devices,status,message?}`；错误映射 `invalid_argument`→400、`bluetooth_unavailable`/`bluetooth_pair_failed`/`bluetooth_connect_failed`/`bluetooth_disconnect_failed`/`bluetooth_remove_failed`→409 保留 helper message、未知 helper 错误→502 保留原 code/message（不吞）。
  - `web/src/api.js` `bluetoothApi` 增加 `pair/connect/disconnect/remove(mac)`；`Bluetooth.vue` 设备表新增操作列（未配对=配对；已配对未连接=连接+移除配对；已连接=断开+移除配对），`actingMac`/`actingAction` 按设备记录并显示「处理中…」，按钮在控制器不可用/未上电/扫描中/操作中禁用；成功 toast + 返回 `devices/status` 更新，失败 `errToast`；移除前确认；提示文案说明可列表直接操作、配对成功自动信任、需配对码/人工确认的设备失败后用 SSH `bluetoothctl` 交互配对；390px 移动端 `.bt-table-wrap` 内部滚动、页面不溢出。
- **自动化测试**：
  - `go vet ./...` 无告警；`go test -count=1 ./...` 全包 ok（含新增 helper MAC/解析/错误文案单测）。
  - `tests/helpers/fake-helper.cjs` 增加 `bt-pair/connect/disconnect/remove` 成功与领域失败响应；`tests/intg-api.test.cjs` 新增第 16 个 test（总计 **17/17**）：4 个新 API 正确转发规范化大写 `--mac` 参数、成功响应含 `devices/status/message`（pair `status.paired:true`）、非法/空/广播 MAC 4 路由均 400 `invalid_argument` 且不调用 helper、4 类 helper 领域错误均 409 且保留 code/message、未知 helper 错误 502 保留 code/message。
  - `scripts/accept-port80-live.mjs`：**48/48** 通过（`docs/port80-result.json` `total=48 passed=48 failed=0`）。
  - `scripts/ui-smoke.mjs`：通过 CDP `Fetch` 仅拦截 `/api/bluetooth/devices` 返回三态 mock 设备（不执行真实配对），断言操作列出现「配对」「连接+移除配对」「断开+移除配对」且按钮启用、说明文案含自动信任/SSH 交互配对，并断言 390px 移动端页面无横向溢出；总计 **42/42、`UI_SMOKE_DONE fail=0`**、`consoleErrors=[]`、`expectedLegacyProbes=3`、`iotSSOReady=true`。
- **部署与板端验证（仅重启 cca80-panel；未重启板子/IoT/bluetooth 服务）**：
  - `scripts/build.ps1 -Version 1.0.0` → `BUILD_OK`；最终构建产物（含同时落盘的前端 `Layout.vue` 调整）：`dist/cca80-panel` sha256 `902881FDA6D524233DAF49E5945C1021238B2596DDC91350203FEFC48F8787DA`、`dist/cca80-panel-helper` sha256 `70A92B1AD73A50D737721F83BD1127C80C916FBA006275371A48932F0BBCACC1`、`dist/cca80-panel.exe` sha256 `AED37303016E4B0A18CA1E99661F917F486E9D1C2DAD1E5132944EB8A7BF0484`。
  - `scripts/deploy.ps1 -Version 1.0.0 -SkipBuild` → `DEPLOY_OK`；仅 `cca80-panel.service` restart（helper 文件随部署更新，无 helper 服务）；最终板端 `/opt/cca80-panel/cca80-panel` sha256 `902881fda6d524233daf49e5945c1021238b2596ddc91350203fefc48f8787da`、`/usr/local/libexec/cca80-panel-helper` sha256 `70a92b1ad73a50d737721f83bd1127c80c916fba006275371a48932f0bbcacc1` 与本地一致；healthz 200 version `1.0.0`；最终二进制上复验蓝牙状态/非法 400/未知 MAC 4 操作 409/未登录 401 全部一致通过。
  - 板端 `curl`（登录 Cookie，localhost）：`GET /api/bluetooth/status` → 200 `available:true,powered:true,discovering:false,address:"02:2C:18:7D:3D:92",name:"cubieboard4",hci:"hci0"`（0.19s）；`GET /api/bluetooth/devices` → 200 `{"devices":[]}`；`POST /api/bluetooth/pair` 非法/广播/空 MAC → 400 `invalid_argument`（`MAC 地址需为 XX:XX:XX:XX:XX:XX 格式` / `不能使用广播 MAC 地址 FF:FF:FF:FF:FF:FF` / `MAC 地址不能为空`，0.004s）；不存在/未扫描 MAC `66:77:88:99:AA:99` 的 `pair/connect/disconnect/remove` 均 **409**（0.25–0.27s，不挂起）：`bluetooth_pair_failed`「配对失败：设备不可用（not available，未扫描到或已离开范围）；请确认设备处于配对模式且在附近；需要输入配对码/人工确认的设备请用 SSH bluetoothctl 交互配对」、`bluetooth_connect_failed`「连接失败：设备不可用（not available，未扫描到或已离开范围）；请确认设备已配对、已开启且在附近」、`bluetooth_disconnect_failed`「断开失败：设备不存在或不可用（尚未配对/未扫描到）」、`bluetooth_remove_failed`「移除配对失败：设备不存在或未配对」；未登录调用 401 `unauthorized`。
  - 验证后板端状态：`bluetooth.service`、`cca80-panel`、`cca80-iot`、`relayd`、`cca80-relayd-guard.timer` 均 `active`；`bluetoothctl show`：`Powered: yes`、`Pairable: no`（未触发 `pairable on`）、`Discovering: no`；`devices Paired`/`devices Connected` 均为空（未新增已配对设备、未产生缓存垃圾）；无待确认/回滚操作，管理 IP `192.168.1.253/24` 未变。
  - **真实配对未执行**：无安全可配对测试设备，按要求不擅自配对用户手机/附近邻居设备；面板按钮与 mock 流程已验收，真实配对需用户用真实蓝牙设备在 `/bluetooth` 点击「配对」验证（如需输入配对码/人工确认则用 SSH `bluetoothctl` 交互）。
- **改动文件**：`internal/helper/{helper.go,helper_linux.go,bt_common.go,bt_common_test.go}`、`internal/bluetooth/bluetooth.go`、`internal/app/{handlers_bt.go,app_routes.go}`、`web/src/{api.js,views/Bluetooth.vue}`、`tests/helpers/fake-helper.cjs`、`tests/intg-api.test.cjs`、`scripts/ui-smoke.mjs`、`CONTRACT.md`、`README.md`、`docs/acceptance-report.md`、`dist/{cca80-panel,cca80-panel-helper,cca80-panel.exe,stage/*}`。

## 6.13 Web 上传固件升级 OTA（`/ota` + helper `ota-*` + initramfs 写盘，2026-12-26，未真机 OTA/未部署板端）

- **需求**：此前说明「Web 上传固件升级（OTA）仓库目前没有实现」，用户批注「需要实现」。本轮实现完整链路：浏览器上传 `.img.gz` → 面板流式校验并暂存 `/var/lib/cca80-ota/firmware.img.gz` + `meta.json` → 页面二次确认输入 `UPGRADE` → helper `ota-arm` 校验并写 `/etc/cca80-ota/pending` → 约 1.5s 后 helper `ota-reboot` 触发重启 → initramfs `scripts/local-top/cca80-ota` 在挂载根前把 gzip 读入 RAM、校验 sha256、`gzip -dc | dd of=/dev/mmcblk2 bs=1048576` 流式写整盘 → `sync` → `reboot -f` 进入新系统。**单分区无 A/B 回滚**，写入中断电/镜像异常将无法启动，需 FEL 重刷；页面已明示风险。
- **后端（Go）**：
  - 新增 `internal/ota/ota.go`：`ValidateImageFile` 流式 gunzip 并校验解压后大小（默认 1–4 GiB，上限 gz 1.5 GiB）、MBR `0x55AA`、p1 类型 `0x83` 且起始扇区必须 `8192`、p1 不超文件、ext4 魔数 `0xEF53` 且块数不超 p1、卷标必须 `armbi_root`；`StageUpload` 互斥（`TryLock`）、流式写 `.upload-*.part` 同时算 gz sha256、可选期望 sha、检查 helper `ota-status` 支持与剩余空间（保留 128MiB）、成功后原子 rename 并写 `meta.json`、失败不破坏已有暂存；`Status` 合并 helper 状态与本地 meta；`Arm` 校验 gz sha/img sha 与 meta 一致后调 `ota-arm`；`Disarm`、`Reboot`。环境变量 `CCA80_OTA_DIR`、`CCA80_OTA_MIN_IMAGE_BYTES`（测试用 ≥1MiB，默认 1GiB）、`CCA80_OTA_REBOOT_DELAY_MS`（默认 1500ms）仅用于测试覆盖。
  - 新增 `internal/app/handlers_ota.go` 并注册：`GET /api/ota/status`（登录）、`POST /api/ota/upload`（multipart `file`/`files`，仅 `.gz`，query 或前置表单 `sha256`，MaxBytesReader 上限+2MiB，流式读）、`POST /api/ota/flash`（body `{sha256,img_sha256,confirm}`，`confirm` 必须 `UPGRADE`；`ReadPending()!=nil` 返回 409 `network_pending`；响应后 goroutine 延迟调 `ota.Reboot`）、`POST /api/ota/disarm`、`DELETE /api/ota/firmware`（armed 时 409 `ota_pending_armed`）；错误映射：`*ota.Error` 用自带 HTTP 状态（`invalid_image` 400、`sha256_mismatch` 400/409、`too_large` 413、`insufficient_space` 507、`ota_not_supported`/`ota_staged_missing`/`ota_pending_armed`/`network_pending` 409 等），helper 领域 `ota_*`→409 保留 code/message、`invalid_argument`→400、其余→502 保留原 code/message。
  - 新增 `internal/ota/ota_test.go`：合成 8MiB 最小 CC-A80 风格镜像（MBR+ext4 `armbi_root`），覆盖合法/坏 gzip/坏 MBR/起点/类型/魔数/卷标/过小、StageUpload/meta、失败上传不覆盖旧文件、RemoveStaged、too_large。
- **helper（root）**：新增 `internal/helper/ota_common.go`、`ota_linux.go`，白名单加入 `ota-status/ota-arm/ota-disarm/ota-reboot`。`ota-status` 返回 `supported`（`/etc/cca80-ota/initrd-ready` 且 `/boot/uInitrd` 存在）、`pending_armed`、`free_bytes`（`Statfs` Bavail×Bsize）、`disk_bytes`（`/sys/block/mmcblk2/size`×512）；`ota-arm --sha256 --size --img-sha256 --img-size` 严格校验参数、支持标记、拒绝已有 pending、`Lstat` 暂存为普通文件且大小一致、流式重算 gz sha256、镜像不大于 eMMC 容量，写 `/etc/cca80-ota/pending`（0600，kv：sha256/size/img_sha256/img_size）并 sync；`ota-disarm` 删 pending 并 sync；`ota-reboot` 执行 `systemctl reboot --no-block`。`dispatch_test.go` 增加白名单回归与校验函数单测。
- **前端**：`api.js` 新增 `otaApi`（status/upload XHR 进度与 401 处理/flash 自动带 `confirm:"UPGRADE"`/disarm/delete）；新增 `web/src/views/Ota.vue`（标题「固件升级（OTA）」、支持/系统版本/内核/面板版本/eMMC 容量/暂存可用空间/待写入标记、单分区无 A/B 风险警告、`.img.gz` 上传+进度+取消+已上传卡片展示压缩包与镜像双 sha256、二次确认弹窗必须输入 `UPGRADE`、写入后每 5s 轮询重连、解除标记/删除固件、不支持时禁用上传、`data-ota-*` 测试钩子、390px 适配）；`router/index.js` 增加 `/ota`；`Layout.vue`「系统设置」子菜单加入「⤴ 固件升级」。
- **initramfs 脚本（klibc 兼容修正）**：新增 `ota/initramfs/hook`（`copy_exec` 拷入 `/usr/bin/gzip`、`/usr/bin/sha256sum`）与 `ota/initramfs/cca80-ota`（安装为 `/etc/initramfs-tools/scripts/local-top/cca80-ota`）：等 `/dev/mmcblk2p1` → `mount -o ro,noload` → 读 pending（缺失/空跳过）→ 复制 gz 到 RAM 文件（ramfs，默认 `/cca80-ota-firmware.img.gz`）→ umount → sha256 校验（不符则将 pending 改名为 `pending.failed`，不动磁盘并继续启动旧系统）→ 后台子 shell 管道 `gzip -dc | dd of=/dev/mmcblk2 bs=1048576` → `sync` → 成功 `reboot -f`；失败保留串口 shell。**实测发现并规避 klibc 陷阱**：initrd 无 `rm/tr/chmod`，klibc `dd` 不支持 `bs=4M` 与 `conv=fsync`；脚本只用 sh 内建/已有小工具与拷入的 gzip/sha256sum，释放 RAM 用 `: > file`，失败清除 marker 用 `mv -f`/截断。测试 env override（`CCA80_OTA_DEV/SRC_DIR/RAM_FILE/RC_FILE/GZIP/SHA256SUM/TEST_MODE`）生产 initramfs 不设置。
- **构建打包**：`build/bake-apps.sh` 校验 hook/script 存在、创建 `/etc/cca80-ota`（root 0755）与 `/var/lib/cca80-ota`（cca80:cca80 0750）、chroot `update-initramfs -u -k all`、解析 `/boot/uInitrd` 的 gzip+newc cpio 验证 `scripts/local-top/cca80-ota` 与 gzip/sha256sum/umount/dd 存在、写 `/etc/cca80-ota/initrd-ready`、运行 chroot helper `ota-status` 断言 `"supported":true`；第 7 节新增 hook/script/initrd-ready 存在与 `/var/lib/cca80-ota` 属主权限（用 chroot 内 uid/gid 数值比较，修复首轮构建用主机 `stat %U:%G` 判断导致 cca80 未在 WSL 主机 passwd 中而误报的问题）。`build/build-image.sh` `deliver_image()` 默认同时生成 `.img.gz`（`gzip -1`）与 `.img.gz.sha256`（`CCA80_SKIP_OTA_GZ=1` 可跳过）。`panel/deploy/install-board.sh` 新增创建 `/var/lib/cca80-ota`（0750 cca80:cca80）并同步 staging。
- **测试结果**：
  - `go vet ./...` 无告警；`go test -count=1 ./...` 全包 ok（含新增 OTA 与 helper 单测）。
  - `tests/intg-api.test.cjs` **22/22**（新增 3 个 OTA 用例：5 端点未登录 401；status 字段、非法扩展名/非 multipart/坏 gzip/错 sha 拒绝且不覆盖、合法上传含 `C:\fakepath\` 文件名清洗、flash 口令错误/sha 不匹配不 arm、正确 flash 后轮询确认 helper 收到精确 `ota-arm` 参数并随后收到 `ota-reboot`、disarm、delete、staged_missing 409；独立 panel `supported=false`+armed 时 status/上传 409/删除 409）。
  - `scripts/ui-ota-smoke.mjs` **10/10**（隔离 panel.exe + 临时 OTA 目录 + fake helper；真实无头 Chrome：/ota 渲染支持状态/5.00 GiB/风险提示/空态、无效 gzip 真实 XHR 上传报错 toast、合法 8MiB 合成 gzip 经浏览器 DataTransfer + 真实 XHR 上传成 staged 卡片+sha 匹配、确认弹窗风险文案与 UPGRADE 门禁/取消不 arm、390px 页面与弹窗无横向溢出、第二 panel 不支持状态警告并禁用上传；忽略预期 400/503 console error）；截图 `dist/ui-ota.png`、`ui-ota-mobile.png`。
  - 回归：`scripts/ui-setup-smoke.mjs` **9/9**；`scripts/format.test.mjs` 2/2。`scripts/ui-smoke.mjs` / `accept-port80-live.mjs` / `accept-live.ps1` 本轮未在开发板重跑（未部署板端，历史结果保留）。
  - initramfs 写盘模拟：WSL loop 设备（`logs/simulate-ota.sh`）3 场景通过（正常刷写 prefix 与新镜像 sha 一致、新 rootfs 标记存在、pending 消失、RAM 文件截断为 0；gz sha 不符移除 pending、不写 dd、MBR/U-Boot 前缀不变；无 pending no-op），输出 `SIMULATE_OTA_OK`。
  - 新镜像构建 `build-image.ps1` → **BUILD OK**（`logs/build-image-20261226-191808.log`，耗时约 7–8 分钟含 `.img.gz`）：镜像 `CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img` 2,128,318,464B，sha256 `f8786061df7388fe23c2fa522c234052d5987723a40fdb133aadbd099cae9cb3`，md5 `214757964ef8422c7ecb121d3ccfea0f`；OTA 包 `...img.gz` 745,311,586B（0.69 GiB），sha256 `e8c76518846726ced2d551f0e44a071513abe9e394599b899a1d79ed2c40d20c`，解压后 sha256 与 `.img` 完全一致；镜像内 panel sha256 `7c95b28fd2d8c8d4edb59a61735e2f6ef86a5a39ac9341f6b0bbe4e931551ef9`、helper `0652dd5b8130625c9602cfef839276c54038a9815f2c7afcac88debe4f56c8ea`，与本地 `panel/dist` 一致；本地 Windows `cca80-panel.exe` sha256 `B17D4C72DC486966BE9461C9E44301EBD2D1385FCE1EA42EFC60F39A02A8CD06`。
  - 新镜像离线校验（`logs/verify-image-ota.sh`，`VERIFY_OTA_RESULT fail=0`）：`/etc/cca80-ota/initrd-ready` 存在、无 pending、`/var/lib/cca80-ota` 属主/权限 0750、chroot helper `ota-status` 返回 `{"supported":true,"pending_armed":false,...}`、`uInitrd`（14,605,778B，gzip 偏移 64，416 个 cpio 条目）含 `scripts/local-top/cca80-ota` 与 `gzip/sha256sum/umount/dd/mount/sync/sleep/mv/cat`；解包 initrd 经 qemu 实际运行 `gzip 1.13` 与 `sha256sum` 成功、`klibc sh -n` 解析 OTA 脚本通过；initrd 确无 `rm/tr/chmod`（脚本不依赖）；`.img.gz` `sha256sum -c` / `gzip -t` 通过、解压后 MBR p1 类型 0x83 起始扇区 8192、ext4 魔数 0xEF53 卷标 `armbi_root` 均在范围内；镜像内 panel 嵌入 `/ota` 页面字符串与更新后的 README。
- **未验证/豁免**：**未在开发板真实执行 OTA**（上传→arm→重启→initramfs 写盘→进入新系统），当前板端仍运行旧镜像/旧面板（本轮未部署、未刷机、未重启板）；新镜像首次冷启动与首启向导也未真机验证。需用户将板子烧录/刷入新镜像后，在面板「系统设置 → 固件升级」上传该 `.img.gz` 做真实升级验收（升级前确认串口/FEL 兜底，升级中严禁断电，单分区无 A/B 回滚）。
- **改动文件**：新增 `panel/internal/ota/{ota.go,ota_test.go}`、`panel/internal/app/handlers_ota.go`、`panel/internal/helper/{ota_common.go,ota_linux.go}`、`panel/web/src/views/Ota.vue`、`ota/initramfs/{hook,cca80-ota}`、`panel/scripts/ui-ota-smoke.mjs`；修改 `panel/internal/app/{app.go,app_routes.go}`、`panel/internal/helper/{helper.go,helper_linux.go,dispatch_test.go}`、`panel/web/src/{api.js,router/index.js,components/Layout.vue}`、`panel/tests/{intg-api.test.cjs,helpers/fake-helper.cjs}`、`build/{bake-apps.sh,build-image.sh}`、`panel/deploy/install-board.sh`、`panel/{CONTRACT.md,README.md,docs/acceptance-report.md}`、`Armbian迁移记录.md`；本地测试/校验脚本 `logs/{simulate-ota.sh,verify-image-ota.sh,verify-image-ota.log}`（logs 目录 gitignored）。

## 6.14 SSH 配置页与镜像去预置公钥（`/ssh` + helper `ssh-*` + 构建清理，2026-12-26 晚，未真机 SSH/未部署板端）

- **需求**：用户批注「`build/overlay/root/.ssh/authorized_keys` 这个固件 image 里面不要存在，web 页面要可以配置 ssh 相关的配置」，随后要求「web 页面需要增加 “系统设置”下 SSH 配置」。本轮：① 仓库删除 `build/overlay/root/.ssh/authorized_keys`；② 镜像构建清空 `/root/.ssh` 与 `/home/*/.ssh/authorized_keys` 并硬断言无残留；③ 面板「系统设置 → ⌨ SSH 配置」实现状态查看、服务启停/自启、端口与登录策略配置、root 授权公钥管理、root 密码设置。
- **后端（Go）**：
  - 新增 `internal/helper/ssh_common.go`（跨平台纯逻辑）+ `ssh_common_test.go`：`SSHManagedConfigPath=/etc/ssh/sshd_config.d/10-cca80-panel.conf`、`SSHAuthorizedKeysPath=/root/.ssh/authorized_keys`；端口 1–65535 且拒绝与 80（面板）/1883（MQTT）/8090（IoT 回环 API）冲突；`PermitRootLogin` 仅 `yes/no/prohibit-password/without-password`（归一为 `prohibit-password`）；`FormatSSHDDropIn` 输出 `Port`/`PermitRootLogin`/`PasswordAuthentication`/`PubkeyAuthentication`/`KbdInteractiveAuthentication no`；`ParseSSHDConfigOutput` 解析 `sshd -T`；严格公钥解析仅接受标准 OpenSSH 公钥行（`ssh-ed25519`/`ssh-rsa`/`ecdsa-sha2-nistp256/384/521`/`sk-ssh-ed25519@openssh.com`/`sk-ecdsa-sha2-nistp256@openssh.com`，拒绝 options 前缀），校验 SSH blob 结构并计算 `SHA256:<43位无填充Base64>` 指纹；root 密码 8–128 个 Unicode 字符、合法 UTF-8、禁止控制字符/换行。
  - 新增 `internal/helper/ssh_linux.go` 并加入 helper 白名单与分发（`dispatch_test.go` 新增白名单回归）：`ssh-status`（sshd 存在性、`ssh.service` active/enabled、drop-in 托管、有效配置优先 `sshd -T` 失败按 OpenSSH 首次出现优先解析主配置+Include 回退、`authorized_keys` 列表、`/etc/ssh/ssh_host_*_key.pub` 指纹、root 密码是否已设置）；`ssh-config-set --port --permit-root-login --password-auth --pubkey-auth`（确认主配置在全局选项前 Include `sshd_config.d`、创建 `/run/sshd`、旧 drop-in 备份到 `/var/lib/cca80-panel/backups/ssh/<ts>/`、原子写 0644、`sshd -t` 校验失败自动恢复返回 `ssh_validation_failed`、服务 active 时重启 `ssh.service` 失败恢复并返回 `ssh_service_failed`）；`ssh-authorized-add --keys-b64`（重新校验、去重跳过、保留原有行、`/root/.ssh` 0700/`authorized_keys` 0600 原子写）；`ssh-authorized-remove --fingerprint`（未找到返回 `ssh_key_not_found`）；`ssh-service --action start|stop|restart|enable|disable`；`ssh-root-password --password-b64`（经 stdin 交给 `chpasswd`，不写命令行明文、不回显、不写日志，不改面板密码）。修复回退配置解析在缺失 `PasswordAuthentication`/`PubkeyAuthentication` 时误判 false 的问题（OpenSSH 默认 yes；`sshd -T` 正常路径不受影响）。
  - 新增 `internal/sshcfg/sshcfg.go`（`Service.mu` 串行化写操作）与 `internal/app/handlers_ssh.go`：`GET /api/ssh/status`、`PUT /api/ssh/config`（两个布尔字段用 `*bool` 必填）、`POST/DELETE /api/ssh/authorized-keys`、`POST /api/ssh/service`、`POST /api/ssh/root-password`；全部沿用登录鉴权/CSRF；参数在面板侧先校验（400 `invalid_argument` 且不调 helper）；helper 错误映射：`ssh_invalid_key` 400、`ssh_key_not_found` 404、`ssh_unsupported`/`ssh_validation_failed`/`ssh_apply_failed`/`ssh_service_failed`/`ssh_password_failed` 409、其余 502、helper 不可用 502 `helper_unavailable`。
- **前端**：`web/src/api.js` 新增 `sshApi`；新增 `web/src/views/Ssh.vue`（标题「SSH 配置」，提示镜像不预置 `authorized_keys`；状态卡含 sshd 可用性/运行/开机自启/端口/配置来源/登录策略/root 密码状态/配置文件/主机指纹/服务启动停止重启与自启切换；配置表单含端口、`PermitRootLogin` 下拉、密码登录与公钥登录开关及登录风险警告；授权公钥表（类型/位数/指纹/注释/删除确认）与多行粘贴或 `.pub` 文件添加；root 密码两次输入校验与设置；`data-ssh-*` 测试钩子；`supported=false` 时显示警告并禁用控件）；`router/index.js` 增加 `/ssh`；`Layout.vue`「系统设置」子菜单加入「⌨ SSH 配置」。
- **镜像与构建**：`build/bake-apps.sh` 新增 2.5 节清空 `/root/.ssh` 与 `/home/*/.ssh/authorized_keys` 并断言无残留、`/root/.ssh` 不存在；第 6 节 chroot helper `ssh-status` 断言 `"supported":true` 且 `"authorized_keys":[]`；第 7 节断言无任何 `authorized_keys`、`/root/.ssh` 不存在、`/etc/ssh/sshd_config` 在全局选项前 `Include /etc/ssh/sshd_config.d/*.conf`、`/usr/sbin/sshd` 存在。`build/02-rootfs.sh` 改为 `rm -rf $B/overlay/root/.ssh` 不再 chmod 缺失文件；`build/build-image.sh` 移除旧的「缺少 `/root/.ssh/authorized_keys` 警告」并更新注释/日志。`git rm build/overlay/root/.ssh/authorized_keys`。
- **测试结果**：
  - `go vet ./...` 0 告警；`go test -count=1 ./...` 全包通过（`internal/helper` 含新增 `ssh_common_test.go` 与白名单回归，日志 `logs/test-ssh.log`）。
  - `tests/intg-api.test.cjs` **24/24**（新增 2 项 SSH：6 个 `/api/ssh/*` 未登录 401；非法端口/冲突端口/缺布尔/非法 `permit_root_login`/非法公钥/短密码本地 400 不调 helper；合法保存/添加/重复跳过/删除/启停/自启/root 密码的 helper 参数精确断言与状态持久化；`ssh_validation_failed` 409；响应与 helper 日志无明文密码；`ssh_unsupported` 409）。
  - `scripts/ui-ssh-smoke.mjs` **14/14 fail=0**（隔离 panel.exe + 有状态 fake-helper + 真实无头 Chrome：/ssh 初始状态/空公钥/主机指纹/系统设置导航、保存端口 2222 + `prohibit-password` + 关闭密码登录 + 公钥登录、端口 80 报错且有效配置不变、添加公钥显示指纹/类型/注释并清空输入、重复添加跳过、root 密码不一致客户端拦截、设置 root 密码成功且 helper 仅收到 base64 明文不在 DOM/日志、服务 stop/start/disable/enable 四步、390px 无页面溢出且公钥表格内部滚动、删除公钥确认含指纹并清空、无意外 console error、不支持 sshd 时警告并禁用保存/添加/启动/设置密码；截图 `dist/ui-ssh.png`、`ui-ssh-mobile.png`）。
  - 回归：`scripts/ui-ota-smoke.mjs` **10/10**、`scripts/ui-setup-smoke.mjs` **9/9**、`tests/format.test.mjs` 2/2（见 README 命令）。`scripts/ui-smoke.mjs` / `accept-port80-live.mjs` / `accept-live.ps1` 本轮未在开发板重跑（未部署板端，历史结果保留）。
  - 最终新镜像构建（含 OTA 动态 eMMC 修复）`build-image.ps1` → **BUILD OK**（`logs/build-image-20261226-212612.log`，含 `.img.gz`）：镜像 `CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img` **2,128,461,824 B**（519644 blocks），sha256 `c0fb76a7df1ae9bfcc569cef0d6ef8de8b2c293ab5c1fbe600f9261752ae56a9`，md5 `7a59b26f5a246bef5710cb13a2cab78c`；OTA 包 `...img.gz` **745,478,034 B（0.69 GiB）**，sha256 `ff86aaa3278bcc83459fad6c80b9c80a2f596ef3bfb3f0afeaec8f344ead3fd3`，md5 `a97f868a0f8f3b3384ea6b7268000676`，解压后 sha256 与 `.img` 一致；镜像内 `cca80-panel` sha256 `1b7d4ed0bb5fc77804d23a343d90054a727de8d129e0b71f36ee46b0f451c546`（10,879,136 B）、`cca80-panel-helper` sha256 `9128b532ec9091297d3d8d442d8c10598697d6c092179f28239eb27a13bca4e7`（3,735,712 B），与本地 `panel/dist` 完全一致；本地 Windows `cca80-panel.exe` sha256 `aba5458b7a18ef7da21ab556ede94fb06c5cf4f668c21d8888c9cd646ea73ee4`。
  - 新镜像离线校验（`logs/verify-image-ssh.sh` → `logs/verify-image-ssh.log`，`VERIFY_SSH_RESULT fail=0`）：只读挂载确认 `/root/.ssh` 不存在、`/root/.ssh/authorized_keys` 不存在、`/root` 与 `/home` 下无任何 `authorized_keys`、`/root` 无密钥样式字符串；`/usr/sbin/sshd` 存在、`sshd_config` 含 `Include /etc/ssh/sshd_config.d/*.conf`、`ssh.service` 已 enable；chroot helper `ssh-status` 返回 `supported:true`、`authorized_keys:[]`、`port:22`、`password_authentication:true`、`pubkey_authentication:true`、`permit_root_login:"yes"`（基线主配置值）、`root_password_set:true`、3 个主机指纹（ECDSA-256/ED25519/RSA）；镜像内 panel 含 `data-ssh-page` 与「SSH 配置」字符串、README 含 SSH 章节与无预置公钥声明。另以仅 bind mount tmpfs（不改镜像）放置面板 drop-in（Port 2222 / prohibit-password / PasswordAuthentication no / PubkeyAuthentication yes）后：chroot `sshd -t` 通过，`ssh-status` 返回 `managed:true`、`port:2222`、`permit_root_login:"prohibit-password"`、`password_authentication:false`、`pubkey_authentication:true`、`authorized_keys:[]`。`.img.gz` sha256 校验/gzip 完整性/解压后 sha256==`.img` 均通过。
- **未验证/豁免**：新镜像后续又合入 OTA 动态 eMMC 修复并重建，且已于 2026-12-26 21:40–21:50 刷入板端 eMMC（回读 md5 一致，见 6.16），但**尚未冷启动**，因此**未在开发板真实执行 SSH 登录/改端口/重启 sshd/设置 root 密码**；冷启动后需用默认账号登录面板 →「系统设置 → SSH 配置」查看状态/添加公钥/设置 root 密码/修改端口并保存，再用 SSH 客户端实测（改端口时请确认本机有其它访问途径，避免自锁）。首次启动的 `armbian-firstrun` 会重生成 SSH host key，面板主机指纹届时以页面实时显示为准。
- **改动文件**：新增 `panel/internal/helper/{ssh_common.go,ssh_common_test.go,ssh_linux.go}`、`panel/internal/sshcfg/sshcfg.go`、`panel/internal/app/handlers_ssh.go`、`panel/web/src/views/Ssh.vue`、`panel/scripts/ui-ssh-smoke.mjs`；修改 `panel/internal/helper/{helper.go,helper_linux.go,dispatch_test.go}`、`panel/internal/app/{app.go,app_routes.go}`、`panel/web/src/{api.js,router/index.js,components/Layout.vue}`、`panel/tests/{helpers/fake-helper.cjs,intg-api.test.cjs}`、`build/{bake-apps.sh,build-image.sh,02-rootfs.sh}`、删除 `build/overlay/root/.ssh/authorized_keys`、`panel/{CONTRACT.md,README.md,docs/acceptance-report.md}`、`Armbian迁移记录.md`；本地校验脚本 `logs/{verify-image-ssh.sh,verify-image-ssh.log}`（logs 目录 gitignored）。

## 6.15 OTA 动态识别 eMMC 设备（修复 mmcblk1/mmcblk2 编号不稳定，2026-12-26 晚，未真机 OTA）

- **问题发现**：准备首次刷机前在板端（当前旧镜像，内核 `6.12.123-legacy-sunxi`）只读检查发现根分区实际为 `/dev/mmcblk1p1`（`/sys/block/mmcblk1/device/type=MMC`，`name=NCard`），而不是此前记录的 `/dev/mmcblk2`；内核 MMC 控制器探测顺序变化会导致 eMMC 编号在 `mmcblk1`/`mmcblk2` 之间漂移。原 OTA 实现把设备写死为 `/dev/mmcblk2`，将导致：`ota-status` 报 `disk_bytes=0`（容量显示/arm 容量检查退化）；initramfs 等待 `/dev/mmcblk2p1` 超时后跳过写盘，网页 OTA 实际不生效。
- **修复**：
  - `ota/initramfs/cca80-ota`：未设置 `CCA80_OTA_DEV`（仅测试用）时，轮询 `/sys/block/mmcblk*`，跳过名称含 `boot` 的 boot 分区，取 `device/type` 为 `MMC` 且 `/dev/<name>` 存在的整盘作为 `DEV`（SD 卡 `device/type` 为 `SD` 被排除），最多等待 15s；日志打印 `detected eMMC device <dev>`；`PART="${DEV}p1"`，后续 `dd of="$DEV"` 不变。klibc 兼容（仅 sh 内建、`cat`、`sleep`）。
  - `panel/internal/helper/ota_common.go` 新增 `otaFindEMMCDevice(sysBlockDir)`（纯逻辑，扫描 `mmcblk*`、排除含 `boot` 名称与非 `MMC` type），`ota_linux.go` 的 `otaDiskBytes()` 改为动态识别后读取 `/sys/block/<dev>/size`；新增 `ota_common_test.go` 覆盖 SD 卡+mmcblk1/mmcblk2+boot 分区混排、仅 mmcblk1、仅 SD 卡三种情况。
- **验证**：`go vet ./...` 0 告警；`go test -count=1 ./...` 全包通过（含新增 `TestOtaFindEMMCDevice*`）；`logs/simulate-ota.sh` loop 设备 3 场景（显式 `CCA80_OTA_DEV`）`SIMULATE_OTA_OK`；面板/helper 重新构建；新镜像重新构建 `logs/build-image-20261226-212612.log`（BUILD OK），离线校验 `logs/verify-image-ota-devfix.log`、`logs/verify-image-ssh-devfix.log` 均 `fail=0`（含 initrd 脚本动态选择 `device/type == MMC` 且无写死 `/dev/mmcblk2`、klibc `sh -n`、qemu 实跑 gzip/sha256sum、helper `ota-status supported=true`）。
- **未验证**：动态扫描分支在真实 initramfs 启动路径（无 `CCA80_OTA_DEV` 覆盖、由 `/sys/block` 自动选盘）尚未在开发板重启实测；新镜像已写入 eMMC（见 6.16）待冷启动，冷启动后需在面板「系统设置 → 固件升级」确认 eMMC 容量非 0，真实执行一次 OTA 才能完整验证 initramfs 自动选盘写盘（首次可接串口观察 `CCA80 OTA: detected eMMC device /dev/mmcblkN`）。

## 6.16 新镜像首次刷写 eMMC（2026-12-26 21:40–21:50，FLASH_OK，待冷启动）

- **刷写前阻塞排查**：第一次执行 `build/flash-final.sh` 在板端 `mount -o remount,ro /` 返回 `mount point is busy`，脚本在 `gzip -dc | dd` 之前退出（`logs/flash-final-20261226.log`，**未写入 eMMC**）。只读排查 `lsof /` 发现 `cca80-iot` 持有 `/var/lib/cca80-iot/iot.db-wal` 可写句柄；停止 `cca80-iot.service` 与 `cca80-panel.service` 后 `sync; mount -o remount,ro /` 成功（`REMOUNT_RC=0`，`/dev/mmcblk1p1 ro`）。`build/flash-final.sh` 已内置该步骤：刷前 `systemctl stop cca80-iot.service cca80-panel.service` → `sync` → `mount -o remount,ro /`，失败即退出。
- **写入与校验**：WSL 侧 `gzip -1 -c` 流式 → SSH → 板端 `gzip -dc | dd of=/dev/mmcblk1 bs=4M conv=fsync`（`ROOT_DEV=/dev/mmcblk1p1`，`EMMC_DEV=/dev/mmcblk1`），`DD_RC=0`，写入 2,128,461,824 B，563.755 s，约 3.8 MB/s；板端回读整盘前 2,128,461,824 B：`BOARD_READBACK_MD5=7a59b26f5a246bef5710cb13a2cab78c`，与镜像 md5 一致，脚本输出 `FLASH_OK readback md5 matches 7a59b26f5a246bef5710cb13a2cab78c`（日志 `logs/flash-final-20261226b.log`，21:50:41 结束）。
- **当前状态**：板端 eMMC 已写入最新镜像（含 SSH 配置页、无预置公钥、Web OTA、动态 eMMC 选盘、首启向导）；旧系统已停止 `cca80-panel`/`cca80-iot`、根分区只读，**尚未断电冷启动**。**必须由用户直接断电再上电冷启动，禁止 `reboot`/`poweroff`/`telinit 6`**（旧 ext4 超级块回写会覆盖新镜像主超级块）。
- **冷启动后待验证（均未执行）**：新镜像首启、`armbian-firstrun` host key 重生成、eth0 临时 DHCP（192.168.1.200-240）→ `http://192.168.1.253/` 登录 → `/setup` 向导（WiFi/静态 IP/DHCP）→「系统设置 → ⌨ SSH 配置」添加公钥/设置 root 密码/改端口真机 SSH 登录 →「系统设置 → 固件升级」eMMC 容量非 0 及真实 OTA 全链路。

## 6.17 共享管理：Samba + WebDAV 统一配置（`/shares` + helper `share-*` + `cca80-webdav`，2026-12-26 深夜，未刷机/未真机访问）

- **需求**：用户要求「增加一个共享管理，可以 web 配置 samba 用户名密码和共享名称、路径和权限，以及 webdav 配置，最好把两者配置 UI 统一了，用户配置一次即可」（用户所写「webdiv」按 WebDAV 理解）。
- **统一数据模型**：新增 `panel/internal/sharecfg/sharecfg.go`（+ `sharecfg_test.go`）：配置唯一权威文件 `/etc/cca80-shares/config.json`（目录 `0750`、文件 `0640`、root:root）；`settings{samba_enabled,webdav_enabled,webdav_port=8081}`、`users[{username,salt,password_hash,...}]`（仅存加盐 100000 次迭代 SHA-256，不存明文；响应/状态永不返回盐/哈希/明文）、`shares[{id 12位hex,name,path,comment,acl{username:"ro"|"rw"}}]`。校验：用户名小写 `^[a-z][a-z0-9_-]{1,31}$`（保留系统名禁止）、密码 8–128、共享名小写 `^[a-z0-9][a-z0-9_-]{0,31}$` 且禁 `global/printers/homes/ipc$`/重名、路径必须绝对且禁 `..`/根目录/系统敏感目录、备注单行 ≤120、ACL 用户须存在且权限仅 ro/rw、新建/更新共享须至少 1 个 ACL 用户、WebDAV 端口避开 22/53/67/68/80/137/138/139/443/445/1883/1900/5353/8090。`RenderSambaConfig` 生成完整托管 `/etc/samba/smb.conf`（首行 `# Managed by firerouter panel (/shares); DO NOT EDIT MANUALLY.`；`[global]` `security=user/passdb backend=tdbsam/map to guest=never/disable netbios=yes/smb ports=445/load printers=no/server min protocol=SMB2_02/unix extensions=no/follow symlinks=no/wide links=no` 等；每共享 `path/browseable=yes/guest ok=no/read only=yes/valid users=<排序ACL用户>/write list=<rw用户>/force user=root/0664/0775`）。
- **helper（Linux，root）**：新增 `panel/internal/helper/share_linux.go` 并接入白名单/分发/`dispatch_test.go`：`share-init`、`share-status`、`share-settings-set --samba-enabled --webdav-enabled --webdav-port`、`share-user-set --username --create true|false [--password-b64]`、`share-user-delete --username`、`share-set --id ""|id --name --path --comment-b64 --acl-b64`、`share-delete --id`。共享用户对应受限 Unix 账户（`--no-create-home --shell /usr/sbin/nologin --comment firerouter-share`），同名非受管系统账户返回 `share_user_conflict`；Samba 密码经 stdin 交给 `smbpasswd -s`（新用户 `-s -a`）写入 passdb，删除先移出共享 ACL 再 `pdbedit -x -u` 并仅删受管账户；`share-set` 自动创建共享目录（已存在非目录报错）；写前 `testparm -s <tmp>` 预检、备份到 `/var/lib/cca80-panel/backups/shares/<时间戳>/`；写文件/应用服务失败回滚 config.json 与 smb.conf 并恢复旧服务；按 `samba_enabled`/`webdav_enabled` 对 `smbd.service` 与 `cca80-webdav.service` 做 `systemctl enable`+`restart` 或 `disable --now` 并严格校验 active。`findShareTool` 兼容 `/usr/sbin` 与 `/usr/bin`。
- **WebDAV 服务**：新增 `panel/internal/sharedav/server.go`（+ `server_test.go`）与 `panel/cmd/cca80-webdav/main.go`（新增依赖 `golang.org/x/net/webdav v0.62.0`）：独立进程读取同一 `/etc/cca80-shares/config.json`（热更新；缺失/损坏/WebDAV 关闭返回 503），监听 `settings.webdav_port`（默认 8081；env `CCA80_SHARES_CONFIG`/`CCA80_WEBDAV_ADDR` 仅本地测试）；HTTP Basic 认证复用统一用户密码哈希（认证缓存按配置 sha256 区分，改密即失效）；根路径返回 HTML 共享列表；`/<share>/` 路由到共享目录：只读仅允许 `OPTIONS/GET/HEAD/PROPFIND`，写方法 403；读写允许 PROPFIND/GET/HEAD/PUT/DELETE/MKCOL/COPY/MOVE/LOCK/UNLOCK；`os.OpenRoot` + 附加符号链接拒绝防目录逃逸；目录 GET/HEAD 返回 HTML 索引并补尾斜杠。部署单元 `panel/deploy/cca80-webdav.service`（root 运行 `/opt/cca80-panel/cca80-webdav`，`Environment=CCA80_SHARES_CONFIG=/etc/cca80-shares/config.json`，`Restart=on-failure`，`ProtectSystem=full`/`PrivateTmp=true`）。
- **面板 API/服务/前端**：`internal/shares/service.go`（串行化调用 helper）、`internal/app/handlers_shares.go` 及路由注册 `GET /api/shares/status`、`PUT /api/shares/settings`、`POST /api/shares/users`、`PUT|DELETE /api/shares/users/{username}`、`POST /api/shares`、`PUT|DELETE /api/shares/{id}`（全部沿用登录/CSRF；本地校验失败 400 不调用 helper；`share_user_exists/share_name_exists/share_user_conflict/share_path_invalid/share_validation_failed/share_apply_failed/share_samba_unsupported/share_webdav_unsupported`→409，`share_user_not_found/share_not_found`→404，未知→502；写成功 `{ok:true,status,message}`）；密码仅 base64 经 helper argv，不进日志/响应。`web/src/views/Shares.vue` 统一页面：协议与运行状态卡（Samba/WebDAV 支持/运行/启用徽章、开关、WebDAV 端口、保存）、共享用户卡（添加/重置密码/删除、已授权共享标签）、共享目录卡（SMB `\\<host>\<name>` 与 WebDAV `http://<host>:<port>/<name>/` 地址、路径、备注、按用户只读/读写徽章、编辑/删除且说明文件保留）、新建/编辑共享弹窗（名称自动带出 `/srv/shares/<name>`，按用户无权限/只读/读写）；`api.js` 新增 `sharesApi`，`router/index.js` 新增 `/shares`，`Layout.vue` 顶层侧栏新增「🗂 共享管理」，`Dashboard.vue` 新增共享管理磁贴；`data-shares-*`/`data-share-*` 钩子、390px 无页面溢出、表格内部滚动、不支持状态禁用对应控件。
- **构建/镜像集成**：`panel/scripts/build.ps1` 构建/ELF 校验/stage `cca80-webdav`；`build/build-image.ps1` 的 `appBinaries` 加入 `panel\dist\cca80-webdav`；`build/build-image.sh` 的 `PACKAGES` 加入 `samba samba-common-bin` 并在 chroot 校验 samba 包与 `smbd/smbpasswd/pdbedit/testparm`（修复：Debian trixie 的 `smbpasswd`/`pdbedit` 位于 `/usr/bin`，断言改为 `/usr/sbin` 或 `/usr/bin` 兼容）；`build/bake-apps.sh` 安装 webdav 二进制/unit、创建 `/etc/cca80-shares`（root:root 0750）与 `/srv/shares`（root:root 0775）、chroot 跑 `helper share-init` 断言 `"ok":true` 与 `share-status` supported=true/端口 8081/空用户空共享、断言 config.json `0:0 640` 且无 `password_hash`/`"password":` 明文、smb.conf 含托管头/SMB2_02/map to guest=never/445、enable `cca80-webdav.service` 与 `smbd.service`（指向 `/usr/lib/systemd/system/smbd.service`）；`panel/deploy/install-board.sh` 部署 webdav/unit、初始化共享配置（不覆盖已有用户配置）、缺 Samba 时 best-effort apt 安装、按配置 enable/restart 服务。
- **测试结果**：
  - `gofmt` 已格式化改动 Go 文件；`go vet ./...` 0 告警；`go test -count=1 ./...` 全包通过（含 `internal/sharecfg`、`internal/sharedav`、`internal/helper` 白名单/参数校验、`internal/app`）。
  - `tests/intg-api.test.cjs` **26/26**（新增 2 项 shares：8 端点未登录 401；settings/用户/共享本地校验 400 不调用 helper；用户/共享 CRUD 的 helper 参数精确断言与状态持久化；重复用户/重名/冲突/应用失败 409、不存在 404、helper 级 invalid_argument 400；密码不回显/不进 helper 日志；不支持 Samba/WebDAV 启用 409）。
  - `scripts/ui-shares-smoke.mjs` **17/17 fail=0**（真实无头 Chrome + 隔离 panel.exe + 持久 fake 共享 state：/shares 初始状态、协议保存到 8082、保留端口 80 前端拦截、添加 alice/bob、密码不一致拦截、重复用户 inline 409、重置密码、新建 media 默认路径 `/srv/shares/media`/SMB+WebDAV 地址/ACL 徽章、重名 409、编辑 ACL 互换复用 id、390px 无页面溢出且表格内部滚动、删除 bob 同步移除 ACL、删除共享文件保留、无意外 console error、Samba/WebDAV 均不支持时徽章/禁用/说明；截图 `dist/ui-shares.png`、`ui-shares-mobile.png`）。
  - **离线 chroot 真实行为验证（WSL qemu-arm 挂载本次构建前的工作镜像；镜像已内置 samba/smbpasswd/pdbedit/testparm/cca80-webdav/smbd）**：因 chroot 无 systemd，用临时 PATH 优先的 fake `systemctl`（is-active→active/is-enabled→enabled）驱动 helper 完成 `share-settings-set`（port 18081）、`share-user-set` alice/bob、`share-set media`（acl alice=rw,bob=ro）、`share-status`、`share-delete`、`share-user-delete`(bob/alice) 全链路 `ok:true`；`pdbedit -L` → `alice:1000:firerouter-share`、`bob:1001:firerouter-share`；`testparm -s` 通过；config 目录/文件权限 `0:0 750`/`0:0 640`，config 无明文；`cca80-webdav` 真实进程监听 18081：未认证 GET `/media/` 401、alice PROPFIND 207、alice PUT 201 + GET 200、bob（ro）GET 200 但 PUT 403/DELETE 403、`--path-as-is /media/../config.json` 404、指向 `/etc/passwd` 的符号链接 GET 404；`smbd` 真实进程：WSL 宿主 445 被占用，先验证原配置直接启动报 `open_socket_in failed: Address already in use`，改用测试副本仅把 `smb ports = 445` 改为 `1445` 后启动成功，`smbclient -m SMB3 -p 1445` 验证 alice put/get 成功、bob get 成功但 put `NT_STATUS_ACCESS_DENIED`、错误密码 `session setup failed: NT_STATUS_LOGON_FAILURE`、落盘文件 `root:root 0664`。
  - **新镜像构建** `build-image.ps1` → **BUILD OK**（`logs/build-image-20261226-224217.log`，约 8 分钟含 `.img.gz`）：镜像 `CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img` **2,146,435,072 B（2.00 GiB，523008 blocks）**，sha256 `e8625dc09c5ba8ecb6a182e57b388b85f14ee223039a5ddb0c1164c3bbd212cc`，md5 `e395b068a43164d4529c4c0d34822b39`；OTA 包 `...img.gz` **794,934,951 B（0.74 GiB）**，sha256 `8246553ae8cf5853b196e104f63d35913680668c4a0d2b08155de2b87d9b6e50`，md5 `f4479fc372ff71787b0c71e4112d30d3`；`.img.gz` `gzip -t` 通过、解压后 sha256 与 `.img` 完全一致。
  - **新镜像只读离线校验**：`/opt/cca80-panel/cca80-panel` sha256 `f80c2fc7bbe71bb9de14abeb9f693df9d31af383cebf029e53db50b7db45a051`、`/usr/local/libexec/cca80-panel-helper` `aea8b7fecfb1a2f259243070188a069affce6be0db8462dc3619d38874e7378b`、`/opt/cca80-panel/cca80-webdav` `b473d5a21cd8d24e42a7bd416521b615d41fc2e0bf6d84b4806e8c956360d741`，与本地 `panel/dist` 一致；`/etc/cca80-shares` `0:0 750`、`config.json` `0:0 640`（`samba_enabled:true, webdav_enabled:true, webdav_port:8081, users:[], shares:[]`，无明文）、`/srv/shares` `0:0 775`；`/etc/samba/smb.conf` 托管头 + `map to guest = never`/`smb ports = 445`/`server min protocol = SMB2_02`；`multi-user.target.wants` 下 `cca80-webdav.service` 与 `smbd.service` 软链均在；镜像内 panel 含 `data-shares-page`；仍无 `/root/.ssh`/`authorized_keys`。
- **未验证/豁免**：**未刷入开发板、未部署到板端、未在真实开发板走网络访问 445/8081、未验证真实 systemd `restart/enable` 与重启后开机自启**（chroot 使用 fake systemctl；`ProtectSystem=full` 对 `/etc`、`/usr`、`/boot` 只读，自定义共享路径应选 `/srv`、`/var`、`/home` 等可写目录；真机 SMB/WebDAV 客户端访问、只读/读写 ACL、手机/电脑 Samba 连接、WebDAV 端口修改后服务重启需刷机冷启动后验证）。板端 eMMC 当前仍是上一版「SSH 配置版」镜像（c0fb76a7…）待冷启动；本轮未刷机，用户冷启动后可通过面板「固件升级」上传新 `.img.gz` 或重新刷写来验证共享管理。
- **改动文件**：新增 `panel/internal/sharecfg/{sharecfg.go,sharecfg_test.go}`、`panel/internal/sharedav/{server.go,server_test.go}`、`panel/cmd/cca80-webdav/main.go`、`panel/internal/shares/service.go`、`panel/internal/app/handlers_shares.go`、`panel/internal/helper/share_linux.go`、`panel/deploy/cca80-webdav.service`、`panel/web/src/views/Shares.vue`、`panel/scripts/ui-shares-smoke.mjs`、`panel/go.sum`；修改 `panel/internal/{app/{app.go,app_routes.go},helper/{helper.go,helper_linux.go,dispatch_test.go}}`、`panel/go.mod`、`panel/web/src/{api.js,router/index.js,components/Layout.vue,views/Dashboard.vue}`、`panel/tests/{helpers/fake-helper.cjs,intg-api.test.cjs}`、`panel/scripts/build.ps1`、`panel/deploy/install-board.sh`、`build/{build-image.sh,build-image.ps1,bake-apps.sh}`、`panel/{CONTRACT.md,README.md,docs/acceptance-report.md}`、`Armbian迁移记录.md`。

## 6.18 首次启动修复、跨网段管理路由与实机闭环（2026-12-26 深夜–12-27 凌晨）

- **用户反馈**：刷入 21:50 镜像冷启动后，SSH 登录 root 被要求重新初始化、`192.168.1.253` 不通，必须串口初始化；用户已把板端 `br0:1` 改为固定 `192.168.10.253`（当时仅运行态），并确认 COM4 可用。
- **根因**：旧镜像保留了 `/root/.not_logged_in_yet` 与 `/etc/profile.d/armbian-check-first-login.sh`，root 密码仍是基线值（非 `123456`）；root 登录触发 Armbian firstlogin，把 WiFi 写入 `/etc/netplan/30-wifis-dhcp.yaml`（`wlan0 192.168.1.45/24`），而 `relayd.service` 的 `ExecCondition=cca80-wifi-configured` 只识别 `20-br0-cca80.yaml` 的 `access-points`，导致 relayd 一直 `inactive (Result: exec-condition)`；同时 `eth0` 为 `NO-CARRIER/DOWN`，因此 PC 有线无法访问 br0 管理 IP。此前仅 2026-12-26 21:40–21:50 通过 `flash-final.sh` 经 SSH `dd` 刷写过 eMMC（回读 md5 `7a59b26f…`，`FLASH_OK`），共享管理版镜像只构建未刷，未做过 OTA。
- **镜像修复（`build/bake-apps.sh`）**：删除 `/root/.not_logged_in_yet` 与 firstlogin profile 钩子；`chpasswd` 设置 root 密码 `123456`（可用 `CCA80_ROOT_PASSWORD` 覆盖）、`passwd -u root`、`chage -E -1 -M 99999 -m 0 -W 7`、`passwd -S root` 为 `P`、`perl crypt` 校验 shadow 哈希；新增 `CCA80_MGMT_CIDR`（默认 `192.168.1.253/24`，正则校验）写入 `10-mgmt-label.conf` 与 `/etc/default/cca80-relayd`；新增 `relayd/cca80-mgmt-ip.sh` + `cca80-mgmt-ip.service`（networkd drop-in 未生效时兜底给 br0 补管理地址，`Before=cca80-setup-dhcp.service relayd.service`）；`cca80-setup-dhcp-pre.sh` 等待 45 次，`cca80-setup-dhcp.service` `After/Wants=cca80-mgmt-ip.service`。
- **实机修复（COM4 + SSH `root@192.168.1.45`，未重启）**：设 root 密码 `123456`、解锁并延长期限；删除 firstlogin 标记与 profile 钩子；把本机 `id_ed25519.pub` 写入板端 `/root/.ssh/authorized_keys`（仅本机实机，**不进入通用镜像**）；持久化 `br0:1` 为 `192.168.10.253/24`、`/etc/default/cca80-relayd` 同步 `192.168.10.253`；删除 `30-wifis-dhcp.yaml`，从备份提取现有 SSID/密码后调用板端 `cca80-panel-helper wifi-connect` 写入 `20-br0-cca80.yaml` 并 `net-confirm`；`relayd` 变为 active，`wlan0=192.168.1.45/24`、`br0=192.168.10.253/24`（仅此地址）。原始文件备份于板端 `/root/cca80-livefix-20261226/`（root-only，含 WiFi 凭据）。
- **跨网段管理路由缺陷（本轮新发现并修源码+实机）**：`relayd-pre` 原在 table 16800 写 `default ... src $MGMT_IP`；当管理地址为 `192.168.10.253`（不在上行 WiFi `192.168.1.0/24`）时，本机出网源地址为 `.10.253`，上游网关无法回程，ping 网关/223.5.5.5、DNS、apt 全部失败；旧 guard 还强制要求 `src $MGMT_IP metric 100`，每分钟重启 relayd 把修复后的路由改回去。修复：`relayd/cca80-relayd-pre.sh` 计算 `MGMT_NET`/`UP_NET`，同网段保留旧行为；不同网段时 table 16800 写无 src 的 `default via 192.168.1.254 dev wlan0 metric 100`、`UP_NET dev wlan0 metric 150` 与 `MGMT_NET dev br0 src $MGMT_IP metric 150`；`relayd/cca80-relayd-guard.sh` 放宽 default 检查（允许有/无 src），保留 `192.168.1.0/24 dev wlan0` 与 `src $MGMT_IP metric 150`。实机验证：table 16800 三条路由正确、`ip route get 223.5.5.5` 选 `src 192.168.1.45`、`ip route get 192.168.10.123` 走 `br0 src 192.168.10.253`；ping 网关/223.5.5.5 成功，DNS 与 curl 清华源 200；手动运行 guard 不再重启 relayd。
- **共享管理实机部署与验证**：部署新版 `panel/dist/stage` 后因跨网段路由缺陷 apt 失败导致 Samba 未装，路由修好后 `apt-get install -y --no-install-recommends samba samba-common-bin` 成功（`smbd` active、445 监听）。实机 API 创建临时用户 `smoketest` 与共享 `smoke` 时报 `share_apply_failed`：`reconcileShareServices` 每次以 10s 超时执行 `systemctl enable smbd.service`，板端该命令约 10.5s 被 kill 后整体回滚。修复 `panel/internal/helper/share_linux.go` 新增 `enableShareUnitIfNeeded`（已 enabled 跳过，否则 30s 超时执行 enable），`smbd/webdav` 共用；`go vet ./...` 0、`go test -count=1 ./...` 全包通过；重建并部署 helper 后实机验证：WebDAV `OPTIONS` 200、`PUT hello.txt` 201、`GET` 200；Windows `net use \\192.168.1.45\smoke ...` 成功读到 `hello.txt`；随后通过 API 删除共享与用户并清理目录，`/api/shares/status` 回到 `users=0 shares=0 samba_active=true webdav_active=true`，临时 Unix/Samba 账户已删除。
- **镜像重建与交付**：`powershell -ExecutionPolicy Bypass -File E:\work\cca80\build\build-image.ps1`（日志 `logs/build-image-20261227-001316.log`）：apt、samba、bake 全部成功，镜像内已含新 helper 与 relayd 脚本；`[7/7]` 的 WSL `cp` 到 `/mnt/e` 报 `Cannot allocate memory` 失败，工作镜像 `$HOME/.cache/cca80/final/cca80-build.img` 已完整生成，改用 `dd bs=4M conv=fsync` 交付并生成 `.sha256`，WSL `gzip -1` 生成 `.img.gz` 与校验文件：
  - `CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img`：**2,146,435,072 B**，sha256 `f21494b88a1af806f25a0368ce44ef679b6abdfc5ade756e9f6ea64970e8a20e`，md5 `a508559ee08f25ce9fba9e38b595bac0`。
  - `...img.gz`：**801,171,176 B**，sha256 `01d224b2bf23fa0d1abaf6dd347151050cfd9e3b9ef9eeae6cb9048a794afdcb`；`gzip -t` 通过，解压 sha256 与 `.img` 一致。
  - 镜像内二进制 sha256：`cca80-panel d3d611703efad84d695eb9c5ed3e7bf914689c9956525428f9aea5ecf93b211d`、`cca80-panel-helper 61723d33364af2dc2ecac21d5955cc1290bb8d22cf5e73096791fa34b5686a57`、`cca80-webdav 11440c625ec4b0de91847edfa4a332c6720427222298fe080380a1c9c484d2fd`、`cca80-iot de8b2d707c33f3e092136bc8d1bceb5b499be2afef57df49a418b029848084bf`、`relayd f4edc77d09b16f0a291f1a1833ccaed249ef520689a7187dc60f87b7c3e6fa31`。
- **离线校验**：`logs/verify-image-firstboot-v2.sh` → `logs/verify-image-firstboot-v2.log`，**33 pass / 0 fail**。覆盖：gzip/双 sha/MBR；无 firstlogin 标记与 profile 钩子、无 `/root/.ssh`、/root 与 /home 无 `authorized_keys`、`passwd -S root` 为 `P` 且 shadow 哈希匹配 `123456`、`PermitRootLogin yes`；`10-mgmt-label.conf` 为 `192.168.1.253/24`、env 默认 `.1.253/24`、`cca80-mgmt-ip.sh` 可执行、service enabled、setup-dhcp After/Wants mgmt-ip、relayd-pre 跨网段修复、guard 新检查、通用 netplan 唯一且无 WiFi 配置、`cca80-wifi-configured` 返回 1；chroot 内直接运行 systemd 启动生成器 `/usr/libexec/netplan/generate` 成功并生成 `10-netplan-br0.network`（`Name=br0`），`10-mgmt-label.conf` drop-in 含 `Address=192.168.1.253/24` 与 `Label=br0:1`（说明：chroot 中 `netplan generate` CLI 因调用 `systemctl` 返回 127 属 chroot 限制，不代表镜像配置异常）；共享配置权限/无明文、smb.conf 托管头与约束、`smbd`/`webdav` enabled、helper `share-status supported=true`、panel/helper/webdav 与本地 dist 一致、OTA initrd-ready。
- **未验证/注意**：实机冷启动持久化未实测（`reboot` 被安全层拦截，未执行）；PC 经 eth0 访问 `192.168.10.253` 未物理实测（eth0 当前无 carrier）；新镜像未刷机/未 OTA。板端当前在线状态是 livefix 结果，持久化文件已写入，但需一次用户断电冷启动才能确认。若以后刷通用新镜像，板端 WiFi 与 `.10.253` 会重置为“无 WiFi / `192.168.1.253`”（除非构建时用 `CCA80_WIFI_SSID/PASSWORD` 与 `CCA80_MGMT_CIDR=192.168.10.253/24` 生成自定义镜像；不要将个人 WiFi 凭据提交到公开仓库）。

## 6.19 OTA 配置保留（`ota-snapshot`/`ota-restore` + initramfs 快照恢复，2026-12-27 下午）

- **用户要求**：OTA 升级不得像旧实现那样整盘 `dd` 后丢失全部用户配置（WiFi/管理 IP/面板账号/SSH/共享/IoT/代理/NatHub/站点/音乐设置/蓝牙配对等），要求「OTA 可以不丢配置升级」。
- **方案**：不依赖 initrd 内新增 `tar/awk`（klibc 环境无这些工具），把静态 Go helper `cca80-panel-helper` 通过 `copy_exec` 加入 initrd；写盘前旧 p1 只读挂载时调用 `cca80-panel-helper ota-snapshot --root <oldroot> --out /cca80-ota-config.tar.gz` 将白名单配置打 tar.gz 到 RAM（首条 `manifest.json`，未压缩上限 256 MiB；**快照失败/helper 缺失则中止 OTA、不动 eMMC、pending 改名 `.failed` 继续启动旧系统**）；`dd` 写盘并 `sync` 后重新挂载新 p1 rw（最多 10×0.5s，兼容内核缓存的旧大分区尺寸），调用 `ota-restore --root <newroot> --in <cfg>` 在新系统首次启动前恢复配置（纯 Go 解包、路径穿越/符号链接校验、Linux 保留 uid/gid、账号表合并），写新系统 `/var/lib/cca80-ota/restore-result.json`；`ota-status` 读取并返回 `last_restore`，`/ota` 页面展示上次恢复结果。恢复在 netplan generator/networkd/sshd/panel/IoT/Samba 首次启动前完成。
- **保留白名单**：整目录 `etc/netplan`、`etc/systemd/network`、`etc/cca80-iot`、`etc/cca80-panel/proxy`、`var/lib/cca80-iot`、`var/lib/samba/private`、`var/lib/bluetooth`、`root/.ssh`；单文件/链接 `etc/default/cca80-relayd`、`etc/default/cca80-dhcp`、`etc/firerouter/setup-dnsmasq.conf`、`etc/cca80-panel/network.json`、`etc/cca80-shares/config.json`、`etc/samba/smb.conf`、`etc/ssh/sshd_config.d/10-cca80-panel.conf`、`etc/hostname`、`etc/hosts`、`etc/timezone`、`etc/localtime`、`etc/firerouter/hostapd.conf`、`etc/systemd/system/multi-user.target.wants/cca80-ap.service`、`var/lib/cca80-panel/data.json`、`var/lib/cca80-panel/setup-done`、`etc/systemd/system/cca80-proxy.service`、`.../wants/cca80-proxy.service`、`usr/local/bin/sing-box`、`usr/local/bin/xray`（缺失跳过）。账号表 `passwd/shadow/group/gshadow` 合并：root 行沿用旧系统、旧系统独有用户/组追加、新镜像已有条目（含新服务账号）保留新。**不保留**：`/srv/shares` 文件、`/var/lib/cca80-panel/site`、`music`、`backups`、`proxy/configs`、`proxy/runtime` 等大体积数据文件；新镜像自带 `sso.key`/`device.json`/`panel.env`/`initrd-ready` 保持新版。
- **实现文件**：新增 `panel/internal/helper/ota_preserve.go`、`ota_preserve_owner_linux.go`、`ota_preserve_owner_other.go`、`ota_preserve_test.go`；修改 `ota_common.go`/`ota_linux.go`/`helper.go`/`helper_linux.go`/`dispatch_test.go`、`panel/internal/ota/ota.go`（`RestoreResult`/`last_restore`）、`panel/web/src/views/Ota.vue`、`ota/initramfs/hook`（copy helper）、`ota/initramfs/cca80-ota`（3 处 `-t ext4 -o ...noload` 挂载、快照/恢复/失败中止、清空 RAM 归档）、`build/bake-apps.sh` §6.5 断言、`panel/scripts/build.ps1`、`panel/deploy/install-board.sh`（热部署 OTA initramfs + `update-initramfs -u -k all`）、`build/build-image.sh`（构建卸载重试加固）。
- **测试证据**：`go vet ./...` 0、`go test -count=1 ./...` 全包通过；`intg-api` 31/31；`ui-ota-smoke.mjs` 10/10（含恢复结果提示）；WSL loop 设备仿真 `logs/simulate-ota-preserve.sh` → `logs/simulate-ota-preserve-20261227.log` **`SIMULATE_OTA_PRESERVE_OK`**（4 场景：正常升级恢复 24 个配置/账号合并且新镜像文件保留；快照失败中止且不改盘；gz sha 不符删标记且不改盘；无 pending no-op）；新镜像离线校验 `logs/verify-image-ota.sh` → `logs/verify-image-ota-20261227.log` **`VERIFY_OTA_RESULT fail=0`**（uInitrd 16,425,394 B / 417 条目含 `/bin/cca80-panel-helper` 与 OTA 脚本；chroot+qemu-arm 实跑 initrd helper `ota-status` 及 `ota-snapshot`→`ota-restore` 成功恢复配置并生成 `restore-result.json`；镜像 panel/helper 与 dist sha256 一致；`.img.gz` gzip 完整且解压 sha256 == `.img`）。
- **产物**：`armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img` 2,146,435,072 B sha256 `ee568d4f0847d9de17f4817009142f8d11dbe2989adba62b5b799691a8c662f8` md5 `2f234933178740b058300e860d2b60df`；`.img.gz` 803,116,661 B sha256 `50c790d8cdd61d0803bb0b965ace4a391c127719ab46fabff89d90a663b857e4`；镜像内 `cca80-panel ccf39b29bc77da3bcc56ce2b0f38c6e4f672eddc388fcecbdebd2d43f37cbd56`、`cca80-panel-helper b2d63d5f48f2becbc4f1a93f7c11db93a1c67425ddc9b61fdd388cc7fb69efd3`。构建日志 `logs/build-image-20261227-ota-preserve-3.log`（`BUILD_EXIT=0`，含同时合入的有线 AP/网络模式改动与 OTA 配置保留）。
- **限制/未验证**：单分区无 A/B；首次从旧固件升级前必须先部署含新 initramfs 的 panel/helper（`install-board.sh` 热部署并重建 initrd），否则旧 initrd 仍是旧逻辑不恢复配置；共享文件/站点附件/音乐音频不保留；真机 OTA 全流程（网页确认→自动重启→initramfs 写盘恢复→新系统上线）**尚未在板端实测**（需用户授权；未刷机）。

## 6.20 多模式 OTA：整盘 / 仅 rootfs / 仅 kernel / 仅 bootloader（2026-12-27 晚，未刷机/未真机 OTA）

- **需求**：OTA 不应每次升级 bootloader，需支持按分区/组件升级（如只升级 kernel、只升级 rootfs、只升级 bootloader），并继续满足「OTA 不丢配置」。
- **模式划分（按上传文件名识别）**：
  - `*.img.gz`=`full` 整盘（raw bootloader+MBR+p1），沿用整盘校验与配置快照/恢复；
  - `*.rootfs.img.gz`=`rootfs` 仅 p1 ext4 分区镜像，`dd of=${DEV}p1`，不触碰 MBR sector 0 与 sector 16..8191 的 raw U-Boot/SPL；写前快照、写后 `ota-restore --mode rootfs` 保留用户配置；
  - `*.kernel.tar.gz`=`kernel` 仅替换 p1 内 `/boot` 内核/DTB/initrd 与 `/lib/modules/<rel>`（`manifest.json` 必须是 tar 第一条；必需 `boot/vmlinuz-<rel>`、`boot/uInitrd-<rel>`、`boot/initrd.img-<rel>`、`boot/dtb-<rel>/sun9i-a80-cubieboard4.dtb`、`lib/modules/<rel>/modules.dep` 与三个符号链接 `boot/zImage`/`boot/uInitrd`/`boot/dtb`）；helper 先备份旧目标再替换，失败回滚，成功后保留旧内核文件，符号链接原子切换；不改用户配置；
  - `*.boot.img.gz`=`boot` 仅 raw bootloader 载荷（sector 16..8191，4,186,112 B，偏移 4 必须 `eGON.BT0`），helper 读旧载荷备份后 `WriteAt(8192)` 写入并 `Sync()`；p1 rootfs 与配置不受影响；不触碰 sector 0 MBR。
- **暂存/pending**：四种暂存文件名 `firmware.img.gz`/`rootfs.img.gz`/`kernel.tar.gz`/`boot.img.gz`，共用 `meta.json`（新增 `kind`、`kernel_release`）；上传新类型成功清理其他类型旧文件；`ota-arm` 新增 `--kind` 与 kernel 的 `--kernel-release`，`pending` 新增 `kind=`/`kernel_release=`（旧 pending 缺 kind 兼容为 full）；kernel/boot 成功后 initramfs 将 `pending` 改名 `pending.done`（避免每次启动重复 apply），失败改 `pending.failed` 并继续启动旧系统。
- **实现文件**：新增 `panel/internal/helper/ota_kernel.go`、`ota_kernel_test.go`（Linux 仿真测试）；修改 `panel/internal/ota/{ota.go,ota_test.go}`、`panel/internal/helper/{ota_common.go,ota_linux.go,ota_preserve.go,helper.go,helper_linux.go,dispatch_test.go}`、`panel/internal/app/handlers_ota.go`、`panel/web/src/views/Ota.vue`、`panel/tests/intg-api.test.cjs`、`ota/initramfs/cca80-ota`、`build/build-image.sh`。
- **测试证据**：
  - `go vet ./...` 0 告警；`go test -count=1 ./...` 全包通过（含 rootfs/boot/kernel 校验、切换 kind、`ota_kernel_test.go`）；Linux amd64 helper 测试二进制在 WSL 实跑 `TestOtaKernelApplySuccessAndIdempotent`/`TestOtaKernelApplyRejectsBadArchiveWithoutTouchingRoot`/`TestOtaRestore*` 通过。
  - 新增 WSL loop 设备仿真 `logs/simulate-ota-modes.sh` → **`SIMULATE_OTA_MODES_OK`**：R1（仅 rootfs 只改 p1、保留 raw bootloader/MBR/p1 分区表、恢复配置/账号）；K1（仅内核成功、旧内核文件与配置保留、符号链接切换、结果 `mode=kernel`）；K2（坏 kernel 包失败、旧内核/配置不变、`pending.failed`、结果 failed）；B1（仅 bootloader 只写 sector 16..8191、MBR/rootfs/配置/内核链接不变、结果 `mode=boot`）；B2（坏 boot 载荷缺少 `eGON.BT0` 被拒、旧 bootloader/MBR/rootfs 不变）。既有整盘仿真 `logs/simulate-ota-preserve.sh` 仍通过。
  - `tests/intg-api.test.cjs` **29/29**（OTA 参数断言含 `ota-arm --kind full`）；`scripts/ui-ota-smoke.mjs` **10/10**；`panel/scripts/build.ps1` 成功（ARM panel 11,206,816 B、helper 4,456,608 B、webdav 7,274,656 B、Windows exe 11,813,888 B）。
  - 新镜像构建 `wsl bash build/build-image.sh`（日志 `logs/build-multimode-20261227.log`）成功；自动生成 4 类 OTA 包与各自 `.sha256`：`.img.gz` 802,072,198 B sha256 `d58cfbce014facf9e4ed3fdc5d059dba150c026477c5b2c1a7d04aaf342506c5`；`.rootfs.img.gz` 801,698,090 B sha256 `09c62014ca5b00d31dd5960dc844347b74d2c4d25e92ddd7c56809334042e4f8`；`.kernel.tar.gz` 96,036,881 B sha256 `03201a0b5189903bed692157946c5b9cc1ab839e3287df6f14103ae6909fc462`（`kernel_release=6.12.123-legacy-sunxi`）；`.boot.img.gz` 350,541 B sha256 `1c8fa5c8f5d8800ed234b542ebca21c1659740363b2ba0edf67494b753dce0d1`。
  - 离线校验 `logs/verify-image-ota.sh` → `logs/verify-image-ota-multimode-20261227.log` **`VERIFY_OTA_RESULT fail=0`**：镜像内 initramfs 脚本含 `ota-kernel-apply`/`ota-boot-apply`/`.done` 清理、helper 含新子命令；uInitrd 417 条目含 helper；chroot `ota-status supported=true pending_armed=false`；`.img` 2,146,435,072 B（523008 blocks）sha256 `a4aee7527c81a5a1f515203507f3677e3e310ecba1e2e3532a33251ead48a9eb` md5 `57c185ae677d17673ee0523c416e0115`；rootfs 包解压 2,142,240,768 B == p1 大小、ext4 魔数/卷标 `armbi_root` 正确；kernel 包 manifest 首条格式/板型/版本正确、必需文件/符号链接/modules.dep 齐全（3987 条目）；boot 包解压恰 4,186,112 B 且偏移 4 为 `eGON.BT0`、与镜像 sector 16.. 完全一致；镜像内 panel sha256 `4962ff5d187d9201e69fa90b0ed0732806c028308316070a9b518c4eca710d28`、helper `c3c0307f0de0c3ece1b06b2701855d8ce1d5aaebe506f61d07f8ebc491c630e1` 与本地 dist 一致；baked README 含多模式说明。
- **未验证/限制**：未刷机、未重启、未热部署到当前开发板，真机 OTA（网页上传→确认→重启→initramfs 写盘/替换→新系统上线）尚未实测；单分区无 A/B，`kernel`/`boot` 失败会尝试回滚旧文件/旧载荷，但若替换后的内核或引导本身无法启动仍需 FEL/串口恢复；`rootfs` 模式只升级 p1 rootfs（不更新 bootloader，适合日常系统更新），需要同步 bootloader 时用整盘或单独 `boot` 包；`rootfs` 包体积约等于整盘包（整盘镜像 99.8% 是 p1 ext4）。
- **改动文件**：`panel/internal/ota/{ota.go,ota_test.go}`、`panel/internal/helper/{ota_common.go,ota_linux.go,ota_preserve.go,ota_kernel.go,ota_kernel_test.go,helper.go,helper_linux.go,dispatch_test.go}`、`panel/internal/app/handlers_ota.go`、`panel/web/src/views/Ota.vue`、`panel/tests/intg-api.test.cjs`、`ota/initramfs/cca80-ota`、`build/build-image.sh`、`panel/CONTRACT.md`、`panel/README.md`、`panel/docs/acceptance-report.md`、`Armbian迁移记录.md`；测试脚本 `logs/{simulate-ota-modes.sh,verify-image-ota.sh}`。

## 7. 总工复核与联调期间修正项

> 第 7–11 节为早期阶段记录；管理 IP 可配置与 firerouterIoT 内嵌的最新口径与证据以 6.9/6.10 为准（例如“管理 IP 固定受保护不可改”“/iot 独立页面”均已过时）。

| 类别 | 问题 | 修正 |
|---|---|---|
| helper | `extra-set` 在 `networkctl reload` 后立即校验，networkd 异步应用会误判回滚 | 改为最多 8s（16×500ms）轮询校验 |
| helper | `bt-scan` 返回的 `status` 仅 `{available:true}`，前端覆盖完整状态 | 抽出 `collectBTStatus()`，扫描返回完整状态 |
| helper | WiFi 扫描 BSSID 带 `(on wlan0)` 后缀；`iw link` 未回填 BSSID | 截断括号后缀；从 `Connected to <mac>` 解析 BSSID |
| helper | pending `expires_at` 与回滚定时器起始时刻偏差数秒 | 统一以 armedAt + 120s 写入 pending 与响应 |
| 后端 | 断网分支曾把 `ip -j addr` 的 `address/flags` 丢弃，`rx/tx` 恒为 0；DNS 仅取到 `127.0.0.53` | 解析 `address/flags`，读 `/sys/class/net/*/statistics`，DNS 优先 `/run/systemd/resolve/resolv.conf` 过滤回环 |
| 后端 | 默认 `welcome` 页面 `id` 为空，编辑/删除无法定位 | 默认页生成 ID；启动 `applyDefaults` 为旧数据回填并落盘 |
| 路由 | `GET /site` 被 Go `GET /site/` 子树自动重定向到公开站点首页，管理台「个人站点」打不开 | 精确注册 `GET /site` 返回 SPA；`/site/`、`/site/{slug}` 公开访问保持不变 |
| 安装脚本 | `install-board.sh` 按脚本所在目录定位 staging，找不到上级的二进制 | `STAGE` 改为脚本上级目录 `/root/cca80-panel-deploy` |
| 自建电台验收脚本 | `accept-station-live.mjs` 的 `pub()` 未解析 JSON，状态字段 undefined 导致首轮失败 | 修正为解析响应 JSON 后断言，二次运行 25/25 通过 |
| 自建电台 UI smoke | 板端慢响应时固定 `sleep(2200)` 偶发正文为空；蓝牙断言过时（当前 `hci0` 可用） | 页面/移动端改为最长 8s 轮询期望文案；`/bluetooth` 期望改为“蓝牙/控制器状态”；最终 9/9 通过 |
| 80 端口迁移 | 面板原默认监听 8080 | `CCA80_ADDR` 默认与模板改为 80；本轮 `install-board.sh` 保留已有 `panel.env`（不覆盖、不改写），其值已是 `CCA80_ADDR=0.0.0.0:80`；systemd 使用 `AmbientCapabilities=CAP_NET_BIND_SERVICE`（保留完整 bounding set，helper sudo 正常） |
| 旧 8080 兼容 | 开发阶段不保留旧 8080 跳转兼容，面板只允许监听 80 | 彻底删除 `legacy_redirect.go` 及测试、`main.go` 中 8080 redirect 启动与 `CCA80_REDIRECT_ADDR`、`panel.env.example` 的 redirect 配置、`install-board.sh` 的 8080 迁移、`accept-port80-live.mjs` 的 308 断言；部署后 `ss`/curl/验收脚本确认 8080 无监听且访问失败 |
| 硬编码地址 | 旧版 `requestBaseURL` Host 缺失时回退 `127.0.0.1:8080`；各验收脚本曾默认 `http://192.168.1.253:8080` | 回退改为 `http://127.0.0.1`；M3U 按请求 Host 生成；脚本/文档/示例默认改 80，构建产物断言无 `:8080` |
| IoT 反代路由冲突 | Go 1.22+ `ServeMux` 中无方法的 `/iot/` 子树与 `GET /` SPA 兜底注册冲突（panic） | `/iot` 与 `/iot/` 按 `GET/POST/PUT/DELETE/PATCH/OPTIONS` 显式方法注册，`GET /iot/` 比 `GET /` 更具体且其余方法全部放行；单测覆盖 301/页面/静态/API 与方法 |
| IoT 反代默认上游日志 | `Config.IoTUpstream` 生产为空时，初版 `newIoTProxy` 打印 `invalid upstream ""` 警告 | 空值静默使用默认 `http://127.0.0.1:8090`，仅非空非法值告警；重新构建部署后启动日志仅剩余 `listening on 0.0.0.0:80` |
| IoT 登录页 UI 控制台噪声 | IoT 登录页启动会探测 `/iot/api/auth/me`（未登录 401），被 Chrome 记为 `Failed to load resource` | `ui-smoke.mjs` 将该预期鉴权探测单独计为 `expectedAuthProbes`，其余 console error 会使验收失败；最终 `consoleErrors=[]`、11/11 通过 |
| 代理管理空数据白屏 | 空库 `overview.subscriptions` 为 `null`，`Proxy.vue` 模板取 `.length` 导致 Vue 渲染中断，`/proxy` 正文全部缺失 | 后端 `Overview`/列表 nil→`[]`；前端 `Proxy.vue`/`Dashboard.vue` 归一化并初始化规范化 `ov`；新增 `overview_test.go`；`ui-smoke` 改为断言 `/proxy` 全部正文区块与空态文案，13/13 通过 |
| 面板无 IoT 入口 | 仅能从地址栏手输 `/iot/`，管理面板侧栏与磁贴均无入口 | `Layout.vue` 侧栏 + `Dashboard.vue` 磁贴加入普通 `<a href="/iot/">` 整页入口，磁贴经同源 `/iot/api/healthz` 显示运行中/离线与版本；`ui-smoke` 增加首页入口、状态与点击跳转断言 |
| 登录页输入框对齐 | 用户名 `<input>` 缺 `type="text"`，落到浏览器默认样式；`global.css` 只匹配带 type 的 input，导致与密码框宽高/内边距/边框/背景不一致 | 用户名补 `type="text"` 保留 `autocomplete="username"`；`Login.vue` scoped `.login-card input` 统一盒模型（100% 宽、border-box、40px 高、9px 11px padding、1px 边框、9px 圆角、13.5px 字号、相同背景与 focus 环）；标签左对齐、按钮同宽、提示居中可换行；`ui-smoke` 增加桌面/390px 的 `getComputedStyle`/`getBoundingClientRect` 断言与截图，14/14 通过 |
| 验收脚本依赖旧假设 | `accept-live.ps1` 假定“无核心”并调用 `proxy/start`（安装核心后会误启动测试代理）；`accept-port80-live.mjs` 从工作站断言 8090 TCP 可达；`ui-smoke` 首页过早匹配侧栏“IoT 网关”导致磁贴异步状态未等待 | `accept-live.ps1` 检测到核心已安装时只验证识别、不调用 start，并断言 overview 三集合为数组；`accept-port80-live.mjs` 改为 8090 外部拒绝 + MQTT 1883 可达 + `/iot/` 全链路；`ui-smoke` 轮询等待 IoT 磁贴“运行中/版本非 —”；误触发的测试 `cca80-proxy.service` 与配置已清理 |

| `/iot` 单登录浏览器告警（IoT manifest） | 面板会话门禁生效后，Chrome 拉 `/iot/manifest.webmanifest` 不带 Cookie（IoT `index.html` 的 manifest `<link>` 缺 `crossorigin="use-credentials"`），被 302 到 `/login` 后解析 HTML 报 `Manifest: Line: 1, column: 1, Syntax error`（6 条） | 按固定契约不放宽 `/iot` 鉴权、不改 IoT 代码；本地对照验证给 manifest link 加 `crossorigin="use-credentials"` 后带 Cookie、200 无报错。`ui-smoke.mjs` 将该条归入 `knownErrors` 不计失败，待 IoT 团队补属性后自动消失 |
| 单登录登出瞬间鉴权探测 | 面板登出后 IoT 新前端在途 `/iot/api/rooms` 返回 401 `sso_required`，Chrome 记为一次资源加载失败 | 属预期鉴权探测（同 `/api/auth/me`、`/iot/api/auth/me`），`ui-smoke.mjs` 将其计入 `expectedAuthProbes=4`，非面板/JS 错误；`consoleErrors=[]` |
| `/iot` 截图旧命名 | 旧 `ui-iot-login.png`/`ui-iot-mobile.png` 已不代表单登录后页面 | 单登录验收后截图改名为 `docs/ui-iot-sso.png`（已登录 `/iot/` 设备页）与 `docs/ui-iot-sso-mobile.png`（已登录 `/iot/#/login` 自动落到设备页），`ui-smoke.mjs` 输出路径同步；6.4 历史描述已标注 |

## 8. 豁免台账与已知限制

| 项 | 状态 | 证据/说明 |
|---|---|---|
| 真实 WiFi 切换/重连 | **豁免（未执行）** | 避免误断管理链路。已做：非法参数 400、`netplan generate --root-dir` 候选校验（前期在板端 `/tmp` 实测）、`RenderNetplan` 单测（保留块外内容/转义/隐藏 SSID/控制字符拒绝）、fake-helper 集成测试。真机 WiFi 连接需在可接受短暂断网时由用户验证 |
| 非空额外 IP 添加 | **豁免（未执行）** | 未写入真实额外地址。已做：非法 CIDR、`.253/24` 拒绝实测；`extra-set` 空列表清空路径与 `POST /api/network/rollback` 在真机实际触发并通过（`networkctl reload` → relayd 重启 → 管理 IP/规则保持）；`ValidateExtraCIDR` 单测 |
| 面板代理管理空状态 | **已修复并真机验证** | 空库 `GET /api/proxy/overview` 的 `subscriptions`/`nodes`/`rules` 均为 `[]`；`/proxy` 无头 Chrome 正文完整（核心/订阅/节点/设置/规则/配置生成）且空态文案齐全、`consoleErrors=[]`；有数据状态用临时节点/规则验证后清理，`data.json` 哈希不变 |
| 面板 IoT 入口 | **已真机验证（6.9 内嵌 / 6.11 收尾）** | 侧栏 `firerouterIoT` 分组 5 个 SPA 入口与磁贴桌面 `firerouterIoT` 磁贴（`/iot/devices`），磁贴同源 `/iot/api/healthz` 显示“运行中 · 版本 0.1.0”、失败优雅降级；点击磁贴/入口进入面板 SPA `/iot/devices`（`firerouter` 壳内嵌视图，非 IoT 独立登录页）；旧 `/iot/manifest.webmanifest|sw.js|styles.css|favicon.svg|index.html|js/*` 匿名/已登录均 404 JSON `not_found`；前端源码/产物无 8090 入口 |
| 代理核心实际运行 | **已安装核心，未启动真实代理** | 板端已安装 `sing-box 1.14.11` 与 `Xray 26.12.22`（armv7 静态单文件，`/usr/local/bin/`，版本/哈希见 6.5 D）；`overview` 实时 `installed:true`；当前无订阅/节点/规则，未配置真实外部节点、未启动代理，`cca80-proxy.service` 已清理；生成配置由临时节点与单测/集成测试验证，helper 启停经代码审查与 fake-helper 测试 |
| 蓝牙控制器 | 当前 `hci0` 可用：`bluetooth.service active`、`Powered: yes`、`Pairable: no`、`Discovering: no`，无已配对/已连接设备 | 2026-12-24 冷启动曾 `DOWN`，2026-12-25 复核 `UP RUNNING`；6.12 验证前 `Pairable: no`，`bt-pair` helper 会先执行 `pairable on` 再配对；板端非法/未知 MAC 验证后 `Pairable` 仍为 `no`、已配对/已连接仍为空、`bluetooth.service` 保持 active；`accept-live.ps1` 与 `accept-port80-live.mjs` 按 `available` 自适应，当前 48/48 通过且不执行真实扫描/配对 |
| 蓝牙页面真实配对 happy-path（6.12） | **未执行（安全边界豁免）** | 无安全可配对测试设备，未擅自配对用户手机/附近邻居设备；已验证 `/api/bluetooth/*` 非法 MAC 400、未知 MAC 4 操作 409 可读且 <0.3s、不挂起/不改状态；`ui-smoke` 用 CDP mock 三态设备断言操作按钮与说明文案、390px 不溢出；真实配对/连接/断开/移除需用户用真实设备在 `/bluetooth` 点击验证（需要输入配对码/人工确认时用 SSH `bluetoothctl` 交互配对） |
| 本机 mpv 直出播放 | **未实现（契约可选增强）** | `local-play`/`local-stop` 固定 409 `local_player_unavailable`，`local-status` 返回浏览器模式；页面说明仅浏览器播放，USB/蓝牙直出需 mpv 与 ALSA/A2DP sink |
| USB 曲库 | **环境限制（无 U 盘）** | 板端无 USB 存储；扫描逻辑经单测/集成测试；输出探测如实返回 USB 不可用 |
| 本地曲库真实音频 | **已真机验证（自建电台）** | 真机用真实生成 MP3（3 首带 ID3 中文标题、3 秒）完成上传→歌单→电台→连续流→Chrome 自动续播/循环验收，测试后已清理；普通曲库扫描/ID3/Range 206 仍由集成测试覆盖。可将 mp3 放入 `/var/lib/cca80-panel/music/` 后在 UI「刷新曲库」 |
| 自建电台非 MP3 曲目 | 过滤并提示 | 仅接受可探测 MP3；flac/wav/ogg/m4a/aac/opus 或无法解析 mp3 在创建/更新/启动时过滤返回 `warnings`，无有效 MP3 返回 400 `no_mp3_tracks`；不混拼容器避免破音。真机上传的 3 首为 lamejs 生成的真实 MP3；非 MP3 过滤由 Go 单测与集成测试覆盖 |
| 自建电台模式覆盖 | 顺序模式真机验收，其余单测覆盖 | 真机验证 `sequential` 的自动下一首/循环/历史/多听众/浏览器续播；`random` 与 `loop` 的洗牌不重复/单曲循环语义由 `internal/music/station_test.go` 确定性测试覆盖 |
| 电台直播真实公网源 | **仅本机上游实测** | 旧公网电台反代在板端临时 `127.0.0.1:18099` 上游实测：状态 200、`Content-Type: audio/mpeg`、`icy-name` 透传、8202 字节完整；未访问公网电台（板端网络策略/可达性未测）。自建电台不依赖公网源，流由面板直接生成 |
| 订阅 URL 公网拉取 | **未在板端执行** | 导入/订阅解析经集成测试；板端外网代理订阅 URL 拉取未实测 |
| 默认密码 | **待用户修改** | 当前仍为 `admin` / `cca80-admin`（音乐上传验收沿用该密码，未重置、未改回），请登录后立即修改 |
| 音乐上传大文件限额 | 未做真机大流量 | 真机验证了 8KB/295B 小文件；100MiB 单文件/512MiB 总请求上限由代码常量、`TestSaveUploadErrors`（1KB 限额）与 `TestMusicUploadTooMany` 覆盖，未在板端传接近 100MB 文件（避免占用 eMMC 空间与流量）；需要时可实测大文件 |
| 音乐上传 ID3 UTF-16 | 既有基础能力 | 上传接口不改 ID3 解析：TIT2/TPE1/TALB 的 Latin-1 与 UTF-8（真机中文 `现场上传测试`）可用；UTF-16 BOM 仅做去 BOM 处理，复杂标签仍回退文件名 |
| Windows 运行 | 仅测试用途 | sysinfo/netcfg/outputs 的 Windows 桩不采集真实数据；正式运行仅 linux/arm/v7 |
| 仅 80 端口与 8080 关闭 | **已真机验证** | `ss -ltnp` 仅 `*:80 cca80-panel (PID 17501)`，无 `:8080` 监听；`/` 与核心 API 200；板端 `curl 127.0.0.1:8080` 连接失败、工作站访问失败；`accept-port80-live.mjs` 31/31 与 `install-board.sh` postflight 均验证 8080 无监听；`systemctl show` 显示 `User=cca80`、`AmbientCapabilities=cap_net_bind_service`、bounding set 完整；无 `CCA80_REDIRECT_ADDR` 配置/代码 |
| 登录页输入框对齐 | **已修复并真机验证** | 用户名 `type="text"` 与密码框同宽高（桌面 326×40、移动 296×40）、同字号 13.5px、同 padding/边框/圆角/背景/focus；标签左对齐、按钮同宽；桌面与 390px 无横向溢出；底部提示居中不截断；证据 `docs/ui-login.png`、`docs/ui-login-mobile.png`；`ui-smoke` 随品牌版扩展为 17/17 通过 |
| firerouter 品牌与 logo | **已集成并真机验证** | 登录页/侧栏 logo `/icons/firerouter-mark.svg`（56×56 / 34×34）、字标 `firerouter` + 副标题 `Armbian 设备管理控制台`、`<title>firerouter · Armbian 设备管理控制台</title>`、路由标题 `firerouter · 页面名`、manifest `firerouter`；icon 512/192/180 尺寸实测一致；`sw.js` 缓存 `firerouter-v1` 并排除 `/iot`、`/iot/`、`/iot/api/*`，旧 `cca80-panel-v1` 已清理；首页/登录页无旧 `A8` 品牌字样；`ui-smoke` 17/17、`port80` 31/31；技术命名 `cca80-panel` 保留，详见 6.7 |
| IoT 控制台 80 反代（6.4 首版，已被 6.8 SSO 单登录 / 6.9 内嵌 SPA 替代） | 历史记录，当前实现见 6.9 | 首版曾透传面板鉴权到 IoT 自身登录；6.8 改面板会话门禁 + SSO HMAC 注入；6.9 起页面由面板 SPA 提供、`/iot/api/*` 仍反代+SSO，见“firerouterIoT 内嵌整合（现行，6.9/6.11）”行 |
| 后台端口（8090/1883） | **8090 仅本机回环；1883 保留** | `cca80-iot` 最终 PID 4632（面板侧未操作该服务）；HTTP 仅监听 `127.0.0.1:8090`（不对外，旧 8090 控制台入口已移除、不依赖板端 8090 根页面）；工作站外部 8090 `curl` 连接失败、TCP `ECONNREFUSED`；MQTT `*:1883` 监听且工作站 TCP 可达；其 systemd 单元、数据库/密码未由面板侧修改；`relayd`、netplan/networkd、`br0 .253`、ip rule 保持正常 |
| 状态数组空值 | **代理已修复；其他接口前端兜底** | 代理 `Overview`/列表空库已返回 `[]`（单测+真机）；音乐/站点等其他空集合仍可能序列化为 `null`，前端统一按 `Array.isArray(...) ? ... : []` 兜底，不影响功能 |
| 面板 `/iot` SSO 单登录（6.8 历史页面口径） | **历史阶段；页面形态已被 6.9 内嵌 SPA 取代，API/SSO 契约保留** | 6.8 时点 `/iot/` 200 为 IoT 独立设备页、`ui-smoke` 21/21、`port80` 36/36；现行口径见“firerouterIoT 内嵌整合”行与 6.9/6.10，`/iot/api/*` 仍走同一面板会话 + HMAC SSO 反代 |
| 面板 `/iot` SSO 密钥权限 | **`root:firerouter-sso 0640` 已验证** | `/etc/firerouter/sso.key` 65 B、64 位 hex、属主 `root:firerouter-sso`、权限 0640，由 IoT 侧创建，面板 `install-board.sh` 复用未覆盖；`firerouter-sso:x:982:cca80,cca80-iot`；`cca80-panel` 以 `SupplementaryGroups=firerouter-sso` 只读访问；日志不打印密钥；进程未改 IoT 服务/数据库/密码 |
| IoT manifest 控制台告警（6.8 历史） | **已随 6.9 内嵌 SPA 消除；旧路径 6.11 明确 404 JSON** | 旧 IoT 独立 `index.html` 的 manifest `<link>` 缺 `crossorigin="use-credentials"` 曾在 6.8 产生 6 条告警；6.9 取消 80 端口独立前端后不再加载该 manifest，`ui-smoke` `consoleErrors=[]`、`knownErrors` 清零；6.11 起旧 `/iot/manifest.webmanifest` 等静态路径匿名/已登录均返回 404 JSON `not_found`（不再返回 SPA HTML）；面板自身 `/manifest.webmanifest` 仍 200 JSON（`firerouter`） |
| **蓝牙页面配对/连接/断开/移除（现行，6.12）** | **已实现、部署并做安全真机验证；真实配对待用户设备验证** | helper 新增 `bt-pair/connect/disconnect/remove`（MAC 双端校验 `XX:XX:XX:XX:XX:XX` 大写、拒绝空/广播；`bt-pair` 先 `pairable on` 再 `--agent NoInputNoOutput --timeout 12 pair`，解析输出 + `info` 确认 `Paired: yes` 后自动 `trust`；失败返回可读中文提示含 SSH 交互配对指引；`listBTDevices` 共享刷新）；Service `opMu` 串行化 Power/Scan/4 操作；API `POST /api/bluetooth/{pair,connect,disconnect,remove}`（400/409/502 映射）；`Bluetooth.vue` 操作列、`actingMac/actingAction` 处理中/禁用、确认移除、toast/errToast；`api.js` 4 方法。证据：Go helper 单测 + `go test ./...` 全包 ok、`intg 17/17`（新 test 断言 4 API 转发大写 `--mac`、非法 MAC 400 不调用 helper、领域错误 409、未知 502）、`accept-port80-live 48/48`、`ui-smoke 42/42 fail=0`（mock 三态设备按钮 + 390px 不溢出）；板端 curl 状态/非法 400/未知 4 操作 409（0.25–0.27s）/未登录 401，`hci0 Powered=yes/Pairable=no`、无已配对设备、服务全 active。最终 panel sha256 `902881fda6d524233daf49e5945c1021238b2596ddc91350203fefc48f8787da`，helper `70a92b1ad73a50d737721f83bd1127c80c916fba006275371a48932f0bbcacc1`（最终二进制上复验 400/409/401 与状态一致） |
| **Web 固件升级 OTA（现行，6.13；动态 eMMC 修复见 6.15）** | **已实现、自动测试与新镜像离线校验通过；新镜像已刷入 eMMC 待冷启动；未真机 OTA** | 新增 `/ota` 页面、`GET /api/ota/status`、`POST /api/ota/upload`（`.img.gz` ≤1.5GiB，流式校验 gzip/MBR/p1 8192+0x83/ext4 0xEF53+卷标 `armbi_root`/解压 1–4GiB/双 sha256）、`POST /api/ota/flash`（`confirm:"UPGRADE"`，延迟调 helper `ota-reboot`）、`POST /api/ota/disarm`、`DELETE /api/ota/firmware`；helper `ota-status/ota-arm/ota-disarm/ota-reboot`；initramfs `hook` + `scripts/local-top/cca80-ota` 把 gz 读入 RAM 校验 sha256 后 `gzip -dc | dd of=/dev/mmcblk2 bs=1048576` 写整盘并重启（klibc 兼容，无 `bs=4M`/`conv=fsync`/`rm/tr/chmod` 依赖）。证据：`go vet`/`go test` 通过、`intg 22/22`、`ui-ota-smoke 10/10`、`ui-setup-smoke 9/9`、WSL loop 模拟 3 场景通过、新镜像离线校验 `fail=0`（uInitrd 含脚本与 gzip/sha256sum 且 qemu 实跑通过、helper `ota-status supported=true`、`.img.gz` sha256/解压 sha/MBR/ext4 全一致）。**未真机执行 OTA 全链路**；单分区无 A/B 回滚，断电/镜像异常会变砖需 FEL 重刷（页面与 README/CONTRACT 已明示）；新镜像已写入 eMMC（见 6.16）待冷启动，冷启动后做真实 OTA 验证 |
| **SSH 配置页与镜像去预置公钥（现行，6.14）** | **已实现、自动测试与新镜像离线校验通过；新镜像已刷入 eMMC 待冷启动；未真机 SSH 登录/改端口/改密码** | 镜像不再包含任何预置 SSH 授权公钥：`bake-apps.sh` 清空 `/root/.ssh` 与 `/home/*/.ssh/authorized_keys` 并硬断言无残留 + chroot `ssh-status supported=true` 且 `authorized_keys=[]` + 校验 `sshd_config` Include 与 `/usr/sbin/sshd`；仓库 `build/overlay/root/.ssh/authorized_keys` 已删除；`02-rootfs.sh`/`build-image.sh` 同步清理旧逻辑。面板新增 `/ssh`（「系统设置 → ⌨ SSH 配置」）：状态卡（sshd 支持/active/enabled/端口/托管 drop-in/登录策略/root 密码状态/主机指纹/公钥列表）、服务启停与自启、端口与登录策略配置（拒 80/1883/8090）、root 授权公钥添加（多行或 `.pub`，严格解析+指纹、重复跳过、删除确认）、root 密码设置（两次输入、不回显、仅 base64 传 helper）；helper 写 `/etc/ssh/sshd_config.d/10-cca80-panel.conf` 后 `sshd -t` 失败自动恢复、重启失败自动回滚。证据：`go vet`/`go test` 全包通过（`ssh_common_test.go` + `dispatch_test.go` 白名单）、`intg 24/24`、`ui-ssh-smoke 14/14`、`ui-ota-smoke 10/10`、`ui-setup-smoke 9/9`、`format 2/2`；新镜像离线校验 `VERIFY_SSH_RESULT fail=0`（无 `/root/.ssh`/无 authorized_keys、`/root` 无密钥样式字符串、chroot `ssh-status` 显示 `authorized_keys:[]`/`port:22`/`password_authentication:true`/`pubkey_authentication:true`/3 个主机指纹/`root_password_set:true`、镜像 panel/helper 与 dist 一致并含 `/ssh` 页面、bind-mount 测试 drop-in 后 chroot `sshd -t` 通过且 `ssh-status` 读取为 `managed:true/port:2222/password_authentication:false`）；新镜像 sha256 `c0fb76a7…`（`.img.gz` `ff86aaa3…`）。**未在开发板真实执行 SSH 登录/改端口/重启 sshd/设置 root 密码**；新镜像已于 2026-12-26 21:40–21:50 刷入 eMMC（回读 md5 `7a59b26f…` 一致，见 6.16）但尚未冷启动；首次启动 host key 会重生成，页面指纹以实时为准 |
| **共享管理：Samba + WebDAV 统一配置（现行，6.17）** | **代码、自动测试与离线 chroot 真实 smbd/WebDAV 验证通过；未刷机、未在真实开发板走网络访问** | 新增统一配置 `/etc/cca80-shares/config.json`（root:root 0640，加盐 100000 次 SHA-256，仅存哈希）、`internal/sharecfg`、`internal/sharedav`、`cmd/cca80-webdav`、`internal/shares`、helper `share-init/share-status/share-settings-set/share-user-set/share-user-delete/share-set/share-delete`、页面 `/shares`（侧栏「🗂 共享管理」+ 首页磁贴）。一次配置同一用户/密码/共享目录/ACL 同时用于 Samba（托管 `/etc/samba/smb.conf`，SMB2_02+、仅 445、禁匿名、`testparm` 预检、写前备份失败回滚）与 WebDAV（默认 8081，Basic 认证复用同一哈希、只读仅安全方法、`os.OpenRoot`+禁符号链接）。证据：`go vet`/`go test ./...` 全包通过、`intg 26/26`、`ui-shares-smoke 17/17`；离线 chroot（qemu-arm）用真实 `cca80-panel-helper`/`smbpasswd`/`pdbedit`/`testparm`/`cca80-webdav`/`smbd` 验证：helper 用户/共享 CRUD 成功、`pdbedit -L` 有两受管账户、`testparm -s` 通过、WebDAV 401/207/201/200、只读用户 PUT/DELETE 403、`../` 穿越 404、符号链接 GET 404；`smbclient -m SMB3`（smbd 以测试副本端口 1445，因 WSL 宿主 445 被占用）验证 rw 用户 put/get、ro 用户 get 成功但 put `NT_STATUS_ACCESS_DENIED`、错密码 `NT_STATUS_LOGON_FAILURE`、落盘文件 0664。**未在真实开发板验证 445/8081 网络访问、真实 systemd 服务重启与开机自启（chroot 用 fake systemctl）**；新镜像离线校验与哈希见 6.17 |
| **新镜像首次刷写 eMMC（6.16）** | **已写入并回读 md5 一致（FLASH_OK）；待用户断电冷启动；冷启动后真机功能均未验证** | 首次执行因 `cca80-iot` 持有 `/var/lib/cca80-iot/iot.db-wal` 导致 `mount -o remount,ro /` 报 busy 而在 `dd` 前安全中止（未写盘）；`build/flash-final.sh` 改为刷前停 `cca80-iot`/`cca80-panel` + `sync` + remount ro（失败即退出）。第二次执行：`/dev/mmcblk1` 写入 2,128,461,824 B（563.755 s，3.8 MB/s），`DD_RC=0`，板端回读 `BOARD_READBACK_MD5=7a59b26f5a246bef5710cb13a2cab78c` 与镜像一致，`FLASH_OK`（`logs/flash-final-20261226b.log`）。**必须用户直接断电再上电冷启动，禁止 reboot/poweroff/telinit 6**；冷启动后待验证首启向导、SSH 页、OTA 页/真实 OTA |
| **firerouterIoT 内嵌整合（现行，6.9/6.11）** | **已实现、部署并真机验收** | 取消 80 端口独立 IoT 前端；面板 SPA 新增设备/规则/日志/设置/系统 5 视图（品牌 `firerouterIoT`），`GET /iot`、`/iot/` 已登录 302 `/iot/devices`、未登录 302 面板登录，`/iot/devices` 返回面板 SPA；旧独立静态 URL（`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js/*`）匿名/已登录/任意方法均 404 JSON `not_found` + `no-store`（6.11，见下）；`/iot/api/*` 仍反代+SSO，IoT 8090 回环保留。修复 `Layout.vue` 无条件 SSE 导致同源连接池耗尽：仅 IoT 路由连接，离开/`pagehide` 关闭，`pageshow.persisted` 重连。证据：`accept-port80-live` **48/48**、`ui-smoke` **40/40 fail=0**、`consoleErrors=[]`、`expectedAuthProbes=6`、`expectedLegacyProbes=3`、`iotSSOReady=true`、`intg` 16/16 |
| **旧独立 IoT 静态 URL 404 收尾（现行，6.11）** | **已实现、部署并真机验证** | 面板路由在 `GET /iot/{rest...}` 前对 8 条旧静态精确路径 × 6 方法注册 `handleIoTLegacyStaticGone`：`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js`、`/iot/js/`、`/iot/js/*`；匿名/有效 Cookie/任意方法均 `404` JSON `{"error":{"code":"not_found","message":"旧独立 IoT 静态资源已下线，请使用面板入口"}}`、`application/json; charset=utf-8`、`Cache-Control: no-store`、无 `Location`、无 SPA HTML、上游命中 0。板端 curl 匿名+已登录复核 `/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/js/app.js` 等均 404 JSON；已登录 `/iot/devices` 200 HTML、`/iot` 302 `/iot/devices`、`/manifest.webmanifest` 200 JSON（`firerouter`）、`/iot/api/healthz` 匿名 401/已登录 200 均正常。最终二进制 `dist/cca80-panel` 与板端 `/opt/cca80-panel/cca80-panel` sha256 `6bf30e1a1f8ae5a7cc975ee3037a6ea4f8344ddea352b79866c69ca136c2d7fc`；部署仅重启 `cca80-panel`，板端 4 服务均 active、管理 IP `192.168.1.253/24` 无 pending |
| **管理 IP 可配置（现行，6.10）** | **已实现、部署并真机 A/B 验收；最终基线 `192.168.1.253/24`** | `PUT /api/network/mgmt-ip` + helper `mgmt-set --cidr`（180s 两阶段 + `AccuracySec=1s` systemd timer 自动回滚）；`overview` 动态 `management_ip`/`management_cidr`/`extra_addresses`；额外 IP 不再硬编码拒 `.253`（与当前管理 IP 冲突由 helper 拒绝）；relayd service/pre/guard 从 `/etc/default/cca80-relayd` 动态读取当前管理 IP；`helperclient` 对客户端断开免疫（`context.WithoutCancel`+45s）。真机流程 A：`.253→.252→确认→.253→确认`（客户端 1.5s 断开后 helper 仍完成，SSH `.252` 验证 br0/relayd `-L`/rules/routes）；流程 B：提交 `.252` 不确认，`expires_at=18:16:59Z`、timer service `18:17:00Z` 启动自动回滚恢复 `.253`，pending/timer 清空、服务全 active；重启 relayd 后 pre 退出 0、active、`-L .253`；6.11 复验 `go test`/`vet`/`intg 16/16`/`ui 40/40`/`port80 48/48`。跨网段 `192.168.10.253/24` 真机等待回滚**豁免**（仅单测/校验），同网段 A/B 与动态 relayd 必测项均完成 |
| **首次启动修复 + 跨网段管理路由 + 共享管理实机（现行，6.18）** | **镜像修复、离线校验 33/33 与实机在线修复/共享读写验证通过；冷启动持久化、eth0 物理访问 `.10.253`、新镜像刷机未实测** | `bake-apps.sh` 删 firstlogin 标记/钩子并设 root 密码 `123456`（可 `CCA80_ROOT_PASSWORD` 覆盖）、新增 `CCA80_MGMT_CIDR` 与 `cca80-mgmt-ip.sh/service`；实机经 COM4+SSH 修复 root 登录、删除 firstlogin、把 WiFi 写入 `20-br0-cca80.yaml`、持久化 `br0:1=192.168.10.253/24`，`relayd` active；修复 `relayd-pre` 跨网段默认路由强制 `src $MGMT_IP` 导致无回程及 guard 误重启；修复 helper `enableShareUnitIfNeeded` 慢板 `systemctl enable` 10s 超时回滚，实机验证 WebDAV（OPTIONS 200/PUT 201/GET 200）与 Windows SMB `net use` 读取成功并清理；新镜像 `.img` sha256 `f21494b8…`、`.img.gz` sha256 `01d224b2…`；`logs/verify-image-firstboot-v2.log` 33 pass/0 fail；冷启动与 eth0 有线访问待用户验证，**禁止自动 reboot** |

## 9. 复验方法

```powershell
# 固件升级 OTA 本地专项（当前 10/10；隔离 panel.exe + 临时 OTA 目录 + fake helper，真实无头 Chrome；不需要开发板）
$env:CCA80_BIN = "E:\work\cca80\panel\dist\cca80-panel.exe"
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-ota-smoke.mjs

# SSH 配置本地专项（当前 14/14；隔离 panel.exe + 有状态 fake SSH helper，真实无头 Chrome；覆盖 /ssh 状态/保存/公钥/密码/服务/390px/不支持状态）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-ssh-smoke.mjs

# 首启向导本地专项（9/9）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-setup-smoke.mjs

# 黑盒集成（当前 24/24，含 SSH 6 端点鉴权/校验/helper 参数/409 与 OTA 上传/flash/disarm/delete）
& "C:\Program Files\nodejs\node.exe" --test E:\work\cca80\panel\tests\intg-api.test.cjs

# 新镜像 SSH/去预置公钥离线校验（WSL root；只读挂载：无 /root/.ssh 与 authorized_keys、chroot helper ssh-status supported=true/authorized_keys=[]、镜像 panel/helper==dist、bind-mount 面板 drop-in 后 sshd -t 通过、.img.gz sha256==解压 .img）
wsl.exe -d Ubuntu-22.04 -u root -- bash /mnt/e/work/cca80/logs/verify-image-ssh.sh

# 新镜像 OTA 离线校验（WSL root；挂载镜像检查 uInitrd 含 OTA 脚本+gzip+sha256sum 并 qemu 实跑、helper ota-status supported=true、.img.gz sha256 与解压一致）
wsl.exe -d Ubuntu-22.04 -u root -- bash /mnt/e/work/cca80/logs/verify-image-ota.sh

# 首次刷写镜像到 eMMC（WSL root；停 panel/iot → remount ro → gzip 流式 dd 到自动识别的 eMMC 整盘 → 板端回读 md5 校验；完成后必须断电冷启动，禁止 reboot/poweroff）
wsl.exe -d Ubuntu-22.04 -u root -- env IMG=/mnt/e/work/cca80/armbian/CCA80_Armbian_27.02_trixie_linux-6.12.123_wifi_usb_bt.img SSH_KEY=/home/hxp/.ssh/id_ed25519 SSH_CONFIG=/home/hxp/.ssh/config bash /mnt/e/work/cca80/build/flash-final.sh

# 80 端口单入口 + /iot SSO/legacy 静态 404 专项（当前 48/48：未登录 /iot、/iot/、/iot/devices 302 /login?redirect=%2Fiot%2Fdevices；/iot/api/* 401 sso_required；旧 /iot/manifest.webmanifest|sw.js|styles.css|favicon.svg|js/app.js 匿名与已登录均 404 JSON not_found + no-store、不返回 HTML/不 302；已登录 /iot/devices 200 面板 SPA；/manifest.webmanifest 200 JSON name=firerouter；/iot/api/healthz、auth/me sso=true、SSE hello；Cookie-only 登出后 302/401；8080 无监听、8090 外部拒绝、MQTT 1883 可达、构建产物无 8080/8090 入口）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\accept-port80-live.mjs

# 直接重跑部署后的真机 API 验收（默认 http://192.168.1.253，默认账号未改；需 PowerShell 7；电台流用例需板端 127.0.0.1:18099 临时上游；核心已安装时不调用 proxy/start）
pwsh -NoProfile -ExecutionPolicy Bypass -File E:\work\cca80\panel\scripts\accept-live.ps1

# 音乐上传真机验收（默认 http://192.168.1.253；会创建临时曲目并写 docs/live-upload-result.json；如已改密码请先 $env:CCA80_PASS = "当前密码"）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\accept-upload-live.mjs

# 自建电台真机验收（默认 http://192.168.1.253；上传 3 首真实 MP3 → 歌单 → 电台 → 两路并发流/自动下一首/循环/历史/Chrome 自动续播与截图）
# 依赖 @breezystack/lamejs（默认 %TEMP%\cca80-lame\node_modules\@breezystack\lamejs\dist\lamejs.js，可用 CCA80_LAMEJS 覆盖）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\accept-station-live.mjs

# 浏览器无头验收（当前 42/42：面板 7 路由 + 内嵌 /iot 设备/规则/日志/设置/系统 5 视图与 SSE + 管理 IP 配置卡/额外 IP 新提示/旧“受保护不可填写”消失 + 移动端 + 登录/退出/门禁 + 匿名/已登录旧 IoT 静态 URL 404 JSON 与 /manifest.webmanifest 200 JSON + 蓝牙操作列（CDP mock 三态设备：配对/连接/断开/移除配对按钮、自动信任与 SSH 交互配对说明、390px 不溢出）；截图 docs/ui-dashboard.png、ui-login.png、ui-login-mobile.png、ui-network.png、ui-iot-devices.png、ui-iot-devices-mobile.png、ui-iot-rules.png、ui-iot-settings.png）
& "C:\Program Files\nodejs\node.exe" E:\work\cca80\panel\scripts\ui-smoke.mjs

# 管理 IP API 快速预检（登录后）：GET /api/network/overview 应返回 management_ip/management_cidr/extra_addresses；
# PUT /api/network/mgmt-ip {"cidr":"192.168.10.0/24"} 期望 400 invalid_argument；同值 200 unchanged；
# 真实切换务必在可回连窗口并确认 180s systemd timer 已 arm，最终确认/回滚恢复 192.168.1.253/24。
```

所有脚本默认访问 `http://192.168.1.253`（80 端口），可用 `CCA80_BASE` 或 `accept-live.ps1 -Base` 覆盖。电台流（旧公网电台反代）用例需要板端 `127.0.0.1:18099` 临时上游；若未启动，`accept-live.ps1` 的该用例会失败（不影响其余用例判断）。`accept-live.ps1` 的蓝牙断言已按 `available` 自适应；检测到已安装 `sing-box`/`xray` 时不会调用 `POST /api/proxy/start`。复验时如已修改默认密码，请通过参数或环境变量传入 `Pass` / `CCA80_PASS`。`accept-station-live.mjs` 与 `accept-upload-live.mjs` 上传的测试曲目不会自动删除，复验后需清理 `/var/lib/cca80-panel/music/` 下对应文件并刷新曲库；代理生成配置临时文件在 `/var/lib/cca80-panel/proxy/configs|runtime`，测试后一并清空。

板端复核命令：

```bash
systemctl status cca80-panel
journalctl -u cca80-panel -n 50 --no-pager
systemctl show cca80-panel -p MainPID,ActiveState,User,Group,SupplementaryGroups,AmbientCapabilities,CapabilityBoundingSet,MemoryCurrent
systemctl show cca80-iot -p MainPID,ActiveState,SupplementaryGroups
curl -s http://127.0.0.1/healthz
curl -sI http://127.0.0.1:8080/ | head -n 5     # 期望连接失败：curl: (7) Failed to connect ... Could not connect to server
curl -sI http://127.0.0.1/iot/ | head -n 5        # 未登录期望 302，Location: /login?redirect=%2Fiot%2Fdevices，Cache-Control: no-store
curl -s -D - http://127.0.0.1/iot/manifest.webmanifest | head -n 12   # 未登录期望 404 JSON not_found，Content-Type: application/json; charset=utf-8，Cache-Control: no-store，无 Location
curl -si http://127.0.0.1/iot/api/healthz | head -n 8   # 未登录期望 401 {"error":{"code":"sso_required","message":"请先登录 firerouter"}}
# 面板登录一次后带 Cookie 验证（示例；密码为当前面板密码）：
# curl -s -c /tmp/cca80_cj -H 'Content-Type: application/json' -d '{"username":"admin","password":"cca80-admin"}' http://127.0.0.1/api/auth/login >/dev/null
# for p in /iot/manifest.webmanifest /iot/sw.js /iot/js/app.js; do echo "== $p"; curl -s -D - -b /tmp/cca80_cj http://127.0.0.1$p | head -n 14; done   # 期望均 404 JSON not_found + no-store + 无 Location
# curl -s -o /dev/null -w '%{http_code} %{content_type}\n' -b /tmp/cca80_cj http://127.0.0.1/iot/devices      # 期望 200 text/html; charset=utf-8
# curl -s -b /tmp/cca80_cj http://127.0.0.1/manifest.webmanifest | head -c 200                              # 期望 200 application/manifest+json，name=firerouter
# curl -s -b /tmp/cca80_cj http://127.0.0.1/iot/api/healthz      # 期望 200 status=ok version=0.1.0
# curl -s -b /tmp/cca80_cj http://127.0.0.1/iot/api/auth/me      # 期望 200 sso=true sso_user=admin username=admin
# curl -sN --max-time 3 -b /tmp/cca80_cj http://127.0.0.1/iot/api/events/stream | head -n 2   # 期望 event: hello
# curl -s -o /dev/null -w '%{http_code}\n' -b /tmp/cca80_cj -X POST http://127.0.0.1/api/auth/logout   # 期望 200
# curl -sI -b /tmp/cca80_cj http://127.0.0.1/iot/ | head -n 5    # 旧 Cookie 期望再 302 /login?redirect=%2Fiot%2Fdevices
# curl -sI -b /tmp/cca80_cj http://127.0.0.1/iot/manifest.webmanifest | head -n 8   # 已登出仍期望 404 JSON not_found（不 302）
ss -lntp | grep -E ':(80|8080|8090|1883)\b'      # 期望仅 *:80、127.0.0.1:8090、*:1883；无 8080/1080/1081
stat -c '%U:%G %a %s %n' /etc/firerouter /etc/firerouter/sso.key   # 期望 root:root 755；root:firerouter-sso 640 65
getent group firerouter-sso                     # 期望含 cca80,cca80-iot
curl -sS --max-time 3 http://127.0.0.1:8090/iot/api/healthz   # 仅板端本机回环可达
/usr/local/bin/sing-box version && /usr/local/bin/xray version
ip -4 -br addr show dev br0
ip rule show | grep 168
systemctl is-active cca80-panel cca80-iot relayd.service cca80-relayd-guard.timer
```

工作站侧验证 8090 不对外（期望失败）：`curl -sS --max-time 3 http://192.168.1.253:8090/`（连接失败 / `ECONNREFUSED`）。

## 10. 部署与升级

- 重新构建并部署：`powershell -ExecutionPolicy Bypass -File E:\work\cca80\panel\scripts\deploy.ps1 -Version 1.0.0`；跳过重构建：`scripts\deploy.ps1 -SkipBuild`。
- 管理 IP 已改时：`$env:CCA80_HOST = "192.168.10.253"` 或 `scripts\deploy.ps1 -SkipBuild -TargetHost 192.168.10.253`；`deploy.sh`/`install-board.sh` 预检从 `10-mgmt-label.conf`（回退 `/etc/default/cca80-relayd`）读取当前管理 CIDR 并校验 `br0` 持有该 CIDR + relayd active。
- relayd 动态配置（`relayd.service`/`cca80-relayd-pre.sh`/`cca80-relayd-guard.sh` + `/etc/default/cca80-relayd`）需单独安装；`E:\work\cca80\relayd\deploy-relayd.sh` 仍含 `netplan apply` 会触碰 WiFi，管理 IP/relayd 更新不要直接运行它，按 6.10 的手工备份安装 + `daemon-reload` + 重启 relayd + 校验流程；该脚本已改为仅在缺失时初始化 `10-mgmt-label.conf`/env，不覆盖现有管理 IP。
- 安装脚本不重启板子、不修改 WiFi/netplan 配置（relayd 脚本除外，单独手工管理）；保留 `/var/lib/cca80-panel` 数据与 `/etc/cca80-panel/panel.env`（已有文件保留不覆盖，仅修正权限为 `root:cca80 0640`）；健康检查失败自动回退旧二进制、旧 unit 与旧 env。
- `/iot` SSO 权限：`install-board.sh` 幂等确保系统组 `firerouter-sso` 存在并包含 `cca80`、`/etc/firerouter` 为 `root:root 0755`；`/etc/firerouter/sso.key` 不存在时以 `umask 077; set -C`（noclobber）原子生成 64 位 hex，已存在（如 IoT 侧创建）则永不覆盖，统一 `root:firerouter-sso 0640`；只打印权限/格式结果，不打印密钥。`cca80-panel.service` 带 `SupplementaryGroups=firerouter-sso`。可用 `CCA80_IOT_SSO_KEY_FILE` 覆盖密钥路径（默认 `/etc/firerouter/sso.key`，单测用）。密钥不可用时 `/iot` fail-closed 503 `sso_unavailable`，不会降级透传。
- 端口说明：面板仅监听 `CCA80_ADDR` 默认 `0.0.0.0:80`；**不监听 8080、不保留旧 8080 跳转兼容，也没有 `CCA80_REDIRECT_ADDR` 配置**；80 端口 `/iot/api/*` 校验面板会话 + 注入 SSO 头后反向代理到本机回环 `http://127.0.0.1:8090`，`/iot` 页面路由返回内嵌 firerouterIoT 的面板 SPA，旧独立 IoT 静态 URL（`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js/*`）匿名/已登录均明确 404 JSON `not_found` + `no-store`（详见 6.9/6.11）；`cca80-iot` HTTP 仅绑定 `127.0.0.1:8090`（不对外；旧 8090 独立前端已移除，回环 API/SSE 保留），MQTT `1883` 独立；`cca80-iot` 不由本面板部署脚本修改/重启；代理核心 `/usr/local/bin/sing-box`、`/usr/local/bin/xray` 不由部署脚本修改。
- 升级注意：如修改了 admin 密码，保留 `data.json` 即保留密码哈希；`CCA80_ADMIN_PASSWORD` 仅在首次初始化时生效。
- **OTA 网页升级（新镜像）**：`build/build-image.ps1` 同时产出 `*.img`、`*.img.sha256`、`*.img.gz`（约 0.69GiB）与 `*.img.gz.sha256`。**先**把新镜像通过烧录/FEL 方式刷入 CC-A80（支持 OTA 的 initramfs 才能作为后续 Web 升级的起点），冷启动进入新系统后，在面板「系统设置 → 固件升级」上传 `.img.gz`，核对压缩包/镜像 sha256，输入 `UPGRADE` 确认，系统自动重启并在 initramfs 中把 gzip 流式写入 `/dev/mmcblk2` 后再次重启进入新系统。仅单分区（无 A/B），升级期间严禁断电；如写盘失败脚本会保留串口 shell 不自动重启；首次真实 OTA 前建议接串口并准备 FEL 兜底。旧镜像（不含 OTA initrd-ready 标记）页面会显示 `supported=false` 并禁用上传。

## 11. 后续建议

1. 首次登录后立即在顶部「修改密码」修改默认 `admin / cca80-admin`。
2. 代理核心已安装（`sing-box 1.14.11`、`Xray 26.12.22`）。后续需要实际代理时，在代理页导入订阅/添加节点并激活，生成配置后由用户手动启动；当前尚未配置任何节点，避免自动连接外部网络。
3. 蓝牙当前已恢复可用（`hci0 UP RUNNING`）；若后续再出现 `hci0 DOWN`，面板会如实显示不可用与原因（未做自动复位，避免干扰正在工作的链路）。
4. 真实 WiFi 切换与额外 IP 配置建议在可接受短暂断网、且能物理接触板子/串口的窗口进行首次验证；两阶段确认与 120s 自动回滚已就绪。
5. 若要从外网访问面板，建议前置 HTTPS 反向代理并限制来源；登录限速按 TCP 源 IP 计数，不信任 `X-Forwarded-For`。
6. 旧 8090 独立控制台已不再对外；IoT 团队正在收尾移除 8090 根路径独立前端，面板只依赖 `/iot/` 前缀与 `/iot/api/*`，不依赖 8090 根页面。
7. 单登录已打通（面板 80 `/iot` 会话门禁 + HMAC SSO 注入 + 前端整页跳转）；唯一已知遗留为 IoT `index.html` manifest `<link>` 缺 `crossorigin="use-credentials"` 导致的 Chrome manifest 解析告警（不计失败），建议 IoT 团队补该属性后复跑 `scripts/ui-smoke.mjs` 确认 `knownErrors` 清零；面板侧无需放宽 `/iot` 鉴权，不改 IoT 代码。
8. OTA 首次真机验证：先烧录/刷入本轮含 OTA initramfs 的新镜像并冷启动，确认面板「系统设置 → 固件升级」显示“支持”及 `/api/ota/status` 的 `supported:true`；再做一次真实网页升级（建议同版本 `.img.gz` 或下一版本），升级前接串口、确认串口/FEL 可恢复并全程不断电；因单分区无 A/B，升级期间断电会变砖，需在验收记录中按实结果更新 6.13 与豁免台账。