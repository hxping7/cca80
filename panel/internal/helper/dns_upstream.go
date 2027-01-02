package helper

import (
	"net"
	"strings"
)

// isStubDNS 判断是否为 systemd-resolved 本机 stub 地址；这类地址只应内部转发，
// 不应展示在 WiFi STA 上游 DNS 状态里。
func isStubDNS(addr string) bool {
	host := strings.TrimSpace(strings.Trim(addr, "[]"))
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	return host == "127.0.0.53" || host == "127.0.0.54"
}

func validDNSAddr(addr string) bool {
	host := strings.TrimSpace(strings.Trim(addr, "[]"))
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	return net.ParseIP(host) != nil && !isStubDNS(addr)
}

func appendUniqueDNS(dst []string, raw string) []string {
	for _, tok := range strings.Fields(raw) {
		tok = strings.TrimSpace(strings.Trim(tok, ","))
		if !validDNSAddr(tok) {
			continue
		}
		dup := false
		for _, old := range dst {
			if old == tok {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, tok)
		}
	}
	return dst
}

// ParseResolvConfDNS 解析 resolv.conf 的 nameserver，并过滤 127.0.0.53/54 stub。
func ParseResolvConfDNS(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "nameserver" {
			out = appendUniqueDNS(out, f[1])
		}
	}
	return out
}

// ParseResolvectlDNS 解析 `resolvectl dns <iface>` 输出，例如：
//
//	Link 4 (wlan0): 192.168.1.254 223.5.5.5
func ParseResolvectlDNS(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if idx := strings.Index(line, "):"); idx >= 0 {
			out = appendUniqueDNS(out, line[idx+2:])
		}
	}
	return out
}

// ParseResolvectlStatusDNS 解析 `resolvectl status <iface>` 中的 DNS Servers 行。
func ParseResolvectlStatusDNS(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "DNS Servers:") {
			continue
		}
		out = appendUniqueDNS(out, strings.TrimPrefix(line, "DNS Servers:"))
	}
	return out
}
