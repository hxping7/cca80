package app

import (
	"net/http"
	"strings"
)

// requestScheme 返回外部访问协议；直连按 TLS 判断，反向代理可通过 X-Forwarded-Proto 覆盖。
func requestScheme(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); p == "http" || p == "https" {
		scheme = p
	}
	return scheme
}

// validHostHeader 仅允许常规主机名/端口/IPv6 字面量字符，避免 Host 注入链接或响应头。
func validHostHeader(host string) bool {
	if host == "" || len(host) > 255 {
		return false
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == ':' || c == '-' || c == '[' || c == ']') {
			return false
		}
	}
	return true
}

// requestBaseURL 基于请求 Host 与协议生成公开绝对地址（用于电台 .m3u 等）。
// 缺失/非法 Host 时回退到本机 80 默认入口。
func requestBaseURL(r *http.Request) string {
	scheme := requestScheme(r)
	host := strings.TrimSpace(r.Host)
	if !validHostHeader(host) {
		host = "127.0.0.1"
	}
	return scheme + "://" + host
}
