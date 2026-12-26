# CC-A80 BLE 板端诊断与恢复证据（ble-diagnosis）

- 日期：2026-12-25（板端时间 UTC，会话约 00:50–01:05）
- 目标板：`cubieboard4`（CC-A80 / BCM4330B1，UART BT + SDIO WiFi AP6330）
- 接入方式：Windows → WSL `Ubuntu-22.04` → SSH `root@192.168.1.253`（key `~/.ssh/id_ed25519`）
- 诊断脚本：`.scratch/ble-diag-readonly.sh`、`.scratch/ble-diag-deep.sh`、`.scratch/ble-rebind.sh`、`.scratch/ble-scan-check.sh`、`.scratch/ble-objmgr2.sh`、`.scratch/ble-probe-run.sh`、`.scratch/ble-probe-read.sh`
- 原始输出：同目录 `.scratch/ble-*.out`（仓库 `E:\work\cca80\iot-gateway\.scratch\`）

## 1. 板端环境基线

| 项 | 值 |
|---|---|
| 系统 | Armbian-unofficial 27.02.0-trunk trixie（Debian 13） |
| 内核 | `6.12.123-legacy-sunxi` armv7l |
| BlueZ | `bluetoothd 5.82`（`bluez 5.82-1.1+rpt3`） |
| BT 控制器 | hci0，Bus: UART，`serial0-0`（`7000800.serial`） |
| WiFi | brcmfmac SDIO，wlan0（未触碰） |
| 服务 | relayd / cca80-panel / bluetooth active；cca80-iot inactive；dbus active |

## 2. 恢复前只读排查（失败态）

### 2.1 内核 dmesg（BT 段）

```
[   11.334514] Bluetooth: Core ver 2.22
[   11.419496] Bluetooth: HCI UART driver ver 2.3
[   11.420504] Bluetooth: HCI UART protocol Broadcom registered
[   11.420947] hci_uart_bcm serial0-0: supply vbat not found, using dummy regulator
[   11.437336] hci_uart_bcm serial0-0: supply vddio not found, using dummy regulator
[   11.678656] Bluetooth: hci0: Frame reassembly failed (-84)
[   13.694172] Bluetooth: hci0: command 0x0c03 tx timeout
[   13.694269] Bluetooth: hci0: BCM: Reset failed (-110)
```

- `0x0c03` = HCI_Reset；`-110` = ETIMEDOUT；`-84` = EBADMSG（帧重组失败）。
- 启动阶段 BCM4330 固件下载/复位超时，控制器未就绪。

### 2.2 sysfs / 固件 / 设备树

- `/sys/class/bluetooth/hci0` → `../../devices/platform/soc@20000/7000800.serial/.../serial0-0/bluetooth/hci0`。
- `/lib/firmware/brcm/` 存在 `BCM4330B1.hcd`（54593 B）与 `bcm4330.hcd`（52743 B）。
- `/proc/device-tree/` 下**无** `serial@7000800` 节点；`chosen/stdout-path = serial0:115200n8`。UART 由 hci_uart_bcm 绑定到 `serial0-0`。
- `/sys/bus/serial/drivers/hci_uart_bcm/` 内绑定 `serial0-0`；另有 `hci-ti`、`hci_uart_h5`。
- 启动时 rfkill：BT 节点 `soft=0 hard=0`，未被软/硬屏蔽。
- `/dev/hci0` 设备节点**不存在**（devtmpfs/udev 未创建），但 AF_BLUETOOTH socket 通道可用（`hciconfig`、`hcitool dev` 正常），不构成阻塞。

### 2.3 BlueZ 侧表现（失败态）

```
$ hciconfig -a
hci0:	Type: Primary  Bus: UART
	BD Address: 00:00:00:00:00:00  ACL MTU: 0:0  SCO MTU: 0:0
	DOWN
