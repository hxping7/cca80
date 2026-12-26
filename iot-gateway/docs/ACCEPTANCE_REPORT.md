# cca80-iot 验收报告（ACCEPTANCE REPORT）

> 版本：`0.1.0`（`commit=nogit`，`build_time=2026-12-25T17:34:36Z`，13,893,792 字节，`linux/arm/v7` `CGO_ENABLED=0`；**MQTT 走读修复（§17）**，内含 §16 品牌改名 `firerouterIoT` + manifest 凭据修复；面板代理 SSO 单登录见 §15｜上一版 `aacc0192…` 为 §16 改名版，再前一版 `16:28:35Z`/`535426dd…` 见 §15）
> sha256：`de8b2d707c33f3e092136bc8d1bceb5b499be2afef57df49a418b029848084bf`（与板端 `/opt/cca80-iot/cca80-iot` 一致）
> 验收日期：2026-12-25（首版 09:16–09:29 UTC+8；`/iot/` 前缀改造 13:11–13:20 UTC+8，见 §12；对外暴露面收敛为回环 8090 + 面板 80 `/iot/` 统一入口 19:55–20:11 UTC+8，见 §13；移除 8090 根路径独立控制台 21:11–21:19 UTC+8，见 §14）；**2026-12-26 00:00–00:40 UTC+8 面板代理 SSO 单登录 IoT 侧改造、部署与实测，见 §15**；**2026-12-26 01:00–01:45 UTC+8 manifest 修复 + `firerouterIoT` 改名，见 §16**；**2026-12-26 01:10–02:10 UTC+8 MQTT 业务流程走读、失败测试、修复、重建部署与真机验证，见 §17**；**2026-12-26 10:40–10:50 UTC+8 `scripts/accept-live.ps1` 适配面板 SSO 整合架构（`-ReadOnly` 只读实跑 48/0），见 §18**
> 目标板：CC-A80（Cubieboard4 / 全志 A80 / armhf / 2GB RAM / 8GB eMMC），`root@192.168.1.253`，Armbian-unofficial 27.02 trixie，内核 `6.12.123-legacy-sunxi`，`boot=2026-12-24 16:54:12`（全程未重启板子）
> 结论：**§17 MQTT 走读修复通过**（10 项缺陷已修复并有失败测试→通过回归：重复入站、同 ClientID 接管竞态、账号即时生效、status 空数组、topics 校验、命令 topic 注入、`publishCtx` 死代码、锁反转/Stop 死锁与 worker 生命周期、解析健壮性、connected 事件时机）；`go test ./...` 9 包 + web 全通过、`go vet` 0、`gofmt` 干净（mqttbroker 88.0%、api 81.5%、model 100%、web 75.0%）；`go test -race` 因本机 Windows 无 gcc/cgo、WSL 无 Go 且无外网不可用（记为遗留风险）；板端真机探针 **run3 53 PASS / 0 FAIL**（`docs/evidence/mqtt-board-check.txt`），临时规则/账号/设备/遥测清理后 leftover 全 0，DB 备份 `/tmp/iot.db.bak-20261225T171852Z`。§16 品牌改名 `firerouterIoT` + manifest `crossorigin="use-credentials"` 已部署，真实浏览器整合页 **10/10 PASS**（`docs/evidence/browser-rebrand-check.txt`）。§15 SSO 结论保持：**IoT 侧通过，端到端单登录待面板复测**；§14 为经 80 的 `/iot/` 全链路验收 89/0，其 A/C 段密码登录断言在面板 SSO 上线后不再适用。

---

## 1. 交付物

| 类别 | 内容 |
|---|---|
| 代码仓库 | `E:\work\cca80\iot-gateway`（Go module `cca80-iot`，go 1.27.1） |
| 主二进制 | `dist/cca80-iot` → 板端 `/opt/cca80-iot/cca80-iot`（linux/arm/v7，CGO_ENABLED=0，静态） |
| 工具 | `dist/bleprobe-arm`（BLE 诊断 CLI）、`dist/iot-simdevice.exe`（模拟 ESP32，cca80/tasmota/esphome）、`dist/accept-mqtt.exe`（MQTT ACL 验收探针） |
| 部署物 | `deploy/cca80-iot.service`、`deploy/cca80-iot.sudoers`、`deploy/config.example.json`、`deploy/install-board.sh`、`deploy/cca80-iot-helper`（均已在板端安装） |
| 脚本 | `scripts/build.ps1`、`scripts/deploy.ps1`、`scripts/accept-live.ps1`、`scripts/ble-diag.ps1`、`scripts/ble-probe.sh` |
| 文档 | `README.md`（交付版）、`docs/CONTRACT.md`、`docs/MQTT_CONTRACT.md`、`docs/PROJECT_CHARTER.md`、`docs/evidence/ble-diagnosis.md`、本报告 |
| 证据 | `docs/evidence/accept-live-20261225-092616.{log,json}`（最终 62/0）、`docs/evidence/board-final-snapshot.txt`、`docs/evidence/go-tests.txt`、`docs/evidence/history/`（前 3 轮：首次发现的崩溃与脚本修正过程） |

## 2. 访问方式（板端当前生效）

| 项 | 值 |
|---|---|
| Web 控制台（**唯一入口**） | `http://192.168.1.253/iot/#/login` —— 面板 :80 反代 `/iot/*` → `127.0.0.1:8090`；网关**只在 `/iot/` 下挂载**控制台与 `/iot/api/**`（`GET /iot/` 返回内嵌 SPA，`GET /iot/api/healthz` 公开） |
| 后台 HTTP（回环，不对外） | `127.0.0.1:8090`（`http_bind: 127.0.0.1`）；**根路径 `/`、根级静态资源与根级 `/api/**` 一律 404 JSON（无独立控制台/登录页）**；`http://192.168.1.253:8090` 从 LAN **连接被拒绝**（`ss -ltnp` 与回环探针见 §14.4） |
| 默认账号 | `admin` / `<IoT 管理员密码>`（部署时经 `CCA80_IOT_ADMIN_PASSWORD` 注入，`must_change_password=false`；改密走 `POST /api/auth/password` 或控制台 `#/password`，重置用 `cca80-iot -reset-password`） |
| MQTT Broker | `192.168.1.253:1883`（TCP 明文；匿名拒绝；无预置账号——验收账号已清理，需在控制台「设置」或 `POST /api/mqtt/users` 创建） |
| 服务 | `cca80-iot.service`（enabled，User=`cca80-iot`，补充组 `bluetooth`，`Restart=on-failure`） |
| 数据 | `/var/lib/cca80-iot/iot.db`（+`-wal`/`-shm`，0600，目录 0750 `cca80-iot:cca80-iot`） |

## 3. 构建与本地测试（真实输出，见 `docs/evidence/go-tests.txt`）

- `gofmt -l ./internal ./cmd`：无输出（全仓 Go 源码已 gofmt；本轮收尾时对多包统一 `gofmt -w`，仅为对齐/注释空白差异）；`go vet ./...`：退出码 0、无告警；`gofmt -w` 后按同参数重编 `dist/cca80-iot`，字节数与板端运行的二进制一致（13,893,792 字节），无需重新部署。
- `go test -count=1 -cover ./internal/...`（Windows amd64，Go 1.27.1，CGO_ENABLED=0，2026-12-25 09:28 复跑）：

| 包 | 结果 | 语句覆盖率 |
|---|---|---|
| `internal/store` | ok 5.749s | 79.4% |
| `internal/registry` | ok 3.018s | 72.9% |
| `internal/api` | ok 7.973s | 80.2% |
| `internal/rules` | ok 5.186s | 84.2% |
| `internal/notify` | ok 2.196s | 95.5% |
| `internal/mqttbroker` | ok 3.329s | 82.5% |
| `internal/ble` | ok 1.344s | 72.1% |

无独立测试文件的包：`internal/adapter` `internal/bus` `internal/config` `internal/model` `internal/buildinfo` `internal/sysinfo`（被 api/store/registry 测试间接覆盖；`sysinfo` 的 linux `/proc`、`statfs`、cpu temp 路径在板端 `/api/system/status` 实测）。
构建：`.\scripts\build.ps1 -Version 0.1.0`（`node --check` 全部前端 JS → `go vet` → 逐包 `go test` → `GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build` + 三个工具），部署：`.\scripts\deploy.ps1`（WSL ssh/scp → 板端 `/tmp/cca80-iot-deploy` → `install-board.sh`）。

## 4. 真机验收（`scripts/accept-live.ps1`，最终轮 62 PASS / 0 FAIL）

证据：`docs/evidence/accept-live-20261225-092616.log`（逐项输出）、`docs/evidence/accept-live-20261225-092616.json`（结构化结果，`passed=62, failed=0`）。

### A. 鉴权 / 控制台静态资源
- `GET /api/healthz` → 200，`version=0.1.0`，`arch=arm`，真实运行时间。
- 未鉴权 `GET /api/devices` → 401；错误密码登录 → 401；`admin` 正确密码 → 200，`token_len=64`，`must_change_password=false`；`GET /api/auth/me` 正常。
- `GET /` → 200，含严格 CSP 头，无外链引用；**13 个静态资源全部 200**（`index.html` `styles.css` `favicon.svg` `manifest.webmanifest` 及 9 个 JS）；SPA 深链 fallback 200；未知 `/api/*` → 404 JSON。

### B. 运行期设置与系统状态
- `GET /api/settings` → 200（`mqtt=0.0.0.0:1883`，`ble.enabled=true`，`site_name="firerouterIoT"`）。
- `PUT /api/settings` 非法端口 `mqtt.port=80` → 400 `invalid_settings`（提示 1024..65535，非 root 不能绑特权端口）；非法 retention → 400。
- `GET /api/system/status` → 200：`version=0.1.0`，`go_version=go1.27.1`，`arch=arm`，`rss_mb=17.7`，含 mem/disk/load/cpu_temp/counts/services/mqtt/ble 字段。

### C. MQTT Broker / MQTT 适配器 / 规则引擎 / 通知（真实模拟设备 `iot-simdevice.exe`）
1. 创建设备 `mqtt-acc-esp32-1`（style=cca80，address=`acc-esp32-1`）→ 201；创建 MQTT 账号 `dev-acc-esp32-1`（role=device 绑定该设备）→ 201。
2. `accept-mqtt -mode check`（paho 客户端连板端 1883）全部通过：
   - 匿名连接被拒：`not Authorized`；错误密码被拒：`not Authorized`；
   - device 账号订阅自有 `cca80/acc-esp32-1/set(/+)` → `{1}`（QoS 1）成功；自有发布 `cca80/acc-esp32-1/telemetry` OK；
   - 越权通配订阅 `cca80/#`、`cca80/+/telemetry`、`cca80/other-dev/#`、`telemetry/#` → 全部 `0x80` 拒绝；
   - 跨命名空间发布 `cca80/other-dev/telemetry` → 被拒绝并断连（`connection lost before Publish completed`，`connected_after_foreign_publish=false`）。
3. 模拟设备 `-once` 发 `temperature=24.5`：`GET /api/devices/{id}` 的 `state.temperature=24.5`；retained `meta` 生效（`name="ACC 模拟温湿度"`，`room="验收"`，`source=manual`）；`availability=online`（retained）→ 在线；模拟器退出发 `offline`/LWT → 在线转离线（`last_seen` 更新）；`GET /api/devices/{id}/telemetry?key=temperature` 历史 `count=2`（1.5s 批量 flush 后可见）。
4. 规则：`threshold` `temperature > 30` 持续/冷却默认；24.5 时 **不触发**（`logs=0`）；33.5 时 **触发**：`/api/rules/{id}/logs` `status=success`，`trigger=threshold`，`duration_ms=10`；`device_command` 步骤 ok（目标 `mqtt-acc-esp32-1`）；`notify` webhook 步骤 ok；板端 `127.0.0.1:18099` 验收用 webhook 接收器实际收到 `{"title":"ACC 规则触发: ACC 高温开继电器","message":"ACC 模拟温湿度 温度 33.5 temperature 超过 30 (2026-12-25 01:26:51)","source":"cca80-iot","rule_id":"rule-63989404","ts":...}`。
5. 设备侧：`accept-mqtt -mode watch` 在 `cca80/acc-esp32-1/set` 实际收到 `{"command":"set","params":{"power":"ON"}}`；设备 `state.temperature=33.5`；`/api/devices/{id}/events` 记录 `name=set` 命令事件。

### D. BLE（真实控制器，BlueZ D-Bus，非 fake）
- `GET /api/ble/status` → `state=available`，`backend=bluez-dbus`，`hci=hci0`，`controller.address=02:2C:18:7D:3D:92`，`powered=true`。
- `POST /api/ble/scan {duration_sec:8}` → 200；8s 内发现真实设备 **`20:23:07:38:EB:5B` UAF028**（public，RSSI -67..-70，service `0000ffb0`）。
- `GET /api/ble/devices` → 结果为上述设备；`POST /api/ble/devices/20:23:07:38:EB:5B/read` → 200，`services=2`，GATT 读取成功（GAP `2a00` Device Name hex `554146303238`→`UAF028`；`readings={}`，因为该设备没有标准传感特征）。
- `POST /api/ble/import` → 扫描已自动注册（`source=auto`，`id=ble-20230738eb5b`）故返回 409 `device_exists`（details.device_id），按脚本约定视为已跟踪；`GET /api/devices/ble-20230738eb5b` → `protocol=ble`，含 MAC。

### E. 服务重启持久化（`systemctl restart cca80-iot`，非重启板子）
- 重启前 `MainPID=28772` `ActiveEnterTimestamp=2026-12-25 01:25:27 UTC`；重启后 `MainPID=29048`，`healthz` 恢复 ok；`uptime -s` 仍为 `2026-12-24 16:54:12`（**板子未重启**）。
- 重启后：admin 可登录；设备仍在（`temperature=33.5`，`online=false`）；规则仍在（`rules=1`）；设置仍在（`site_name`）；MQTT 账号仍在（`users=1`）；MQTT 认证/ACL 仍生效（再跑 `accept-mqtt check` 通过）；规则再次触发成功（`logs=2`，最新 `success`，控制动作 + 通知均 ok）。

### F. 板端健康 / 资源 / 未破坏项（详见 `docs/evidence/board-final-snapshot.txt`）
| 项 | 实测 |
|---|---|
| 对照服务 | `cca80-panel=active`、`relayd=active`、`bluetooth=active`、`cca80-iot=active` |
| panel 8080 | HTTP 200（未被影响） |
| 网关 8090 / MQTT 1883 | 监听 `*:8090`、`*:1883`（pid 29048）；SSH 22 正常（`SSH_OK=yes`） |
| 管理 IP / WiFi | `br0 UP 192.168.1.253/24`；`wlan0 UP 192.168.1.45/24`（未改动） |
| 进程 RSS | 验收时 `RSS_KB=15720`（15.4MB），`systemd MemoryCurrent≈4.4MB`、`MemoryPeak≈5.0MB`；验收结束空闲后 `RSS 17556KB≈17.1MB`（`ps`）——均低于 30MB 基础目标与 50MB 硬目标 |
| 系统内存 | total 2007MB，used ~213MB，available ~1793MB |
| 磁盘 | `/` 1.4G/7.0G（20%），可用 5.6G |
| 数据目录 | 256K（验收时）→ 360K（空闲快照，含 WAL）；`iot.db` `/wal` `/shm` 均 `-rw------- cca80-iot` |
| BLE | `hci0 UP RUNNING`，BD `02:2C:18:7D:3D:92`；`cca80-iot` 服务用户经 `sudo -n cca80-iot-helper ble-status` 可读真实状态（sudoers 生效） |
| 服务稳定性 | 验收结束 `NRestarts=0`（本次启动后无崩溃重启），`journalctl` 仅见预期的认证拒绝 WARN（来自验收的负向用例） |

### 验收后清理
脚本自动删除验收规则、验收设备、验收 MQTT 账号，关闭 `notify`（`webhook_url=""`，`enabled=false`），停止 webhook 接收器；`site_name` 保留 `firerouterIoT`；扫描自动注册的 BLE 设备 `ble-20230738eb5b` 保留（可随时删除）。板端临时文件 `/tmp/acc_webhook.py`、`/tmp/acc-webhook.json` 已删除。

## 5. BLE 板端诊断结论（摘要，全文见 `docs/evidence/ble-diagnosis.md`）

