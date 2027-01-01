# firerouter-iot 接口契约（CONTRACT）

> 版本 v0.1（2026-12-25）。本文件是后端、前端、适配器、测试与验收的**唯一接口事实来源**。
> 数据模型定义见 `internal/model/model.go`（JSON tag 即 HTTP 字段名）。

## 1. 运行形态

| 项 | 值 |
|---|---|
| 项目 | `firerouter-iot`，Go module `firerouter-iot`（Go 1.27，`CGO_ENABLED=0`，linux/arm/v7） |
| 二进制 | `/opt/firerouter/iot/firerouter-iot` |
| 服务 | `firerouter-iot.service`（User=`firerouter-iot`，Group=`firerouter-iot`，附加组 `bluetooth firerouter-sso`；后者用于读 `/etc/firerouter/sso.key`，见 §1.2） |
| 数据目录 | `/var/lib/firerouter/iot/`（SQLite `iot.db`，首次密码 `initial-admin-password.txt`） |
| 引导配置 | `/etc/firerouter/iot/config.json`（可缺省；环境变量覆盖，见 `internal/config`）。`http_bind` 默认 `127.0.0.1`（`deploy/config.example.json` 同）；`sso_key_file` 默认 `/etc/firerouter/sso.key`（环境变量 `FIREROUTER_IOT_SSO_KEY_FILE` 覆盖） |
| 控制台（唯一入口，经面板 80） | `http://192.168.1.253/iot/#/login` —— 管理面板（80）反向代理把 `/iot/*` **原样**转发到 `127.0.0.1:8090`；本服务**只在 `/iot/` 下挂载**控制台与 `/iot/api/**`（见 §1.1） |
| HTTP 监听（后台回环端口，不对外） | `127.0.0.1:8090`（`http_bind: 127.0.0.1`）——仅回环，只是面板 80 反代的上游；`http://192.168.1.253:8090` 从 LAN **连接被拒绝**。**8090 上没有独立控制台**：根路径 `/`、根级静态资源与根级 `/api/**` 一律 404 JSON（不再提供网页/登录页，根级 API 已统一收敛到 `/iot/api/**`） |
| MQTT | `0.0.0.0:1883`（对设备接入开放；可配置，运行时设置存 SQLite） |
| 受限 root helper | `/usr/local/libexec/firerouter-iot-helper`（仅 BLE 恢复相关子命令；sudoers 白名单） |

启动日志必须打印：版本、HTTP 地址（板端应为 `http=http://127.0.0.1:8090`）、挂载前缀（`mount=/iot/`）、MQTT 地址（`mqtt=0.0.0.0:1883`）、数据目录、首次管理员密码位置（不打印密码本身，首次生成时写入文件）。

### 1.1 `/iot/` 唯一挂载点（80 端口统一入口）+ 回环 HTTP 绑定 + 无根路径控制台

管理面板占用 80 端口，IoT 控制台**唯一入口**为 `http://192.168.1.253/iot/#/login`。后台 `firerouter-iot` 的 HTTP 监听收敛为**仅回环 `127.0.0.1:8090`**（`http_bind` 默认值 `127.0.0.1`；旧默认 `0.0.0.0` 已废弃），不对 LAN 暴露——`http://192.168.1.253:8090/...` 连接被拒绝；端口号仍为 `8090`（面板反代上游）；MQTT 仍 `0.0.0.0:1883` 供设备接入，未改绑定/端口。

**8090 上的独立控制台已彻底移除**：网关只挂载 `/iot/`（控制台 + `/iot/api/**`）；根路径 `/`、根级静态资源与根级 `/api/**` 一律返回 **404 JSON**（不返回 HTML、不显示登录页）。根级 API 已统一收敛到 `/iot/api/**`，不存在根级 `/api/...`。

**后端（`internal/api`，常量 `api.MountPrefix = "/iot"`，公共入口 `Server.Handler()`）**：

- `GET /iot`（不带尾斜杠）→ `301 Location: /iot/`（保留 query）。必须带尾斜杠进入，相对资源路径才会落在 `/iot/` 下。
- `/iot/<rest>` → 去掉 `/iot` 前缀后交给内部路由表（内部路由表仍以 `/api/...` 与 `/` 注册，但**只能**经 `/iot/` 前缀到达）：
  - `/iot/api/...`：**唯一** API 路径（含 `GET /iot/api/healthz`、`POST /iot/api/auth/login`、`GET /iot/api/events/stream` 等全部 API 与 SSE）
  - `/iot/` → 内嵌控制台 `index.html`；`/iot/styles.css` `/iot/js/app.js` `/iot/favicon.svg` `/iot/manifest.webmanifest` → 静态资源（响应头 CSP/`Cache-Control`/`X-Accel-Buffering` 随资源类型）
  - SPA fallback：`/iot/<无扩展名的未知路径>`（如 `/iot/devices`）→ `index.html`；`/iot/<带扩展名的缺失文件>`（如 `/iot/missing.js`）→ 404 JSON
  - 前缀后的转义路径参数（如 `/iot/api/ble/devices/20%3A23%3A.../read`）保持字节级一致，经 mux 解码为同样的 `{mac}`
- **非 `/iot/` 路径一律 404 JSON**（`Server.Handler()` 中 `stripMountPrefix` 未命中即返回）：
  - 覆盖 `/`、`/index.html`、`/styles.css`、`/js/app.js`、`/favicon.svg`、`/manifest.webmanifest`、SPA 路径（`/devices` `/devices/abc` …）、根级 `/api/**`（`/api/healthz`、`/api/auth/login`、`/api/devices`、`/api/auth/me`、`/api/events/stream` …）、近邻前缀（`/iotx`、`/iot-gateway/...`、`/iot2/`、`/IOT/`）
  - 响应：`404`、`Content-Type: application/json; charset=utf-8`、`Cache-Control: no-store`、`X-Content-Type-Options: nosniff`，body `{"error":{"code":"not_found","message":"资源不存在：控制台与接口仅挂载在 /iot/ 下（唯一入口 http://<board>/iot/）"}}`；**不返回 HTML、不带 CSP、不显示登录页、不 `Set-Cookie`**；任意方法（GET/HEAD/OPTIONS/POST/PUT/DELETE）一致
  - 单测里的 handler 级用例通过包内 `Server.subHandler()`（内部路由表的根视图）直接驱动各 handler；`Server.Handler()` 是唯一对外入口，`cmd/firerouter-iot` 的 `http.Server.Handler` 即它
- Cookie `firerouteriot_session` 的 `Path=/`（`/iot/` 登录签发、`/iot/api/**` 携带）；会话/令牌存于同一 SQLite，重启服务后仍有效。
- **绑定与迁移**：`internal/config.Default()` 与 `deploy/config.example.json` 的 `http_bind` 为 `127.0.0.1`（空值回退也是 `127.0.0.1`）。`deploy/install-board.sh` 升级时若既有 `/etc/firerouter/iot/config.json` 的 `http_bind` 不是 `127.0.0.1`：先备份为 `config.json.bak-<UTC 时间戳>`（保留原权限），仅改写该字段值（其余字节不变，`mqtt_bind`/端口/BLE/数据库/管理员密码均不动），JSON 校验通过才落盘，并打印 `migrated http_bind ...`。启动后会核对监听：`8090` 必须是 `127.0.0.1:8090`、`1883` 必须是 `*:1883`/`0.0.0.0:1883`，否则打印 WARN。本地开发/单测可在配置文件或 `FIREROUTER_IOT_HTTP_BIND` 中显式覆盖（例如 `FIREROUTER_IOT_HTTP_BIND=0.0.0.0`）。
- 反向代理要求（面板加在 80 端口，2026-12-25 已上线）：`location /iot/ { proxy_pass http://127.0.0.1:8090; }`（location 带 `/iot/`、proxy_pass **不带** URI，原样转发 `/iot/...`）；`/iot` 的 301 由后端返回（也可由面板 `location = /iot { return 301 /iot/; }`）。SSE 长连接需 `proxy_buffering off;` 与足够大的 `proxy_read_timeout`（响应已带 `X-Accel-Buffering: no`、`Cache-Control: no-cache, no-transform`）。请求体上限 ≥ 1m。去掉前缀再转发（`proxy_pass http://127.0.0.1:8090/;`）不推荐（去掉后上游收到的 `/api/...` 会 404）。面板对 `127.0.0.1:8090` 的连接是板端本机连接，符合回环绑定。

