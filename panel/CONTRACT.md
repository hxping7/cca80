# firerouter · Armbian 设备管理控制台 — 开发契约 v1.0

> 用户可见品牌：`firerouter`，副标题：`Armbian 设备管理控制台`；技术项目、服务名、二进制、路径、API 与硬件型号仍保留 `cca80-panel` / `CC-A80` 命名。

> 本文件是总工与开发/测试共享的唯一契约。前后端、根 helper、测试均以此为准；如需偏离，先改契约并由总工裁决。

## 1. 目标与硬约束

- 目标板：CC-A80（全志 A80，armv7l / armhf），Armbian 27.02 trixie minimal，内核 `6.12.123-legacy-sunxi`，2GB RAM / 7GB eMMC。
- 管理地址：当前为 `192.168.1.253/24`（`br0:1` 标签，br0 含 eth0+ccadummy0），`wlan0` 作为 STA 连接 `@PHICOMM_9F` 并由 relayd 做 3 地址伪桥；SSH 当前 `.253:22`。**管理 IP 已支持面板配置（`PUT /api/network/mgmt-ip` / helper `mgmt-set`）**：权威配置为 `/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf`，relayd 通过 `/etc/default/cca80-relayd`（`MGMT_IP`/`MGMT_CIDR`）动态读取当前管理 IP；部署/验收最终恢复 `192.168.1.253/24`。
- **绝不能**破坏 relayd、SSH 与当前管理地址；网络配置（WiFi/额外 IP/管理 IP）必须校验 + 两阶段确认 + 自动回滚（wifi/extra 120s，mgmt 180s，systemd timer 独立触发且 `AccuracySec=1s`）。管理 IP 变更会移除旧地址并断开当前连接，必须在倒计时内从新地址登录确认，否则自动回滚原管理 IP；不得在无回滚定时器保护下修改管理 IP。
- 产物：Go 单二进制（`linux/arm/v7`，`CGO_ENABLED=0`，纯标准库，无 CGO、无 SQLite 依赖）+ Vue3 PWA 前端嵌入二进制 + 受限 root helper；常驻 RSS 目标 < 30MB。
- 部署访问地址：当前管理面板 `http://192.168.1.253/`、IoT 控制台统一入口 `http://192.168.1.253/iot/`（**单登录**：未登录时由面板 302 到 `/login?redirect=<原路径>`，面板登录一次后进入嵌入式 firerouterIoT SPA 设备页；`/iot/*` 由面板 80 端口反代到本机回环 `http://127.0.0.1:8090`，原样保留 `/iot` 前缀；面板 `/iot` 代理在转发前校验面板会话并注入 SSO HMAC 头，详见 3.10）；面板 web 侧栏（`firerouterIoT` 分组：设备/规则/日志/设置/系统）与磁贴桌面均提供入口。`8090` 仅本机回环上游、不对外，旧 8090 独立前端与 80 端口旧 IoT 独立页面已取消；8080 不监听、不保留旧入口跳转。默认面板账号 `admin` / `cca80-admin`（部署脚本可通过 `CCA80_ADMIN_PASSWORD` 覆盖，首次登录后可在界面修改）。管理 IP 修改后访问地址对应当前管理 IP；部署/验收脚本支持 `CCA80_HOST`（或 `deploy.ps1 -TargetHost`）覆盖默认 `.253`。
- 项目根目录：`E:\work\cca80\panel`（WSL 内 `/mnt/e/work/cca80/panel`）。
- 不得主动 reboot/poweroff 开发板；不得修改 `cca80-iot` 服务/数据库/SSO 密钥、WiFi/SSO 配置；真实管理 IP 切换仅在已核实 systemd timer 自动回滚可用且能恢复最终基线 `.253/24` 时进行；真实 WiFi 切换仍不在管理链路执行（用校验/模拟/回滚测试替代并记录）。

## 2. 目录与产权

```
panel/
├── CONTRACT.md                 总工
├── go.mod / go.sum             backend-dev
├── cmd/cca80-panel/            backend-dev
├── cmd/cca80-panel-helper/     backend-dev
├── internal/{store,auth,app,sysinfo,netcfg,bluetooth,nathub,proxy,site,music,helper,helperclient,proc}/  backend-dev
├── web/                        frontend-dev（web/embed.go 除外，总工）
│   ├── embed.go                //go:embed all:dist ; package web ; var Dist embed.FS
│   ├── package.json / vite.config.js / index.html / src/** / public/**
│   └── dist/**                 构建产物（总工最终重建）
├── tests/intg-api.test.cjs     test-dev（黑盒集成/契约测试，node:test）
├── deploy/**                   总工
├── scripts/**                  总工（build/deploy；backend/frontend 可在自己目录内加辅助脚本）
├── docs/**                     总工
└── README.md                   总工
```

- backend-dev 不改 `web/**`、`tests/**`、`deploy/**`、`CONTRACT.md`。
- frontend-dev 不改 `internal/**`、`cmd/**`、`go.mod`、`tests/**`、`CONTRACT.md`、`web/embed.go`。
- test-dev 只写 `tests/**`，不改业务代码/构建产物。

## 3. 后端通用约定

- 仅 80 单入口：`CCA80_ADDR` 默认 `0.0.0.0:80`，面板进程只启动 80 一个 HTTP 监听；**不监听 8080、不提供旧入口跳转/兼容逻辑，也不存在 `CCA80_REDIRECT_ADDR` 配置**。systemd 单元以 `User=cca80` 运行并仅授予 `AmbientCapabilities=CAP_NET_BIND_SERVICE` 绑定 80；**不得设置 `CapabilityBoundingSet`**，避免影响经 sudo 调用的受限 helper。
- `/iot` 反向代理 + 面板 SSO 门禁：面板在 SPA 兜底 `GET /` 之前挂载 `/iot` 与 `/iot/`（含 GET/POST/PUT/DELETE/PATCH/OPTIONS），原样保留前缀与查询串（不 StripPrefix）转发到本机回环 `http://127.0.0.1:8090`；**必须先校验面板会话**（`cca80_session` Cookie 或面板 `Authorization: Bearer`），未登录 API 返回 401 `sso_required`，未登录页面导航 302 到 `/login?redirect=<QueryEscape(RequestURI)>`；已登录剥除客户端伪造的 `X-FireRouter-*`、`Authorization` 与 Cookie 中 `cca80iot_session`，注入 `X-FireRouter-User` 与 `X-FireRouter-Auth=lowercase_hex(HMAC-SHA256(key, username))`；密钥不可用时 fail-closed 503 `sso_unavailable`。不落入面板 SPA；上游不可达返回 502 `iot_unavailable`。保留 `X-CSRF`、其余 Cookie、`X-Forwarded-*` 等与 `Set-Cookie`/`Location` 响应头；SSE `/iot/api/events/stream` 不缓冲并逐事件 flush（面板 `http.Server.WriteTimeout=0`）；请求体 ≥1MiB 不被面板中间件拦截（IoT 自身上限由其决定）。`cca80-iot` HTTP 8090 仅绑定 `127.0.0.1`，不对外；8090 根路径不再提供独立 UI。完整契约见 3.10。
- 绝对地址生成：`/radio/:id/stream.m3u` 使用请求 `Host` 与 `X-Forwarded-Proto` 生成 `http(s)://<host>/radio/:id/stream`；Host 缺失/非法回退 `http://127.0.0.1`。电台状态/播放页/前端同源调用使用相对路径或 `location.origin`；不得写死端口。
- 数据目录：`CCA80_DATA_DIR`，默认 `/var/lib/cca80-panel`；目录结构：
  - `data.json`（0600 原子写入：临时文件 + rename）保存下述状态；文件不存在时初始化默认值。
  - `site/files/`（静态文件）、`music/`（本地面乐曲库）、`proxy/configs/`（生成的配置）、`proxy/runtime/`（待应用配置）、`backups/`。
- 环境变量：
  - `CCA80_ADMIN_PASSWORD`：首次初始化密码，默认 `cca80-admin`。
  - `CCA80_HELPER_BIN`：helper 可执行路径，默认 `/usr/local/libexec/cca80-panel-helper`。
  - `CCA80_HELPER_PREFIX`：可选，覆盖调用前缀（如 fake helper 脚本）；未设置且 euid!=0 时用 `sudo -n <helper>`；Windows/本地无 helper 时返回明确错误（`helper_unavailable`）。
  - `CCA80_USB_DIRS`：额外 USB 扫描根目录（逗号分隔，测试用）。
  - `CCA80_IOT_SSO_KEY_FILE`：可选，覆盖 `/iot` SSO HMAC 密钥路径；默认 `/etc/firerouter/sso.key`（64 位 hex，`root:firerouter-sso 0640`；显式 `Config.IoTSSOKeyFile` 优先于环境变量，环境变量优先于默认；单测用环境变量覆盖）。
  - `CCA80_VERSION`：构建时 ldflags 注入，默认 `dev`。
- API JSON：请求/响应 `Content-Type: application/json; charset=utf-8`；错误统一：
  `{"error":{"code":"snake_case","message":"中文可读信息"}}`，HTTP 状态 400/401/403/404/409/413/429/500/502/503/504。
- 认证：除 `GET /healthz`、`GET /site/**`、`GET /site-files/{name}`、`GET /assets/**`、`GET /`（SPA 资源）外，`/api/**` 全部需要认证（`/api/auth/login` 除外）。`/iot` 与 `/iot/**` 不走 `/api/**` 中间件，而由 `/iot` 代理自身执行面板会话门禁 + SSO HMAC 注入（未登录绝不转发上游；见 3.10）。
  - 登录成功返回 `{token, expires_at, user:{username}}`，并设置 Cookie `cca80_session=<token>; Path=/; HttpOnly; SameSite=Strict; Max-Age=43200`；中间件接受该 Cookie 或 `Authorization: Bearer <token>`。
  - 会话内存存储，12h 过期；重启需重新登录。密码使用随机盐 + 迭代 SHA-256（≥100000 次）存储；登录按 IP 限速（1 分钟最多 8 次失败，超限 429）。
- 请求体上限 8MB（上传文件接口 10MB）；该限制仅适用于面板自身 JSON/上传 API，`/iot/**` 反向代理不设面板层请求体限制（≥1MiB 请求体原样转发，由 IoT 网关自行限制）。
- 时间统一 RFC3339 UTC 字符串；ID 为随机 hex（≥12 字符）。

### 3.1 鉴权 API

| 方法 | 路径 | 请求 | 响应 |
|---|---|---|---|
| POST | `/api/auth/login` | `{username,password}` | `{token,expires_at,user:{username}}`；失败 401 `invalid_credentials` |
| POST | `/api/auth/logout` | - | `{ok:true}` |
| GET | `/api/auth/me` | - | `{username}` |
| POST | `/api/auth/password` | `{old_password,new_password}`（新密码 ≥6 位） | `{ok:true}`；旧密码错 403 `invalid_password` |

### 3.2 系统状态

`GET /api/system/status` →：
```json
{
  "hostname":"cubieboard4","os":"Armbian-unofficial 27.02.0-trunk trixie","kernel":"6.12.123-legacy-sunxi","arch":"armv7l",
  "uptime_seconds":1234,"load":[0.1,0.2,0.3],"cpu_temp_c":42.5,
  "memory":{"total":2055636,"used":200000,"available":1800000,"percent":10.2},
  "swap":{"total":2055000,"used":0,"percent":0},
  "disk":{"path":"/","total":7340000,"used":1300000,"available":5700000,"percent":19.1},
  "time":"2026-12-25T00:00:00Z",
  "panel":{"version":"1.0.0","started_at":"...","pid":123},
  "services":{"panel":"active","relayd":"active","networkd":"active","bluetooth":"active","proxy":"inactive"}
}
```
- 读 `/proc/*`、`/sys/class/thermal/thermal_zone0/temp`（无则省略或 null）、`statfs("/")`；service 状态用 `systemctl is-active`（超时 2s，缺失返回 `unknown`）。

### 3.3 网络 / WiFi

网络状态文件由 helper 写入 `/run/cca80-panel-net.json`（panel 读取）：
`{"id":"...","action":"wifi|extra|mgmt","target":"...","expires_at":"RFC3339","backup":"..."}`；无文件 → `pending:null`（`target` 为可选兼容字段，旧 pending 文件可无该字段）。

- `GET /api/network/overview` →：
```json
{
 "interfaces":[{"name":"br0","mac":"...","state":"UP","flags":["UP","LOWER_UP"],"mtu":1500,"addresses":[{"family":"inet","address":"192.168.1.253","prefix":24,"cidr":"192.168.1.253/24","label":"br0:1"}],"rx_bytes":0,"tx_bytes":0}],
 "routes":[{"dst":"default","gateway":"192.168.1.254","dev":"wlan0","metric":600}],
 "dns":["223.5.5.5","114.114.114.114"],
 "management_ip":"192.168.1.253",
 "management_cidr":"192.168.1.253/24",
 "relayd":{"active":true,"rules_ok":true,"route_ok":true},
 "extra_addresses":[],
 "pending":{"id":"...","action":"wifi","target":"SSID","expires_at":"..."}|null
}
```
  数据来自 `ip -j addr`、`ip -j route`、`ip rule show`、`resolvectl status` 或 `/etc/resolv.conf`；`management_ip`/`management_cidr` 从权威配置 `10-mgmt-label.conf` 的 `Address=` 读取（回退 `/etc/default/cca80-relayd` 的 `MGMT_CIDR=` 或 `br0:1` 标签），`extra_addresses` 排除当前管理 IP，始终为数组（空为 `[]`）；Windows 桩返回 `management_ip=""`、`management_cidr=""`、`extra_addresses=[]`。
