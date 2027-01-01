package helper

import (
	"fmt"
	"strings"

	"firerouter-panel/internal/networkcfg"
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

// NetplanWiFiOptions WiFi netplan 渲染参数（来自 device profile 与用户输入）。
type NetplanWiFiOptions struct {
	Interface        string
	RegulatoryDomain string
	SSID             string
	Password         string
	Hidden           bool
}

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

// renderWifiInterfaceBlock 生成 wifis 下的单个接口配置块。
// DHCP 模式不写死网关、DNS：由上游 DHCP 下发路由与 DNS；国家码来自 profile。
func renderWifiInterfaceBlock(ifaceIndent int, opts NetplanWiFiOptions) string {
	iface := strings.TrimSpace(opts.Interface)
	if iface == "" {
		iface = "wlan0"
	}
	p := ifaceIndent + 2
	var b strings.Builder
	b.WriteString(netplanIndent(ifaceIndent) + iface + ":\n")
	b.WriteString(netplanIndent(p) + "dhcp4: true\n")
	b.WriteString(netplanIndent(p) + "dhcp6: no\n")
	b.WriteString(netplanIndent(p) + "optional: true\n")
	if d := strings.TrimSpace(opts.RegulatoryDomain); d != "" {
		b.WriteString(netplanIndent(p) + "regulatory-domain: " + d + "\n")
	}
	b.WriteString(renderAccessPointBlock(p, opts.SSID, opts.Password, opts.Hidden))
	return b.String()
}

// generatedWifisBlock 为通用首启 netplan（无 wifis 块）生成完整的 wifis.<iface> 配置。
// sectionIndent 为 wifis 键相对根级的缩进（network 块为 2）。
func generatedWifisBlock(sectionIndent int, opts NetplanWiFiOptions) string {
	return netplanIndent(sectionIndent) + "wifis:\n" + renderWifiInterfaceBlock(sectionIndent+2, opts)
}

// RenderNetplan 保留原有调用形式，默认无线接口 wlan0、国家码 CN。
func RenderNetplan(original, ssid, password string, hidden bool) (string, error) {
	return RenderNetplanFor(original, NetplanWiFiOptions{
		Interface: "wlan0", RegulatoryDomain: "CN", SSID: ssid, Password: password, Hidden: hidden,
	})
}

// RenderNetplanFor 读取原始 netplan 文本并写入 wifis.<Interface>.access-points：
//   - 已有目标接口的 access-points 块时仅替换该块，其余内容逐字节保留；
//   - 已有 wifis 但没有目标接口时，在 wifis 块内追加目标接口配置；
//   - 通用首启 netplan 没有 wifis 块（或只有 wifis: {}）时，在 network 块内生成
//     完整的 wifis.<Interface>（DHCP + access-points，路由和 DNS 由 DHCP 下发）。
//
// ssid/password 含控制字符或换行时返回错误。
func RenderNetplanFor(original string, opts NetplanWiFiOptions) (string, error) {
	if opts.SSID == "" || containsControlChar(opts.SSID) {
		return "", fmt.Errorf("SSID 非法（含控制字符或换行）")
	}
	if containsControlChar(opts.Password) {
		return "", fmt.Errorf("密码非法（含控制字符或换行）")
	}
	if strings.ContainsAny(opts.Interface, " \t\r\n:#{}[]'\"") {
		return "", fmt.Errorf("无线接口名非法: %q", opts.Interface)
	}
	if opts.Interface == "" {
		opts.Interface = "wlan0"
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

	// 已有 wifis 块：优先最小改动目标接口。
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
			if trimmed == opts.Interface+":" {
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
				out := append(append(lines[:apIdx], renderAccessPointBlock(apIndent, opts.SSID, opts.Password, opts.Hidden)), lines[endIdx:]...)
				return strings.Join(out, ""), nil
			}
			// 目标接口存在但没有 access-points：在接口行后插入。
			insertAt := wlanIdx + 1
			block := renderAccessPointBlock(wlanIndent+2, opts.SSID, opts.Password, opts.Hidden)
			out := append(append(lines[:insertAt], block), lines[insertAt:]...)
			return strings.Join(out, ""), nil
		}

		// wifis 块存在但没有目标接口：在 wifis 块末尾插入目标接口块。
		endIdx := len(lines)
		lastContent := wifisIdx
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
			lastContent = i
		}
		insertAt := endIdx
		if lastContent+1 < len(lines) {
			insertAt = lastContent + 1
		}
		if insertAt > 0 && !strings.HasSuffix(lines[insertAt-1], "\n") {
			lines[insertAt-1] += "\n"
		}
		block := renderWifiInterfaceBlock(wifisIndent+2, opts)
		out := append(append(lines[:insertAt], block), lines[insertAt:]...)
		return strings.Join(out, ""), nil
	}

	// 通用首启 netplan：生成完整 wifis 块。
	gen := generatedWifisBlock(networkIndent+2, opts)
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

