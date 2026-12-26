# cca80-iot MQTT 设备契约（面向固件开发者）

> 版本 v0.1（2026-12-25）。本文档描述板载 MQTT Broker 的连接参数、账号与 ACL 权限、三种设备风格（`cca80` / `tasmota` / `esphome`）的主题布局、消息格式、QoS/保留/LWT 约定、自动注册与命令下发规则。后端内部实现以 `docs/CONTRACT.md` §4 为准；本文档面向设备固件与对接方。

## 1. 连接参数

| 项 | 值 | 说明 |
|---|---|---|
| 协议 | MQTT 3.1.1 / 5.0（TCP） | 不提供 TLS / WebSocket |
| 地址 | `0.0.0.0:1883`（板端） | 可在控制台「设置 → MQTT」修改绑定地址与端口 |
| 端口 | `1883`（默认） | 验收测试不要占用真实 1883 端口 |
| 鉴权 | 用户名 + 密码 | **匿名连接一律拒绝**（CONNACK not authorized，返回码 5） |
| ClientID | 设备自取 | 建议与设备命名空间（address）一致，如 `esp32-1` |
| Keepalive | 建议 30–60s | 掉线后网关按离线超时判定离线 |
| Clean Session | 设备侧建议 `true` | 网关重启后通过保留消息回放 meta / availability |

最小连接示例（paho Go）：

```go
opts := mqtt.NewClientOptions().
    AddBroker("tcp://192.168.1.253:1883").
    SetClientID("esp32-1").
    SetUsername("dev-esp32-1").
    SetPassword("<密码>").
    SetCleanSession(true)
```

Arduino / ESPHome 等客户端的配置片段见 §5。

## 2. 账号与 ACL 权限

账号在网关控制台「设置 → MQTT → 账号管理」或通过 HTTP API 创建。角色分三类：

| 角色 | 发布（write）权限 | 订阅（read）权限 |
|---|---|---|
| `admin` | `cca80/#` 全部可写 | `cca80/#`、`$SYS/#` 只读 |
| `device`（绑定 `device_id=D`，`address=A`，A 缺省=D） | 仅 `cca80/<D>/#`、`cca80/<A>/#` | 仅 `cca80/<D>/#`、`cca80/<A>/#`；账号 `topics` 中列出的额外过滤器 |
| `readonly` | 仅可发布 `cca80/ping` | 仅可订阅 `cca80/#` |

规则细节：

- 匿名（用户名为空）、密码错误、未知用户、禁用账号一律拒绝。
- 设备账号**不能**访问其他设备命名空间；通配符订阅不能绕过 ACL：`cca80/#`、`cca80/+/telemetry` 等跨命名空间过滤器会被 SUBACK 拒绝（返回码 `0x80`）。
- 设备账号不可订阅 `$SYS/#`。
- `cca80/discovery`、`cca80/gateway/#` 仅 admin 可写；设备侧不要向这些主题发布。
- 额外放行的 `topics` 过滤器必须位于 `cca80/<D>/...` 或 `cca80/<A>/...` 前缀之下。

## 3. 通用约定

- **QoS**：遥测 / 状态 / 事件建议 QoS 0；availability、meta、命令结果可用 QoS 1；命令下发由网关以 QoS 1 发出，`retain=false`。
- **保留消息（Retain）**：
  - `availability`（在线状态）、`meta`（设备元数据）必须发布为 **retain=true**。
  - 遥测、事件、命令结果**不要** retain。
  - 网关启动时会回放已保留的 meta / availability 以恢复设备状态；设备重发 meta 时直接覆盖即可。
- **LWT（遗嘱）**：设备应在 CONNECT 中设置 Will Topic 为自己的 availability 主题、Will Payload 为离线值，意外断电时网关自动收到离线状态。
- **载荷编码**：JSON 使用 UTF-8；标量遥测可为纯文本数字 / `true` / `false` / 字符串。
- **消息大小**：单条载荷建议 ≤ 4 KB；遥测周期不短于 1s；不要在循环里高频发布。
- **时间戳**：设备消息不带时间戳，网关以接收时间为准（Unix 毫秒）。

