# MQTT 业务流程代码走读与缺陷修复（MQTT_CODE_WALKTHROUGH）

- 仓库：`E:\work\cca80\iot-gateway`（Go module `cca80-iot`，Go 1.27.1；mochi-mqtt v2.7.9）
- 走读范围：`internal/mqttbroker/{service.go,hook.go,acl.go,parse.go,command.go}`、`cmd/cca80-iot/main.go`（MQTT 接线 / `mqttBackend`）、`internal/api/handlers_mqtt.go`、`internal/api/server.go`（`MQTTBackend` 接口）、`internal/registry/registry.go`（`Ingest` 及遥测/元数据/可用性/事件/命令结果分支）、`internal/rules/engine.go`（事件触发）、`internal/store/store.go`（MQTT 用户/认证/遥测/事件/规则日志）、`deploy/config`（`config.example.json`、`cca80-iot.service`）。
- 本轮部署二进制：`build_time=2026-12-25T17:34:36Z`，`13,893,792` 字节，sha256 `de8b2d707c33f3e092136bc8d1bceb5b499be2afef57df49a418b029848084bf`（与板端 `/opt/cca80-iot/cca80-iot` 一致；板端 `MainPID=30711`，`boot=2026-12-24 16:54:12` 未重启板子，仅重启 `cca80-iot.service`）。
- 结论：走读确认并修复 **10 项缺陷**（3 项严重 / 5 项高 / 2 项中，另有 2 项低风险一并记录），其中用户预判的 a–h 八类问题全部经**先写失败测试复现 → 修复 → 回归测试**验证；修复后 `go vet`、`gofmt`、全量 `go test` 通过，`internal/mqttbroker` 覆盖率 82.5% → **88.0%**，`internal/api` 81.1% → **81.5%**；板端真机 53 项检查 **53 PASS / 0 FAIL**（`docs/evidence/mqtt-board-check.txt`）。`go test -race` 在本机不可用（Windows Go 无可用 cgo 工具链，WSL 无 Go 且无法联网下载），见 §4.1。

---

## 1. 组件与调用关系

```
                         +------------------------------ cmd/cca80-iot/main.go ------------------------------+
                         | run(): st.GetSettings -> mqttbroker.New(cfg, auth, reg.Ingest, b.Publish, logger) |
                         |       sm.mqtt = mqttSvc; reg.RegisterAdapter(mqttSvc); api.Deps.MQTT = mqttBackend   |
                         |       mqttSvc.Start(ctx) ... shutdown: mqttSvc.Stop(ctx)                            |
                         +-----------------+-------------------------------------------+-----------------------+
                                           |                                           |
                (panel :80 /iot/api/* SSO) |                                           | TCP :1883 (0.0.0.0)
                                           v                                           v
  +------------------------ internal/api ------------------------+        +-------------- internal/mqttbroker ---------------+
  | handlers_mqtt.go  GET/POST/PUT/DELETE /api/mqtt/users         |        | Service (service.go)                            |
  |                   GET /api/mqtt/status                         |        |  - opMu: Start/Stop/Reconfigure 串行            |
  |                   -> MQTTBackend (api/server.go)               |        |  - mu: cfg/server/running/lastErr/worker*        |
  |                      main.go mqttBackend{svc *Service}          |        |  - cmu: clients map[string]*clientEntry          |
  | handlers_settings -> SettingsManager.Apply -> Reconfigure()    |        |  - inbound chan(256) -> worker -> handleInbound   |
  | sse.go handleSSE <- Bus.Subscribe(128)                         |        |       -> ParseInbound -> handler (=reg.Ingest)   |
  +------------------------------+---------------------------------+        |  - Command -> buildCommand -> srv.Publish(inline)|
                                 |                                          |  - ApplyUserChange -> 刷新/断开在线连接           |
                                 |                                          | brokerHook (hook.go):                            |
                                 |                                          |   OnConnectAuthenticate / OnACLCheck /           |
                                 |                                          |   OnConnect(no-op) / OnDisconnect / OnPublish /  |
                                 |                                          |   OnPublished                                    |
                                 |                                          | acl.go: checkACL / ValidateTopics                |
                                 |                                          | parse.go: ParseInbound (cca80/Tasmota/ESPHome)   |
                                 |                                          | command.go: buildCommand                         |
                                 |                                          +------------------+-------------------------------+
                                 |                                                             | adapter.Inbound / bus.Event
                                 v                                                             v
                  +-------------- internal/registry (registry.go) --------------+    +----------- internal/bus -----------+
                  | Ingest: findLocked / createAutoLocked / applyMetaLocked /   |    | Publish -> 订阅者:               |
                  |   applyTelemetryLocked / KindAvailability / KindEvent /     |    |  - api.Server.handleSSE (SSE)     |
                  |   KindCommandResult -> bus.Publish(Ev*)                     |    |  - rules.Engine.eventLoop (规则)  |
                  | enqueueTelemetry -> FlushTelemetry -> store.InsertTelemetry |    +-----------------------------------+
                  | store.AppendEvent / record dirty -> persistLoop             |
                  | ExecuteCommand -> adapter.Command (mqttSvc.Command)         |
                  +-----------------------------+-------------------------------+-------------------------------------+
                                                v
                        +---------------- internal/store (store.go, SQLite) ----------------+
                        | mqtt_users / telemetry / events / rules / rule_logs / audit_logs    |
                        | VerifyMQTTUser / Get|Save|DeleteMQTTUser / InsertTelemetryBatch     |
                        +---------------------------------------------------------------------+
```

### 1.1 端到端数据流（单条设备遥测）

```
device --(TCP PUBLISH cca80/<addr>/telemetry {"temperature":23.5})--> mochi Server.processPublish
  -> hook.OnACLCheck(cl, topic, write=true)  [checkACL: device 仅 cca80/<D>/.. 或 cca80/<A>/..]
  -> hook.OnPublish(cl, pk)                  [非 inline、非 $SYS -> ingest(topic,payload) 一次；statsRecv++]
  -> retained? 写入 mochi 内存 Topics.Retained（不持久化）
  -> publishToSubscribers -> 逐订阅者 publishToClient -> hook.OnACLCheck(subCl, topic, write=false)
  -> hook.OnPublished(pubCl, pk)             [非 inline -> statsSent++]
Service.ingest: 拷贝 payload -> select s.inbound <- msg / default: statsDrop++ + WARN
Service.worker: <-ctx.Done / <-s.inbound -> (ctx 已取消则直接退出) -> handleInbound (recover panic)
  -> ParseInbound(topic,payload) -> []adapter.Inbound{Protocol:"mqtt", Address, Style, Kind,
       Key, Value, Unit, Data, Online, Name, AutoRegister:true, TS}
  -> s.handler(ctx, in) == registry.Ingest
Registry.Ingest:
  findLocked("mqtt", addr)  --不存在且 auto_register 且 in.AutoRegister -> createAutoLocked (id=mqtt-<addr>, Source=auto)
  KindTelemetry -> applyTelemetryLocked: dev.State[key]=..., battery/rssi 派生, ensureCapability,
     dev.Online=true/LastSeen/UpdatedAt, markDirtyLocked, enqueueTelemetry -> FlushTelemetry -> store.InsertTelemetryBatch
     bus.Publish(EvTelemetry{key,value,unit}) [+ EvDeviceAvailability 当由离线变在线]
  + 尾部: bus.Publish(EvDeviceState{state,online,last_seen,rssi,battery}) / EvDeviceChanged(meta/created)
bus.Publish -> (a) api.handleSSE 按 Ev* 映射 event 名推送 SSE; (b) rules.Engine.eventLoop:
     EvTelemetry -> evalTelemetry -> evalThreshold / evalStateProp -> requestFire -> executeRule
       -> 写 rule_logs + publish EvRuleTriggered / EvRuleLog (+ actions: device_command/notify)
```