- `GET /api/network/wifi/status` → `{interface:"wlan0",connected:true,ssid,bssid,freq_mhz,signal_dbm,ip,gateway,dns,error?}`
- `GET /api/network/wifi/scan` → `{networks:[{ssid,bssid,signal_dbm,channel,freq_mhz,security,connected}]}`（调用 helper `wifi-scan`；先把 wlan0 置 UP 再扫描，去掉隐藏 SSID；按 signal 降序去重）
- `POST /api/network/wifi/connect` `{ssid,password?,hidden?}` → 校验非空 SSID（≤32 字节）、密码 0 或 8–63；helper 两阶段应用（120s）→ `{ok:true,pending_id,expires_at,target,message}`；校验失败 400；已有 pending 时 helper 返回 `pending_exists`。
- `PUT /api/network/mgmt-ip` `{cidr:"192.168.10.253/24"}`（兼容裸 IPv4→补 `/24`）→ `ValidateMgmtCIDR` 校验并规范化 → helper `mgmt-set --cidr <CIDR>`（两阶段 180s）→ 成功 `{ok:true,pending_id,expires_at,target,message}`；与当前管理 IP 相同返回 200 `{ok:true,unchanged:true,target,message}`（幂等）；校验失败 400 `invalid_argument`；helper 拒绝（与额外 IP 冲突、已有 pending `pending_exists`、校验/应用失败）走 `writeHelperError`（冲突为 502 `invalid_argument`）。
- `POST /api/network/confirm` `{id}` → `{ok:true}`；id 不匹配 409 `no_pending`。对 `mgmt` 同样仅停 timer、删 pending（确认保持新管理 IP）。
- `POST /api/network/rollback` `{id?}` → `{ok:true}`；无 pending 409；`mgmt` 恢复 `10-mgmt-label.conf` + `/etc/default/cca80-relayd` → `networkctl reload` → 重启 relayd。
- `PUT /api/network/extra` `{addresses:["192.168.1.250/24", "..."]}` → 0–4 个合法 IPv4 CIDR（前缀 1–32，拒绝网络/广播地址，拒绝重复条目）→ helper 两阶段应用（120s）→ `{ok:true,pending_id,expires_at,target,message}`；**不再硬编码拒绝 `192.168.1.253`**：helper `cmdExtraSet` 读取当前管理 IP，若与管理 IP 相同则拒绝（如当前管理 IP 仍为 `.253` 时 `.253` 冲突；管理 IP 改为 `192.168.10.253` 后 `.253` 可作为额外地址）。
- 说明：`wlan0` 维持 DHCP；`br0` 管理地址（`br0:1`）由 `10-mgmt-label.conf` 定义并可由 `mgmt-set` 修改；`eth0` 为 br0 桥接成员，不支持单独配 IP。两阶段超时 wifi/extra 120s、mgmt 180s，未 confirm 自动回滚并重启 relayd。apply 后 helper 必须校验：br0 持有当前管理 CIDR（mgmt 变更时新 CIDR 出现、旧 CIDR 消失、原额外地址保留）、relayd active（mgmt 时进程 `-L` 为新 IP）、`ip rule` 16800/16802 存在、table 16800 路由 `src` 为当前管理 IP；失败立即回滚并返回错误。`helperclient.call` 使用 `context.WithoutCancel` + 独立 45s 超时，浏览器断连不得杀掉 helper。

### 3.3.1 首启初始化向导（`/setup`）

- 场景：通用镜像不预置 WiFi 凭据（`/etc/netplan/20-br0-cca80.yaml` 无 `wifis` 块），开机由 `cca80-setup-dhcp.service`（`dnsmasq-base`）在 br0 提供临时 DHCP（`192.168.1.200-240/24`，网关/DNS 见配置），首次网口访问 `http://192.168.1.253/` 登录后进入 `/setup` 向导配置 WiFi；配置成功并确认后 helper 停止 setup DHCP 并启动 relayd。
- `GET /api/setup/status`（需登录）→ 调 helper `setup-status`：
  `{wifi_configured,bool, wifi_connected,bool, ssid?, wifi_ip?, management_ip, management_cidr, setup_dhcp_active,bool, relayd_active,bool, helper_available:true, setup_completed,bool, setup_required,bool}`；`setup_completed` 为面板数据目录中 `setup-done` 标记存在；`setup_required = !setup_completed && !wifi_configured`；helper 不可用时返回 200 `{helper_available:false,setup_required:false,setup_completed,wifi_configured:false,wifi_connected:false}`；其他 helper 错误按统一 `writeHelperError` 映射。
- `POST /api/setup/complete`（需登录，幂等）→ 在 `CCA80_DATA_DIR`（默认 `/var/lib/cca80-panel`）原子写入 `setup-done`（RFC3339 时间戳）→ `{ok:true,setup_completed:true}`；失败 500 `setup_mark_failed`。用于向导「完成并进入面板」或「暂时跳过向导」；已有 WiFi 配置的旧板即使没有标记也不要求重跑向导。
- 前端 `/setup`：三步向导——1) 管理员密码（默认提示 `admin / cca80-admin`，可跳过）；2) WiFi 扫描/选择/连接（沿用两阶段确认横幅：确认保持 / 立即回滚 / 倒计时自动刷新）；3) 完成页核对 WiFi/管理地址/setup DHCP/relayd 状态，`setup_required` 时「完成并进入面板」需 `wifi_configured && wifi_connected`，也可「暂时跳过向导」（调用 `/api/setup/complete`）。登录成功后若目标为 `/` 且 `setup_required` 为 true，自动跳 `/setup`；侧栏「系统设置」增加「初始化向导」入口。

### 3.4 蓝牙

- `GET /api/bluetooth/status` → `{available:bool,powered:bool,discovering:bool,address,name,hci:"hci0",paired?:bool,error?}`（`paired:true` 仅配对成功响应中的 status 附带）。
- `POST /api/bluetooth/power` `{on:bool}` → `{ok:true,status:{...}}`；无控制器/固件失败返回 409 `bluetooth_unavailable` 且 message 说明。
- `POST /api/bluetooth/scan` `{seconds?:8}`（3–15）→ `{ok:true,devices:[{mac,name,paired,connected}],status:{...}}`；无控制器返回 409 `bluetooth_unavailable`。
- `GET /api/bluetooth/devices` → `{devices:[...]}`（`bluetoothctl devices` 缓存列表，操作成功后更新）。
- `POST /api/bluetooth/pair|connect|disconnect|remove`，body `{mac:"XX:XX:XX:XX:XX:XX"}`；沿用 auth/CSRF 与 `/api/bluetooth/power`、`/scan` 相同。MAC 必须是 6 组十六进制（大小写兼容，规范成大写），拒绝空/非法/广播 `FF:FF:FF:FF:FF:FF`；handler 校验失败返回 400 `invalid_argument`，不调用 helper；helper 层再校验一次。成功 200 `{ok:true,devices:[{mac,name,paired,connected}],status:{...},message?:"..."}`（`devices` 为操作后刷新列表；`pair` 成功后自动 `trust`，status 带 `paired:true`，message 说明已自动信任）。错误映射：`invalid_argument`→400；`bluetooth_unavailable`→409；helper 的 `bluetooth_pair_failed`（含认证失败/超时/设备不可用/未扫描，message 说明可读原因并提示需要输入配对码/人工确认的设备用 SSH `bluetoothctl` 交互配对）、`bluetooth_connect_failed`、`bluetooth_disconnect_failed`、`bluetooth_remove_failed`→409；未知 helper 错误→502 且保留原始 code/message（不吞成 `bluetooth_unavailable`）。设备不存在/未扫描时 helper 预检直接返回 409（不等待 12s 超时）；同一时刻仅允许一个蓝牙操作（Power/Scan/Pair/Connect/Disconnect/Remove 由 `Service.opMu` 串行化）。

### 3.5 NatHub

- `GET /api/nathub` → `{web_url,api_url,updated_at}`
- `PUT /api/nathub` `{web_url,api_url}` → 校验为空或 `http://`/`https://` URL（≤512 字符，无空白）→ 保存并返回同 GET。
- `GET /api/nathub/status` → `{configured:bool,web:{configured,url,reachable,http_status,latency_ms,error?},api:{...}}`；未配置项 `configured:false`；请求超时 3s，不跟随超过 3 次重定向；网络错误不返回 5xx，而是 `reachable:false,error`。

### 3.6 代理管理（类 v2rayN）

数据结构（存 `data.json`）：
```json
"proxy": {
 "subscriptions":[{"id":"...","name":"...","url":"...","node_count":3,"updated_at":"...","last_error":""}],
 "nodes":[{"id":"...","subscription_id":"","name":"香港 01","protocol":"vmess","server":"1.2.3.4","port":443,"uuid":"...","password":"","method":"","alter_id":0,"security":"auto","network":"ws","tls":true,"sni":"","host":"","path":"/","alpn":[],"flow":"","service_name":"","allow_insecure":false,"raw_link":"","updated_at":"..."}],
 "active_node_id":"","routing_mode":"rule","core":"auto","socks_port":1080,"http_port":1081,
 "rules":[{"id":"...","type":"domain_suffix","value":"cn","action":"direct"}]
}
```
- 协议支持：`vmess`、`vless`、`trojan`、`shadowsocks`（必需）；`hysteria2`、`tuic`（可选，须解析并在 sing-box 配置中支持）。
- 订阅解析：HTTP GET（http/https，≤2MB，10s，最多 3 次重定向）→ 若整体为 base64 则解码 → 按行解析分享链接；忽略空行/注释/无法识别行；至少识别 1 个节点否则 400 `no_nodes`。
- 节点字段校验：protocol ∈ {vmess,vless,trojan,shadowsocks,hysteria2,tuic}；server 非空；port 1–65535；vmess/vless/tuic 需 uuid；ss 需 method+password；trojan/hysteria2 需 password。
- 路由规则类型：`domain`（精确/子域匹配）、`domain_suffix`、`ip_cidr`、`port`；动作：`direct`/`proxy`/`block`。value 非空；ip_cidr 用 net.ParseCIDR 校验；port 1–65535 或 `a-b` 范围；domain 不含空格/协议。
- 生成配置：
  - sing-box：`inbounds` socks(`127.0.0.1:1080`) + http(`127.0.0.1:1081`)（端口取设置）；`outbounds` 至少 `proxy`（节点协议类型/字段）、`direct`、`block`；`route.rules` 将规则映射为 `{domain|domain_suffix|ip_cidr|port, outbound}`，`route.final`：`routing_mode=direct→"direct"`，其余 `"proxy"`；`global` 时规则仍可写入但 final=proxy。
  - xray：`inbounds` socks + http；`outbounds` `proxy`、`direct`(freedom)、`block`(blackhole)；`routing.rules` 映射 domain/ip/port → outboundTag，`routing.domainStrategy:"AsIs"`；`hysteria2/tuic` 节点在 xray 下报错 400 `xray_unsupported_protocol`。
  - 生成文件：`<data>/proxy/configs/sing-box.json`、`xray.json`（0600）；返回预览。
- 核心探测：`xray version` / `sing-box version`（PATH 或 `/usr/local/bin`、`/usr/bin`）；`core="auto"` 选 sing-box 优先，其次 xray；均未安装时生成仍成功，start 返回 409 `core_not_installed`（message 指明安装路径）。**板端现状（2026-12-25）**：已安装 `/usr/local/bin/sing-box` 1.14.11 与 `/usr/local/bin/xray` 26.12.22（armv7 静态单文件，root:root 0755），overview 实时探测两者 `installed:true`；尚无订阅/节点/规则，未启动真实代理。
- API：
  - `GET /api/proxy/overview` → `{subscriptions,nodes,active_node_id,routing_mode,core,socks_port,http_port,rules,cores:{xray:{installed,path,version},sing_box:{installed,path,version}},core_selected,status:{running,core,core_path,pid,active_node_id,last_error,updated_at}}`；**`subscriptions`/`nodes`/`rules` 始终为非 nil 数组，空库返回 `[]` 而非 `null`**；`GET /api/proxy/nodes`、`GET /api/proxy/rules` 同样返回 `[]`。
  - `POST /api/proxy/subscriptions` `{name?,url}`（拉取导入）；`POST /api/proxy/subscriptions/import` `{name?,content}`（原始文本/base64 导入，供离线与测试）；均返回 `{subscription,nodes}`；同 URL 覆盖该订阅旧节点。
  - `POST /api/proxy/subscriptions/:id/refresh` → `{subscription,nodes}`；`DELETE /api/proxy/subscriptions/:id`（同时删除其节点；若激活节点被删则清空激活）。
  - `GET /api/proxy/nodes` → `{nodes}`；`POST /api/proxy/nodes` `{link}` 或完整节点字段；`PUT /api/proxy/nodes/:id`；`DELETE /api/proxy/nodes/:id`。
  - `POST /api/proxy/nodes/:id/activate` → `{ok:true,active_node_id}`（仅设置激活；若代理运行中则自动重新生成并重启，失败返回错误）。
  - `POST /api/proxy/speedtest` `{node_ids?:[],timeout_ms?:3000}` → `{results:[{node_id,name,ok,latency_ms,error?}]}`；TCP 拨号 server:port，并发 ≤5，timeout 500–10000。
  - `PUT /api/proxy/settings` `{routing_mode?,core?,socks_port?,http_port?}` → 校验端口 1024–65535 且互不相同；返回 overview。
  - 规则：`GET /api/proxy/rules`、`POST /api/proxy/rules` `{type,value,action}`、`PUT /api/proxy/rules/:id`、`DELETE /api/proxy/rules/:id`。
  - `POST /api/proxy/generate` → 生成两份配置并返回 `{selected_core,configs:{sing_box:{path,config},xray:{path,config}|null},error?}`（xray 不支持当前协议时 xray 配置置 null 并给 `xray_error`）。
  - `POST /api/proxy/start` → 需有激活节点；生成选中核心配置 → helper `proxy-start --core <sing-box|xray> --config <data>/proxy/runtime/config.json` → 成功返回 `{ok:true,status}`；缺失核心 409；配置非法 400。
  - `POST /api/proxy/stop` → `{ok:true,status}`；`POST /api/proxy/restart` 同 start 逻辑。
- 状态：`status.running` 以 helper/systemd 查询（`cca80-proxy.service`）；本地面板（无 helper）返回 `running:false,last_error:"helper unavailable"` 不报 500。

### 3.7 个人站点

- 页面：`{id,slug,title,content_html,published,updated_at}`；slug 正则 `^[a-z0-9][a-z0-9-]{0,63}$`；title 1–120；content_html ≤500KB；首次初始化创建示例页 `welcome`（published=true）。
- 文件：存放在 `<data>/site/files/<name>`；name 仅允许 `^[A-Za-z0-9._-]{1,100}$` 且不含 `..`；允许扩展名：html,htm,css,js,json,txt,md,png,jpg,jpeg,gif,webp,svg,ico,pdf,mp3,mp4；单文件 ≤10MB；同名覆盖。
- API：
  - `GET /api/site/pages` → `{pages}`；`POST /api/site/pages`（slug/title/content_html/published?）；`PUT /api/site/pages/:id`；`DELETE /api/site/pages/:id`；slug 冲突 409 `slug_exists`。
  - `GET /api/site/files` → `{files:[{name,size,updated_at,url:"/site-files/<name>"}]}`
  - `POST /api/site/files`：支持 `multipart/form-data`（字段 `file`）或 JSON `{name,content_base64}` → `{file}`；非法 400/413。
  - `DELETE /api/site/files/:name` → `{ok:true}`。
  - `GET /api/site/overview` → `{site_url:"/site/",pages_count,files_count,home_slug}`