## 4. 设备风格与主题布局

设备由注册时的 `address`（MQTT 命名空间，下文记作 `<addr>`）与 `style` 决定主题布局。风格在网关侧按主题解析，与设备已注册记录无关。

### 4.1 `style=cca80`（自研 ESP32 规范，默认）

| 方向 | 主题 | 载荷 | 说明 |
|---|---|---|---|
| 设备→网关 | `cca80/<addr>/availability` | `online` / `offline`（或 `1` / `0`） | 在线状态，**retain**，建议同时配置 LWT |
| 设备→网关 | `cca80/<addr>/status` | 同上 | availability 别名主题 |
| 设备→网关 | `cca80/<addr>/meta` | JSON，见下 | 设备元数据，**retain** |
| 设备→网关 | `cca80/<addr>/telemetry` | JSON 对象 | 周期遥测，逐键上报 |
| 设备→网关 | `cca80/<addr>/telemetry/<key>` | 标量文本 | 单键遥测 |
| 设备→网关 | `cca80/<addr>/state` | JSON 对象 | 状态合并（逐键按遥测处理） |
| 设备→网关 | `cca80/<addr>/event` | JSON `{"name":"<事件名>","data":{...}}` | 事件 |
| 设备→网关 | `cca80/<addr>/event/<name>` | JSON `{"data":{...}}` | 具名事件 |
| 设备→网关 | `cca80/<addr>/result` | JSON `{"command":"<命令>","ok":true,"message":"..."}` | 命令执行结果 |
| 网关→设备 | `cca80/<addr>/set` | JSON `{"command":"<命令>","params":{...}}` | 下发命令 |
| 网关→设备 | `cca80/<addr>/set/<key>` | 标量文本 | 按属性设置（标量值） |

**遥测值格式**：JSON 对象每个键的值可以是：

- 数字 / 布尔 / 字符串；
- 或包装对象 `{"value": <标量>, "unit": "<单位>"}`，网关解包出值与单位。

示例：

```json
{
  "temperature": {"value": 23.4, "unit": "°C"},
  "humidity": 51,
  "battery": 87,
  "rssi": -58,
  "power": true
}
```

**meta JSON Schema**：

```json
{
  "name": "客厅温湿度",
  "model": "ESP32-DevKit",
  "vendor": "自研",
  "firmware": "1.2.0",
  "room": "客厅",
  "capabilities": [
    {"key": "temperature", "kind": "sensor", "unit": "°C"},
    {"key": "humidity",    "kind": "sensor", "unit": "%"},
    {"key": "power",       "kind": "binary", "writable": true, "options": ["ON", "OFF"]}
  ]
}
```

`capabilities` 字段：`key`（属性键）、`kind`（`sensor` / `binary` / `enum` / `number` / `text` / `button`）、`unit`、`command`（对应命令名，缺省 `set`）、`writable`、`options`（枚举可选值）、`label`。

**事件示例**：

```
topic:   cca80/esp32-1/event
payload: {"name":"button","data":{"button":1}}
```

**命令结果示例**：

```
topic:   cca80/esp32-1/result
payload: {"command":"set","ok":true,"message":"applied"}
```

**命令下发示例**（网关→设备）：

```
topic:   cca80/esp32-1/set
payload: {"command":"set","params":{"power":"ON"}}
```

标量属性：

```
topic:   cca80/esp32-1/set/brightness
payload: 55
```

### 4.2 `style=tasmota`（Tasmota 设备）

| 方向 | 主题 | 载荷 | 说明 |
|---|---|---|---|
| 设备→网关 | `tele/<addr>/STATE` | JSON | 周期状态遥测 |
| 设备→网关 | `tele/<addr>/SENSOR` | JSON | 传感器遥测 |
| 设备→网关 | `tele/<addr>/LWT` | `Online` / `Offline` | 在线状态（LWT） |
| 设备→网关 | `stat/<addr>/RESULT` | JSON | 命令执行结果 / 状态合并 |
| 网关→设备 | `cmnd/<addr>/POWER` | `ON` / `OFF` | 开关控制 |
| 网关→设备 | `cmnd/<addr>/<CMD>` | 标量文本 | 其他 Tasmota 命令 |
| 网关→设备 | `cmnd/<addr>/STATUS` | 空 | 读取状态（`read` 命令） |