---

## 2. 按业务阶段逐步走读（文件:函数）

### 2.1 启动与配置热重启

1. `cmd/cca80-iot/main.go:run()`：`st.GetSettings()` 读取运行期设置（首次启动 seed 默认值）→ `bus.New()` → `settingsManager{st,current,logger}` → `registry.New(st,b,sm.Current,logger)` → `mqttbroker.New(...)`。AuthFunc 闭包调用 `st.VerifyMQTTUser(username,password)`（空用户名/空密码/false 即拒），并把 `u.DeviceID` 经 `reg.Get` 解析成设备 `Address` 填入 `AuthInfo.DeviceAddress`。
2. `main.go:run()` 注入 `sm.mqtt = mqttSvc`、`reg.RegisterAdapter(mqttSvc)`、`apiDeps.MQTT = mqttBackend{svc: mqttSvc}`；随后 `reg.Start(ctx)`、`rulesEngine.Start(ctx)`、`mqttSvc.Start(ctx)`、`bleAdapter.Start(ctx)`、`st.StartMaintenance(...)`。退出路径：`httpSrv.Shutdown` → `rulesEngine.Stop` → `mqttSvc.Stop` → `bleAdapter.Stop` → `reg.Stop` → `b.Close`。
3. `Service.Start(ctx)`（`service.go`）：`opMu` 串行化生命周期；读取 `cfg`；未启用则 `running=false` 返回。`Service.start()`：`mochi.New(&Options{InlineClient:true, Logger})` → `srv.AddHook(brokerHook)` → `listeners.NewTCP(ID "cca80-mqtt", cfg.Bind:cfg.Port)` → `srv.AddListener` → `srv.Serve()` → 记录 `server/hook/running/lastErr` → worker goroutine 的 ctx 由 `Start` 传入 ctx 派生（`context.WithCancel(ctx)`），`workerDone` 通道在 worker 退出时 close。
4. 热重启：`PUT /api/settings` → `settingsManager.Apply`（`cmd/cca80-iot/settings.go`）合并/校验后调用 `m.mqtt.Reconfigure(context.Background(), Config{Bind,Port,Enabled})` → `Service.Reconfigure`：`opMu` 内置 `detachLocked()` 摘除旧资源并清 `lastErr` → 解锁后 `teardown(oldSrv, cancel, done)`（取消 worker → 等 worker 退出（≤3s）→ 清空旧 inbound 队列 → `srv.Close()` → 清 clients map）→ `cfg.Enabled=false` 直接返回，否则 `start(ctx,cfg)`。绑定失败时 `lastErr` 记录原因并返回错误（API 映射 409 `mqtt_bind_failed` 等）。
5. **修复后语义**：`teardown` 不持有 `s.mu`/`s.cmu`（修复前在持 `s.mu` 时调用 `srv.Close()`，会与 hook 抢 `s.mu` 死锁，见 §3 P0-2）；worker 退出后 `drainInbound()` 丢弃停止前排队的旧消息，重启后不会回放陈旧流量；`Status` 只在锁内快照 `cfg/running/lastErr/server` 指针与 clients 条目副本，解锁后才读 mochi `Clients.GetAll()`/`State.Subscriptions.GetAll()`。

### 2.2 CONNECT 鉴权

- mochi `Server.attachClient(conn)`：`validateConnect` → `hooks.OnConnect` → `hooks.OnConnectAuthenticate` → `OnSessionEstablish` → `inheritClientSession`（同 ClientID 接管：`DisconnectClient(existing, ErrSessionTakenOver)`）→ `Clients.Add` → CONNACK → 读循环 → 结束后 `hooks.OnDisconnect(cl, err, expire)`（仅 expire 且未被接管才 `Clients.Delete`）。
- `hook.go:OnConnectAuthenticate(cl, pk)`：`username==""` 或 `auth==nil` → 拒（CONNACK 5 / not authorized）；`auth(username,password)` 失败 → WARN 并拒（含禁用账号：`store.VerifyMQTTUser` 判 `u.Enabled`）。成功 → `cmu` 锁内写 `clients[cl.ID] = &clientEntry{client: cl, info, remote: cl.Net.Remote, connectedAt: now}`，解锁后 `emitClientEvent("connected", ...)`（`bus.Event{Type: EvMqttClient, Data{action,client_id,username,remote}}`）。
- **修复点**：mochi 的调用顺序是 `OnConnect` 在 `OnConnectAuthenticate` 之前，修复前 `OnConnect` 里查 `clients[cl.ID]` 对新连接永远查不到 → `connected` 事件对新连接从不触发（仅同 ID 重连会误发旧 entry 的事件）。修复后 `OnConnect` 为空操作，`connected` 在鉴权成功时发出（测试：`TestClientLifecycleEvents`）。
- 接管保护：`clientEntry.client` 记录所属 `*mochi.Client`；`lookupEntry(cl)` 要求 `entry.client == cl`；`OnDisconnect(cl)` 仅当 `entry.client == cl` 才删除条目并发出 `disconnected` 事件（修复前旧连接断开会把新连接的 entry 删掉 → 新连接 ACL 全拒，见 §3 P0-3）。
- `store.VerifyMQTTUser`（`store.go`）：空用户名/空密码 false；`GetMQTTUser`（含 `password_hash`）→ 不存在/错误/禁用 false → `VerifyPassword`（PBKDF2）。当前板端 `mqtt_users=0`，无预置账号。

### 2.3 SUB / ACL

- mochi `Server.Subscribe`：`hooks.OnSubscribe`（未实现，不拦）→ 对每个 filter 调 `hooks.OnACLCheck(cl, filter, write=false)` → 被拒的 filter 在 SUBACK 中回 `0x80`（连接保留）；通过的注册进 `cl.State.Subscriptions` → `hooks.OnSubscribed` → 回放 `Topics.Messages(filter)` 中的 retained 消息。
- `hook.go:OnACLCheck`：`lookupEntry(cl)` 取当前连接 `AuthInfo` → `checkACL(info, topic, write)`；拒绝时 `logger.Debug("mqtt ACL denied", ...)`。
- `acl.go:checkACL`（CONTRACT §3.4）：
  - `admin`：write 需 `topicUnderPrefix(topic,"cca80")`（`cca80` 或 `cca80/...`）；read 为 `cca80` 前缀或 `$SYS` 前缀。
  - `device`：`allowedDevicePrefixes(info)` = `cca80/<DeviceID>` +（`DeviceAddress` 非空且不同于 DeviceID 时）`cca80/<DeviceAddress>`；write 需 `topicUnderAny`；read = 任一 `filterUnderPrefix(topic, prefix)`（前缀后允许具体层或末段 `#`，不允许 `+`）或 `info.Topics` 的额外过滤器 `filterUnderFilter(topic, extra)`。
  - `readonly`：write 仅 `topic=="cca80/ping"`；read `filterUnderPrefix(topic,"cca80")`。
  - 其它角色 false。
- 每个订阅投递（`publishToClient`）都会实时调用 `hooks.OnACLCheck(subCl, pk.TopicName, write=false)`，因此 `AuthInfo` 就地刷新后**下一次投递立即按新 ACL 判定**。
- 额外 topics 校验：`acl.go:ValidateTopics(role, deviceID, deviceAddress, topics)`：非 `device` 角色不允许非空 topics；每项 trim 后必须 `validTopicFilter`（`#` 只能末段且独占、`+` 独占整段、无空段、禁 `$` 前缀/控制字符），且必须以 `cca80/<D>/` 或 `cca80/<A>/` 开头（`HasPrefix(f, p+"/")`，拒绝前缀边界如 `cca80/esp32-10/...`）；去重、最多 16 项，非法返回 `ErrInvalidTopics`（API 400 `invalid_topics`）。

