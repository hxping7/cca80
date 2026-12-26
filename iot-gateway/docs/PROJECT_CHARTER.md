# CC-A80 自研 IoT 网关 — 立项书

- 项目代号：`cca80-iot`（待定）
- 立项日期：2026-12-25
- 项目位置：`E:\work\cca80\iot-gateway`
- 目标设备：CC-A80 / Cubieboard4，Armbian 27.02 trixie minimal，Linux `6.12.123-legacy-sunxi`（armhf），2GB RAM / 8GB eMMC（根分区约 1.3G 已用）
- 状态：**立项完成；首批协议已确认：WiFi/MQTT + 蓝牙（BLE）；进入 P0/P1 开发（2026-12-25）**

## 1. 背景与定位

管理面板（`E:\work\cca80\panel`，`http://192.168.1.253:8080`）已经具备系统状态、设备配置、代理、网站、音乐等能力。
本项目将**智能家居/IoT 网关**独立立项：在 CC-A80 上自研一个本地优先、轻量、可扩展的 IoT 网关，
管理协议接入、设备模型、自动化规则与本地控制，不引入 Home Assistant / Zigbee2MQTT / Node-RED 作为核心运行平台。

网关独立运行，管理面板可作为展示入口（外链/iframe）或通过网关 API 集成；两者互不阻塞发布，也不共享进程与数据库。

## 2. 目标（P1 必须达成）

1. 在 CC-A80 上以单个 Go 二进制/独立 systemd 服务运行，armv7 免 CGO，常驻 RSS 目标 ≤ 50MB（基础 MQTT/WiFi 模式争取 ≤ 30MB）。
2. 内置 MQTT Broker（监听内网/管理地址可配置端口，带账号与 ACL）或等价本地接入层；支持 ESPHome/Tasmota/自研 ESP32 等 MQTT 设备接入。
3. 统一设备模型：设备注册、房间、协议、能力/属性、在线状态、遥测、命令、事件、最后上报时间。
4. 场景与自动化规则引擎：定时、阈值、状态变化、事件条件；支持动作（控制设备、通知、延时/取消）；规则本地持久化与执行日志。
5. 独立轻量 Web 控制台：设备列表与实时状态、设备控制、配对/接入、场景与自动化编辑、规则日志、网关设置。
6. 本地数据留存：SQLite 存储设备/规则/配置/遥测（保留周期与上限可配，避免写爆 eMMC）。
7. 鉴权与安全：控制台登录；MQTT 账号/ACL；敏感操作日志；API 只监听管理/内网接口。
8. 不破坏现有管理链路：不改动 `192.168.1.253/24`、relayd、netplan/networkd 正式配置；网关故障不影响 SSH/管理面板。

## 3. 非目标（明确不做）

- 不做 Home Assistant / Zigbee2MQTT / Node-RED / 云平台依赖。
- 不在第一版做 Matter/Thread Border Router、本地视频 NVR/转码、离线语音识别、本地大模型。
- 不要求从零实现全部底层协议栈：MQTT、BLE、Zigbee 串口/ZNP/EZSP、Modbus 等可使用轻量协议库或芯片协议文档，但网关核心、物模型、规则引擎、配对流程、API/UI 自研。
- 不把 IoT 设备直接暴露到公网；远程访问走已有 NatHub/WireGuard 或用户自建 VPN。
- 不改动当前管理面板既有业务逻辑（除非后续明确要求把网关入口加到面板）。

## 4. 总体架构

```
              ┌─────────────────────────────────────────────┐
              │            cca80-iot (Go, armhf)             │
              │                                             │
  Web UI ────▶│  HTTP API / SSE / 静态前端（内嵌）            │
  (8090)      │                                             │
              │  Device Registry / 物模型 / 房间 / 标签       │
  MQTT 设备 ─▶│  Embedded MQTT Broker + ACL                  │
  (1883/可配) │  Adapter Manager                             │
              │   ├─ MQTT/WiFi Adapter                       │
              │   ├─ BLE Adapter (BlueZ D-Bus)               │
              │   ├─ Zigbee Adapter (USB 串口协调器)          │
              │   └─ RS485/Modbus Adapter (USB 串口)          │
              │                                             │
              │  Rule / Scene Engine（ECA + 定时 + 滞回）     │
              │  Notifier（ntfy / webhook / 邮件可选）         │
              │  Store（SQLite + 保留策略）                   │
              └─────────────────────────────────────────────┘
```