$ bluetoothctl list            # 空
$ bluetoothctl show            # No default controller available
$ systemctl is-active bluetooth → active
```

- bluetoothd 进程在跑，但 D-Bus 未注册任何 Adapter1（`busctl tree org.bluez` 仅 `/org/bluez`）。

### 2.4 D-Bus 策略与非 root 访问

- 策略文件：`/usr/share/dbus-1/system.d/bluetooth.conf`（`/etc/dbus-1/system.d/` 下无 bluetooth.conf）。
- 关键段：`<policy context="default"> <allow send_destination="org.bluez"/> </policy>` —— 默认上下文即允许访问 org.bluez。
- 用户 `cca80`（uid 999）属组：`cca80, audio, bluetooth(989)`。
- 实测（root 与 cca80 分别执行）：
  - `busctl --system introspect org.bluez /org/bluez/hci0` 成功列出 `org.bluez.Adapter1` 等接口，无 AccessDenied。
  - 非 root 可完成 introspect、扫描、GATT 读取（见 §5、§6）。
- **结论：板端无需新增独立 D-Bus policy 文件；运行时直接走 D-Bus 即可。** 仅特权恢复动作（重启 bluetooth、驱动重绑）需要 sudo helper（见 §7）。

### 2.5 D-Bus 对象枚举注意事项

- `GetManagedObjects` 在路径 `/` 上可返回完整对象树；在 `/org/bluez` 与 `/org/bluez/hci0` 上均返回 `UnknownMethod`。Go 后端枚举对象使用根路径 `/`（已对齐实测）。

## 3. 恢复尝试与结果

### 3.1 第一次：仅 `hciconfig up`（helper 步骤 2 单独执行）

- `hciconfig hci0 up` 后控制器内核层 UP RUNNING，BD Address `02:2C:18:7D:3D:92`，固件补丁成功：

```
[28669.454465] Bluetooth: hci0: BCM: chip id 62
[28669.480501] Bluetooth: hci0: BCM4330B1
[28669.593964] Bluetooth: hci0: BCM4330B1 'brcm/BCM4330B1.hcd' Patch
[28675.098262] Bluetooth: hci0: BCM4330B1 37.4 MHz Class 1 Ampak
```

- 但 `bluetoothctl list` 仍为空：bluetoothd 未注册在控制器生命周期之外复活的 hci0。

### 3.2 第二次：`systemctl restart bluetooth`

- 重启服务后 `busctl tree org.bluez` 仍只有 `/org/bluez`，适配器未出现。

### 3.3 第三次：UART 驱动重绑（最终成功）

顺序（对应 helper 步骤 4）：`systemctl stop bluetooth` → `hciconfig hci0 down` → 卸载/重绑 `serial0-0` 到 `hci_uart_bcm` → `systemctl start bluetooth` → `hciconfig hci0 up`。

```
[28824.322720] Bluetooth: hci0: BCM: chip id 62
[28824.353747] Bluetooth: hci0: BCM4330B1 'brcm/BCM4330B1.hcd' Patch
[28829.850577] Bluetooth: hci0: BCM4330B1 37.4 MHz Class 1 Ampak
[28829.994026] Bluetooth: MGMT ver 1.23
```

成功后：

```
$ bluetoothctl list
Controller 02:2C:18:7D:3D:92 cubieboard4 [default]
$ bluetoothctl show
Controller 02:2C:18:7D:3D:92 (public)
	Manufacturer: 0x000f (15)
	Version: 0x06 (6)  Name: cubieboard4
	Powered: yes
	UUID: Generic Attribute Profile / Generic Access Profile / SIM Access / PnP Information
$ busctl tree org.bluez
└─ /org/bluez
   ├─ /org/bluez/hci0