### 2.4 PUBLISH：QoS / retained / 重复投递 / 统计

- mochi `processPublish`：先判 `!cl.Net.Inline` 时 `OnACLCheck(write=true)`（不通过则断开）；`pk.Origin=cl.ID`；`hooks.OnPublish(cl,pk)`；若 `Retain` 调 `retainMessage`（写入内存 `Topics.Retained`，故障后不持久化）；`publishToSubscribers(pk)` 遍历匹配的 ordinary subscriptions 与 `InlineSubscriptions`（`server.go:publishToSubscribers` 每条 live 投递都会调用 inline handler）；最后 `hooks.OnPublished(cl,pk)`。
- `hook.go:OnPublish`：`cl.Net.Inline` 或 `isInternalTopic`（`$SYS/`）直接返回；否则**所有**非 inline 发布（无论是否 retain）调用 `s.ingest(pk.TopicName, pk.Payload)` 恰好一次，并 `statsRecv.Add(1)`。`handleInbound` 里 `ParseInbound` 再把一条 publish 拆成 0..N 个 `adapter.Inbound`（如 JSON 遥测对象多 key → 多 inbound）。
- **修复点（重复入站，§3 P0-1）**：修复前 `startLocked` 额外注册了 inline 订阅 `srv.Subscribe("#",1, handler)`，mochi 对每条 live 发布也会调用 inline handler，同时 `OnPublish` 对非 retained 又 ingest → 非 retained 消息入站两次（遥测表/SSE/规则触发全部翻倍）。修复后**移除 inline 订阅**，`OnPublish` 统一承担全部入站（含 retained 一次）；retained 语义：publish 时入站一次并存入 mochi 内存供后续 MQTT 订阅者回放，**网关自身不订阅 `#`、不在启动/连接时回放 retained**（mochi 默认无持久化 retained 存储，重启后 retained 丢失，需设备重新发布——与 CONTRACT §4/§5.2 已同步说明；旧的"启动回放 retained"注释与实现均不成立，已删除）。
- `hook.go:OnPublished`：非 inline 发布的客户端才 `statsSent.Add(1)`，统计口径为**发布事件数**而非按订阅者投递数；Stats 为进程启动以来累计（`Reconfigure` 不清零）。

### 2.5 主题解析（cca80 / Tasmota / ESPHome）

`parse.go:ParseInbound(topic,payload)`：
- 预处理（新增）：空 topic、长度 > `maxTopicLen(512)`、以 `/` 开头/结尾、包含 `//` → 直接返回 nil（修复前 `splitTopic` 静默丢弃空段，导致 `cca80/esp32-1//telemetry` 被误解析）。
- `inferStyle`：`tele/`/`stat/`/`cmnd/` → `tasmota`；`cca80/` → `cca80`；其它 → `esphome`。
- `parseJSON`（修复）：`len(payload) > maxInboundPayloadBytes(64KB)` 拒绝；`UseNumber`；解析后 `m == nil`（含裸 `null`）拒绝；再解一个 token，必须 `io.EOF`（拒绝尾随垃圾/两个对象拼接）。`normalizeAny` 把 `json.Number` 转 `float64` 并递归 map/slice。
- `scalarValue`：先 `ParseFloat`，再 `true/on/online/1` → bool true，`false/off/offline/0` → bool false，否则字符串（注意：通用 `scalarValue("1")` 得到 float64 `1`；`binary_sensor` 语义单独走 `availabilityFromPayload`，`1/0/ON/OFF/on/off` 均得到 **bool**，已用测试锁定）。
- `cca80/<addr>/<kind>[/<rest>]`（`parseCCA80`）：`len(parts)<3` / `addr=="gateway"` → nil；`availability|status` → `KindAvailability`（`availabilityFromPayload`：online/on/true/1/online; 与 offline/off/false/0/offline;）；`meta` → `KindMeta`，`Name/DefaultName` 取 `m["name"]`，`capabilities` 经 `decodeCaps`；`telemetry` 无 rest → `parseTelemetryObject`（每 key 一个 `KindTelemetry`，`unwrapValue` 支持 `{value,unit}`，key 空/超长跳过）；有 rest → 单 key `strings.Join(rest,"/")` 标量文本；`state` → `parseTelemetryObject`；`event` → `KindEvent`（Name 取 rest join 或 `m["name"]`，Data 取 `m["data"]` 或整体）；`result` → `KindCommandResult`（Data=m）；其它 kind nil。所有 Inbound `Protocol:"mqtt"`、`Style:"cca80"`、`AutoRegister:true`、`TS:now`。
- Tasmota（`parseTasmota`）：`len(parts)<3` → nil；`tele/<addr>/LWT` → availability（兼容 `Online/Offline` 大小写）；`tele/<addr>/STATE|SENSOR`（其它 kind 也走 JSON 解析）→ `flattenTasmota` 展平点路径 → 每项 `KindTelemetry`，键名 `tasmotaFlatKey`（TEMP→temperature、HUM→humidity、RSSI、POWER*→power、VOLTAGE、CURRENT、POWER_W、ENERGY.Power→power_w 等）；`stat/<addr>/RESULT` → 顶层每 key 一个 telemetry；其它 `stat/...` nil。
- ESPHome（`parseESPHome`）：`<prefix>/status`（2 段）→ availability；查找首个组件段（`sensor/binary_sensor/switch/light/fan/cover`）；找不到组件时，末尾 `availability` 且 ≥2 段 → 按 `prefix/...` 可用性；`prefix=parts[:compIdx]` 为空 → nil；`<prefix>/<component>/<key>/availability` → availability(addr=prefix)；`<prefix>/<component>/<key>/state` → `KindTelemetry`（`binary_sensor` 用 `availabilityFromPayload` 得 bool，否则 `scalarValue`）；其它 tail → nil。

### 2.6 入站队列 / worker

- `Service.ingest(topic,payload)`：拷贝 payload；`select s.inbound <- msg / default` → 队列满（容量 256）计入 `statsDrop` 并 WARN，绝不阻塞 broker 线程。
- `Service.worker(ctx)`：循环顶部与收到消息后都检查 `ctx.Err()`（确保取消后不再消费旧队列），`select ctx.Done / inbound` → `handleInbound`。
- `Service.handleInbound(msg)`：`recover()` 记录 panic（topic）；`handler==nil` 直接返回；对 `ParseInbound` 的每一项调用 `s.handler(context.Background(), in)`（= `registry.Ingest`）。
- `Service.teardown`：`cancel()` → 等 `workerDone`（3s 超时 WARN）→ `drainInbound()` 丢弃残余消息 → `srv.Close()` → 清空 clients。Stats：`MsgsReceived`（OnPublish 非 inline 非 $SYS 计数）、`MsgsSent`（OnPublished 非 inline 计数）、`MsgsDropped`（队列溢出计数），均为 `atomic.Int64`（32 位 ARM 对齐安全）。

### 2.7 ParseInbound → Registry.Ingest（自动注册 / 遥测 / 可用性 / 事件 / 命令结果）

