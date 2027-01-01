// Package deviceprofile 描述 firerouter 运行设备的静态能力与板级适配参数。
//
// 运行时从 /etc/firerouter/device.json 读取；文件缺失或损坏时回退到内置的
// cubieboard4（CC-A80）配置，保证现有镜像和开发环境兼容。
// 平台通用代码不应直接写死接口名、MAC、网关或策略表号，而应通过本包获取。
package deviceprofile

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// BuildProfileB64 由构建脚本通过 -ldflags -X 注入，内容为 boards/<id>/profile.json
// 的 Base64 编码。它是“编译期 board profile 宏”：不同板子在各自构建时注入对应
// profile，同一份平台代码无需改源码。运行时仍优先读取 /etc/firerouter/device.json，
// 缺失或损坏时回退到编译期内置 profile，再回退到 cubieboard4 兼容默认值。
var BuildProfileB64 string

const (
	// DefaultPath 是镜像内安装的设备 profile 路径。
	DefaultPath = "/etc/firerouter/device.json"
	// EnvProfilePath 可用于测试/调试覆盖 profile 路径。
	EnvProfilePath = "FIREROUTER_DEVICE_PROFILE"
	// LegacyEnvProfilePath 保留旧环境变量兼容。
	LegacyEnvProfilePath = "CCA80_DEVICE_PROFILE"

	ModeRelaydSTARepeater = "relayd-sta-repeater"
	BridgeMACUplink       = "uplink"
)

// Features 设备能力开关。
type Features struct {
	WiFi         bool `json:"wifi"`
	Bluetooth    bool `json:"bluetooth"`
	Relayd       bool `json:"relayd"`
	Audio        bool `json:"audio"`
	HardwareKeys bool `json:"hardware_keys"`
}

// Uplink 上行网络接口描述。
type Uplink struct {
	Kind             string `json:"kind"` // wifi / ethernet
	Interface        string `json:"interface"`
	RegulatoryDomain string `json:"regulatory_domain,omitempty"`
}

// LAN 下行/桥接接口描述。
type LAN struct {
	Interfaces    []string `json:"interfaces"`
	Bridge        string   `json:"bridge"`
	Dummy         string   `json:"dummy,omitempty"`
	BridgeMAC     string   `json:"bridge_mac"` // uplink=跟随上行接口 MAC；空/其它=不强制
	UplinkPromisc bool     `json:"uplink_promisc,omitempty"`
}

// Management 管理面地址描述。
type Management struct {
	Interface   string `json:"interface"`
	Label       string `json:"label,omitempty"`
	DefaultCIDR string `json:"default_cidr"`
}

// Tables relayd/策略路由使用的路由表号。
type Tables struct {
	Main     int `json:"main"`
	Upstream int `json:"upstream"`
	LAN      int `json:"lan"`
}

// Metrics 策略路由 metric。
type Metrics struct {
	Default int `json:"default"`
	Link    int `json:"link"`
}

// Routing 路由策略描述。
type Routing struct {
	UplinkGateway string  `json:"uplink_gateway"` // from-dhcp 或显式 IPv4
	Tables        Tables  `json:"tables"`
	Metrics       Metrics `json:"metrics"`
}

// FirstBootDHCP 首启自动 DHCP 的默认参数。
type FirstBootDHCP struct {
	Enabled bool     `json:"enabled"`
	Start   string   `json:"start"`
	End     string   `json:"end"`
	Gateway string   `json:"gateway"`
	DNS     []string `json:"dns"`
}

// WiFiCapabilities 设备无线模块能力（来自板级 profile 实测声明）。
// 仅声明芯片/固件实际支持的能力，不能按驱动通用宣告推断。
type WiFiCapabilities struct {
	Interface        string `json:"interface,omitempty"`
	STA              bool   `json:"sta"`
	AP               bool   `json:"ap"`
	APSTAConcurrent  bool   `json:"ap_sta_concurrent"`
	APSTANote        string `json:"ap_sta_note,omitempty"`
	APChannelDefault int    `json:"ap_channel_default,omitempty"`
	APChannelMax     int    `json:"ap_channel_max,omitempty"`
	APCountryCode    string `json:"ap_country_code,omitempty"`
}