**前端（`web/static`，无构建步骤）**：

- 所有 API 调用统一走 `js/api.js`：`apiBase()` 读取 `location.pathname`——等于 `/iot` 或以 `/iot/` 开头时返回 `'/iot'`；`apiUrl(path)` 给以 `/` 开头的站内路径（`/api/...`）加上该前缀（已带前缀不重复加）。`request()` 用 `apiUrl(path)` 发 `fetch`；`js/app.js` 的 `EventSource` 用 `apiUrl('/api/events/stream?token=...')`。其余视图只通过 `api.get/post/put/patch/del` 传 `/api/...` 路径，不手写 URL。正式运行时页面恒在 `/iot/` 下，`apiBase()` 恒为 `/iot`（其“非 `/iot/` 返回 `''`”的分支只为离线单测/本地静态托管保留；服务端根路径已不再提供控制台）。
- 静态资源全部相对路径：`index.html` 引用 `./styles.css`、`./js/app.js`、`./favicon.svg`、`./manifest.webmanifest`；`manifest.webmanifest` 的 `start_url`/`icons` 为 `./index.html`、`./favicon.svg`；JS 内品牌图标为 `./favicon.svg`。因此只在 `http://<host>/iot/` 下解析到 `/iot/`，在 `http://<host>/iot/#/login` 下请求 `/iot/api/...`。
- 验收（`scripts/accept-live.ps1`）默认 `-Base http://192.168.1.253/iot`：公网/LAN 侧只经面板 80 的 `/iot/` 访问控制台与 `/iot/api`；`192.168.1.253:8090` 必须连接被拒绝；板端回环 `127.0.0.1:8090` 的 `/` 与根级静态/根级 `/api` 必须 **404 JSON（非 HTML）**、`/iot/` 与 `/iot/api/healthz` 200、`/iot?x=1` → 301 `/iot/?x=1`，只经 SSH 本机检查（A2 回环探针 + F 段）。
- SPA 路由全部为 hash 路由（`#/login` `#/devices` …），切换页面不改变 `location.pathname`，前缀判定始终稳定。

### 1.2 SSO 单登录契约（面板 80 反代 ↔ firerouter-iot）—— 2026-12-26 起

**目标**：IoT 控制台统一经面板 80 的 `/iot/` 访问，**只保留 FireRouter 面板登录**；面板登录一次后 `/iot/` 直接进入控制台，不再出现 IoT 登录页（§14 已确定 IoT 控制台唯一入口就是 `/iot/`，本节的 SSO 是同一入口上的单点登录）。后台 IoT API 仍是 `127.0.0.1:8090`，不变。

**（1）共享密钥（板端，`deploy/setup-sso-key.sh` 幂等创建，`install-board.sh` 第 2b 步调用）**

| 项 | 值 |
|---|---|
| 目录 | `/etc/firerouter/`，`root:root`，`0755` |
| 密钥文件 | `/etc/firerouter/sso.key`，`root:firerouter-sso`，`0640`，内容 **64 位小写 hex**（32 字节随机数 + 可选换行；读取方须 `TrimSpace` 去首尾空白） |
| 系统组 | `firerouter-sso`（`groupadd --system`），成员 `cca80`（面板）、`firerouter-iot`（网关） |
| systemd | `firerouter-iot.service`：`SupplementaryGroups=bluetooth firerouter-sso`（顺序/组缺失时 systemd 拒绝启动；`setup-sso-key.sh` 在 unit 启动前建组） |
| 幂等 | 目录/组/成员缺失才创建；**已存在的非空密钥文件逐字节复用、绝不覆盖**（仅在权限不符时就地修正 owner/mode，格式异常只 WARN 不改内容）；仅当文件缺失或为空时生成新密钥（原子 `mktemp`+`mv`） |
| 覆盖（测试） | `SSO_KEY_FILE`（脚本；默认 `/etc/firerouter/sso.key`，其 `dirname` 即 0755 目录）、`SSO_GROUP`、`SSO_USERS`；网关进程侧 `FIREROUTER_IOT_SSO_KEY_FILE` 或 `config.json` 的 `sso_key_file`；`deploy.ps1 -SsoKeyFile` 透传 `SSO_KEY_FILE` 给板端脚本 |
| 密钥不落日志 | 脚本只打印 `KEY_SHA256=<sha256(文件)>`（连同 owner/mode/bytes），不打印密钥本体；验收脚本同样只打 sha256/长度/权限 |

**（2）请求头与校验（面板 → IoT，`internal/api/sso.go`）**

- 面板反代对**每一个**转发到 `127.0.0.1:8090` 的 `/iot/api/*` 请求（含 `GET /iot/api/events/stream` SSE）注入（**覆盖/清空**客户端自带的同名头，防止伪造透传）：
  - `X-FireRouter-User: <username>`（面板会话用户名，UTF-8，≤128 字节，不含 CR/LF/TAB）
  - `X-FireRouter-Auth: lowercase_hex(HMAC-SHA256(key, username))`（64 位小写 hex；`key` = `sso.key` 去首尾空白后的字节；`username` = `X-FireRouter-User` 去首尾空白后的 UTF-8 字节）
- IoT 仅在**同时满足**时接受 SSO：① 请求 `RemoteAddr` 为回环（`127.0.0.0/8`、`::1`、`::ffff:127.0.0.1`）；② `X-FireRouter-Auth` 长度 64 且 `hmac.Equal` 常量时间等于 `HMAC-SHA256(key, X-FireRouter-User)`；否则视作无 SSO。（面板 nginx 连 `127.0.0.1:8090`，故来自面板的请求恒为回环；外部源地址不可能直连 8090。）
- **SSO 优先**：校验通过即以 SSO 会话身份处理，**优先于**客户端可能残留的 `Authorization: Bearer` / `firerouteriot_session` Cookie（旧 token 无效/过期也不挡 SSO，直接忽略）；映射为 IoT 现有 `admin` 账号，视为已认证且**不受 `must_change_password` 阻断**。
- 无 SSO 或校验失败：完全保持原有 IoT 认证（Bearer / Cookie / SSE `?token=`）与 `401 {"error":{"code":"unauthorized","message":"请先登录"}}` 行为；`POST /iot/api/auth/login` 等全部保留（板端回环 fallback、单测、面板未上线前）。
- **写操作仍需 `X-CSRF`**：SSO 会话不走 Bearer 豁免（`ViaBearer=false`），所有非 GET 的 `/iot/api/*` 必须带 `X-CSRF: 1`，否则 `403 {"error":{"code":"csrf_failed"}}`。面板反代必须原样透传 `X-CSRF`。
- 密钥热加载：按文件 mtime/size 重新读取；密钥轮换/删除无需重启服务（删除后 SSO 立即失效，回退 IoT token 认证）。
- 生产运行日志：`msg="panel sso authenticator" key_file=/etc/firerouter/sso.key available=true|false`（不回显密钥）。

**（3）SSO 会话下的接口语义**

- `GET /iot/api/auth/me` → `200`：`{"username":"admin","must_change_password":false,"expires_at":0,"sso":true,"sso_user":"<面板用户名>"}`。非 SSO 会话 `"sso":false`（无 `sso_user`）。
- `POST /iot/api/auth/logout`（带 `X-CSRF: 1`）：SSO 会话不删任何 IoT 会话（SSO 会话在面板侧），不改 Cookie，写审计 `logout`（detail=`sso`），返回 `{"ok":true,"sso":true}`；普通 IoT 会话行为不变（`{"ok":true}` + 清 Cookie）。
- `POST /iot/api/auth/password`：SSO 会话恒 `403 {"error":{"code":"sso_managed","message":"SSO 模式下账号由管理面板管理，IoT 密码修改已停用"}}`（在 CSRF 校验之后、读请求体之前），不改 admin 密码；普通 IoT 会话不变。
- `GET /iot/api/events/stream`：SSO 可用（浏览器同源 `EventSource('/iot/api/events/stream')`，由面板注入 SSO 头）；非 SSO fallback 仍用 `?token=`。

