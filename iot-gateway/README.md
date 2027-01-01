# firerouterIoT 自研 IoT 网关（firerouter-iot）v0.1.0

CC-A80（Cubieboard4 / 全志 A80 / armhf / 2GB RAM / 8GB eMMC，Armbian trixie，内核 6.12.123-legacy-sunxi）上的**自研轻量 IoT 网关**（品牌名 `firerouterIoT`）：单个 Go 二进制（`linux/arm/v7`，`CGO_ENABLED=0`）内嵌 SQLite、独立 Web 控制台与 MQTT Broker，自带 MQTT/WiFi 与 BLE 适配器、规则/场景引擎、执行日志、遥测留存与 webhook/ntfy 通知。

本项目与 `E:\work\cca80\panel` 管理面板是两个独立项目（独立目录、服务、数据库、发布节奏）；网关不改动 panel、relayd、netplan/networkd 或管理 IP。

- **状态：已开发完成并于板端部署验收（2026-12-26 更新）**。当前板端版本 `0.1.0`（`build_time=2026-12-25T17:34:36Z`，sha256 `de8b2d70…848084bf`），**控制台唯一入口 `http://192.168.1.253/iot/`（面板 80 反代 → 回环 `127.0.0.1:8090`）；8090 仅本机回环上游且只挂载 `/iot/`，根路径 `/`、根级静态资源与根级 `/api/**` 一律 404 JSON（无独立控制台/登录页）**。**§15 面板代理 SSO 单登录（IoT 侧）已落地部署**：面板 80 注入 `X-FireRouter-User` + `X-FireRouter-Auth`（HMAC-SHA256，密钥 `/etc/firerouter/sso.key`），IoT 仅回环 + 常量时间校验通过即映射 `admin` 并返回 `me.sso=true`；前端启动先请求 `me`，已认证访问 `/iot/#/login` 直接落 `#/devices`、不再显示 IoT 登录页；**面板已把 IoT 页面整合进 firerouter 主 SPA（`/iot/` → `/iot/devices`）**，真实浏览器实测 `docs/evidence/browser-rebrand-check.txt` 10/10 PASS。**§16 品牌改名 `CC-A80 IoT` → `firerouterIoT`（默认值与运行期 `site_name`）+ manifest `<link>` 补 `crossorigin="use-credentials"` 已部署验收**；**§17 MQTT 业务流程代码走读与缺陷修复（重复入站、同 ClientID 接管竞态、账号即时生效、topics 校验、命令 topic 注入、状态空数组、锁反转死锁、解析健壮性等）已部署，板端真机 53/53 PASS**（详见 [docs/MQTT_CODE_WALKTHROUGH.md](docs/MQTT_CODE_WALKTHROUGH.md)）。最新真机验收见 [docs/ACCEPTANCE_REPORT.md](docs/ACCEPTANCE_REPORT.md)（§17 MQTT 走读，§16 manifest/改名，§15 为 SSO 单登录，§14 为移除 8090 根路径控制台，§13 为回环收敛，§12 为 `/iot/` 改造，§1–§11 为首版）。
- 立项书：[docs/PROJECT_CHARTER.md](docs/PROJECT_CHARTER.md)；接口契约：[docs/CONTRACT.md](docs/CONTRACT.md)；MQTT 设备契约：[docs/MQTT_CONTRACT.md](docs/MQTT_CONTRACT.md)；MQTT 走读与修复：[docs/MQTT_CODE_WALKTHROUGH.md](docs/MQTT_CODE_WALKTHROUGH.md)；BLE 板端诊断：[docs/evidence/ble-diagnosis.md](docs/evidence/ble-diagnosis.md)。

## 1. 立即访问

| 入口 | 地址 | 凭据 |
|---|---|---|
| Web 控制台（**唯一入口**，经面板 80） | **http://192.168.1.253/iot/** | **单登录目标态**：只登录 FireRouter 面板（`http://192.168.1.253/`）一次，`/iot/` 直接进入控制台（面板 80 注入 SSO 头，见 §1.2）。**面板侧 SSO 代理上线前**仍有 IoT 回退登录页（`admin` / `<IoT 管理员密码>`，部署时由 `FIREROUTER_IOT_ADMIN_PASSWORD` 注入；`must_change_password=false`） |
| 后台 HTTP（回环端口，不对外） | `127.0.0.1:8090`——**只挂载 `/iot/`**（控制台 + `/iot/api/**`；板端本机 `http://127.0.0.1:8090/iot/api/healthz` 200）；**根路径 `/`、根级静态资源与根级 `/api/**` 一律 404 JSON（不返回 HTML、无登录页）**；`http://192.168.1.253:8090` 从 LAN **连接被拒绝** | 仅面板 80 反代上游；不是外部入口，也没有独立控制台。SSO 头仅接受回环 RemoteAddr + HMAC 合法（`/etc/firerouter/sso.key`） |
| MQTT Broker | `192.168.1.253:1883`（TCP 明文，`0.0.0.0:1883` 对设备开放） | 无预置账号；在控制台「设置 → MQTT 账号」或 `POST /iot/api/mqtt/users` 创建（匿名一律拒绝） |
| 健康检查 | `GET http://192.168.1.253/iot/api/healthz`（外部）；板端 `GET http://127.0.0.1:8090/iot/api/healthz` | 公开，返回 `{"status":"ok","version":"0.1.0","commit":"nogit","build_time":"2026-12-25T17:34:36Z",...}` |
| 系统服务 | `systemctl status firerouter-iot`（板端） | 用户 `firerouter-iot`，附加组 `bluetooth firerouter-sso`，systemd enabled，`Restart=on-failure` |

- **修改密码**：控制台登录后改密页（`#/password`，**SSO 模式下隐藏/停用，后端 403 `sso_managed`**），或 `POST /api/auth/password {"old_password":"<旧>","new_password":"<新≥8位>"}`（Bearer 或 Cookie + `X-CSRF: 1`；仅非 SSO 的 IoT 会话/回环 fallback 可用）。
- **忘记密码重置**（板端 root）：
  ```bash
  systemctl stop firerouter-iot
  /opt/firerouter/iot/firerouter-iot -config /etc/firerouter/iot/config.json -reset-password '新密码'
  systemctl start firerouter-iot
  ```
  其它 CLI flag：`-init-admin`（初始化 admin）、`-check-config`（校验配置后退出）、`-version`。
- **首次全新部署的初始密码**：若首次启动时未设置 `FIREROUTER_IOT_ADMIN_PASSWORD`，则随机生成 16 位密码写入 `/var/lib/firerouter/iot/initial-admin-password.txt`（0600），并强制首次登录改密（`must_change_password=true`）。本板部署已用环境变量注入上表密码，`initial-admin-password.txt` 不会生成。

### 1.1 `/iot/` 唯一挂载点（80 端口统一入口）+ HTTP 仅回环绑定 + 无根路径控制台

