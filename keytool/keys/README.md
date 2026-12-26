# CC-A80 三按键软件适配（PWER / RESET / BOOT）

面向 CC-A80（Cubieboard4，Allwinner A80，Armbian 27.02 trixie，内核 `6.12.123-legacy-sunxi`）。
把板载三个物理按键按需求适配：

| 按键 | 丝印 / 原理图位号 | 硬件实际连接 | 期望行为 | 实现方式 |
|---|---|---|---|---|
| PWER | `POWER/ON`（SW7） | AXP809 的 `PWRON`（PEK 电源键输入），Linux 侧是 `/dev/input/event0`（`axp20x-pek`，`KEY_POWER`=116） | 按住 **5 秒** → 正常关机 | `cca80-keyd` 读取 evdev 计时，到 5 s 先改写 AXP809 硬件强制断电时间到 10 s，再执行 `systemctl poweroff`；短按只记日志、无动作 |
| RESET | `RESET`（SW6） | 经 510 Ω + 10 nF 直接拉低 **AP-RESET#**（A80 的 RESET 引脚，球 C26；同一网络还连 AXP806 的 PWROK 脚 15）。纯硬件复位线，没有接任何 GPIO/中断 | 按住 **5 秒** → 恢复出厂设置 | **硬件做不到"长按 5 秒检测"**：按下瞬间 SoC 立即复位、松开才重新启动，Linux 在内核未运行，无法计时。改为等效手势：**60 秒内连续按 3 次 RESET（即连续 3 次 RESET 键硬复位）** → 开机早期触发 `cca80-factory-reset`。**拔电再上电不算**（用 AXP809 PEK 寄存器做持久标记区分硬复位与断电重启，见 2)） |
| BOOT | `U_BOOT`（SW8） | 经 10 Ω 拉低 A80 的 `U_BOOT` 启动模式脚（球 A21）。BROM 上电时采样，为低则停在 FEL/USB 烧录模式 | 按住 BOOT 上电 → 进入 boot 升级（FEL）模式 | **无需任何软件**：这是 SoC 硬件行为，Linux 下该脚不是 GPIO、也不可见。保持原样，仅提供验证方法（见下） |

> 结论依据：方糖电子官方原理图 `docs/cc_a80_v1.2_141203.pdf`（CC-A80 V1.2，2014-12-03）
> - 第 8 页 PMIC：SW7 → R27 1K → AXP809 pin12 `PWRON`；SW6 → R36 510R → `AP-RESET#`；AXP806 pin15 `PWROK` → R9 0R → `AP-RESET#`
> - 第 6 页 CPU-B：`U_BOOT` 网络 → A80 球 A21 `UBOOT`；SW8 经 R354 10R 拉低 `U_BOOT`
> - 局部放大图：`docs/p8_sw7-08.png`、`docs/p8_sw6-08.png`、`docs/p8_axp806-08.png`、`docs/p6_sw8-06.png`
> - 原厂 `sys_config`（`cubieboard4.fex`）里 `keyen_flag = 0`、无 `[fel_key]` / `[recovery_para]`，说明全志 boot0 的"按键进 recovery"没有启用；BOOT 键完全走 BROM 的 UBOOT 引脚，与 Linux 无关。

## 当前按键行为速查（v1.1，已部署到板端）

| 按键 | 当前行为 |
|---|---|
| **PWER**（电源键） | 短按（< 5 秒）：不关机，只记日志（`PWER pressed` / `PWER released … -> no action`）；按住 **5 秒**：发起正常关机（`systemctl poweroff --no-wall`），同时把 AXP809 硬件强断时限设为 10 秒，留出关机收尾时间；一直按到 10 秒会被硬件强制断电；logind 的默认"短按关机"已改为忽略（`HandlePowerKey=ignore` + keyd 独占 event0） |
| **RESET** | 按下即硬件复位重启（原生行为，软件无法感知"长按 5 秒"）。等效手势：**每次开机 60 秒内连续按 3 次 RESET** → 恢复出厂（恢复安装时的 39 项基线配置）并自动重启；正常关机/重启会清零计数；**拔电再上电一律不计数**（靠 AXP809 REG 0x36 标记区分硬复位与断电重启） |
| **BOOT** | 纯硬件启动模式脚：**按住 BOOT 再上电** → BROM 进入 FEL/USB 升级模式（PC `lsusb` 可见 `1f3a:efe8`），不读 eMMC、不进 Linux；正常上电不按即正常启动；软件无需干预 |