- 公开页面（无需登录）：
  - `GET /site/` → HTML 页面索引（列出 published 页面，转义输出；空则提示）。
  - `GET /site/{slug}` → published 页面原始 `content_html`（404 若未发布/不存在）；响应头 `X-Content-Type-Options: nosniff`、`Content-Security-Policy: default-src 'self' https: http: 'unsafe-inline' 'unsafe-eval' data: blob:; img-src * data: blob:; media-src * data: blob:;`。
  - `GET /site-files/{name}` → 文件内容（正确 Content-Type，`http.ServeContent` 支持 Range），404/400 非法名。

### 3.8 音乐与电台

- 曲库根目录：`<data>/music`（本地，递归扫描）+ USB 根目录（`/media`、`/mnt`、`/run/media` 下已挂载目录，扫描音频文件；可通过 `CCA80_USB_DIRS` 增加；同一文件去重）；扩展名：mp3,flac,wav,ogg,m4a,aac,opus。单次扫描上限 5000 首，结果缓存 15s（可被 `/api/music/library?refresh=1` 强制刷新）。
- 曲目：`{id(sha1(path)前16位),title,artist,album,duration?,size,path,source:"local"|"usb",ext,url:"/api/music/tracks/<id>/stream"}`；mp3 尽可能解析 ID3v2 title/artist/album，失败回退文件名/目录名；`source=usb` 的 path 不回传给前端（只回相对显示名），本地路径也不返回绝对路径（仅返回 `rel` 相对路径/文件名）；安全：stream 只允许曲库扫描到的 id 对应文件。
- API（均需登录）：
  - `GET /api/music/library?q=&source=all|local|usb&refresh=1` → `{tracks,counts:{local,usb,total},usb_mounts:[...],last_scan}`
  - `POST /api/music/upload`：`multipart/form-data` 上传到 `<data>/music`，字段名 `files`（兼容 `file`），可多文件。限制：单文件 ≤100MiB、单次 ≤20 个、单次请求总计 ≤512MiB；扩展名 mp3/flac/wav/m4a/ogg/aac/opus（忽略大小写）。文件名清洗：兼容 `C:\fakepath\...` 与 `../` 路径，仅取 basename、拒绝控制字符/空名/纯点号，扩展名小写化并截断至 ≤180 字节；同名不覆盖，自动追加 ` (1)`、` (2)` 等后缀；落盘后立即刷新曲库缓存（无需再传 `refresh=1`）。成功 200 → `{ok:true,uploaded:[{name,size,track}],errors:[{filename,code,message}]}`（部分成功时 `errors` 列出失败项，`code` 如 `unsupported_type`/`file_too_large`/`empty_file`/`invalid_filename`/`too_many_files`）；全部失败 → 400 `invalid_file`（仅因单文件超限时 413 `too_large`）；请求体超总限 → 413 `too_large`；非 multipart 或缺少文件字段 → 400 `bad_request`；未登录 401。
  - `GET /api/music/tracks/:id/stream` → 音频流（Range 支持，`http.ServeContent`）；404 若 id 不存在。
  - `GET /api/music/playlists` → `{playlists:[{id,name,track_ids,updated_at}]}`；`POST` `{name,track_ids?}`；`PUT /:id` `{name?,track_ids?}`；`DELETE /:id`；校验 name 1–80，track_ids 可含未扫描/不存在 ID 但需去重，≤500。
  - `GET /api/music/radios` → `{radios:[{id,name,url,description,updated_at}]}`；`POST` `{name,url,description?}`；`PUT /:id`；`DELETE /:id`；name 1–80，url http/https ≤1024。
  - `GET /api/music/radios/:id/stream` → 后端反代上游直播流（需登录；转发 `Content-Type`、`icy-*` 可选、状态码；`io.Copy` 流式 + Flush；上游 response header 超时 12s；非 2xx 返回 502 `upstream_error`；客户端断开即取消上游请求）。注意：`<audio>` 无法带 Bearer，依赖同源 Cookie；前端使用相对 URL。
  - `GET /api/music/outputs` → `{mode,modes:["browser","usb","bluetooth"],browser:{available:true},usb:{available,cards:[...],devices:[...]},bluetooth:{available,powered,address,a2dp_ready,note},local_player:{installed,path}}`；`PUT /api/music/outputs` `{mode}` 持久化偏好。
  - 本地面板播放（可选增强）：`POST /api/music/local-play` `{track_id?|radio_id?,mode:"usb"|"bluetooth"}`（需 helper 且本机 `mpv` 可用；否则 409 `local_player_unavailable`）；`POST /api/music/local-stop`；`GET /api/music/local-status`。board 无 mpv 时 UI 应明确提示浏览器播放可用、USB/BT 需装 mpv/A2DP sink。
- **自建电台（用曲库播放列表/全部曲库驱动，主入口）**：
  - 数据模型（存 `data.json` 的 `music.stations`）：`{id,name,description,source:"playlists"|"all",playlist_ids:[],mode:"sequential"|"random"|"loop",running,created_at,updated_at}`；旧 data.json 缺少 `stations` 字段时在启动默认值阶段迁移为 `[]` 并落盘。旧 `music.radios`（公网电台代理）保留仅作兼容，不删除、不迁移。
  - 播放语义：`sequential` 按播放列表顺序（多列表按选择顺序拼接去重 / `all` 按曲库顺序）首尾循环；`random` 每轮洗牌、轮内不重复且跨轮避免首尾重复；`loop` 单曲循环（首曲循环）。时间线由服务端统一调度：按 `current.started_at + duration` 到点自动推进，所有听众共享同一 `current` / 进度 / `next` / `upcoming`（最多 5 首）/ `history`（新→旧最多 20 条）与 `listeners`。`running=true` 的电台在面板进程启动时自动恢复；恢复失败则置 `running=false` 并记录 `last_error`。
  - 非 MP3 策略：仅接受扩展名 `.mp3` 且能被 MPEG Layer III 帧探测（`internal/music/mp3probe.go`，支持 ID3v2 偏移、CBR/VBR Xing/Info、VBRI）的曲目；其它扩展名/无法解析的 mp3 在创建、更新、启动时过滤并返回 `warnings`（如“已忽略 N 首非 MP3 曲目…”），过滤后无可用 MP3 → 400 `no_mp3_tracks`。**不支持混合容器硬拼**：不把 flac/wav/ogg 等拼进同一条流，避免破音；M3U/播放页/状态只展示过滤后的有效 MP3。
  - 管理 API（均需登录）：
    - `GET /api/music/stations` → `{stations:[StationView]}`；`POST /api/music/stations` body `{name,description?,source?,playlist_ids?,mode?,autostart?}` → `{station,warnings}`；`PUT /api/music/stations/:id`（字段同创建，可部分更新）；`DELETE /api/music/stations/:id`；`POST /api/music/stations/:id/start`、`POST .../stop`；`GET .../status` → `StationStatus` 顶层。
    - 校验：`name` 1–80；`source` 默认 `playlists`（可选 `all`）；`mode` 默认 `sequential`（`sequential|random|loop`）；`source=playlists` 时 `playlist_ids` 非空且存在。错误码：400 `invalid_name`/`invalid_mode`/`invalid_source`/`invalid_playlists`/`playlist_not_found`/`no_mp3_tracks`，404 `station_not_found`，503 `station_stopped`。
  - 公开入口（无需登录，`/radio` 非 `/api` 不走鉴权中间件）：`GET /radio/:id/stream`（MP3 连续流）、`GET /radio/:id/stream.m3u`（`audio/x-mpegurl`，绝对流地址并清洗换行）、`GET /radio/:id/status`（`StationStatus` JSON）、`GET /radio/:id`（HTML 播放页，含 `<audio>`、状态/进度/历史/待播/复制/播放与断流自动重连；CSP 允许同源 media）。
  - 连续流：`audio/mpeg`，4KB 分块按 `started_at + bytesSent/BytesPerSec` 实时节流输出并对齐共享时间线；中途加入按当前曲目字节偏移近似定位（CBR 做帧对齐）；切歌/停播由调度器通知连接，持续续播不中断。响应头含 `Content-Type: audio/mpeg`、`Cache-Control: no-store`、`icy-name`、`icy-description`、`icy-br`、`X-Now-Playing`；`HEAD` 返回 200 且不占听众；停播后新连接/已停流返回 503 `station_stopped`。已有听众人数实时反映在状态与 `listeners`。`StationStatus` 字段：`station_id,name,description,source,playlist_ids,mode,running,listeners,current{id,title,artist,album,duration,ext,url,started_at,started_at_unix,progress_sec,duration_sec,remaining_sec,position}|null,next{...}|null,upcoming[],history[{id,title,artist,started_at,ended_at,duration_sec}],queue_length,excluded_non_mp3,last_error,stream_url,m3u_url,page_url,server_time,server_time_unix`。

### 3.9 健康检查与静态资源

- `GET /healthz`（无鉴权）→ `{ok:true,version,time}`。
- 静态：`GET /assets/*`、`GET /manifest.webmanifest`、`GET /sw.js`、`GET /icons/*`；其余非 `/api`、非 `/site*`、非 `/iot*` GET → SPA `index.html`。
- 安全响应头：`X-Content-Type-Options: nosniff`、`X-Frame-Options: SAMEORIGIN`（NatHub iframe 自身用外部站点，不设全局 DENY）、`Referrer-Policy: same-origin`；API 不缓存。

### 3.10 IoT 网关反向代理与面板 SSO（`/iot`）

- 路由（firerouterIoT 整合后）：`/iot/api` 与 `/iot/api/*` 所有方法继续走受保护反向代理到 `http://127.0.0.1:8090`（不 StripPrefix、不改写查询串）；`GET /iot` 与 `GET /iot/` 已登录 302 到面板 SPA `/iot/devices`，未登录 302 到 `/login?redirect=%2Fiot%2Fdevices`（`no-store`）；`GET /iot/*` 非 API 的真实 SPA 路由（`/iot/devices`、`/iot/rules`、`/iot/logs`、`/iot/settings`、`/iot/system` 等）已登录直接返回面板 firerouter SPA（内嵌 firerouterIoT 视图，不再返回 IoT 独立前端），未登录 302 面板登录；非 GET 且非 `/iot/api` 的真实 SPA 路由返回 JSON `405 method_not_allowed`（`Allow: GET`），不再透传 IoT 独立前端页面。`/iotx` 等非 `/iot` 子树仍走面板 SPA。
- **旧独立 IoT 静态 URL 明确下线（404 JSON 例外）**：`/iot/manifest.webmanifest`、`/iot/sw.js`、`/iot/styles.css`、`/iot/favicon.svg`、`/iot/index.html`、`/iot/js`、`/iot/js/`、`/iot/js/*`（含查询串）在 `GET /iot/{rest...}` 之前按精确路径 + `GET/POST/PUT/DELETE/PATCH/OPTIONS` 注册，**无论是否登录、无论方法**一律直接返回 `404` JSON：`{"error":{"code":"not_found","message":"旧独立 IoT 静态资源已下线，请使用面板入口"}}`，`Content-Type: application/json; charset=utf-8`，`Cache-Control: no-store`，无 `Location`；不 302 登录、不返回面板 SPA HTML、不命中 IoT 上游。面板自身 `GET /manifest.webmanifest` 仍返回 200 JSON（`name:"firerouter"`），`/iot/api/*` 反代与 SSO 不变。
- 上游：默认 `http://127.0.0.1:8090`（`Config.IoTUpstream` 仅供测试覆盖；生产固定本机回环，不对外）；`cca80-iot` HTTP 仅监听 `127.0.0.1:8090`（保留回环 API/SSE 上游），外部连接应被拒绝；旧 8090 独立前端/80 端口旧 IoT 页面均已取消，8090 不再承载用户页面。
- 入口：面板 web 侧栏“firerouterIoT”分组（设备/规则/日志/设置/系统，Vue Router 路由 `/iot/devices|rules|logs|settings|system`，仅在这些路由挂载 SSE，离开/`pagehide` 时关闭 SSE 避免同源连接池耗尽），磁贴桌面“IoT 网关”磁贴（`/iot/devices`，展示同源 `GET /iot/api/healthz` 的运行中/离线与版本号，未登录 401 或失败显示离线不影响其他磁贴）；品牌统一为 `firerouterIoT`，不再出现 `CC-A80 IoT` 独立页面；前端源码与构建产物不得出现 8090 入口引用。
- **共享密钥**：`/etc/firerouter/sso.key`（64 位小写 hex，`root:firerouter-sso 0640`，由 IoT 侧负责创建；面板只读）。路径解析优先级：`Config.IoTSSOKeyFile`（单测显式）> 环境变量 `CCA80_IOT_SSO_KEY_FILE` > 默认 `/etc/firerouter/sso.key`。每次请求读取并 trim，要求恰为 64 位 hex；key 原始字节用于 HMAC（与 IoT `iot-gateway/internal/api/sso.go` 一致）。面板服务 `deploy/cca80-panel.service` 必须带 `SupplementaryGroups=firerouter-sso`；`deploy/install-board.sh` 幂等确保系统组 `firerouter-sso` 存在、包含 `cca80`（不覆盖已有 key：key 不存在时 `umask 077; set -C`/noclobber 原子生成，存在则 `chown root:firerouter-sso` + `chmod 0640` 并校验格式，日志不打印 key）。
- **会话门禁**：每个 `/iot` 请求先校验面板会话（`cca80_session` Cookie，或面板 `Authorization: Bearer <token>`；失效 Cookie + 有效 Bearer 仍通过）。
  - 未登录 API：`/iot/api/...`（或任何未登录非 GET 请求）返回 `401` JSON `{"error":{"code":"sso_required","message":"请先登录 firerouter"}}`，带 `Cache-Control: no-store`；不连上游。
  - 未登录页面导航：GET 且路径非 `/iot/api/` 的真实 SPA 路由或 `/iot`、`/iot/` 返回 `302`，`Location: /login?redirect=<url.QueryEscape(目标路径)>`（整合后 `/iot`、`/iot/`、`/iot/devices` 均导向 `%2Fiot%2Fdevices`），并带 `Cache-Control: no-store`；只允许站内相对路径，避免开放重定向。**旧独立 IoT 静态路径为明确例外**：不参与登录重定向，匿名/已登录均直接 404 JSON（见 3.10 首段）。
- **已登录转发前清洗与注入**：
  - 剥除客户端传入的所有 `X-FireRouter-User` / `X-FireRouter-Auth` 伪造头（大小写不敏感、多值全删）；
  - 剥除客户端 `Authorization`（面板 Bearer 不透传，旧 IoT token 也不需要）；
  - 从 `Cookie` 中剥离 `cca80iot_session`（保留 `cca80_session`、其余 Cookie、`X-CSRF`、查询串、路径）；
  - 客户端已带 `X-Forwarded-*` / `Forwarded` 保留（缺失由反代补充）；
  - 注入 `X-FireRouter-User: <面板会话用户名>` 与 `X-FireRouter-Auth: lowercase_hex(HMAC-SHA256(key, username))`（username UTF-8 字节）。