- `registry.go:Ingest(ctx,in)`：`Protocol==""||Address==""` 丢弃；`ingested++`；`now=in.TS`（0 则当前毫秒）；`r.mu.Lock()` 内：`findLocked("mqtt", addr)`；未知且 `auto_register && (in.AutoRegister || KindMeta)` → `createAutoLocked`（`id="mqtt-"+addr`、`source="auto"`、`last_seen`、`online` 等），否则 `unknownDrop++` 返回。
- 分发：`KindMeta` → `applyMetaLocked`（name/model/vendor/firmware/room/capabilities/address_type/services；name 仅在设备名为空/自动/等于地址时更新——**手工设备不会被 meta 改名**，实测板端 name 保持 API 创建值，model 正常更新）+ RSSI/LastSeen/Online；`KindTelemetry` → `applyTelemetryLocked`；`KindState` → 按 Data 各 key 逐项 `applyTelemetryLocked`；`KindAvailability` → 更新 `Online/LastSeen/RSSI` 并发布 `EvDeviceAvailability`；`KindEvent` → `store.AppendEvent(type=event)` + `EvDeviceEvent`；`KindCommandResult` → `store.AppendEvent(type=command_result)` + `EvDeviceEvent{name:"command_result"}`。
- `applyTelemetryLocked`：`dev.State[key]=PropState{Value,Unit,TS}`；`battery`/`rssi` 派生；`ensureCapability`（按 key 推断 capability）；`Online=true, LastSeen/UpdatedAt=now`；`markDirtyLocked`；`enqueueTelemetry`（缓冲，`FlushTelemetry` 批量 `store.InsertTelemetryBatch`，失败回插缓冲、最多保留 2000 点）；返回 `EvTelemetry`（若由离线变在线再附 `EvDeviceAvailability`）。
- 每次 `Ingest` 对 `KindTelemetry/KindState/KindAvailability` 统一追加一条聚合 `EvDeviceState`（state/online/last_seen/battery/rssi）；`metaUpdated` → `EvDeviceChanged{action:"updated"}`；`created` → `EvDeviceChanged{action:"created"}`。解锁后再写 `dbEvents`（`store.AppendEvent`）并逐条 `bus.Publish`。

### 2.8 持久化 / SSE / 规则触发

- 持久化：遥测批量写 `telemetry`（`store.InsertTelemetryBatch`）；设备事件写 `events`；设备/状态由 `markDirtyLocked` + `persistLoop` 周期写 `devices`（JSON data 列）；规则日志 `store.AppendRuleLog`。
- SSE：`api/sse.go:handleSSE`：`s.deps.Bus.Subscribe(128)` → 先发 `event: hello`，随后把每个 `bus.Event` 以 `event: <EvType>` + JSON data 推给客户端（`telemetry/device_state/device_availability/device_event/device_changed/rule_triggered/rule_log/mqtt_client/ble_status`），20s 心跳。
- 规则：`rules/engine.go:Start`：`e.bus.Subscribe(256)` → `eventLoop` → `handleEvent`：`EvTelemetry` → `evalTelemetry`（→ `evalThreshold`/`evalStateProp`）、`EvDeviceAvailability` → `evalAvailability`、`EvDeviceEvent` → `evalDeviceEvent`、`EvDeviceState` 忽略（由前述事件驱动）；`requestFire` 做冷却/运行锁 → `executeRule`（执行 actions、写 `rule_logs`、发 `EvRuleTriggered`/`EvRuleLog`）。
- 结论：因为入站已保证"一条 publish 一次 ingest"，遥测记录、SSE 事件与规则触发均为精确一次（板端实测见 §5）。

### 2.9 服务端命令发布（buildCommand / Command）

- 触发：`POST /api/devices/{id}/command`（`handlers_devices` → `Registry.ExecuteCommand`：校验设备存在/启用/适配器存在 → `ad.Command(ctx, dev, adapter.Command{Name,Params})` → 成功后 `RecordEvent("command")` 并写审计（规则来源 `rule:` 前缀））。
- `Service.Command(ctx, dev, cmd)`：`mu` 内快照 `srv/running` 解锁 → 未运行返回 `*adapter.ErrUnavailable` → `ctx.Err()` 检查 → `buildCommand(dev,cmd)` → 逐 topic 再检查 `ctx.Err()` → `srv.Publish(topic, payload, retain=false, qos=1)`（mochi inline `InjectPacket`：跳过发布端 ACL，`OnPublish` 因 `cl.Net.Inline` 跳过入站，不计数 `statsRecv`；订阅者投递仍按订阅者读 ACL 判定）。
- `command.go:buildCommand`（修复后统一校验）：
  - 设备地址：`dev.Address` 空回退 `dev.ID`，必须 `validSegment`（非空、≤128、不含 `/ + # $`、无控制字符/空白）；`cmd.Name` 非空。
  - 结果 topic 必须通过 `validPublishTopicName`（无通配符、无空段、不以 `$` 开头）。
  - cca80：`set:<key>` → key 必须 `validSegment`，topic `cca80/<addr>/set/<key>`，payload `params["value"]` 文本；否则 JSON `{"command":name,"params":params}` → `cca80/<addr>/set`。
  - Tasmota：`read` → `cmnd/<addr>/STATUS` 空 payload；`set` 的 `power/state` → `cmnd/<addr>/POWER`（`powerPayload`：bool/ON/OFF/字符串归一）；单参数 → key 必须 `validSegment` → `cmnd/<addr>/<KEY 大写>`；无参数 → `cmnd/<addr>/POWER` 空 payload；多参数/其它 → `ErrInvalidParams`/`ErrUnsupportedCommand`。
  - ESPHome：`read`/非 `set` → `ErrUnsupportedCommand`；无参数 → `ErrInvalidParams`；`prefix`=`dev.Config["topic_prefix"]`（须 `validPublishTopicName`）否则 addr；`command_topics`（兼容 `map[string]any`/`map[string]string`）覆盖值须 `validPublishTopicName`；默认 `<prefix>/<component>/<key>/command`（key 须 `validSegment`；component：key 含 light/brightness → light，否则 switch）。
  - 任何校验失败均返回 `ErrInvalidParams`，API `classifyError` 映射 400 `invalid_params`。

### 2.10 MQTT 账号管理 API（`internal/api/handlers_mqtt.go`）

- `GET /api/mqtt/status`：`deps.MQTT==nil` 返回固定空结构（`clients:[]`）；否则 `MQTTBackend.StatusJSON()`（`main.go mqttBackend.StatusJSON → Service.Status`，`Clients` 初始化为空切片，JSON 恒为数组）。
- `GET /api/mqtt/users`：`store.ListMQTTUsers`（不查 `password_hash`），nil → `[]`，包 `{"items":[...]}`。
- `POST /api/mqtt/users`：username `^[A-Za-z0-9_.-]{2,32}$`；password ≥6；role ∈ admin|device|readonly；`device` 需 `device_id` 且 `Registry.Get` 存在；非 device 清空 device_id；`mqttDeviceAddress(deviceID)` 取设备 Address（空回退 ID）；`mqttbroker.ValidateTopics` 校验/规范化 topics → 失败 400 `invalid_topics`；`store.SaveMQTTUser(create=true)` 重复 → 409 `user_exists`；审计 `mqtt_user_create detail="role=… device=…"`；201 返回 `MQTTUser`（不含密码/哈希）。
- `PUT /api/mqtt/users/{username}`：读取当前记录（404 `user_not_found`）；指针字段合并；password 非空且 <6 → 400；role 必须合法；role=device 校验 device 存在并解析地址，否则清空 device_id；`req.Topics != nil` 覆盖后再 `ValidateTopics`（既有非法 topics 也会被拒 400 `invalid_topics`）；保存（hash 为空则保留旧 hash）；**写库成功后 `deps.MQTT.ApplyUserChange(cur, deviceAddr)`**：同用户名在线连接的 `AuthInfo` 就地刷新（role/device_id/topics/device_address），`enabled=false` 则调用 `srv.DisconnectClient(cl, packets.ErrAdministrativeAction)` 断开；审计 detail 追加 `password_changed` / `disconnected=N`；200 返回更新后的 `MQTTUser`。
- `DELETE /api/mqtt/users/{username}`：不存在 404；`store.DeleteMQTTUser`；**`ApplyUserChange(MQTTUser{Username, Enabled:false}, "")` 断开该账号全部在线连接**；审计 `mqtt_user_delete`（`disconnected=N`）；200 `{"ok":true}`。
- 语义约定（写回 CONTRACT §3.4）：修改 role/device_id/topics 后已连接客户端**不被强制断开**，其下一次 publish / subscribe / 订阅投递即按新 ACL 判定；`enabled=false` 或删除账号会**立即断开**该账号在线连接（新连接因 `VerifyMQTTUser` 拒登）；**修改密码不影响已建立连接**（保持现有会话，仅新连接使用新密码，旧密码对新连接立即失效）。

