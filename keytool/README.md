# keymon — CC-A80 (Cubieboard4 / Allwinner A80) 按键 / GPIO 检测工具

在板端运行后：**按下按键 → 立即打印发生变化的那条 GPIO 的 id 和值**；同时监听 `/dev/input/event*`，板载电源键（AXP809 PEK）也能打印出来。

- 板端已安装：`/usr/local/bin/keymon`（armhf 静态链接，约 531 KB，无依赖，需要 root）
- 本目录：`keymon.c`（单文件源码）、`keymon`（已编译二进制）、`build.sh`、`deploy.sh`、`Makefile`
- `board-gpio-map.txt`：2026-12-26 在板子上 `keymon -l` 的实测快照（368 行全量引脚表）

---

## 1. 快速上手

```bash
ssh root@192.168.1.253
keymon                 # 全量扫描：武装 73 条空闲 GPIO + event0/event1；Ctrl-C 退出
```

典型输出：

```
[+ 12.345678] GPIO  gpio=357  pin=PL5   chip=gpiochip0 line=5  FALLING value=0 (low)
[+ 12.678901] GPIO  gpio=357  pin=PL5   chip=gpiochip0 line=5  RISING  value=1 (high)
[+ 15.000123] INPUT event0 "axp20x-pek"  KEY_POWER code=116  value=1 (press)
[+ 15.300456] INPUT event0 "axp20x-pek"  KEY_POWER code=116  value=0 (release)
```

字段含义：

| 字段 | 含义 |
|---|---|
| `gpio=N` | legacy 全局 GPIO 编号，即 `/sys/class/gpio/gpioN` 的 N（内核 ABI 通用编号） |
| `pin=PL5` | 全志端口名（bank+序号），做设备树/pinctrl 开发时最常用 |
| `chip=gpiochip1 line=130` | 字符设备 `/dev/gpiochipN`  + 芯片内偏移；等价写法 `gpiochip1:130` |
| `FALLING value=0 (low)` | 下降沿、当前电平低；`RISING value=1 (high)` 反之 |
| `INPUT ... KEY_POWER code=116 value=1 (press)` | input 子系统按键事件（`value`: 1=按下 0=松开 2=重复） |

### 自己接按键（推荐姿势）

| 接法 | 命令 | 现象 |
|---|---|---|
| 按键接 GPIO ↔ GND（无外部上拉） | `keymon --bias pull-up` | 空闲=1，按下 `FALLING value=0`，松开 `RISING value=1` |
| 按键接 GPIO ↔ 3.3V（无外部下拉） | `keymon --bias pull-down` | 空闲=0，按下 `RISING value=1`，松开 `FALLING value=0` |
| 已有外部上下拉 | `keymon`（默认 as-is，不碰内部偏置） | 看当前电平方向 |
| 已知是哪个脚，只测它 | `keymon -g PH16 --bias pull-up` | 只申请 PH16 一条线 |
| 不知道是哪个脚 | `keymon --bias pull-up` | 全量扫，按一下就会打印出脚名和编号 |
| 只看板载按键（input 事件） | `keymon -G` | 电源键 → `KEY_POWER code=116` |
| 记录日志 | `keymon -o /root/key.log` | 输出同时追加写入文件 |

> 不指定偏置时（默认 `as-is`），空闲引脚电平不固定（实测 73 条空闲线里 54 条高、19 条低），
> 裸按键接 GND 时引脚可能是 LOW 且悬空，所以**接按键时建议显式加 `--bias pull-up` 或 `--bias pull-down`**。

### 参数

```
keymon [选项]
  -l, --list            列出全部 GPIO 线（状态/方向/电平/占用者）和输入设备后退出
  -g, --gpio SPEC       只监听指定引脚：PL5 / PH6（端口名）、357（全局号）、gpiochip0:5 或 8002c00.pinctrl:3（chip:line）
                        可重复或用逗号分隔，如 -g PH16,PL7
  -c, --chip CHIP       只监听指定 chip：gpiochip0 / gpiochip1 / 8002c00.pinctrl ...
  -G, --no-gpio         不监听 GPIO
  -I, --no-input        不监听 /dev/input/event*
  -d, --debounce MS     软件防抖窗口，默认 30ms；0 关闭
      --bias MODE       as-is（默认）| pull-up | pull-down
  -t, --time SEC        运行 SEC 秒后自动退出（默认一直运行）
  -o, --output FILE     事件同时追加写入 FILE
  -v, --verbose         打印被跳过的线及原因、以及降级为轮询的线
      --force           允许申请没有 pinmux 信息的芯片上的线（AXP PMIC，不建议）
  -h, --help / -V, --version
```

---

## 2. CC-A80 GPIO 资料（已在本板实测）