- **密钥不可用 fail-closed**：会话有效但 key 缺失/不可读/空/非 64 位 hex 时返回 `503` JSON `{"error":{"code":"sso_unavailable","message":"SSO 密钥不可用"}}`，带 `Cache-Control: no-store`；不连上游，**不得降级未鉴权透传或回落旧 IoT 登录**。
- **响应/流式/故障**：响应头与 `Set-Cookie`（`Path=/`）、`Location`（`/iot/...`）原样回传；关闭上游自动压缩（`DisableCompression=true`），`ResponseHeaderTimeout=0`；SSE `/iot/api/events/stream` 以 `text/event-stream`、`FlushInterval=-1` 逐事件 flush，面板服务 `WriteTimeout=0`，不因面板超时或压缩缓冲截断。请求体不设面板层上限，≥1MiB 原样转发（IoT 网关自身另有 body 上限）。IoT 未启动/不可达返回 `502 {"error":{"code":"iot_unavailable","message":"IoT 服务暂不可用"}}`，不回退面板 SPA。
- **前端单登录跳转**：未登录访问 `/iot`、`/iot/`、`/iot/devices` 等真实 SPA 路由由后端 302 到 `/login?redirect=%2Fiot%2Fdevices`（或原路径），面板 `web/src/views/Login.vue` 登录成功后，若 `redirect` 指向站内 `/iot`（path 精确 `/iot` 或前缀 `/iot/`）用整页 `window.location.assign(redirect)`；其他站内 redirect 保持 `router.push`。redirect 校验仅允许站内相对路径，拒绝外站 origin、`//`、反斜杠、控制字符与 `/login` 防循环。`Layout.vue` 仅当路由为 `/iot` 或 `/iot/*` 时连接 `firerouterIoT` SSE 并显示状态；离开该路由或 `pagehide` 时关闭 SSE，`pageshow.persisted` 且仍在 IoT 路由时重连（修复同源 HTTP/1.1 连接池与 bfcache 导致的请求排队）。面板同源 Cookie-only `POST /api/auth/logout` 无额外 CSRF/Content-Type 要求，成功清 `cca80_session` 后旧会话立即失效，后续 `/iot` 页面立即 302 `/login?redirect=%2Fiot...`、`/iot/api/*` 401 `sso_required`；旧独立 IoT 静态 URL 仍直接 404 JSON。
- 运维：`cca80-iot` 的 HTTP `8090` 仅绑定 `127.0.0.1`（本机回环上游，不对外；旧 8090 控制台入口已移除），MQTT `1883`（`*`）独立保留；面板反代/部署不修改 IoT 代码、服务、数据库、账号密码、relayd/netplan/networkd，不重启板子。工作站验收只访问 80 `/iot/` 与 MQTT `1883`，以负向断言确认 8080 无监听、8090 外部连接被拒绝，并经 SSH 在板端检查 `127.0.0.1:8090`、PIDs、`SupplementaryGroups=firerouter-sso`、key 权限与 `64-hex ok`。

### 3.11 固件升级 OTA（`/api/ota/*`、helper `ota-*`、initramfs 脚本）

- 仅接受 `.img.gz` 压缩镜像（最大 1.5 GiB），上传暂存 `/var/lib/cca80-ota/firmware.img.gz` + `meta.json`（`filename/size/sha256/img_size/img_sha256/uploaded_at`）；`CCA80_OTA_DIR` 仅供测试覆盖目录；`CCA80_OTA_MIN_IMAGE_BYTES` 仅供测试覆盖最小镜像尺寸（默认 1 GiB，解压上限 4 GiB）。
- `GET /api/ota/status`（需登录）→ `{helper_available,supported,pending_armed,free_bytes,disk_bytes,staged|null,max_upload_bytes,min_image_bytes,max_image_bytes}`；`supported` 来自 helper `ota-status`（`/etc/cca80-ota/initrd-ready` 且 `/boot/uInitrd` 存在）。
- `POST /api/ota/upload`（需登录，multipart 字段 `file`，可选 query `sha256`）流式落盘 `.upload-*.part` 并算 gzip sha256，期望 sha 不符 `400 sha256_mismatch`；随后流式 gunzip 校验：gzip 完整可解、解压大小在范围内、MBR `0x55AA`、p1 类型 `0x83` 且起点扇区 `8192`、p1 不超出文件、ext4 魔数 `0xEF53` 且块数不超过 p1、卷标 `armbi_root`；失败 `400 invalid_image` 且不破坏已有暂存；成功原子替换并返回 `{ok:true,staged,message}`；非 `.img.gz` 扩展名 `400 invalid_filename`；超限 `413 too_large`；空间不足 `507 insufficient_space`；并发 `409 busy`；`supported=false` 时 `409 ota_not_supported`。
- `POST /api/ota/flash`（需登录）body `{sha256,img_sha256,confirm:"UPGRADE"}`：`confirm` 必须精确为 `UPGRADE`（否则 `400 invalid_argument`）；有未确认网络变更 (`ReadPending()!=nil`) → `409 network_pending`；校验 sha 与暂存 meta 一致（不一致 `409 sha256_mismatch`，无暂存 `409 ota_staged_missing`）→ 调 helper `ota-arm --sha256 --size --img-sha256 --img-size`；成功先回 `200 {ok:true,armed:true,rebooting:true,message}`，随后延迟约 1.5s（`CCA80_OTA_REBOOT_DELAY_MS` 测试覆盖）调用 helper `ota-reboot`；helper 领域错误 `ota_*` 映射 409 并保留 code/message，`invalid_argument` 400，未知错误 502 保留 code/message。
- `POST /api/ota/disarm` → helper `ota-disarm`，返回 `{ok:true,pending_armed:false}`；`DELETE /api/ota/firmware` 在 `pending_armed` 时 `409 ota_pending_armed`，否则删除 `firmware.img.gz` 与 `meta.json`。
- helper 新子命令（全部加入 `helper.go` 白名单）：`ota-status` → `{supported,pending_armed,free_bytes,disk_bytes}`（`Statfs` 可用空间、`disk_bytes` 通过 `/sys/block/mmcblk*/device/type == "MMC"` 动态识别 eMMC 后读 `/sys/block/<dev>/size*512`，不写死 `mmcblk2`）；`ota-arm --sha256 <64hex> --size N --img-sha256 <64hex> --img-size N`：严格校验参数（拒绝非 64hex/非正十进制），检查 marker 与 `/boot/uInitrd`（否则 `ota_not_supported`）、已有 pending（`ota_pending_exists`）、`Lstat` 暂存文件为普通文件且 size 匹配（`ota_size_mismatch`）、重新流式 sha256（`ota_sha_mismatch`）、解压镜像不超 eMMC 容量（`ota_image_too_large`），原子写 `/etc/cca80-ota/pending`（0600，`sha256=/size=/img_sha256=/img_size=`）并 sync；`ota-disarm` 删除 pending 并 sync；`ota-reboot` 执行 `systemctl reboot --no-block`，失败时 `sync` 后以 `syscall.Reboot(LINUX_REBOOT_CMD_RESTART)` 兜底；面板 `/api/ota/flash` 在响应后延迟触发 `ota-reboot`，失败记录日志并重试一次。
- initramfs：`ota/initramfs/hook` 通过 `copy_exec` 把 `/usr/bin/gzip`、`/usr/bin/sha256sum` 带入 initrd；`ota/initramfs/cca80-ota` 安装为 `/etc/initramfs-tools/scripts/local-top/cca80-ota`，在挂载 root 前：动态识别 eMMC 整盘设备（轮询 `/sys/block/mmcblk*`，取 `device/type == "MMC"` 且非 `*boot*` 的设备，兼容 `mmcblk1`/`mmcblk2`；测试可用 `CCA80_OTA_DEV` 覆盖）→ 等 `${DEV}p1` → **`mount -t ext4 -o ro,noload`**（klibc `mount` 不会自动探测文件系统，缺 `-t` 会打印 usage 并返回 1，导致静默跳过写盘）→ 读 `/etc/cca80-ota/pending`（缺失/空则跳过）→ 复制 `/var/lib/cca80-ota/firmware.img.gz` 到 ramfs 文件（默认 `/cca80-ota-firmware.img.gz`，不能用 `/run` tmpfs）→ 卸载 p1 → 校验 gzip sha256（不符则 `mv` pending 为 `pending.failed`，不动磁盘并继续启动旧系统）→ `gzip -dc | dd of=$DEV bs=1048576` → `sync` → 成功 `reboot -f`；`dd`/`gzip` 任一非零则记录并进入 `/bin/sh` 不自动重启。**必须兼容 Ubuntu initramfs 的 klibc 环境**：无 `rm`/`tr`/`chmod`，klibc `dd` 不支持 `bs=4M` 与 `conv=fsync`；脚本只用 sh 内建、`cat/mkdir/mount/umount/dd(bs=数字)/sync/sleep/mv` 与复制进去的 `gzip/sha256sum`。测试覆盖用环境变量 `CCA80_OTA_DEV/SRC_DIR/RAM_FILE/RC_FILE/GZIP/SHA256SUM/TEST_MODE` 在 WSL loop 设备模拟，生产 initramfs 不设置这些变量。
- 单分区无 A/B 回滚；页面（`/ota`）必须明示风险、展示暂存压缩包/镜像 sha256、二次确认输入 `UPGRADE`、`supported=false` 时禁用上传并提示先烧录新镜像；`OTA` 构建产物：`build-image.sh` 第 7 步同时生成 `*.img.gz` 与 `*.img.gz.sha256`（`CCA80_SKIP_OTA_GZ=1` 可跳过）。

### 3.12 SSH 配置（`/api/ssh/*`、helper `ssh-*`、镜像无预置公钥）

- **镜像约定**：最终镜像不得包含预置 SSH 授权公钥：构建时移除 `/root/.ssh` 及 `/home/*/.ssh/authorized_keys`（仓库不再保留 `build/overlay/root/.ssh/authorized_keys`）；`sshd_config` 必须在全局选项前 `Include /etc/ssh/sshd_config.d/*.conf`；`openssh-server` 已安装且 `ssh.service` 开机自启。SSH 公钥/登录方式/端口/服务开关/root 密码全部由面板 `/ssh` 管理。
- `GET /api/ssh/status`（需登录）→ `{supported, service:"ssh.service", active, enabled, port, permit_root_login, password_authentication, pubkey_authentication, managed, config_file:"/etc/ssh/sshd_config.d/10-cca80-panel.conf", root_password_set, authorized_keys:[{type,bits,fingerprint,comment}], host_fingerprints:[{type,fingerprint,comment}], error?}`。`supported=false`（未找到 sshd）时返回 200 + `error`；helper 不可用 502 `helper_unavailable`。`port`/登录策略优先用 `sshd -T` 读取有效值，`sshd -T` 不可用（如 chroot / 首次启动 `/run/sshd` 未建）时按 OpenSSH 首次出现优先解析主配置及 `sshd_config.d`；`authorized_keys` 解析忽略注释/空行/非法行；指纹统一 `SHA256:` + 43 位无填充 Base64（`base64.RawStdEncoding(SHA256(blob))`）。
- `PUT /api/ssh/config`（需登录）body `{port, permit_root_login, password_authentication, pubkey_authentication}`：端口 1–65535 且拒绝 80（面板）/1883（MQTT）/8090（IoT 回环 API）；`permit_root_login` 仅 `prohibit-password`（`without-password` 归一化为此值）/`yes`/`no`；两个布尔字段必填，否则 400 `invalid_argument` 且不调 helper。helper `ssh-config-set --port N --permit-root-login X --password-auth true|false --pubkey-auth true|false`：写 drop-in `/etc/ssh/sshd_config.d/10-cca80-panel.conf`（`Port`/`PermitRootLogin`/`PasswordAuthentication`/`PubkeyAuthentication`/`KbdInteractiveAuthentication no`，注释标明由面板托管），旧配置备份到 `/var/lib/cca80-panel/backups/ssh/<ts>/`；创建 `/run/sshd` 后执行 `sshd -t` 校验，失败恢复旧 drop-in 并返回 `ssh_validation_failed`；校验通过且 `ssh.service` 当前 active 时 `systemctl restart ssh.service`，重启失败或 300ms 后不 active 同样恢复旧配置并返回 `ssh_service_failed`；成功返回 `{ok:true,status,message:"SSH 配置已保存并生效"}`。
- `POST /api/ssh/authorized-keys`（需登录）body `{key}`（可多行，支持 `#` 注释；面板先用纯函数校验，非法 400 `invalid_argument`）；仅接受标准 OpenSSH 公钥行 `type base64 [comment]`（不支持带 options 前缀），类型限 `ssh-ed25519`/`ssh-rsa`/`ecdsa-sha2-nistp256/384/521`/`sk-ssh-ed25519@openssh.com`/`sk-ecdsa-sha2-nistp256@openssh.com`，严格解析 SSH blob 长度与类型、校验 Ed25519 32B、RSA 位数 ≥512、ECDSA 曲线名等；单次最多 32 个、输入 ≤64KiB；helper `ssh-authorized-add --keys-b64 <base64(原始文本)>` 重新校验，重复指纹跳过（`added`/`skipped`），保留原有注释/非匹配行，写入 `/root/.ssh/authorized_keys`（目录 0700/文件 0600）；返回 `{ok,status,added,skipped,message}`。
- `DELETE /api/ssh/authorized-keys`（需登录）body `{fingerprint}`（必须匹配 `^SHA256:[A-Za-z0-9+/]{43}$`，否则 400 `invalid_argument`）；helper `ssh-authorized-remove --fingerprint SHA256:...` 删除所有匹配指纹行；不存在 404 `ssh_key_not_found`；成功 `{ok,status,removed,message}`。
- `POST /api/ssh/service`（需登录）body `{action}`：仅 `start/stop/restart/enable/disable`，否则 400 `invalid_argument`；helper `ssh-service --action ...` 执行 `systemctl <action> ssh.service`；start/restart 后 400ms 检查 active，失败 409 `ssh_service_failed`；成功 `{ok,status,message}`。
- `POST /api/ssh/root-password`（需登录）body `{password}`：8–128 个 Unicode 字符、合法 UTF-8、禁止控制字符/换行/NUL（面板与 helper 双重校验，不合法 400 `invalid_argument`）；helper `ssh-root-password --password-b64 <base64>` 通过 `chpasswd` 写入 root 密码（不写命令行明文，不回显，不写日志，不影响面板登录密码）；失败 409 `ssh_password_failed`；成功 `{ok,status,message}` 且响应/helper argv 不含明文。
- helper 错误映射（`writeSSHError`）：`ErrUnavailable`→502；`invalid_argument`/`ssh_invalid_key`→400；`ssh_key_not_found`→404；`ssh_unsupported`/`ssh_validation_failed`/`ssh_apply_failed`/`ssh_service_failed`/`ssh_password_failed`→409；其余→502 保留 code/message。
- 前端 `/ssh`（侧栏「系统设置 → ⌨ SSH 配置」，`data-ssh-page`）：状态卡（sshd 支持、运行状态、开机自启、当前端口、配置来源/面板托管、root 登录策略、密码/公钥登录、root 密码状态、配置文件、`ssh.service` 启停/重启/自启按钮、主机密钥指纹）；配置表单（端口、PermitRootLogin 下拉、密码/公钥登录复选框、未添加公钥且关闭密码登录或禁止 root 登录时的风险提示、保存按钮）；授权公钥表（类型/位数/指纹/注释/删除确认）与添加区（多行 textarea + `.pub` 文件读取 + 添加按钮）；root 密码表单（两次输入校验、至少 8 位）；所有操作按钮带 `data-ssh-*` 钩子；`supported=false` 时禁用配置/公钥/服务/密码控件并显示警告；390px 页面无横向溢出，公钥表格在 `.ssh-key-table-wrap` 内横向滚动。