IoT 控制台的**唯一入口**是 `http://192.168.1.253/iot/#/login`：管理面板（80）把 `/iot/*` **原样**反代到 `127.0.0.1:8090`（2026-12-25 已上线）。`firerouter-iot` 的 HTTP 只绑定**回环 `127.0.0.1:8090`**（`http_bind` 默认 `127.0.0.1`），所以 `http://192.168.1.253:8090/...`（以及 `192.168.1.45:8090`）从 LAN 连接被拒绝。**8090 上没有独立控制台**：网关只挂载 `/iot/`；根路径 `/`、根级静态资源与根级 `/api/**` 一律返回 **404 JSON**（不返回 HTML、不显示登录页）；根级 API 已统一收敛到 `/iot/api/**`。`ss -ltnp` 应为 `127.0.0.1:8090 firerouter-iot` 与 `*:1883 firerouter-iot`（MQTT 未改，仍对设备全接口开放）。

- **后端**（`internal/api`，`api.MountPrefix = "/iot"`；对外入口 `Server.Handler()`）：`GET /iot` → `301 /iot/`（保留 query）；`/iot/<rest>` 去掉前缀后交给内部路由表——`/iot/api/...` 是**唯一** API 路径（含 SSE `/iot/api/events/stream`）、`/iot/` 返回控制台 `index.html`、`/iot/styles.css` `/iot/js/app.js` `/iot/favicon.svg` `/iot/manifest.webmanifest` 返回静态资源、SPA fallback 相同（`/iot/devices` → `index.html`；`/iot/missing.js` → 404 JSON）。**非 `/iot/` 的一切路径**（`/`、`/index.html`、`/styles.css`、`/js/app.js`、`/favicon.svg`、`/devices`、`/api/healthz`、`/api/auth/login`、`/api/devices`、`/api/events/stream`、`/iotx`、`/iot-gateway/...`、`/iot2/` …）→ `404` + `Content-Type: application/json` + `X-Content-Type-Options: nosniff` + `Cache-Control: no-store`，body `{"error":{"code":"not_found","message":"资源不存在：控制台与接口仅挂载在 /iot/ 下（唯一入口 http://<board>/iot/）"}}`；不返回 HTML、不带 CSP、不显示登录页、不 `Set-Cookie`，任意 HTTP 方法一致。单测里的 handler 级用例走包内 `Server.subHandler()`（内部路由表根视图，不对外），`Server.Handler()` 才是 `cmd/firerouter-iot` 实际监听的入口。
- **前端**（`web/static`）：`js/api.js` 的 `apiBase()` 按 `location.pathname` 判断——等于 `/iot` 或以 `/iot/` 开头返回 `'/iot'`；`apiUrl(path)` 给 `/api/...` 加该前缀（`request()` 的 `fetch` 与 `app.js` 的 `EventSource` 都经 `apiUrl()`）；所有视图只经 `api.get/post/...` 调接口。正式运行时页面恒在 `/iot/` 下（`apiBase()` 恒为 `/iot`），其“非 `/iot/` 返回 `''`”分支只为离线单测/本地静态托管保留。静态资源/图标/manifest 全部相对路径（`./styles.css` `./js/app.js` `./favicon.svg` `./manifest.webmanifest`），SPA 为 hash 路由，`pathname` 始终是 `/iot/`。
- **绑定与配置迁移**：`internal/config` 默认值、`deploy/config.example.json` 均为 `"http_bind": "127.0.0.1"`（`http_port` 仍 `8090`，`mqtt_bind` 仍 `0.0.0.0`）。`deploy/install-board.sh` 升级遇到既有 `/etc/firerouter/iot/config.json` 中 `http_bind != 127.0.0.1` 时：先备份 `config.json.bak-<UTC时间>`（同权限），**只改写该字段**（其余字节不变：`mqtt_bind`/端口/BLE/数据库/密码/审计都不动），JSON 校验通过才替换并打印 `migrated http_bind ...`；启动后核对监听为 `127.0.0.1:8090` 与 `*:1883`，不符打 WARN。回环迁移已在 §13 轮由脚本完成（备份 `/etc/firerouter/iot/config.json.bak-20261225T120242Z`，本轮未改动 config）。本地开发/单测可在配置或 `FIREROUTER_IOT_HTTP_BIND` 里显式覆盖。
- **面板侧反代参考**（面板团队已按此在 80 端口实现，IoT 侧不改面板）：
  ```nginx
  location = /iot { return 301 /iot/; }            # 可选：后端自己也会 301
  location /iot/ {
      proxy_pass http://127.0.0.1:8090;            # 不带 URI，原样转发 /iot/...
      proxy_http_version 1.1;
      proxy_buffering off;                          # SSE 长连接
      proxy_read_timeout 1h;
      proxy_set_header Host $host;
      proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
  }
  ```
  SSE 响应已自带 `X-Accel-Buffering: no`；请求体上限需 ≥ 1m。`proxy_pass http://127.0.0.1:8090/;`（剥前缀）不推荐——上游收到的 `/api/...` 现在会 404。
- **验收口径**（2026-12-26 起适配「面板 80 整合 SPA + SSO 单登录」）：经 80 的 `/iot/` 已不是独立 IoT 控制台而是面板 SPA（`/iot/`→`/iot/devices`），**80 入口主验收由面板团队脚本 `panel/scripts/accept-port80-live.mjs` / `ui-smoke.mjs` 覆盖**（整合页面、登录跳转、浏览器行为等）。本仓库 `scripts/accept-live.ps1` 覆盖两层：① **IoT 后端**（板端回环 `127.0.0.1:8090`）：回环 SSO HMAC/CSRF/改密禁用（H 段）、根路径 404 JSON、`/iot/` 与 `/iot/api` 自测、静态资产自检（`api.js sso_required`、`app.js redirectToPanelLogin`、index manifest `crossorigin=use-credentials`）、MQTT 1883、BLE、监听绑定（`127.0.0.1:8090` / `*:1883`）、`config.json http_bind`、SSO 密钥/组/unit、外部 8090 拒连（A2/F/H 段）；② **经 80 的集成验证**：用**面板会话**（`POST /api/auth/login`，`-PanelUser`/`-PanelPass` 或环境变量 `PANEL_USER`/`PANEL_PASS`，缺省自动读取同级面板仓库 `scripts/ui-smoke.mjs` 的凭据，**密码从不打印**；cookie `firerouter_session=<token>`）断言未登录门禁（`/iot/`、`/iot/devices` → 302 `/login?redirect=%2Fiot%2Fdevices`；`/iot/api/*` → 401 `sso_required`）、登录后 `/iot/api/healthz` 200、`/iot/api/auth/me` 200 `sso:true`、`/iot/devices` 与 `/iot/#/login` 由面板 SPA 处理（非独立 IoT 页面）、SSE `/iot/api/events/stream` 有 `event: hello`；旧静态路径（`/iot/manifest.webmanifest`、`/iot/styles.css`、`/iot/js/app.js`）按面板约定为 404 JSON（面板团队 404 路由未部署时容忍面板 SPA fallback HTML，但绝不允许 IoT manifest JSON 或独立控制台 HTML）。**不再**检查独立 IoT HTML/静态资产或 80 侧 IoT 密码登录。其余经 80 的 IoT API 往返（设置、MQTT 设备/规则/webhook、BLE、重启持久化）全部改为携带面板会话 cookie；`B/C/D/E` 等写入/重启/BLE 扫描段仅在非只读模式运行，`-ReadOnly` 只跑 A/A2 回环探针/B GET/F/G/H 只读段落（不改数据、不重启服务），用于现场并发验收期间的安全回归。

### 1.2 面板代理 SSO 单登录（IoT 侧，2026-12-26 部署；完整契约见 CONTRACT §1.2）