### 2.1 三个 gpiochip

| 字符设备 | label（pinctrl） | 行数 | legacy gpio 范围 | 端口映射 |
|---|---|---|---|---|
| `/dev/gpiochip0` | `8002c00.pinctrl`（R_PIO） | 96 | 352–447 | PL0–PL31 = 352–383；PM0–PM31 = 384–415；PN0–PN31 = 416–447 |
| `/dev/gpiochip1` | `6000800.pinctrl`（PIO） | 256 | 0–255 | PA0–PH31；`gpio = bank*32 + pin`（PA0=0 … PH31=255） |
| `/dev/gpiochip2` | `axp20x-gpio`（AXP809 PMIC） | 2 | 512–513 | AXP GPIO0/1（控制 PA/PG 供电偏置，**默认不申请**） |

**两个容易踩的坑：**

1. `/dev/gpiochip0` 是 **R_PIO**，而 `/sys/class/gpio/gpiochip0` 是 **PIO**（base 0）；sysfs 下 R_PIO 叫 `/sys/class/gpio/gpiochip352`，AXP 叫 `gpiochip512`。工具的 `gpiochipN:line` 与 `-c/g -g` 用的是 `/dev/gpiochipN`。
2. 主线 sun9i-a80 pinctrl 驱动只给 **132 个 PIO 引脚 + 25 个 R_PIO 引脚**建了线；其余 195 条线在 `/dev/gpiochip*` 里能看到但申请会返回 -517（`unlisted`），工具已跳过。

### 2.2 当前占用 / 复用（2026-12-26 实测，完整表见 `board-gpio-map.txt`）

- **claimed（被驱动占用，7 条）**：PL2 `reset`(WiFi WL-PMU-EN，低有效)、PL4 `host-wakeup`(BT)、PL5 `shutdown`(BT_REG_ON)、PL8 `device-wakeup`(BT_WAKE)、PH6 红灯 `cubieboard4:red:usr`、PH17 绿灯 `cubieboard4:green:usr`、PH18 SD 卡检测 `cd`
- **muxed（复用为外设，77 条）**：PA0-5/7-10/12/13/15-17 千兆网；PC6-16 eMMC；PD0-27 VGA(lcd-controller)；PF0-5 TF 卡；PG0-5 WiFi SDIO；PG6-9 UART2(蓝牙)；PG10-11 I2C3(VGA DDC)；PH12/PH13 UART0(调试串口)；PL6 红外；PN0/PN1 RSB(PMIC)
- **unlisted（pinctrl 驱动未暴露，195 条）/ noinfo（AXP PMIC，2 条）**：跳过
- **free（空闲、可申请，73 条）**：
  `PL0 PL1 PL3 PL7 PL9`、`PM0-4 PM8-15`、`PA6 PA11 PA14`、`PB5 PB6 PB14 PB15 PB16`、`PC0-5 PC17 PC18 PC19`、`PE0-17`（PE1/4/5/9/14-17 等见快照）、`PG12-15`、`PH0-5 PH8-11 PH14-16 PH19-21`
- 73 条空闲线里：**50 条支持双边沿中断（edge-irq）**，**23 条不支持中断、自动降级为 10ms 轮询**（PC0-5、PC17-19、PH0-5、PH19-21、PM10-14），两者都能正常打印。

### 2.3 板载按键（CubieTech 标称：Power key / Reset key / uboot(FEL) key）

| 按键 | 系统内表现 | 状态 |
|---|---|---|
| 电源键 PWRKEY | AXP809 PEK → `/dev/input/event0`，name `axp20x-pek`，`KEY_POWER code=116`；短按打印 press/release，长按（原厂 fex 配 6s）会关机 | 驱动已加载（input0 存在），按键打印待你按一下确认 |
| 复位键 RESET | 按硬件设计直接复位 SoC，Linux 内无事件 | 未单独实测 |
| 刷机键 BOOT/FEL | 上电时 BROM 采样进入 FEL/USB 刷机模式；运行期 Linux 一般不可见。如果它实际接在某条 GPIO 上，`keymon` 会直接打印出来 | 待你按一下实测确认 |

> 三键的软件适配（PWER 长按 5 s 关机 / RESET 60 s 内 3 次 → 恢复出厂 / BOOT 上电进 FEL）和当前行为速查见 **`keys/README.md`**（`cca80-keyd 1.1`，已部署到板端）。

### 2.4 常用已知脚速查