// Network 网络角色与默认值。
type Network struct {
	Mode          string            `json:"mode"`
	NetplanFile   string            `json:"netplan_file"`
	Uplink        Uplink            `json:"uplink"`
	WiFiInterface string            `json:"wifi_interface,omitempty"`
	WiFi          *WiFiCapabilities `json:"wifi,omitempty"`
	EthernetPorts []string          `json:"ethernet_ports,omitempty"`
	LAN           LAN               `json:"lan"`
	Management    Management        `json:"management"`
	Routing       Routing           `json:"routing"`
	FirstBootDHCP FirstBootDHCP     `json:"first_boot_dhcp"`
}

// Bluetooth 蓝牙配置。
type Bluetooth struct {
	Enabled bool   `json:"enabled"`
	HCI     string `json:"hci"`
}

// OTA OTA 能力描述（Phase 0 仅记录，后续 OTA manifest 使用）。
type OTA struct {
	Transport    string `json:"transport"`
	BootArtifact string `json:"boot_artifact"`
}

// HardwareKeys 板上按键能力（keytool 作为可选插件）。
type HardwareKeys struct {
	Enabled bool   `json:"enabled"`
	Hook    string `json:"hook,omitempty"`
}

// Profile 设备 profile 根结构。
type Profile struct {
	Schema       int          `json:"schema"`
	ID           string       `json:"id"`
	DisplayName  string       `json:"display_name"`
	Arch         string       `json:"arch"`
	Features     Features     `json:"features"`
	Network      Network      `json:"network"`
	Bluetooth    Bluetooth    `json:"bluetooth"`
	OTA          OTA          `json:"ota"`
	HardwareKeys HardwareKeys `json:"hardware_keys"`
}

// BuiltinCubieboard4 返回与 boards/cubieboard4/profile.json 一致的兼容默认值。
func BuiltinCubieboard4() Profile {
	return Profile{
		Schema:      1,
		ID:          "cubieboard4",
		DisplayName: "CC-A80 (Cubieboard4)",
		Arch:        "armv7",
		Features: Features{
			WiFi: true, Bluetooth: true, Relayd: true, Audio: true, HardwareKeys: false,
		},
		Network: Network{
			Mode:        ModeRelaydSTARepeater,
			NetplanFile: "20-firerouter.yaml",
			Uplink: Uplink{
				Kind: "wifi", Interface: "wlan0", RegulatoryDomain: "CN",
			},
			WiFiInterface: "wlan0",
			WiFi: &WiFiCapabilities{
				Interface:        "wlan0",
				STA:              true,
				AP:               true,
				APSTAConcurrent:  false,
				APSTANote:        "AP6330（BCM4330）当前固件不支持 AP+STA 并发：实测创建虚拟 AP 接口返回 Operation not supported (-95)",
				APChannelDefault: 6,
				APChannelMax:     13,
				APCountryCode:    "CN",
			},
			EthernetPorts: []string{"eth0"},
			LAN: LAN{
				Interfaces: []string{"eth0"}, Bridge: "br0", Dummy: "ccadummy0",
				BridgeMAC: BridgeMACUplink, UplinkPromisc: true,
			},
			Management: Management{
				Interface: "br0", Label: "br0:1", DefaultCIDR: "192.168.1.253/24",
			},
			Routing: Routing{
				UplinkGateway: "from-dhcp",
				Tables:        Tables{Main: 16800, Upstream: 16801, LAN: 16802},
				Metrics:       Metrics{Default: 100, Link: 150},
			},
			FirstBootDHCP: FirstBootDHCP{
				Enabled: true, Start: "192.168.1.200", End: "192.168.1.240",
				Gateway: "192.168.1.253", DNS: []string{"223.5.5.5", "114.114.114.114"},
			},
		},
		Bluetooth:    Bluetooth{Enabled: true, HCI: "auto"},
		OTA:          OTA{Transport: "initramfs", BootArtifact: "/boot/uInitrd"},
		HardwareKeys: HardwareKeys{Enabled: false},
	}
}