只保留 FireRouter 面板登录：登录面板一次后 `/iot/` 直接进控制台，不再出现 IoT 登录页。后台 IoT API 仍 `127.0.0.1:8090` 不变。

- **共享密钥**：`/etc/firerouter/`（`root:root 0755`）+ `/etc/firerouter/sso.key`（`root:firerouter-sso 0640`，64 位随机 hex，65 字节含换行）；系统组 `firerouter-sso` 成员 `cca80`、`firerouter-iot`；`firerouter-iot.service` 加 `SupplementaryGroups=bluetooth firerouter-sso`。由 `deploy/setup-sso-key.sh` 幂等创建（`install-board.sh` 步骤 2b 调用，`deploy.ps1` 上传；`-SsoKeyFile`/`SSO_KEY_FILE` 可覆盖密钥路径做单测；`SSO_GROUP`/`SSO_USERS` 亦可覆盖）。**已存在的非空密钥逐字节复用、绝不覆盖**（重复部署 `KEY_SHA256` 不变）；缺失/空才生成；权限异常就地修正；只打印 `KEY_SHA256`，不打印密钥本体。网关侧读路径：`config.json` 的 `sso_key_file` 或环境变量 `FIREROUTER_IOT_SSO_KEY_FILE`，默认 `/etc/firerouter/sso.key`；文件 mtime/size 变化时热重载（轮换/删除无需重启）。启动日志：`msg="panel sso authenticator" key_file=/etc/firerouter/sso.key available=true`。
- **请求头（面板 80 反代注入，覆盖客户端同名头）**：`X-FireRouter-User: <username>`、`X-FireRouter-Auth: lowercase_hex(HMAC-SHA256(key, username))`（`key`=密钥文件去首尾空白后的字节，`username`=头值去空白的 UTF-8 字节）。IoT **仅当** RemoteAddr 为回环（`127.0.0.0/8`/`::1`）且 HMAC 常量时间比对通过才接受 SSO；有效 SSO **优先于**残留的旧 Bearer token / `firerouteriot_session` Cookie（旧 token 无效也不挡 SSO），映射为 IoT `admin`、不受 `must_change_password` 阻断；`/iot/api/auth/me` 返回 `{"username":"admin","must_change_password":false,"expires_at":0,"sso":true,"sso_user":"<面板用户>"}`。无 SSO/校验失败保持原 IoT 认证与 `401 unauthorized`；`/iot/api/auth/login` 等保留（板端回环 fallback/单测/面板未上线前的旧登录）。**写操作仍需 `X-CSRF: 1`**（SSO 不豁免）；SSO 下 `POST /iot/api/auth/password` → `403 sso_managed`，`POST /iot/api/auth/logout` → `{"ok":true,"sso":true}`（不删 IoT 会话）。
- **面板侧固定契约（面板团队实现）**：面板会话缺失/过期时——页面导航 `302 /login?redirect=/iot/`；API 请求 `401` JSON `error.code = sso_required`；面板同源 `POST /api/auth/logout`（裸 POST，无 `Authorization`/`X-CSRF`）注销面板会话；`/iot/api/*`（含 SSE）在会话有效时注入上述两个头并透传 `X-CSRF`。
- **前端无二次登录**（`web/static/js/api.js` `app.js` `views/auth.js`）：启动即使本地无 IoT token 也先 `GET /iot/api/auth/me`；200 直接进控制台，`#/login`、空 hash、`#/` 自动 `history.replaceState` 到 `#/devices`（**已登录访问 `/iot/#/login` 不再显示登录表单**）；401 且 `error.code` 为 `sso_required`/`auth-expired`（`/iot/` 下）→ 整页 `location.assign('/login?redirect=' + encodeURIComponent('/iot/'))`；401 `unauthorized`（回环 fallback/旧环境）→ 保留 IoT 登录页；SSO 模式（`me.sso=true`）退出 = 同源 `POST /api/auth/logout` 后整页 `/login`；SSO 模式隐藏/停用改密页（路由 + 视图 + 后端 `sso_managed` 三层）；SSO 下 SSE 用无 token 的 `EventSource('/iot/api/events/stream')`，断线 1.5s 后探 `me`，401 即走面板登录跳转（避免会话过期卡死/循环）。
- **验收**：`scripts/accept-live.ps1` **A 段**（未登录门禁 + 面板 `POST /api/auth/login` 会话 → `/iot/api/healthz` 200、`/iot/api/auth/me` 200 `sso:true`、`/iot/devices` 与 `/iot/#/login` 为面板 SPA、SSE `event: hello`、旧静态路径 404 JSON/非独立页面；主 80 入口验收由面板 `accept-port80-live.mjs`/`ui-smoke.mjs` 覆盖）与 **H 段**（板端 `stat`/组/unit/`runuser` 可读性 + 回环 HMAC 探针：正确→200 `sso:true`、伪造/错用户/缺头→401 `unauthorized`、SSO 写缺 `X-CSRF`→403 `csrf_failed`、带 `X-CSRF` 改密→403 `sso_managed`、SSO logout→200、前端 JS 含 `sso_required`/`redirectToPanelLogin`）；只读模式实跑 **48 PASS / 0 FAIL**（`docs/evidence/accept-live-20261226-104712.{log,json}`，`-ReadOnly`，无数据变更/无重启）。Go 单测见 `internal/api/sso_test.go`（HMAC 正确/错误/错用户/非回环/无密钥回退/SSO 优先于无效旧 token/CSRF/密钥热重载/`must_change_password` 不阻断）。

## 2. 功能范围

**鉴权与会话**：PBKDF2 管理员账号；Cookie `HttpOnly` 会话 + Bearer token（12h，持久化在 SQLite，重启服务后仍有效）；写操作 `X-CSRF: 1`；登录失败 5 次/IP 锁定 60s；`audit_logs` 审计。**面板代理 SSO（2026-12-26）**：回环 + HMAC-SHA256 头校验通过即映射 `admin`（优先于旧 token/Cookie，不受 `must_change_password` 阻断，`me.sso=true`），见 §1.2 与 CONTRACT §1.2。

**内置 MQTT Broker（mochi-mqtt v2.7.9，监听 1883）**：账号/角色/ACL（`admin`/`device`/`readonly`）；匿名、错密码、禁用账号均被拒；device 账号仅能读写 `cca80/<device_id>/#` 与 `cca80/<address>/#`，越权订阅返回 0x80、跨命名空间发布即断连；`$SYS/#` 仅 admin 可读。

**MQTT/WiFi 适配器**：三种设备风格 `cca80`（默认，自研 ESP32 规范）/ `tasmota` / `esphome`；入站遥测/状态/可用性/元数据/事件/命令结果规范化入库并推送 SSE；自动注册（未知 addr 首次上报 → 建 `Device`，可从 retained `meta` 合并 name/room/capabilities）；出站 `device_command`（`set`/`read`/单键命令）按 style 映射到对应主题；`iot-simdevice` 模拟设备用于验收。主题/载荷细节见 [docs/MQTT_CONTRACT.md](docs/MQTT_CONTRACT.md)。