### 3.13 共享管理：统一 Samba + WebDAV（`/api/shares/*`、helper `share-*`、`cca80-webdav`）

- **目标**：用户在 `/shares` 页面只配置一次共享用户、共享目录与权限，**同一套配置同时作用于 Samba（SMB）与 WebDAV**。配置唯一权威文件 `/etc/cca80-shares/config.json`（目录 `0750 root:root`、文件 `0640`）；结构 `{version, settings:{samba_enabled,webdav_enabled,webdav_port(默认8081)}, users:[{username,salt,password_hash,created_at,updated_at}], shares:[{id(12位小写hex),name,path,comment,acl:{username:"ro"|"rw"},created_at,updated_at}], updated_at}`。**只存加盐 100000 次迭代 SHA-256 哈希，不存明文密码**；API 响应和状态永不返回 salt/哈希/明文（用户摘要仅 `{username,password_set}`）。
- **校验规则**：用户名 `^[a-z][a-z0-9_-]{1,31}$`（规范化转小写，保留系统/服务账户名与 `systemd-*` 禁止）；密码 8–128 字符；共享名转小写 `^[a-z0-9][a-z0-9_-]{0,31}$` 且禁止 `global/printers/homes/ipc$` 与重名（大小写不敏感）；路径必须绝对路径、禁止 `..`/根目录/系统目录（`/bin,/boot,/dev,/etc,/lib*,/proc,/root,/run,/sbin,/sys,/usr,/var/log,/var/lib/cca80-panel,/var/lib/cca80-ota,/var/lib/cca80-iot,/opt/cca80-panel` 及其子路径）；备注单行 ≤120 字符（换行/控制字符归一化/拒绝）；ACL 用户必须存在、权限仅 `ro/rw`、新建/更新共享至少 1 个 ACL 用户；WebDAV 端口 1–65535 且禁止 22/53/67/68/80/137/138/139/443/445/1883/1900/5353/8090。
- **Samba 托管配置**：helper 根据配置生成完整 `/etc/samba/smb.conf`（首行 `# Managed by firerouter panel (/shares); DO NOT EDIT MANUALLY.`）：`[global]` `server role=standalone server, security=user, passdb backend=tdbsam, map to guest=never, disable netbios=yes, smb ports=445, load printers=no, server min protocol=SMB2_02, unix extensions=no, follow symlinks=no, wide links=no` 等；每共享 `path/browseable=yes/guest ok=no/read only=yes/valid users=<排序ACL用户>/write list=<rw用户>/force user=root/create mask=0664/directory mask=0775`；ACL 为空的共享不输出节。写前 `testparm -s` 预检，写前备份到 `/var/lib/cca80-panel/backups/shares/<时间戳>/`；写文件/应用服务失败回滚 `config.json`/`smb.conf` 并恢复旧服务状态。
- **账户与服务**：共享用户对应受限 Unix 账户（`useradd --no-create-home --shell /usr/sbin/nologin --comment firerouter-share --user-group`），同名非受管系统账户返回 `share_user_conflict`；Samba 密码通过 `smbpasswd -s` stdin（新用户 `-s -a`）写入，删除用户先移出所有共享 ACL 再 `pdbedit -x -u` 并仅删除 GECOS 为 `firerouter-share` 的系统账户；`share-set` 对不存在的共享目录自动 `MkdirAll 0775`（已存在非目录报错）；依据 `settings.samba_enabled` / `settings.webdav_enabled` 对 `smbd.service`、`cca80-webdav.service` 执行 `systemctl enable` + `restart` 或 `disable --now`，严格校验 active。服务名与二进制：`smbd.service`（系统包 `samba` + `samba-common-bin`，仅 445/SMB2+）、`cca80-webdav.service`（`/opt/cca80-panel/cca80-webdav`，root 运行，`Restart=on-failure`，`ProtectSystem=full`，`PrivateTmp=true`）。
- **WebDAV 服务 `cca80-webdav`**：独立进程（`internal/sharedav` + `cmd/cca80-webdav`，依赖 `golang.org/x/net/webdav`），启动与每次请求读取 config.json（热更新；缺失/损坏/未启用返回 503），监听 `:webdav_port`（默认 8081；env `CCA80_SHARES_CONFIG` / `CCA80_WEBDAV_ADDR` 仅测试排障）；HTTP Basic 认证校验统一用户密码哈希（认证缓存按配置内容 sha256 区分，改密即失效）；根路径返回 HTML 共享列表；`/<share>/` 路由到共享目录：`ro` 用户仅允许 `OPTIONS/GET/HEAD/PROPFIND`，写方法返回 403，`rw` 允许 PROPFIND/GET/HEAD/PUT/DELETE/MKCOL/COPY/MOVE/LOCK/UNLOCK；目录 GET/HEAD 返回简单 HTML 索引并补尾斜杠；使用 `os.OpenRoot` + 附加符号链接拒绝（列表与目录索引过滤链接）限制在共享根目录内。
- **API（全部需登录，错误映射见下）**：
  - `GET /api/shares/status` → `{samba_supported, samba_active, samba_enabled, webdav_supported, webdav_active, webdav_enabled, webdav_port, config_file, users:[{username,password_set}], shares:[{id,name,path,comment,acl}], error?}`（helper `share-status`，配置损坏仍 200 + `error`）。
  - `PUT /api/shares/settings` body `{samba_enabled:bool, webdav_enabled:bool, webdav_port:int}`（两布尔必填，否则 400）；helper `share-settings-set --samba-enabled true|false --webdav-enabled true|false --webdav-port N`。
  - `POST /api/shares/users` body `{username,password}`；helper `share-user-set --username U --create true --password-b64 <base64>`。
  - `PUT /api/shares/users/{username}` body `{password}`（空字符串=不改密码）；helper `share-user-set --username U --create false [--password-b64 ...]`。
  - `DELETE /api/shares/users/{username}`；helper `share-user-delete --username U`（同时从所有共享 ACL 移除）。
  - `POST /api/shares` body `{name,path,comment,acl}`；helper `share-set --id "" --name N --path P --comment-b64 ... --acl-b64 <base64(JSON)>`。
  - `PUT /api/shares/{id}`（id 必须 1–32 位小写 hex，否则 400）同 body；helper `share-set --id ID ...`。
  - `DELETE /api/shares/{id}`；helper `share-delete --id ID`（只下架，不删目录文件）。
  - 写操作成功 200 `{ok:true,status,message}`；错误映射：`helper_unavailable`→502；`invalid_argument/missing_argument`→400；`share_user_not_found/share_not_found`→404；`share_user_exists/share_name_exists/share_user_conflict/share_path_invalid/share_validation_failed/share_apply_failed/share_samba_unsupported/share_webdav_unsupported`→409；其他 helper 错误→502 保留 code/message。面板先做本地校验（用户名/密码/共享名/路径/备注/ACL 非空/端口/ID），本地校验失败不调 helper；密码仅以 base64 经 helper argv 传递，不进日志/响应。
- **前端 `/shares`**（侧栏顶层「🗂 共享管理」，`data-shares-page`）：顶部说明「配置一次同时作用于 Samba 与 WebDAV」及两种协议访问地址格式；协议与运行状态卡（Samba/WebDAV 支持/运行/启用徽章、启用开关、WebDAV 端口、保存协议设置；不支持时警告并禁用对应控件）；共享用户卡（用户名/密码状态/已授权共享/重置密码/删除，添加/重置密码弹窗两次输入校验、≥8 位、错误内联）；共享目录卡（名称、SMB `\\<host>\<name>` 与 WebDAV `http://<host>:<port>/<name>/` 地址、路径、备注、按用户只读/读写徽章、编辑/删除确认说明文件保留）；新建/编辑弹窗（名称变更自动带出 `/srv/shares/<name>` 默认路径，按用户选择 无权限/只读/读写，无用户时提示先添加用户，后端错误内联展示）；`data-shares-*`/`data-share-*` 测试钩子；390px 页面无横向溢出，用户/共享表格在 `.shares-table-wrap` 内横向滚动。`Dashboard.vue` 增加共享管理磁贴（用户数/共享数/SMB+WebDAV 状态）。

## 4. 受限 root helper 协议

路径：`/usr/local/libexec/cca80-panel-helper`（root:root 0755）；panel 以 `cca80` 用户通过 `sudo -n` 调用，sudoers 仅允许该精确路径。helper 仅接受下列子命令，参数严格校验，stdout 输出 JSON（除 stream 外）；失败退出码非 0 且 stdout `{"ok":false,"error":{"code","message"}}`。状态/备份目录：`/var/lib/cca80-panel`（属主 cca80，用于备份与 helper 读取 runtime 配置；helper 写 `/run`、`/etc` 时以 root 身份）。