// Builtin 返回编译期内置的 board profile（若构建时已注入）；否则回退 cubieboard4。
func Builtin() Profile {
	if raw := strings.TrimSpace(BuildProfileB64); raw != "" {
		if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil {
			var p Profile
			if err := json.Unmarshal(decoded, &p); err == nil {
				p.Normalize()
				if err := p.Validate(); err == nil {
					return p
				}
			}
		}
	}
	return BuiltinCubieboard4()
}

// Path 返回当前进程应读取的 profile 路径。
func Path() string {
	for _, key := range []string{EnvProfilePath, LegacyEnvProfilePath} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return DefaultPath
}

// LoadFile 读取并校验 profile 文件。
func LoadFile(path string) (*Profile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("解析设备 profile 失败: %w", err)
	}
	p.Normalize()
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Resolve 读取当前设备 profile；缺失或非法时回退编译期内置 profile。
// 返回值总是非空、已规范化。
func Resolve() *Profile {
	if p, err := LoadFile(Path()); err == nil {
		return p
	}
	p := Builtin()
	p.Normalize()
	return &p
}

// Normalize 为可选字段补默认值；不覆盖 profile 中显式配置的值。
func (p *Profile) Normalize() {
	if p.Schema == 0 {
		p.Schema = 1
	}
	if p.ID == "" {
		p.ID = "unknown"
	}
	if p.Arch == "" {
		p.Arch = "armv7"
	}
	if p.Network.Mode == "" {
		p.Network.Mode = "standalone"
	}
	if p.Network.NetplanFile == "" {
		p.Network.NetplanFile = "20-firerouter.yaml"
	}
	if p.Network.Uplink.Interface == "" && p.Features.WiFi {
		p.Network.Uplink.Interface = "wlan0"
	}
	if p.Network.Uplink.Kind == "" {
		if p.Features.WiFi {
			p.Network.Uplink.Kind = "wifi"
		} else if p.Network.Uplink.Interface != "" {
			p.Network.Uplink.Kind = "ethernet"
		}
	}
	if p.Network.WiFiInterface == "" && p.Network.Uplink.Kind == "wifi" {
		p.Network.WiFiInterface = p.Network.Uplink.Interface
	}
	if p.Network.LAN.Bridge == "" && len(p.Network.LAN.Interfaces) > 0 {
		p.Network.LAN.Bridge = "br0"
	}
	if p.Network.Management.Interface == "" {
		if p.Network.LAN.Bridge != "" {
			p.Network.Management.Interface = p.Network.LAN.Bridge
		} else {
			p.Network.Management.Interface = p.Network.Uplink.Interface
		}
	}
	if p.Network.Routing.UplinkGateway == "" {
		p.Network.Routing.UplinkGateway = "from-dhcp"
	}
	if p.Network.Routing.Tables.Main == 0 {
		p.Network.Routing.Tables.Main = 16800
	}
	if p.Network.Routing.Tables.Upstream == 0 {
		p.Network.Routing.Tables.Upstream = 16801
	}
	if p.Network.Routing.Tables.LAN == 0 {
		p.Network.Routing.Tables.LAN = 16802
	}
	if p.Network.Routing.Metrics.Default == 0 {
		p.Network.Routing.Metrics.Default = 100
	}
	if p.Network.Routing.Metrics.Link == 0 {
		p.Network.Routing.Metrics.Link = 150
	}
	if p.Network.LAN.Interfaces == nil {
		p.Network.LAN.Interfaces = []string{}
	}
	if len(p.Network.EthernetPorts) == 0 && len(p.Network.LAN.Interfaces) > 0 {
		p.Network.EthernetPorts = append([]string{}, p.Network.LAN.Interfaces...)
	}
	if p.Network.EthernetPorts == nil {
		p.Network.EthernetPorts = []string{}
	}
	if p.Network.WiFi != nil {
		if p.Network.WiFi.Interface == "" {
			p.Network.WiFi.Interface = p.Network.WiFiInterface
			if p.Network.WiFi.Interface == "" && p.Network.Uplink.Kind == "wifi" {
				p.Network.WiFi.Interface = p.Network.Uplink.Interface
			}
		}
		if p.Network.WiFi.APChannelDefault == 0 {
			p.Network.WiFi.APChannelDefault = 6
		}
		if p.Network.WiFi.APChannelMax == 0 {
			p.Network.WiFi.APChannelMax = 13
		}
		if p.Network.WiFi.APCountryCode == "" {
			p.Network.WiFi.APCountryCode = p.Network.Uplink.RegulatoryDomain
		}
		if p.Network.WiFi.APCountryCode == "" {
			p.Network.WiFi.APCountryCode = "CN"
		}
	}
	if p.Network.FirstBootDHCP.DNS == nil {
		p.Network.FirstBootDHCP.DNS = []string{}
	}
	if p.Bluetooth.HCI == "" {
		p.Bluetooth.HCI = "auto"
	}
}