**BLE 适配器（BlueZ D-Bus，CGO-free）**：真实控制器状态（hci0/BD address/powered）、扫描、发现的设备列表、GATT 枚举与读取（标准 Battery/温湿度/气压等特征解码为 readings）、BLE 设备导入与在线跟踪（周期扫描，超时离线）；控制器 DOWN 时提供受控 root helper 的软件恢复路径（rfkill unblock → hciconfig up → `systemctl restart bluetooth` → serdev 重绑，**绝不 reboot、不动网络**），带冷却。Fake 后端（`ble.fake=true`）供本地测试。详见 [docs/evidence/ble-diagnosis.md](docs/evidence/ble-diagnosis.md)。

**规则/场景引擎**：四种触发器 `threshold`（`>` `>=` `<` `<=` `==` `!=`，支持 `for_sec` 持续、`hysteresis` 滞回）、`state`（`online`/`offline` 或属性值，边沿触发）、`event`（设备事件）、`schedule`（`every_sec` 或每天 `at:"HH:MM"` + `days`）；动作按序执行 `device_command`（字符串参数支持 `{{value}}` `{{key}}` `{{device_id}}` `{{device.name}}` 模板）、`notify`（`title`/`message` 支持 `{{device.name}}` `{{device_id}}` `{{key}}` `{{value}}` `{{rule.name}}` `{{time}}`）、`delay`（1..300s）；`cooldown_sec` 冷却与并发防重入（冷却跳过不落日志）；每次执行写 `rule_logs`（`success`/`partial`/`failed`/`skipped` + 每步明细 + `duration_ms`）；支持手动 `POST /api/rules/{id}/run`（不回写 `last_triggered_at`）。

**通知**：`webhook`（`POST <webhook_url>`，JSON `{"title","message","source":"firerouter-iot","rule_id","ts"}`）与 `ntfy`（**JSON 发布模式**：`POST <ntfy_url>`，body `{"topic","title","message","tags":["iot"]}`，有 token 时带 `Authorization: Bearer`；比契约里的 header 模式更安全地承载中文标题）；超时 `timeout_sec`（默认 8s）；支持 `POST /api/notify/test` 测试发送。

**遥测留存与系统**：遥测 1.5s 批量事务写 SQLite（WAL，`synchronous=NORMAL`），按天/行数/DB 大小上限定时清理；`/api/devices/{id}/telemetry` 按 key/时间范围/limit 查询历史；系统状态（RSS/RSS peak/heap/goroutines/内存/负载/内核温度/磁盘/数据目录大小/counts/各服务 active 状态/MQTT/BLE 摘要）；SSE 实时事件流（`telemetry` `device_state` `device_availability` `device_event` `device_changed` `rule_triggered` `rule_log` `mqtt_client` `ble_status`）。

**Web 控制台（内嵌静态资源，无外链、无内联 script，CSP 严格）**：hash 路由 `#/login` `#/password` `#/devices` `#/devices/<id>` `#/rules` `#/rules/new` `#/rules/<id>` `#/logs` `#/settings` `#/system`；深色 teal 风格；移动端可用；`EventSource` 实时更新；所有静态文件由 Go `embed` 内嵌（`web/static/**`，约 2100 行 JS）；**同时支持 `/iot/` 前缀挂载**（见 §1.1：控制台与接口**只在 `/iot/` 下提供**，`/iot/` 下请求自动带前缀；根路径 `/`、根级静态与根级 `/api/**` 已移除，一律 404 JSON）。

**设置**：`PUT /api/settings` 深合并 patch + 校验（`mqtt.port` 1024..65535、`timeout_sec` 1..60、retention 范围、BLE 范围、`online_timeout_sec >= scan_interval_sec` 等，非法返回 400 `invalid_settings`）；`ntfy_token` 传 `"__keep__"` 保持不变；MQTT 端口/绑定/启停变更热重启 broker（失败 409 `mqtt_bind_failed`）；BLE 参数变更热更新（`ApplySettings`）。

## 3. 架构

```
                    ┌──────────────────────── firerouter-iot (单进程) ─────────────────────────┐
 浏览器 ──HTTP/SSE──►│ internal/api  (REST + 静态控制台 + SSE + CSP)                       │
                    │      │                                                              │
 ESP32/模拟器 ─MQTT─►│ internal/mqttbroker (mochi broker: 认证/ACL/hook, 入站解析)         │
                    │      │ adapter.Inbound → internal/registry (设备状态/事件/遥测) ◄── bus │
 BLE 控制器 ─D-Bus──►│ internal/ble (BlueZ D-Bus 后端 / fake / helper 恢复)  ──► registry │
                    │      │                                                              │
                    │ internal/rules (触发/动作/日志) ──► internal/notify (webhook/ntfy)   │
                    │      │                                                              │
                    │ internal/store (SQLite: users/sessions/devices/telemetry/events/     │
                    │   rules/rule_logs/mqtt_users/audit_logs/kv, WAL, 保留清理)          │
                    │ internal/sysinfo (内存/磁盘/温度/服务状态)                           │
                    └──────────────────────────────────────────────────────────────────────┘
```

### 仓库结构（`E:\work\cca80\iot-gateway`，module `firerouter-iot`，Go 1.27.1）

| 路径 | 内容 |
|---|---|
| `cmd/firerouter-iot/` | 主程序：`main.go`（flags、装配、优雅退出）+ `settings.go`（SettingsManager 深合并/校验/热更新） |
| `cmd/iot-simdevice/` | 模拟 ESP32 设备（paho；`cca80/tasmota/esphome` 三种 style，支持 `-once`/`-interval/-count`） |
| `cmd/bleprobe/` | 独立 BLE 诊断 CLI（`-status/-recover/-scan -sec 8/-read <mac>`） |
| `cmd/accept-mqtt/` | 验收探针（`-mode check|watch|pub`：匿名拒/错密码拒/ACL/自有收发） |
| `internal/api/` | REST 处理器、中间件（鉴权/CSRF/限速/CSP）、**面板 SSO 认证（`sso.go`：密钥热加载/回环判定/HMAC 常量时间校验）**、SSE hub、静态嵌入服务 |
| `internal/registry/` | 设备注册表、状态缓存、遥测入库缓冲、自动注册、`DeviceController` 适配 |
| `internal/mqttbroker/` | mochi broker 封装（hook：认证/ACL/发布/断开）、入站解析（3 style）、出站命令映射、`Reconfigure` |
| `internal/ble/` | BlueZ D-Bus 后端、fake 后端、解码、扫描/跟踪、恢复与冷却、`ApplySettings`（单测覆盖率 72.1%） |
| `internal/rules/` | 规则引擎、校验、调度、执行器（覆盖率 84.2%） |
| `internal/notify/` | webhook/ntfy 发送与测试（覆盖率 95.5%） |
| `internal/store/` | SQLite 存取（modernc.org/sqlite，纯 Go）、迁移、保留清理、权限 0600 |
| `internal/model` `bus` `adapter` `config` `buildinfo` `sysinfo` | 数据模型、事件总线、适配器接口、配置、构建信息、系统信息 |
| `web/static/` + `web/embed.go` | 内嵌控制台：`index.html` `styles.css` `favicon.svg` `manifest.webmanifest` `js/{api,store,ui,app}.js` `js/views/{auth,devices,rules,logs,settings,system}.js` |
| `deploy/` | `firerouter-iot.service`、`firerouter-iot.sudoers`、`config.example.json`、`install-board.sh`、**`setup-sso-key.sh`（SSO 密钥/组/目录幂等创建）**、`firerouter-iot-helper` |
| `scripts/` | `build.ps1`、`deploy.ps1`、`accept-live.ps1`、`ble-diag.ps1`、`ble-probe.sh` |
| `docs/` | `CONTRACT.md`、`MQTT_CONTRACT.md`、`MQTT_CODE_WALKTHROUGH.md`、`PROJECT_CHARTER.md`、`ACCEPTANCE_REPORT.md`、`evidence/` |
| `dist/` | 构建产物：`firerouter-iot`（linux/arm/v7，13,893,792 字节，sha256 `de8b2d70…848084bf`）、`bleprobe-arm`、`iot-simdevice.exe`、`accept-mqtt.exe` |