### 2.11 停止 / 重配 / 并发与统计

- 生命周期：`opMu`（Start/Stop/Reconfigure 串行）+ `mu`（cfg/server/hook/running/lastErr/workerCancel/workerDone）+ `cmu`（clients map）。
- 锁顺序规则：**任何路径都不得在持有 `mu`/`cmu` 时调用 mochi server API**（`srv.Publish`/`srv.Close`/`srv.Clients.GetAll`/`srv.DisconnectClient`/`cl.State.Subscriptions.GetAll`）；hook 只取 `cmu`（从不取 `mu`）。`teardown` 在无锁状态执行；`ApplyUserChange` 在 `cmu` 内更新/收集后解锁，再取 `mu` 仅快照 `srv` 后解锁调用 `DisconnectClient`；`Status` 解锁后才遍历 broker 客户端表。
- 统计：`Status.Clients` 由 `srv.Clients.GetAll()` 去 inline 生成；`Username/Remote/ConnectedAt` 仅在 `entries[id].client == cl` 时取网关侧条目；`Subscriptions` 实时读 `cl.State.Subscriptions.GetAll()`；`Stats.Clients/Subscriptions` 由结果汇总。

---

## 3. 发现的问题清单与修复

> 修复前红测原始输出见 `E:\work\cca80\iot-gateway\.scratch\mqtt-red-before-fix.txt`（修复前跑新测试的实际失败/挂死记录）。

### P0-1【严重】非 retained 入站消息被双重入站（用户疑点 a）

- 现象：单条 `cca80/<addr>/telemetry/temperature` QoS1 发布，`handler` 收到 **2 条** 完全相同的 `adapter.Inbound`（红测：`non-retained telemetry ingested 2 times, want exactly 1`）；生产上表现为遥测表双行、`device_state`/`telemetry` SSE 双发、阈值规则双触发（冷却为 0 时）。
- 根因：`service.go:startLocked` 注册了永不退订的 inline 订阅 `srv.Subscribe("#", 1, cb)`（回调对所有 inline 投递 `s.ingest`），而 mochi v2.7.9 `server.go:publishToSubscribers` 对每条 live publish 也会调用所有的 `InlineSubscriptions` handler；同时 `hook.go:OnPublish` 对 `!pk.FixedHeader.Retain` 的发布又调用 `s.ingest` → 非 retained 走两条通道；retained 只走 inline 通道（注释声称"仅回放 retained"，与 mochi 实际行为不符）。此外旧注释/文档声称"启动回放 retained"，但 mochi 默认无持久化 retained 存储，实际并无启动回放。
- 修复前代码逻辑：`startLocked`: `_ = srv.Subscribe("#",1, func(cl,...){ if cl.Net.Inline { s.ingest(...) } })`；`OnPublish`: `if !pk.FixedHeader.Retain { s.ingest(...) }`。
- 修复：删除 inline 订阅；`OnPublish` 对所有非 inline、非 `$SYS/` 发布（retained 与否）恰好入站一次；保留 mochi 内存 retained 对后续 MQTT 订阅者的常规回放语义；同步修改 `docs/CONTRACT.md` §4/§5.2 说明"无持久 retained 存储、网关不做启动回放，设备重连后需重新发布 retained"。
- 回归测试：`internal/mqttbroker/walkthrough_test.go:TestPublishIngestedExactlyOnce`（non-retained QoS1 telemetry=1、QoS0 event=1、retained meta 第 1/2 次各 +1）。板端：单条 telemetry → 遥测记录 1、规则日志 1、SSE `telemetry`=1、`device_state`=1、`rule_triggered`=1；本轮 4 条非 inline 发布 `msgs_received` 增量恰好 4。

### P0-2【严重】Stop/Reconfigure 持锁调用 `srv.Close()` 与 hook 互锁死锁；Status 持 `s.mu` 读 broker（用户疑点 g）

- 现象：新测试 `TestReconfigureWaitsWorkerAndDropsStaleInbound` 在修复前运行时 **挂死 2m59s** 直至 `-timeout`：`Service.Reconfigure`（持 `s.mu`）→ `stopLocked` → `srv.Close()` → `listeners.CloseAll` 等待客户端 goroutine → `attachClient` defer 调 `hook.OnDisconnect` → 尝试 `s.mu.Lock()` 永久阻塞；同时另一处 `Stop` 也在等 `s.mu`。生产上解除 MQTT 失败/关停或热重配时可能永久卡死 `PUT /api/settings` 与 shutdown。另 `Status()` 持 `s.mu` 时调用 mochi `Clients.GetAll()`/`State.Subscriptions.GetAll()`（mochi 内部锁）与 hook 形成锁反转风险。
- 根因：用一把 `s.mu` 同时保护服务状态与 clients map，且在持锁期间调用会回调 hook 的 mochi API。
- 修复：引入 `opMu` 串行化 Start/Stop/Reconfigure；`s.mu` 只保护 `cfg/server/hook/running/lastErr/worker*`；`s.cmu` 单独保护 clients map；`detachLocked()` 在锁内摘除资源，`teardown(srv,cancel,done)` 在**无锁**状态取消 worker、等待退出、清队列、`srv.Close()`、清 clients；`Status()` 先锁内快照再解锁查 broker；hook 只取 `cmu`。
- 回归测试：`TestReconfigureWaitsWorkerAndDropsStaleInbound`（同时覆盖 worker 等待/不消费旧队列）、`TestApplyUserChange*`、`TestSameClientIDTakeoverKeepsNewEntry`、既有 `TestReconfigureDisableAndEnable`。

### P0-3【严重】同 ClientID 接管重连后新连接被旧连接的 `OnDisconnect` 删除条目（用户疑点 b）

- 现象：`TestSameClientIDTakeoverKeepsNewEntry` 修复前：第二连接以同一 ClientID `esp32-1` 接管成功后，旧连接断开触发 `OnDisconnect` 删除 `clients["esp32-1"]` → 新连接订阅自己的 `cca80/esp32-1/set` 得到 `suback=128 (0x80)`，后续发布被拒并被踢（红测：`new client after takeover lost ACL: suback=128`）。生产上设备网络闪断重连后整个 ACL 失效（只能等下次重连碰运气）。
- 根因：`clients` 仅以 `cl.ID` 为 key，不区分连接代次；`OnDisconnect` 无条件 `delete(clients, cl.ID)`；`OnACLCheck`/`OnConnect` 仅按 ID 查 entry。
- 修复：`clientEntry.client *mochi.Client` 记录属主；`OnDisconnect` 仅 `entry.client == cl` 时删除并发 `disconnected` 事件；`lookupEntry(cl)` 同样校验属主；`Status` 仅在该连接仍是当前属主时采用网关侧信息（否则回退 `cl.Net.Remote`）。
- 回归测试：`TestSameClientIDTakeoverKeepsNewEntry`（接管→旧连接断开→新连接 suback 正常、发布成功且入站、`Status.Clients` 只剩 1 个 dev1）。

