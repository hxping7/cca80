// Package netcfg 实现网络概览、WiFi 连接/扫描、两阶段网络变更与额外地址配置。
package netcfg

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"

	"firerouter-panel/internal/helperclient"
)

// Address 接口地址。
type Address struct {
	Family  string `json:"family"`
	Address string `json:"address"`
	Prefix  int    `json:"prefix"`
	CIDR    string `json:"cidr"`
	Label   string `json:"label"`
}

// Interface 网络接口。
type Interface struct {
	Name      string    `json:"name"`
	MAC       string    `json:"mac"`
	State     string    `json:"state"`
	Flags     []string  `json:"flags"`
	MTU       int       `json:"mtu"`
	Addresses []Address `json:"addresses"`
	RxBytes   int64     `json:"rx_bytes"`
	TxBytes   int64     `json:"tx_bytes"`
}

// Route 路由条目。
type Route struct {
	Dst     string `json:"dst"`
	Gateway string `json:"gateway"`
	Dev     string `json:"dev"`
	Metric  int    `json:"metric"`
	Table   int    `json:"table,omitempty"`
}

// Relayd 状态。
type Relayd struct {
	Active  bool `json:"active"`
	RulesOK bool `json:"rules_ok"`
	RouteOK bool `json:"route_ok"`
}

// DHCPServer 管理面 DHCP 服务状态（由设备网络设置派生）。
type DHCPServer struct {
	Enabled   bool     `json:"enabled"`
	Auto      bool     `json:"auto"`
	Active    bool     `json:"active"`
	Interface string   `json:"interface"`
	Start     string   `json:"start"`
	End       string   `json:"end"`
	Gateway   string   `json:"gateway"`
	DNS       []string `json:"dns"`
}

// Pending 两阶段待确认变更。
type Pending struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	ExpiresAt string `json:"expires_at"`
	Backup    string `json:"backup"`
	Target    string `json:"target,omitempty"`
}

// Overview 网络概览响应（接口名与拓扑来自设备 profile，不再写死 CC-A80）。
type Overview struct {
	ProfileID           string      `json:"profile_id"`
	ProfileName         string      `json:"profile_name"`
	Interfaces          []Interface `json:"interfaces"`
	Routes              []Route     `json:"routes"`
	DNS                 []string    `json:"dns"`
	ManagementIP        string      `json:"management_ip"`
	ManagementCIDR      string      `json:"management_cidr"`
	ManagementInterface string      `json:"management_interface"`
	ManagementLabel     string      `json:"management_label"`
	BridgeInterface     string      `json:"bridge_interface"`
	UplinkInterface     string      `json:"uplink_interface"`
	WiFiInterface       string      `json:"wifi_interface"`
	RelaydMode          bool        `json:"relayd_mode"`
	NetworkMode         string      `json:"network_mode"`
	APSupported         bool        `json:"ap_supported"`
	APSTASupported      bool        `json:"ap_sta_supported"`
	APSTANote           string      `json:"ap_sta_note,omitempty"`
	APActive            bool        `json:"ap_active"`
	APConfigured        bool        `json:"ap_configured"`
	APSSID              string      `json:"ap_ssid"`
	APChannel           int         `json:"ap_channel"`
	APHidden            bool        `json:"ap_hidden"`
	EthernetPorts       []string    `json:"ethernet_ports"`
	Relayd              Relayd      `json:"relayd"`
	DHCPServer          DHCPServer  `json:"dhcp_server"`
	ExtraAddresses      []string    `json:"extra_addresses"`
	Pending             *Pending    `json:"pending"`
}

// Service 网络服务。
type Service struct {
	helper      *helperclient.Client
	pendingPath string
	mu          sync.Mutex
	pending     *Pending
}

// New 构造网络服务。
func New(hc *helperclient.Client) *Service {
	return &Service{helper: hc, pendingPath: pendingFilePath()}
}

// ValidateSSID 校验 SSID：非空且 ≤32 字节。
func ValidateSSID(ssid string) error {
	if ssid == "" {
		return fmt.Errorf("SSID 不能为空")
	}
	if len([]byte(ssid)) > 32 {
		return fmt.Errorf("SSID 长度不能超过 32 字节")
	}
	return nil
}

// ValidateWiFiPassword 校验密码：空或 8–63 位。
func ValidateWiFiPassword(pw string) error {
	if pw == "" {
		return nil
	}
	if len(pw) < 8 || len(pw) > 63 {
		return fmt.Errorf("密码长度需为 8–63 位")
	}
	return nil
}