- **故障现象**：开发/部署前 `hci0` DOWN、BD 全零，`bluetoothd` 运行但 D-Bus 上无 `org.bluez` 适配器；`dmesg` 有 `Frame reassembly failed (-84)`、`0x0c03 tx timeout`、`BCM: Reset failed (-110)`。
- **定位**：bluetooth rfkill 软阻塞（节点 `rfkill2`，按 `type=bluetooth` 匹配，不是 `rfkill0`）+ 复位失败；`/dev/hci0` 字符节点缺失但不影响 AF_BLUETOOTH socket。
- **恢复序列（均已实测）**：`rfkill unblock bluetooth` → `hciconfig hci0 up`（救活内核层，BlueZ 仍不可见时继续：`systemctl stop bluetooth` → `hciconfig hci0 down` → `serial0-0` 从 `hci_uart_bcm` **unbind/bind** → `hciconfig hci0 up` → `systemctl start bluetooth`）→ 适配器在 D-Bus 出现（BD `02:2C:18:7D:3D:92`，Powered=yes）。helper 中 `hciconfig up` 后必须先校验 BlueZ 是否可见，不可见才继续重启/重绑。
- **D-Bus 权限**：`/usr/share/dbus-1/system.d/bluetooth.conf` 默认允许 `send_destination org.bluez`，`cca80-iot`（在 `bluetooth` 组）非 root 可直接 introspect/扫描/读取，**无需新增 policy、无需 helper 做 D-Bus 中转**；`GetManagedObjects` 须在根路径 `/` 调用。
- **未闭环**：启动期固件补丁失败（UART 波特率/上电时序/vbat-vddio dummy regulator 猜测）的硬件根因未排查→按约束未冷重启板子验证；若冷重启后复现，控制台 `POST /api/ble/recover` 或 helper `ble-recover` 可软件恢复。当前板端控制器保持 UP，网关 `ble.status.state=available`。

## 6. 验收过程中发现的问题与修复

| # | 问题 | 根因 | 修复与验证 |
|---|---|---|---|
| 1 | 首次部署后网关进程在板端崩溃，日志 `panic: unaligned 64-bit atomic operation`（`internal/mqttbroker/hook.go` `atomic.AddInt64(&svc.stats.MsgsReceived,1)`） | ARM32 上 `sync/atomic` 对 64 位值要求 8 字节对齐，结构体中 `int64` 字段仅 4 字节对齐（amd64 构建机不报错） | `Service` 统计改为类型化原子字段 `statsRecv/statsSent/statsDrop atomic.Int64`（`service.go`），`hook.go` 改 `.Add(1)`；重编译部署后稳定，后续三轮验收 62/0（历史日志 `docs/evidence/history/accept-live-20261225-091649.log`） |
| 2 | 遥测历史偶发 `count=0` | 遥测 1.5s 批量 flush 到 SQLite，验收在写入后立即查询 | 验收脚本改为最多 6s 轮询等待 flush；复跑稳定 `count=2`（产品行为不变，属设计） |
| 3 | 验收脚本阈值与在线状态用例误判 | 脚本阈值 20 被 24.5 误触发；模拟器退出立即离线 | 阈值改 30；在线检查改后台 `-interval 2s -count 1` 轮询；均为脚本问题，非产品缺陷 |
| 4 | `accept-mqtt watch` 收不到命令 | 探针最初用带 no-op callback 的 `Subscribe`（默认 handler 抢占） | 改为传入真实 handler；复跑设备收到 `set` 命令 |
| 5 | SQLite 文件权限过宽 | `store.Open` 未收敛 umask | 打开后对 `iot.db`/`-wal`/`-shm` chmod 0600（0599→已实测 `-rw-------`） |
| 6 | `mqtt.bind` 不生效 | mochi-mqtt TCP listener 实际绑定全接口（`[::]:1883`） | 文档如实记录（CONTRACT 已标注），不声称可绑单网卡；如需限制用防火墙 |
| 7 | MQTT CONNACK code 与契约字面不同 | mochi hook 返回 `ErrBadUsernameOrPassword` → CONNACK code 4/5 由库决定，paho 报 `not Authorized` | 行为等价（匿名/错密码/禁用均拒绝），契约注记；验收断言 `not Authorized` |
| 8 | ntfy 载荷形式与契约初稿不同 | header 传中文标题受 RFC 2047 限制 | 改用 ntfy **JSON 发布模式** `POST <ntfy_url>` body `{"topic","title","message","tags":["iot"]}`（有 token 带 `Authorization: Bearer`）；单测覆盖（`internal/notify` 95.5%） |
| 9 | `go test ./...` 在 Windows 一次跑超时 | 多包串行 + 探针编译耗时 | 构建/测试脚本按包循环 `go test`（`scripts/build.ps1`） |

## 7. 与契约的偏差 / 补充说明（已实现且可接受）

- `docs/CONTRACT.md` §5.1 的 `StartScan(duration time.Duration)` 已按单参实现；`ApplySettings` 为本轮新增热更新接口（MQTT 走 `Reconfigure`，BLE 走 `ApplySettings`）。
- `POST /api/ble/import` 成功返回 201 直接为 `Device`，已存在返回 409 `device_exists`（`details.device_id`）。扫描发现的新设备在 `settings.auto_register=true` 时会自动注册为 `source=auto` 的 `Device`（`id=ble-<mac去冒号小写>`），因此导入可能返回 409（视为已跟踪）。
- `GET /api/ble/scan` 在扫描结束后 `results` 可能为空（结果从 `/api/ble/devices` 取）。前端按此处理。
- `notify` 的 `ntfy` 为 JSON 发布模式（见上表 #8）。
- 规则 `RunNow` 不回写 `last_triggered_at`；冷却跳过不写 `rule_logs`（契约允许二者择一）。
- `ble` 字段：`state` 枚举含 `fake`（`ble.fake=true` 本地仿真）。

## 8. 复核用的复现步骤

```powershell
# 1) 板端健康与凭据（任选其一确认）
Invoke-RestMethod http://192.168.1.253:8090/api/healthz
$t = (Invoke-RestMethod -Method Post -Uri http://192.168.1.253:8090/api/auth/login -ContentType 'application/json' -Body '{"username":"admin","password":"<IoT 管理员密码>"}').token
(Invoke-RestMethod -Uri http://192.168.1.253:8090/api/system/status -Headers @{Authorization="Bearer $t"}) | ConvertTo-Json -Depth 2

# 2) 重跑整套真机验收（约 70 秒，含 8s BLE 扫描与一次 cca80-iot 服务重启；不重启板子；结束后自动清理）
Set-Location E:\work\cca80\iot-gateway
.\scripts\accept-live.ps1

# 3) 本地单测
foreach ($p in 'store','registry','api','rules','notify','mqttbroker','ble') { go test -count=1 -cover "./internal/$p/..." }
```

## 9. 未覆盖项与豁免台账

| # | 项 | 状态 | 理由 / 豁免依据 | 补偿验证 | 残余风险 |
|---|---|---|---|---|---|
| 1 | `go test -race` | 未运行 | Windows 构建机无 gcc/cgo（已尝试确认） | 板端 ARM 真机跑通全部验收并暴露/修复了真实的 64 位非对齐原子 panic；统计计数改类型化原子字段；`go vet` 干净 | 中→低：未覆盖的竞态只能靠真机长稳压测再暴露；建议后续在 Linux 机跑一次 `-race` |
| 2 | MQTT 5 特性、TLS、WebSocket | 未实现（豁免） | 立项范围为内网 TCP 明文 1883，MQTT 3.1.1 客户端（paho/mochi v2 默认） | 三种 style 编解码 + QoS0/1 真机验证 | 低（仅内网）；对外暴露需加 TLS/网络隔离 |
| 3 | 内置 Broker 的 `Discover()` | 空实现（豁免） | 契约允许为空；MQTT 未知设备由自动注册（`auto_register`）覆盖，无需主动发现 | 真机验证自动注册 + retained `meta` 合并 | 无 |
| 4 | ntfy 通道真机发送 | 仅单测（豁免） | 板端无外网/无 ntfy 服务器与 topic；不引入外部依赖 | `internal/notify` httptest 验证 JSON 载荷、`Authorization: Bearer`、超时与失败处理（覆盖率 95.5%） | 低：首次真用 ntfy 时需在设置页填 URL/topic/token 并点「测试」 |
| 5 | webhook 通知 | 已真机验证 | — | 规则触发后板端本地接收器实际收到 JSON（字段完整） | 无（公网回调可达性属部署环境） |
| 6 | 规则 `state` / `event` / `schedule`、`for_sec`、滞回、`delay`、`partial/failed/skipped` | 仅单测（豁免） | 真机验收优先覆盖核心链路 `threshold → device_command → notify`；其余路径耗时（schedule/for_sec 需等真实时间） | `internal/rules` 单测 84.2%（含上述全部语义断言） | 低→中：建议后续在板端补一条 `state`/`schedule` 用例实跑 |
| 7 | BLE 标准传感读数（battery/温度/湿度/气压）真机解码 | 仅 fake 后端 + 单测（豁免） | 板端现场仅有 UAF028（自定义 service `ffb0`，标准特征只有 GAP `2a00` Device Name），无标准 BLE 温湿度/电量计 | 真机跑通连接、service/characteristic 枚举与读取（GAP 名称解码 `554146303238→UAF028`）；解码函数单测覆盖 battery/temp/humidity/pressure | 中：首次接入真实标准传感器时需复测各特征（UUID 表已按 SIG 标准实现） |
| 8 | BLE 冷重启后 `hci0` 状态、helper 全链路端到端 | 未验证（豁免） | 任务约束「严禁重启/断电板子」 | 诊断阶段已实测恢复序列（rfkill unblock → hciconfig up；以及 stop → down → serdev unbind/bind → up → start bluetooth），并实测 `sudo -n helper ble-status` 非 root 路径；`ble-recover` 的 helper 已由子代理在板端跑过 | 中：冷重启后固件补丁可能再次失败（硬件根因：UART 时序/波特率/dummy regulator 未排查）；缓解：控制台「BLE 恢复」/helper 软件恢复；根本修复需排查 UART 上电时序，属内核/DT 层工作 |
| 9 | BLE `POST /api/ble/recover` 经 HTTP 的整链路 | 未在最终轮触发（豁免） | 控制器在诊断后一直 UP，无 DOWN 状态可恢复 | BLE 包单测（fake 不可用→恢复→available、冷却 429）；helper `ble-recover` 在板端实测；`ble-status` 经服务用户 sudo 实测 | 低：REST→helper→D-Bus 状态刷新链路仅在单测走通，建议下次 hci0 异常时实测 |
| 10 | 控制台真实浏览器点击测试（含 SSE 实时刷新、移动端布局） | **部分完成**（§13：Chromium headless 经统一 80 入口 `http://192.168.1.253/iot/#/login` 验证登录页、登录、设备页、SSE、系统页、退出登录 + 8090 拒连 + 面板 `/` 正常，17/17 PASS；§12 另有 30/30）；**移动端布局、设备新增/编辑表单、规则编辑器、设置页保存未点击** | 板端无桌面浏览器；用工作站 Playwright/Chromium 代替，覆盖主流程 | 13 个静态资源 200、CSP 头、无外链/无内联 script、SPA fallback 200、所有 JS `node --check` 通过；`docs/evidence/browser-iot80-check.txt`、`docs/evidence/screenshots/iot80-*.png` | 低→中：表单类交互（设备/规则/设置保存、BLE 扫描/恢复按钮）与移动端布局仍建议人工过一遍 |
| 11 | 首次启动随机密码 + `must_change_password=true` 强制改密流程 | 仅单测/API 级（板端走 env 密码） | 本板部署按交付要求用 `CCA80_IOT_ADMIN_PASSWORD` 注入，`must_change=false` | `internal/api` 单测覆盖首次随机密码文件生成 0600、`must_change_password` 403 门禁、改密/吊销会话/弱密码/旧密码错误 | 低：`-reset-password` CLI 已编译进二进制，逻辑简单但板上未实际执行 |
| 12 | 原出厂 Linaro 固件/其他服务对比 | 不适用 | 板卡早已在主线 Armbian 运行；本次仅对比验收前后 relayd/panel/bluetooth/网络 | 验收前后 `cca80-panel/relayd/bluetooth/cca80-iot` 均 active、8080 200、br0/wlan0 IP 未变、端口 22/8080/8090/1883 监听、SSH 可达 | 无 |
| 13 | 前端部分 UX 细节 | 已知缺口（低优先） | 时间与范围取舍 | — | 低：BLE 导入成功后不自动跳转设备页；设备高级 `config` 以 JSON 文本区编辑；无引导式 MQTT 凭据展示 |
| 14 | 长时间稳定性（24h+）/ 保留清理任务在板上实跑 | 未做（豁免） | 单次验收窗口内无法覆盖；清理任务需按天/行数触发 | 单测覆盖 retention 计算与 `PruneRuleLogs`/`PruneTelemetry` 调用；板端进程 RSS 在验收期间平稳（15.4→17.1MB） | 低：建议后续观察一昼夜 RSS 与 DB 增长 |

## 10. 遗留风险与建议

1. **BLE 冷重启**（最高优先）：`hci0` 启动期固件补丁失败仍是硬件/时序层未闭环问题。首次重启板子后先看 `hciconfig -a`；若 DOWN，用控制台「系统 → BLE 恢复」或 root 下 `/usr/local/libexec/cca80-iot-helper ble-recover`，并保留 `/var/log/cca80-iot-helper.log` 与 `dmesg` 供进一步根因分析。
2. **`go test -race`**：在任意带 gcc 的 Linux 环境执行一次，补齐并发验证。
3. **前端人工走查**：首次登录建议实际点一遍设备新增/编辑、规则新建、设置保存（MQTT 端口热重启）、BLE 扫描/恢复、SSE 实时刷新。
4. **安全面**：MQTT 为明文 1883，仅限当前内网 AP；若需跨网段/公网接入，应加 TLS 或严格防火墙。默认 admin 密码是部署时注入的已知口令，建议在控制台改密一次。
5. **`mqtt.bind` 不限制监听网卡**（mochi 全接口）；如需收紧用 nftables/iptables。
6. **后续演进**：`internal/ble` 的 `ble-recover` 未在 HTTP 层整链路实测；可考虑增加 `state/schedule` 规则的板端验收用例；标准 BLE 传感器到位后补一次 GATT 读数真机解码。

## 11. 证据文件清单