**（4）面板侧必须实现（面板团队对接，固定契约）**

1. `/iot/` 代理：`proxy_pass http://127.0.0.1:8090;`（原样 `/iot/...`）；`/iot/api/*` 需带 `proxy_set_header X-FireRouter-User ...` / `X-FireRouter-Auth ...`（先清空/覆盖客户端传入的同名头）；`X-CSRF`、`Content-Type`、`Authorization` 原样透传；SSE 关 `proxy_buffering` 并放大 `proxy_read_timeout`。
2. 面板会话缺失/过期时：**页面导航**（`GET /iot/`、`GET /iot/<非 api>`）→ `302 Location: /login?redirect=/iot/`；**API 请求**（`/iot/api/*`）→ `401` JSON，`error.code` 固定为 **`sso_required`**：`{"error":{"code":"sso_required","message":"..."}}`（若面板用 `auth-expired` 表示过期，前端同样按 `sso_required` 处理，`api.js` 的 `SSO_REDIRECT_CODES = ['sso_required','auth-expired','auth_expired']`）。
3. 面板注销：同源 `POST /api/auth/logout`（浏览器裸 POST，`credentials: same-origin`，**不带** `Authorization`/`X-CSRF`；面板侧需接受该请求、注销面板会话并清面板 Cookie，回 200/204/302 均可，前端不读响应体）。
4. 面板 80 代理对 `/iot/api/*` 在面板会话有效时**必须注入 SSO 头**；若未注入，IoT 侧按原规则回 `401 unauthorized`，前端在 SSO 模式下也按面板登录跳转（不会显示 IoT 登录页）。

**（5）前端无二次登录流程（`web/static/js/api.js` / `app.js` / `views/auth.js`）**

- 启动（`bootstrap`）：**即使本地没有 IoT token** 也先 `GET /iot/api/auth/me`；200（SSO 已认证）→ 清掉本地可能残留的 IoT token、`store.setMe(me)`、直接进入控制台；`#/login`、空 hash、`#/` 一律 `history.replaceState` 到 `#/devices` 并渲染设备页——**已登录访问 `/iot/#/login` 不再显示登录表单**。
- `api.js` `request()` 对 401：`error.code ∈ {sso_required, auth-expired, auth_expired}` 且在 `/iot/` 下 → 整页 `location.assign('/login?redirect=' + encodeURIComponent('/iot/'))`（`isSsoRedirecting()` 置位，`bootstrap` 立即停止不再渲染）；`sso_required` 在非 `/iot/` 上下文（本地静态调试）→ 走原 `auth-expired` 事件。`unauthorized` → 原逻辑（清 token + `auth-expired` 事件 → 显示 IoT 登录页，仅板端回环 fallback / 旧环境）。
- `app.js`：`isSSO() = me.sso === true`。SSO 下 `#/password` 停用并落到 `#/devices`；`must-change-password` 事件在 SSO 下忽略。`auth-expired` 监听：SSO 会话或 code=`sso_required` 时调用 `redirectToPanelLogin()`，否则回 `#/login`。
- SSE（`app.js` `connectSSE`）：SSO 模式用 `new EventSource('/iot/api/events/stream')`（不带 `?token=`，随同源 Cookie 由面板注入 SSO 头）；`onerror` 在 SSO 下延迟 1.5s 探一次 `/api/auth/me`，401 即触发上面的跳转逻辑（避免面板会话过期后卡在断线的控制台）。
- 退出（`logout`）：SSO 模式 → `fetch('/api/auth/logout', {method:'POST', credentials:'same-origin'})`（面板注销）→ 清本地状态 → `location.assign('/login')`；非 SSO → 原 `POST /iot/api/auth/logout` + 回 `#/login`。
- 改密入口：SSO 模式下路由/视图双层屏蔽（`app.js` 路由 + `views/auth.js` `passwordForm`/`changePassword` 防呆），后端 `sso_managed` 兜底。

**（6）验收（`scripts/accept-live.ps1` H 段，2026-12-26 起 96 项）**

- 板端：`/etc/firerouter` `root:root 755`、`sso.key` `root:firerouter-sso 640`、65 字节、64 hex、`KEY_SHA256`；`firerouter-sso` 含 `cca80`、`firerouter-iot`；unit `SupplementaryGroups=bluetooth firerouter-sso`；`runuser -u firerouter-iot` 可读、`nobody` 不可读。
- 板端回环 `127.0.0.1:8090/iot/api/auth/me`：正确 HMAC（python3 独立计算）→ `200` 且 `"sso":true`、`"username":"admin"`，`/iot/api/devices` 200；伪造 hex、错用户、缺头 → `401 unauthorized`。SSO `POST /iot/api/auth/password` 无 `X-CSRF` → `403 csrf_failed`，带 `X-CSRF:1` → `403 sso_managed`；SSO logout → 200。`/iot/api/auth/login` 密码 fallback（无 SSO 头）仍 200，`me.sso=false`。
- 工作站侧：`http://192.168.1.253:8090/...` 连接被拒（带或不带 SSO 头均如此，回环限制）；经面板 80 的 `/iot/` 旧 fallback 登录仍可用（面板 SSO 未上线前）。

## 2. 鉴权

- 初始账号：`admin`。首次启动若 DB 无用户：若环境变量 `FIREROUTER_IOT_ADMIN_PASSWORD` 非空则使用之，否则随机生成 16 位密码并写入 `<data_dir>/initial-admin-password.txt`（0600）。
- 首次登录后 `must_change_password=true`：在改密前，除 `GET /api/auth/me`、`POST /api/auth/password`、`POST /api/auth/logout` 外的所有 `/api/*` 返回 `403 {"error":{"code":"password_change_required","message":"首次登录请先修改密码"}}`。
- 登录成功：设置 Cookie `firerouteriot_session=<token>; HttpOnly; SameSite=Lax; Path=/; Max-Age=43200`，响应体同时返回 `token`（供脚本 `Authorization: Bearer <token>` 使用；SSE 可用 `?token=<token>`）。
- 会话持久化在 SQLite（存 token 的 SHA-256），重启服务后仍有效，12h 过期，改密后吊销其他会话。
- 写操作 CSRF：使用 Cookie 鉴权的非 GET 请求必须带请求头 `X-CSRF: 1`；同时 Content-Type 为 `application/json`（登录、改密同样适用）。Bearer 鉴权不需要该头。
- 登录失败限速：同一 IP 连续 5 次失败后锁定 60 秒（429 `too_many_attempts`）。
- 错误响应统一：`{"error":{"code":"<snake_code>","message":"<中文说明>","details":{...可选}}}`。
- 所有 `/api/*`（对外实际路径为 `/iot/api/*`，下同；根级 `/api/*` 已取消，返回 404 JSON）除 `GET /iot/api/healthz`、`POST /iot/api/auth/login` 外均需鉴权（未登录 401 `unauthorized`）。
- 敏感操作（登录、改密、设备增删改、命令下发、规则增删改/手动执行、MQTT 账号增删改、设置修改、BLE 恢复/扫描/导入）写 `audit_logs`（GET `/api/audit` 可查）。
- **鉴权优先级（2026-12-26 起）**：① 面板代理 SSO 头（仅回环 RemoteAddr + HMAC 合法；见 §1.2）→ 映射 `admin`，不受 `must_change_password` 阻断，非 GET 仍需 `X-CSRF: 1`；② 若 SSO 不存在/校验失败，按原规则 Bearer / `firerouteriot_session` Cookie / SSE `?token=`。SSO 有效时旧的无效 Bearer/Cookie 被忽略，不产生 401。SSO 模式下 `POST /iot/api/auth/password` 返回 403 `sso_managed`；`POST /iot/api/auth/logout` 返回 `{"ok":true,"sso":true}` 且不影响任何 IoT 会话。

## 3. HTTP API

响应 JSON 使用 snake_case 字段（与 `internal/model` 一致）。时间戳统一 **Unix 毫秒**（`*_at` 亦为 ms，`uptime_sec`/`duration_ms` 等除外）。