键名标准化（网关自动拍平嵌套 JSON 并改名）：

| Tasmota 键 | 网关键 |
|---|---|
| `TEMP` | `temperature` |
| `HUM` | `humidity` |
| `RSSI` | `rssi` |
| `POWER` / `POWER1..N` | `power` |
| `ENERGY.Power` | `power_w` |
| `ENERGY.Voltage` | `voltage` |
| `ENERGY.Current` | `current` |

`tele/<addr>/STATE` 示例：

```json
{"TEMP":24.5,"HUM":52,"RSSI":-58,"POWER":"ON","ENERGY":{"Power":12.3,"Voltage":220}}
```

命令映射：

- `set` + `params.power`（或 `params.state`）→ `cmnd/<addr>/POWER`，载荷 `ON` / `OFF`（`true`/`on`/`1` → `ON`）。
- `set` + 单个其他参数 → `cmnd/<addr>/<参数名大写>`，载荷为参数值文本。
- `read` → `cmnd/<addr>/STATUS`，载荷为空。

### 4.3 `style=esphome`（ESPHome 设备）

主题前缀 `<prefix>` 取设备注册的 `address`（或 `config.topic_prefix`）。

| 方向 | 主题 | 载荷 | 说明 |
|---|---|---|---|
| 设备→网关 | `<prefix>/sensor/<key>/state` | 标量文本 | 传感器遥测 |
| 设备→网关 | `<prefix>/binary_sensor/<key>/state` | `ON` / `OFF` | 布尔量（→ bool） |
| 设备→网关 | `<prefix>/switch/<key>/state` | 标量文本 | 开关状态 |
| 设备→网关 | `<prefix>/light/<key>/state` | 标量文本 | 灯状态 |
| 设备→网关 | `<prefix>/status` | `online` / `offline` | 在线状态 |
| 设备→网关 | `<prefix>/<component>/<key>/availability` | `online` / `offline` | 组件级可用性 |
| 网关→设备 | `<prefix>/switch/<key>/command` | 标量文本 | 开关下发 |
| 网关→设备 | `<prefix>/light/<key>/command` | 标量文本 | 灯 / 亮度下发 |

命令映射：`set` 的每个参数键生成一条命令主题；键名含 `light` / `brightness` 归入 `light` 组件，其余归入 `switch`。可在设备 `config.command_topics` 中按 `参数键 → 完整 topic` 覆盖。ESPHome 风格不支持 `read` 命令。

示例：参数 `{"light_led":"ON","switch_fan":"OFF"}` →

```
<prefix>/light/light_led/command  → ON
<prefix>/switch/switch_fan/command → OFF
```

## 5. 固件配置片段

### 5.1 ESPHome（MQTT 组件）

```yaml
mqtt:
  broker: 192.168.1.253
  port: 1883
  username: dev-esp32-1
  password: "<密码>"
  client_id: esp32-1
  topic_prefix: esp32-1
  birth_message:
    topic: esp32-1/status
    payload: online
    retain: true
  will_message:
    topic: esp32-1/status
    payload: offline
    retain: true

sensor:
  - platform: dht
    pin: GPIO4
    temperature:
      name: "Temperature"
      id: temperature
    humidity:
      name: "Humidity"
      id: humidity

binary_sensor:
  - platform: gpio
    pin: GPIO5
    name: "Door"
    id: door

switch:
  - platform: gpio
    pin: GPIO12
    name: "Relay"
    id: relay
```

> 对应网关侧建议注册为 `style=esphome`、`address=esp32-1`。

### 5.2 Tasmota（控制台 → Configuration → MQTT）