// stripWifisBlock 移除 network 下的 wifis 块（用于切换到有线 AP 模式，wlan0 交给 hostapd）。
func stripWifisBlock(original string) string {
	lines := strings.SplitAfter(original, "\n")
	wifisIdx := -1
	wifisIndent := -1
	for i, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if trimmed == "wifis:" || strings.HasPrefix(trimmed, "wifis:") {
			wifisIdx = i
			wifisIndent = len(l) - len(strings.TrimLeft(l, " "))
			break
		}
	}
	if wifisIdx < 0 {
		return original
	}
	endIdx := wifisIdx + 1
	for endIdx < len(lines) {
		trimmed := strings.TrimSpace(lines[endIdx])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			// 注释行缩进大于 wifis 时可能是块内注释；缩进不大于 wifis 的注释保留。
			if strings.HasPrefix(trimmed, "#") {
				ind := len(lines[endIdx]) - len(strings.TrimLeft(lines[endIdx], " "))
				if ind <= wifisIndent {
					break
				}
			}
			endIdx++
			continue
		}
		ind := len(lines[endIdx]) - len(strings.TrimLeft(lines[endIdx], " "))
		if ind <= wifisIndent {
			break
		}
		endIdx++
	}
	out := append(append([]string{}, lines[:wifisIdx]...), lines[endIdx:]...)
	return strings.Join(out, "")
}

// setBridgeDHCP 设置 network.bridges.<bridge>.dhcp4 为 true/false。
func setBridgeDHCP(original, bridge string, dhcp4 bool) (string, error) {
	bridge = strings.TrimSpace(bridge)
	if bridge == "" {
		return "", fmt.Errorf("netplan: 未指定 bridge 接口")
	}
	lines := strings.SplitAfter(original, "\n")
	bridgesIdx, bridgesIndent := -1, -1
	for i, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if trimmed == "bridges:" {
			bridgesIdx = i
			bridgesIndent = len(l) - len(strings.TrimLeft(l, " "))
			break
		}
	}
	if bridgesIdx < 0 {
		return "", fmt.Errorf("netplan: 未找到 bridges 块")
	}
	brIdx, brIndent := -1, -1
	for i := bridgesIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		if ind <= bridgesIndent {
			break
		}
		if trimmed == bridge+":" {
			brIdx = i
			brIndent = ind
			break
		}
	}
	if brIdx < 0 {
		return "", fmt.Errorf("netplan: bridges 下未找到 %s", bridge)
	}
	// 仅检查 br0 的直接子键（取第一条非空子行的缩进），避免误改嵌套在 routes/nameservers 等块内的同名键。
	childIndent := -1
	for i := brIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		ind := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		if ind <= brIndent {
			break
		}
		if childIndent < 0 {
			if strings.HasPrefix(trimmed, "#") {
				continue
			}
			childIndent = ind
		}
		if ind != childIndent || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if trimmed == "dhcp4:" || strings.HasPrefix(trimmed, "dhcp4:") {
			val := "no"
			if dhcp4 {
				val = "yes"
			}
			lines[i] = netplanIndent(ind) + "dhcp4: " + val + "\n"
			return strings.Join(lines, ""), nil
		}
	}
	if childIndent < 0 {
		childIndent = brIndent + 2
	}
	val := "no"
	if dhcp4 {
		val = "yes"
	}
	insert := netplanIndent(childIndent) + "dhcp4: " + val + "\n"
	out := append(append(append([]string{}, lines[:brIdx+1]...), insert), lines[brIdx+1:]...)
	return strings.Join(out, ""), nil
}

// RenderNetplanAP 生成有线 AP 模式 netplan：移除 wifis 块（wlan0 由 hostapd 桥入 br0），
// 并让 bridge 通过 DHCP 从上级路由器获取地址（静态管理地址仍由 mgmt drop-in 保留）。
func RenderNetplanAP(original, bridge string) (string, error) {
	if strings.TrimSpace(bridge) == "" {
		return "", fmt.Errorf("netplan: 未指定 bridge 接口")
	}
	out := stripWifisBlock(original)
	return setBridgeDHCP(out, bridge, true)
}

// RenderNetplanSTA 生成 WiFi STA relayd 模式 netplan：桥接口关闭 DHCP（地址由 relayd 伪桥承担），
// 并写入 wlan0 STA 配置。
func RenderNetplanSTA(original, bridge string, opts NetplanWiFiOptions) (string, error) {
	out := original
	if strings.TrimSpace(bridge) != "" {
		var err error
		out, err = setBridgeDHCP(out, bridge, false)
		if err != nil {
			return "", err
		}
	}
	return RenderNetplanFor(out, opts)
}

// ValidateExtraCIDR 校验单个额外地址：IPv4、前缀 1–32、非网络/广播地址。
func ValidateExtraCIDR(cidr string) error {
	_, err := networkcfg.ValidateSingleExtraCIDR(cidr)
	return err
}

// ValidateMgmtCIDR 校验管理 IP 并返回规范化 CIDR（实现位于 networkcfg）。
func ValidateMgmtCIDR(cidr string) (string, error) {
	return networkcfg.ValidateMgmtCIDR(cidr)
}

func validateIPv4CIDR(cidr string) (string, error) {
	return networkcfg.ValidateSingleExtraCIDR(cidr)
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