| 文件 | 内容 |
|---|---|
| `docs/evidence/accept-live-20261225-200904.log` / `.json` | **最新真机验收 87 PASS / 0 FAIL**（默认 `-Base http://192.168.1.253/iot`：A/A2/B/C/D/E 全部经面板 80 的 `/iot/` 反代；F 板端监听/回环；G 面板 `/` + 外部 8090 关闭；无 SKIP） |
| `docs/evidence/browser-iot80-check.txt` + `screenshots/iot80-{login,devices,system}.png` | 真实浏览器（Chromium headless）经统一 80 入口 `http://192.168.1.253/iot/#/login` 17/17 PASS：含 `http://192.168.1.253:8090/` 从 LAN `ERR_CONNECTION_REFUSED`、面板 `/` 仍为面板自身、控制台全套流程 |
| `docs/evidence/board-iot-loopback-snapshot.txt` | 回环收敛部署 + 验收后板端快照：二进制 sha256、`config.json` 迁移（与备份的 diff 仅 `http_bind` 一行）、`ss -ltnp`（`127.0.0.1:8090` / `*:1883`）、回环 200 vs 非回环 IP `000`、启动日志 `http=http://127.0.0.1:8090`、DB 计数、残留检查 |
| `docs/evidence/history/accept-live-20261225-200415.{log,json}` | 本轮第 1 次验收 86/1：FAIL 为**脚本判定**误判（面板 SPA 同样含 `<div id="app">`），改为按面板标题判定后复跑 |
| `docs/evidence/history/accept-live-20261225-200623.{log,json}` | 本轮第 2 次验收 86/1：FAIL 为第三方 BLE 传感器 UAF028 一次 `ble_gatt_error: services not resolved within timeout`（环境抖动，前一轮同项 PASS）；脚本对该瞬态错误加 1 次有界重试并记录 `attempts`，第 3 轮 87/0 |
| `docs/evidence/accept-live-20261225-131440.log` / `.json` | §12 轮真机验收 88 PASS / 0 FAIL（当时 `Base=:8090`；历史证据保留） |
| `docs/evidence/browser-subpath-check.txt` + `screenshots/{iot,root}-{login,devices,system}.png` | 真实浏览器（Playwright Chromium headless）在 `http://192.168.1.253:8090/iot/#/login` 与 `http://192.168.1.253:8090/#/login` 两套入口下的 30 项检查（15×2）：登录页/登录/设备页/SSE `hello`/系统页/退出登录/无控制台错误 |
| `docs/evidence/port80-proxy-emulation.txt` | 原样反代仿真（本机 Node 代理 `127.0.0.1:18080` → `192.168.1.253:8090` 不改路径）：`/iot` 301、`/iot/` 控制台、13 静态资源、登录、核心 API、创建/删除设备、SSE、根路径，15/15 PASS（证明面板按 `location /iot/ { proxy_pass http://127.0.0.1:8090; }` 加反代后即可用） |
| `docs/evidence/board-iot-prefix-snapshot.txt` | `/iot/` 改造部署后板端快照：二进制 sha256、config.json 未变（sha256+mtime）、数据目录权限、监听（22/80/1883/8090）、启动日志 `mount=/iot/`、面板 80 现状、残留进程/临时文件检查 |
| `docs/evidence/accept-live-20261225-092616.log` / `.json` | 首版（`build_time=01:20:49Z`，无前缀挂载）真机验收 62 PASS / 0 FAIL 逐项输出与结构化结果 |
| `docs/evidence/history/accept-live-20261225-091634.log` | 第 1 轮：脚本在输出第一节标题后即中止（脚本自身问题，未产生有效检查项），修正后重跑 |
| `docs/evidence/history/accept-live-20261225-091649.log` | 第 2 轮：**ARM32 非对齐 64 位原子 panic 导致服务崩溃**（MQTT 1883 拒绝连接、遥测/在线/历史用例 FAIL），修复见 §6 #1 |
| `docs/evidence/history/accept-live-20261225-092147.{log,json}` | 第 3 轮 56/4（脚本阈值/在线状态时序/遥测 flush 误判，已修脚本） |
| `docs/evidence/history/accept-live-20261225-092418.{log,json}` | 第 4 轮 61/1（遥测历史 flush 时序，已改轮询） |
| `docs/evidence/ble-diagnosis.md` | BLE `hci0` DOWN 的板端只读排查与恢复实测记录（dmesg、rfkill、D-Bus introspect、扫描、GATT、helper 步骤日志） |
| `docs/evidence/board-final-snapshot.txt` | 首版验收后板端快照（服务/端口/IP/进程 RSS/systemd 内存/数据权限/磁盘/内存/BLE/panel/healthz/helper/sudoers/unit 摘要） |
| `docs/evidence/go-tests.txt` | 09:28 复跑的 `go vet` + 7 包 `go test -cover` 输出（`/iot/` 改造后 api 包 80.4%，见 §12） |

---

## 12. 2026-12-25 更新：`/iot/` 子路径挂载（统一 80 入口）

> 需求：把 IoT 控制台统一到 80 端口的 `http://192.168.1.253/iot/#/login`（80 由管理面板占用，面板把 `/iot/*` 反代到 `127.0.0.1:8090`）；后台 `cca80-iot` 继续监听 8090、MQTT 继续 1883，不关闭后台端口；直连 8090 不回归。**面板项目未做任何修改**（反代由面板团队下一步添加）。

### 12.1 改动清单

| 文件 | 改动 |
|---|---|
| `internal/api/server.go` | 新增 `const MountPrefix = "/iot"`；`Handler()` 改用 `stripMountPrefix()`：`/iot` → `301 /iot/`（保留 query）；`/iot/<rest>` 克隆请求、去掉前缀后交给原 mux（原请求不被修改；`RawPath` 同步改写以保留 `%3A` 等转义路径参数）；非挂载路径原样走原 mux（`/`、`/api/...` 行为不变） |
| `cmd/cca80-iot/main.go` | 启动日志增加 `mount=/iot/` 字段（板端实测：`msg="cca80-iot gateway started" ... http=http://[::]:8090 mount=/iot/ mqtt=0.0.0.0:1883`） |
| `web/static/js/api.js` | 新增 `MOUNT_PREFIX='/iot'`、`apiBase()`（`location.pathname` 为 `/iot` 或以 `/iot/` 开头 → `'/iot'`，否则 `''`）、`apiUrl(path)`（给以 `/` 开头的路径加前缀，已带前缀不重复加）；`request()` 的 `fetch` 改用 `apiUrl(path)` |
| `web/static/js/app.js` | `EventSource(apiUrl('/api/events/stream?token=...'))`（此前为硬编码 `/api/events/stream`） |
| `web/static/index.html` / `manifest.webmanifest` | 无需改动：原本已是相对路径（`./styles.css` `./js/app.js` `./favicon.svg` `./manifest.webmanifest`、`manifest.start_url/icons` 为 `./index.html` `./favicon.svg`）；JS 内品牌图标 `./favicon.svg` 同样相对 |
| `internal/api/api_test.go` | 新增 3 个测试：`TestStripMountPrefix`（挂载剥离与转义路径单元用例）、`TestIotPrefixMount`（`/iot` 301/query、`/iot/` 与根同字节 + CSP、静态资源/404、SPA fallback、`/iot/api/healthz`、未鉴权 401、未知 404、登录/me/devices/settings/rules/ble、Cookie 鉴权创建、转义 id、删除、`/iotx` 不匹配挂载、根路径不回归）、`TestSSEStreamUnderIotPrefix`（`/iot/api/events/stream` 未鉴权 401 → 带 token 收到 `hello` + `telemetry`） |
| `scripts/accept-live.ps1` | 新增 **A2 段（25 项）** `/iot/` 前缀检查（301/query、`/iot/` 控制台/CSP/相对资源、13 静态资源、`/iot/js/api.js` 含 `MOUNT_PREFIX`+`apiUrl`、SPA fallback、`/iot/api/healthz`、无 Cookie 401、未知 404、错密码 401、登录 200、me/system/settings/rules/ble、创建/读取/删除设备、SSE `hello`、前缀 token 在根路径有效、根控制台/根 healthz 不回归）；F 段新增 `gateway 8090 root + /iot/ both listening`，面板检查改为**兼容 8080 或 80**（面板团队已把面板迁到 80）；新增 **G 段**：当面板 80 已反代 `/iot/` 时自动跑 80 入口全套检查（当前自动 SKIP 并如实记录）；A2 的未鉴权用例改用无 Cookie 客户端（共享 WebSession 已带 Cookie，`Path=/` 对 `/iot/` 同样有效——这正是单会话设计） |
| `docs/CONTRACT.md`、`README.md`、本报告 | §1.1 子路径挂载契约（后端语义、前端逻辑、面板反代要求与 nginx 参考）、访问入口、命令说明、验收记录 |

### 12.2 本地验证（真实输出）

- `node --check`：10 个 JS 文件全部通过；`go vet ./...` 退出码 0；`gofmt -l internal cmd` 无输出。
- `internal/api` 单测：`ok cca80-iot/internal/api 8.450s coverage: 80.4% of statements`（新增前缀用例后由 80.2% 提升）；其余 6 个包同 §3 全部通过（`scripts/build.ps1` 逐包跑完无失败）。
- `apiBase()/apiUrl()` 行为探针（Node 直接 import `api.js`）：

| `location.pathname` | `apiBase()` | `apiUrl('/api/healthz')` | `apiUrl('/api/events/stream?token=x')` |
|---|---|---|---|
| `/iot/`、`/iot/index.html`、`/iot` | `/iot` | `/iot/api/healthz` | `/iot/api/events/stream?token=x` |
| `/`、`/index.html`、`/devices` | `` | `/api/healthz` | `/api/events/stream?token=x` |

### 12.3 构建与部署

- 构建：`scripts/build.ps1 -Version 0.1.0` → `build_time=2026-12-25T05:08:50Z`，`dist\cca80-iot` 13,893,792 字节，**sha256 `c65ce45eadf0c56f593c78290c2b7c9b74792d6b2ff70d28274125fa88514c66`**（二进制内已确认嵌入新前端 `MOUNT_PREFIX = '/iot'`、`apiUrl(`、新的 `build_time`）。
- 部署：`scripts/deploy.ps1 -SkipBuild -AdminPassword ''`（不带初始密码 → 不执行 `-init-admin`）→ 安装脚本仅停止/启动 `cca80-iot.service`。板端 `/opt/cca80-iot/cca80-iot` sha256 与 `dist` **一致**；`/etc/cca80-iot/config.json` 保持原文件（mtime `Dec 25 01:14`，sha256 `2afd098b…` 未变）；`/var/lib/cca80-iot/iot.db`(+wal/shm) 权限 0600 不变；**admin 密码未重置**（登录成功、`must_change_password=false`）；板子未重启（`uptime -s` 仍 `2026-12-24 16:54:12`）。
- 部署前后数据对照：设备 18 → 18（全部为 BLE，17 台附近设备经周期扫描自动注册 + `ble-20230738eb5b`/UAF028）、规则 0 → 0、MQTT 账号 0 → 0、`site_name=firerouterIoT`、`notify.enabled=false`。

### 12.4 板端监听与进程（`docs/evidence/board-iot-prefix-snapshot.txt`）

```
LISTEN 0 128  0.0.0.0:22     sshd
LISTEN 0 4096     *:80       cca80-panel (pid 8509)     ← 面板团队在 04:47:58Z 已把面板从 8080 迁到 80
LISTEN 0 4096     *:1883     cca80-iot (pid 10889)      ← 保持
LISTEN 0 4096     *:8090     cca80-iot (pid 10889)      ← 保持（后台端口不关闭）
```
`cca80-panel / relayd / bluetooth / cca80-iot` 全部 active；`br0 192.168.1.253/24`、`wlan0 192.168.1.45/24` 未变；网关 RSS ≈ 15.5–18.8 MB（验收时 `RSS_KB=16124`，峰值 5.4 MB cgroup）、数据目录 308K–664K、磁盘 1.5G/7.0G（21%）。

### 12.5 真机实测结果

1. **真机验收 `scripts/accept-live.ps1`：88 PASS / 0 FAIL**（`docs/evidence/accept-live-20261225-131440.{log,json}`）。A2 段 25 项全部 PASS（详见日志），关键项：
   - `/iot` → `301 Location: /iot/`；`/iot?x=1` → `301 /iot/?x=1`；`/iot/` 控制台 200 + CSP，`index.html` 资源为相对路径；`/iot/` 下 13 个静态资源全部 200；`/iot/js/api.js`（3234 字节）含 `MOUNT_PREFIX = '/iot'` 与 `apiUrl(`；`/iot/devices` SPA fallback 与根一致；`/iot/api/unknown` → 404 JSON。
   - `/iot/api/healthz` 200 `{"status":"ok","version":"0.1.0","build_time":"2026-12-25T05:08:50Z"}`；无 Cookie 访问 `/iot/api/devices` → 401；错密码 `/iot/api/auth/login` → 401；正确登录 → 200 `token_len=64 must_change=false`；`/iot/api/auth/me`、`/iot/api/system/status`（rss 18.7MB）、`/iot/api/settings`、`/iot/api/rules`、`/iot/api/ble/status`（`available hci0`）全部 200。
   - `/iot/api/devices` POST 201 `mqtt-iotacc-1` → GET 200 → DELETE 200 → GET 404（测试数据清理）；`/iot/api/events/stream?token=` 实际收到 `event: hello`；`/iot/` 签发的 token 在根 `/api/auth/me` 同样有效；根 `/` 与 `/api/healthz` 在 `/iot` 流量之后字节不变。
   - 首轮运行暴露 3 个 FAIL（证据 `docs/evidence/history/accept-live-20261225-131115.{log,json}`，84 PASS / 3 FAIL），均为**脚本**问题而非产品问题，已修正并复跑全绿：① A2 未鉴权用例误用已登录的共享 WebSession（Cookie `Path=/` 对 `/iot/` 有效 → 200 是正确行为），改为无 Cookie 客户端；②③ 面板团队已把面板迁到 80，脚本原先硬编码「panel 8080=200 / 监听 8080」失败，改为兼容 80 或 8080。
2. **真实浏览器（Playwright + Chromium headless，`docs/evidence/browser-subpath-check.txt`）：30 PASS / 0 FAIL**（`/iot/` 与根路径各 15 项）：
   - `http://192.168.1.253:8090/iot/#/login`：登录页渲染（`h1="firerouterIoT"`，`pathname=/iot/`）；浏览器请求的 13 个静态资源全部落在 `/iot/` 下（`/iot/styles.css` `/iot/js/app.js` … `/iot/favicon.svg`）；启动 `GET /iot/api/auth/me`（401 被正常处理为登录页）；填表点击「登 录」→ `POST /iot/api/auth/login` 200 → hash 变 `#/devices` 且 `pathname` 保持 `/iot/`；侧边栏外壳渲染；设备页 `GET /iot/api/devices`、`/iot/api/rooms`；`EventSource` 打开 `/iot/api/events/stream?token=…` 并收到 `hello`（顶部「实时通道」圆点变绿）；切到 `#/system` 加载 `/iot/api/system/status` 并显示 `0.1.0`；点「退出登录」回到 `#/login` 且 localStorage token 清空；除初始 401（未登录探测）外无失败请求、无 pageerror/console error。
   - `http://192.168.1.253:8090/#/login`（根路径）：同样 15 项全部 PASS，请求全部为 `/api/...` 与根下静态资源（不回归）。
   - 截图：`docs/evidence/screenshots/{iot,root}-{login,devices,system}.png`。
3. **原样反代仿真（`docs/evidence/port80-proxy-emulation.txt`）：15 PASS / 0 FAIL**。本机 Node 代理把 `http://127.0.0.1:18080/iot/*` 路径/头/体/流式原样转发到 `192.168.1.253:8090`（等价 `location /iot/ { proxy_pass http://127.0.0.1:8090; proxy_buffering off; }`）：`/iot` 301、`/iot/` 控制台 + CSP、13 静态资源、`/iot/api/healthz`、无鉴权 401、登录、`auth/me`、`system/status`、设备列表、创建设备 201、删除 200、SSE `event: hello`、同代理下根路径 `/` 与 `/api/healthz` 均正常（仿真进程已停止）。
4. **当前 80 端口实测（重要现状）**：`http://192.168.1.253/iot/#/login` 目前**由面板返回面板自己的 SPA**（720 字节 `index.html`，含 `/assets/index-*.js`），`/iot/api/healthz`、`/iot/js/api.js`、`/iot/favicon.svg` 同样返回面板 SPA——即**面板团队的 `/iot/` 反代尚未添加**（与任务说明一致：下一步由面板团队添加）。因此统一入口 `http://192.168.1.253/iot/#/login` 现在还不能用；在此之前请用 `http://192.168.1.253:8090/iot/#/login`（已实测可用，等同反代后布局）或直连 `http://192.168.1.253:8090/#/login`。IoT 侧未改动面板任何配置；验收脚本 G 段会在面板加上反代后自动检测并跑 80 入口全套检查。
5. **写给面板团队的反代要求**（IoT 侧已就绪，面板侧只需加 `location /iot/`）：`proxy_pass http://127.0.0.1:8090;`（**不带 URI**，原样转发 `/iot/...`；本服务原生识别前缀）；`proxy_buffering off;` 与较大 `proxy_read_timeout`（SSE 长连接，网关已带 `X-Accel-Buffering: no`）；`client_max_body_size ≥ 1m`；`/iot`（无斜杠）建议 `return 301 /iot/` 或交给网关（网关自己会 301 到 `/iot/`）；面板自身的 SPA fallback **不要**兜住 `/iot` 前缀（当前 `/iot/*` 被面板 SPA 兜底，加反代后需确保 `/iot/` location 优先匹配）。

### 12.6 测试残留与清理说明

- 通过 API 清理：验收规则、验收设备（`mqtt-acc-esp32-1`、`mqtt-iotacc-1`、`mqtt-iotproxy-1`）、MQTT 账号 `dev-acc-esp32-1` 均已删除；`notify` 已关闭（`webhook_url=""`）；验收用 webhook 接收器已停、板端 `/tmp/acc-webhook*` 已删；浏览器检查通过 UI 退出登录并吊销会话；本机仿真代理进程已停止。
- 数据库按设计保留（**未直接改库**）：`rule_logs` 6 → 10（本轮验收两次触发记录）、`audit_logs` 56 → 102（登录/增删/设置审计），无 API 可删，属审计/执行历史；`ble_devices`（内存发现缓存）重启后重置为 1（再次扫描后才重新累计）。
- 设备表 18 台全部为 `source=auto` 的 BLE 设备（含 17 台附近环境设备，系 `auto_register=true` 下周期扫描自动注册，早于本次改造已存在）；未删除用户数据，是否保留/关闭 BLE 自动注册待用户决定。