```

> 根因判断：启动阶段 BCM 固件补丁/复位超时使 hci0 停留在死态；控制器在 bluetoothd 生命周期之外被 `hciconfig up` 救活后，bluetoothd 不会自动补登记，必须经过「停服务 → UART 重绑 → 起服务」的完整周期。helper 脚本已按此顺序实现，并在每步校验 BlueZ 是否可见（`busctl tree` / `bluetoothctl list`）。

## 4. 恢复前后系统状态对比（7 项）

| 项 | 恢复前 | 恢复后 |
|---|---|---|
| uptime | 7:56，3 users | 未变（未重启板子） |
| `ss -lntp` | 22 / 53(systemd-resolve) / 5355 / 8080(panel) | 完全一致，无新增/丢失端口 |
| `systemctl is-active relayd cca80-panel bluetooth cca80-iot dbus` | active active active inactive active | active active active inactive active |
| `ip -4 addr` | br0 `192.168.1.253/24`；wlan0 `192.168.1.45/24` | 完全一致，WiFi/网桥未受影响 |
| hciconfig | DOWN，BD `00:00:00:00:00:00` | UP RUNNING，BD `02:2C:18:7D:3D:92` |
| bluetoothctl | 无控制器 | `Controller 02:2C:18:7D:3D:92 [default]` |
| dmesg 新增错误 | Reset failed (-110) | 无新错误；固件补丁成功、MGMT 1.23 |

恢复过程**未**执行 reboot/poweroff，未触碰 br0/wlan0/relayd/panel/netplan/networkd/wpa，未卸载 brcmfmac/cfg80211。

## 5. 真实 8 秒 BLE 扫描

`bleprobe -scan -sec 8`（root 与 cca80 各跑一次，结果一致）：

```json
{
  "results": [
    {
      "address": "20:23:07:38:EB:5B",
      "address_type": "public",
      "name": "UAF028",
      "rssi": -69,
      "services": ["0000ffb0-0000-1000-8000-00805f9b34fb"],
      "connectable": true,
      "seen_count": 69
    }
  ]
}
```

`bluetoothctl` 同步观察到：`[NEW] Device 20:23:07:38:EB:5B UAF028`，`SetDiscoveryFilter success / hci0 type 7 discovering on`。

## 6. GATT 读取实测（`bleprobe -read 20:23:07:38:EB:5B`）

连接成功、ServicesResolved 通过，枚举到服务与特征：

- 服务 `0000ffb0-...`：特征 `0000ffb1-...`、`0000ffb2-...`（读取返回空，非可读）
- 服务 `00001800-...`（GAP）：特征 `00002a00-...` Device Name → hex `554146303238`，文本 `UAF028`
- 无 SIG 标准读数（电池/温湿度等），`readings`/`meta` 为空属正常。

## 7. Helper 子命令与输出约定

部署物：`deploy/cca80-iot-helper`（POSIX sh，root 执行）。

- 白名单子命令：`ble-status [hci]`（只读）、`ble-recover [hci]`；其它参数退出码 `2`。
- 恢复步骤每行输出：`STEP|<name>|OK|FAIL|<detail>`，同时追加到 `/var/log/cca80-iot-helper.log`。
- 步骤顺序：
  1. `rfkill_unblock`：按 `type=bluetooth` 匹配 rfkill 节点写 `soft=0`（不碰 wlan 节点）；
  2. `hciconfig_up`：`hciconfig <hci> up` 并校验 BlueZ 是否可见；
  3. `restart_bluetooth`：不可见时重启 bluetooth 服务后重试；
  4. `uart_rebind`：仍不可见时停服务 → `serial0-0` 从 `hci_uart_bcm` unbind/bind（失败回退 `modprobe -r hci_uart && modprobe hci_uart`）→ 起服务；
  5. `final_summary`：`hciconfig -a` 摘要。
- 安全约束：脚本内无 reboot/poweroff、无网络接口操作、无 brcmfmac/cfg80211 卸载。
- Go 侧调用：`sudo -n <HelperPath> ble-recover <hci>`；helper 缺失/不可用时适配器降级为非特权只读探测，步骤如实记录。
- 板端 sudoers 当前仅放行 `cca80-panel-helper`；`cca80-iot-helper` 的 NOPASSWD 白名单属于主集成的 sudoers 交付项（待主控补齐）。

## 8. 未覆盖 / 阻塞项

1. **启动期固件补丁失败的根因未完全闭环**：UART 波特率/上电时序/供电（vbat/vddio dummy regulator）属硬件层因素，本次未改动；重启板子后可能复现 hci0 DOWN。helper 覆盖软件恢复周期，硬件层面需后续结合原理图/串口日志确认。
2. 板端无现成 BLE 传感器样例，标准读数（电池/温湿度/气压）解码仅在 fake 后端与单元测试中验证；真机解码路径已在 UAF028 的 GAP 名称读取上跑通。
3. `/dev/hci0` 字符节点缺失未影响当前链路（AF_BLUETOOTH socket）；若后续 BlueZ 版本或插件依赖该节点，需补 udev 规则排查。
4. 交叉编译产物 `.scratch/bleprobe-armv7`（linux/arm/v7，CGO_ENABLED=0）已在板端实测通过；正式部署路径与 systemd 单元由主集成交付。