| 项 | 值 |
|---|---|
| MQTT Broker | `192.168.1.253` |
| Port | `1883` |
| User | `dev-esp32-1` |
| Password | `<密码>` |
| Client | `esp32-1` |
| Topic | `esp32-1`（Full Topic `tele/%topic%/%prefix%` 等默认布局即可） |

等价 `user_config` 片段：

```h
#define MQTT_HOST            "192.168.1.253"
#define MQTT_PORT            1883
#define MQTT_USER            "dev-esp32-1"
#define MQTT_PASS            "<密码>"
#define MQTT_TOPIC           "esp32-1"
```

### 5.3 自研 cca80 风格（Arduino 伪代码）

```cpp
pubClient.publish("cca80/esp32-1/availability", "online", true);  // retain
pubClient.publish("cca80/esp32-1/meta", metaJson, true);         // retain

// 周期遥测
String tele = "{\"temperature\":23.4,\"humidity\":51,\"battery\":87,\"rssi\":-58}";
pubClient.publish("cca80/esp32-1/telemetry", tele.c_str(), false);

// 订阅命令
pubClient.subscribe("cca80/esp32-1/set");
pubClient.subscribe("cca80/esp32-1/set/#");

// 收到命令后回复 result
pubClient.publish("cca80/esp32-1/result", "{\"command\":\"set\",\"ok\":true}", false);
```

## 6. 自动注册与 capabilities

- 当网关「自动注册」开启时，未知 `<addr>` 上报遥测 / meta / 事件 / 可用性后，网关自动创建设备记录（ID `mqtt-<addr>`），风格按主题推断（`cca80` / `tasmota` / `esphome`）。
- 自动注册时网关按已知键推断能力：`temperature`（°C）、`humidity`（%）、`battery`（%）、`rssi`（dBm）、`power` / `power_w`（W）、`voltage`（V）、`current`（A）、`switch` 等。
- 完整能力清单请通过 `meta` 消息的 `capabilities` 上报；已注册设备以控制台记录的 `style` 为准做出站命令映射。

## 7. 命令与结果约定

- 网关命令为「发布即返回」：发布到设备主题后即视为已下发，设备异步执行并通过 `result` / `RESULT` 主题回传结果。
- 命令载荷统一为 JSON `{"command":"<命令>","params":{...}}`；标量属性命令使用 `set:<key>` 形式，主题后缀为键名、载荷为标量文本。
- 设备回复结果必须包含 `command`（对应命令名）与 `ok`（布尔）；`message` 可选。
- 不被当前风格支持的命令，网关返回 `unsupported_command`；参数缺失或非法返回 `invalid_params`。

## 8. 限流与消息大小建议

| 项 | 建议值 |
|---|---|
| 遥测周期 | ≥ 1s（默认 3s） |
| 单条载荷 | ≤ 4 KB |
| 保留消息 | 仅 availability / meta |
| 事件频率 | 按钮 / 告警类事件按需发布，不要循环刷屏 |
| 重连退避 | 断线后 1s 起指数退避，上限 60s |

## 9. 排错

| 现象 | 排查方向 |
|---|---|
| 连接立即被拒（CONNACK 5） | 检查用户名 / 密码是否正确、账号是否被禁用；确认没有留空用户名（匿名被拒） |
| 订阅成功但收不到命令 | 确认订阅的是自己命名空间下的命令主题；跨命名空间 / 通配符订阅会被 ACL 拒绝（SUBACK `0x80`） |
| 发布遥测后网关看不到设备 | 检查主题前缀与风格是否匹配；JSON 是否合法；载荷是否被错误 retain |
| 设备状态一直离线 | 检查 availability 主题 / LWT 是否设置；遗嘱 payload 是否为 `online` / `offline`；网络是否断线 |
| 命令下发后设备无响应 | 对照 §4 检查命令主题与载荷格式；设备是否订阅了 `set` / `cmnd` / `command` 主题；设备是否回发了 `result` / `RESULT` |
| 元数据（名称 / 房间 / 能力）不显示 | 确认 `meta` 消息为 retain=true、JSON 合法；`capabilities` 键名符合 §4.1 |