- `wifi-scan` → `{ok:true,networks:[...]}`；先 `ip link set wlan0 up`（通用首启镜像 wlan0 可能为 DOWN），使用 `iw dev wlan0 scan`（必要时 `scan trigger` 后短等），解析 SSID/signal/freq/RSN/WPA；去隐藏/去重/按 signal 降序；失败回 `{ok:false,error}`。
- `wifi-status` → `{ok:true,status:{...}}`（`iw dev wlan0 link` + `wpa_cli -i wlan0 status` + `ip -j addr show wlan0`）。
- `setup-status` → `{ok:true,wifi_configured,wifi_connected,ssid?,wifi_ip?,management_ip,management_cidr,setup_dhcp_active,relayd_active}`；`wifi_configured` 用 `NetplanWiFiConfigured` 判断 `/etc/netplan/20-br0-cca80.yaml` 是否含真实 access-points（空/`{}`/占位符/无 wifis 均为 false）；`setup_dhcp_active`/`relayd_active` 用 `systemctl is-active`；供首次向导与面板状态使用。
- `bt-status` → `{ok:true,status:{...}}`（`bluetoothctl show` + `/sys/class/bluetooth/hci0` 存在性；无 controller 时 `available:false,error` 并退出 0）。
- `bt-power --on true|false` → `{ok:true,status}`；不可用/失败返回非 0 `bluetooth_unavailable`。
- `bt-scan --seconds N` → `{ok:true,devices:[...],status}`；`bluetoothctl --timeout N scan on` 后共享 `listBTDevices()` 合并 `devices Paired/Connected/devices`；无控制器非 0 `bluetooth_unavailable`。
- 蓝牙 MAC 通用校验（`NormalizeBTMAC`，handler 与 helper 双端执行）：必须 `XX:XX:XX:XX:XX:XX` 6 组十六进制，大小写兼容并规范成大写，拒绝空/非法/广播 `FF:FF:FF:FF:FF:FF`；helper 新子命令参数严格为 `--mac MAC`（多余/缺失参数返回 `invalid_argument`）。
- `bt-pair --mac MAC` → 检查控制器可用且 `Powered: yes`（否则 `bluetooth_unavailable`）；先 `bluetoothctl info MAC` 预检设备已扫描到（不存在/未扫描直接 `bluetooth_pair_failed`，message 提示先扫描并处于配对模式，不等待 12s），再 `bluetoothctl pairable on`，再 `bluetoothctl --agent NoInputNoOutput --timeout 12 pair MAC`（runCmd 总超时 20s）；**不完全信退出码**，通过清理 ANSI/CR 后的输出 + `bluetoothctl info MAC` 解析 `Paired: yes` 判定成功；成功后 `bluetoothctl trust MAC` 自动信任；失败返回 `bluetooth_pair_failed`，从输出提取非噪声行（not available/AuthenticationFailed/timeout 等）转中文可读原因并提示「需要输入配对码/人工确认的设备请用 SSH bluetoothctl 交互配对」；成功返回刷新后的 `devices` + `status`（含 `paired:true`）与 message（`配对成功，已自动信任`；trust 失败则提示自动信任失败）；动作后刷新列表/状态。
- `bt-connect --mac MAC` → `bluetoothctl --timeout 12 connect MAC`，`info` 校验 `Connected: yes`；未扫描/未配对预检直接可读 `bluetooth_connect_failed`；成功返回 `devices+status`。
- `bt-disconnect --mac MAC` → `bluetoothctl --timeout 10 disconnect MAC`，`info` 校验断开（`Connected: no`）；设备不存在返回可读 `bluetooth_disconnect_failed`；成功返回 `devices+status`。
- `bt-remove --mac MAC` → 预检设备存在且已配对，执行 `bluetoothctl remove MAC`，刷新 `devices` 确认已无该 MAC；仍存在/不存在返回可读 `bluetooth_remove_failed`；成功返回 `devices+status`。
- 以上蓝牙操作统一输出 JSON `{ok:false,error:{code,message}}`（失败非 0）或 `{ok:true,devices,status,message?}`（成功）；共享 `listBTDevices()` 与 `parseBTInfo` 解析 `Paired:`/`Connected:`/`Trusted:`。
- `wifi-connect --ssid-b64 <base64> --password-b64 <base64> [--hidden true]` → 先检查 `/run/cca80-panel-net.json`（已有 pending 返回 `pending_exists`）；备份 `/etc/netplan/*.yaml` 至 `/var/lib/cca80-panel/backups/net-<id>/`；`RenderNetplan` 对已有 `wifis.wlan0.access-points` 的 netplan 仅替换该块；对通用首启 netplan（无 wifis 块或 `wifis: {}`）自动生成完整的 `wifis.wlan0`（DHCP/默认路由 `192.168.1.254` metric 600/DNS `223.5.5.5,114.114.114.114`/access-points）并保留 br0 等其余配置；候选配置先在临时 root 下 `netplan generate --root-dir <tmp>` 校验；写入后 `systemd-run --unit=cca80-netrollback-<id> --on-active=120s --timer-property=AccuracySec=1s /usr/local/libexec/cca80-panel-helper net-rollback --id <id>`；停 `cca80-setup-dhcp.service`（存在时）→ `netplan apply` → `systemctl reset-failed relayd.service` + `systemctl restart --no-block relayd.service`；最多 60×500ms 轮询 `iw dev wlan0 link` SSID 匹配且 `checkMgmt()`（br0 仍持当前管理 CIDR、relayd active/非 activating、`ip rule` 含 16800/16802；relayd 非 activating 且未 active 时重试 reset-failed/restart，active 但 rules 缺失时重试 restart）→ 写 `/run/cca80-panel-net.json`（action `wifi`、target SSID）；失败 `restoreBackup("wifi")`：恢复 netplan → `netplan apply`；若恢复后仍未配置 WiFi（首启回滚）则停 relayd 并重启 `cca80-setup-dhcp.service` 恢复网口临时 DHCP；若恢复后已有 WiFi 配置则确保 setup DHCP 停止并 reset-failed/重启 relayd；并返回非 0。成功输出 `{ok:true,pending_id,expires_at,target}`。
- `extra-set --cidrs <逗号分隔或空>` → 先检查 pending（`pending_exists`）与 WiFi 是否已配置（未配置返回 `wifi_not_configured`，提示先完成 WiFi 配置）；写入/删除 `20-panel-extra.conf`（每个地址一个 `[Address]` 段），通用校验（不再拒 `.253`；拒绝网络/广播、重复条目），读取当前管理 IP 拒绝与额外地址冲突；备份、两阶段（120s，`AccuracySec=1s`）、`networkctl reload` + `systemctl restart relayd`、轮询校验地址生效且保留当前管理 CIDR/rules；不修改 `10-mgmt-label.conf`。成功 `{ok:true,pending_id,expires_at,target}`（target 为逗号分隔地址）。
- `mgmt-set --cidr <CIDR>` → 校验/规范化（裸 IPv4→`/24`；规则见 3.3 `ValidateMgmtCIDR`）；先检查 pending（`pending_exists`）；WiFi 未配置且 CIDR 有变化时返回 `wifi_not_configured`；读取当前管理 IP 与 `20-panel-extra.conf`，拒绝与额外地址冲突；与当前相同幂等返回 `{ok:true,unchanged:true,target,message}`；否则备份 `10-mgmt-label.conf` 与 `/etc/default/cca80-relayd` 到 `backupRoot/net-<id>/`（备份内文件名 `10-mgmt-label.conf`、`relayd.env`）→ 原子写 `10-mgmt-label.conf`（`[Address]\nAddress=<CIDR>\nLabel=br0:1`，0644）与 env（`MGMT_IP=<IP>\nMGMT_CIDR=<CIDR>`，0644）→ **先** `systemd-run --unit=cca80-netrollback-<id> --on-active=180s --timer-property=AccuracySec=1s ... net-rollback --id <id>` → `networkctl reload` + `systemctl restart relayd.service` → 最多 24×500ms 轮询校验：`br0` 出现新 CIDR、旧管理 CIDR 消失（新旧相同时跳过）、原额外地址仍在、relayd active 且进程 cmdline 含 `-L <newIP>`、`ip rule` 含 16800/16802、table 16800 路由 `src <newIP>`；失败 `restoreBackup("mgmt")` + `stopTimer` + 返回 `validation_failed`；成功写 pending（`action:"mgmt"`、`target:<cidr>`、`expires_at`）并输出 `{ok:true,pending_id,expires_at,target,message}`。
- `net-confirm --id <id>` → 仅当 `/run/cca80-panel-net.json` 的 id 匹配：`systemctl stop cca80-netrollback-<id>.timer`（不存在忽略）、删除 `/run/cca80-panel-net.json`、清理备份（可保留最近 3 份）；`{ok:true}`。
- `net-rollback [--id <id>]` → 若指定 id 不匹配当前 pending 则无操作返回 `{ok:true,"skipped":true}`；按 `pending.Action` 恢复：`wifi` 恢复 netplan 并 `netplan apply`；`extra` 恢复 `20-panel-extra.conf`/dropin 并 `networkctl reload`；`mgmt` 恢复 `10-mgmt-label.conf`（0644）与 `/etc/default/cca80-relayd`（0644；若备份无 env 按旧 CIDR 生成）→ `networkctl reload` → `systemctl restart relayd.service`（最长 10s 等待 br0 恢复旧管理 CIDR + relayd active）；随后删除 pending、`{ok:true}`。自动回滚由 systemd timer 触发，即使 panel/旧地址失联也能恢复。
- `proxy-start --core sing-box|xray --config <abs path>` → 校验 config 位于 `/var/lib/cca80-panel/proxy/runtime/` 且文件名 `config.json` 或 `sing-box.json`/`xray.json`（本地测试环境路径可以放宽为 `CCA80_DATA_DIR` 下 `proxy/runtime/`，但 panel 默认 data dir 固定；helper 通过环境变量 `CCA80_HELPER_DATA_DIR`? 不，直接允许 `/var/lib/cca80-panel/proxy/runtime/` 与 `/tmp/cca80-panel-*` 测试目录）；查找核心 `sing-box`/`xray`；复制到 `/etc/cca80-panel/proxy/config.json`（0644），写 `/etc/systemd/system/cca80-proxy.service`（`ExecStart=<core> run -c /etc/cca80-panel/proxy/config.json` 对 sing-box；xray 为 `<core> run -config /etc/cca80-panel/proxy/config.json`；`Restart=on-failure`），`systemctl daemon-reload && enable --now` 或 `restart`；1s 后校验 active，失败返回非 0。成功 `{ok:true,status:{running:true,core,core_path,pid,active_node_id?}}`（helper 不知 active_node_id，panel 补全）。
- `proxy-stop` → `systemctl stop cca80-proxy.service`（不存在视为成功）；`{ok:true}`。
- `proxy-status` → `{ok:true,status:{running,core,core_path,pid,last_error}}`；读 `/run/cca80-panel-proxy.json`。
- `audio-status` → `{ok:true,...}`（等价 panel outputs 探测；可复用）。
- `ota-status` / `ota-arm --sha256 --size --img-sha256 --img-size` / `ota-disarm` / `ota-reboot` → 见 3.11。
- `ssh-status` / `ssh-config-set --port --permit-root-login --password-auth --pubkey-auth` / `ssh-authorized-add --keys-b64` / `ssh-authorized-remove --fingerprint` / `ssh-service --action` / `ssh-root-password --password-b64` → 见 3.12。
- 共享管理子命令（`helper.go` 白名单已含）：`share-init`（写默认/规范化 config.json 与托管 smb.conf，不启停服务，供镜像 bake 调用）；`share-status`（缺失配置自动写默认 config；配置损坏返回 ok:true + status.error）；`share-settings-set --samba-enabled --webdav-enabled --webdav-port`；`share-user-set --username --create true|false [--password-b64]`；`share-user-delete --username`；`share-set --id ""|id --name --path --comment-b64 --acl-b64`；`share-delete --id`；输出 `{ok:true,status,message}`；错误码见 3.13。
- 所有 helper 命令均禁止 shell 拼接用户输入；exec.Command 参数直传；写文件用 0600/0644 原子写；日志到 stderr/journal，不输出密钥。

## 5. 前端契约

- Vue3 + Vite（`vue` 3.5.x、`vue-router` 4.x；不使用 UI 框架/CDN，纯 CSS 自绘；`npm run build` 输出到 `web/dist`，base `/`）。
- PWA：`public/manifest.webmanifest`（name `firerouter`, short_name `firerouter`, description `firerouter · Armbian 设备管理控制台`, display standalone, theme/background `#0b1220`, icons SVG `firerouter-mark.svg` + PNG 192/512/180, start_url `/`）、`public/sw.js`（缓存名 `firerouter-v1`，激活时清理旧 `cca80-panel-*` 缓存；缓存 app shell 与面板静态资源，NetworkFirst 页面，不缓存 `/api/*`、`/site*` 写操作；**不拦截、不缓存 `/iot`、`/iot/`、`/iot/api/*`**，IoT 页面/API/SSE 由面板 80 反代直通）、`public/icons/firerouter-mark.svg`（login/侧栏 logo + SVG favicon）、`icon-512.png`（512×512）、`icon-192.png`（192×192）、`icon-180.png`（180×180，apple-touch-icon）。品牌资产源保留于 `docs/brand/`。
- `/login` 登录页：用户名 `type="text" autocomplete="username"`、密码 `type="password" autocomplete="current-password"`；两者在 `.login-card input` scoped 样式中统一盒模型（`width:100%`、`box-sizing:border-box`、同高 40px/padding/边框/圆角/字号/背景/focus 边框与焦点环），标签左对齐、登录按钮同宽，桌面与 390px 移动端无横向溢出，底部默认账号提示居中可换行。
- 路由：`/login`；登录后布局（侧边栏 8 个面板路由 + “IoT 网关”整页入口 + 顶栏主机名/时间/退出）：
  - `/` 磁贴桌面：系统概览 + 8 个功能磁贴（系统/网络与 WiFi/蓝牙/NatHub/IoT 网关/代理/个人站点/音乐），显示关键状态（IP、WiFi SSID、蓝牙开关、IoT 运行中/离线+版本、代理运行状态、电台/曲目数等），点击进入；IoT 磁贴用普通 `<a href="/iot/">` 整页跳转，`/iot/api/healthz` 失败时优雅降级为离线。
  - `/system` 系统状态：CPU 负载/温度、内存/交换/磁盘进度条、服务状态表、刷新。
  - `/network` 网络：WiFi 状态、扫描列表（SSID/信号/加密/连接按钮）、连接表单（SSID/密码/隐藏）；顶部受保护文案为「relayd 伪桥规则仍不直接修改，管理 IP 修改受两阶段待确认+自动回滚保护」。**管理 IP 配置卡**（`[data-mgmt-card]`）显示当前 `management_cidr`，`[data-mgmt-input]` 可编辑、`[data-mgmt-save]` 按钮「保存管理 IP（待确认）」，示例 `192.168.1.252/24`/`192.168.10.253/24`/`192.168.11.253/24`、裸 IPv4 默认 `/24`；说明修改会移除原管理地址并断开当前连接、180s 倒计时内需从新地址访问面板登录并点「确认保持」否则自动回滚、新地址需当前电脑可达。**额外 IP 区**提示「不能与当前管理 IP 重复 / 最多 4 个 / 不重复」，textarea `loadAll` 后回填 `extra_addresses`；旧「管理地址 192.168.1.253 受保护不可填写」不再出现。pending 横幅兼容 `action:"mgmt"`（标签「管理 IP」并显示 `pending.target`），倒计时/确认保持/立即回滚复用；无 pending 时变更按钮禁用；mgmt 断连类错误不误报失败，提示「网络地址切换中，若当前页面失去连接请稍后尝试原/新地址」。
  - `/system` 系统状态：relayd 说明为「三地址伪桥 relayd（伪桥规则不直接修改；管理 IP 可在「网络与 WiFi」页配置）」。
  - `/setup` 初始化向导：三步（改密可跳过 → WiFi 扫描/连接/两阶段确认 → 完成）；首启未配置 WiFi 登录后默认进入；支持跳过（写 setup-done 标记）与重复进入；移动端无溢出。
  - `/ssh` SSH 配置（侧栏「系统设置 → ⌨ SSH 配置」）：状态卡/服务操作/端口与登录策略表单/授权公钥列表+添加（多行或 `.pub` 文件）/root 密码设置；`data-ssh-*` 测试钩子；不支持 sshd 时警告并禁用控件；390px 无页面溢出。
  - `/shares` 共享管理（侧栏顶层「🗂 共享管理」）：统一一次配置 Samba + WebDAV，协议与运行状态卡/共享用户卡/共享目录卡与弹窗、`data-shares-*`/`data-share-*` 测试钩子；不支持 Samba/WebDAV 时显示未安装并禁用对应控件；390px 无页面溢出、表格在 `.shares-table-wrap` 内滚动；`Dashboard.vue` 共享管理磁贴。
  - `/ota` 固件升级（侧栏「系统设置 → 固件升级」）：状态卡（系统版本/内核/面板版本/eMMC 容量/暂存区可用空间/待写入标记/支持 OTA 徽标）；上传卡（`.img.gz` 文件选择、可选期望 sha256、XHR 上传进度、上传完成后板端解压校验提示、单分区无 A/B 风险警告）；已上传卡（文件名/压缩包大小与 sha256/解压大小与 sha256/上传时间、「写入 eMMC 并重启…」「删除已上传固件」）；确认弹窗（风险列表+sha256+必须输入 `UPGRADE` 才能启用「确认写入并重启」+取消）；`pending_armed` 横幅+「解除写入标记」；`supported=false` 警告并禁用上传；`rebooting` 等待提示 + 5s 轮询直到重新上线；`data-ota-*` 测试钩子；390px 无页面溢出。
  - `/bluetooth` 蓝牙：状态卡、电源开关、扫描按钮、设备列表、不可用原因提示；设备表新增「操作」列：未配对=「配对」；已配对未连接=「连接」+「移除配对」；已连接=「断开」+「移除配对」。按钮在 `!status.available || !status.powered || scanning || acting`（及 busy）时禁用；按设备记录 `actingMac`/`actingAction` 显示「处理中…」防重复；成功 toast 并用返回 `devices/status` 更新列表；失败用 `errToast` 展示后端原因；移除配对前 `confirm()` 确认（文案含设备名/MAC 与需重新配对提示）。提示文案说明列表可直接配对/连接/断开/移除配对、配对成功自动信任、需要输入配对码/人工确认的设备失败后可用 SSH `bluetoothctl` 交互配对；移动端 `.bt-table-wrap` 内部横向滚动、页面不溢出。
  - `/nathub` NatHub：Web/API 地址表单保存、连通性检测结果（web/api 状态与延迟）、打开新窗口与内嵌 iframe（仅当 web_url 配置且可达；iframe 区域可全屏/刷新）。
  - `/proxy` 代理：概览状态/核心检测；订阅导入（URL 导入 + 文本/base64 导入）、订阅列表刷新/删除；节点列表（协议/名称/服务器/延迟/激活/测速/删除）、手动添加链接；路线设置（规则模式、核心 auto/sing-box/xray、端口）；规则 CRUD；生成配置 + 预览（JSON 折叠）、启动/停止/重启、状态与错误提示。**空状态必须完整渲染正文与空态文案（暂无订阅/暂无节点/暂无规则），所有集合访问前做 `Array.isArray`/`|| []` 归一化，`ov` 初始即为规范化对象，不得因 null 集合白屏；有数据时表格与设置正常回显。**
  - `/site` 个人站点：页面列表 + 新建/编辑/删除（slug/title/published/HTML 文本域）、静态文件上传/列表/删除、访问入口链接 `/site/` 新窗口打开。
  - `/music` 音乐：**以自建电台为主入口**——从播放列表（多选）或全部曲库新建/编辑电台，选择顺序/随机/单曲循环模式，启停/删除，显示正在播放（标题/艺术家/进度/剩余）、下一首、待播队列、最近播出、听众数与有效 MP3 数；提供站内播放、复制流地址、下载 `.m3u`、打开公开播放页；原公网电台代理折叠为「兼容：公网电台代理（旧）」不作为主入口。同时保留曲库（搜索、来源筛选 local/usb、上传/拖拽、播放/加入播放列表）、播放列表 CRUD、底部播放条（支持自建电台与断流重连）、输出模式说明。