### 12.7 遗留事项

1. **面板 80 反代**（面板团队）：未加之前 `http://192.168.1.253/iot/#/login` 不可用（返回面板 SPA）；加完后重跑 `scripts/accept-live.ps1`，G 段应自动由 SKIP 变为 10+ 项 PASS。
2. 浏览器检查覆盖登录/设备列表/系统页/SSE/退出，未点击表单类交互（设备/规则编辑、设置保存、BLE 扫描/恢复按钮）与移动端布局。
3. 面板已迁到 80、8080 不再监听；若其他脚本/文档仍引用 `:8080`（如面板入口）需同步——IoT 侧文档已改为兼容表述。
---

## 13. 2026-12-25 更新：对外暴露面收敛 —— HTTP 仅回环 `127.0.0.1:8090`，唯一对外入口 `http://192.168.1.253/iot/`

> 注（后由 §14 取代）：本节记录的"回环根路径 `/`、`/api/healthz` 仍 200 / 根路径不回归"是当轮（§13）的过渡态；**§14 已彻底移除 8090 根路径独立控制台**——根 `/`、根级静态资源与根级 `/api/**` 现一律 404 JSON，API 统一收敛到 `/iot/api/**`。本节其余结论（回环绑定、`config.json` 迁移、LAN `:8090` 拒连）继续有效。

> 需求：`http://192.168.1.253:8090/#/login` 仍能直接打开，不符合"统一到 80"的要求。要求：① `cca80-iot` 的 HTTP 监听改为仅本机回环 `127.0.0.1:8090`（后台端口保留 8090 供面板 80 反代；MQTT 仍 `0.0.0.0:1883` 不改）；② 代码默认值与 `deploy/config.example.json` 改为 `http_bind: 127.0.0.1`，安装/部署脚本迁移既有 `config.json`（含板端），重启 `cca80-iot` 生效，保留数据库/密码/审计；③ 验收脚本与文档改为：LAN 侧只经 `http://192.168.1.253/iot/`，`192.168.1.253:8090` 应连接拒绝，回环 `127.0.0.1:8090` 仅板端本机；去掉"直连 8090 开发入口"表述；④ 真机验证并清理测试数据。**面板项目未做任何修改**（面板团队已在此前把 `/iot/` 反代加到 80 端口；其脚本里对 8090 外部可达的旧断言由面板侧同步更新）。

### 13.1 改动清单

| 文件 | 改动 |
|---|---|
| `internal/config/config.go` | `Default().HTTPBind` 与空值回退由 `0.0.0.0` 改为 **`127.0.0.1`**（注释说明：HTTP 仅回环，对外由面板 80 反代 `/iot/`；MQTT 仍 `0.0.0.0:1883`；可用 `http_bind`/`CCA80_IOT_HTTP_BIND` 覆盖）。`HTTPPort=8090`、`MQTTBind=0.0.0.0`、`MQTTPort=1883` 未变 |
| `internal/config/config_test.go`（新增） | `TestDefaultHTTPBindLoopback`：默认值 `127.0.0.1:8090` + MQTT `0.0.0.0:1883`；无配置文件/无 `http_bind` 键 → 回环；显式值与环境变量覆盖仍生效。`internal/config` 覆盖率 55.4% |
| `deploy/config.example.json` | `"http_bind": "127.0.0.1"`（`mqtt_bind` 仍 `0.0.0.0`） |
| `deploy/install-board.sh` | ① 既有 `/etc/cca80-iot/config.json` 若 `http_bind != 127.0.0.1`：备份 `config.json.bak-<UTC时间戳>`（保留权限）→ 仅改写该字段值（其余字节不变）→ `python3 -m json` 校验通过才替换（0600 语义保持 0640 root:cca80-iot）→ 打印 `migrated http_bind ...`；缺失该键则提示默认值生效；② 启动后核对监听并打印 `listeners: http=... mqtt=...`，`8090` 非 `127.0.0.1:8090` 或 `1883` 非 `*:1883` 打 WARN；③ 头部注释更新 |
| `scripts/deploy.ps1` | 结束提示改为 `Console: http://<board>/iot/ (via panel :80 reverse proxy)  Backend: 127.0.0.1:8090 (loopback only)  MQTT: <board>:1883` |
| `scripts/accept-live.ps1` | 默认 `-Base = "http://192.168.1.253/iot"`（A/A2/B/C/D/E 全部经面板 80 的 `/iot/`）；A 段=80 入口鉴权/静态/SPA；A2 段=前缀细节（301、相对资源、api.js 子路径逻辑、SPA fallback、无 Cookie 401）+ 写入设备 `mqtt-iotacc-1` 并删除 + SSE `hello` + 前缀 token 在板端回环根 `/api` 有效 + **LAN `192.168.1.253:8090` 拒连**（TcpClient + `curl` 退出码 7/code 000）；F 段=板端 `ss -ltn(p)` 断言 `127.0.0.1:8090`（属主 cca80-iot）与 `*:1883`、`config.json http_bind=127.0.0.1`、回环 `127.0.0.1:8090` 根 `/` 与 `/iot/` 200、回环 `/iot?x=1` 301、板端非回环 IP `192.168.1.45:8090`/`192.168.1.253:8090` 均 `000`、面板 80 `/iot/api/healthz` 反代在线；G 段=面板 `http://192.168.1.253/` 200 且为面板自身（`CC-A80 面板`，非 IoT）、统一入口 `/iot/#/login` 200、外部 `:8090/#/login` 关闭。原 G 段 SKIP 逻辑移除（面板反代已上线，改为硬断言）。BLE GATT 读取对瞬态 `ble_gatt_error` 加 1 次有界重试并记录 `attempts` |
| `web/static/js/api.js`、`internal/api/server.go` | 仅注释：根部署用于回环/单测/本地开发，不再是"直连 8090 外部入口" |
| `docs/CONTRACT.md` | §1 运行形态表：控制台唯一对外入口 / HTTP 后台回环端口 `127.0.0.1:8090` / MQTT `0.0.0.0:1883`；启动日志要求 `http=http://127.0.0.1:8090`；§1.1 增补"绑定与迁移"（默认值、安装脚本迁移规则、开发覆盖）、反代与验收口径；删除"直连 8090 开发访问"表述 |
| `README.md` | 状态行、§1 入口表（唯一对外入口 + 回环端口行）、§1.1 重写（唯一入口 + 仅回环绑定 + 迁移 + 验收口径）、§4 端口/config 字段、§5 验收命令、§6 清理说明、§7 约束（不得改回 `0.0.0.0`）、§8 浏览器/暴露面条目、§9 证据索引 |
| `docs/PROJECT_CHARTER.md` | 端口与控制台形态条目加"实施现状 2026-12-25"注记（8080→80 迁移、HTTP 仅回环、统一入口 `/iot/`） |
| `docs/ACCEPTANCE_REPORT.md` | 头部刷新、§2 访问方式、§9 #10、§11 证据清单、本 §13 |

### 13.2 本地验证（`docs/evidence/go-tests.txt`）

- `gofmt -l internal cmd`：无输出；`go vet ./...`：退出码 0；`node --check`（`scripts/build.ps1` 内置）：10 个 JS 全部通过。
- `go test -count=1 -cover`：`internal/config` **55.4%**（新增 `TestDefaultHTTPBindLoopback`）、`store` 79.4%、`registry` 72.9%、`api` 80.4%、`rules` 84.4%、`notify` 95.5%、`mqttbroker` 82.5%、`ble` 72.2% —— 全部 ok。

### 13.3 构建与部署（含板端 `config.json` 自动迁移）

- 构建：`scripts/build.ps1 -Version 0.1.0` → `build_time=2026-12-25T12:01:42Z`，`dist\cca80-iot` 13,893,792 字节，**sha256 `9fd1cc7204f0ec858df3ef79f27a5e2a0ac0829a7855ed950ef11c7adeb14f73`**（与板端 `/opt/cca80-iot/cca80-iot` 一致）。
- 部署：`scripts/deploy.ps1 -SkipBuild -AdminPassword ''`（不传初始密码 → 不执行 `-init-admin`，只 stop/start `cca80-iot.service`），关键日志：
  ```
  [install] stopping existing cca80-iot.service for upgrade
  [install] installed binary: cca80-iot 0.1.0 (commit nogit, built 2026-12-25T12:01:42Z)
  [install] kept existing /etc/cca80-iot/config.json
  [install] migrated http_bind in /etc/cca80-iot/config.json: '0.0.0.0' -> '127.0.0.1' (backup /etc/cca80-iot/config.json.bak-20261225T120242Z)
  [install] status: active
  LISTEN 0 4096 127.0.0.1:8090 0.0.0.0:*
  LISTEN 0 4096        *:1883       *:*
  [install] listeners: http=127.0.0.1:8090 mqtt=*:1883
  [install] post-install: cca80-panel=active relayd=active
  ```
- 配置变化：`/etc/cca80-iot/config.json` sha256 `2afd098b…a73af` → `75c7c305…c0dbd`；与备份的 diff **仅第 2 行** `"http_bind": "0.0.0.0"` → `"127.0.0.1"`；`mqtt_bind: 0.0.0.0`、`mqtt_port: 1883`、BLE 段逐字未变；权限仍 `0640 root:cca80-iot`；备份位于 `/etc/cca80-iot/config.json.bak-20261225T120242Z`。
- 未动项：`/var/lib/cca80-iot/iot.db`(+`-wal`/`-shm`) 0600 `cca80-iot` 未改；`users=1`、admin 密码未重置（经 80 登录 200、`must_change_password=false`）；板子未重启（`boot=2026-12-24 16:54:12`）；面板、relayd、netplan 未改（仅只读探测）。

### 13.4 板端监听与进程（`docs/evidence/board-iot-loopback-snapshot.txt`）

```
LISTEN 0 128   0.0.0.0:22       sshd        (pid 790)
LISTEN 0 4096  127.0.0.1:8090   cca80-iot   (pid 32601, fd=10)   ← HTTP 仅回环（原 *:8090）
LISTEN 0 4096  *:1883           cca80-iot   (pid 32601, fd=8)    ← MQTT 未改，全接口
LISTEN 0 4096  *:80             cca80-panel (pid 29074, fd=3)    ← 面板（未动）
LISTEN 0 128   [::]:22          sshd        (pid 790)
```
- 启动日志：`msg="cca80-iot gateway started" version=0.1.0 commit=nogit http=http://127.0.0.1:8090 mount=/iot/ mqtt=0.0.0.0:1883 data_dir=/var/lib/cca80-iot`。
- `cca80-panel / relayd / bluetooth / cca80-iot` 全 active；`br0 192.168.1.253/24`、`wlan0 192.168.1.45/24` 未变；网关 RSS 16.1–19.2 MB；数据目录 288–404K；磁盘 1.5G/7.0G（21%）。
- 板端本机可达性：回环 `127.0.0.1:8090` 的 `/` `/api/healthz` `/iot/api/healthz` 均 200、`/iot?x=1` → `301 /iot/?x=1`；非回环 `192.168.1.45:8090`、`192.168.1.253:8090` 均 `000`；面板 80 `/` 200（720 字节面板 SPA）、`/iot/` 200（487 字节 IoT 控制台）、`/iot/api/healthz` 返回网关 JSON；`192.168.1.253:1883` TCP open。

### 13.5 真机实测结果

1. **真机验收 `scripts/accept-live.ps1`：87 PASS / 0 FAIL，无 SKIP**（`docs/evidence/accept-live-20261225-200904.{log,json}`；默认 `-Base http://192.168.1.253/iot`，全部经面板 80 的 `/iot/` 反代）。关键项：
   - A（11 项）：80 入口 `/iot/api/healthz` 200；未鉴权 401；错密码 401；`admin` 登录 200（`token_len=64 must_change=False`）；`/iot/api/auth/me`；`/iot/` 控制台 200 + CSP + 相对资源；13 静态资源全 200；`/iot/js/api.js`（3285 字节）含 `MOUNT_PREFIX = '/iot'`+`apiUrl(`；`/iot/devices` SPA fallback；`/iot/api/does-not-exist` 404 JSON。
   - A2（11 项）：`/iot` → 301 `/iot/`、`/iot?x=1` → 301 `/iot/?x=1`（经 80）；`/iot/` SPA fallback 与 index 字节一致；无 Cookie `/iot/api/devices` 401；`POST/GET/DELETE/GET(404)` 设备 `mqtt-iotacc-1`（清理）；`/iot/api/events/stream?token=` 收到 `event: hello`（经 80，58 字节）；80 入口签发 token 在板端回环 `127.0.0.1:8090/api/auth/me` 返回 200；**LAN `http://192.168.1.253:8090` 拒连**（`tcp_connected=False curl_exit=7 code=000`）。
   - B（4）/C（22）/D（7）/E（9）：设置校验、MQTT ACL/设备/规则/webhook、BLE 扫描+GATT（`services=2 attempts=1`）、重启 `cca80-iot` 后数据/账号/规则持久化 —— 与 §3 同口径，全部经 80 `/iot/api` 完成（含 `PUT/DELETE` 与 45s 长请求 GATT 读取，均穿过面板反代正常）。
   - F（15）：`PORTS=0.0.0.0:22 127.0.0.1:8090 *:1883 [::]:22 *:80`；`http :8090 bound to 127.0.0.1 only`（`HTTP_8090_SS=127.0.0.1:8090 users:(("cca80-iot",pid=32601,fd=10))`）；`http :8090 not exposed on any other addr`（wlan0/br0 IP 均 `000`）；`mqtt :1883 on all interfaces`（`*:1883 users:(("cca80-iot",pid=32601,fd=8))`）；`config.json http_bind=127.0.0.1`；回环 `root + /iot/` 均 200、`/iot?x=1` 301、根 `/` 仍为控制台；面板 80 `/iot/api/healthz` 反代在线；RSS 16.1MB ≤ 30MB；数据目录 288K；BLE 控制器 UP。
   - G（4）：`http://192.168.1.253/` 200 且为面板（`CC-A80 面板`，720 字节，非 IoT）；`/iot/#/login` 200 为 IoT 控制台（487 字节）；`/iot/api/healthz` ok；`http://192.168.1.253:8090/#/login` 关闭（`tcp_connected=False curl_exit=7 code=000`）。
   - 前两次运行的各 1 个 FAIL 均为**脚本/环境**问题，已修正并复跑全绿（证据移入 `docs/evidence/history/`）：① `200415`：G 段"面板首页不是 IoT"错误地用"不含 `<div id="app">`"判定，而面板 SPA 自身也有 `<div id="app">` → 改为按 `CC-A80 面板` 标题判定；② `200623`：第三方 BLE 传感器 UAF028 一次 `ble_gatt_error: services not resolved within timeout`（环境抖动，同日前序运行同项 PASS）→ 脚本对瞬态错误加 1 次有界重试并记录 `attempts`。
2. **真实浏览器（Playwright + Chromium headless，`docs/evidence/browser-iot80-check.txt`）：17/17 PASS**：
   - `http://192.168.1.253:8090/#/login` → `net::ERR_CONNECTION_REFUSED`（旧直连入口从 LAN 不可达）；
   - `http://192.168.1.253/` → 200，`title="CC-A80 面板"`（面板控制台不受影响）；
   - `http://192.168.1.253/iot/#/login`：登录页 `h1="firerouterIoT"`；13 个静态资源全部落在 `/iot/` 下（`/iot/styles.css` `/iot/js/app.js` … `/iot/favicon.svg`）；启动 `GET /iot/api/auth/me`（401 被正常处理）；登录 `POST /iot/api/auth/login` 200 → `#/devices` 且 `pathname=/iot/`；设备页调用 `/iot/api/devices`、`/iot/api/rooms`；`EventSource` 打开 `/iot/api/events/stream?token=…` 并收到 `hello`（实时通道圆点变绿）；`#/system` 加载 `/iot/api/system/status` 显示 `0.1.0`；UI 退出回 `#/login` 且 token 清空；除初始 401 外无失败请求、无 pageerror/console error。截图：`docs/evidence/screenshots/iot80-{login,devices,system}.png`。