// ValidateMgmtCIDR 校验管理 IP（br0 主地址），返回规范化 CIDR。
// 支持裸 IPv4（默认 /24）；要求 IPv4、前缀 1–32、非网络/广播地址（前缀 <32 时），
// 并拒绝 0.0.0.0/8、127/8、169.254/16、224/4 及以上组播/保留段与 255.255.255.255。
// 允许跨网段地址（如 192.168.10.253/24、192.168.11.253/24），也允许与当前管理 IP 相同（由 helper 幂等处理）。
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
	ip, ipnet, err := net.ParseCIDR(c)
	if err != nil {
		return "", fmt.Errorf("非法 CIDR: %s", cidr)
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return "", fmt.Errorf("仅支持 IPv4: %s", cidr)
	}
	ones, bits := ipnet.Mask.Size()
	if ones < 1 || ones > 32 || bits != 32 {
		return "", fmt.Errorf("前缀长度需在 1–32: %s", cidr)
	}
	if ones < 32 && ipnet.IP.Equal(ip4) {
		return "", fmt.Errorf("不能将网络地址用作管理 IP: %s", cidr)
	}
	if ones < 32 && ip4.Equal(broadcastIP(ipnet)) {
		return "", fmt.Errorf("不能将广播地址用作管理 IP: %s", cidr)
	}
	// 拒绝保留/组播段：0.0.0.0/8、127/8、169.254/16、224/4 及以上（含 240/4、255.255.255.255）。
	if ip4[0] == 0 || ip4[0] == 127 || (ip4[0] == 169 && ip4[1] == 254) || ip4[0] >= 224 {
		return "", fmt.Errorf("不允许使用保留/组播地址作为管理 IP: %s", cidr)
	}
	return ip4.String() + "/" + strconv.Itoa(ones), nil
}

func broadcastIP(ipnet *net.IPNet) net.IP {
	ip4 := ipnet.IP.To4()
	mask := ipnet.Mask
	if ip4 == nil || len(mask) != 4 {
		return nil
	}
	b := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		b[i] = ip4[i] | ^mask[i]
	}
	return b
}

// ValidateExtraCIDRs 校验额外地址：0–4 个合法 IPv4 CIDR，前缀 1–32，
// 拒绝网络地址、广播地址与重复条目；不在此处硬编码排除某个管理地址——
// 与当前管理 IP 的冲突由 helper 读取权威管理配置后判定（便于管理 IP 可配置）。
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
		ip, ipnet, err := net.ParseCIDR(c)
		if err != nil {
			return nil, fmt.Errorf("非法 CIDR: %s", c)
		}
		ip4 := ip.To4()
		if ip4 == nil {
			return nil, fmt.Errorf("仅支持 IPv4: %s", c)
		}
		ones, bits := ipnet.Mask.Size()
		if ones < 1 || bits != 32 {
			return nil, fmt.Errorf("前缀长度需在 1–32: %s", c)
		}
		if ones < 32 && ipnet.IP.Equal(ip4) {
			return nil, fmt.Errorf("不能配置网络地址: %s", c)
		}
		if ones < 32 && ip4.Equal(broadcastIP(ipnet)) {
			return nil, fmt.Errorf("不能配置广播地址: %s", c)
		}
		norm := ip4.String() + "/" + strconv.Itoa(ones)
		if seen[norm] {
			return nil, fmt.Errorf("重复的额外地址: %s", c)
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out, nil
}

// Overview 汇总本机接口/路由/DNS/relayd 状态与 pending。
func (s *Service) Overview() Overview {
	o := readOverview()
	o.Pending = s.ReadPending()
	return o
}

// ReadPending 读取待确认变更：优先 /run 状态文件，其次内存缓存（helper 未写文件时兜底）。
func (s *Service) ReadPending() *Pending {
	if raw, err := os.ReadFile(s.pendingPath); err == nil {
		var p Pending
		if json.Unmarshal(raw, &p) == nil && p.ID != "" {
			return &p
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending
}

func (s *Service) setPending(p *Pending) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = p
}

func (s *Service) clearPending() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = nil
}

// WifiStatus 调用 helper 查询 WiFi 状态。
func (s *Service) WifiStatus(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := s.helper.Call(ctx, &out, "wifi-status"); err != nil {
		return nil, err
	}
	if st, ok := out["status"].(map[string]any); ok {
		return st, nil
	}
	return out, nil
}

// SetupStatus 调用 helper 查询首启初始化状态（WiFi 是否已配置/连接、setup DHCP、relayd 等）。
func (s *Service) SetupStatus(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := s.helper.Call(ctx, &out, "setup-status"); err != nil {
		return nil, err
	}
	return out, nil
}

// WifiScan 调用 helper 扫描周边 WiFi。
func (s *Service) WifiScan(ctx context.Context) ([]map[string]any, error) {
	var out struct {
		Networks []map[string]any `json:"networks"`
	}
	if err := s.helper.Call(ctx, &out, "wifi-scan"); err != nil {
		return nil, err
	}
	return out.Networks, nil
}