补充：RESET 计数只认真正的复位键（或看门狗、`reboot -f` 这类 SoC 复位但 PMIC 没断电的情况）；另外正常关机后若 DC 没拔，下次按 PWER 开机可能要按住约 3 秒（标记的 disarm 值），启动后自动恢复为 1 秒。

## 安装内容

| 路径 | 说明 |
|---|---|
| `/usr/local/sbin/cca80-keyd` | 静态 armhf 单个可执行文件（`cca80-keyd.c`）。子命令：`daemon` / `reset-tick` / `reset-clear` / `status` / `selftest` |
| `/usr/local/sbin/cca80-factory-reset` | 恢复出厂脚本（`--snapshot` 拍快照 / `--status` 看漂移 / `--dry-run` 演练 / `--no-reboot`） |
| `/etc/cca80-keys/keyd.conf` | 配置：`POWER_HOLD_MS=5000`、`PEK_SHUTDOWN_MS=10000`、`RESET_COUNT=3`、`RESET_WINDOW_S=60`、`DRY_RUN`、`NO_GRAB` |
| `/etc/systemd/system/cca80-keyd.service` | 常驻守护：占用（EVIOCGRAB）`axp20x-pek` 事件设备，`Restart=always` |
| `/etc/systemd/system/cca80-resetboot.service` | 开机 oneshot：`reset-tick` 读 AXP809 标记判断本次启动是否为 RESET 硬复位并计数/重新武装标记；正常关机/重启时 `ExecStop=reset-clear` 清零并写 disarm 标记 |
| `/etc/systemd/logind.conf.d/10-cca80-keys.conf` | `HandlePowerKey=ignore`（双保险，避免 logind 对短按关机） |
| `/var/lib/cca80-keys/factory-baseline/` | 出厂基线快照（安装时自动拍一次） |
| `/var/lib/cca80-keys/reset.state` | RESET 计数状态：`clean=` / `resets=` / `last=` |
| `/usr/local/share/doc/cca80-keys/README.md` | 本文件 |

## 行为细节

### 1) PWER 长按 5 秒关机
- 按下：`/dev/input/event0` 收到 `KEY_POWER` 1；`cca80-keyd` 记时。
- < 5 s 松开：仅写 journal（`PWER released after N ms (< 5000 ms) -> no action`），不关机。
- 按住到 5 s：写 `/sys/devices/platform/soc@20000/8003400.rsb/sunxi-rsb-3a3/axp221-pek/shutdown` = `10000`（AXP809 硬件强断从原来的 6000 ms 放宽到 10000 ms，给系统 5 秒收尾），然后 `systemctl poweroff --no-wall`。
- 若一直按着不放：到 10 s AXP809 硬件强制断电（与原来 6 s 行为同类，只是延后）；正常 5 s 松手则不会触发硬件断电。
- systemd-logind 默认 `HandlePowerKey=poweroff` 会抢短按，所以守护进程对 `event0` 做了 `EVIOCGRAB` 独占，并同时写 logind drop-in `ignore`；`NO_GRAB=1` 可关闭独占（调试 keymon 时用）。

### 2) RESET：连续 3 次 RESET 键硬复位 = 恢复出厂（拔电上电不计）
`cca80-resetboot.service` 每次开机最早执行 `cca80-keyd reset-tick`。

**为什么能区分"RESET 键硬复位"和"拔电又上电"**：RESET 键只拉低 A80 的 nRESET，AXP809 本身不断电；而拔 DC 会让 AXP809 复位、寄存器回到上电默认值。因此用 AXP809 的 PEK 寄存器 **REG 0x36**（复位默认 `0x59`，不属于 RTC 电池备份域）做持久标记，经 mainline `axp221-pek` 驱动自带的两个 sysfs 文件读写：

| sysfs（`.../sunxi-rsb-3a3/axp221-pek/`） | 对应 REG 0x36 位 | 写入取值 | 上电默认（`0x59`） |
|---|---|---|---|
| `shutdown` | bits[1:0] 硬件强断时长 | 4k/6k/8k/10k ms，本方案用 **10000 = 已武装（armed）** | 6000 ms |
| `startup` | bits[7:6] 开机按住时长 | 128/1000/2000/3000 ms，本方案用 **3000 = 已解除（disarm）**，**1000 = 正常** | 1000 ms |

