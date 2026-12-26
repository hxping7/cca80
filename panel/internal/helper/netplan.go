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

func renderAccessPointBlock(apIndent int, ssid, password string, hidden bool) string {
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
	return b.String()
}

// generatedWifisBlock 为通用首启 netplan（无 wifis 块）生成完整的 wifis.wlan0 配置：
// DHCP + 默认路由 + DNS + access-points，与 relayd 的 192.168.1.0/24 上游拓扑一致。
func generatedWifisBlock(netIndent int, ssid, password string, hidden bool) string {
	top := netIndent + 2
	w := top + 2
	p := w + 2
	var b strings.Builder
	b.WriteString(netplanIndent(top) + "wifis:\n")
	b.WriteString(netplanIndent(w) + "wlan0:\n")
	b.WriteString(netplanIndent(p) + "dhcp4: true\n")
	b.WriteString(netplanIndent(p) + "dhcp6: no\n")
	b.WriteString(netplanIndent(p) + "optional: true\n")
	b.WriteString(netplanIndent(p) + "regulatory-domain: CN\n")
	b.WriteString(renderAccessPointBlock(p, ssid, password, hidden))
	b.WriteString(netplanIndent(p) + "routes:\n")
	b.WriteString(netplanIndent(p+2) + "- to: default\n")
	b.WriteString(netplanIndent(p+4) + "via: 192.168.1.254\n")
	b.WriteString(netplanIndent(p+4) + "metric: 600\n")
	b.WriteString(netplanIndent(p) + "nameservers:\n")
	b.WriteString(netplanIndent(p+2) + "addresses: [223.5.5.5, 114.114.114.114]\n")
	return b.String()
}

// RenderNetplan 读取原始 netplan 文本并写入 wifis.wlan0.access-points：
//   - 已有 wifis.wlan0.access-points 块（预置 WiFi 的镜像/开发板）时仅替换该块，
//     其余内容（含注释、缩进、dhcp4/routes/nameservers/bridge 配置）逐字节保留；
//   - 通用首启 netplan 没有 wifis 块（或只有 wifis: {}）时，在 network 块内生成完整
//     的 wifis.wlan0（DHCP/默认路由/DNS/access-points），供首次向导配置 WiFi。
//
// ssid/password 含控制字符或换行时返回错误。
func RenderNetplan(original, ssid, password string, hidden bool) (string, error) {
	if ssid == "" || containsControlChar(ssid) {
		return "", fmt.Errorf("SSID 非法（含控制字符或换行）")
	}
	if containsControlChar(password) {
		return "", fmt.Errorf("密码非法（含控制字符或换行）")
	}
	lines := strings.SplitAfter(original, "\n")

	networkIdx := -1
	networkIndent := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == "network:" {
			networkIdx = i
			networkIndent = len(l) - len(strings.TrimLeft(l, " "))
			break
		}
	}
	if networkIdx < 0 {
		return "", fmt.Errorf("netplan: 未找到 network 块")
	}

	wifisIdx := -1
	wifisIndent := -1
	wifisInline := ""
	for i, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed == "wifis:" || strings.HasPrefix(trimmed, "wifis:") {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "wifis:"))
			// 忽略注释掉的 wifis 行
			if !strings.HasPrefix(trimmed, "#") && (rest == "" || strings.HasPrefix(rest, "#") || strings.HasPrefix(rest, "{")) {
				wifisIdx = i
				wifisIndent = len(l) - len(strings.TrimLeft(l, " "))
				if rest != "" && !strings.HasPrefix(rest, "#") {
					wifisInline = rest
				}
				break
			}
		}
	}

	// 已有完整 wifis.wlan0.access-points：沿用“只替换 access-points 块”的最小改动路径。
	if wifisIdx >= 0 && wifisInline == "" {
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
		if wlanIdx >= 0 {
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
			if apIdx >= 0 {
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
				out := append(append(lines[:apIdx], renderAccessPointBlock(apIndent, ssid, password, hidden)), lines[endIdx:]...)
				return strings.Join(out, ""), nil
			}
		}
	}

	// 通用首启 netplan：生成完整 wifis 块。
	gen := generatedWifisBlock(networkIndent, ssid, password, hidden)
	if wifisIdx >= 0 {
		endIdx := len(lines)
		for i := wifisIdx + 1; i < len(lines); i++ {
			trimmed := strings.TrimSpace(lines[i])
			if trimmed == "" {
				continue
			}
			ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
			if ind <= wifisIndent {
				endIdx = i
				break
			}
		}
		out := append(append(lines[:wifisIdx], gen), lines[endIdx:]...)
		return strings.Join(out, ""), nil
	}

	// 没有 wifis 块：插入到 network 块末尾。
	endIdx := len(lines)
	for i := networkIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		if ind <= networkIndent {
			endIdx = i
			break
		}
	}
	if endIdx > 0 && !strings.HasSuffix(lines[endIdx-1], "\n") {
		lines[endIdx-1] += "\n"
	}
	out := append(append(lines[:endIdx], gen), lines[endIdx:]...)
	return strings.Join(out, ""), nil
}

// NetplanWiFiConfigured 判断 netplan 文本中是否配置了真实 WiFi access-points
// （空/{}、占位符 YOUR_WIFI_*、或没有 access-points 时均返回 false）。
func NetplanWiFiConfigured(original string) bool {
	lines := strings.Split(original, "\n")
	for i, l := range lines {
		trimmed := strings.TrimSpace(l)
		if !strings.HasPrefix(trimmed, "access-points:") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		apIndent := len(l) - len(strings.TrimLeft(l, " "))
		inline := strings.TrimSpace(strings.TrimPrefix(trimmed, "access-points:"))
		if idx := strings.Index(inline, "#"); idx >= 0 {
			inline = strings.TrimSpace(inline[:idx])
		}
		if inline == "{}" || inline == "" {
			// 单行空 map 或块形式，继续看子行
		} else if strings.Contains(inline, "YOUR_WIFI_") {
			continue
		} else {
			return !strings.Contains(inline, "YOUR_WIFI_")
		}
		for j := i + 1; j < len(lines); j++ {
			t := strings.TrimSpace(lines[j])
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			ind := len(lines[j]) - len(strings.TrimLeft(lines[j], " "))
			if ind <= apIndent {
				break
			}
			if t == "{}" {
				break
			}
			if strings.Contains(t, "YOUR_WIFI_") {
				break
			}
			if idx := strings.Index(t, ":"); idx > 0 {
				return true
			}
		}
		return false
	}
	return false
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