> 路径约定：本节写作 `/api/...` 的是**内部路由写法**，对外实际请求一律为 `/iot/api/...`（唯一入口 `http://192.168.1.253/iot/`，经面板 80 反代）；根级 `/api/...` 不再提供（`404 not_found` JSON）。

### 3.1 系统

- `GET /api/healthz`（公开）→ `{"status":"ok","version":"0.1.0","commit":"...","build_time":"...","uptime_sec":12,"time":1766...}`
- `POST /api/auth/login` `{"username":"admin","password":"..."}` → `{"ok":true,"token":"<64hex>","user":{"username":"admin","must_change_password":true}}`；失败 401 `invalid_credentials`（SSO 未上线前的 fallback 与板端回环/单测入口，保留）
- `POST /api/auth/logout` → 普通 IoT 会话 `{"ok":true}`（删会话 + 清 Cookie）；SSO 会话 `{"ok":true,"sso":true}`（不删 IoT 会话、不改 Cookie，面板会话由面板 `POST /api/auth/logout` 注销；写操作需 `X-CSRF: 1`）
- `GET /api/auth/me` → `{"username":"admin","must_change_password":false,"expires_at":1766...,"sso":false}`；SSO 会话：`{"username":"admin","must_change_password":false,"expires_at":0,"sso":true,"sso_user":"<面板用户名>"}`（`sso` 字段自 2026-12-26 起恒存在）
- `POST /api/auth/password` `{"old_password":"...","new_password":"..."}`（新密码 ≥ 8 位，≠ 旧密码）→ `{"ok":true}`；失败 400 `weak_password` / 403 `invalid_password`；SSO 会话 403 `sso_managed`（需 `X-CSRF: 1`，否则先 403 `csrf_failed`）
- `GET /api/system/status` →
```json
{
  "version":"0.1.0","commit":"dev","build_time":"...","started_at":1766,"uptime_sec":123,
  "go_version":"go1.27.1","os":"linux","arch":"arm","cpus":8,"hostname":"cubieboard4","kernel":"6.12.123-legacy-sunxi",
  "mem":{"total_mb":2007,"used_mb":186,"available_mb":1820,"swap_total_mb":2007,"swap_used_mb":0},
  "load":{"load1":0.07,"load5":0.06,"load15":0.02},
  "cpu_temp_c":45.5,
  "rss_mb":12.3,"rss_peak_mb":18.4,"heap_mb":6.1,"sys_mb":9.0,"goroutines":42,"num_gc":12,
  "disk":{"total_mb":7000,"used_mb":1400,"avail_mb":5600,"use_percent":20},
  "data_dir":"/var/lib/firerouter/iot","data_dir_mb":1.2,"db_mb":0.8,"wal_mb":0.1,
  "counts":{"devices":3,"online":2,"rules":2,"enabled_rules":2,"mqtt_users":2,"ble_devices":4},
  "bus":{"subscribers":1,"published":100,"dropped":0,"last_event":1766},
  "mqtt":{"enabled":true,"running":true,"bind":"0.0.0.0","port":1883,"clients":1,"subscriptions":2,"msgs_received":10,"msgs_sent":4,"error":""},
  "ble":{"available":false,"state":"unavailable","controller":"hci0","error":"..."},
  "services":{"relayd":"active","firerouter-panel":"active","bluetooth":"active","systemd-networkd":"active"}
}
```
- `GET /api/audit?limit=50` → `{"items":[AuditLog...]}`（倒序）

### 3.2 设备

`Device` 结构= `internal/model.Device`。`state` 为 `{key: {key,value,unit,ts}}` 最新值缓存。

- `GET /api/devices?room=&protocol=&online=1&q=` → `{"items":[Device...],"total":3,"online":2}`（按 room、name 排序）
- `POST /api/devices` → 201 `Device`
  ```json
  {"id":"可选","name":"客厅温湿度","room":"客厅","protocol":"mqtt","address":"esp32-1","style":"cca80",
   "model":"ESP32-DevKit","vendor":"自研","firmware":"1.2.0","source":"manual","enabled":true,
   "capabilities":[{"key":"temperature","kind":"sensor","unit":"°C"}],"config":{}}
  ```
  校验：`name` 必填；`protocol` ∈ mqtt|ble；mqtt `address` 缺省=`id`，格式 `^[A-Za-z0-9_.-]{1,48}$`；ble `address` 为 MAC `AA:BB:CC:DD:EE:FF`；`style` 缺省 `cca80` ∈ cca80|tasmota|esphome；`enabled` 缺省 true；`source` 缺省 manual。`id` 缺省生成：mqtt `mqtt-<address小写slug>`，ble `ble-<mac去冒号小写>`，冲突则追加 `-2`。同 protocol+address 已存在 → 409 `device_exists`（details.device_id）。
- `GET /api/devices/{id}` → `Device`
- `PATCH /api/devices/{id}`：可改 `name,room,enabled,model,vendor,firmware,capabilities,config,style,address`（address 校验同上）→ 200 `Device`
- `DELETE /api/devices/{id}` → `{"ok":true}`（同删遥测/事件，内存缓存移除）
- `POST /api/devices/{id}/command` `{"command":"set","params":{"power":"ON"}}` → 200
  `{"ok":true,"result":{"device_id":"...","command":"set","params":{...},"ok":true,"message":"published","ts":1766}}`
  错误：404 `device_not_found`；409 `device_disabled`；400 `unsupported_command`/`invalid_params`；409 `ble_unavailable`；502 `adapter_error`。
  MQTT 命令为发布即返回（`message:"published"`）；BLE `read` 会同步读 GATT 并返回 `data.readings`。
- `GET /api/devices/{id}/telemetry?key=&from=&to=&limit=200` → `{"items":[{"ts":1766,"key":"temperature","value":23.4,"unit":"°C"}],"device_id":"...","count":10}`（按 ts 倒序，from/to 为 ms）
- `GET /api/devices/{id}/events?limit=50` → `{"items":[DeviceEvent...]}`
- `GET /api/rooms` → `{"items":[{"name":"客厅","count":2,"online":1}]}`

### 3.3 规则 / 自动化

`Rule` = `internal/model.Rule`（`trigger`/`actions` 见 `model.go` 注释）。

- `GET /api/rules` → `{"items":[Rule...]}`
- `POST /api/rules`（body=Rule，无 id/时间戳/LastTriggeredAt）→ 201 `Rule`（`id`=`rule-<8位hex>`）
- `GET /api/rules/{id}` → `Rule`
- `PUT /api/rules/{id}`（body=完整 Rule，id 以路径为准）→ 200 `Rule`
- `DELETE /api/rules/{id}` → `{"ok":true}`
- `POST /api/rules/{id}/run` → 200 `{"ok":true,"log":RuleLog}`（手动立即执行一次动作序列并落日志）
- `GET /api/rules/{id}/logs?limit=50` → `{"items":[RuleLog...]}`（倒序）
- `GET /api/rule-logs?limit=100&rule_id=&status=` → `{"items":[RuleLog...]}`（倒序）
- 校验失败 400 `invalid_rule`（message 说明原因）；不存在 404 `rule_not_found`。

