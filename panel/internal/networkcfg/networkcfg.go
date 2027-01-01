// Package networkcfg 定义 firerouter 面板的网络设置模型、校验与板级配置渲染。
//
// 该包不依赖 Linux 命令，便于跨平台单测；/etc 下系统文件的实际读写
// 由 helper/linux 与 panel/netcfg 完成。
package networkcfg

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"firerouter-panel/internal/deviceprofile"
)

// DHCPServer 管理面上 DHCP 服务设置。
//
// Enabled=false 表示关闭；Enabled=true 且 Auto=true 表示只在首次初始化期间
// 自动运行（兼容现有 CC-A80 首启 DHCP 行为）；Enabled=true 且 Auto=false
// 表示用户显式启用，WiFi 配置完成后仍继续运行。
type DHCPServer struct {
	Enabled bool     `json:"enabled"`
	Auto    bool     `json:"auto"`
	Start   string   `json:"start"`
	End     string   `json:"end"`
	Gateway string   `json:"gateway"`
	DNS     []string `json:"dns"`
}

// 面板网络工作模式。
const (
	// ModeWiFiSTARelayd：WiFi STA 上网，eth0/AP 侧经 relayd 伪桥共享上行（3 地址，不依赖 4 地址）。
	ModeWiFiSTARelayd = "wifi_sta_relayd"
	// ModeWiredAP：有线网口上行接入上级路由器，wlan0 作为 AP 桥入 br0 给下游无线设备接入。
	ModeWiredAP = "wired_ap"
)