### 4.1 运行形态

- 项目目录（开发）：`E:\work\cca80\iot-gateway`
- 板端安装目录：`/opt/cca80-iot/`（二进制）
- 数据目录：`/var/lib/cca80-iot/`（SQLite、配置、日志；后续可配置到 USB 盘）
- systemd 服务：`cca80-iot.service`（独立于 `cca80-panel.service`、`relayd.service`）
- 默认 HTTP 端口：`8090`（**实施现状 2026-12-25**：仅绑定回环 `127.0.0.1:8090`，且只挂载 `/iot/`，作为管理面板 80 端口 `/iot/` 反代的上游——根路径 `/`、根级静态资源与根级 `/api/**` 一律 404 JSON，8090 上无独立控制台；控制台唯一入口 `http://192.168.1.253/iot/#/login`，`http://192.168.1.253:8090` 不对外；管理面板已迁至 80）
- MQTT 端口：`1883`（可配置；是否暴露到 `.253` 或单独监听地址待确认）
- 运行用户：专用低权限用户；需要访问串口/蓝牙/网络设备时通过受限规则或 `SupplementaryGroups` 授权，不默认 root 运行整个网关（具体实现 P0 定稿）。

### 4.2 技术选型基线

- 语言：Go（Windows 本机 Go 1.27.1 交叉编译 `GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0`）
- 存储：SQLite（免 CGO 驱动，具体库 P0 评估）
- 前端：独立轻量 Web 控制台（可复用现有面板的视觉风格/构建方式，但不与面板共享进程和数据库）
- 协议库：按需选择可维护的轻量库；禁止引入需 Docker/Node/Python 常驻的重型运行时

### 4.3 适配器接口草案（P0 定稿）

```go
type Adapter interface {
    Name() string
    Start(ctx context.Context) error
    Stop(ctx context.Context) error
    Discover(ctx context.Context) ([]DeviceCandidate, error)
    Command(ctx context.Context, deviceID string, cmd Command) error
}
```

设备事件通过统一 Event Bus 进入设备注册表、规则引擎和历史存储；适配器只负责协议转换。

## 5. 里程碑

### P0 — 立项与骨架（进行中）
- 定稿目录结构、数据模型、API 契约、适配器接口、端口与运行用户
- 初始化 Go module、配置加载、SQLite、HTTP API 骨架、登录鉴权、静态前端壳
- 建立 armhf 交叉编译脚本与 systemd 单元草案
- 验收：二进制能在板端启动并登录进入空控制台；不改动管理链路

### P1 — MQTT/WiFi + 蓝牙闭环（首批开发范围）
- 内置 MQTT Broker（账号/ACL）+ MQTT/WiFi 适配器
- 设备注册、遥测、控制、在线状态；自研 ESP32/ESPHome 测试设备接入
- **BLE 适配器**：通过板载 BCM4330 + BlueZ D-Bus 实现控制器状态、BLE 扫描、设备/广播发现与在线状态；能支持的标准 GATT 服务（如电量、环境传感）尽量读取；若 `hci0` 冷启动仍 DOWN，先尝试不重启板子的软件恢复（bluetooth 服务/驱动重载），仍不可用则 API/UI 如实返回不可用原因，并用仿真/单测覆盖适配器逻辑
- 场景/自动化规则引擎、通知、历史留存
- Web 控制台设备页、规则页、设置页
- 验收：测试设备上报 → 面板实时显示 → 规则触发控制/通知 → 重启后配置与设备仍在；RSS/磁盘增长达标；BLE 能返回真实状态/扫描结果（或明确阻塞原因与可复现证据）

### P2 — 多协议扩展（后续）
- Zigbee USB 协调器适配器（配对、传感器属性、开关/继电器控制）
- RS485/Modbus 适配器（USB-RS485，接传感器/继电器/电表）
- 验收：每类至少 1 个真实/仿真设备完成配对、上报、控制、离线检测