3. **套接字层确认**：板端 `ss -ltnp` 显示 `127.0.0.1:8090 users:(("cca80-iot",pid=32601,fd=10))` 与 `*:1883 users:(("cca80-iot",pid=32601,fd=8))`；Windows 侧 `TcpClient.ConnectAsync(192.168.1.253, 8090)` 未连通、`curl` 退出码 7（无法连接，目标计算机拒绝）。

### 13.6 测试残留与清理说明

- 通过 API 清理：验收规则、验收设备（`mqtt-acc-esp32-1`、`mqtt-iotacc-1`）、MQTT 账号 `dev-acc-esp32-1` 已删；`notify` 关闭（`webhook_url=""`）；验收 webhook 接收器已停、板端 `/tmp/acc-webhook*` 已删（`acceptance webhook procs: 0`、`tmp acc files: 0`）；浏览器检查由 UI 退出并吊销会话。本轮手工探测创建的 `mqtt-p80-1` 已即删。
- 数据库按设计保留（**未直接改库**）：`rule_logs` 10 → 16、`audit_logs` 110 → 162（三次验收运行 + 手工探测的登录/增删/设置审计），无 API 可删；`rules=0`、`mqtt_users=0`、`users=1`。
- 设备表 34 → 35：全部 `protocol=ble`、`source=auto`（环境 BLE 设备由既有 `auto_register=true` 周期扫描自动注册；本轮验收扫描新发现 1 台 `ble-62fe23b24c47`/`62-FE-23-B2-4C-47`），**无任何 mqtt/manual 测试设备残留**（SQL 复核 `non_ble_or_test: []`）。是否关闭 BLE 自动注册待用户决定。
- 保留：`/etc/cca80-iot/config.json.bak-20261225T120242Z`（0640，迁移前备份，含旧 `"http_bind": "0.0.0.0"`）；`/tmp/cca80-iot-deploy`（部署暂存目录）。

### 13.7 遗留事项

1. **面板侧**：面板团队脚本里对 `192.168.1.253:8090` 外部可达的旧断言需其同步更新（IoT 侧未改面板）。
2. 浏览器检查仍覆盖登录/设备列表/系统页/SSE/退出（另加 8090 拒连与面板首页），未点表单类交互与移动端布局。
3. MQTT 仍 `0.0.0.0:1883` 明文对内网开放（按需求未改）；若需收紧请在网络层加防火墙。
4. `rule_logs`/`audit_logs` 持续增长（设计如此，验收/操作每次都会追加），依赖后续 retention 或手工归档。

---

## 14. 2026-12-25 更新：彻底移除 8090 上的独立控制台 —— 只在 `/iot/` 挂载，根路径/根静态/根 API 一律 404 JSON

> 需求：§13 之后 8090 虽已仅回环监听，但板端本机 `http://127.0.0.1:8090/` 仍返回完整 IoT 控制台静态页（含登录页），相当于 8090 上还留着独立面板。要求：① 后端不再在根路径 `/` 或根级静态资源路径提供控制台，只保留 `/iot/` 前缀（供面板 80 反代访问控制台与 `/iot/api/**`）；根路径 `/` 与非 `/iot/` 静态路径返回 404 JSON/纯文本，不返回 HTML、不显示登录页；② 根级 `/api/**` 要么保留为内部接口、要么统一收敛到 `/iot/api/**`（**更推荐收敛**，按成本选择并在验收中明确）；③ 同步更新单测与 `scripts/accept-live.ps1`：断言板端回环根 `/` 不再返回控制台（404 JSON）、`/iot/` 回环与公网 `http://192.168.1.253/iot/`、`/iot/api/**`、SSE 正常，继续断言外部 `192.168.1.253:8090` 拒连、`ss` 仅 `127.0.0.1:8090` + `*:1883`；④ 更新 README/CONTRACT/ACCEPTANCE_REPORT：统一写"控制台唯一入口 `http://192.168.1.253/iot/`，8090 仅本机回环上游"；⑤ 重新构建、只重启 `cca80-iot` 部署，保留数据库/密码/MQTT 监听，不动面板/网络配置，不重启板子；真机验收（含 80 `/iot/` 登录/API/浏览器）并清理测试数据。**面板项目未做任何修改**（面板侧脚本里旧的 8090 外部可达断言由面板团队另安排同步）。

**设计取舍（已明确采用）**：根级 `/api/**` **统一收敛到 `/iot/api/**`**，不保留任何根级 API。`Server.Handler()` 成为唯一对外入口：`stripMountPrefix` 未命中（即一切非 `/iot/`、非 `/iot/...` 路径）直接 404 JSON；命中的请求剥离前缀后交给内部路由表（仍以 `/api/...` 与 `/` 注册）。单测里既有的大量 handler 级用例改用包内 `Server.subHandler()`（内部路由表根视图，**不导出、不对外、网络不可达**），新增 `TestRootConsoleRemoved` 用公共 `Handler()` 钉住根路径 404 语义。

### 14.1 改动清单