// WiFiAP 设备自身提供的 WiFi AP 配置。
type WiFiAP struct {
	SSID        string `json:"ssid,omitempty"`
	Password    string `json:"password,omitempty"`
	Hidden      bool   `json:"hidden,omitempty"`
	Channel     int    `json:"channel,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
}

// Settings 面板统一网络设置（权威配置）。
type Settings struct {
	Mode           string     `json:"mode,omitempty"`
	WiFiAP         WiFiAP     `json:"wifi_ap,omitempty"`
	ManagementCIDR string     `json:"management_cidr"`
	ExtraAddresses []string   `json:"extra_addresses"`
	DHCPServer     DHCPServer `json:"dhcp_server"`
}

// NetworkMode 返回规范化后的当前网络模式（旧配置缺省为 WiFi STA + relayd）。
func (s Settings) NetworkMode() string {
	if s.Mode == "" {
		return ModeWiFiSTARelayd
	}
	return s.Mode
}

// APConfigured 是否已保存可用的 AP SSID/密码（不校验强度）。
func (s Settings) APConfigured() bool {
	return strings.TrimSpace(s.WiFiAP.SSID) != "" && s.WiFiAP.Password != ""
}

// Defaults 按设备 profile 生成初始网络设置。
func Defaults(p *deviceprofile.Profile) Settings {
	if p == nil {
		b := deviceprofile.BuiltinCubieboard4()
		p = &b
	}
	mgmtCIDR, err := ValidateMgmtCIDR(p.Network.Management.DefaultCIDR)
	if err != nil {
		mgmtCIDR = "192.168.1.253/24"
	}
	start, end, gateway, dns := defaultDHCPParamsFromProfile(mgmtCIDR, p)
	caps := p.WiFiCapabilities()
	return Settings{
		Mode:           ModeWiFiSTARelayd,
		WiFiAP:         defaultWiFiAP(caps),
		ManagementCIDR: mgmtCIDR,
		ExtraAddresses: []string{},
		DHCPServer: DHCPServer{
			Enabled: p.Network.FirstBootDHCP.Enabled,
			Auto:    p.Network.FirstBootDHCP.Enabled,
			Start:   start,
			End:     end,
			Gateway: gateway,
			DNS:     dns,
		},
	}
}

// Load 读取网络设置 JSON。
func Load(path string) (Settings, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return Settings{}, fmt.Errorf("解析网络设置失败: %w", err)
	}
	if s.ExtraAddresses == nil {
		s.ExtraAddresses = []string{}
	}
	if s.DHCPServer.DNS == nil {
		s.DHCPServer.DNS = []string{}
	}
	return s, nil
}

// Save 原子写入网络设置 JSON。
func Save(path string, s Settings) error {
	if s.ExtraAddresses == nil {
		s.ExtraAddresses = []string{}
	}
	if s.DHCPServer.DNS == nil {
		s.DHCPServer.DNS = []string{}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-network-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// LoadOrDefault 读取设置；文件不存在时返回 profile 默认值。
func LoadOrDefault(path string, p *deviceprofile.Profile) Settings {
	if s, err := Load(path); err == nil {
		return s
	}
	return Defaults(p)
}

// ValidateMgmtCIDR 校验管理 IP（管理接口主地址），返回规范化 CIDR。
// 支持裸 IPv4（默认 /24）；要求 IPv4、前缀 1–32、非网络/广播地址（前缀 <32 时），
// 并拒绝 0.0.0.0/8、127/8、169.254/16、224/4 及以上组播/保留段与 255.255.255.255。
func ValidateMgmtCIDR(cidr string) (string, error) {
	c := strings.TrimSpace(cidr)
	if c == "" {
		return "", fmt.Errorf("管理 IP 不能为空")
	}
	if !strings.Contains(c, "/") {
		ip := net.ParseIP(c)
		if ip == nil || ip.To4() == nil {
			return "", fmt.Errorf("非法 IPv4 地址: %s", cidr)
		}
		c = ip.To4().String() + "/24"
	}
	norm, ip4, _, err := parseCIDRFull(c)
	if err != nil {
		return "", err
	}
	if ip4[0] == 0 || ip4[0] == 127 || (ip4[0] == 169 && ip4[1] == 254) || ip4[0] >= 224 {
		return "", fmt.Errorf("不允许使用保留/组播地址作为管理 IP: %s", cidr)
	}
	return norm, nil
}

// ValidateExtraCIDRs 校验额外地址：0–4 个合法 IPv4 CIDR，拒绝网络/广播地址与重复条目。
func ValidateExtraCIDRs(cidrs []string) ([]string, error) {
	if len(cidrs) > 4 {
		return nil, fmt.Errorf("最多配置 4 个额外地址")
	}
	out := make([]string, 0, len(cidrs))
	seen := map[string]bool{}
	for _, c := range cidrs {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		norm, _, _, err := parseCIDRFull(c)
		if err != nil {
			return nil, err
		}
		if seen[norm] {
			return nil, fmt.Errorf("重复的额外地址: %s", c)
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out, nil
}

// ValidateSingleExtraCIDR 校验单个额外地址 CIDR。
func ValidateSingleExtraCIDR(cidr string) (string, error) {
	norm, _, _, err := parseCIDRFull(strings.TrimSpace(cidr))
	return norm, err
}

func parseCIDRFull(cidr string) (string, net.IP, *net.IPNet, error) {
	if cidr == "" {
		return "", nil, nil, fmt.Errorf("CIDR 不能为空")
	}
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return "", nil, nil, fmt.Errorf("非法 CIDR: %s", cidr)
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return "", nil, nil, fmt.Errorf("仅支持 IPv4: %s", cidr)
	}
	ones, bits := ipnet.Mask.Size()
	if ones < 1 || bits != 32 {
		return "", nil, nil, fmt.Errorf("前缀长度需在 1–32: %s", cidr)
	}
	if ones < 32 && ipnet.IP.Equal(ip4) {
		return "", nil, nil, fmt.Errorf("不能配置网络地址: %s", cidr)
	}
	broadcast := broadcastIP(ipnet)
	if ones < 32 && ip4.Equal(broadcast) {
		return "", nil, nil, fmt.Errorf("不能配置广播地址: %s", cidr)
	}
	return ip4.String() + "/" + strconv.Itoa(ones), ip4, ipnet, nil
}

func broadcastIP(ipnet *net.IPNet) net.IP {
	ip4 := ipnet.IP.To4()
	if ip4 == nil || len(ipnet.Mask) != 4 {
		return nil
	}
	b := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		b[i] = ip4[i] | ^ipnet.Mask[i]
	}
	return b
}

func cidrHostIP(cidr string) string {
	ip, _, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		host, _, _ := strings.Cut(strings.TrimSpace(cidr), "/")
		return host
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.String()
}

func netmaskString(cidr string) string {
	_, ipnet, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil || len(ipnet.Mask) != 4 {
		return "255.255.255.0"
	}
	return net.IP(ipnet.Mask).String()
}

func sameSubnet(a, b string) bool {
	ipA := net.ParseIP(strings.TrimSpace(a)).To4()
	ipB := net.ParseIP(strings.TrimSpace(b)).To4()
	if ipA == nil || ipB == nil {
		return false
	}
	_, ipnet, err := net.ParseCIDR(strings.TrimSpace(a))
	if err != nil && !strings.Contains(a, "/") {
		return false
	}
	_ = ipnet
	return ipInCIDR(ipA, b) && ipInCIDR(ipB, a)
}

func ipInCIDR(ip net.IP, cidr string) bool {
	_, ipnet, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		return false
	}
	return ipnet.Contains(ip)
}

// ValidateDHCPServer 校验 DHCP 设置是否与当前管理网段一致。
// 允许“关闭且地址池为空”的状态（例如 /32 管理地址无法提供 DHCP）。
func ValidateDHCPServer(d DHCPServer, mgmtCIDR string) error {
	if strings.TrimSpace(d.Start) == "" && strings.TrimSpace(d.End) == "" && !d.Enabled && !d.Auto {
		return nil
	}
	if strings.TrimSpace(d.Start) == "" || strings.TrimSpace(d.End) == "" {
		return fmt.Errorf("DHCP 地址池起止地址不能为空")
	}
	start := net.ParseIP(strings.TrimSpace(d.Start)).To4()
	end := net.ParseIP(strings.TrimSpace(d.End)).To4()
	if start == nil || end == nil {
		return fmt.Errorf("DHCP 地址池必须是 IPv4 地址")
	}
	if bytesCompare(start, end) > 0 {
		return fmt.Errorf("DHCP 地址池起始地址不能大于结束地址")
	}
	mgmtIP := net.ParseIP(cidrHostIP(mgmtCIDR)).To4()
	_, ipnet, err := net.ParseCIDR(strings.TrimSpace(mgmtCIDR))
	if err != nil || mgmtIP == nil {
		return fmt.Errorf("管理网段非法: %s", mgmtCIDR)
	}
	if !ipnet.Contains(start) || !ipnet.Contains(end) {
		return fmt.Errorf("DHCP 地址池必须位于管理网段 %s 内", mgmtCIDR)
	}
	ones, _ := ipnet.Mask.Size()
	broadcast := broadcastIP(ipnet)
	if ones < 32 && (start.Equal(ipnet.IP.To4()) || end.Equal(broadcast)) {
		return fmt.Errorf("DHCP 地址池不能包含网络地址或广播地址")
	}
	gateway := strings.TrimSpace(d.Gateway)
	if gateway == "" {
		gateway = cidrHostIP(mgmtCIDR)
	}
	gw := net.ParseIP(gateway).To4()
	if gw == nil {
		return fmt.Errorf("DHCP 网关必须是 IPv4 地址")
	}
	if !ipnet.Contains(gw) {
		return fmt.Errorf("DHCP 网关 %s 必须在管理网段 %s 内", gateway, mgmtCIDR)
	}
	if bytesCompare(gw, start) >= 0 && bytesCompare(gw, end) <= 0 {
		return fmt.Errorf("DHCP 网关 %s 不能落在地址池 %s–%s 内", gateway, d.Start, d.End)
	}
	if mgmtIP != nil && bytesCompare(mgmtIP, start) >= 0 && bytesCompare(mgmtIP, end) <= 0 {
		return fmt.Errorf("管理 IP %s 不能落在 DHCP 地址池 %s–%s 内", mgmtIP, d.Start, d.End)
	}
	for _, dns := range d.DNS {
		if net.ParseIP(strings.TrimSpace(dns)).To4() == nil {
			return fmt.Errorf("非法 DHCP DNS 地址: %s", dns)
		}
	}
	return nil
}

func bytesCompare(a, b net.IP) int {
	a4, b4 := a.To4(), b.To4()
	if a4 == nil || b4 == nil {
		return strings.Compare(a.String(), b.String())
	}
	for i := 0; i < 4; i++ {
		if a4[i] < b4[i] {
			return -1
		}
		if a4[i] > b4[i] {
			return 1
		}
	}
	return 0
}

// ValidateSettings 规范化并校验完整网络设置。
func ValidateSettings(s Settings, p *deviceprofile.Profile) (Settings, error) {
	m, err := ValidateMgmtCIDR(s.ManagementCIDR)
	if err != nil {
		return Settings{}, err
	}
	s.ManagementCIDR = m
	extras, err := ValidateExtraCIDRs(s.ExtraAddresses)
	if err != nil {
		return Settings{}, err
	}
	s.ExtraAddresses = extras
	mgmtIP := cidrHostIP(m)
	for _, ex := range extras {
		if cidrHostIP(ex) == mgmtIP {
			return Settings{}, fmt.Errorf("管理 IP 不能与现有额外静态 IP 重复: %s", mgmtIP)
		}
	}
	if s.DHCPServer.DNS == nil {
		s.DHCPServer.DNS = []string{}
	}
	if strings.TrimSpace(s.DHCPServer.Gateway) == "" {
		s.DHCPServer.Gateway = mgmtIP
	}
	if err := ValidateDHCPServer(s.DHCPServer, m); err != nil {
		return Settings{}, err
	}
	s.Mode = s.NetworkMode()
	if s.Mode != ModeWiFiSTARelayd && s.Mode != ModeWiredAP {
		return Settings{}, fmt.Errorf("不支持的网络模式: %s", s.Mode)
	}
	if p != nil {
		caps := p.WiFiCapabilities()
		if s.WiFiAP.Channel <= 0 {
			s.WiFiAP.Channel = caps.APChannelDefault
		}
		if strings.TrimSpace(s.WiFiAP.CountryCode) == "" {
			s.WiFiAP.CountryCode = caps.APCountryCode
		}
		cc := strings.ToUpper(strings.TrimSpace(s.WiFiAP.CountryCode))
		if len(cc) != 2 || cc[0] < 'A' || cc[0] > 'Z' || cc[1] < 'A' || cc[1] > 'Z' {
			return Settings{}, fmt.Errorf("AP 国家码必须是两位大写字母（ISO 3166-1）")
		}
		s.WiFiAP.CountryCode = cc
		if s.Mode == ModeWiredAP {
			if !p.SupportsWiFiAP() {
				return Settings{}, fmt.Errorf("当前设备无线模块未声明支持 AP 模式")
			}
			if p.EthernetPortCount() < 1 {
				return Settings{}, fmt.Errorf("当前设备没有可用有线网口，无法使用有线 AP 模式")
			}
			ap, err := validateWiFiAP(s.WiFiAP, caps)
			if err != nil {
				return Settings{}, err
			}
			s.WiFiAP = ap
		}
	}
	// 额外静态地址不能落在 DHCP 地址池内（管理接口自身的静态 IP 不应被租给客户端）。
	if s.DHCPServer.Enabled || s.DHCPServer.Auto {
		_, poolNet, _ := net.ParseCIDR(m)
		poolStart := net.ParseIP(strings.TrimSpace(s.DHCPServer.Start)).To4()
		poolEnd := net.ParseIP(strings.TrimSpace(s.DHCPServer.End)).To4()
		if poolNet != nil && poolStart != nil && poolEnd != nil {
			for _, ex := range extras {
				exIP := net.ParseIP(cidrHostIP(ex)).To4()
				if exIP == nil || !poolNet.Contains(exIP) {
					continue
				}
				if bytesCompare(exIP, poolStart) >= 0 && bytesCompare(exIP, poolEnd) <= 0 {
					return Settings{}, fmt.Errorf("额外静态 IP %s 不能落在 DHCP 地址池 %s–%s 内", ex, s.DHCPServer.Start, s.DHCPServer.End)
				}
			}
		}
	}
	return s, nil
}

func validateWiFiAP(ap WiFiAP, caps deviceprofile.WiFiCapabilities) (WiFiAP, error) {
	if ap.SSID == "" {
		return WiFiAP{}, fmt.Errorf("AP 名称（SSID）不能为空")
	}
	if len(ap.SSID) > 32 {
		return WiFiAP{}, fmt.Errorf("AP 名称（SSID）不能超过 32 字节")
	}
	for i := 0; i < len(ap.SSID); i++ {
		if ap.SSID[i] < 0x20 || ap.SSID[i] == 0x7f {
			return WiFiAP{}, fmt.Errorf("AP 名称（SSID）不能包含控制字符或换行")
		}
	}
	if len(ap.Password) < 8 || len(ap.Password) > 63 {
		return WiFiAP{}, fmt.Errorf("AP 密码长度需为 8–63 位")
	}
	for i := 0; i < len(ap.Password); i++ {
		if ap.Password[i] < 0x20 || ap.Password[i] > 0x7e {
			return WiFiAP{}, fmt.Errorf("AP 密码只能包含可打印 ASCII 字符")
		}
	}
	maxCh := caps.APChannelMax
	if maxCh <= 0 {
		maxCh = 13
	}
	if ap.Channel < 1 || ap.Channel > maxCh {
		return WiFiAP{}, fmt.Errorf("AP 信道需在 1–%d 之间", maxCh)
	}
	return ap, nil
}

func defaultWiFiAP(caps deviceprofile.WiFiCapabilities) WiFiAP {
	ch := caps.APChannelDefault
	if ch <= 0 {
		ch = 6
	}
	cc := caps.APCountryCode
	if cc == "" {
		cc = "CN"
	}
	return WiFiAP{Channel: ch, CountryCode: cc}
}

func defaultDHCPParamsFromProfile(mgmtCIDR string, p *deviceprofile.Profile) (start, end, gateway string, dns []string) {
	mgmtIP := cidrHostIP(mgmtCIDR)
	if p != nil {
		defCIDR, err := ValidateMgmtCIDR(p.Network.Management.DefaultCIDR)
		if err == nil && defCIDR == mgmtCIDR && p.Network.FirstBootDHCP.Start != "" && p.Network.FirstBootDHCP.End != "" {
			gw := strings.TrimSpace(p.Network.FirstBootDHCP.Gateway)
			if gw == "" {
				gw = mgmtIP
			}
			dns = append([]string{}, p.Network.FirstBootDHCP.DNS...)
			return strings.TrimSpace(p.Network.FirstBootDHCP.Start), strings.TrimSpace(p.Network.FirstBootDHCP.End), gw, dns
		}
	}
	if p != nil {
		dns = append([]string{}, p.Network.FirstBootDHCP.DNS...)
	}
	start, end, ok := deriveDHCPRange(mgmtCIDR)
	if !ok {
		return "", "", mgmtIP, dns
	}
	return start, end, mgmtIP, dns
}

// deriveDHCPRange 为任意管理网段推导不包含管理 IP 的可用地址池。
// 常见 /24 优先使用 .200–.240（与现有 CC-A80 行为一致）；冲突时换段或缩小。
func deriveDHCPRange(mgmtCIDR string) (string, string, bool) {
	_, ipnet, err := net.ParseCIDR(strings.TrimSpace(mgmtCIDR))
	if err != nil {
		return "", "", false
	}
	base := ipnet.IP.To4()
	if base == nil {
		return "", "", false
	}
	ones, _ := ipnet.Mask.Size()
	mgmtIP := net.ParseIP(cidrHostIP(mgmtCIDR)).To4()
	bcast := broadcastIP(ipnet)
	if ones >= 31 {
		return "", "", false
	}
	// 常见 /24（或更大的网段）：在同一最后字节内尝试几个常用区间。
	for _, span := range [][2]int{{200, 240}, {100, 140}, {20, 60}} {
		s := ip4FromOctets(base[0], base[1], base[2], byte(span[0]))
		e := ip4FromOctets(base[0], base[1], base[2], byte(span[1]))
		if !ipnet.Contains(s) || !ipnet.Contains(e) || bytesCompare(s, bcast) >= 0 || bytesCompare(e, bcast) >= 0 {
			continue
		}
		if mgmtIP != nil && bytesCompare(mgmtIP, s) >= 0 && bytesCompare(mgmtIP, e) <= 0 {
			continue
		}
		return s.String(), e.String(), true
	}
	// 较大网段（前缀 < 24）或小网段：从网络地址 +2 到广播地址 -1，避开管理 IP 拆成两段。
	lo := ip4FromOctets(base[0], base[1], base[2], base[3])
	incIP(lo)
	incIP(lo) // base + 2
	hi := ip4FromOctets(bcast[0], bcast[1], bcast[2], bcast[3])
	decIP(hi)
	if bytesCompare(lo, hi) < 0 && (mgmtIP == nil || bytesCompare(mgmtIP, lo) < 0 || bytesCompare(mgmtIP, hi) > 0) {
		return lo.String(), hi.String(), true
	}
	if mgmtIP != nil {
		// 管理 IP 在可用段内：取管理 IP 前的区间或之后的区间（避免包含网关）。
		beforeEnd := ip4FromOctets(mgmtIP[0], mgmtIP[1], mgmtIP[2], mgmtIP[3])
		decIP(beforeEnd)
		if bytesCompare(lo, beforeEnd) <= 0 {
			return lo.String(), beforeEnd.String(), true
		}
		afterStart := ip4FromOctets(mgmtIP[0], mgmtIP[1], mgmtIP[2], mgmtIP[3])
		incIP(afterStart)
		if bytesCompare(afterStart, hi) <= 0 {
			return afterStart.String(), hi.String(), true
		}
	}
	return "", "", false
}

func ip4FromOctets(a, b, c, d byte) net.IP {
	return net.IPv4(a, b, c, d).To4()
}

func incIP(ip net.IP) {
	for i := len(ip) - 1; i >= 0; i-- {
		ip[i]++
		if ip[i] != 0 {
			return
		}
	}
}

func decIP(ip net.IP) {
	for i := len(ip) - 1; i >= 0; i-- {
		if ip[i] > 0 {
			ip[i]--
			return
		}
		ip[i] = 0xff
	}
}

// DefaultDHCPServerForMgmt 按当前管理网段生成默认 DHCP 参数。
func DefaultDHCPServerForMgmt(mgmtCIDR string, p *deviceprofile.Profile) DHCPServer {
	start, end, gateway, dns := defaultDHCPParamsFromProfile(mgmtCIDR, p)
	return DHCPServer{
		Enabled: start != "" && end != "",
		Auto:    start != "" && end != "",
		Start:   start, End: end, Gateway: gateway, DNS: dns,
	}
}

// ApplyManagementCIDR 返回管理地址变更后的设置：校验额外地址冲突，并自动
// 更新 DHCP 网关；若原地址池已不属于新网段，则按 profile 重新生成地址池。
func ApplyManagementCIDR(s Settings, newCIDR string, p *deviceprofile.Profile) (Settings, error) {
	newCIDR, err := ValidateMgmtCIDR(newCIDR)
	if err != nil {
		return Settings{}, err
	}
	oldCIDR, err := ValidateMgmtCIDR(s.ManagementCIDR)
	if err != nil {
		oldCIDR = s.ManagementCIDR
	}
	oldIP := cidrHostIP(oldCIDR)
	newIP := cidrHostIP(newCIDR)
	extras, err := ValidateExtraCIDRs(s.ExtraAddresses)
	if err != nil {
		return Settings{}, err
	}
	for _, ex := range extras {
		if cidrHostIP(ex) == newIP {
			return Settings{}, fmt.Errorf("管理 IP 不能与现有额外静态 IP 重复: %s", newIP)
		}
	}
	d := s.DHCPServer
	if d.DNS == nil {
		d.DNS = []string{}
	}
	if strings.TrimSpace(d.Gateway) == "" || strings.TrimSpace(d.Gateway) == oldIP {
		d.Gateway = newIP
	}
	// 若原地址池仍在新管理网段内且合法，保留用户自定义范围。
	if err := ValidateDHCPServer(d, newCIDR); err != nil {
		def := DefaultDHCPServerForMgmt(newCIDR, p)
		d.Start, d.End, d.Gateway = def.Start, def.End, newIP
		if len(d.DNS) == 0 {
			d.DNS = def.DNS
		}
		if def.Start == "" || def.End == "" {
			d.Enabled = false
			d.Auto = false
		}
	}
	out := s
	out.Mode = s.NetworkMode()
	out.ManagementCIDR = newCIDR
	out.ExtraAddresses = extras
	out.DHCPServer = d
	return ValidateSettings(out, p)
}

func shellQuote(v string) string {
	if v == "" {
		return "''"
	}
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '.' || r == '/' || r == ':' || r == '-' || r == ',' || r == '@' {
			continue
		}
		return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
	}
	return v
}

func bool01(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// RenderRelaydEnv 生成 /etc/firerouter/relayd.env（relayd 胶水脚本与 unit 共用）。
func RenderRelaydEnv(p *deviceprofile.Profile, s Settings) string {
	if p == nil {
		b := deviceprofile.BuiltinCubieboard4()
		p = &b
	}
	mgmtIP := cidrHostIP(s.ManagementCIDR)
	var b strings.Builder
	b.WriteString("# Managed by firerouter panel; DO NOT EDIT.\n")
	b.WriteString("NETWORK_MODE=" + shellQuote(p.Network.Mode) + "\n")
	b.WriteString("PANEL_NETWORK_MODE=" + shellQuote(s.NetworkMode()) + "\n")
	b.WriteString("NETPLAN_FILE=" + shellQuote(p.Network.NetplanFile) + "\n")
	b.WriteString("MGMT_IP=" + shellQuote(mgmtIP) + "\n")
	b.WriteString("MGMT_CIDR=" + shellQuote(s.ManagementCIDR) + "\n")
	b.WriteString("BRIDGE_IF=" + shellQuote(p.BridgeInterfaceName()) + "\n")
	b.WriteString("UPLINK_IF=" + shellQuote(p.UplinkInterfaceName()) + "\n")
	b.WriteString("WIFI_IF=" + shellQuote(p.WiFiInterfaceName()) + "\n")
	b.WriteString("BRIDGE_MAC_MODE=" + shellQuote(p.Network.LAN.BridgeMAC) + "\n")
	b.WriteString("UPLINK_PROMISC=" + bool01(p.UplinkPromisc()) + "\n")
	b.WriteString("MGMT_LABEL=" + shellQuote(p.ManagementLabel()) + "\n")
	b.WriteString("POLICY_TABLE_MAIN=" + strconv.Itoa(p.Network.Routing.Tables.Main) + "\n")
	b.WriteString("POLICY_TABLE_UPSTREAM=" + strconv.Itoa(p.Network.Routing.Tables.Upstream) + "\n")
	b.WriteString("POLICY_TABLE_LAN=" + strconv.Itoa(p.Network.Routing.Tables.LAN) + "\n")
	b.WriteString("ROUTE_METRIC_DEFAULT=" + strconv.Itoa(p.Network.Routing.Metrics.Default) + "\n")
	b.WriteString("ROUTE_METRIC_LINK=" + strconv.Itoa(p.Network.Routing.Metrics.Link) + "\n")
	b.WriteString("SETUP_REQUIRES_WIFI=" + bool01(p.RequiresWiFiSetup()) + "\n")
	gw := strings.TrimSpace(p.Network.Routing.UplinkGateway)
	if gw == "" {
		gw = "from-dhcp"
	}
	b.WriteString("UPLINK_GATEWAY=" + shellQuote(gw) + "\n")
	return b.String()
}

// RenderDHCPEnv 生成 /etc/firerouter/dhcp.env（DHCP helper/service 共用）。
func RenderDHCPEnv(p *deviceprofile.Profile, s Settings) string {
	if p == nil {
		b := deviceprofile.BuiltinCubieboard4()
		p = &b
	}
	d := s.DHCPServer
	var b strings.Builder
	b.WriteString("# Managed by firerouter panel; DO NOT EDIT.\n")
	b.WriteString("DHCP_ENABLED=" + bool01(d.Enabled) + "\n")
	b.WriteString("DHCP_AUTO=" + bool01(d.Auto) + "\n")
	b.WriteString("DHCP_IF=" + shellQuote(p.DHCPInterfaceName()) + "\n")
	b.WriteString("DHCP_START=" + shellQuote(d.Start) + "\n")
	b.WriteString("DHCP_END=" + shellQuote(d.End) + "\n")
	b.WriteString("DHCP_GATEWAY=" + shellQuote(d.Gateway) + "\n")
	b.WriteString("DHCP_DNS=" + shellQuote(strings.Join(d.DNS, ",")) + "\n")
	return b.String()
}

// RenderHostAPD 生成 /etc/firerouter/hostapd.conf（有线 AP 模式：wlan0 作 AP 桥入 br0）。
func RenderHostAPD(p *deviceprofile.Profile, s Settings) string {
	if p == nil {
		b := deviceprofile.BuiltinCubieboard4()
		p = &b
	}
	bridge := p.BridgeInterfaceName()
	if bridge == "" {
		bridge = p.ManagementInterfaceName()
	}
	ap := s.WiFiAP
	cc := strings.ToUpper(strings.TrimSpace(ap.CountryCode))
	if cc == "" {
		cc = "CN"
	}
	ch := ap.Channel
	if ch <= 0 {
		ch = 6
	}
	hidden := "0"
	if ap.Hidden {
		hidden = "1"
	}
	var b strings.Builder
	b.WriteString("# Managed by firerouter panel; DO NOT EDIT.\n")
	b.WriteString("interface=" + p.WiFiInterfaceName() + "\n")
	b.WriteString("bridge=" + bridge + "\n")
	b.WriteString("driver=nl80211\n")
	b.WriteString("ctrl_interface=/run/hostapd\n")
	b.WriteString("ctrl_interface_group=0\n")
	b.WriteString("country_code=" + cc + "\n")
	b.WriteString("ssid=" + ap.SSID + "\n")
	b.WriteString("hw_mode=g\n")
	b.WriteString("channel=" + strconv.Itoa(ch) + "\n")
	b.WriteString("ieee80211n=1\n")
	b.WriteString("wmm_enabled=1\n")
	b.WriteString("macaddr_acl=0\n")
	b.WriteString("auth_algs=1\n")
	b.WriteString("ignore_broadcast_ssid=" + hidden + "\n")
	b.WriteString("wpa=2\n")
	b.WriteString("wpa_passphrase=" + ap.Password + "\n")
	b.WriteString("wpa_key_mgmt=WPA-PSK\n")
	b.WriteString("rsn_pairwise=CCMP\n")
	return b.String()
}

// RenderDNSMasq 生成首启/受管 DHCP 的 dnsmasq 配置。
func RenderDNSMasq(p *deviceprofile.Profile, s Settings) string {
	if p == nil {
		b := deviceprofile.BuiltinCubieboard4()
		p = &b
	}
	d := s.DHCPServer
	var b strings.Builder
	b.WriteString("# Managed by firerouter panel; DO NOT EDIT.\n")
	b.WriteString("interface=" + p.DHCPInterfaceName() + "\n")
	b.WriteString("bind-interfaces\nport=0\nno-resolv\nno-hosts\ndhcp-authoritative\n")
	b.WriteString("dhcp-leasefile=/run/firerouter/dnsmasq.leases\n")
	if d.Enabled && strings.TrimSpace(d.Start) != "" && strings.TrimSpace(d.End) != "" {
		b.WriteString("dhcp-range=" + d.Start + "," + d.End + "," + netmaskString(s.ManagementCIDR) + ",15m\n")
		if gw := strings.TrimSpace(d.Gateway); gw != "" {
			b.WriteString("dhcp-option=option:router," + gw + "\n")
		}
		if len(d.DNS) > 0 {
			b.WriteString("dhcp-option=option:dns-server," + strings.Join(d.DNS, ",") + "\n")
		}
	}
	return b.String()
}

// RenderMgmtDropin 生成 networkd 管理地址 drop-in。
func RenderMgmtDropin(p *deviceprofile.Profile, s Settings) string {
	var b strings.Builder
	b.WriteString("[Address]\nAddress=" + s.ManagementCIDR + "\n")
	if p != nil && strings.TrimSpace(p.ManagementLabel()) != "" {
		b.WriteString("Label=" + strings.TrimSpace(p.ManagementLabel()) + "\n")
	}
	return b.String()
}

// RenderExtraDropin 生成 networkd 额外静态地址 drop-in。
func RenderExtraDropin(s Settings) string {
	var b strings.Builder
	for _, c := range s.ExtraAddresses {
		b.WriteString("[Address]\nAddress=" + c + "\n\n")
	}
	return b.String()
}

// SortedUniqueTables 便于 UI/测试稳定排序。
func SortedUniqueTables(tables []int) []int {
	seen := map[int]bool{}
	out := make([]int, 0, len(tables))
	for _, t := range tables {
		if t > 0 && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Ints(out)
	return out
}