**触发语义**
- `threshold`：`EvTelemetry` 到达且 key 匹配 → 数值比较（`>` `>=` `<` `<=` `==` `!=`）。`for_sec>0` 要求持续满足 N 秒才触发（期间值不再满足则取消计时）。触发后进入"已触发"态，直到值回落超过 `hysteresis`（`>`/`>=`：value < threshold - h；`<`/`<=`：value > threshold + h；`==`/`!=` 无滞回）才重新武装。每次进入满足态且已武装即触发。
- `state`：`key="online"` 或 `"offline"` 表示设备在线状态（`value` 可省或为 `"online"`/`"offline"`/`true`/`false`）；其他 `key` 表示属性值变为 `value`（`op` 可省，缺省 `==`）。边沿触发：条件由 false→true 时触发。
- `event`：`EvDeviceEvent` 且 `name==key`（`key` 为空=任意事件；`device_id` 为空=任意设备）时触发。
- `schedule`：`every_sec`（≥5）周期触发；或 `at:"HH:MM"` 每天（`days` 为 0=周日..6=周六，空=每天）本地时间触发。
- `cooldown_sec`：距上次触发不足 N 秒时跳过（不写日志或写一条 `skipped` 日志均可，但不得执行动作）。同一规则上一次执行未结束时再次触发 → 跳过。
- 动作顺序执行：`device_command`（`device_id` 空=触发设备；`params` 字符串值支持 `{{value}}`/`{{key}}`/`{{device_id}}`/`{{device.name}}` 模板）、`notify`（`title`/`message` 支持 `{{device.name}}` `{{device_id}}` `{{key}}` `{{value}}` `{{rule.name}}` `{{time}}`）、`delay`（`delay_sec` 1..300，顺序阻塞等待）。
- 一次触发结束写一条 `RuleLog`（`status`: 全部成功 `success`；部分失败 `partial`；全部失败/首步失败 `failed`；跳过 `skipped`；`steps` 每动作一条；`duration_ms`；`trigger` 人类可读摘要），并发 `EvRuleTriggered`（文档见 §5），同时落库 `rule_logs`、更新 rules.last_triggered_at。
- 规则改动（Create/Update/Delete/启用）立即生效并持久化；重启后从 SQLite 重新加载。

### 3.4 MQTT 管理

- `GET /api/mqtt/status` → `{"enabled":true,"running":true,"bind":"0.0.0.0","port":1883,"clients":[{"client_id":"esp32-1","username":"dev-esp32-1","remote":"192.168.1.50:52344","connected_at":1766,"subscriptions":["cca80/esp32-1/set"]}],"stats":{"clients":1,"subscriptions":2,"msgs_received":10,"msgs_sent":4,"msgs_dropped":0},"error":""}`
- `GET /api/mqtt/users` → `{"items":[MQTTUser...]}`（永不含密码/哈希）
- `POST /api/mqtt/users` `{"username":"dev-esp32-1","password":"secret","role":"device","device_id":"esp32-1","topics":[],"enabled":true}` → 201 `MQTTUser`
  - username `^[A-Za-z0-9_.-]{2,32}$`；password ≥ 6；role ∈ admin|device|readonly；role=device 时 `device_id` 必填且设备须存在；重复 username → 409 `user_exists`。
- `PUT /api/mqtt/users/{username}`：可改 `password,role,device_id,topics,enabled` → 200 `MQTTUser`（已连接客户端不强制断开，新 ACL 立即生效）
  - 即时生效语义（2026-12-26 MQTT 走读修复）：`role`/`device_id`/`topics` 变更后，该账号在线连接的 `AuthInfo` 立即刷新，后续 publish、subscribe 以及每个订阅投递都按新 ACL 判定（被拒的投递静默丢弃，不会断开连接）；`enabled=false` 或 `DELETE` 会立即断开该账号全部在线连接（MQTT5 DISCONNECT，审计 detail 记 `disconnected=N`），新连接被拒；`password` 变更不踢既有连接，仅新连接使用新密码（旧密码对新连接立即失效）。
- `DELETE /api/mqtt/users/{username}` → `{"ok":true}`（立即断开该账号在线连接）
- `topics` 校验（创建与更新均执行，失败 400 `invalid_topics`）：仅 `role=device` 可配置（非 device 携带非空 topics → 400）；每项必须是合法 MQTT 过滤器（`#` 仅末段且独占、`+` 独占整段、无空段、禁 `$` 前缀与控制字符）且以 `cca80/<device_id>/...` 或 `cca80/<device_address>/...` 开头；服务端 trim、去重、最多 16 项、单项 ≤512 字节。
- **ACL 规则**（broker 内强制执行）：
  - `admin`：`cca80/#` 全部读写 + `$SYS/#` 只读。
  - `device`（绑定 device_id=D，address=A 缺省=D）：可写 `cca80/<D>/#` 与 `cca80/<A>/#`；可读 `cca80/<D>/#`、`cca80/<A>/#`。其他拒绝。`topics` 中列出的过滤器（仅允许 `cca80/<D>/...` 或 `cca80/<A>/...` 开头）额外放行。
  - `readonly`：仅可订阅 `cca80/#`，不可发布；可发布 `cca80/ping`。
  - 匿名一律拒绝（CONNACK 5 / not authorized）。每账号可配置任意多个（一个账号对应一个设备即可）。
  - `cca80/discovery`、`cca80/gateway/#`：仅 admin 可写；device 不可读 `$SYS`。
- `PUT /api/settings` 变更 `mqtt.port`/`mqtt.bind`/`mqtt.enabled` 时热重启 broker（`data.mqtt_restarted=true`）；端口占用返回 409 `mqtt_bind_failed`（保留旧监听或 running=false + error 如实上报）。

### 3.5 BLE

- `GET /api/ble/status` →
```json
{
 "enabled":true,"available":false,"state":"unavailable",
 "state_values":["initializing","available","unavailable","no_controller","recovering","disabled","fake"],
 "backend":"bluez-dbus",
 "controller":{"hci":"hci0","path":"/org/bluez/hci0","address":"","powered":false,"discovering":false},
 "error":"hci0 DOWN: BCM: Reset failed (-110)","reason_code":"hci_down",
 "recovery":{"supported":true,"attempts":0,"last_attempt_at":0,"last_ok":false,"last_steps":[{"name":"hciconfig_up","ok":false,"detail":"..."}],"cooldown_sec":30,"next_allowed_at":0},
 "scan":{"active":false,"started_at":0,"duration_sec":8,"remaining_sec":0,"auto":false},
 "discovered_count":0,
 "tracking":{"periodic_scan":true,"interval_sec":60,"online_timeout_sec":90},
 "last_scan_at":0
}
```
- `POST /api/ble/recover` → 200 `{"ok":true|false,"result":{"success":bool,"started_at":ms,"finished_at":ms,"steps":[{"name":"...","ok":true,"detail":"..."}],"error":"...","controller":{"hci":"hci0","address":"","powered":false,"discovering":false},"status":{...与 /api/ble/status 同结构...}}}`；冷却中 429 `recover_rate_limited`（`details.next_allowed_at`）；BLE 被禁用 409 `ble_disabled`。恢复步骤仅限不重启板子的软件操作（rfkill unblock / hciconfig up / systemctl restart bluetooth / hci_uart serdev 重绑重载）；**严禁 reboot/poweroff/改网络**。
- `POST /api/ble/scan` `{"duration_sec":8}`（缺省=设置值，范围 2..60）→ 200 `{"ok":true,"scanning":true,"duration_sec":8,"started_at":ms}`；不可用 → 409 `ble_unavailable`（message 为真实原因，details.reason_code）；已在扫描 → 200 返回当前状态。扫描期间/结束后通过 SSE `ble_status` 推送进度。
- `POST /api/ble/scan/stop` → `{"ok":true}`
- `GET /api/ble/scan` → `{"scanning":false,"started_at":ms,"duration_sec":8,"remaining_sec":0,"results":[{"address":"AA:BB:..","address_type":"public|random","name":"...","rssi":-62,"services":["0000180f-..."],"connectable":true,"first_seen":ms,"last_seen":ms,"seen_count":3,"imported_device_id":"ble-..."}]}`（按 rssi 降序）
- `GET /api/ble/devices` → 同上 `results`（发现的全部缓存，不依赖本次扫描）
- `POST /api/ble/devices/{mac}/read` → 200 `{"address":"...","name":"...","rssi":-60,"connected":true,"services":[{"uuid":"0000180f-...","characteristics":[{"uuid":"00002a19-...","value_hex":"5a","value_num":90,"value_text":"","known":"battery"}]}],"readings":{"battery":90,"temperature":23.4,"humidity":51.2},"meta":{"manufacturer":"...","model":"...","firmware":"...","serial":"..."},"error":""}`（成功读取的读数通过 Inbound 更新设备状态与遥测；`readings` 可能为空）。不可用 409 `ble_unavailable`；连接/读取失败 502 `ble_gatt_error`（body 含 `error.message`）。
- `POST /api/ble/import` `{"address":"AA:BB:CC:DD:EE:FF","name":"温湿度计","room":"卧室","device_id":""}` → 201 `Device`（protocol=ble，source=manual，style=""，config.address_type 取发现缓存）；已存在同地址 → 409 `device_exists`（details.device_id）；MAC 非法 400 `invalid_address`。
- BLE 设备状态跟踪：周期被动扫描（`ble.periodic_scan`）或主动扫描发现已注册 BLE 设备 → 在线 + rssi 更新；超过 `online_timeout_sec` 未见 → 离线；SSE 推送。`GET /api/ble/devices` 与设备页联动。