| 功能 | 引脚 | gpio 全局号 | 状态 |
|---|---|---|---|
| 红灯 usr | PH6 | 230 | claimed (leds) |
| 绿灯 usr | PH17 | 241 | claimed (leds) |
| TF 卡检测 | PH18 | 242 | claimed (cd, 高=无卡) |
| 调试串口 UART0 | PH12(TX)/PH13(RX) | 236/237 | muxed（不要申请） |
| 红外接收 | PL6 | 358 | muxed (s_cir_rx) |
| WiFi/BT | PL2/PL4/PL5/PL8 | 354/356/357/360 | claimed |
| PMIC RSB | PN0/PN1 | 416/417 | muxed |
| 用户可用示例（空闲） | PH16 | 240 | free，edge-irq |

资料出处：
- CubieTech 产品页（按键/LED/扩展口列表）：http://www.cubietech.com/product-detail/cubieboard4/
- 全志原厂板级配置 `sys_config/a80/cubieboard4.fex`（linux-sunxi/sunxi-boards，LED=PH6/PH17、WiFi/BT=PL2/4/5/8、IR=PL6、UART0=PH12/13 等）
- 主线设备树 `arch/arm/boot/dts/allwinner/sun9i-a80-cubieboard4.dts` 与 `sun9i-a80.dtsi`（本机内核源码 `/home/hxp/cca80/linux-6.12.y`）
- 本板实测：`keymon -l`（`board-gpio-map.txt`）

---

## 3. 实现要点 / 安全性

- **只申请真正的空闲线**：通过 `/sys/kernel/debug/pinctrl/*/pinmux-pins` 判断，mux 被外设占用（如 UART0、eMMC、网口、WiFi、IR、RSB）或已有 gpio consumer（LED、BT、SD 检测）的线一律跳过，不会把调试串口/网络复用掉。
- **没有 pinmux 信息的芯片默认不碰**（AXP809 gpiochip2 的 GPIO0/1 是供电偏置脚），`--force` 才申请。
- 申请后 **0.4s 稳定期**忽略上电毛刺（实测按 as-is 申请时有 12 条 PE 线在 0.16s 内回落一次，已被抑制）；之后 4~8s 空跑 **0 误报**。
- 软件防抖默认 30ms（sunxi pinctrl 无硬件 debounce）；`-d 0` 关闭。
- 边沿线走 GPIO cdev v2 事件（`GPIO_V2_GET_LINE_IOCTL` + `EDGE_RISING|EDGE_FALLING`）；不支持中断的 23 条线自动回退为 input + 10ms 轮询。
- 需要 root（`/dev/gpiochip*` 为 0600 root:root）和已挂载的 debugfs（本板已挂载）。
- 资源：全量扫描 5s 实测 user 0.036s / sys ~0.3–0.5s；53 条边沿线几乎零开销。

## 4. 已验证 / 待验证

**已验证（2026-12-26，本板 192.168.1.253）：**
- 交叉编译（arm-linux-gnueabihf-gcc -O2 -static）→ 部署到 `/usr/local/bin/keymon` → 运行正常
- `keymon -l`：368 行全量清单，free=73 / muxed=77 / claimed=7 / unlisted=195 / noinfo=2
- `keymon -t N` 全量武装：`armed 73 (edge-irq=50 polled=23) skipped: claimed=7 muxed=77 unlisted/noinfo=197 failed=0`，空跑 0 事件
- `--bias pull-up / pull-down`、`-g`（端口名/全局号/chip:line/label:line 四种写法）、`-c`、`-G`、`-I`、`-o`、`-t`、`--version/--help`、非法参数提示
- 退出后无残留进程，WiFi/SSH 全程正常

**待验证（需要现场按物理按键）：**
- 按下接到空闲 GPIO 的按键 → 打印 `FALLING/RISING` 那两行
- 按一下板载 PWRKEY → `keymon -G` 打印 `KEY_POWER code=116 value=1/0`

实测建议：
```bash
# 1) 把按键接在空闲脚（例如排针上的 PH16）与 GND 之间
keymon -g PH16 --bias pull-up     # 按下: FALLING value=0; 松开: RISING value=1
# 2) 全量扫，顺便确认是哪个脚
keymon --bias pull-up
# 3) 板载电源键（短按，不要长按 6s）
keymon -G
```

## 5. 重新构建 / 部署（Windows 侧）

```powershell
wsl.exe -d Ubuntu-22.04 -u root -- bash /mnt/e/work/cca80/keytool/build.sh
wsl.exe -d Ubuntu-22.04 -u root -- bash /mnt/e/work/cca80/keytool/deploy.sh
```

- 交叉工具链：WSL `arm-linux-gnueabihf-gcc`（11.4.0，静态链接）
- 板子 SSH：`root@192.168.1.253`，WSL 私钥 `/home/hxp/.ssh/id_ed25519`（deploy.sh 默认值，可用 `SSH_KEY=`/`HOST=` 覆盖）