## 4. 板端部署布局

| 项 | 路径 / 值 |
|---|---|
| 二进制 | `/opt/firerouter/iot/firerouter-iot`（armhf 静态，无 libc 依赖） |
| systemd 单元 | `/etc/systemd/system/firerouter-iot.service`（enabled）：`User=firerouter-iot`，`SupplementaryGroups=bluetooth firerouter-sso`，`NoNewPrivileges=false`（允许 `sudo -n helper`），`PrivateTmp`，`ProtectHome`，`ProtectSystem=full`（`/etc` 只读，读 `sso.key` 不受影响），`ReadWritePaths=/var/lib/firerouter/iot /var/log`，`Restart=on-failure`，`After/Wants=bluetooth.service` |
| 引导配置 | `/etc/firerouter/iot/config.json`（0640 root:firerouter-iot）——见 `deploy/config.example.json` |
| 数据目录 | `/var/lib/firerouter/iot/`（0750 firerouter-iot）：`iot.db` / `-wal` / `-shm`（0600） |
| root helper | `/usr/local/libexec/firerouter-iot-helper`（0755，POSIX sh）：`ble-status [hci]`（只读）、`ble-recover [hci]`；输出 `STEP|<name>|OK|FAIL|<detail>` 并写 `/var/log/firerouter-iot-helper.log`；只做 rfkill unblock(按 `type=bluetooth` 匹配，不碰 wlan) / hciconfig up / `systemctl restart bluetooth` / `serial0-0` 从 `hci_uart_bcm` 重绑；**无 reboot/poweroff、无网络操作** |
| sudoers | `/etc/sudoers.d/firerouter-iot`（0440）：`firerouter-iot ALL=(root) NOPASSWD: /usr/local/libexec/firerouter-iot-helper`（`Defaults:firerouter-iot !requiretty`）；helper 内部先校验子命令白名单，其余退出码 2 |
| 用户 | `firerouter-iot`（system，nologin，组 `firerouter-iot` + `bluetooth` + `firerouter-sso`） |
| SSO 共享密钥 | `/etc/firerouter/`（`root:root 0755`）、`/etc/firerouter/sso.key`（`root:firerouter-sso 0640`，64 hex，sha256 不打印密钥本体）；组 `firerouter-sso` 成员 `cca80`、`firerouter-iot`（见 §1.2） |
| 端口 | **`127.0.0.1:8090`**（HTTP，**仅回环**，不对外；**只挂载 `/iot/`**：控制台 + `/iot/api/**`；根路径 `/`、根级静态资源、根级 `/api/**` 一律 404 JSON）、**`*:1883`**（MQTT 全接口，供设备）；对外只经管理面板 80：`/` 面板、`/iot/*` 反代到 `127.0.0.1:8090` |
| 运行期配置 | 首次启动以 `config.json` 的 MQTT/BLE 参数 seed 运行期设置入库，此后以 SQLite 为准（`site_name="firerouterIoT"`，`notify` 默认关闭，`auto_register=true`，`scan_duration_sec=8`，`periodic_scan=true`，`scan_interval_sec=60`，`online_timeout_sec=90`，`recover_cooldown_sec=30`） |

`config.json` 字段（`deploy/config.example.json`）：`http_bind`（默认 **`127.0.0.1`**，仅回环） `http_port`（`8090`） `data_dir` `log_level` `mqtt_bind`（`0.0.0.0`） `mqtt_port`（`1883`） `sso_key_file`（默认 `/etc/firerouter/sso.key`，可缺省） `ble.{enabled,hci,helper_path,sudo_path,scan_duration_sec,periodic_scan,scan_interval_sec,online_timeout_sec,fake,recover_cooldown_sec}`。环境变量覆盖：`FIREROUTER_IOT_CONFIG` `HTTP_BIND` `HTTP_PORT` `DATA_DIR` `DB_PATH` `MQTT_BIND` `MQTT_PORT` `BLE_ENABLED` `BLE_FAKE` `BLE_HELPER` `BLE_HCI` `LOG_LEVEL` `ADMIN_PASSWORD` `SSO_KEY_FILE`（`FIREROUTER_IOT_SSO_KEY_FILE`）。升级既有板端 `config.json` 的 `http_bind` 迁移由 `deploy/install-board.sh` 自动完成（备份 + 只改该字段，见 §1.1）；SSO 密钥/组由同脚本步骤 2b 幂等确保（不写 `config.json`，缺省路径即可）。

> MQTT 实际监听行为：mochi 的 TCP listener 绑定全接口（日志显示 `address=[::]:1883`），`mqtt.bind` 仅作记录，不能用于限制只监听某网卡；如需网络层限制请用防火墙。

## 5. 常用命令（Windows 工作站 PowerShell）

```powershell
Set-Location E:\work\cca80\iot-gateway

# 构建（node --check 校验前端 JS → go vet → 逐包 go test → linux/arm/v7 交叉编译 + 工具）
.\scripts\build.ps1 -Version 0.1.0            # 产物在 .\dist\

# 部署到板（经 WSL Ubuntu-22.04 的 ssh/scp：把 dist 传到 /tmp/firerouter-iot-deploy 并执行 install-board.sh）
.\scripts\deploy.ps1 -AdminPassword '<IoT 管理员密码>'     # 首次部署（写入 admin 初始密码）
.\scripts\deploy.ps1 -SkipBuild -AdminPassword ''       # 日常升级（保留现有 admin 密码与 DB）

# 真机验收（当前架构：面板 80 整合 SPA + SSO 单登录；80 入口主验收见面板 scripts/accept-port80-live.mjs、ui-smoke.mjs）
# 本脚本：A 段=未登录门禁(302 /login?redirect=%2Fiot%2Fdevices、401 sso_required)+面板登录会话验证 80 集成(/iot/api/healthz、/iot/api/auth/me sso:true、/iot/devices 与 /iot/#/login 为面板 SPA、SSE hello、旧静态路径 404 JSON/非独立页面)
#        A2=重定向+面板会话写入(创建/删除设备)+板端回环根 404 JSON(SSO 头探针)+8090 仅回环；B 设置；C MQTT ACL/设备/规则/通知；D BLE 扫描+GATT；E firerouter-iot 重启持久化；F 板端健康/监听；G 面板 `/`+面板 SPA+外部 8090 关闭；H 回环 SSO 密钥/组/unit/HMAC/CSRF/改密禁用/静态自检
.\scripts\accept-live.ps1 -PanelUser admin -PanelPass '<面板密码>'   # 或环境变量 PANEL_USER/PANEL_PASS；缺省自动读取同级 panel/scripts/ui-smoke.mjs 凭据（密码不打印）
.\scripts\accept-live.ps1 -ReadOnly                                   # 只读回归：A/A2 回环探针/B GET/F/G/H，不建删数据、不重启服务、不扫描 BLE
                                                                      # 结果写入 docs\evidence\accept-live-<ts>.json/.log（历史 evidence 日志不改写）

# 单测（Windows 上不要一次 go test ./...，按包循环）
go vet ./...
foreach ($p in 'config','store','registry','api','rules','notify','mqttbroker','ble') { go test -count=1 -cover "./internal/$p/..." }

# BLE 诊断（板端，只读/恢复）
.\scripts\ble-diag.ps1 -Mode status          # 只读快照
.\scripts\ble-diag.ps1 -Mode recover         # 软件恢复（不重启板子）

# 手动发模拟设备数据（在 Windows 上运行，主题/参数详见 docs/MQTT_CONTRACT.md）
.\dist\iot-simdevice.exe -broker 192.168.1.253:1883 -user dev-<addr> -pass <pw> -id <addr> -style cca80 -interval 3s -temp 24.5
.\dist\accept-mqtt.exe -mode check -broker 192.168.1.253:1883 -user dev-<addr> -pass <pw> -id <addr> -addr <addr>
```