### 3.6 设置 / 通知

- `GET /api/settings` → `Settings`（model.Settings）
- `PUT /api/settings`：body 为部分 Settings（按字段深合并；`mqtt`/`notify`/`retention`/`ble` 子对象内给出哪个字段改哪个），数组/标量整体替换；`ntfy_token` 传 `"__keep__"` 表示不变 → 200 `{"ok":true,"settings":Settings,"mqtt_restarted":false}`；校验失败 400 `invalid_settings`。
- `POST /api/notify/test` `{"channel":"","title":"测试","message":"hello"}` → 200 `{"ok":bool,"results":[NotifyResult...]}`
- webhook 载荷：`POST <webhook_url>` JSON `{"title","message","source":"firerouter-iot","rule_id","ts"}`；ntfy：`POST <ntfy_url>/<ntfy_topic>`，body=message，Header `Title: <title>`、`Authorization: Bearer <token>`（有 token 时）、`Tags: iot`。超时 `timeout_sec`（默认 8s）。

### 3.7 实时推送（SSE）

`GET /api/events/stream`（Cookie 或 `?token=<token>` 鉴权）。`Content-Type: text/event-stream`，`Cache-Control: no-cache`，`X-Accel-Buffering: no`。连接后先发 `event: hello` + `data: {"ts":ms,"version":"..."}`；之后每 20s 注释心跳 `: ping`。SSE event 名 = `bus.EventType`，`data` 为 JSON：

| event | data |
|---|---|
| `telemetry` | `{"device_id","key","value","unit","ts"}` |
| `device_state` | `{"device_id","state":{...},"online","last_seen","rssi","battery"}`（一次上报聚合后发一条） |
| `device_availability` | `{"device_id","online","ts"}` |
| `device_event` | `{"device_id","type","name","data","ts"}` |
| `device_changed` | `{"action":"created|updated|deleted","device":{...},"device_id"}` |
| `rule_triggered` | `{"rule_id","rule_name","log":RuleLog}` |
| `rule_log` | `RuleLog` |
| `mqtt_client` | `{"action":"connected|disconnected","client_id","username","remote","ts"}` |
| `ble_status` | `{"status":{...与 /api/ble/status 同结构...}}`（状态变化/扫描进度/发现设备时推送） |

## 4. MQTT 主题与设备契约

详见 `docs/MQTT_CONTRACT.md`（摘要如下）。设备由 `protocol=mqtt` 的 `Device.address`（MQTT 命名空间，如 `esp32-1`）与 `Device.style` 决定主题布局：

- `style=cca80`（默认，自研 ESP32 规范）：
  - 遥测：`cca80/<addr>/telemetry`（JSON 对象 `{"temperature":23.4,"humidity":51}`，值可为数字/字符串/布尔或 `{"value":..,"unit":".."}`）；或单键 `cca80/<addr>/telemetry/<key>`（纯文本标量）
  - 状态：`cca80/<addr>/state`（JSON，保留消息，合并进 state）
  - 可用性：`cca80/<addr>/availability` 或 `/status`，payload `online` / `offline`（或 `1`/`0`；支持 LWT）
  - 元数据：`cca80/<addr>/meta`（保留 JSON `{"name","model","vendor","firmware","room","capabilities":[Capability...]}`）
  - 事件：`cca80/<addr>/event`（JSON `{"name":"button","data":{...}}`）或 `cca80/<addr>/event/<name>`
  - 命令结果：`cca80/<addr>/result`（JSON `{"command":"set","ok":true,"message":"..."}`）
  - 网关→设备命令：`cca80/<addr>/set`（JSON `{"command":"set","params":{...}}`）；按属性：`cca80/<addr>/set/<key>`（标量文本）
  - 自动注册：未知 addr 上报遥测/meta 且 `settings.auto_register=true` → 自动建 `Device`（id=`mqtt-<addr>`，按 key 推断 capabilities：temperature°C/humidity%/battery%/rssi/ power W/voltage V/current A/switch...）。
- `style=tasmota`：遥测读 `tele/<addr>/STATE`、`tele/<addr>/SENSOR`（JSON 拍平，键名标准化：POWER*→power、TEMP→temperature、HUM→humidity、RSSI→rssi、ENERGY.Power→power_w、Voltage→voltage、Current→current）；`tele/<addr>/LWT`（Online/Offline）→可用性；`stat/<addr>/RESULT` → 状态合并；命令 `cmnd/<addr>/<CMD>`（`set`+`params.power/state`→`cmnd/<addr>/POWER` payload `ON`/`OFF`；`set`+params 单值→`cmnd/<addr>/<CMD大写>` payload 值；无 params→payload 空（Tasmota 语义：Toggle/Status）；`read`→`cmnd/<addr>/STATUS`）。
- `style=esphome`：`<prefix>/sensor/<key>/state`、`<prefix>/binary_sensor/<key>/state`、`<prefix>/switch/<key>/state`、`<prefix>/light/<key>/state`（prefix= device.config.topic_prefix 或 addr）→遥测（键=`<key>`，binary ON/OFF→bool）；`<prefix>/status` 或 `<prefix>/<component>/<key>/availability` → 可用性；命令：`set` 的每个 param key → `<prefix>/<component>/<key>/command`（component：`light*`/`brightness`→light，其余→switch；可在 device.config.command_topics 中写 `{"paramKey":"完整topic"}` 覆盖）；`read` 不支持（400）。
- 出站命令一律 QoS0/1（QoS1 默认），retain=false；命令发布后 registry 写事件与审计。设备地址、`set:<key>` 的 key、Tasmota 参数 key、ESPHome `topic_prefix`/`command_topics` 覆盖值均按 MQTT topic 段合法性校验（禁止空、`/`、`+`、`#`、`$`、控制字符/空白），非法时返回 400 `invalid_params`；生成的 topic 会再次整体校验，防止 inline 发布注入意外主题。
- 入站与 retained 语义（2026-12-26 修复）：每条非 inline 客户端的 publish（无论是否 `retain`、QoS0/1）**恰好入站一次**（`OnPublish` 统一捕获；不再注册网关内部 `#` 订阅）。网关**不保存持久 retained，也不在启动/连接时回放 retained**（mochi 的 retained 仅在进程内存中供 MQTT 订阅者回放，进程重启后丢失；设备重连后应重新发布 retained 的 meta/availability）。网关自身不产生重复的遥测行、SSE 事件或规则触发。

## 5. Go 包接口（并行开发边界）

共享包（**已写好，不得修改**）：`internal/model`、`internal/bus`、`internal/adapter`、`internal/config`、`internal/buildinfo`、`web/embed.go`（`web.Static()` 返回 `fs.FS`）。`go.mod`/`go.sum` 由主控维护，子模块不得改。允许依赖：`github.com/mochi-mqtt/server/v2`（broker）、`github.com/godotdbus/dbus/v5`（实际为 `github.com/godbus/dbus/v5`）、`modernc.org/sqlite`、`github.com/eclipse/paho.mqtt.golang`（测试/模拟设备）、标准库。

### 5.1 `internal/ble`（BLE 适配器）