// Validate 校验 profile 的必要字段与基础安全约束。
func (p *Profile) Validate() error {
	if p.Schema != 1 {
		return fmt.Errorf("不支持的设备 profile schema: %d", p.Schema)
	}
	if strings.TrimSpace(p.ID) == "" || p.ID == "unknown" {
		return fmt.Errorf("设备 profile 缺少 id")
	}
	if !safeToken(p.ID, 32) {
		return fmt.Errorf("设备 profile id 含非法字符: %q", p.ID)
	}
	if p.Network.NetplanFile != "" {
		nf := p.Network.NetplanFile
		if strings.ContainsAny(nf, "/\\") || strings.Contains(nf, "..") || (!strings.HasSuffix(nf, ".yaml") && !strings.HasSuffix(nf, ".yml")) {
			return fmt.Errorf("设备 profile netplan_file 非法: %q", nf)
		}
	}
	allIfaces := append([]string{p.Network.Uplink.Interface, p.Network.WiFiInterface, p.Network.LAN.Bridge, p.Network.LAN.Dummy, p.Network.Management.Interface}, p.Network.LAN.Interfaces...)
	allIfaces = append(allIfaces, p.Network.EthernetPorts...)
	if p.Network.WiFi != nil {
		allIfaces = append(allIfaces, p.Network.WiFi.Interface)
	}
	for _, iface := range allIfaces {
		if iface == "" {
			continue
		}
		if !safeToken(iface, 15) {
			return fmt.Errorf("设备 profile 接口名非法: %q", iface)
		}
	}
	if p.Network.WiFi != nil && p.Network.WiFi.APSTAConcurrent && !p.Network.WiFi.AP {
		return fmt.Errorf("设备 profile wifi.ap_sta_concurrent=true 需要同时声明 wifi.ap=true")
	}
	if lbl := p.Network.Management.Label; lbl != "" {
		parts := strings.Split(lbl, ":")
		if len(parts) != 2 || !safeToken(parts[0], 15) || !safeToken(parts[1], 15) {
			return fmt.Errorf("设备 profile 管理地址标签非法: %q", lbl)
		}
	}
	if cidr := strings.TrimSpace(p.Network.Management.DefaultCIDR); cidr != "" {
		if err := validateDefaultCIDR(cidr); err != nil {
			return err
		}
	}
	if p.UsesRelayd() {
		if p.Network.LAN.Bridge == "" {
			return fmt.Errorf("relayd profile 缺少 bridge")
		}
		if p.Network.Uplink.Interface == "" {
			return fmt.Errorf("relayd profile 缺少 uplink.interface")
		}
		if p.Network.Management.Interface == "" {
			return fmt.Errorf("relayd profile 缺少 management.interface")
		}
		if p.Network.Routing.Tables.Main == 0 || p.Network.Routing.Tables.LAN == 0 {
			return fmt.Errorf("relayd profile 缺少策略路由表号")
		}
	}
	t := p.Network.Routing.Tables
	seen := map[int]bool{}
	for _, v := range []int{t.Main, t.Upstream, t.LAN} {
		if v <= 0 {
			continue
		}
		if v > 0xFFFF {
			return fmt.Errorf("策略路由表号超出范围: %d", v)
		}
		if seen[v] {
			return fmt.Errorf("策略路由表号重复: %d", v)
		}
		seen[v] = true
	}
	return nil
}