板端常用（root SSH 必须经 WSL，因为 Windows 侧无直连路由）：

```powershell
wsl -d Ubuntu-22.04 -- bash -lc "ssh -i ~/.ssh/id_ed25519 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 root@192.168.1.253 'systemctl status firerouter-iot --no-pager; journalctl -u firerouter-iot -n 50 --no-pager'"
```

| 板端操作 | 命令 |
|---|---|
| 查看日志 | `journalctl -u firerouter-iot -n 100 --no-pager` / `-f` |
| 重启网关服务（非板子） | `systemctl restart firerouter-iot` |
| 重新部署 | 在 Windows 上 `.\scripts\deploy.ps1 -SkipBuild -AdminPassword ''`（只重启 `firerouter-iot.service`） |
| helper 日志 | `tail -n 50 /var/log/firerouter-iot-helper.log` |

## 6. 数据与接口速查

- HTTP API（对外唯一前缀 **`/iot/api/...`**，根级 `/api/...` 已取消、返回 404 JSON）：`/iot/api/healthz`、`/iot/api/auth/{login,logout,me,password}`、`/iot/api/system/status`、`/iot/api/audit`、`/iot/api/devices[/{id}[/command|/telemetry|/events]]`、`/iot/api/rooms`、`/iot/api/rules[/{id}[/run|/logs]]`、`/iot/api/rule-logs`、`/iot/api/mqtt/{status,users}`、`/iot/api/ble/{status,recover,scan,scan/stop,devices,devices/{mac}/read,import}`、`/iot/api/settings`、`/iot/api/notify/test`、`/iot/api/events/stream`（`docs/CONTRACT.md` §3 表格中写作 `/api/...` 是去掉 `/iot` 前缀后的内部路由写法）。字段/状态码/错误码以 [docs/CONTRACT.md](docs/CONTRACT.md) 为准。
- 错误统一：`{"error":{"code":"<snake_code>","message":"<中文说明>","details":{...}}}`；设备不可用映射 409 `ble_unavailable`/`mqtt_unavailable`，恢复冷却 429 `recover_rate_limited`，不支持命令 400 `unsupported_command`。
- SQLite 表：`users` `sessions` `devices` `telemetry` `events` `rules` `rule_logs` `mqtt_users` `audit_logs` `kv`。
- 验收后网关处于干净状态：无验收残留规则/MQTT 账号/测试设备，`notify` 已关闭；设备表 102 台全部为周期扫描自动注册的环境 BLE 设备（`protocol=ble`、`source=auto`，可随时在控制台删除；`non_ble=0`）；`site_name` 保留 `firerouterIoT`；`rule_logs`/`audit_logs`/`sessions` 按设计累积（未直接改库）；`rules=0`、`mqtt_users=0`、`telemetry=0`（2026-12-26 00:35Z 快照）。

## 7. 约束与不得触碰项

- **禁止重启/断电板子**（本任务内）；重启网关用 `systemctl restart firerouter-iot`，不是 `reboot`。
- 不改动 panel（`firerouter-panel.service`、面板端口 80/原 8080、`E:\work\cca80\panel`）、`relayd`、`/etc/netplan`、`/etc/systemd/network`、`br0 192.168.1.253`、`wlan0 192.168.1.45`、WiFi/AP6330 配置。面板 80 的 `/iot/` 反代由面板团队维护（2026-12-25 已上线），IoT 侧不改面板配置。
- 对外暴露面收敛：HTTP 只监听回环 `127.0.0.1:8090`（默认 `http_bind=127.0.0.1`），**不得**改回 `0.0.0.0`；MQTT 保持 `0.0.0.0:1883`（设备接入需要）。升级脚本会自动把既有配置的 `http_bind` 迁移为 `127.0.0.1`。
- **8090 无独立控制台**：服务端只在 `/iot/` 下挂载控制台与 `/iot/api/**`，根路径 `/`、根级静态资源与根级 `/api/**` 一律 404 JSON；**不得**恢复根路径控制台/根级 API 映射（见 CONTRACT §1.1）。面板 80 的 `/iot/` 反代由面板团队维护，IoT 侧不改面板配置；面板侧脚本中旧的“8090 外部可达”断言由面板团队同步更新。
- BLE 恢复 helper 只做软件级恢复，不含任何 reboot/poweroff/网络命令；**不改 rfkill 的 wlan 节点**（按 `type=bluetooth` 匹配到 `rfkill2`）。
- **面板代理 SSO 单登录（IoT 侧已部署，2026-12-26）**：IoT 后端只信任来自回环 `127.0.0.1` 且 `X-FireRouter-User` + `X-FireRouter-Auth=lowercase_hex(HMAC-SHA256(key,username))` 常量时间校验通过的请求（优先于旧 Bearer/Cookie，映射 `admin`，不受 `must_change_password` 阻断，写操作仍需 `X-CSRF`）。共享密钥 `/etc/firerouter/sso.key`（`root:firerouter-sso 0640`，64 hex + 换行；**勿打印/勿提交密钥本体**），系统组 `firerouter-sso` 含 `cca80`、`firerouter-iot`，unit `SupplementaryGroups=bluetooth firerouter-sso`；由 `deploy/setup-sso-key.sh` 幂等生成/复用（可用 `SSO_KEY_FILE`/`SSO_GROUP`/`SSO_USERS` 覆盖，`deploy.ps1 -SsoKeyFile` 透传），配置项 `sso_key_file`（默认 `/etc/firerouter/sso.key`，env `FIREROUTER_IOT_SSO_KEY_FILE`）。`X-FireRouter-*` 头的注入/剥离、面板登录页与登出由面板团队维护，IoT 侧不改面板；详见 CONTRACT §1.2。
- 离线可用：控制台不引用任何外部 CDN/字体/脚本；不依赖云平台与 Home Assistant/Node-RED 等外部核心。
- 内存/磁盘：实测网关 RSS 约 15–18 MB（目标 ≤30MB 基础 / ≤50MB 硬指标），数据目录 <1MB，eMMC 占用 20%。

## 8. 已知限制与未覆盖项