- 登录：`admin` + 密码；登录后 token 存内存 + 依赖 HttpOnly Cookie，刷新后调用 `/api/auth/me` 恢复；401 自动跳 `/login`；顶部可改密码（弹窗）与退出。`Login.vue` 登录成功后读取 `route.query.redirect`：仅接受站内相对路径（拒绝外站/`//`/反斜杠/控制字符/`/login`）；若默认目标为 `/` 且 `/api/setup/status` 返回 `setup_required:true`（首启未配置 WiFi 且未完成/跳过向导）则跳 `/setup`；面板内所有站内页面（含 `/iot/*`）统一 `router.push`，不再整页跳转独立 IoT 页面。退出使用同源 `POST /api/auth/logout`（Cookie-only 可用，无额外 CSRF/Content-Type 要求），清除会话后 `/iot/` 立即回到 `/login?redirect=%2Fiot%2F`。
- 所有 API 错误展示后端 `error.message`；加载态/空态/禁用态；移动端可用（侧栏折叠为顶部导航）。
- 前端不直接使用绝对 `http://192.168.1.253` 或写死端口（同源相对路径 / `location.origin`），便于 80 端口、反向代理/换 IP。

## 6. 测试与验收

- 必测：auth 登录/错密/限速、未授权 401；system status 字段；nathub 校验与状态；proxy 链接解析（vmess/vless/trojan/ss/hysteria2/tuic）、订阅 import、节点 CRUD/激活、规则校验、sing-box/xray 配置生成（含规则/直连/阻断）、speedtest（本地假服务器）、start 无核心 409；**`proxy.Overview` 空库 JSON 的 `subscriptions`/`nodes`/`rules` 为 `[]` 而非 `null`（`overview_test.go`），列表接口空库同样为 `[]`**；site 页面 CRUD/公开访问/文件上传下载删除/路径穿越拒绝；music 本地曲库扫描/流 Range/播放列表/电台 CRUD/反代流（本地 httptest 上游）/输出能力；**自建电台 MP3 探测、CRUD/校验/非 MP3 过滤与 warnings、顺序/随机/单曲循环时间线、多听众并发流与中途加入对齐、自动下一首与循环、断流 503、重启恢复、旧 data.json 兼容、公开 M3U/播放页/转义与 CSP**；**`/iot` 面板 SSO 反代（fake upstream：未登录 API 401 `sso_required` + `Cache-Control: no-store`、未登录 GET `/iot`/`/iot/` 302 `Location=/login?redirect=<QueryEscape(RequestURI)>` 且编码正确、上游 0 命中、已登录注入正确 `X-FireRouter-User` 与 HMAC-SHA256 小写 hex、客户端伪造多值/大小写 `X-FireRouter-*` 全部剥除、面板 Bearer/client `Authorization` 与旧 `cca80iot_session` 不透传而 `cca80_session`/其余 Cookie/`X-CSRF`/`X-Forwarded-*`/查询串/路径保留、Cookie 失效但有效 Bearer 仍通过、密钥缺失/目录/空/非 hex fail-closed 503 `sso_unavailable` 且上游 0 命中、`CCA80_IOT_SSO_KEY_FILE` 环境变量覆盖、`/iotx` 仍面板 SPA、SSE 带 SSO 实时 hello、路径不 StripPrefix、≥1MiB body、上游不可达 502 `iot_unavailable`、面板 Cookie-only logout 后 `/iot/` 302 `/login?redirect=%2Fiot%2F` 且 API 401）**；`Login.vue` redirect 过滤与 `/iot` 整页跳转（`window.location.assign`）由构建检查/浏览器验收覆盖；WiFi/BT helper 参数校验（fake helper）；静态首页/PWA 资源；前端构建产物存在且无 8080/8090 入口引用。
- 管理 IP 必测：`ValidateMgmtCIDR` 表驱动（`192.168.10.253/24`、`192.168.11.253/24`、裸 IP→`/24`、拒绝网络/广播/组播/`0.0.0.0/8`/loopback/link-local/前缀越界、与额外 IP 冲突由 helper 判定）；`ValidateExtraCIDRs` 新语义（不再硬编码拒 `.253`、重复条目拒绝、mgmt=`.253` 时 helper 拒 `.253`、mgmt=`.250` 时 `.253` 可作为额外地址）；`helperclient` 父 ctx 取消后子命令仍按超时完成且不被杀（`TestCallSurvivesParentContextCancel`）；fake-helper 集成测试 `PUT /api/network/mgmt-ip` 正确转发 `mgmt-set --cidr <规范化 CIDR>`、非法 mgmt 面板 400 且不调用 helper、额外 `.253` 转发 helper 后冲突 502；`ui-smoke` 断言 `/network` 管理卡标题/输入值/按钮、额外 textarea 初始空、旧「受保护不可填写」不存在、新提示存在、受保护文案更新。
- 蓝牙配对必测：`NormalizeBTMAC` 表驱动（大小写兼容规范大写、拒绝空/短/非法字符/连字符/广播 `FF:FF:FF:FF:FF:FF`）；`parseBTInfo`/`parseBTShow`/`parseBTDevices` 去 ANSI/CR 与 `Paired:/Connected:/Trusted:` 解析；失败原因映射（not available/AuthenticationFailed/timeout/ConnectionFailed）与配对错误文案包含 SSH 交互提示；fake-helper 集成测试断言 4 个新 API 正确转发 `bt-pair|bt-connect|bt-disconnect|bt-remove --mac <大写 MAC>`、非法/空/广播 MAC 400 且 helper 0 调用、helper 领域错误 409 保留 code/message、未知 helper 错误 502 不吞；`ui-smoke` 通过 CDP Fetch mock `/api/bluetooth/devices` 三态设备断言配对/连接/断开/移除配对按钮与说明文案、390px 移动端页面不溢出。
- 首启向导必测：`RenderNetplan` 通用无 WiFi netplan / `wifis: {}` 生成完整 wlan0 块并二次替换不重复（`netplan_test.go`）；`NetplanWiFiConfigured` 区分真实 access-points / 空 / `{}` / 占位符 / 无 wifis；fake-helper 集成测试 `/api/setup/status` 未登录 401、首启 `wifi_configured=false / setup_required=true / setup_dhcp_active=true`、`/api/setup/complete` 原子写 `setup-done` 且幂等、已配置 WiFi 的旧板不要求向导；`ui-smoke` 校验 `/setup` 渲染与移动端无溢出（若启用向导专项 mock）。
- OTA 必测：`ValidateImageFile`（合法合成镜像、非 gzip/截断、过小、MBR 签名、p1 类型/起点、ext4 魔数、卷标错误）；`StageUpload`（流式大小限制、期望 sha 不符、非法镜像不破坏已有暂存、meta 读写、删除）；helper 白名单含 4 个 ota 子命令与参数校验（`dispatch_test.go`）；fake-helper 集成测试：5 个 `/api/ota/*` 未登录 401、status 字段、非法扩展名/非 gzip/sha 不符、合法上传暂存与 meta、flash 确认口令/sha 校验/不触发 arm、正确 flash 后 helper 依次收到 `ota-arm`（参数精确）与延迟 `ota-reboot`、disarm、delete、armed 时 delete 409、supported=false 时 upload 409；`scripts/ui-ota-smoke.mjs` 本地 headless Chrome 覆盖 `/ota` 渲染、非法与合法上传、确认弹窗 UPGRADE 门禁/取消不 arm、390px 不溢出、不支持状态；initramfs 脚本在 WSL loop 设备模拟成功写入/sha 不符删标记不改盘/无标记 no-op。
- SSH 必测：`ssh_common_test.go` 覆盖端口校验与保留端口、PermitRootLogin 归一化、drop-in 格式、`sshd -T` 解析、root 密码长度/控制字符、Ed25519 公钥解析/指纹/注释、可选前缀与非法公钥/指纹拒绝；`dispatch_test.go` 白名单回归含 6 个 ssh 子命令；fake-helper 持久化 SSH state（`CCA80_FAKE_SSH_STATE`，`CCA80_FAKE_SSH_SUPPORTED=0` 模拟不可用）；集成测试覆盖 6 个 `/api/ssh/*` 未登录 401、配置/公钥/密码/动作本地校验 400 不调 helper、合法变更的 helper 参数精确断言与状态持久化、`ssh_validation_failed` 409、`ssh_key_not_found` 404、`ssh_unsupported` 409、响应与 helper 日志无明文密码；`scripts/ui-ssh-smoke.mjs` 覆盖 `/ssh` 状态与导航、保存配置、端口 80 报错、添加/重复/删除公钥、root 密码不一致与设置成功、服务启停/自启、390px 无溢出、不支持状态禁用控件；镜像离线校验断言无 `/root/.ssh` 与 authorized_keys、chroot helper `ssh-status` `supported=true` 且 `authorized_keys:[]`、`sshd -t` 接受面板 drop-in。
- 集成测试文件：`tests/intg-api.test.cjs`（test-dev 产权），node:test，启动 `CCA80_BIN`（默认 `E:\work\cca80\panel\dist\cca80-panel.exe`），临时 `CCA80_DATA_DIR`、随机端口、fake helper 脚本（Node 生成）验证 helper 调用参数；逐项断言；结束后清进程/临时目录。IoT 反代单测位于 `internal/app/iotproxy_test.go`（使用 `httptest` 假 IoT 上游）。
- 共享管理必测：`internal/sharecfg/sharecfg_test.go`（用户名/密码/共享名/路径/备注/端口校验、密码哈希/校验、Samba 配置渲染与托管头/SMB2+、ACL 输出、配置 marshal/load 往返）；`internal/sharedav/server_test.go`（Basic 认证、只读仅允许安全方法且写方法 403、读写 PROPFIND/GET/HEAD/PUT/DELETE/MKCOL/COPY/MOVE/LOCK/UNLOCK、拒绝 `..`/编码穿越/符号链接逃逸、配置热更新与禁用/损坏/缺失 503、rootFS 逃逸）；`internal/helper/dispatch_test.go` 白名单回归含 7 个 share 子命令；fake-helper 持久化共享 state（`CCA80_FAKE_SHARES_STATE`，`CCA80_FAKE_SAMBA_SUPPORTED=0` / `CCA80_FAKE_WEBDAV_SUPPORTED=0` 模拟不可用）；集成测试覆盖 8 个 `/api/shares/*` 未登录 401、设置/用户/共享本地校验 400 不调用 helper 变更命令、settings/users/shares CRUD 的 helper 参数精确断言与状态持久化、重复用户/重名/冲突/应用失败→409、不存在用户/共享→404、helper 级 invalid_argument→400、明文密码不出现在响应/DOM/helper 日志、不支持 Samba/WebDAV 启用→409 `share_samba_unsupported`/`share_webdav_unsupported`；`scripts/ui-shares-smoke.mjs` 覆盖 `/shares` 初始状态、协议设置保存与保留端口 80 前端拦截、用户添加/密码不一致/重复/重置、共享新建（默认路径、URL、ACL 徽章）/重名/编辑/删除、删除用户确认与 ACL 同步、390px 页面无溢出且表格内部滚动、不支持状态禁用控件；镜像 bake 断言 `samba`/`samba-common-bin` 已安装、`share-init`/`share-status` supported=true 且默认空用户/空共享、config.json `root:root 0640` 无明文密码字段、smb.conf 为托管头且含 SMB2_02/map to guest=never/445、`smbd.service` 与 `cca80-webdav.service` 已 enable、二进制复制一致。**真机真实 SMB/WebDAV 客户端读写与受控 chroot 行为见验收报告豁免/实测记录。**
- 真机验收：部署后 `http://192.168.1.253/healthz`（80）、`http://192.168.1.253/` 首页/静态资源 200、登录（不重置现有密码）、全部 GET API（含 `/api/proxy/overview` 集合为数组、核心 `installed:true`）、站点 CRUD/公开访问、代理生成（无节点时清晰提示；临时测试节点验证后可清理，不启动真实代理）、曲库/流/播放列表、自建电台流/M3U/播放页（80 下绝对地址基于请求 Host）、旧电台流反代、helper 只读调用（WiFi 状态等）、蓝牙状态与蓝牙配对/连接/断开/移除 API（非法 MAC 400 `invalid_argument`、不存在/未扫描 MAC 4 操作快速 409 可读错误且不挂起、不改变已配对状态；真实配对需用户用真实设备点击验证）、RSS<30MB、`ss` 确认面板仅 80 监听、8080 无监听且访问失败、`cca80-iot` HTTP `127.0.0.1:8090` 仅本机回环且外部连接被拒绝、MQTT `1883` 可达且 PID/服务未被改动、relayd/SSH/.253 未受影响；**firerouterIoT 内嵌 + 单登录（面板登录一次，现行口径）**：未登录 `GET /iot`/`/iot/`/`/iot/devices` 302 `/login?redirect=%2Fiot%2Fdevices`（`no-store`）、`/iot/api/healthz` 与 `/iot/api/events/stream` 401 `sso_required`；面板登录 Cookie 后 `/iot`、`/iot/` 302 `/iot/devices`，`/iot/devices`（含 `/iot/rules|logs|settings|system`）返回面板 firerouter SPA（内嵌 firerouterIoT 视图，不再返回 IoT 独立页面），旧 `/iot/manifest.webmanifest|sw.js|styles.css|favicon.svg|index.html|js/*` 等旧静态路径无论是否登录/任意方法均 404 JSON `not_found` + `no-store`（不返回 SPA/不 302/IoT 上游 0 命中），非 GET 非 API 真实 SPA 路由返回 405 JSON；`/iot/api/healthz` 200、`/iot/api/auth/me` 200 `sso=true username=admin`、`/iot/api/devices|rules|rule-logs|settings|system/status` 经面板代理 200、SSE `/iot/api/events/stream` 收到 `event: hello`；浏览器未登录 `/iot/` 落到面板登录页，填 `admin` 登录一次后进入面板 `/iot/devices`（firerouter 壳 + `firerouterIoT` 设备页 + SSE 已连接，无 `CC-A80 IoT` 独立页/登录页）；SSE 仅在 IoT 路由建立，离开路由/`pagehide` 关闭，`ui-smoke` 断言设备/规则/日志/设置/系统 5 项与移动端无溢出；同源 Cookie-only `POST /api/auth/logout` 200 清 `cca80_session` 后 `/iot*` 页面立即回 `/login?redirect=%2Fiot%2Fdevices`、旧 Cookie 访问 `/iot/api/*` 401；`ui-smoke` 保留首页侧栏与磁贴入口、`/proxy` 正文/空态、390px 移动端与 `/login` 测量断言；旧 IoT manifest 缺 `crossorigin` 告警不再出现（当前 `consoleErrors=[]`、`expectedAuthProbes=6`）；**`/login` 通过 `getComputedStyle`/`getBoundingClientRect` 断言用户名与密码框宽度（≤1px 误差）、高度、字号、padding、border、radius、背景、focus 一致，标签/按钮对齐，桌面与 390px 无溢出，并保存 `docs/ui-login.png`、`docs/ui-login-mobile.png`；新增 `docs/ui-network.png` 与 `/network` 管理 IP 断言**。禁止重启板子；不得实际切换 WiFi（用校验/模拟，记录在豁免台账）；管理 IP 真机变更仅允许在已确认 systemd timer 自动回滚可用时执行，必须包含同网段流程 A（确认保持后恢复）与流程 B（不确认等待自动回滚），最终恢复 `192.168.1.253/24`、无 pending、relayd/panel/iot 全 active，并在报告记录最终哈希与豁免。