```go
type Config struct {
    Enabled bool; Fake bool; HCI string; HelperPath string; SudoPath string
    ScanDurationSec int; PeriodicScan bool; ScanIntervalSec int; OnlineTimeoutSec int; RecoverCooldownSec int
}
type Status struct { ... }        // JSON 字段严格按 §3.5
type RecoveryResult struct { Success bool `json:"success"`; StartedAt int64 `json:"started_at"`; FinishedAt int64 `json:"finished_at"`; Steps []RecoveryStep `json:"steps"`; Error string `json:"error,omitempty"`; Controller ControllerInfo `json:"controller"` }
type RecoveryStep struct { Name string `json:"name"`; OK bool `json:"ok"`; Detail string `json:"detail,omitempty"` }
type ControllerInfo struct { HCI string `json:"hci"`; Path string `json:"path"`; Address string `json:"address"`; Powered bool `json:"powered"`; Discovering bool `json:"discovering"` }
type ScanResult struct { Address string `json:"address"`; AddressType string `json:"address_type"`; Name string `json:"name,omitempty"`; RSSI int `json:"rssi"`; Services []string `json:"services,omitempty"`; Connectable bool `json:"connectable"`; FirstSeen int64 `json:"first_seen"`; LastSeen int64 `json:"last_seen"`; SeenCount int `json:"seen_count"`; ImportedDeviceID string `json:"imported_device_id,omitempty"` }
type ScanState struct { Scanning bool `json:"scanning"`; StartedAt int64 `json:"started_at"`; DurationSec int `json:"duration_sec"`; RemainingSec int `json:"remaining_sec"`; Auto bool `json:"auto,omitempty"`; Results []ScanResult `json:"results,omitempty"` } // Status.Scan 为扫描状态（结果列表在 GET /api/ble/scan 返回）
type GATTResult struct { Address, Name string; RSSI int; Connected bool; Services []GATTService; Readings map[string]any; Meta map[string]string; Error string }
func New(cfg Config, handler adapter.InboundHandler, logger *slog.Logger) *Adapter
func (a *Adapter) Name() string // "ble"
func (a *Adapter) Start(ctx context.Context) error
func (a *Adapter) Stop(ctx context.Context) error
func (a *Adapter) Discover(ctx context.Context) ([]adapter.DeviceCandidate, error)
func (a *Adapter) Command(ctx context.Context, dev *model.Device, cmd adapter.Command) error
func (a *Adapter) Status() Status
func (a *Adapter) Recover(ctx context.Context) (*RecoveryResult, error) // 冷却中返回错误 ErrRecoverCooldown
func (a *Adapter) StartScan(duration time.Duration) error
func (a *Adapter) StopScan() error
func (a *Adapter) ScanResults() []ScanResult
func (a *Adapter) ReadGATT(ctx context.Context, address string) (*GATTResult, error)
```
- 通过 BlueZ D-Bus（`org.bluez`：`org.freedesktop.DBus.ObjectManager`、`org.bluez.Adapter1`、`org.bluez.Device1`、`org.bluez.GattService1`、`org.bluez.GattCharacteristic1`）实现；D-Bus 不可用/控制器不存在/DOWN 时 `Status.Available=false` 并给出真实 `error`/`reason_code`。
- 恢复：优先 `sudo -n <HelperPath> ble-recover`（受控 root helper，仅做 rfkill unblock / hciconfig up / systemctl restart bluetooth / serdev 重绑重载 hci_uart）；helper 缺失/失败则按步直接尝试非特权步骤并如实记录；冷却 `RecoverCooldownSec`。**绝不调用 reboot/poweroff/网络命令**。
- Fake 模式（`Config.Fake=true`）：内置 2 个模拟 BLE 设备（电池+温湿度），支持扫描/读数/不可用状态模拟；用于单测与本地仿真。单测要求覆盖率 ≥70%（含解析、假后端、可用性逻辑），真实 D-Bus 路径通过 docker/板端实测记录。
- 另交付 `cmd/bleprobe/main.go`：独立诊断 CLI（`bleprobe -status|-recover|-scan -sec 8|-read <mac>`，可交叉编译 arm 后在板端运行）与 `deploy/firerouter-iot-helper`（POSIX sh root helper：`ble-recover` / `ble-status`）。

### 5.2 `internal/mqttbroker`（内置 Broker + MQTT/WiFi 适配器）

```go
type AuthInfo struct { Username string; Role string; DeviceID string; DeviceAddress string; Topics []string }
type AuthFunc func(username, password string) (AuthInfo, bool)   // 匿名（username==""）必须拒绝
type Config struct { Bind string; Port int; Enabled bool }
type ClientInfo struct { ClientID string `json:"client_id"`; Username string `json:"username"`; Remote string `json:"remote"`; ConnectedAt int64 `json:"connected_at"`; Subscriptions []string `json:"subscriptions,omitempty"` }
type Stats struct { Clients int `json:"clients"`; Subscriptions int `json:"subscriptions"`; MsgsReceived int64 `json:"msgs_received"`; MsgsSent int64 `json:"msgs_sent"`; MsgsDropped int64 `json:"msgs_dropped"` }
type Status struct { Enabled bool `json:"enabled"`; Running bool `json:"running"`; Bind string `json:"bind"`; Port int `json:"port"`; Clients []ClientInfo `json:"clients"`; Stats Stats `json:"stats"`; Error string `json:"error,omitempty"` }
func New(cfg Config, auth AuthFunc, handler adapter.InboundHandler, publishEvent func(bus.Event), logger *slog.Logger) *Service
func (s *Service) Name() string // "mqtt"
func (s *Service) Start(ctx context.Context) error
func (s *Service) Stop(ctx context.Context) error
func (s *Service) Reconfigure(ctx context.Context, cfg Config) error  // 热重启监听（端口/绑定/启停）
func (s *Service) Status() Status
func (s *Service) Discover(ctx context.Context) ([]adapter.DeviceCandidate, error) // 返回最近活跃的未知 namespace（可选，空亦可）
func (s *Service) Command(ctx context.Context, dev *model.Device, cmd adapter.Command) error // 实现 §4 出站命令；不支持的命令返回 adapter.ErrUnsupportedCommand（见下）
```
- 错误：定义 `var ErrUnsupportedCommand = errors.New("unsupported command")`（API 映射 400 `unsupported_command`）、`ErrInvalidParams`（400）。
- 用 mochi-mqtt v2 内嵌 broker（`listeners.NewTCP`），通过 Hook 实现：`OnConnectAuthenticate`（调用 AuthFunc，拒绝匿名/错误密码/禁用账号）、`OnACLCheck`（§3.4 ACL）、`OnConnect/OnDisconnect/OnSubscribed/OnUnsubscribed`（维护客户端统计并 `publishEvent(bus.Event{Type: bus.EvMqttClient,...})`）、`OnPublished/OnMessage` 或订阅内部 `#`（把入站消息规范化成 `adapter.Inbound` 交给 handler；含留存的 meta/availability 在启动/连接时回放可选）。注意 mochi 的 hook 签名以 v2.7.x 源码为准，写完后以真实 paho 客户端做集成测试（匿名被拒、错误密码被拒、device 账号只能读写自己的 namespace、telemetry→Inbound、Command→设备收到 `cca80/<addr>/set`）。
  - 2026-12-26 走读修订：入站统一由 Hook `OnPublish` 捕获（每条非 inline 发布恰好入站一次，见 §4）；**不再**使用订阅内部 `#` 的 inline 订阅，也**不做**启动/连接时的 retained 回放（mochi 无持久 retained 存储，见 `docs/MQTT_CODE_WALKTHROUGH.md`）。`connected` 事件在鉴权成功时发出（`OnConnect` 早于 `OnConnectAuthenticate`，不能在其中查客户端条目）；`OnDisconnect` 仅当断开连接仍是该 ClientID 的当前属主时才移除条目（同 ClientID 接管）；`clientEntry` 记录所属 `*mochi.Client`；提供 `ApplyUserChange(u, deviceAddress) int` 供账号 API 即时刷新或断开在线连接；`Status().Clients` 恒为数组（无客户端时 `[]`）；`Command` 尊重 ctx 取消、`buildCommand` 校验全部产出的 topic（非法 → `ErrInvalidParams`）。