完整台账（含豁免理由与证据）见 [docs/ACCEPTANCE_REPORT.md](docs/ACCEPTANCE_REPORT.md) 第 9 节。摘要：

- `go test -race` 未运行（Windows 构建机无 gcc/cgo）；并发正确性靠类型化原子字段 + 板端 ARM 真机验收保证。
- MQTT 仅 TCP 明文，未实现 MQTT 5 特性、TLS、WebSocket；`Discover()` 返回空（MQTT 未知设备靠自动注册发现）。
- 通知仅真机验证 webhook；ntfy 仅单测（httptest）验证 JSON 模式。
- 规则仅 `threshold` 真机验证；`state`/`event`/`schedule`、`for_sec`/滞回仅单测覆盖。
- BLE 真机验证了控制器状态、扫描、设备发现、GATT 枚举/读取（UAF028 的 GAP 名称）；标准传感器读数（电量/温湿度/气压）仅 fake 后端 + 单测覆盖；板端周围暂无标准 BLE 传感器样例。
- BLE 启动期固件补丁失败的硬件根因（UART 波特率/时序/电源 dummy regulator）未排查；按约束未冷重启板子验证。冷重启后若 hci0 再次异常，可在控制台「BLE 恢复」或 helper 做软件恢复（诊断阶段已实测 `rfkill unblock` + `hciconfig up` 成功）。
- 控制台浏览器验证：已用 Playwright + Chromium headless 经**唯一入口** `http://192.168.1.253/iot/#/login` 实测登录页、登录、设备页、SSE、系统页、退出登录，并验证旧入口 `http://192.168.1.253:8090/` 从 LAN `ERR_CONNECTION_REFUSED`、面板 `http://192.168.1.253/` 仍显示面板自身（`CC-A80 面板`）——17/17 PASS（`docs/evidence/browser-iot80-check.txt` + `screenshots/iot80-*.png`）。**未**用浏览器直接访问板端回环 `127.0.0.1:8090/`（工作站无法直连板端回环）：根路径 `/` 等 404 JSON（非 HTML、无登录页）由板端 curl 探针实测（验收 A2 段 11 条路径 + F 段，`docs/evidence/board-iot-root-removed-snapshot.txt`）。**未**点击表单类交互（设备/规则编辑、设置保存、BLE 扫描/恢复按钮）与移动端布局，建议人工过一遍；离线环境验证方式还包括全部 13 个静态资源 200、CSP 头、无外链/内联脚本、SPA fallback、每个 JS `node --check`。
- 对外暴露面：HTTP 仅回环 `127.0.0.1:8090`（`http_bind` 默认 `127.0.0.1`），且**只挂载 `/iot/`**——根路径 `/`、根级静态资源与根级 `/api/**` 一律 404 JSON（不返回 HTML、无登录页）；外部只能走 `http://192.168.1.253/iot/`；`http://192.168.1.253:8090` 与 `192.168.1.45:8090` 均连接被拒绝。MQTT `0.0.0.0:1883` 按设计保持对设备开放（仅 TCP 明文，无 TLS）。
- 控制台尚缺部分 UX 润色：BLE「导入为设备」成功后不自动跳转到设备页；设备全部高级 `config` 字段以 JSON 文本区编辑。
- **面板代理 SSO 端到端待复测**（2026-12-26）：IoT 侧已完成并通过板端回环 SSO 头实测（合法 HMAC → `me` 200 `"sso":true`、伪造/错用户/缺头 401、写需 `X-CSRF`、`password` 403 `sso_managed`、`logout` 返回 `{"ok":true,"sso":true}`、旧回环登录 fallback 仍可用）与未登录浏览器实测（`/iot/`、`/iot/#/login`、`/iot/#/devices` 经面板 SSO 代理落到 `http://192.168.1.253/login?redirect=%2Fiot%2F`，不再出现 IoT 登录页；`/iot/api/*` 无会话 401 JSON `sso_required`；`docs/evidence/browser-sso-check.txt` 7/7 PASS）。**未验证**（需面板账号会话）：面板登录后 `/iot/` 直进控制台、`#/login` 自动跳 `#/devices`、SSO 下 SSE、写操作经面板透传 `X-CSRF`、IoT 内退出调同源 `POST /api/auth/logout` 后整页 `/login`、改密页隐藏与 `must_change_password` 不阻断、面板从外部剥离伪造 `X-FireRouter-*` 头。因面板侧 SSO 代理已于 2026-12-25T16:34Z 上线，早期 `scripts/accept-live.ps1` 的 A/C 等经 `:80/iot/` 的 IoT 密码登录断言已不适用；**2026-12-26 已适配新架构（见 §18 / 本文件 §1.1「验收口径」）**：A 段改为面板 `POST /api/auth/login` 会话验证 80 集成，主 80 入口验收由面板 `accept-port80-live.mjs`/`ui-smoke.mjs` 覆盖，脚本支持 `-ReadOnly` 只读回归（实测 48/0），§15 历史 evidence 日志原样保留不改写。
- `bleprobe-arm`/`iot-simdevice.exe`/`accept-mqtt.exe` 是开发/验收工具，不随服务运行。
- `.scratch/` 为开发期草稿与本地冒烟数据（`devdata`，进程已停），非交付内容，可删除。

## 9. 文档索引