> 为什么不直接写 PMIC 寄存器：内核 regmap debugfs 的 `registers` 在此内核里是 `0400` 只读（`REGMAP_ALLOW_WRITE_DEBUGFS` 未定义，root 可以 open 但 write 返回 `EINVAL`），所以改用驱动暴露的这两个可写 sysfs 字段，语义正好是"PMIC 掉电即复位、SoC 复位保持不变"。REG 0x36 默认值 `0x59` 见 `docs/axp809_datasheet_v1.0.pdf` §10.2.28。

每次开机 `reset-tick` 读 `shutdown`+`startup` 判断本次启动来源：

| 读到 `(shutdown, startup)` | 判定 | 计数动作 |
|---|---|---|
| `(10000, 1000)` | **armed**：标记扛过了 SoC 复位 → RESET 键硬复位（或其它非断电复位，如看门狗/`reboot -f`） | 上一次是干净启动 → `resets=1`；否则窗口内 `resets+1`，超时从 1 重计 |
| `(*, 3000)` | **disarm**：`reset-clear` 在正常重启前写的 | `resets=0`、`clean=1` |
| `(6000, 1000)` | PMIC 上电默认：**拔过电/首次上电** | `resets=0`、`clean=1`，**不计数** |
| 其它 | 未知 | `resets=0`、`clean=1`，不计数 |

判断完后（未触发恢复出厂时）`reset-tick` 把标记重新写回 armed：`startup=1000`、`shutdown=PEK_SHUTDOWN_MS(10000)`；读不到 sysfs 时记日志、禁用计数（宁可恢复出厂手势失效也不误触发）。`reset-clear`（正常关机/重启时执行）只写 `startup=3000`（不动 `shutdown`，这样长按 PWER 关机时哪怕手指还按着，硬件强断时长仍是 10 s，不会打断正常关机收尾），随后 systemd 重启/断电；正常重启后 PMIC 不断电，下次开机靠 `startup=3000` 判为干净重启。

所以从一次正常启动状态开始：按 RESET → 自动重启（标记 armed 保留，计数 1）；再按 RESET（计数 2）；再按 RESET（计数 3）→ 触发 `cca80-factory-reset --auto --reason "RESET key x3"`，脚本恢复基线后 `systemctl reboot --no-block`（该次重启经 `reset-clear` 写 disarm → 恢复后首次启动判为干净）。
- 3 次必须在相邻两次开机间隔 ≤ `RESET_WINDOW_S`（60 s）内；正常关机/重启会清零；
- **连续拔电又马上上电（无论几次、间隔多短）一律不计数**：PMIC 掉电后 REG 0x36 回到 `0x59`，开机判定为"冷上电"并清零计数；
- 正常关机时 `reset-clear` 同样写 `startup=3000`；若关机后 DC 仍插着（PMIC 仅关闭输出、寄存器可能保持），下次按 PWER 开机可能需按住约 3 s 才能上电（开机延时暂时还是 disarm 值），启动后 `reset-tick` 会写回 1000 ms；拔掉 DC 则彻底回到默认。
> 为什么不做"长按 5 秒"：RESET 键直接短接 AP-RESET#，按住期间 A80 一直处于复位态，没有任何代码在运行，时间无法被软件感知；A80/AXP 也没有锁存"复位持续时长"的寄存器。若真需要"长按 5 秒"，只能改硬件（把按键改接到一个空闲 GPIO，或并一路到 GPIO 并加隔离）。

### 3) BOOT 上电进升级（FEL）模式
- 硬件原生行为，按下 SW8 把 `U_BOOT`（球 A21）拉低，BROM 上电采样到低电平即进入 FEL（USB ID `1f3a:efe8`），不读 eMMC、不进 Linux。
- 验证步骤（PC 端）：
  1. 板子断电（拔 DC 或长按 PWER 关机）。
  2. 按住 BOOT 键不松，插入 5V 电源（或接 USB3.0 OTG 到 PC）。
  3. PC 上 `lsusb` 应出现 `1f3a:efe8`；串口 COM4 115200 无 U-Boot/Linux 日志（停在 BROM）。
  4. 松开 BOOT；此时可 `xfel`/PhoenixSuit 烧录；断电重上电即恢复从 eMMC 正常启动。