## 7. 构建与部署（总工执行）

- 前端：`cd web && npm install && npm run build` → `web/dist`。
- 后端：`CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-s -w -X main.version=1.0.0" -o dist/cca80-panel ./cmd/cca80-panel`；helper 同理 → `dist/cca80-panel-helper`；Windows 测试二进制 `dist/cca80-panel.exe`。
- 板端：`/opt/cca80-panel/cca80-panel`、`/opt/cca80-panel/cca80-webdav`、`/usr/local/libexec/cca80-panel-helper`、`/var/lib/cca80-panel`（cca80:cca80）、`/etc/cca80-shares/config.json`（root:root 0640）、`/etc/samba/smb.conf`（托管）、`/srv/shares`（默认共享根目录 root:root 0775）、`/etc/cca80-panel/panel.env`（模板默认 `CCA80_ADDR=0.0.0.0:80`；已有文件保留不覆盖）、`/etc/systemd/system/cca80-panel.service`（`AmbientCapabilities=CAP_NET_BIND_SERVICE` + `SupplementaryGroups=firerouter-sso`）、`/etc/systemd/system/cca80-webdav.service`、`/etc/sudoers.d/cca80-panel`。`build-image.sh` 的 `PACKAGES` 必须包含 `samba samba-common-bin`；`bake-apps.sh` 安装 cca80-webdav/单元、执行 chroot `helper share-init` 并断言托管 smb.conf，enable `smbd.service` 与 `cca80-webdav.service`（smbd 为发行版单元需指向真实路径）；`install-board.sh` 部署 webdav 二进制/单元并调用 `helper share-init`（不覆盖已有用户配置），仅当 config 启用时 enable/restart 对应服务，Samba 未安装时尝试 apt 安装并告警。SSO 权限由 `install-board.sh` 幂等维护：系统组 `firerouter-sso` 存在且包含 `cca80`；`/etc/firerouter` `root:root 0755`；`/etc/firerouter/sso.key` 若不存在则 noclobber 原子生成 64 位 hex，若已存在（如 IoT 先创建）绝不覆盖，统一 `root:firerouter-sso 0640`；日志仅打印权限/位数，不打印密钥。部署脚本不得修改 `cca80-iot` 代码/服务/数据库/密码、`8090`/`1883` 监听及 WiFi/netplan/SSH 配置，不重启 `cca80-iot` 与板子；只重启 `cca80-panel.service`。`/iot` 反向代理默认上游固定 `http://127.0.0.1:8090`（仅本机回环，不对外）。代理核心 `/usr/local/bin/sing-box` 1.14.11 与 `/usr/local/bin/xray` 26.12.22 随板端环境保留，部署脚本不改动/不覆盖核心二进制。
- 管理 IP 相关部署/预检：`install-board.sh` 与 `scripts/deploy.sh` 预检不再写死 `192.168.1.253`，从 `10-mgmt-label.conf`（回退 `/etc/default/cca80-relayd`）读取当前管理 CIDR，校验 `br0` 持有该 CIDR 且 `relayd.service` active；`scripts/deploy.sh` 支持 `CCA80_HOST`（默认 `192.168.1.253`），`deploy.ps1` 支持 `-TargetHost` / `CCA80_HOST`。relayd 动态文件（`E:\work\cca80\relayd\{relayd.service,cca80-relayd-pre.sh,cca80-relayd-guard.sh}`）安装到 `/etc/systemd/system/relayd.service`、`/usr/local/sbin/cca80-relayd-pre.sh`、`/usr/local/sbin/cca80-relayd-guard.sh`，首次以当前管理 IP 初始化 `/etc/default/cca80-relayd`（`MGMT_IP`/`MGMT_CIDR`，0644）并 `daemon-reload` + `systemctl restart relayd.service` 验证 pre 检查通过、relayd active、rules/table 16800 `src` 当前 IP；guard 在两阶段 pending/回滚 timer 活动期间跳过重启 relayd。`relayd/deploy-relayd.sh` 会执行 `netplan apply`（可能扰动 WiFi），管理 IP 变更/relayd 脚本更新不要直接运行它；该脚本仅在 `10-mgmt-label.conf`/env 不存在时初始化，不覆盖现有文件。
- 首次启动/管理 IP 兜底（2026-12-27）：`bake-apps.sh` 必须移除 Armbian firstlogin 标记与 profile 钩子、把 root 密码设为 `123456`（`CCA80_ROOT_PASSWORD` 可覆盖）并保持镜像内无任何 `authorized_keys`；`CCA80_MGMT_CIDR`（默认 `192.168.1.253/24`）写入 `10-mgmt-label.conf` 与 `/etc/default/cca80-relayd`；`cca80-mgmt-ip.service` 在 `setup-dhcp`/`relayd` 之前兜底给 `br0` 添加管理地址；`cca80-relayd-pre.sh` 在管理地址与上行 WiFi 不同网段时 table 16800 默认/上行路由不得强制 `src $MGMT_IP`，只对 `MGMT_NET dev br0 src $MGMT_IP metric 150` 带 `src`，`cca80-relayd-guard.sh` 必须接受该形态。共享 helper 对已 enabled 的 `smbd`/`cca80-webdav` 单元跳过重复 `systemctl enable`，未启用时使用 30s 超时避免慢板回滚。
## Phase 0 多设备平台化（2026-12-27 起，覆盖前文 CC-A80 硬编码条款）

- **设备 profile**：权威文件 `/etc/firerouter/device.json`（仓库 `boards/cubieboard4/profile.json`，schema 1；env `FIREROUTER_DEVICE_PROFILE` 可覆盖）。`panel/internal/deviceprofile.Resolve()` 读取，缺失/非法回退内置 `cubieboard4`。profile 决定：`id/display_name/arch/features.{wifi,bluetooth,relayd,audio,hardware_keys}`、上行接口类型/接口名/可选网关、LAN 接口列表/桥接口/dummy/桥 MAC 是否跟随上行（`uplink`/空）、promisc、管理接口/标签/默认 CIDR、策略路由表号（main/upstream/lan）与 metric、首启 DHCP 默认值、netplan 文件名、蓝牙 hci、OTA initramfs 路径。`RequiresWiFiSetup()` 仅在 `features.wifi && uplink.kind==wifi` 时为真。
- **统一网络设置**：权威文件 `/etc/cca80-panel/network.json`：`{management_cidr, extra_addresses[], dhcp_server{enabled,auto,start,end,gateway,dns[]}}`。`panel/internal/networkcfg`：`Defaults/Load/Save/LoadOrDefault/ValidateSettings/ApplyManagementCIDR/RenderRelaydEnv/RenderDHCPEnv/RenderDNSMasq/RenderMgmtDropin/RenderExtraDropin`。DSL：`management_cidr` 必填为合法 IPv4 CIDR（裸 IP 补 `/24`，拒绝 0/127/169.254/组播/网络/广播）；额外地址 0–4 个合法 CIDR 不重复且不等于管理 IP；DHCP 校验：地址池必须在管理网段、start<=end、不含网关/管理 IP/额外静态 IP，DNS 全为 IPv4；`enabled=false` 允许空池；改管理 IP 时若旧地址池仍合法则保留，否则由 profile/网段推导；禁用时保留 `enabled=false` 与池。DHCP 语义：`enabled=false` 永不启动；`enabled && auto` 仅初始化期运行（`setup-done` 存在或需求 WiFi 的设备已配置 WiFi 后停止）；`enabled && !auto` 显式常驻。旧镜像的 `10-mgmt-label.conf`/`relayd.env`/`cca80-dhcp`/`20-panel-extra.conf` 缺失 `network.json` 时自动迁移出视图。
- **helper 新增子命令**（已加入顶层 `Run` 白名单）：`net-init [--mgmt-cidr CIDR] [--force]` 按 profile 初始化或重渲染全部派生文件（已有 `network.json` 默认保留，新镜像 bake 调用）；`dhcp-set --enabled true|false [--start IP --end IP]` 两阶段校验无 pending 后写 settings/env/dnsmasq、`dnsmasq --test` 临时校验、`systemctl restart cca80-setup-dhcp.service`（auto 模式按规则跳过）、启动失败恢复备份；`dhcp-reconcile` 按当前设置与 setup-done/WiFi 状态收敛服务。`setup-status` 保留旧字段并新增 `profile_id/profile_display_name/wifi_required/network_ready/management_interface/relayd_mode/dhcp_server`；`setup_required = !setup_completed && !network_ready`（`network_ready` 由 helper 给出，旧 helper 缺该字段时前端/后端回退 `wifi_configured`）。
- **helper 网络行为变更**：`wifi-connect`/`mgmt-set`/`extra-set`/`net-rollback` 均使用 profile 的 netplan 路径、管理接口、标签、策略表号、relayd 条件；仅当 `p.UsesRelayd() && 当前 netplan 已配置 WiFi` 时校验/要求 relayd active、ip rule 与 table src（首启未配 WiFi 时改管理 IP/额外 IP 不因 relayd inactive 回滚）。`mgmt-set`/`extra-set` 成功后按 `network.json` 重写 relayd/dhcp/dnsmasq/mgmt drop-in；`mgmt-set` 同样调用 `syncDHCPService`；`RenderNetplan` 生成 WiFi 配置不再写死网关 `192.168.1.254`、路由与 DNS，由上游 DHCP 下发。`alignBridgeMAC` 动态读上行 MAC 对齐桥 MAC。`helper` 错误码映射：`invalid_argument`→400，`pending_exists/wifi_not_configured/wifi_unsupported`→409，其余 502。
- **API**：`PUT /api/network/dhcp` body `{enabled:boolean,start?:string,end?:string}` → helper `dhcp-set --enabled <bool> [--start ...] [--end ...]` → 200 `{ok:true,dhcp_server,settings,message}`；`GET /api/network/overview` 增加上述 profile 字段与 `routes[].table`；Windows 桩返回内置 profile 默认值用于集成测试。
- **前端**：`/network` 增加 DHCP 服务器卡（启用勾选/地址池/保存）、按 `wifi_interface` 动态显示 WiFi 卡与管理接口/标签、路由表增加“表”列；`/setup` 第二步顶部“管理地址与 DHCP”卡（管理 IP 两阶段待确认、DHCP 启停/地址池、实时状态/auto/显式说明），WiFi 卡仅在 `wifiSupported` 显示，`wifi_required=false` 可仅配管理地址/DHCP 完成向导。`data-setup-network-card/data-setup-mgmt-input/data-setup-mgmt-save/data-setup-dhcp-enabled/data-setup-dhcp-start/data-setup-dhcp-end/data-setup-dhcp-save` 为新增测试选择器。
- **relayd 脚本**：`cca80-relayd-pre.sh`（接口/表号/metric/网关策略均来自 env；`BRIDGE_MAC_MODE` 缺省 uplink、显式空禁用；promisc 可选；`UPLINK_GATEWAY=from-dhcp` 运行时读取上行默认路由写 `/run/cca80-relayd-state.env`；同网段默认带 `src MGMT_IP`，跨网段改为 `MGMT_NET dev br0 src MGMT_IP metric 150`）、`cca80-relayd-guard.sh`（state 缺失/网关变化/规则或路由缺失时重启；跨网段/同网段均校验；pending/timer 期间让位）、`cca80-mgmt-ip.sh`（profile 接口/标签）、`cca80-setup-dhcp-pre.sh`（DHCP_ENABLED/DHCP_AUTO/DHCP_IF/SETUP_REQUIRES_WIFI）、`cca80-wifi-configured.sh`（NETPLAN_FILE 优先 env，默认 `20-br0-cca80.yaml`）、`relayd.service`（ExecStart 使用 env 的 `${BRIDGE_IF}/${UPLINK_IF}/${MGMT_IP}`）。`relayd/setup-dnsmasq.conf` 已删除；`cca80-setup-dhcp.service` 仍以 `/etc/cca80/setup-dnsmasq.conf` 为配置路径，内容由 helper 生成。
- **构建/部署**：`bake-apps.sh` 必检 `boards/cubieboard4/profile.json`，安装到 `/etc/firerouter/device.json`，不安装静态 setup-dnsmasq.conf、不手写 mgmt drop-in/relayd env，改为 chroot 执行 `cca80-panel-helper net-init --mgmt-cidr "$MGMT_CIDR"` 并校验生成文件、`dnsmasq --test`、`netplan generate`；`install-board.sh` 预检/postflight 从 `network.json`（回退 mgmt drop-in/relayd env）读取管理 CIDR，br0 未持地址/relayd inactive 仅 WARN 不阻断。
- **测试**：`go test ./...` 含 `deviceprofile`/`networkcfg`/`helper` 新单测；`node --test tests/intg-api.test.cjs` 新增 `network: profile-aware overview and DHCP settings API`（含 `dhcp-set` 参数转发、无效范围 400、关闭 enabled=false）；fake-helper `setup-status` 增加 `wifi_required/network_ready/profile_*` 与 `dhcp-set/dhcp-reconcile` mock；`relayd` 脚本通过 `sh -n`/`bash -n`。