- 入站解析放 `internal/mqttbroker/parse.go` 或 `internal/proto`（自选），必须对 cca80/tasmota/esphome 三种 style 单测（含未知/畸形 JSON 不 panic、数值/布尔/字符串转换、topic 非法丢弃）。
- 另交付 `cmd/iot-simdevice/main.go`（跨平台，paho 客户端）：模拟一台自研 ESP32 设备：参数 `-broker host:1883 -user -pass -id esp32-1 -style cca80|tasmota|esphome -interval 3s -temp 24.5 ...`；连接后订阅自己的命令主题、周期发布 telemetry（temperature/humidity/battery/rssi）与 availability(online, retained, LWT offline)、可选发布 meta；收到命令后执行并打印 `CMD topic payload` + 回复 result/state；`-once` 模式发布一次退出。用于真机验收（Windows 端运行）。

### 5.3 `internal/rules` + `internal/notify`（规则引擎与通知）

```go
// internal/notify
func New(getSettings func() model.NotifySettings, logger *slog.Logger) *Notifier
func (n *Notifier) Send(ctx context.Context, msg model.Notification) ([]model.NotifyResult, error)  // msg 需扩展 Channel 时用 SendChannel
func (n *Notifier) SendChannel(ctx context.Context, channel string, msg model.Notification) ([]model.NotifyResult, error)
func (n *Notifier) Test(ctx context.Context, channel, title, message string) ([]model.NotifyResult, error)

// internal/rules
type Storage interface {
    ListRules() ([]*model.Rule, error)
    GetRule(id string) (*model.Rule, error)
    SaveRule(r *model.Rule) error
    DeleteRule(id string) error
    AppendRuleLog(l *model.RuleLog) (int64, error)
    ListRuleLogs(ruleID string, limit int) ([]*model.RuleLog, error)
    PruneRuleLogs(beforeMS int64) (int64, error)
}
type Engine struct { ... }
func New(b *bus.Bus, st Storage, ctl model.DeviceController, notifier model.Notifier, logger *slog.Logger) *Engine
func (e *Engine) Start(ctx context.Context) error   // 加载规则、订阅 bus、启动调度循环
func (e *Engine) Stop()
func (e *Engine) List() []*model.Rule
func (e *Engine) Get(id string) (*model.Rule, bool)
func (e *Engine) Create(r *model.Rule) (*model.Rule, error)   // 校验+生成 id rule-<8hex>+时间戳+持久化+生效
func (e *Engine) Update(id string, r *model.Rule) (*model.Rule, error)
func (e *Engine) Delete(id string) error
func (e *Engine) RunNow(ctx context.Context, id string) (*model.RuleLog, error)  // 手动执行（忽略 enabled/cooldown），落日志
func (e *Engine) Logs(ruleID string, limit int) ([]*model.RuleLog, error) // ruleID=="" 全部
func ValidateRule(r *model.Rule) error
```
- 规则日志同时 `bus.Publish`：每次触发 `EvRuleTriggered`（Data:`{"rule_id","rule_name","log":<RuleLog>}`）与 `EvRuleLog`（Data: RuleLog 的 map 形式）。
- 触发/动作语义严格按 §3.3。通知动作调用 `notifier.SendChannel(ctx, action.Channel, model.Notification{Title,Message,RuleID,TS})`。
- 单测覆盖：threshold（含 for_sec、滞回、cooldown）、state（online/offline、属性）、event、schedule（every_sec / at）、delay、notify 模板、失败部分成功 status、RunNow；notify 单测用 httptest 验证 webhook/ntfy 请求头与载荷。要求覆盖率 ≥70%。

### 5.4 前端 `web/static/`（内嵌控制台，无构建步骤）

- 纯静态：`index.html` + `app.js`（可用 ES modules，拆多个 js 亦可）+ `styles.css` + 图标（favicon.svg 即可），**不得引用任何外部 CDN/字体/脚本**（板端离线；CSP：`default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'`）。不得使用内联 `<script>`；内联 `style` 属性/`<style>` 允许。
- 视觉风格参考 `E:\work\cca80\panel\web\src\styles\global.css`（深色 `--bg:#0b1220`、卡片 `#111a2e`、强调色 teal `#2dd4bf`、圆角 12px），但代码独立编写，**不得修改 panel 目录**。
- 路由（hash）：`#/login`、`#/devices`（列表+房间筛选+搜索+在线状态+新增设备弹窗）、`#/devices/<id>`（详情：属性卡片、控制按钮/开关/滑条、遥测历史表/迷你曲线、事件、编辑/删除、MQTT 凭据提示、BLE 设备"读取 GATT"按钮）、`#/rules`（列表+启停开关+新建/编辑表单：触发类型 threshold/state/event/schedule 动态字段 + 动作列表增删（device_command/notify/delay）+ 手动执行）、`#/logs`（规则执行日志，可按规则/状态筛选）、`#/settings`（MQTT：端口/绑定/启停+账号管理表格增删改；通知：webhook/ntfy+测试；留存；自动注册/离线超时；BLE 扫描/恢复设置）、`#/system`（系统状态：版本/运行时间/RSS/内存/磁盘/负载/温度/服务状态/MQTT/BLE 摘要/事件流状态）。
- 实时：登录后用 `fetch` 拿 token，再 `new EventSource('/api/events/stream?token='+token)`；断线自动重连；收到 `telemetry/device_state/device_availability/device_changed/rule_triggered/mqtt_client/ble_status` 更新当前视图（设备页无刷新更新数值与在线状态）；顶部显示连接状态小圆点。（**SSO 模式下**改用不带 token 的 `EventSource('/iot/api/events/stream')`，随同源 Cookie 由面板注入 SSO 头，见 §1.2（5）。）
- 鉴权流程：启动 `GET /api/auth/me` → 200 直接进控制台（SSO 已认证：`#/login`、空 hash、`#/` 一律落 `#/devices`，不再显示 IoT 登录表单）；401 `sso_required`/`auth-expired`（`/iot/` 下）→ 整页跳 `/login?redirect=%2Fiot%2F`；401 `unauthorized`（板端回环 fallback / 旧环境）→ 显示 IoT 登录页；`must_change_password=true`（仅非 SSO）→ 强制改密页（SSO 模式停用改密页/入口）；API 封装自动带 `Authorization: Bearer`（并支持 Cookie）+ `X-CSRF: 1`；SSO 模式退出 = 同源 `POST /api/auth/logout` 注销面板会话后整页 `/login`。
- 移动端可用：<760px 侧边栏折叠为顶部/底部导航，表格可横向滚动或卡片化；按钮触控 ≥40px。
- 交付 `web/static/index.html`、`app.js`（或 `js/*.js`）、`styles.css`、`favicon.svg`、`manifest.webmanifest`。用 `node --check` 验证每个 js 语法。**不要写 Vue/React/Vite 构建链**（板端无 node；以 `go:embed` 直接嵌入）。

## 6. SQLite 存储（`internal/store`，主控实现）

表：`users`（admin 密码 pbkdf2-sha256）、`sessions`、`devices(id,data JSON,updated_at)`、`telemetry(id,device_id,key,value_num,value_str,value_type,unit,ts)`、`events`、`rules(id,name,enabled,data,updated_at)`、`rule_logs`、`mqtt_users`、`audit_logs`、`kv`（settings 等）。WAL + synchronous=NORMAL；遥测批量事务写入（≤2s/批）；保留策略定时清理（天/行数/DB 大小上限）；DB 文件位于 `<data_dir>/iot.db`。

## 7. 端口与文件清单

- 仓库：`E:\work\cca80\iot-gateway`；文档：`docs/`；验收证据：`docs/evidence/`；脚本：`scripts/`（`build.ps1`、`deploy.ps1`、`accept-live.ps1`）；部署物：`deploy/`（`firerouter-iot.service`、`firerouter-iot-helper`、`firerouter-iot.sudoers`、`install-board.sh`、`setup-sso-key.sh`、`config.example.json`）。
- 板端 SSO 产物（§1.2）：`/etc/firerouter/`（root:root 0755）、`/etc/firerouter/sso.key`（root:firerouter-sso 0640）、组 `firerouter-sso`（cca80、firerouter-iot）。
- **禁止**改动：`E:\work\cca80\panel`、板端 `/etc/netplan`、`/etc/systemd/network`、`relayd` 单元/脚本、`firerouter-panel.service`、管理 IP `192.168.1.253`；**禁止**重启/断电板子。