- 软件侧无法也不需要"适配"；`cca80-keyd` 不碰该脚。

## "恢复出厂设置"的范围（`cca80-factory-reset`）

基线快照在安装时自动拍一次（此后可用 `cca80-factory-reset --snapshot` 刷新），包含：

```
/etc/netplan                      /etc/cca80-iot            /etc/cca80-panel
/etc/cca80-keys                   /etc/firerouter/sso.key   /etc/hostname  /etc/hosts
/etc/ssh/sshd_config              /usr/local/sbin/cca80-relayd-{pre,guard,rollback}.sh
/etc/systemd/system/{cca80-iot,cca80-panel,relayd,cca80-relayd-guard.service,cca80-relayd-guard.timer,cca80-keyd,cca80-resetboot}.service
/etc/systemd/logind.conf.d/10-cca80-keys.conf
/var/lib/cca80-iot/iot.db         （用 sqlite3 在线备份 API 存的单文件快照）
/var/lib/cca80-panel/data.json
```

**不会动**：系统软件包、`/opt` 二进制、SSH 主机密钥、面板的大文件数据（`music/`、`site/`、`backups/`、`proxy/` 等）、`/usr/local/sbin/relayd`。
恢复流程：停 `cca80-iot` / `cca80-panel` → 逐项用基线覆盖 → 删 `iot.db-wal/-shm` 换回快照并修正属主 `cca80-iot:cca80-iot 0600` → `netplan generate` 校验（失败则中止且不重启）→ `systemctl daemon-reload` → `systemctl try-restart cca80-keyd` → 重启。日志：`/var/log/cca80-factory-reset.log` + journal。

手动使用：
```sh
cca80-factory-reset --status        # 看基线元信息 + 当前配置相对基线的漂移
cca80-factory-reset --dry-run       # 演练，只打印将恢复哪些项
cca80-factory-reset --no-reboot     # 立即恢复但不重启（网络类改动需自行重启生效）
cca80-factory-reset --snapshot      # 把"此刻的配置"重新定为出厂基线
```

## 安装 / 重新部署 / 卸载

WSL（Ubuntu-22.04，有 `arm-linux-gnueabihf-gcc` 与板子 SSH 私钥 `/home/hxp/.ssh/id_ed25519`）：
```sh
bash /mnt/e/work/cca80/keytool/keys/build.sh                 # 交叉编译 cca80-keyd（静态 armhf）
bash /mnt/e/work/cca80/keytool/keys/deploy.sh                # scp 到 /root/cca80-keys-stage 并执行 install.sh
# 可选： deploy.sh --refresh-baseline | --force-config | --uninstall
```
`install.sh` 做的事：安装二进制/配置/unit/logind drop-in → `daemon-reload` → `kill -HUP systemd-logind` → `enable + restart cca80-keyd / cca80-resetboot` → 首次拍基线 → `cca80-keyd selftest` → 打印 `status` 与 journal → `INSTALL_OK`。

## 验证清单（区分已验证 / 待现场按键验证）

### v1.0 已验证（原始部署时在板端实测）
- 原理图走线结论（官方 V1.2 原理图 + `docs/*.png` 放大图）；
- `/dev/input/event0` = `axp20x-pek`，`KEY_POWER`(116)；`axp221-pek/shutdown` 初值 6000、`startup` 1000；
- `cca80-keyd selftest` **PASS**（短按 604 ms 不触发；长按 5012 ms 触发且仅一次）；
- `cca80-keyd.service` / `cca80-resetboot.service` 均 enabled + active；journal 有 `grabbed /dev/input/event0 exclusively`、PEK `shutdown` 6000→10000；logind 日志 `Config file reloaded.`；
- 真实执行一次 `cca80-factory-reset --no-reboot --reason selftest`：39 个基线条目全部恢复（含 `iot.db` 属主 `cca80-iot:cca80-iot 0600`、`data.json` 属主 `cca80`、`sso.key`），`netplan generate` 通过，`/var/log/cca80-factory-reset.log` 有记录；随后 `cca80-iot`、`cca80-panel`、`relayd`、`cca80-keyd`、`cca80-resetboot` 全部 active，面板 `http://127.0.0.1/` 返回 200，`127.0.0.1:8090` 在监听，`br0=192.168.1.253/24`、`wlan0=192.168.1.45/24` 不变，基线漂移为空。