func safeToken(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' || r == ':' {
			continue
		}
		return false
	}
	return true
}

func validateDefaultCIDR(cidr string) error {
	ipStr, prefixStr, ok := strings.Cut(cidr, "/")
	if !ok {
		return fmt.Errorf("管理默认 CIDR 非法: %q", cidr)
	}
	ipStr = strings.TrimSpace(ipStr)
	parts := strings.Split(ipStr, ".")
	if len(parts) != 4 {
		return fmt.Errorf("管理默认 CIDR 非法: %q", cidr)
	}
	var oct [4]int
	for i, part := range parts {
		v := 0
		if part == "" || len(part) > 3 {
			return fmt.Errorf("管理默认 CIDR 非法: %q", cidr)
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return fmt.Errorf("管理默认 CIDR 非法: %q", cidr)
			}
			v = v*10 + int(r-'0')
		}
		if v > 255 {
			return fmt.Errorf("管理默认 CIDR 非法: %q", cidr)
		}
		oct[i] = v
	}
	prefix := 0
	if prefixStr == "" || len(prefixStr) > 2 {
		return fmt.Errorf("管理默认 CIDR 前缀非法: %q", cidr)
	}
	for _, r := range prefixStr {
		if r < '0' || r > '9' {
			return fmt.Errorf("管理默认 CIDR 前缀非法: %q", cidr)
		}
		prefix = prefix*10 + int(r-'0')
	}
	if prefix < 1 || prefix > 32 {
		return fmt.Errorf("管理默认 CIDR 前缀非法: %q", cidr)
	}
	if prefix < 32 {
		ip := uint32(oct[0])<<24 | uint32(oct[1])<<16 | uint32(oct[2])<<8 | uint32(oct[3])
		mask := uint32(0xFFFFFFFF) << (32 - prefix)
		if ip == ip&mask || ip == (ip&mask)|^mask {
			return fmt.Errorf("管理默认地址不能是网络/广播地址: %q", cidr)
		}
	}
	return nil
}

// UsesRelayd 当前设备是否使用 relayd 伪桥模式。
func (p *Profile) UsesRelayd() bool {
	return p.Network.Mode == ModeRelaydSTARepeater || (p.Network.Mode == "" && p.Features.Relayd)
}

// RequiresWiFiSetup 是否把 WiFi 配置作为初始化完成的必要条件。
// 仅当设备具备 WiFi 能力且 WiFi 是上行接口时为 true；纯有线或可选 WiFi 设备为 false。
func (p *Profile) RequiresWiFiSetup() bool {
	return p.Features.WiFi && p.Network.Uplink.Kind == "wifi"
}

// WiFiInterfaceName 返回无线接口名；无 WiFi 能力返回空串。
func (p *Profile) WiFiInterfaceName() string {
	if !p.Features.WiFi {
		return ""
	}
	if p.Network.WiFiInterface != "" {
		return p.Network.WiFiInterface
	}
	if p.Network.Uplink.Kind == "wifi" {
		return p.Network.Uplink.Interface
	}
	return ""
}

