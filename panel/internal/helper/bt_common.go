package helper

import (
	"errors"
	"regexp"
	"strings"
)

var btANSIRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// NormalizeBTMAC 校验并规范化蓝牙 MAC（XX:XX:XX:XX:XX:XX，大写），拒绝空/非法/广播地址。
func NormalizeBTMAC(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("MAC 地址不能为空")
	}
	parts := strings.Split(raw, ":")
	if len(parts) != 6 {
		return "", errors.New("MAC 地址需为 XX:XX:XX:XX:XX:XX 格式")
	}
	for _, p := range parts {
		if len(p) != 2 {
			return "", errors.New("MAC 地址需为 XX:XX:XX:XX:XX:XX 格式")
		}
		for i := 0; i < 2; i++ {
			c := p[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return "", errors.New("MAC 地址包含非法十六进制字符")
			}
		}
	}
	mac := strings.ToUpper(raw)
	if mac == "FF:FF:FF:FF:FF:FF" {
		return "", errors.New("不能使用广播 MAC 地址 FF:FF:FF:FF:FF:FF")
	}
	return mac, nil
}

// cleanBTOutput 清理蓝牙命令输出中的 ANSI 转义、CR 与 NUL。
func cleanBTOutput(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.TrimPrefix(s, "\ufeff")
	return btANSIRe.ReplaceAllString(s, "")
}

// parseBTShow 解析 `bluetoothctl show` 输出。
func parseBTShow(out string) (avail bool, powered bool, address, name string, discovering bool) {
	out = cleanBTOutput(out)
	hasController := false
	hasPowered := false
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Controller ") || strings.HasPrefix(trimmed, "Controller:") {
			hasController = true
			if f := strings.Fields(trimmed); len(f) >= 2 && f[0] == "Controller" && strings.Contains(f[1], ":") {
				address = f[1]
			}
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Powered":
			hasPowered = true
			powered = strings.TrimSpace(v) == "yes"
		case "Address":
			address = strings.TrimSpace(v)
		case "Name":
			name = strings.TrimSpace(v)
		case "Discovering":
			discovering = strings.TrimSpace(v) == "yes"
		}
	}
	avail = hasController && hasPowered
	return
}

// parseBTDevices 解析 `bluetoothctl devices` 输出为 device 列表（MAC 大写）。
func parseBTDevices(out string) []map[string]any {
	devs := []map[string]any{}
	for _, line := range strings.Split(cleanBTOutput(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "Device" {
			devs = append(devs, map[string]any{
				"mac": strings.ToUpper(f[1]), "name": strings.Join(f[2:], " "),
			})
		}
	}
	return devs
}

// btInfo 是 `bluetoothctl info MAC` 的关键字段。
type btInfo struct {
	Found     bool
	Paired    bool
	Connected bool
	Trusted   bool
	Address   string
	Name      string
}

// parseBTInfo 解析 `bluetoothctl info MAC` 输出，处理 Paired:/Connected:/Trusted:。
func parseBTInfo(out string) btInfo {
	out = cleanBTOutput(out)
	var info btInfo
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Device ") && !strings.Contains(strings.ToLower(trimmed), "not available") {
			info.Found = true
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val := strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Paired":
			info.Paired = strings.EqualFold(val, "yes")
		case "Connected":
			info.Connected = strings.EqualFold(val, "yes")
		case "Trusted":
			info.Trusted = strings.EqualFold(val, "yes")
		case "Address":
			info.Address = strings.ToUpper(val)
		case "Name":
			info.Name = val
		}
	}
	if !info.Found && (info.Address != "" || info.Paired || info.Connected || info.Trusted) {
		info.Found = true
	}
	return info
}

// btFailureReason 从 bluetoothctl 输出中提取可读的失败原因（跳过 [CHG]/Agent 等噪声）。
func btFailureReason(outputs ...string) string {
	combined := cleanBTOutput(strings.Join(outputs, "\n"))
	lower := strings.ToLower(combined)
	switch {
	case strings.Contains(lower, "authenticationfailed") || strings.Contains(lower, "authentication failed") ||
		strings.Contains(lower, "authenticationrejected") || strings.Contains(lower, "authentication rejected") ||
		strings.Contains(lower, "authenticationcanceled") || strings.Contains(lower, "authentication canceled"):
		return "配对认证失败（AuthenticationFailed，设备可能需要输入配对码或人工确认）"
	case strings.Contains(lower, "not available"):
		return "设备不可用（not available，未扫描到或已离开范围）"
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "timed out"):
		return "操作超时（timeout，请确认设备处于配对模式、已开启且在附近）"
	case strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "signal: killed"):
		return "操作超时（命令未在限定时间内完成）"
	case strings.Contains(lower, "connectionattemptfailed") || strings.Contains(lower, "connection failed") ||
		strings.Contains(lower, "connectionfailed"):
		return "连接失败（ConnectionFailed，请确认设备已开启且在附近）"
	case strings.Contains(lower, "notready") || strings.Contains(lower, "not ready") || strings.Contains(lower, "no default controller"):
		return "蓝牙控制器未就绪"
	case strings.Contains(lower, "in progress") || strings.Contains(lower, "inprogress") || strings.Contains(lower, "busy"):
		return "蓝牙正忙，请稍后重试"
	case strings.Contains(lower, "not permitted") || strings.Contains(lower, "notpermitted") || strings.Contains(lower, "permission denied"):
		return "操作被拒绝（NotPermitted，请检查蓝牙控制器状态）"
	case strings.Contains(lower, "invalidarguments") || strings.Contains(lower, "invalid arguments"):
		return "参数无效（InvalidArguments）"
	case strings.Contains(lower, "alreadyexists") || strings.Contains(lower, "already exists"):
		return "设备已存在（AlreadyExists）"
	}
	for _, line := range strings.Split(combined, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "[") {
			continue
		}
		low := strings.ToLower(t)
		if strings.HasPrefix(low, "agent registered") || strings.HasPrefix(low, "agent unregistered") ||
			strings.HasPrefix(low, "waiting to connect") || strings.HasPrefix(low, "attempting to ") ||
			strings.HasPrefix(low, "changing ") || strings.HasPrefix(low, "hint:") ||
			strings.HasPrefix(low, "exit status") || strings.HasPrefix(low, "signal:") {
			continue
		}
		r := []rune(t)
		if len(r) > 160 {
			r = r[:160]
		}
		return string(r)
	}
	return ""
}

func btPairErrMessage(outputs ...string) string {
	const guide = "请确认设备处于配对模式且在附近；需要输入配对码/人工确认的设备请用 SSH bluetoothctl 交互配对"
	if reason := btFailureReason(outputs...); reason != "" {
		return "配对失败：" + reason + "；" + guide
	}
	return "配对失败；" + guide
}

func btConnectErrMessage(outputs ...string) string {
	const guide = "请确认设备已配对、已开启且在附近"
	if reason := btFailureReason(outputs...); reason != "" {
		return "连接失败：" + reason + "；" + guide
	}
	return "连接失败；" + guide
}

func btDisconnectErrMessage(outputs ...string) string {
	if reason := btFailureReason(outputs...); reason != "" {
		return "断开失败：" + reason
	}
	return "断开失败，请确认设备当前已连接"
}

func btRemoveErrMessage(outputs ...string) string {
	if reason := btFailureReason(outputs...); reason != "" {
		return "移除配对失败：" + reason
	}
	return "移除配对失败，请稍后重试"
}