### v1.1 已验证（排除"拔电上电计为硬复位"）
- 根因确认：`/sys/kernel/debug/regmap/sunxi-rsb-3a3/registers` 权限 `0400`、内核未定义 `REGMAP_ALLOW_WRITE_DEBUGFS` → write 一律 `EINVAL`（`/proc/sys/kernel/tainted` 无 `TAINT_USER`），故改用 `axp221-pek/{shutdown,startup}` sysfs 做标记；AXP809 数据手册 §10.2.28：REG 0x36 默认 `0x59`（shutdown=6 s、startup=1 s），且该寄存器非电池备份域，PMIC 掉电即复位；
- 部署后 `cca80-keyd 1.1 selftest` **PASS**，新增 7 条 RESET 计数器检查全过：标记解码（armed/disarm/cold）、5 次快速冷上电不计数、窗口内 3 次硬复位只在第 3 次触发、干净重启清零、2 次硬复位后冷上电清零且再硬复位从 1 起、窗口过期从 1 起；
- 板上实跑（直接调用 `cca80-keyd reset-clear` / `reset-tick`，`DRY_RUN=1` 只测到触发点）：
  - `reset-clear` 把 `startup` 1000→3000（journal 有记录），随后 `reset-tick` 判为 `[clean reboot (disarm marker)]` → `resets=0 clean=1`，并把 `startup` 写回 1000；
  - 标记 armed 时连续 3 次 `reset-tick`：`resets` 1→2→3，第 3 次打印 `RESET-key hard resets confirmed (3 in a row) -> factory reset` + `DRY_RUN: would run /usr/local/sbin/cca80-factory-reset --auto --reason 'RESET key x3'`，计数清零；
  - 把 `shutdown` 写成默认值 6000 模拟 PMIC 掉电后上电：`reset-tick` 判为 `[PMIC cold power-on (defaults)]` → 即使此前已有 2 次硬复位也清零为 `resets=0 clean=1`，并自动把 `shutdown` 写回 10000（重新 armed）；
  - 结束后板子留在 `shutdown=10000 startup=1000 / clean=1 resets=0`，服务 `cca80-keyd`、`cca80-resetboot` 均 active，`/etc/cca80-keys/keyd.conf` 与测试前一致。
- **尚未在真实拔电/真实按键下验证**（需要人在板边操作）：见下方"待现场验证" 1、2、3、6。

待现场按键验证（需要人在板边操作）：
1. **PWER 短按 1 秒** → 不关机；`journalctl -u cca80-keyd -n 5` 看到 `PWER pressed` + `PWER released after … (< 5000 ms) -> no action`。
2. **PWER 按住 5 秒** → 约 5 s 后开始正常关机（串口/SSH 看到 systemd 关机日志，红灯停闪），松开按键；再次按 PWER 应能重新开机（若关机后 DC 未拔且需按住约 3 s 才上电，属 disarm 标记的预期副作用，启动后自动恢复 1 s；拔电再插则无需长按）。开机后 `journalctl -b -1 -u cca80-keyd | tail` 应看到 `PWER held >= 5000 ms -> orderly poweroff requested` 与 `reset-clear: ... AXP809 disarm marker set (startup=3000 ms, restored at next boot)`。
3. **RESET 按一下** → 板子立即硬复位重启（原有行为），重启后 `cca80-keyd status` 里 `reset.state` 为 `clean=0 resets=1`，journal 有 `marker shutdown=10000 startup=1000 [armed marker survived -> RESET-key hard reset]`；随后正常 `systemctl reboot` 一次 → 开机日志 `[clean reboot (disarm marker)]`、`clean=1 resets=0`。
4. **恢复出厂**（真机）：改一处配置（如 `hostname test-x`）→ 每次开机后 60 秒内连续按 3 次 RESET → 第 3 次后自动恢复并重启，`/var/log/cca80-factory-reset.log` 有 `[RESET key x3]` 记录，改动被还原。
5. **BOOT**：按上面 FEL 步骤用 PC `lsusb` 看 `1f3a:efe8`。
6. **拔电上电不计入（本次新增，重点验证）**：正常启动后，**连续 3 次拔 DC 再马上插上（每次间隔 <60 s）** → 每次开机 `journalctl -u cca80-resetboot -b -1 | tail` 应看到 `marker shutdown=6000 startup=1000 [PMIC cold power-on (defaults)] ... -> resets=0 clean=1`（若 PMIC 掉电够彻底；至少 `shutdown=6000` 为默认值），`reset.state` 始终 `clean=1 resets=0`，不会触发恢复出厂；开机后 `cat .../axp221-pek/{shutdown,startup}` 应回到 `10000`/`1000`。也可先按 1 次 RESET（`resets=1`）再拔电上电一次，确认计数被清零为 0。