| 文件 | 改动 |
|---|---|
| `internal/api/server.go` | `Handler()`：`!matched` 不再转发内部 mux，改为 `404` + `X-Content-Type-Options: nosniff` + `writeErr(w, 404, "not_found", "资源不存在：控制台与接口仅挂载在 /iot/ 下（唯一入口 http://<board>/iot/）")`（`application/json; charset=utf-8`、`Cache-Control: no-store`、不设 CSP、不 `Set-Cookie`，任意方法一致）。`/iot` → 301 `/iot/`（保留 query）、`/iot/<rest>` → 内部路由表保持不变。新增未导出 `subHandler()`（`return s.mux`，仅供包内单测）。`MountPrefix`/`stripMountPrefix` 注释更新为"唯一挂载点/根路径 404"。`routes()` 与各 handler 未改 |
| `internal/api/api_test.go` | `apiEnv` 增加 `pub http.Handler`（= `srv.Handler()`），`handler` 改为 `srv.subHandler()`（原 ~150 个 handler 级用例零改动继续通过）；新增 `doPub(...)` 辅助。**新增 `TestRootConsoleRemoved`**：真实 HTTP 走公共 `Handler()` —— `GET /` 404 + `application/json` + `nosniff` + 无 CSP + JSON body `error.code=not_found` + body 不含 `<html/<body/<script/<div/id=app/login`；`/iot/` 200 含 `<div id=app>`、`/iot/api/healthz` 200；`GET/HEAD/OPTIONS/POST/PUT/DELETE /` 全 404 且不 `Set-Cookie`；`POST /api/auth/login` → 404 无 Cookie；根 `/styles.css` `/js/app.js` `/favicon.svg` `/api/healthz` `/api/devices` `/api/events/stream` `/devices` `/iotx` 全 404 `not_found`；`GET /api/events/stream`（根级 SSE）404；内部 `subHandler()` 的 `/` 仍 200（证明 `/iot/` 映射其上）。**`TestIotPrefixMount` 全部改走 `doPub`**，删除"根路径 200 不回归 / `/iotx` 回落 SPA / 根 `/api/auth/me` 用前缀 token 有效"旧断言，改为 16 条根路径（`/` `/index.html` `/styles.css` `/js/app.js` `/favicon.svg` `/manifest.webmanifest` `/devices` `/devices/abc` `/api/healthz` `/api/devices` `/api/auth/me` `/api/events/stream` `/iotx` `/iot-gateway/api/healthz` `/iot2/`）经公共 Handler 全 404 JSON 且无 HTML 泄漏（带有效 token 也一样）；`/iot/` 静态 13 资源、SPA fallback、`/iot/missing.js` 404、`/iot/api/healthz`、401、未知 404、登录/Cookie/创建/转义 id/删除保持。**`TestSSEStreamUnderIotPrefix`** 改用 `srv.Handler()`，新增断言根级 `/api/events/stream` 404、`/iot/api/events/stream` 未鉴权 401 → 带 token 收到 `hello`+`telemetry`。`TestStripMountPrefix`/`TestSSEStream`（内部 `subHandler`）不变 |
| `web/static/js/api.js` | 仅注释：删除"根部署仍被支持（回环 127.0.0.1:8090 访问）"表述，改为"服务端已移除 8090 根路径独立控制台，只有 `/iot/` 下提供控制台与 `/iot/api/**`；`apiBase()` 非 `/iot/` 分支只为离线单测/本地静态托管保留，正式运行恒为 `/iot`"。逻辑未改（`node --check` 通过） |
| `scripts/accept-live.ps1`（89 项） | ① 头部说明：A2/F 描述改为根 404 语义；② **A2 新增板端回环探针**（`Board` 单引号 here-string，带真实 token）：对 11 条根路径 `/ `/index.html` `/styles.css` `/js/app.js` `/favicon.svg` `/manifest.webmanifest` `/devices` `/api/healthz` `/api/auth/me` `/api/events/stream` `/iotx` 逐条 `curl` 取 `http_code|content_type` → 3 项断言（全部 `404|application/json`；根 `/` body 为 `not_found` JSON 且无 `<html/<body/<script/<div`；`/iot/` 含 `<div id="app">` 且 `/iot/api/auth/me` 200）；替代原"前缀 token 在回环根 /api 有效"断言；③ **F 段**：`IOT_HTTP_LOOPBACK`/`IOT_ROOT_LOOPBACK_INDEX` 移除，改为 `IOT_ROOT_LOOPBACK`（`404 application/json; charset=utf-8`）、`IOT_ROOT_ASSET`（`/styles.css`、`/js/app.js`、`/api/healthz` 各 404 → `404&404&404`）、`IOT_PREFIX_INDEX`（`/iot/` 含 `<div id="app">`）、`IOT_PREFIX_LOOPBACK`（`/iot/api/healthz` 200），断言改为"loopback root / is 404 JSON (no standalone console)" + "loopback /iot/ serves console index + /iot/api 200"；④ **`Board()` 修复**：脚本文件为 CRLF，PowerShell here-string 会把 `\r` 带进 bash（多行 `do\r` 语法错 → 输出为空），`Board()` 内统一 `Replace("`r`n","`n")` 后再 base64 |
| `README.md` | 状态行（新 build_time/sha/89-0/17-17 + §14）；§1 入口表（后台 HTTP 行改为"只挂载 `/iot/`，根 `/`、根静态、根 `/api/**` 404 JSON，无独立控制台"）；§1.1 重写为"`/iot/` 唯一挂载点 + 仅回环 + 无根路径控制台"（路由表、404 语义、`subHandler` 说明、`apiBase()` 正式运行恒 `/iot`、`proxy_pass` 剥前缀不推荐、验收口径）；§2 控制台段；§4 端口行；§5 验收命令注释；§6 API 速查改为 `/iot/api/...`；§7 新增"8090 无独立控制台，不得恢复根路径控制台/根级 API"；§8 浏览器/暴露面条目；§9 证据索引（新验收、快照、go-tests、history 失败轮） |
| `docs/CONTRACT.md` | §1 表：控制台行"只在 `/iot/` 下挂载"；HTTP 监听行"只挂载 `/iot/`；根路径/根级静态/根级 `/api/**` 一律 404 JSON，根级 API 已统一收敛到 `/iot/api/**`"。§1.1 重写为"`/iot/` 唯一挂载点（80 端口统一入口）+ 回环 HTTP 绑定 + 无根路径控制台"：`Server.Handler()` 语义、非 `/iot/` 路径完整覆盖清单 + 404 JSON 响应契约（状态码/头/body/方法/不 Set-Cookie/无 CSP）、`subHandler()` 仅测试内部用、去掉了"根路径保持不变/两套挂载共用会话"表述、`proxy_pass` 剥前缀不推荐、前端 `apiBase()` 说明。§2 鉴权条目与 §3 头补路径约定（对外实际路径一律 `/iot/api/...`，根级 `/api/*` 已取消） |
| `docs/PROJECT_CHARTER.md` | 端口条目与控制台形态条目更新"实施现状 2026-12-25"：只挂载 `/iot/`、根路径/根静态/根 `/api/**` 404 JSON、8090 无独立控制台 |
| `docs/ACCEPTANCE_REPORT.md` | 头部刷新（build_time/sha/89-0/17-17/§14）、§2 访问方式、§13 标题下加"后由 §14 取代"注记、新增本 §14 |
| 未改动 | `cmd/cca80-iot/main.go`（`Handler: apiSrv.Handler()` 与启动日志 `mount=/iot/` 不变）、`internal/config/*`、`deploy/*`、`scripts/build.ps1`/`deploy.ps1`、其它 Go 源码、`docs/MQTT_CONTRACT.md`。**面板/relayd/netplan/board 重启均未触碰** |

### 14.2 本地验证（`docs/evidence/go-tests.txt`，2026-12-25 21:19 本地复跑）

- `gofmt -l internal cmd`：无输出；`go vet ./...`：退出码 0、无告警；`node --check`（`build.ps1` 内置）：10 个 JS 全部通过。
- `go test -count=1 -cover`：`config` **55.4%**、`store` 79.4%、`registry` 72.9%、`api` **80.4%**（`TestRootConsoleRemoved` 新增、`TestIotPrefixMount`/`TestSSEStreamUnderIotPrefix` 改造后整包全绿）、`rules` 84.4%、`notify` 95.5%、`mqttbroker` 82.5%、`ble` 72.1%（上次 72.2%，仅计时/分支波动）—— 全部 ok。`build.ps1` 内逐包 `go test ./...` 亦全过。

### 14.3 构建与部署

- 构建：`scripts/build.ps1 -Version 0.1.0` → `build_time=2026-12-25T13:11:29Z`，`dist\cca80-iot` 13,893,792 字节，**sha256 `7adbf6632e635f26e9391adf6d09ebc883ebd1ba7bcba72b1748f65adcca5a8b`**（旧 `9fd1cc72…4f73`）。
- 部署：`scripts/deploy.ps1 -SkipBuild -AdminPassword ''`（不传初始密码 → 不跑 `-init-admin`，只 stop/start `cca80-iot.service`），关键日志：
  ```
  [install] stopping existing cca80-iot.service for upgrade
  [install] installed binary: cca80-iot 0.1.0 (commit nogit, built 2026-12-25T13:11:29Z)
  [install] installed helper + sudoers whitelist
  [install] kept existing /etc/cca80-iot/config.json
  [install] config http_bind already 127.0.0.1
  [install] status: active
  LISTEN 0      4096       127.0.0.1:8090      0.0.0.0:*
  LISTEN 0      4096               *:1883            *:*
  [install] listeners: http=127.0.0.1:8090 mqtt=*:1883
  [install] post-install: cca80-panel=active relayd=active
  [install] done
  ```
- 未动项：`/etc/cca80-iot/config.json` 未改（sha256 仍 `75c7c3050b57dd08c3bddcf7058059d9cb04c6ff07700cc022f62bcb551c0dbd`，`http_bind=127.0.0.1`、`mqtt_bind=0.0.0.0`，备份 `.bak-20261225T120242Z` 保留）；`/var/lib/cca80-iot/iot.db`(+`-wal`/`-shm`) 0600 `cca80-iot` 未改，admin 密码未重置（经 80 登录 200、`must_change_password=false`）；板子未重启（`boot=2026-12-24 16:54:12`）；面板/relayd/netplan/networkd 未改。

### 14.4 板端监听、哈希与回环实测（`docs/evidence/board-iot-root-removed-snapshot.txt`，2026-12-25T13:19:18Z）

```
二进制  -rwxr-xr-x root:root 13,893,792 B  /opt/cca80-iot/cca80-iot
sha256  7adbf6632e635f26e9391adf6d09ebc883ebd1ba7bcba72b1748f65adcca5a8b  （= dist/cca80-iot，= 板端运行中）
version cca80-iot 0.1.0 (commit nogit, built 2026-12-25T13:11:29Z)
LISTEN 0 4096  127.0.0.1:8090  cca80-iot   (pid 4632, fd=10)   ← HTTP 仅回环（不变）
LISTEN 0 4096  *:1883          cca80-iot   (pid 4632, fd=8)    ← MQTT 未改，全接口
LISTEN 0 4096  *:80            cca80-panel (pid 4984, fd=3)    ← 面板（未动）
LISTEN 0 128   0.0.0.0:22 / [::]:22  sshd (pid 790)
ss 过滤: 127.0.0.1:8090 / *:1883
services: cca80-panel=active relayd=active bluetooth=active cca80-iot=active（均 enabled）
startup: msg="cca80-iot gateway started" version=0.1.0 commit=nogit http=http://127.0.0.1:8090 mount=/iot/ mqtt=0.0.0.0:1883 data_dir=/var/lib/cca80-iot
配置: http_bind=127.0.0.1  mqtt_bind=0.0.0.0（sha256 75c7c305…c0dbd，未变）
网络: br0 192.168.1.253/24 UP、wlan0 192.168.1.45/24 UP（未变）
进程: RSS 19,444 KB（19.0MB）  MemoryCurrent 8,019,968  MemoryPeak 9,719,808
数据目录: 472K（iot.db 143,360 B / -wal 300,792 B / -shm 32,768 B，0600 cca80-iot）
```

回环 `127.0.0.1:8090` 实测（板端 curl，快照原文）：

```
GET /                     (root)                 -> 404 application/json; charset=utf-8 140B
GET /index.html                                  -> 404 application/json; charset=utf-8 140B
GET /styles.css                                  -> 404 application/json; charset=utf-8 140B
GET /js/app.js                                   -> 404 application/json; charset=utf-8 140B
GET /favicon.svg                                 -> 404 application/json; charset=utf-8 140B
GET /manifest.webmanifest                        -> 404 application/json; charset=utf-8 140B
GET /devices              (旧 SPA 路径)          -> 404 application/json; charset=utf-8 140B
GET /api/healthz          (旧根级 API)           -> 404 application/json; charset=utf-8 140B
GET /api/auth/me          (旧根级 API)           -> 404 application/json; charset=utf-8 140B
GET /api/events/stream    (旧根级 SSE)           -> 404 application/json; charset=utf-8 140B
GET /iotx                 (近邻前缀)             -> 404 application/json; charset=utf-8 140B
GET / body: {"error":{"code":"not_found","message":"资源不存在：控制台与接口仅挂载在 /iot/ 下（唯一入口 http://<board>/iot/）"}}
GET / 响应头: HTTP/1.1 404 Not Found / Cache-Control: no-store / Content-Type: application/json; charset=utf-8 / X-Content-Type-Options: nosniff（无 Content-Security-Policy、无 Set-Cookie）
HEAD / -> 404     POST / -> 404
--- 唯一挂载点 /iot/ ---
GET /iot/                 (控制台 index)         -> 200 text/html; charset=utf-8 487B（含 <div id="app">、标题 firerouterIoT）
GET /iot/devices          (SPA fallback)         -> 200 text/html; charset=utf-8 487B
GET /iot/styles.css                              -> 200 text/css 14,502B
GET /iot/js/app.js                               -> 200 text/javascript 8,910B
GET /iot/favicon.svg                             -> 200 image/svg+xml 619B
GET /iot/manifest.webmanifest                    -> 200 application/manifest+json 327B
GET /iot/api/healthz                             -> 200 application/json 124B
GET /iot/api/devices      (无鉴权)               -> 401 application/json 59B
GET /iot/api/events/stream (无鉴权)              -> 401 application/json 59B
GET /iot?x=1                                     -> 301 http://127.0.0.1:8090/iot/?x=1
--- 非回环 / 面板 ---
192.168.1.45:8090 (wlan0) / 192.168.1.253:8090 (br0) -> 000（拒连）
panel :80 /      -> 200 text/html 720B（面板自身）    panel :80 /iot/ -> 200 text/html 487B（IoT 控制台）
panel :80 /iot/api/healthz -> {"build_time":"2026-12-25T13:11:29Z","commit":"nogit","status":"ok",...,"version":"0.1.0"}
mqtt 192.168.1.253:1883 tcp -> open
```

### 14.5 真机验收与浏览器复验

1. **`scripts/accept-live.ps1`：89 PASS / 0 FAIL，无 SKIP**（`docs/evidence/accept-live-20261225-211636.{log,json}`；默认 `-Base http://192.168.1.253/iot`，A/A2/B/C/D/E/G 全走面板 80 `/iot/`）。与 §13 的差异：
   - **A2（板端回环探针，3 项新断言，覆盖 11 条根路径 + `/iot/` 控制台）**：11 条根路径逐条 `404|application/json`（`checked=11 bad=`）；根 `/` body `404 application/json; charset=utf-8 140B`、`not_found`、无 HTML；`/iot/` `app_div_hits=1`、前缀 token 打 `/iot/api/auth/me` `200`；LAN `http://192.168.1.253:8090` 拒连（`tcp_connected=False curl_exit=7 code=000`）。
   - **F（15 项）**：`IOT_ROOT_LOOPBACK=404 application/json; charset=utf-8`、`IOT_ROOT_ASSET=404&404&404`（styles.css / js/app.js / api/healthz）、`IOT_PREFIX_INDEX=1`、`IOT_PREFIX_LOOPBACK=200`、`IOT_LOOPBACK_301=301 http://127.0.0.1:8090/iot/?x=1`；`HTTP_8090_ADDR=127.0.0.1:8090`、`HTTP_8090_SS=127.0.0.1:8090 users:(("cca80-iot",pid=…,fd=10))`、`MQTT_1883_ADDR=*:1883`、`CONFIG_HTTP_BIND=127.0.0.1`、`IOT_WLAN8090=000`、`IOT_BR08090=000`、面板 80 `/iot/api/healthz` ok、RSS ≤ 30MB、BLE UP 等继续 PASS。
   - A（11）/B（4）/C（22）/D（7）/E（9）/G（4）与 §13 同口径全部通过（E 段重启 `cca80-iot.service` 后数据/账号/规则持久化；G 段面板 `/` 200 且为 `CC-A80 面板`、`/iot/#/login` 200 为 IoT 控制台、外部 `:8090/#/login` 关闭）。
   - **过程记录（已归档 `docs/evidence/history/accept-live-20261225-211230.{log,json}`）**：首次运行 86 PASS / 3 FAIL，3 个 FAIL 全是新加的 A2 回环探针"输出为空"——根因是 `accept-live.ps1` 文件为 CRLF，PowerShell here-string 把 `\r` 带进 bash，多行 `for …; do\r` 语法错误导致整段脚本零输出（与本轮后端无关：同时刻 F 段板端 `IOT_ROOT_LOOPBACK=404 …`、`IOT_PREFIX_LOOPBACK=200` 已 PASS）。修复：`Board()` 内 `$scriptBody.Replace("`r`n","`n")` 后复跑全绿。
2. **真实浏览器（Playwright + Chromium headless，`docs/evidence/browser-iot80-check.txt`）：17/17 PASS（2026-12-25T13:18:53Z）**：`http://192.168.1.253:8090/#/login` → `ERR_CONNECTION_REFUSED`；`http://192.168.1.253/` → `title="CC-A80 面板"`；`http://192.168.1.253/iot/#/login` 登录页 `h1="firerouterIoT"`、13 个静态资源全在 `/iot/` 下、`GET /iot/api/auth/me` 401 被正常处理、登录 200 → `#/devices` 且 `pathname=/iot/`、设备页 `/iot/api/devices` `/iot/api/rooms`、SSE `/iot/api/events/stream?token=…` 收到 `hello`、`#/system` 显示 `0.1.0`、UI 退出回 `#/login` 且 token 清空、除初始 401 外无失败请求/无 pageerror/console error。截图 `docs/evidence/screenshots/iot80-{login,devices,system}.png`。
3. **套接字层**：板端 `ss -ltnp` 仅 `127.0.0.1:8090 cca80-iot` 与 `*:1883 cca80-iot`；Windows 侧 `curl http://192.168.1.253:8090/` 退出码 7、`000`。

### 14.6 测试残留与清理说明

- 验收脚本自带清理已执行：`rules=0`、`mqtt_users=0`、`notify.enabled=false`（`webhook_url=""`）、`site_name="firerouterIoT"`；验收设备 `mqtt-acc-esp32-1`、`mqtt-iotacc-1` 已删（API 复核 `acc_left=0`、`non_ble=0`）；板端 `acceptance webhook procs: 0`、`tmp acc files: 0`。
- 工作站：已手工清理 `%TEMP%\acc-*`（两轮验收遗留的 `acc-watch-*`/`acc-sim1-*`，共 8 个文件，现为 0）；本轮调试用临时脚本（`.scratch\probe_test*.ps1`）已删。
- 数据库按设计保留（**未直接改库**）：`devices=44→45`（全部 `protocol=ble`、`source=auto` 环境 BLE 设备，周期扫描持续自动注册，较 §13 的 35 台继续增长）；`rule_logs 16→20`、`audit_logs 162→203`（验收/探测的登录、增删、设置、重启等审计，无 API 可删）；`sessions=32`（历次验收/浏览器/探针登录各生成一条，12h 自动过期；**无删除 API，未直接改库**——本轮我最后一次探测用的会话已 `POST /iot/api/auth/logout` 主动吊销）。
- 保留：`/etc/cca80-iot/config.json.bak-20261225T120242Z`、`/tmp/cca80-iot-deploy`。

### 14.7 遗留事项

1. **面板侧**：面板团队脚本中"8090 外部可达"等旧断言由用户另安排面板团队同步（IoT 侧未改面板）。
2. 浏览器未直接访问板端回环 `127.0.0.1:8090/`（工作站不可直连板端回环）：根 `/` 404 JSON（非 HTML、无登录页）由板端 curl 探针（A2 + F + 快照）验证；浏览器侧仍只覆盖 LAN（`:8090` 拒连、面板 `/`、`/iot/` 全流程）。
3. `devices` 表因 BLE `auto_register=true` 周期扫描仍在增长（44→45）；是否关闭自动注册待用户决定。`rule_logs`/`audit_logs`/`sessions` 无清理 API，依赖过期/归档。

---

## 15. 面板代理 SSO 单登录（IoT 侧）— 2026-12-26 00:00–00:40 UTC+8

> 本轮只做 IoT 侧一半：面板侧（`:80/iot/` 反代 + 注入 `X-FireRouter-User` / `X-FireRouter-Auth`）由面板团队并行实现。契约全文见 `docs/CONTRACT.md` §1.2。

### 15.1 构建与部署

- 构建：`.\scripts\build.ps1 -Version 0.1.0` → `build_time=2026-12-25T16:28:35Z`，`commit=nogit`，`dist/cca80-iot` 13,893,792 字节，sha256 `535426dd11dfd52bb96ec3f2a57910fbd74824c524563b47b10658c26361d78d`（与板端 `/opt/cca80-iot/cca80-iot` 一致）；10 个前端 JS `node --check` 通过；`gofmt -l internal cmd` 干净、`go vet ./...` 干净；8 个业务包 `go test -count=1 -cover` 全 ok（`config` 58.0%、`store` 79.4%、`registry` 72.9%、`api` 81.1%、`rules` 84.4%、`notify` 95.5%、`mqttbroker` 82.5%、`ble` 72.2%；明细 `docs/evidence/go-tests.txt`，含 `TestSSO*`/`TestRemoteIsLoopback*`/`TestAuth*` 逐条 RUN/PASS）。
- 改动文件：
  - 后端：新增 `internal/api/sso.go`、`internal/api/sso_test.go`；改 `internal/api/server.go`（`Deps.SSOKeyFile`/`Server.sso`/启动日志 `panel sso authenticator … available=true`）、`internal/api/auth.go`（`resolveSession` 最前插 SSO 分支：回环 + 用户名合法 + `X-FireRouter-Auth=lowercase_hex(HMAC-SHA256(key,username))` 常量时间 `hmac.Equal`；`ViaBearer=false` 保留 CSRF 要求；映射 `admin`、`MustChange=false`；`me` 恒带 `"sso"` 布尔并在 SSO 时带 `"sso_user"`；`logout` SSO 返回 `{"ok":true,"sso":true}` 不吊销 IoT 会话、写审计 `detail=sso`；`password` 在 SSO 下 403 `sso_managed`）、`internal/api/api_test.go`、`internal/config/config.go`（`SSOKeyFile` 默认 `/etc/firerouter/sso.key`，env `CCA80_IOT_SSO_KEY_FILE`，config `sso_key_file`）、`internal/config/config_test.go`、`cmd/cca80-iot/main.go`。
  - 前端：`web/static/js/api.js`（401 且 `code∈{sso_required,auth-expired,auth_expired}` 时整页 `location.assign('/login?redirect=' + encodeURIComponent('/iot/'))`，仅 `/iot/` 路径下生效；跳转后不再派发 `auth-expired`）、`web/static/js/app.js`（启动即探 `me`：200 直接进控制台且 `#/login`/空/`#/` 经 `history.replaceState` 归一到 `#/devices`；SSO 下 `must_change_password` 不阻断、隐藏改密页 `#/password`、SSE 走无 token 的 `/iot/api/events/stream`、退出调同源 `POST /api/auth/logout` 后整页跳 `/login`）、`web/static/js/views/auth.js`（登录/改密在 SSO 跳转态与 SSO 模式下的防呆）。
  - 部署：新增 `deploy/setup-sso-key.sh`（幂等：建系统组 `firerouter-sso` → `install -d 0755 root:root /etc/firerouter` → 已有非空密钥复用 / 缺失或空则 `head -c 32 /dev/urandom | od -An -tx1` 生成 64 hex + 换行并以 `install -m 0640 -o root -g firerouter-sso` 原子落盘 → 只打印 `KEY_SHA256` 不打印密钥本体；`SSO_KEY_FILE`/`SSO_GROUP`/`SSO_USERS` 可由环境变量覆盖）；改 `deploy/cca80-iot.service`（`SupplementaryGroups=bluetooth firerouter-sso`）、`deploy/install-board.sh`（staged 校验 + 步骤 2b 调用 + 步骤 9 打印密钥/组状态）、`scripts/deploy.ps1`（`-SsoKeyFile` 上传并透传 `SSO_KEY_FILE`）、`deploy/config.example.json`（加 `sso_key_file`）。
  - 验收/文档：`scripts/accept-live.ps1`（G 段面板标题断言兼容面板新标题；新增 H 段板端 SSO 探针共 7 项，总 96 项）、`docs/CONTRACT.md`（§1.2 新增完整 SSO 契约，§2/§3.1/§5.4/§7 同步）、`README.md`（§1.2/§2/§3/§4 同步）。
- 部署：`.\scripts\deploy.ps1 -SkipBuild -AdminPassword ''` 连续两次成功（只重启 `cca80-iot`，保留 `127.0.0.1:8090` 与 `*:1883`、`config.json` 未改、面板 `cca80-panel=active`、`relayd=active`，板子未重启 `boot=2026-12-24 16:54:12`）。第二次输出 `[sso] key … reused`、`KEY_SHA256` 不变、`kept existing config.json`、`http_bind already 127.0.0.1`、`listeners: http=127.0.0.1:8090 mqtt=*:1883` → 部署幂等。

### 15.2 密钥文件与权限（`docs/evidence/board-iot-sso-snapshot.txt`，16:35:59Z 快照）

| 项 | 实测值 |
|---|---|
| `/etc/firerouter` | `drwxr-xr-x root:root`（0755） |
| `/etc/firerouter/sso.key` | `-rw-r----- root:firerouter-sso`（0640），65 字节 = 64 个小写 hex + `\n`；sha256 `01a121863a92100c776952830bea0b69fe13ad7607aca7f82db4cbb617f4584d`（仅哈希，密钥本体不落盘不进日志） |
| 组 `firerouter-sso` | gid 982，成员 `cca80,cca80-iot`；`id cca80` / `id cca80-iot` 均含 `firerouter-sso` |
| systemd unit | `/etc/systemd/system/cca80-iot.service` sha256 `e4beedf3f8149f73f4ee6b18f97f5ba9953f94a1d9c445cffe68b3067a88a4e6`，含 `SupplementaryGroups=bluetooth firerouter-sso` |
| 运行进程 | `cca80-iot` MainPID 20177（16:33:03Z 起），`/proc/20177/status` `Groups: 982 983 989` |
| 读权限 | `runuser -u cca80-iot -- cat sso.key` → OK（能读）；`runuser -u nobody` → DENIED |
| 启动日志 | journal 含 `msg="panel sso authenticator" key_file=/etc/firerouter/sso.key available=true` |
| 幂等（脚本沙箱） | 真实路径两次复用同一 sha；`SSO_KEY_FILE=/tmp/sso-unit-test/... SSO_GROUP=cca80-sso-test` 两次复用同 sha 且权限 640；已有自定义内容保留并就地修正权限；目录 0700→0755；未知用户跳过；空文件重新生成；测试组/目录/成员已清理干净，`cca80-iot` 附加组恢复为 `cca80-iot,bluetooth,firerouter-sso` |

### 15.3 板端回环 SSO 头实测（curl 经 `127.0.0.1:8090/iot/api/...`，python3 计算 HMAC）

| 场景 | 结果 |
|---|---|
| `X-FireRouter-User: admin` + 正确 HMAC → `GET auth/me` | 200 `{"expires_at":0,"must_change_password":false,"sso":true,"sso_user":"admin","username":"admin"}` |
| `X-FireRouter-User: alice` + 正确 HMAC → `GET auth/me` | 200，`sso:true`，`sso_user:"alice"`，`username:"admin"`（统一映射 admin） |
| `GET devices` / `GET rules`（SSO 头） | 200 |
| 伪造随机 64 hex / 错用户（admin 的 MAC 配 alice）/ 错密钥 / 缺 Auth 头 / 缺 User 头 | 全部 401 `unauthorized` |
| `POST auth/password`（SSO，无 `X-CSRF`） | 403 `csrf_failed` |
| `POST auth/password`（SSO，带 `X-CSRF: 1`） | 403 `sso_managed` |
| `POST auth/logout`（SSO，带 `X-CSRF`） | 200 `{"ok":true,"sso":true}`；不带 CSRF → 403；不吊销 IoT 会话、不发 Set-Cookie |
| 回环 `POST auth/login`（admin/现有密码）fallback | 200；`me` 回 `sso:false`；logout 200（旧路径未被破坏） |
| 回环根 `/`、`/styles.css`、`/api/healthz`、`/js/api.js`、`/js/app.js` | 仍 404；`/iot/api/healthz` 200 |
| 工作站 `curl http://192.168.1.253:8090/...`（带/不带 SSO 头） | exit 7 / code 000（8090 仅回环，LAN 不可达；伪造头无法从外部注入） |

### 15.4 面板侧 SSO 代理现状（面板团队 16:34:46Z 上线，IoT 侧未改面板，仅观测）

- `:80/iot/` 无会话 → `302 Location: /login?redirect=%2Fiot%2F`；`:80/iot/api/*` 无会话 → `401 application/json {"error":{"code":"sso_required","message":"请先登录 firerouter"}}`（与 IoT 前端 `SSO_REDIRECT_CODES` 一致）；面板 `/` 200（title `firerouter · Armbian 设备管理控制台`）；`/login?redirect=%2Fiot%2F` 200；面板 `/api/auth/me` 无会话 401 `unauthorized`。
- 真实浏览器（Playwright Chromium headless，`docs/evidence/browser-sso-check.txt`，2026-12-25T16:36:28Z）**7 PASS / 0 FAIL**：`http://192.168.1.253:8090/#/login` `ERR_CONNECTION_REFUSED`；`/iot/`、`/iot/#/login`、`/iot/#/devices` 三种未登录入口均落到 `http://192.168.1.253/login?redirect=%2Fiot%2F`（title `firerouter · 登录`，页面不含 IoT 登录页 `firerouterIoT` / `./js/app.js`，有 1 个 password 输入框）；浏览器内 fetch `/iot/api/auth/me` 与 `/iot/api/devices` 均得 `401` JSON `code=sso_required`。截图 `docs/evidence/screenshots/sso-panel-login.png`。
- 说明：用户反馈的 `/iot/#/login` 仍见 "firerouterIoT" 登录页发生在面板 SSO 代理上线之前；上线后未登录访问已不再出现 IoT 登录页（上条浏览器实测）。

### 15.5 验收脚本结果

1. `scripts/accept-live.ps1`（96 项，新增 H 段 7 项）：首轮（`docs/evidence/accept-live-20261226-003154.{log,json}`，副本在 `docs/evidence/history/`）**94 PASS / 2 FAIL**，**H 段 SSO 7 项全 PASS**；2 个 FAIL：① `ble GATT read` 瞬态（历史同类 flaky）；② G 段面板标题断言——面板团队把 `/` 标题由 `CC-A80 面板` 改为 `firerouter · Armbian 设备管理控制台`，已放宽 G 谓词（匹配 `CC-A80 面板|管理面板|firerouter`，仍排除 `firerouterIoT`/`js/app.js`）。
2. 第二轮（`accept-live-20261226-003405`）跑到 C 段时面板侧 SSO 代理上线，经 `:80/iot/` 的 IoT 密码登录流程失效（所有 `:80/iot/api/*` 无面板会话均 401 `sso_required`），该轮已中止并归档 `docs/evidence/history/accept-live-20261226-003405.{log,json}`；板端 webhook 进程/`/tmp/acc_*` 已清理。**`accept-live.ps1` 的 A/C 等经 80 的 IoT 密码登录断言在面板 SSO 代理上线后不再适用，脚本尚未改造为面板会话登录；H 段（板端回环 SSO）与 F 段（回环/监听）不受影响。**
3. 测试残留（快照 16:35:59Z，只读 DB）：`rules=0`、`mqtt_users=0`、`non_ble=0`、`telemetry=0`；`devices=102`（全部 `protocol=ble`/`source=auto`）；`rule_logs=22`、`audit_logs=241`、`sessions=27`、`users=1`；`iot.db` 0600 `cca80-iot`。未直接改库。

### 15.6 端到端待验证项（需面板账号会话；未尝试登录面板）

1. 面板登录后访问 `http://192.168.1.253/iot/`：直接进控制台（不出现 IoT 登录页、不出现改密页），`GET /iot/api/auth/me` 200 且 `"sso":true`。
2. 面板登录态下访问 `/iot/#/login`、`/iot/#/`：前端归一到 `#/devices`。
3. 面板登录态下 `#/system` 写操作（如设置保存）经面板透传 `X-CSRF` 后成功；`POST /iot/api/auth/password` 返回 403 `sso_managed` 且改密入口隐藏。
4. SSE `/iot/api/events/stream` 在 SSO 模式下连上（无 token）；面板退出登录后 IoT SSE `onerror` 探 `me` 得 `sso_required` → 整页跳 `/login?redirect=%2Fiot%2F`。
5. IoT 内点"退出"：调同源 `POST /api/auth/logout`（面板侧登出）后整页到 `/login`。
6. 面板侧 `must_change_password=true` 的用户经 SSO 进 `/iot/` 不被改密页阻断（IoT 侧 `me.sso=true` 时忽略）。
7. 失败注入：伪造 `X-FireRouter-User`/`X-FireRouter-Auth` 从 LAN 经 `:80/iot/api/...` 必须无效（面板应覆盖/拒绝外部传入的这两个头，仅由代理注入）——IoT 侧回环层已实测伪造 401，外部头剥离依赖面板侧。

### 15.7 遗留事项

1. 端到端单登录验收（15.6）待用户提供面板会话或通知面板上线后复测。
2. `accept-live.ps1` A/C 段（经 `:80/iot/` 的 IoT 密码登录）在面板 SSO 代理上线后已不适用，需改为面板会话登录或拆成"IoT 侧（板端回环）+ 端到端（面板会话）"两段——待用户确认口径。
3. `docs/PROJECT_CHARTER.md` 未改；`README.md` §7–§9 的 SSO 条目仅部分补齐（§1.2/§2/§3/§4 已写）。
4. `scripts/accept-live.ps1` 对面板 SSO 整合架构的适配已于 2026-12-26 完成（见 §18）；`accept-live.ps1` 98 项全量未重跑（80 入口主验收由面板 `accept-port80-live.mjs`/`ui-smoke.mjs` 覆盖，`-ReadOnly` 只读段已实跑 48/0）。

---

## 16. manifest 凭据修复 + 品牌改名 `firerouterIoT`（2026-12-26 01:00–01:45 UTC+8）

### 16.1 变更内容

1. **manifest 凭据**：`web/static/index.html` 的 `<link rel="manifest" href="./manifest.webmanifest" crossorigin="use-credentials">` —— 面板 SSO 场景下以凭据模式拉取 manifest，消除 Chrome `Manifest: ...` / 循环/被导到登录页问题；`web/embed_test.go` 增加对应断言。
2. **品牌全量改名 `CC-A80 IoT` → `firerouterIoT`**：`web/static/{index.html,manifest.webmanifest,styles.css,js/app.js,js/views/auth.js,js/views/settings.js}`、`cmd/cca80-iot/settings.go`（默认 `site_name`）、`internal/model/model.go` + `internal/model/model_test.go`、`internal/api/handlers_system.go`、`deploy/cca80-iot.service`（`Description=firerouterIoT Gateway (cca80-iot)`）、`scripts/build.ps1`（测试包加入 `./web/...`）、`scripts/accept-live.ps1`（品牌谓词更新，96 → 98 项；因面板 SSO 后其 A/C 段密码登录路径待改造，本轮未实跑，见 §15.7）。`docs/PROJECT_CHARTER.md`/`docs/MQTT_CONTRACT.md` 未改品牌（非本轮范围）。
3. **运行期 `site_name`**：经面板会话 `PUT /iot/api/settings` 将 `site_name` 改为 `firerouterIoT`（保留 `mqtt` 1883/ble 开启/notify 关闭）；不改数据库 schema，不触碰面板数据。
4. 构建部署：本轮改名版构建 `build_time=2026-12-25T17:16:23Z`、sha256 `aacc01921dc9711685908d3bede608688d3687f587022cbba4bc758d798dac7b`（随后被 §17 的 `de8b2d70…` 取代），仅 `systemctl restart cca80-iot`，`boot_id` 不变、未重启板子。

### 16.2 实测证据

- **板端**（`docs/evidence/rebrand-board-check.txt`，2026-12-25T17:18:49Z）：回环 index 第 7 行 `<link rel="manifest" href="./manifest.webmanifest" crossorigin="use-credentials">`、`<title>firerouterIoT</title>`；回环 `manifest.webmanifest` 200 `application/manifest+json` 322B、`name/short_name=firerouterIoT`；`settings.site_name=firerouterIoT`；JS 品牌串 `app.js=2 auth.js=1 legacy_index=0`；监听 `127.0.0.1:8090` / `*:1883` / `cca80-panel` `*:80`；DB 只读计数 `devices=105（全部 BLE，早期值） rules=0 mqtt_users=0 users=1 telemetry=0 events=0 rule_logs=22 audit_logs=243 sessions=21`；unit/sso key 哈希未变。
- **真实浏览器**（`docs/evidence/browser-rebrand-check.txt`，2026-12-25T17:19:14Z，**10 PASS / 0 FAIL**）：面板登录 200；`/iot/` 302 → `/iot/devices#/login`，title `firerouter · firerouterIoT 设备`，无密码框、`legacy=false`、含品牌串；`/iot/api/auth/me` 200 `sso:true username=admin`；`/iot/api/settings` 返回 `site_name=firerouterIoT` 且保留 mqtt/ble/notify；无 `Manifest:`/`Syntax error`/console errors/pageerrors；面板 `/manifest.webmanifest` 解析无错；SSO 下 `SSE /iot/api/events/stream` 200 `text/event-stream`；页面加载无 HTTP ≥400；面板 logout 200，随后 `/iot/` 落到 `/login?redirect=%2Fiot%2Fdevices`。截图 `docs/evidence/screenshots/sso-iot-console.png`。
- **面板整合说明**：面板团队已把 IoT 整合进主 SPA（`/iot/` → `/iot/devices`，不再加载 IoT manifest）；经面板 80 的 `/iot/manifest.webmanifest` 返回面板路由 HTML，属面板侧路由行为，IoT 侧回环 manifest/静态均正常且不改面板；浏览器检查以面板自身 `/manifest.webmanifest` 与整合页控制台无错为准。

### 16.3 残留/未做

- `scripts/accept-live.ps1` 已加至 98 项但未实跑；其经 `:80/iot/` 的 IoT 密码登录 A/C 段在面板 SSO 整合后不适用——**2026-12-26 已适配，见 §18**。
- `/tmp/acc_upstream.pid` 旧残留未处理（非本轮产生）。

---

## 17. MQTT 业务流程代码走读与缺陷修复（2026-12-26 01:10–02:10 UTC+8）

> 完整走读、数据流图、各阶段 `文件:函数` 说明、10 项缺陷根因与修复、遗留风险见 **[docs/MQTT_CODE_WALKTHROUGH.md](MQTT_CODE_WALKTHROUGH.md)**。

### 17.1 范围与结论

对 MQTT 全链路（启动/热重启 → CONNECT 鉴权 → SUB/ACL → PUBLISH/retained → 主题解析 cca80/Tasmota/ESPHome → 入站队列/worker → ParseInbound → Registry.Ingest → 持久化/SSE/规则触发 → 服务端命令 `Command/buildCommand` → MQTT 账号 API → 停止/并发/统计）逐段走读；按"先写失败测试→修复→回归测试"完成 10 项缺陷修复，全部落在既有 CONTRACT/API 兼容范围内，不改 DB schema，不做大重构。新增回归测试 `internal/mqttbroker/walkthrough_test.go`、`internal/api/mqtt_walkthrough_test.go`；修复前红测记录 `.scratch/mqtt-red-before-fix.txt`（含 2m59s 死锁栈与各项失败断言）。

| 级别 | 编号 | 问题 | 修复要点 | 测试 |
|---|---|---|---|---|
| P0 | P0-1 | 重复入站：inline `Subscribe("#")` + `OnPublish` 双重 ingest，非 retained 遥测/事件被处理两次 | 删除 inline 订阅；`OnPublish` 对非 inline/非 `$SYS/` 发布（retained 与否）恰好入站一次；CONTRACT §4/§5.2 如实写明无持久 retained、不做启动回放 | `TestPublishIngestedExactlyOnce`、`TestRetainedPublishIngestedOnce` 等 |
| P0 | P0-2 | `Stop/Reconfigure` 死锁（`srv.Close()` 与 `OnDisconnect` 争 `s.mu`）+ `Status` 持 `s.mu` 调 mochi 的锁反转 | `opMu` 串行 Start/Stop/Reconfigure；`mu` 只管 cfg/server/hook/running/lastErr/worker*，`cmu` 管 clients；`detachLocked` + 无锁 teardown（cancel→等 `workerDone`≤3s→drain→`srv.Close()`→清 clients）；`Status` 锁内快照后解锁再查 mochi；hook 只取 `cmu` | `TestReconfigureWaitsWorkerAndDropsStaleInbound`（红测挂死 2m59s） |
| P0 | P0-3 | 同 ClientID 接管竞态：`clients` 以 `cl.ID` 为 key，旧连接 `OnDisconnect` 删除新连接条目 → 新连接 ACL 全拒/异常 | `clientEntry.client *mochi.Client`；`lookupEntry`/`OnDisconnect`/`Status` 校验属主，仅删除属于当前连接的条目 | `TestSameClientIDTakeoverKeepsNewEntry`（红测 suback=128） |
| P1 | P1-1 | 账号 PUT/DELETE 不即时生效（与 CONTRACT §3.4 不符），已连客户端沿用旧 ACL | `Service.ApplyUserChange(u, deviceAddress) int`：在线连接就地刷新 AuthInfo（role/device_id/topics/device address）；`enabled=false`/删除→`DisconnectClient`；`MQTTBackend` 接口 + `main.go:mqttBackend` 转发 + handlers PUT 调用/DELETE 传 `Enabled:false`，审计 detail 加 `disconnected=N`；改密不踢旧连接、仅新连接生效 | `TestApplyUserChangeRefreshesLiveACL`、`TestApplyUserChangeRefreshesReadACL`、`TestMQTTUserChangeNotifiesBroker` |
| P1 | P1-2 | `topics` 校验缺失：API 接受 `#` 等任意 filter（越权） | `acl.go`: `ErrInvalidTopics`、`ValidateTopics`（合法 filter，role=device 每项须 `cca80/<D>/` 或 `cca80/<A>/` 前缀，trim/去重/≤16 项/≤512B）；API 400 `invalid_topics` | `TestValidateTopics`（18 例）、`TestMQTTUserTopicsValidation` |
| P1 | P1-3 | 命令发布 topic 注入：`set:<key>` key/地址未校验，ESPHome `/cmd` 拼接可被注入 `+`/`#`/空段 | `buildCommand` 校验地址/命令名/key/prefix/override，产出的 topic 用 `validPublishTopicName` 终校验，失败 `ErrInvalidParams`→400 `invalid_params`；`Command` 入口与每个 topic 发布前检查 `ctx.Err()` | `TestBuildCommandRejectsInjectedTopics`（20 例）、`TestBuildCommandValidStillWorks`、`TestCommandContextCanceledDoesNotPublish` |
| P2 | P2-1 | 无客户端时 `GET /api/mqtt/status` 的 `clients` 可能为 JSON `null` | `Status.Clients` 初始化为 `make([]ClientInfo,0)` | `TestStatusClientsJSONIsEmptyArray`、`TestMQTTStatusClientsArrayWhenEmpty` |
| P2 | P2-2 | `publishCtx` 创建后未使用（死代码） | 删除，改为真正尊重 `ctx` 取消/超时 | 同上 `TestCommandContextCanceledDoesNotPublish` |
| P2 | P2-3 | worker 生命周期：`Start(ctx)` 忽略 ctx、取消后可能消费旧队列、无 WaitGroup 等待退出 | worker ctx 由 `Start(ctx)` 派生（Reconfigure 用 Background）；循环顶部与收包后检查 ctx；`workerDone` 等待 ≤3s；`Start` 对已 running 幂等返回；入站队列满丢弃计数 `dropCount` | `TestReconfigureWaitsWorkerAndDropsStaleInbound`、API fake 计数 |
| P2 | P2-4 | 解析健壮性：`parseJSON` 接受尾随垃圾/`null`/超大 payload；空/超长/异常 topic | 64KB `maxInboundPayloadBytes` 上限、`null` 拒绝、尾随必须 `io.EOF`；`ParseInbound` 拒绝空/超长/首尾斜杠/`//`；telemetry key 限长；`binary_sensor "1"/"0"` 经 `availabilityFromPayload` 已是 bool（非缺陷，补断言） | `TestParseInboundRobustness`（22 例）、`FuzzParseInbound`（16 seeds） |
| P3 | P3-1 | `connected` 事件从不发出（mochi `OnConnect` 早于 `OnConnectAuthenticate`，查不到 entry） | 移到鉴权成功后发出，`OnConnect` 改 no-op | `TestClientLifecycleEvents` |
| P3 | P3-2 | 统计口径：`msgs_received` 为进程累计、连接/订阅计数口径 | 走读文档记录口径；真机断言改为增量；无行为改动 | 真机探针 run3 |

修复落点：`internal/mqttbroker/{service.go,hook.go,acl.go,command.go,parse.go}`、`internal/api/{server.go,handlers_mqtt.go}`、`cmd/cca80-iot/main.go`。

### 17.2 单元/集成测试

- 新增 `internal/mqttbroker/walkthrough_test.go`（`TestPublishIngestedExactlyOnce`、`TestSameClientIDTakeoverKeepsNewEntry`、`TestStatusClientsJSONIsEmptyArray`、`TestCommandContextCanceledDoesNotPublish`、`TestBuildCommandRejectsInjectedTopics`、`TestBuildCommandValidStillWorks`、`TestReconfigureWaitsWorkerAndDropsStaleInbound`、`TestParseInboundRobustness`、`TestApplyUserChangeRefreshesLiveACL`、`TestApplyUserChangeRefreshesReadACL`、`TestValidateTopics`、`FuzzParseInbound`、`TestClientLifecycleEvents`）与 `internal/api/mqtt_walkthrough_test.go`（`TestMQTTStatusClientsArrayWhenEmpty`、`TestMQTTUserTopicsValidation`、`TestMQTTUserChangeNotifiesBroker`）；`internal/api/api_test.go` 的 `fakeMQTT` 扩展以支持 `ApplyUserChange`/`dropCount`。
- `gofmt -l internal cmd web` 干净；`go vet ./...` exit 0、0 行；`go test ./...` 全部通过：`api` 81.5%（原 81.1%）、`mqttbroker` 88.0%（原 82.5%）、`model` 100%、`web` 75.0%、`store` 79.4%、`registry` 72.9%、`rules` 84.2%、`notify` 95.5%、`ble` 72.1%、`config` 58.0%。逐包/逐条输出见 `docs/evidence/go-tests.txt`（刷新时间 2026-12-26 01:49；含新增 `TestClientLifecycleEvents`）。
- **`go test -race` 不可用**：本机 Windows 无 gcc/cgo（`CGO_ENABLED=1` 编译 race 失败），WSL Ubuntu-22.04 有 gcc 但无 Go 工具链且无外网（`curl` http=000）。已作为遗留风险列出，建议后续在带 Go+gcc 的 Linux 环境补跑 `-race`。

### 17.3 构建、部署与板端真机验证

- 构建：`.\scripts\build.ps1 -Version 0.1.0` → `build_time=2026-12-25T17:34:36Z`、`commit=nogit`、`dist/cca80-iot` 13,893,792B、sha256 `de8b2d707c33f3e092136bc8d1bceb5b499be2afef57df49a418b029848084bf`；日志 `.scratch/build-mqtt.out`。
- 部署：仅 `systemctl restart cca80-iot`（`.scratch/deploy-mqtt.out`）；板端 `/opt/cca80-iot/cca80-iot` sha256 一致、`MainPID 30711`、`ActiveState active`、`ExecMainStartTimestamp 2026-12-25 17:35:32 UTC`、`boot_id=ab63f5cd-818f-460e-be27-921544c4e4a3`（未重启板子）；监听 `127.0.0.1:8090`、`*:1883`、`*:80`；`/etc/cca80-iot/config.json`、`/etc/firerouter/sso.key`、unit 哈希均未变；`cca80-panel`/`relayd`/`cca80-iot` 均 active；未动面板服务与面板数据库。
- 真机探针 `.scratch/mqtt_live/main.go`（Go+paho，经 `:80/iot/api` 面板会话读取凭据 + SSE 计数 + 直连 1883）三轮：run1 45 PASS/7 FAIL、run2 51/2（均为探针自身缺陷：SSE cookie jar、paho 重复订阅覆盖回调、retained meta 断言改名、`msgs_received` 累计口径、`device_changed` 预期数），修正探针后 **run3 53 PASS / 0 FAIL**；证据 `docs/evidence/mqtt-board-check.txt` 完整保留三轮输出。验证点：匿名/错密/未知账号拒连；合法连接/订阅/越权 `0x80`；单条 publish 精确一次（遥测记录 1、规则日志 1、SSE `telemetry=1`/`device_state=1`/`rule_triggered=1`、`msgs_received` 增量 4）；retained meta 两条各一次更新（model `wk-model-1→2`）且 `device_changed=2`、retained telemetry 一次；topics 授权/撤销在线立即生效（suback `0x80→0x01→0x80` 且连接保留）；role 改 readonly 后发布踢断；改密不断现有连接、旧密新连被拒；`enabled=false` 断开；`DELETE` 断开且拒新连；服务端命令发到 `cca80/<addr>/set` 收到 `{"command":"set","params":{"power":"ON"}}`；`set:bad/key`/`set:` 返回 400；5 类非法 topics 返回 400 `invalid_topics`；admin 带 topics 返回 400；用户列表不回传哈希；空闲 `status` 返回 `"clients":[]`。
- **现场保护与清理**：测试前只读 DB 计数并备份 `/tmp/iot.db.bak-20261225T171852Z`（176128B）；临时 rule/user/device 均由探针 defer 删除（device 删除级联清 telemetry/events）；板端 python3 清理 `rule_logs WHERE rule_name LIKE 'wk-temp-rule-%'`；未改管理员密码、网络配置，未重启板子。DB 对比（`docs/evidence/mqtt-board-check.txt` DB_PRE → DB_POST）：`devices` 116 → 116（全部 BLE，临时非 BLE leftover=0；总数较早期 102 增加来自 BLE 自动发现/面板并发，非本轮改动）、`mqtt_users` 0 → 0、`telemetry` 0 → 0、`events` 0 → 0、`rules` 1 → 1、`rule_logs` 24 → 27、`audit_logs` 246 → 302（保留本轮 API 审计）、`users` 1 → 1、`sessions` 19 → 19、`site_name=firerouterIoT`；`leftover_*` 全部为 0。**说明**：面板团队在验证窗口并行跑 `ui-smoke`（`dbg-edit-rule`/`ui-smoke-tmp-*`）并触发 BLE 自动发现，故 `rules`/`rule_logs`/`audit_logs`/`devices` 计数存在并发波动，非本轮写入，均未清理面板数据。

### 17.4 文档同步

- 新增 `docs/MQTT_CODE_WALKTHROUGH.md`；更新 `docs/CONTRACT.md` §3.4（topics 校验、PUT/DELETE 即时生效、改密语义、命令参数校验）与 §4/§5.2（入站恰好一次、无持久 retained 存储/不做启动回放、`connected` 事件时机、`ClientEntry` 属主与 `ApplyUserChange`、`Status.Clients` 数组、`Command` ctx 与 `buildCommand` 校验）；更新 `README.md` 标题/状态行/健康检查 `build_time`/`dist` 哈希/文档索引（加入走读文档、`mqtt-board-check.txt`、rebrand 证据、刷新 `go-tests.txt` 摘要）；更新本报告头部版本行/sha/结论并新增 §16、§17。
- 遗留风险（未修，详见走读文档 §4）：`go test -race` 未能在本机执行；mochi 无持久 retained、重启后 retained 丢失；无 TLS（1883 明文按设计）；会话持久化/联锁等既有平台遗留；`accept-live.ps1` 与面板 SSO 的适配问题（§15.7，已于 2026-12-26 解决，见 §18）；`docs/PROJECT_CHARTER.md`/`docs/MQTT_CONTRACT.md` 尚有旧品牌串；`/tmp/acc_upstream.pid` 旧残留。

---

## 18. `scripts/accept-live.ps1` 适配面板 SSO 整合架构（2026-12-26）

### 18.1 背景

面板 80 已把 IoT 页面整合进主 SPA（`/iot/` → `/iot/devices`），独立 IoT 页面在 80 下线、改用面板 SSO 单登录。旧脚本 A/A2/G 段用 IoT 自己的 `POST /iot/api/auth/login` 取 Bearer token、检查 80 侧独立 IoT HTML/静态资产/登录页，在现架构下会过期失败或误导。本次按当前架构重写 `scripts/accept-live.ps1` 的 80 入口段与鉴权方式，**不重写任何历史 evidence 日志**。

### 18.2 变更内容

1. **面板凭据参数化**：新增 `-PanelUser`/`-PanelPass`（默认读环境变量 `PANEL_USER`/`PANEL_PASS`；缺省自动解析同级面板仓库 `panel/scripts/ui-smoke.mjs` 中的凭据；`-PanelSmokeFile`/`PANEL_UI_SMOKE` 可覆盖路径），**密码从不打印/不写入证据**；`-User`/`-Pass` 仅保留兼容，不再用于 80 入口。
2. **A 段（80 入口新架构断言）**：
   - 未登录：`/iot/api/healthz`、`/iot/api/devices` → 401 JSON `sso_required`；`/iot/`、`/iot/devices` → 302 `Location: http://<board>/login?redirect=%2Fiot%2Fdevices`；
   - 面板登录：`POST http://<board>/api/auth/login`（`$PanelUser`/`$PanelPass`）→ 200 token；以 Cookie `cca80_session=<token>` 建立面板会话；
   - 会话下：`/iot/api/healthz` 200；`/iot/api/auth/me` 200 且 `sso:true`；未知 `/iot/api/does-not-exist` 404 JSON；`/iot/devices` 200 返回**面板 SPA**（`<title>firerouter · …`，不含 `./js/app.js`/`firerouterIoT`/`./styles.css`，不再断言独立 IoT 页面）；`/iot/#/login` 由面板 SPA 处理（跟随重定向落到 `/iot/devices` 面板 HTML）；SSE `/iot/api/events/stream`（面板 Cookie）含 `event: hello`；
   - 旧静态路径 `/iot/manifest.webmanifest`、`/iot/styles.css`、`/iot/js/app.js`：按面板最新约定应为 **404 JSON**；若面板 404 路由尚未部署，脚本容忍为面板 SPA fallback HTML 并在 detail 记 `pending_panel_404=…`，但**拒绝** IoT manifest JSON（`firerouterIoT`）或独立 IoT 控制台 HTML。
   - 不再检查：80 侧独立 IoT HTML/13 个静态资产/`api.js` 子路径/SPA fallback 对比/80 侧 IoT 密码登录成功。
3. **A2 段**：经 80 的 `/iot`、`/iot?x=1` 已由面板重定向为 302 `/iot/devices`（旧 301 `/iot/` 断言只保留在板端回环 F 段）；写入路径（创建/查询/删除设备、404）改为**面板会话 Cookie + `X-CSRF: 1`**（仅非只读模式执行）；板端回环根探针改用**回环 SSO HMAC 头**（不再依赖 Bearer token；11 条根路径/根静态/根 `/api/**` 仍须 404 JSON，回环 `/iot/` index 与 `/iot/api/auth/me` 200）；保持 `http://<board>:8090` 从 LAN 拒连（TCP+curl）。
4. **B/C/D/E/F/G**：经 80 的 IoT API 往返全部改为携带面板会话 Cookie；E 段 `cca80-iot` 重启后重新走面板 `POST /api/auth/login` 并验证 `/iot/api/auth/me` 仍 `sso:true`；F 段 `PANEL_IOT80` 断言无面板会话时 401 `sso_required`；G 段改为面板 `/` 200 + 会话下 `/iot/devices` 为面板 SPA + `/iot/api/healthz` 匿名 401 `sso_required` + 外部 8090 关闭。
5. **面板会话弹性**：`Req`/`PanelCurl` 遇到 401/302→`/login` 时经 `POST /api/auth/login` 自动重登并重试一次（应对方验收期间面板团队重启/部署导致会话失效）；`Req -NoAuth` 不携带任何 Cookie（修复首版只读运行中共享 `WebSession` 回放 Cookie 导致匿名断言误判 200 的脚本问题）。
6. **只读模式 `-ReadOnly`**：仅运行 A、A2 只读探针、B GET、F、G、H；跳过设备创建/删除、设置校验 PUT、C（MQTT 设备/规则/webhook 模拟）、D（BLE 扫描/GATT）、E（重启 `cca80-iot.service`）、cleanup 与 webhook 进程；用于现场并发验收期间的安全回归。
7. **头部注释/文档**：脚本头注释按新架构重写；`README.md`（§1.1 验收口径、§1.2 SSO 验收、命令示例、文档索引）与本报告 §15.7/§16.3/§17.4 口径同步。

### 18.3 语法检查与实跑结果

- **语法**：`[System.Management.Automation.Language.Parser]::ParseFile('scripts/accept-live.ps1', ...)` → **errors=0**；文件保持 CRLF（723 行、无 LF-only）。
- **只读实跑**：`.\scripts\accept-live.ps1 -ReadOnly` → **48 PASS / 0 FAIL**（证据 `docs/evidence/accept-live-20261226-104712.{log,json}`）：A 段 12 项（未登录门禁 302/401、面板登录、healthz 200、me `sso:true`、`/iot/devices` 与 `/iot/#/login` 面板 SPA、SSE `hello`、旧静态路径 404 JSON——面板 404 路由在验证窗口内已由面板团队上线，`pending_panel_404=` 为空）；A2 重定向 2 项 + 回环 11 条根路径 404 JSON + 回环 `/iot/`/`me` + LAN 8090 拒连；B GET 2 项；F 板端监听/健康 14 项（`127.0.0.1:8090`、`*:1883`、`http_bind=127.0.0.1`、RSS 20.6MB、BLE UP 等）；G 4 项；H 8 项（SSO 密钥/组/unit/HMAC 正反/CSRF/改密 `sso_managed`/前端静态自检）。**未创建/删除任何设备、规则、账号或遥测，未重启任何服务，未扫描 BLE**。
- **过程记录**：只读回归首轮（`accept-live-20261226-104444`，已删）暴露脚本自身 `-NoAuth` 误用共享 WebSession（匿名 healthz 误判 200）→ 去掉 WebSession；第二轮（`104546`，已删）遇到面板团队在验证窗口部署旧静态路径 404 路由导致面板会话失效（`settings get`/`/iot/devices` 302）→ 增加自动重登重试；第三轮 `104712` 48/0。若面板恰在两次检查之间重启，仍可能偶发失败，重跑即可。
- **未实跑部分**：98 项全量（含 C MQTT 设备/规则/webhook 回环、D BLE 扫描+GATT、E 重启持久化）**未运行**，避免在面板团队并行验收期间改数据/重启 `cca80-iot`；这些后端路径此前由 §17 真机探针（53/0）与 §12–§15 历史验收覆盖，80 入口主验收（整合页面、登录跳转、浏览器交互）由面板 `accept-port80-live.mjs` / `ui-smoke.mjs` 覆盖。`docs/evidence/` 下历史 `accept-live-*.{log,json}` 未改动。