### P1-1【高】账号修改/禁用/删除不作用于已连接客户端（用户疑点 c，违反 CONTRACT §3.4 "新 ACL 立即生效"）

- 现象：修复前 `handleUpdateMQTTUser`/`handleDeleteMQTTUser` 只写 `mqtt_users`；`clientEntry.info` 是 CONNECT 时缓存 → 已连接客户端继续沿用旧 role/device_id/topics；禁用/删除账号后旧连接仍可继续 publish/subscribe（板端旧行为下可复现：连接保持、权限不变）。
- 根因：`Service` 没有对外提供刷新/断开在线连接的入口；`api.MQTTBackend` 接口缺失该能力。
- 修复：`Service.ApplyUserChange(u model.MQTTUser, deviceAddress string) int`（`service.go`）：按 `Username` 匹配在线条目；`enabled=false`（含删除场景）→ 收集 `*mochi.Client` 并 `srv.DisconnectClient(cl, packets.ErrAdministrativeAction)`（返回断开数，随后 `OnDisconnect` 清理条目并发 `disconnected` 事件）；启用状态 → 就地替换 `entry.info` 为新的 `AuthInfo{Username, Role, DeviceID, DeviceAddress, Topics}`（`deviceAddrFor`：非 device 角色清空地址；device 角色优先设备 Address 回退 DeviceID）。`api/server.go:MQTTBackend` 新增 `ApplyUserChange`，`main.go:mqttBackend` 转发；`handlers_mqtt.go` 在 PUT 保存后调用，DELETE 保存后按 `Enabled:false` 调用；审计 detail 追加 `disconnected=N`。密码修改保持既有连接不断开（仅新连接生效，旧密码对新连接立即失效），已写入 CONTRACT §3.4。
- 回归测试：`TestApplyUserChangeRefreshesLiveACL`（改 readonly 后在线连接发布立即被拒并断开；禁用后 `ApplyUserChange` 断开在线连接）、`TestApplyUserChangeRefreshesReadACL`（移除额外 topics 后已订阅投递立即被拒且连接保留）、`internal/api/mqtt_walkthrough_test.go:TestMQTTUserChangeNotifiesBroker`（禁用/改 role/删除均调用 `ApplyUserChange`，传递设备地址与 topics）。板端：`PUT topics` 后同一连接 `cca80/<addr>/+/state` suback 0x80→0x01，撤销后 0x01→0x80（连接保持）；`PUT role=readonly` 后同连接发布被踢；`enabled=false`/`DELETE` 后连接立即断开，新连接被拒；`PUT password` 后旧连接保持、旧密码新连接被拒。

### P1-2【高/安全】MQTT 账号 `topics` 校验缺失，可配置任意过滤器越权（用户疑点 e）

- 现象：修复前 `POST/PUT /api/mqtt/users` 原样接收 `topics`，`#`、`cca80/+/#`、`cca80/other/#`、`$SYS/#`、空串、非法过滤器都会写库；`checkACL` 对该账号用 `filterUnderFilter` 放行，`topics:["#"]` 可读全主题（含其它设备命名空间），`$SYS/#` 可读 broker 统计。板端红测：修复前 API 会 201 接收；修复后 5 类非法 topics 全 400 `invalid_topics`。
- 根因：API 层未实现 CONTRACT §3.4 "topics 仅允许 `cca80/<D>/...` 或 `cca80/<A>/...` 开头"的校验。
- 修复：新增 `acl.go:ValidateTopics`（见 §2.3）与 `ErrInvalidTopics`；`handlers_mqtt.go` 创建/更新统一调用并把错误映射为 400 `invalid_topics`；非 device 角色携带非空 topics → 400；更新时对既有 topics 也做校验；返回/入库的是 trim、去重后的列表（上限 16 项、单项 ≤512 字节）。
- 回归测试：`TestValidateTopics`（18 个子用例）、`TestMQTTUserTopicsValidation`（14 类非法/边界 topics 拒绝、admin 带 topics 拒绝、合法 topics trim/dedup、PUT 拒绝 `#`、合法更新通知 broker 带设备地址）。板端实测拒绝 `#`、`cca80/+/#`、`cca80/other/#`、`$SYS/#`、空串及 admin 带 topics。

### P1-3【高/安全】命令发布 topic 注入（用户疑点 f 前半）

- 现象：修复前 `buildCommand` 仅对 cca80 `set:<key>` 判空 key，device address、Tasmota 参数 key、ESPHome `topic_prefix`/`command_topics` 均未校验：`<addr>=a/b` 产出 `cca80/a/b/set`；`set:a/b` 产出 `cca80/esp32-1/set/a/b`；`addr=a#` / `a+` 产出含通配符 topic；`command_topics` 可注入 `bad/#`；控制字符直接进入 topic。由于 `Command` 走 mochi inline `Publish`（发布端不检查 ACL），构造的非法 topic 可被注入 broker 发布，订阅任意过滤器的其他客户端可收到 → 越权/串扰。红测 20 个子用例全部修复前被接受并产出非法 topic。
- 修复：`acl.go` 新增 `validSegment`/`validPublishTopicName`；`buildCommand` 统一校验地址/命令名，各风格构建器校验 key/prefix/override；最终对所有产出 topic 再做一次 `validPublishTopicName`；失败返回 `ErrInvalidParams`（API 400 `invalid_params`）。
- 回归测试：`TestBuildCommandRejectsInjectedTopics`（20 子用例：slash/plus/hash/控制字符/空 key/空 override 等）、`TestBuildCommandValidStillWorks`（正常 cca80/Tasmota/ESPHome 命令仍正确映射）。板端：`POST /command {"command":"set:bad/key"}`、`{"command":"set:"}` 均 400 `invalid_params`。

### P2-1【中】`GET /api/mqtt/status` 无客户端时 `clients` 为 JSON `null`（用户疑点 d）

- 现象：修复前 `Status.Clients` 为零值 nil → JSON `"clients":null`（红测输出原文），违反 CONTRACT §3.4 `clients:[...]` 数组契约，前端/面板对 `clients.length` 会报错。
- 修复：`Service.Status` 初始化 `Clients: make([]ClientInfo, 0)`（`internal/mqttbroker/service.go`）。
- 回归测试：`TestStatusClientsJSONIsEmptyArray`（marshal 断言 `"clients":[]`）、`TestMQTTStatusClientsArrayWhenEmpty`（HTTP 接口用真实 `Service.Status()` 断言 body 含 `"clients":[]` 且不含 `null`）；板端 status 空客户端返回 `"clients":[]`。

### P2-2【中】`Command` 中 `publishCtx` 死代码，取消的 ctx 仍发布（用户疑点 f 后半）

- 现象：修复前 `Command` 创建 `publishCtx,cancel := context.WithTimeout(ctx,5s)` 后 `_ = publishCtx`，从不使用；红测 `TestCommandContextCanceledDoesNotPublish`：已取消 ctx 调用 `Command` 返回 `err=<nil>` 且设备订阅收到命令消息。
- 修复：删除死代码；在 `Command` 入口与每个 topic 发布前检查 `ctx.Err()`（取消/超时立即返回错误，不再发布）；注释说明 mochi inline `Publish` 为进程内同步调用、不接受 context，取消语义在调度边界生效。
- 回归测试：`TestCommandContextCanceledDoesNotPublish`（取消 ctx → 返回 `context.Canceled` 且 300ms 内设备未收到消息）。