## 排错

- `journalctl -u cca80-keyd -f`：按键事件、PEK 时间改写、关机触发都在这里。
- `cca80-keyd status`：事件设备、PEK sysfs 路径/数值、reset.state、基线是否存在。
- 若 PWER 短按直接关机：说明 `EVIOCGRAB` 失败（`NO_GRAB=1`？）且 logind 未生效 drop-in；检查 `journalctl -u cca80-keyd | grep grab` 与 `systemctl cat systemd-logind | grep -n HandlePowerKey`，必要时 `systemctl restart systemd-logind`（不影响已建立 SSH）。
- 若 5 s 触发后 10 s 被硬断电（关机没走完）：正常关机耗时超过 5 s，可把 `PEK_SHUTDOWN_MS` 保持 10000 并检查是哪个服务卡住（`systemd-analyze blame` / 关机日志）。
- 若误触发了恢复出厂：`/var/lib/cca80-keys/factory-baseline/` 与 `/var/log/cca80-factory-reset.log` 可查；基线即"安装时的可用配置"，恢复不会影响 SSH/网络连通性。
- 若 RESET 按键 3 次没触发恢复出厂：看 `journalctl -u cca80-resetboot` 每次开机的 `reset-tick: marker shutdown=… startup=… [...]` 行。若显示 `unarmed/unknown` 或 `PEK marker unreadable`：`shutdown` 应为 `10000`、`startup` 应为 `1000`（`cca80-keyd status` 可看，或 `cca80-keyd reset-tick` 会重新武装）；若显示 `PMIC cold power-on` 说明那次确实断过电（PMIC 掉电必然清标记，这是设计行为）。
- 若"拔电上电"仍被计数：确认 `shutdown` 在被计数的开机日志里不是 `10000`。PMIC 只有在 DC 输入/VBAT 完全掉电时 REG 0x36 才会回 `0x59`；如果电池或大电容让 PMIC 保持供电，则硬件层面等同没断电，需要按真实掉电时间判断，可把 `RESET_WINDOW_S` 调小。
- 若干净重启后被误判为冷上电/未武装（少见）：检查 `reset-clear` 日志是否写入 `startup=3000` 失败（sysfs 权限/驱动异常），此时本次重启仍不会计数（只会让这一次 RESET 手势少计 1 次）。
- 卸载：`sh install.sh --uninstall`（保留 `/etc/cca80-keys` 与基线目录）。

## 源文件（E:\work\cca80\keytool\keys）

| 文件 | 说明 |
|---|---|
| `cca80-keyd.c` | 守护进程 + reset 标记/计数 + selftest/status，单文件 C，无第三方依赖（v1.1） |
| `cca80-keyd` | 交叉编译产物（静态 armhf，约 673 KB） |
| `cca80-factory-reset` | 恢复出厂 / 快照 / 状态脚本（POSIX sh + python3 sqlite3 备份） |
| `keyd.conf` | 默认配置 |
| `cca80-keyd.service` / `cca80-resetboot.service` / `10-cca80-keys.conf` | systemd 单元与 logind drop-in |
| `install.sh` / `build.sh` / `deploy.sh` | 板端安装 / WSL 构建 / WSL 部署 |
| `../docs/` | 官方原理图 `cc_a80_v1.2_141203.pdf`（V1.2）、按键区域放大图、AXP809 数据手册 `axp809_datasheet_v1.0.pdf`（REG 0x36 默认值 0x59 依据） |