// WifiConnect 调用 helper 两阶段应用 WiFi 配置。
func (s *Service) WifiConnect(ctx context.Context, ssid, password string, hidden bool) (map[string]any, error) {
	args := []string{
		"--ssid-b64", base64.StdEncoding.EncodeToString([]byte(ssid)),
		"--password-b64", base64.StdEncoding.EncodeToString([]byte(password)),
	}
	if hidden {
		args = append(args, "--hidden", "true")
	}
	var out map[string]any
	if err := s.helper.Call(ctx, &out, "wifi-connect", args...); err != nil {
		return nil, err
	}
	s.setPending(&Pending{
		ID:        strVal(out["pending_id"]),
		Action:    "wifi",
		ExpiresAt: strVal(out["expires_at"]),
		Target:    ssid,
	})
	return out, nil
}

// NetworkModeSet 调用 helper 两阶段切换网络模式（当前支持 wired_ap：有线网口上行 + WiFi AP）。
func (s *Service) NetworkModeSet(ctx context.Context, mode, ssid, password string, hidden bool, channel int) (map[string]any, error) {
	args := []string{
		"--mode", mode,
		"--ssid-b64", base64.StdEncoding.EncodeToString([]byte(ssid)),
		"--password-b64", base64.StdEncoding.EncodeToString([]byte(password)),
	}
	if channel > 0 {
		args = append(args, "--channel", strconv.Itoa(channel))
	}
	if hidden {
		args = append(args, "--hidden", "true")
	}
	var out map[string]any
	if err := s.helper.Call(ctx, &out, "net-mode-set", args...); err != nil {
		return nil, err
	}
	target := strVal(out["target"])
	if target == "" {
		target = "AP：" + ssid
	}
	s.setPending(&Pending{
		ID:        strVal(out["pending_id"]),
		Action:    "mode",
		ExpiresAt: strVal(out["expires_at"]),
		Target:    target,
	})
	return out, nil
}

// Confirm 确认应用待生效变更。
func (s *Service) Confirm(ctx context.Context, id string) error {
	if err := s.helper.Call(ctx, nil, "net-confirm", "--id", id); err != nil {
		return err
	}
	s.clearPending()
	return nil
}

// Rollback 回滚变更。
func (s *Service) Rollback(ctx context.Context, id string) error {
	args := []string{}
	if id != "" {
		args = append(args, "--id", id)
	}
	if err := s.helper.Call(ctx, nil, "net-rollback", args...); err != nil {
		return err
	}
	s.clearPending()
	return nil
}

// ExtraSet 调用 helper 写入额外静态地址。
func (s *Service) ExtraSet(ctx context.Context, cidrs []string) (map[string]any, error) {
	var out map[string]any
	err := s.helper.Call(ctx, &out, "extra-set", "--cidrs", strings.Join(cidrs, ","))
	if err != nil {
		return out, err
	}
	target := strings.Join(cidrs, ", ")
	if target == "" {
		target = "无（清空额外地址）"
	}
	s.setPending(&Pending{
		ID:        strVal(out["pending_id"]),
		Action:    "extra",
		ExpiresAt: strVal(out["expires_at"]),
		Target:    target,
	})
	return out, nil
}

// MgmtSet 调用 helper 两阶段修改 br0 管理 IP。cidr 必须已通过 ValidateMgmtCIDR 规范化。
func (s *Service) MgmtSet(ctx context.Context, cidr string) (map[string]any, error) {
	var out map[string]any
	if err := s.helper.Call(ctx, &out, "mgmt-set", "--cidr", cidr); err != nil {
		return out, err
	}
	if id := strVal(out["pending_id"]); id != "" {
		target := strVal(out["target"])
		if target == "" {
			target = cidr
		}
		s.setPending(&Pending{
			ID:        id,
			Action:    "mgmt",
			ExpiresAt: strVal(out["expires_at"]),
			Target:    target,
		})
	}
	return out, nil
}

// ReconcileDHCP 让 helper 按当前设置与初始化状态同步 DHCP 服务。
func (s *Service) ReconcileDHCP(ctx context.Context) error {
	var out map[string]any
	return s.helper.Call(ctx, &out, "dhcp-reconcile")
}

// SetDHCP 显式开启/关闭管理面 DHCP 服务并设置地址池范围。
// 调用方传入的 start/end 为空时由 helper 保留当前值或按管理网段推导默认地址池。
func (s *Service) SetDHCP(ctx context.Context, enabled bool, start, end string) (map[string]any, error) {
	args := []string{"--enabled", strconv.FormatBool(enabled)}
	if strings.TrimSpace(start) != "" {
		args = append(args, "--start", strings.TrimSpace(start))
	}
	if strings.TrimSpace(end) != "" {
		args = append(args, "--end", strings.TrimSpace(end))
	}
	var out map[string]any
	if err := s.helper.Call(ctx, &out, "dhcp-set", args...); err != nil {
		return out, err
	}
	return out, nil
}

func strVal(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