// WiFiCapabilities 返回无线能力；未声明 wifi 块时按仅支持 STA 的保守默认处理。
func (p *Profile) WiFiCapabilities() WiFiCapabilities {
	if p.Network.WiFi != nil {
		c := *p.Network.WiFi
		if c.Interface == "" {
			c.Interface = p.WiFiInterfaceName()
		}
		if c.APChannelDefault == 0 {
			c.APChannelDefault = 6
		}
		if c.APChannelMax == 0 {
			c.APChannelMax = 13
		}
		if c.APCountryCode == "" {
			c.APCountryCode = "CN"
		}
		return c
	}
	iface := p.WiFiInterfaceName()
	return WiFiCapabilities{
		Interface: iface, STA: iface != "", AP: false,
		APChannelDefault: 6, APChannelMax: 13, APCountryCode: "CN",
	}
}

// SupportsWiFiAP 无线模块是否支持独立 AP 模式。
func (p *Profile) SupportsWiFiAP() bool {
	return p.Features.WiFi && p.WiFiInterfaceName() != "" && p.WiFiCapabilities().AP
}

// SupportsAPSTA AP 与 STA 并发能力（由 profile 声明，必须基于芯片/固件实测）。
func (p *Profile) SupportsAPSTA() bool {
	c := p.WiFiCapabilities()
	return p.Features.WiFi && p.WiFiInterfaceName() != "" && c.STA && c.AP && c.APSTAConcurrent
}

// EthernetPorts 返回可用有线网口列表（至少包含 LAN 接口，去重）。
func (p *Profile) EthernetPorts() []string {
	out := make([]string, 0, len(p.Network.EthernetPorts)+len(p.Network.LAN.Interfaces))
	seen := map[string]bool{}
	for _, list := range [][]string{p.Network.EthernetPorts, p.Network.LAN.Interfaces} {
		for _, iface := range list {
			if iface != "" && !seen[iface] {
				seen[iface] = true
				out = append(out, iface)
			}
		}
	}
	return out
}

// EthernetPortCount 返回有线网口数量（用于单网口 AP / 多网口路由模式判定）。
func (p *Profile) EthernetPortCount() int { return len(p.EthernetPorts()) }

// UplinkInterfaceName 返回上行接口名。
func (p *Profile) UplinkInterfaceName() string {
	if p.Network.Uplink.Interface != "" {
		return p.Network.Uplink.Interface
	}
	if p.Features.WiFi {
		return p.WiFiInterfaceName()
	}
	return ""
}

// BridgeInterfaceName 返回下行桥接口名（可能为空）。
func (p *Profile) BridgeInterfaceName() string {
	return p.Network.LAN.Bridge
}

// ManagementInterfaceName 返回承载管理地址的接口名。
func (p *Profile) ManagementInterfaceName() string {
	if p.Network.Management.Interface != "" {
		return p.Network.Management.Interface
	}
	if p.Network.LAN.Bridge != "" {
		return p.Network.LAN.Bridge
	}
	return p.UplinkInterfaceName()
}

// ManagementLabel 返回管理地址 Linux label（可为空）。
func (p *Profile) ManagementLabel() string {
	return p.Network.Management.Label
}

// DHCPInterfaceName 返回 DHCP 服务绑定接口（默认管理/桥接口）。
func (p *Profile) DHCPInterfaceName() string {
	return p.ManagementInterfaceName()
}

// BridgeMACFollowsUplink 桥 MAC 是否需要与上行接口保持一致（relayd 3 地址模式需要）。
func (p *Profile) BridgeMACFollowsUplink() bool {
	return p.Network.LAN.BridgeMAC == BridgeMACUplink && p.Network.LAN.Bridge != "" && p.UplinkInterfaceName() != ""
}

// UplinkPromisc 是否需要对上行接口开启 promiscuous。
func (p *Profile) UplinkPromisc() bool {
	return p.Network.LAN.UplinkPromisc
}

// PolicyTableList 返回需要检查的策略路由表号列表（去重）。
func (p *Profile) PolicyTableList() []int {
	t := p.Network.Routing.Tables
	out := make([]int, 0, 3)
	seen := map[int]bool{}
	for _, v := range []int{t.Main, t.Upstream, t.LAN} {
		if v > 0 && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
