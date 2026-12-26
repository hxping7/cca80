package helper

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// escapeYAMLString 用 YAML 单引号样式转义字符串：内部单引号翻倍。
func escapeYAMLString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// containsControlChar 拒绝控制字符与换行（含 \r、\n、\t 之外的不可打印字符）。
func containsControlChar(s string) bool {
	for _, r := range s {
		if r == '\n' || r == '\r' || r < 0x20 {
			return true
		}
	}
	return false
}

func netplanIndent(n int) string { return strings.Repeat(" ", n) }

// RenderNetplan 读取原始 netplan 文本，仅替换 wifis.wlan0.access-points 块，
// 其余内容（含注释、缩进、dhcp4/routes/nameservers/bridge 配置）逐字节保留。
// ssid/password 含控制字符或换行时返回错误。
func RenderNetplan(original, ssid, password string, hidden bool) (string, error) {
	if ssid == "" || containsControlChar(ssid) {
		return "", fmt.Errorf("SSID 非法（含控制字符或换行）")
	}
	if containsControlChar(password) {
		return "", fmt.Errorf("密码非法（含控制字符或换行）")
	}
	lines := strings.SplitAfter(original, "\n")

	wifisIdx := -1
	wifisIndent := -1
	for i, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed == "wifis:" {
			wifisIdx = i
			wifisIndent = len(l) - len(strings.TrimLeft(l, " "))
			break
		}
	}
	if wifisIdx < 0 {
		return "", fmt.Errorf("netplan: 未找到 wifis 块")
	}

	wlanIdx := -1
	wlanIndent := -1
	for i := wifisIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		if ind <= wifisIndent {
			break
		}
		if trimmed == "wlan0:" {
			wlanIdx = i
			wlanIndent = ind
			break
		}
	}
	if wlanIdx < 0 {
		return "", fmt.Errorf("netplan: 未找到 wlan0 块")
	}

	apIdx := -1
	apIndent := -1
	for i := wlanIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		if ind <= wlanIndent {
			break
		}
		if strings.HasPrefix(trimmed, "access-points:") {
			apIdx = i
			apIndent = ind
			break
		}
	}
	if apIdx < 0 {
		return "", fmt.Errorf("netplan: 未找到 access-points 块")
	}

	endIdx := len(lines)
	for i := apIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		if ind <= apIndent {
			endIdx = i
			break
		}
	}

	var b strings.Builder
	b.WriteString(netplanIndent(apIndent) + "access-points:\n")
	b.WriteString(netplanIndent(apIndent+2) + escapeYAMLString(ssid) + ":\n")
	if password == "" {
		b.WriteString(netplanIndent(apIndent+4) + "{}\n")
	} else {
		b.WriteString(netplanIndent(apIndent+4) + "password: " + escapeYAMLString(password) + "\n")
		if hidden {
			b.WriteString(netplanIndent(apIndent+4) + "hidden: true\n")
		}
	}

	out := append(append(lines[:apIdx], b.String()), lines[endIdx:]...)
	return strings.Join(out, ""), nil
}

// ValidateExtraCIDR 校验单个额外地址：IPv4、前缀 1–32、非网络/广播地址。
// 不再硬编码排除 192.168.1.253；与管理 IP 的冲突由 helper 读取当前管理配置后判定。
func ValidateExtraCIDR(cidr string) error {
	_, err := validateIPv4CIDR(cidr)
	return err
}

// ValidateMgmtCIDR 校验管理 IP 并返回规范化 CIDR：支持裸 IPv4→/24；
// 要求 IPv4、前缀 1–32、非网络/广播地址（前缀 <32），拒绝 0.0.0.0/8、127/8、
// 169.254/16、224/4 及以上保留/组播段与 255.255.255.255。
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
	norm, ip4, err := validateIPv4CIDRFull(c)
	if err != nil {
		return "", err
	}
	if ip4[0] == 0 || ip4[0] == 127 || (ip4[0] == 169 && ip4[1] == 254) || ip4[0] >= 224 {
		return "", fmt.Errorf("不允许使用保留/组播地址作为管理 IP: %s", cidr)
	}
	return norm, nil
}

func validateIPv4CIDR(cidr string) (string, error) {
	norm, _, err := validateIPv4CIDRFull(strings.TrimSpace(cidr))
	return norm, err
}

func validateIPv4CIDRFull(cidr string) (string, net.IP, error) {
	if cidr == "" {
		return "", nil, fmt.Errorf("CIDR 不能为空")
	}
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return "", nil, fmt.Errorf("非法 CIDR: %s", cidr)
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return "", nil, fmt.Errorf("仅支持 IPv4: %s", cidr)
	}
	ones, bits := ipnet.Mask.Size()
	if ones < 1 || bits != 32 {
		return "", nil, fmt.Errorf("前缀长度需在 1–32: %s", cidr)
	}
	if ones < 32 && ipnet.IP.Equal(ip4) {
		return "", nil, fmt.Errorf("不能配置网络地址: %s", cidr)
	}
	broadcast := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		broadcast[i] = ip4[i] | ^ipnet.Mask[i]
	}
	if ones < 32 && ip4.Equal(broadcast) {
		return "", nil, fmt.Errorf("不能配置广播地址: %s", cidr)
	}
	return ip4.String() + "/" + strconv.Itoa(ones), ip4, nil
}

func mgmtIPOf(cidr string) string {
	ip, _, _ := strings.Cut(strings.TrimSpace(cidr), "/")
	return ip
}

// mgmtConflictsWithExtra 判断新管理 IP 是否与现有额外静态地址 IP 重复。
func mgmtConflictsWithExtra(newIP string, extras []string) bool {
	for _, ex := range extras {
		if mgmtIPOf(ex) == newIP {
			return true
		}
	}
	return false
}

// channelFromFreq 按频率换算 WiFi 信道号（2.4G/5G），无法换算返回 0。
func channelFromFreq(freqMhz int) int {
	switch {
	case freqMhz >= 2412 && freqMhz <= 2472:
		return (freqMhz - 2407) / 5
	case freqMhz >= 5170 && freqMhz <= 5825:
		return (freqMhz - 5000) / 5
	}
	return 0
}