| 文档 | 说明 |
|---|---|
| [docs/PROJECT_CHARTER.md](docs/PROJECT_CHARTER.md) | 立项书（需求、范围、非目标、约束） |
| [docs/CONTRACT.md](docs/CONTRACT.md) | HTTP API / 鉴权 / SSE / Go 包接口 / 存储契约（唯一接口事实来源） |
| [docs/MQTT_CONTRACT.md](docs/MQTT_CONTRACT.md) | MQTT 主题、载荷、ACL、三种设备风格、模拟设备用法 |
| [docs/MQTT_CODE_WALKTHROUGH.md](docs/MQTT_CODE_WALKTHROUGH.md) | **§17 MQTT 全链路代码走读与缺陷修复**：组件/数据流图、11 个业务阶段逐步走读（文件:函数）、10 项缺陷（严重级别/现象/根因/修复前逻辑/修复/测试）、未修遗留风险、单测与板端实测证据 |
| [docs/ACCEPTANCE_REPORT.md](docs/ACCEPTANCE_REPORT.md) | 验收报告：单测、真机验收（首版 62 项 → §12 `/iot/` 88 项 → §13 回环收敛 87 项 → §14 移除 8090 根路径控制台 89 项 → §15 面板代理 SSO 单登录 96 项脚本 94/2 + 回环 SSO 头实测 + 浏览器 7/7 → **§16 manifest 凭据修复 + `firerouterIoT` 改名（浏览器 10/10）→ §17 MQTT 走读修复（真机 53/53）→ **§18 `accept-live.ps1` 适配面板 SSO 整合架构（`-ReadOnly` 只读实跑 48/0）**）、板端健康与资源、问题与修复记录、未覆盖/豁免台账、遗留风险 |
| [docs/evidence/ble-diagnosis.md](docs/evidence/ble-diagnosis.md) | BLE hci0 DOWN 的板端排查与恢复证据（dmesg、rfkill、D-Bus、实测扫描/GATT） |
| [docs/evidence/board-iot-sso-snapshot.txt](docs/evidence/board-iot-sso-snapshot.txt) | **§15 SSO 轮板端快照**（二进制 sha256 `535426dd…361d78d`、`/etc/firerouter/sso.key` 权限/哈希、`firerouter-sso` 组、unit、进程组、回环 SSO HMAC 正反探针、写守卫、logout、回环 fallback、根路径 404、面板 80 SSO 代理行为、DB 计数） |
| [docs/evidence/browser-sso-check.txt](docs/evidence/browser-sso-check.txt) + `screenshots/sso-panel-login.png` | **§15 真实浏览器（Chromium headless）未登录入口检查 7/7 PASS**：`:8090` 从 LAN 拒连；`/iot/`、`/iot/#/login`、`/iot/#/devices` → 面板 `/login?redirect=%2Fiot%2F`（非 IoT 登录页）；浏览器内 `/iot/api/auth/me`、`/iot/api/devices` → 401 JSON `sso_required`；面板登录页有 password 表单 |
| [docs/evidence/accept-live-20261226-003154.log](docs/evidence/accept-live-20261226-003154.log) / `.json` | §15 轮 `accept-live.ps1`（96 项）**94 PASS / 2 FAIL**：H 段 SSO 7/7 PASS；2 FAIL = BLE GATT 瞬态 + 面板标题改名（G 谓词已放宽）。第二轮 `accept-live-20261226-003405` 因面板 SSO 代理中途上线在 C 段中止，归档 `history/` |
| [docs/evidence/accept-live-20261225-211636.log](docs/evidence/accept-live-20261225-211636.log) / `.json` | §14 轮真机验收 89/0（当时经面板 80 `/iot/` 的 IoT 密码登录流程；面板 SSO 代理上线后该流程已不适用，保留为历史证据） |
| [docs/evidence/browser-iot80-check.txt](docs/evidence/browser-iot80-check.txt) + `screenshots/iot80-*.png` | 真实浏览器经唯一入口 `http://192.168.1.253/iot/#/login` 17/17 PASS（含 `:8090` 从 LAN `ERR_CONNECTION_REFUSED`、面板 `/` 仍为面板自身） |
| [docs/evidence/board-iot-root-removed-snapshot.txt](docs/evidence/board-iot-root-removed-snapshot.txt) | §14 部署 + 验收后板端快照（二进制 sha256 `7adbf663…a5a8b`、`config.json` 未变、`ss -ltnp`、回环 11 条根路径 404 JSON 逐项 + 响应头 + GET 响应体、`/iot/` 静态/API/SPA/301 全 200、非回环 IP `000`、面板 80 正常、DB 计数、残留检查） |
| [docs/evidence/board-iot-loopback-snapshot.txt](docs/evidence/board-iot-loopback-snapshot.txt) | §13 回环收敛部署 + 验收后板端快照（`config.json` 迁移与备份 diff、`ss -ltnp`、`config http_bind=127.0.0.1`） |
| [docs/evidence/accept-live-20261225-131440.log](docs/evidence/accept-live-20261225-131440.log) / `.json` | §12 轮真机验收 88/0（当时 `Base=:8090`，历史证据） |
| [docs/evidence/browser-subpath-check.txt](docs/evidence/browser-subpath-check.txt) + `screenshots/` | 真实浏览器（Chromium headless）`/iot/#/login` 与 `/#/login` 两套入口 30 项检查 + 截图 |
| [docs/evidence/port80-proxy-emulation.txt](docs/evidence/port80-proxy-emulation.txt) | 原样反代仿真（`/iot/*` → 8090 不改路径）15 项检查，证明面板加反代后即可用 |
| [docs/evidence/board-iot-prefix-snapshot.txt](docs/evidence/board-iot-prefix-snapshot.txt) | `/iot/` 改造部署后板端快照（二进制 sha256、config 未变、监听、日志 `mount=/iot/`、残留检查） |
| [docs/evidence/accept-live-20261225-092616.log](docs/evidence/accept-live-20261225-092616.log) / `.json` | 首版（无前缀挂载）真机验收 62/0 的逐项日志与结构化结果 |
| [docs/evidence/board-final-snapshot.txt](docs/evidence/board-final-snapshot.txt) | 首版验收结束时板端状态快照（服务/端口/内存/磁盘/权限） |
| [docs/evidence/go-tests.txt](docs/evidence/go-tests.txt) | 单元/集成测试与 vet 汇总输出（2026-12-26 01:49 本地复跑：gofmt 干净、vet 0、9 包 + web 全通过，mqttbroker 88.0%、api 81.5%、model 100%、web 75.0%，含 MQTT 走读回归测试逐条 PASS 与 `-race` 不可用记录） |
| [docs/evidence/accept-live-20261226-104712.log](docs/evidence/accept-live-20261226-104712.log) / `.json` | **§18 `accept-live.ps1` 适配面板 SSO 整合架构后的只读实跑（`-ReadOnly`）48 PASS / 0 FAIL**：A 段未登录门禁（302 `/login?redirect=%2Fiot%2Fdevices`、401 `sso_required`）+ 面板会话（`/iot/api/healthz` 200、`/iot/api/auth/me` `sso:true`、`/iot/devices` 与 `/iot/#/login` 为面板 SPA、SSE `event: hello`、旧静态路径 404 JSON）；A2 重定向/回环 11 条根路径 404 JSON/外部 8090 拒连；B GET；F 板端监听/健康；G 面板 SPA；H 回环 SSO/HMAC/CSRF/改密禁用/静态自检；未创建/删除任何数据、未重启服务 |
| [docs/evidence/mqtt-board-check.txt](docs/evidence/mqtt-board-check.txt) | **§17 MQTT 走读修复板端真机验证**：run1（探针自身缺陷 45/7，留作过程证据）、run2（51/2，同上）、**run3 53 PASS / 0 FAIL**（匿名/错密拒绝、越权拒绝、单条遥测精确一次（遥测记录/规则日志/SSE telemetry+device_state+rule_triggered 各 1、`msgs_received` 增量 4）、retained 单次入站、在线 ACL 立即生效（topics/role/disable/delete/改密）、服务端命令到达设备订阅、命令注入 400、status `clients` 数组）、DB_PRE/DB_POST 计数与残留检查（全部临时对象 leftover=0）、板端部署快照（sha256 `de8b2d70…848084bf`、MainPID 30711、监听、config/unit/sso 哈希不变、`site_name=firerouterIoT`） |
| [docs/evidence/rebrand-board-check.txt](docs/evidence/rebrand-board-check.txt) + [docs/evidence/browser-rebrand-check.txt](docs/evidence/browser-rebrand-check.txt) + `screenshots/sso-iot-console.png` | **§16 manifest 修复 + `firerouterIoT` 改名**：板端回环标题/manifest/JS 品牌/监听/DB 计数（临时账号/设备 0 残留）、真实浏览器整合页 10/10 PASS（title 含 firerouterIoT、legacy=false、site_name、SSE、无 console/manifest 错误、登出后跳转） |
| [docs/evidence/history/](docs/evidence/history/) | 历次中间/失败轮次保留作为过程证据（首版 ARM32 非对齐原子 panic、`/iot/` 脚本修正 84/3、§13 轮 200415 面板谓词误判与 200623 BLE GATT 瞬态超时、§14 轮 211230 验收脚本 CRLF 断行导致 A2 回环探针为空 86/3——已修 `Board()` 归一 LF） |