### P2-3【中】worker 生命周期：Stop 不等待、不清理旧队列、Start 忽略 ctx（用户疑点 g 后半）

- 现象：修复前 `stopLocked` 仅 `workerCancel()` 后立即返回，不等待 worker 退出；worker 阻塞在 handler 时 Stop 已返回；ctx 取消与队列中消息竞争 `select`，可能继续处理停止前遗留消息；`startLocked` 用 `context.Background()`，`Start(ctx)` 的 ctx 被忽略。
- 修复：新增 `workerDone`；worker 在循环顶部与收包后都检查 `ctx.Err()`；worker ctx 由 `Start` 传入 ctx 派生（`Reconfigure` 传 `context.Background()`——经确认 `settingsManager.Apply` 使用 `context.Background()`，不会被 HTTP 请求结束取消）；`teardown` 等待 worker 退出（≤3s 超时 WARN）后 `drainInbound()` 丢弃旧消息。
- 回归测试：`TestReconfigureWaitsWorkerAndDropsStaleInbound`（在飞消息阻塞时 Reconfigure 必须等待、停止后 processed=1 且后续不再增加）。

### P2-4【中】解析健壮性：尾随垃圾/`null`/超大 payload/空段 topic（用户疑点 h）

- 现象（红测原文）：`{"name":"x"} trailing` 与 `{"name":"x"}{"name":"y"}` 均被当作合法 meta 入站；裸 `null` 被解析为空 meta 入站；65,647 字节 payload 被接受；`cca80/esp32-1//telemetry` 被 `splitTopic` 吞掉空段后误解析为 `Key=a`。另外核查 `binary_sensor` 的 `"1"/"0"`：`parseESPHome` 先走 `availabilityFromPayload`，实测得到 `bool`（非数值），**不是缺陷**，已补表驱动断言防回归。
- 修复：`parseJSON` 增加 64KB 上限、`m==nil` 拒绝、尾随数据必须 `io.EOF`；`ParseInbound` 拒绝空 topic / 长度 >512 / 首尾 `/` / 含 `//`；cca80 telemetry key 与 `parseTelemetryObject` key 长度上限检查（空/超长跳过）。
- 回归测试：`TestParseInboundRobustness`（22 个表驱动用例 + binary_sensor bool 断言）、`FuzzParseInbound`（16 个种子语料，普通 `go test` 会执行种子；任意 topic/payload 不得 panic）。

### P3-1【低】`mqtt_client connected` 事件对新连接从不发出（走读额外发现）

- 现象：mochi 顺序为 `OnConnect`（`server.go:437`）早于 `OnConnectAuthenticate`（`server.go:443`）；修复前 `OnConnect` 查 `clients[cl.ID]`，全新连接此时还没有 entry → 不发 `connected` 事件（只有同 ClientID 接管时会用旧 entry 误发）。
- 修复：`connected` 事件改在 `OnConnectAuthenticate` 写入 entry 后发出；`OnConnect` 改为 no-op。
- 回归测试：`TestClientLifecycleEvents`（连接→`EvMqttClient connected`；断开→`disconnected`）。

### P3-2【低】统计口径与文档偏差

- `Stats.MsgsSent` 按发布事件计（`OnPublished` 非 inline），不是按订阅者投递次数；Stats 为进程累计，不随 `Reconfigure` 清零；CONTRACT 已注明。`OnSubscribed` 为空实现，订阅数实时从 broker 读取。

---

## 4. 未修但建议的遗留风险

1. **`go test -race` 未执行**：本机 Windows Go 无 cgo C 编译器（`gcc` 不在 PATH，`CGO_ENABLED=0`；`go test -race` 报 "requires cgo"）；尝试安装/借用 WSL Ubuntu-22.04 的 `gcc` 但 WSL 无 Go 工具链且无外网（`curl https://go.dev/dl/...` http=000），无法下载 Linux Go。已用高并发场景测试（接管、热重配等待 worker、在线 ACL 刷新、SSE + 发布并发）与严格的锁顺序设计缓解；建议在具备 cgo 的 Linux/CI 环境补跑 `go test -race ./internal/mqttbroker ./internal/api`。
2. **retained 非持久化**：mochi v2.7.9 默认 retained 仅存内存，网关进程重启后丢失；启动不再做 retained 回放（原本就不存在持久存储）。若需要"重启后设备 meta/availability 仍在"，需在 `store` 增加 retained 表或让设备连接时重发 retained。
3. **既有订阅在 ACL 收紧后仍留在 broker**：`ApplyUserChange` 刷新 `AuthInfo` 后，旧订阅的后续投递会被 `OnACLCheck(read)` 拒绝（不泄露），但 `Status` 的 `subscriptions` 列表仍显示旧 filter，且 mochi 丢弃被拒投递时无指标；如需干净状态可增加"重配时清理不再允许的订阅"。已确认拒绝不会断开连接（符合契约）。
4. **历史遗留非法 topics 数据**：板端 `mqtt_users=0` 无历史数据；若未来从旧版本升级且库中存在修复前写入的非法 topics，ACL 仍会按库值放行，直到通过 API 更新一次（更新时校验会要求修正）。可在启动时做一次性清洗。
5. **密码修改不踢人在线连接**：已按"保持会话、仅新连接生效"写入契约；若希望改密即踢出，需要产品侧确认（改动点仅在 `handlers_mqtt.go` 调用 `ApplyUserChange` 前注入 `Enabled=false` 再恢复，需权衡误踢风险）。
6. **ESPHome 通配语义**：`inferStyle` 将任意非 `cca80/`、非 Tasmota 前缀 topic 按 ESPHome 解析；`admin` 账号可发布任意 `cca80/...` 主题并触发自动注册（`auto_register=true` 时）；`device`/`readonly` 受 ACL 限制不受影响。属于既有设计，如收紧可增加可注册前缀白名单。
7. **`accept-live.ps1` 未改造/未重跑**：面板 SSO 整合后其 A/C 段（经 `:80/iot/` 的 IoT 密码登录）已不适用（上一轮已记录）；本轮 MQTT 验证改用独立探针 `docs/evidence/mqtt-board-check.txt`。
8. **审计日志留存**：本轮测试通过 API 产生的 `audit_logs` 条目（mqtt_user_* / device_create/delete / rule_create/delete / device_command 等）作为审计轨迹保留，未删除；`rule_logs` 中临时规则行已清理。
9. **板端并发活动**：验证期间面板团队也在板端运行 `ui-smoke`（`rules`/`rule_logs`/`audit_logs` 计数随其波动、BLE 自动发现使 `devices` 由 102 增至 116）。本轮未触碰面板/规则/非临时设备；DB 计数对比见 §5.3。
10. **`/tmp/acc_upstream.pid`**：板端 `/tmp` 仍有一个上一轮遗留的 `acc_upstream.pid`（非本轮产生，未处理）。

---

## 5. 实测证据与命令

### 5.1 单元测试 / 静态检查（本机）