### P3 — 增强（可选）
- 历史曲线与用电统计、场景模板、地理围栏/手机在场（可选）
- 红外控制、摄像头快照入口、HomeKit/Matter 桥接评估
- 与 NatHub/管理面板集成入口（iframe/跳转/只读 API）

## 6. 网络与部署约束

- 当前 CC-A80 网络是 relayd 伪桥（`wlan0` 3 地址 STA 上行 + `br0` 含 `eth0/ccadummy0` + 固定管理地址 `192.168.1.253/24`）。
- relayd 仅代理 ARP/DHCP/单播；**mDNS/SSDP/Matter/Thread 等组播发现不可依赖**。
  - WiFi/MQTT 设备可直接通过现有 PHICOMM AP 连到网关固定地址的 MQTT 端口（单播），无需组播发现。
  - 若需要大量 WiFi IoT 设备或独立 IoT SSID：优先增加 USB WiFi 网卡或独立 AP + 交换机，不动当前 relayd/管理面。
  - Zigbee/BLE/RS485 适配器通过 USB 直连 CC-A80，不依赖 IP 组播。
- 严禁在调试/部署过程中重启板子或修改 relayd/netplan/networkd 正式配置；网络类实验必须可回滚并保留 IPv6 link-local 救援通道。
- 存储：根分区紧张；遥测默认保留 7 天/可配，日志轮转；后续把 SQLite/历史数据迁到 USB 盘。

## 7. 安全要求

- 控制台登录 + 会话过期；首次登录强制改默认密码。
- MQTT 禁止匿名，按设备/分组配置用户名、密码与 ACL；管理消息与设备消息分 topic 权限。
- 网关 HTTP/MQTT 只监听管理 IP 或明确配置的内网接口；不直接映射公网。
- 设备命令/规则修改执行审计日志；配置备份/恢复接口需鉴权。
- 串口/蓝牙访问最小权限；不把整个服务默认 root 暴露给网络请求。

## 8. 决策记录

已确认（2026-12-25）：
- **首批协议**：WiFi/MQTT + 蓝牙（BLE）；Zigbee/RS485 留到 P2。
- **硬件**：首批不新增 Zigbee/RS485 硬件；BLE 使用板载 BCM4330/BlueZ。
- **IoT 设备网络**：设备直接连现有 PHICOMM AP，通过单播访问网关固定管理地址 `192.168.1.253`（MQTT 端口 `1883` 可配置）；不动 relayd。
- **控制台形态**：独立 Web 控制台，端口 `8090`；管理面板暂不改动，后续可加跳转磁贴。（**实施现状 2026-12-25**：控制台**只**挂载在 `/iot/` 下，唯一入口为管理面板 80 端口的 `http://192.168.1.253/iot/#/login`；`cca80-iot` 的 HTTP 仅监听回环 `127.0.0.1:8090`，只是面板反代上游——根路径 `/`、根级静态资源与根级 `/api/**` 一律 404 JSON，8090 上的独立控制台已彻底移除。）
- **项目名/端口**：`cca80-iot`、HTTP `8090`（仅回环 `127.0.0.1:8090`，仅 `/iot/` 挂载）、MQTT `1883`（`0.0.0.0:1883`，对设备开放）。

仍待后续确认（不阻塞首批开发）：
- 后续是否增加独立 IoT AP/VLAN/USB WiFi 网卡；
- Zigbee USB 协调器、USB-RS485 的型号与采购时间；
- 是否需要在 `cca80-panel` 增加 IoT 网关跳转磁贴。

## 9. 验收指标（P1 基线）

- armhf 二进制独立启动、`systemctl status cca80-iot` active，不依赖外网即可运行
- 基础模式常驻 RSS ≤ 30–50MB；24h 空载无内存明显增长
- MQTT 匿名连接被拒绝，授权测试设备可上报/收命令
- 规则触发端到端延迟（本机 MQTT ↔ 网关）≤ 1s（不含设备侧）
- 重启/断电后设备、规则、配置不丢（SQLite 持久化）
- `relayd`、`192.168.1.253`、SSH、管理面板保持正常
- 单测 + 集成测试 + 真机（或本地仿真）验收报告齐全