- `go vet ./...`：exit 0，0 行输出。
- `gofmt -l internal cmd web`：clean。
- `go test -count=1 -cover ./...`：全部 ok（`internal/mqttbroker` 88.0%、`internal/api` 81.5%、`internal/rules` 84.2%、`internal/registry` 72.9%、`internal/store` 79.4%、`internal/notify` 95.5%、`internal/ble` 72.1%、`internal/config` 58.0%、`internal/model` 100%、`web` 75.0%）。
- 修复前红测：`go test ./internal/mqttbroker/ -run 'TestPublishIngestedExactlyOnce|...' -count=1 -timeout 180s` 记录于 `.scratch/mqtt-red-before-fix.txt`（a/b/d/f/g 失败或挂死、h 多项失败）；修复后同组用例全部 PASS，另有 `-v` 清单在 `docs/evidence/go-tests.txt`。
- `go test -race`：本机不可用（见 §4.1），attempt 记录在 `docs/evidence/go-tests.txt` 末尾。

### 5.2 构建与部署

```
.\scripts\build.ps1 -Version 0.1.0      # 输出 .scratch\build-mqtt.out；build_time=2026-12-25T17:34:36Z
# dist\cca80-iot 13,893,792B sha256 de8b2d707c33f3e092136bc8d1bceb5b499be2afef57df49a418b029848084bf
.\scripts\deploy.ps1 -SkipBuild -AdminPassword ''   # 输出 .scratch\deploy-mqtt.out；仅重启 cca80-iot.service
```

部署后板端快照（`docs/evidence/mqtt-board-check.txt` 末尾）：`sha256 de8b2d70…084bf` 与 dist 一致、`/opt/cca80-iot/cca80-iot` 13,893,792B 时间 `2026-12-25 17:35:25 UTC`；`MainPID=30711`、`ActiveState=active`、`Description=firerouterIoT Gateway (cca80-iot)`；`boot_id=ab63f5cd-…`（未重启板子）；监听 `127.0.0.1:8090`、`*:1883`、`*:80`；`/etc/cca80-iot/config.json` sha `75c7c305…1c0dbd` 未变、`/etc/firerouter/sso.key` sha `01a12186…f4584d` 未变、unit sha `39b83a0a…dd573` 未变；`cca80-panel`/`relayd`/`cca80-iot` 均 active；DB 备份 `/tmp/iot.db.bak-20261225T171852Z`（176128B）仍在。

### 5.3 板端真机验证（`docs/evidence/mqtt-board-check.txt`，最终 run3：53 PASS / 0 FAIL）

命令（凭据运行时从面板 `ui-smoke.mjs` 读取，仅注入环境变量，不写入证据）：`.\.scratch\mqtt_live.exe`（源码 `.scratch/mqtt_live/main.go`，使用面板会话经 `:80/iot/api/**` + paho 直连 `192.168.1.253:1883` + SSE 订阅计数）。

验证项与结果（全部 PASS）：
- 认证：匿名连接 `not Authorized`；错误密码拒绝；未知账号拒绝；合法 device 账号连接成功；禁用/删除账号新连接被拒；旧密码改密后新连接被拒/新密码可连。
- ACL：device 订阅自有 `cca80/<addr>/set` 0x01；订阅 `cca80/otherdev/#`、`cca80/#`、`cca80/<addr>/+/state`（无额外 topics 时）均 0x80；越权发布被拒踢。
- 单条遥测精确一次：单条 QoS1 `cca80/<addr>/telemetry {"temperature":23.5}` → 遥测记录 count=1、规则日志 logs=1、SSE `telemetry`=1、`device_state`=1、`rule_triggered`=1；本轮 4 条非 inline 发布 `msgs_received` 增量=4（无翻倍）。
- retained：两次 retained `meta` 各产生 1 次 `device_changed`（`model` 依次 `wk-model-1`→`wk-model-2`，共 2 次 updated）；retained `telemetry/ret_metric` 记录 1 条且 SSE telemetry=1；无重复入站。
- 在线 ACL 生效：`PUT topics=["cca80/<addr>/+/state"]` 后同一连接 re-subscribe 得 0x01（连接保持）；`PUT topics=[]` 后同一连接再订阅得 0x80（连接保持）；`PUT role=readonly` 后同一连接发布被踢断；`PUT enabled=false` 立即断开（`disconnected=1` 入审计）；`PUT enabled=true` 后以新密码重连成功；`DELETE` 立即断开且新连接被拒；改密不断开既有连接。
- 服务端命令到设备订阅：`POST /iot/api/devices/<id>/command {"command":"set","params":{"power":"ON"}}` → 200 result `published`，设备真实收到 `cca80/<addr>/set` payload `{"command":"set","params":{"power":"ON"}}`；`set:bad/key`、`set:` 均 400 `invalid_params`。
- 账号 API：`topics` 非法 5 类全 400 `invalid_topics`；admin 带 topics 400；`GET /api/mqtt/users` 含临时账号且无哈希/明文；`GET /api/mqtt/status` 连接中显示临时客户端（clients=1），空闲时 `"clients":[]`（非 null）。
- 清理：探针 `defer cleanup` 删除临时规则（200）、临时 MQTT 账号（200）、临时设备（200，`device_delete` 级联清理遥测/事件）；板端另用 python3 删除 `rule_logs` 中 `rule_name LIKE 'wk-temp-rule-%'` 残余行（每轮 1 行）。

DB 计数对比（只读查询，测试前/后）：

| 表/项 | 测试前（DB_PRE） | 测试后（DB_POST） | 说明 |
|---|---|---|---|
| devices | 116（ble 116） | 116（ble 116） | 临时设备已删；BLE 自动发现使总数较早期 102 增加，非本轮改动 |
| devices_ble | 116 | 116 | 全部临时非 BLE 设备已清理（leftover_devices=0） |
| mqtt_users | 0 | 0 | leftover_mqtt_users=0 |
| telemetry | 0 | 0 | leftover_telemetry=0（设备删除级联） |
| events | 0 | 0 | leftover_events=0 |
| rules | 1 | 1 | 面板团队并发 `ui-smoke`（`dbg-edit-rule`）在测试窗口内创建/删除导致中段波动；本轮临时规则已删，leftover_rules=0 |
| rule_logs | 24 | 27 | 面板并发 ui-smoke 产生（测试期间另有 2 条 `wk-temp-rule-%` 已清）；本轮 `wk-temp-rule-%` 记录已清（leftover_rule_logs=0） |
| audit_logs | 246 | 302 | 含本轮 API 操作审计（mqtt_user_create/update/delete、device_create/delete、rule_create/delete、device_command）与面板并发操作；审计轨迹保留 |
| users / sessions | 1 / 19 | 1 / 19 | 未变（管理员密码未改） |
| site_name（kv settings） | firerouterIoT | firerouterIoT | 未变 |

> 注：面板团队在测试窗口内同时验收整合页面（`ui-smoke` 反复创建/删除 `dbg-edit-rule`、`ui-smoke-tmp-*`），因此 `rules`/`rule_logs`/`audit_logs` 的瞬时值受其影响；已单独校验本轮临时对象残留全部为 0，未触碰面板的规则/设备/配置。

---

## 6. 文档与契约同步

- `docs/CONTRACT.md` §3.4：补充 topics 校验与 400 `invalid_topics`；PUT 语义细化为 role/device_id/topics/enabled 即时推送在线连接、禁用/删除断开在线连接、修改密码仅新连接生效；补充 retained 入站与统计口径说明。
- `docs/CONTRACT.md` §5.2：注明无持久 retained 存储、网关不做启动/连接时 retained 回放（`OnPublish` 统一入站一次）。
- `docs/ACCEPTANCE_REPORT.md` §16（manifest 修复 + `firerouterIoT` 改名）与 §17（本轮 MQTT 走读修复，摘要并链接本文档）、头部版本行同步为当前二进制。
- `README.md` 标题/状态行同步当前二进制与文档索引。
- 证据：`docs/evidence/mqtt-board-check.txt`、`docs/evidence/go-tests.txt`（已刷新）。