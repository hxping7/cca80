package proxy

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// SupportedProtocols 契约允许的协议集合。
var SupportedProtocols = []string{"vmess", "vless", "trojan", "shadowsocks", "hysteria2", "tuic"}

func isSupportedProtocol(p string) bool {
	for _, x := range SupportedProtocols {
		if x == p {
			return true
		}
	}
	return false
}

// ParseLink 解析分享链接为节点（不落库）。
func ParseLink(link string) (*Node, error) {
	link = strings.TrimSpace(link)
	if link == "" {
		return nil, fmt.Errorf("链接为空")
	}
	scheme, rest, ok := strings.Cut(link, "://")
	if !ok {
		return nil, fmt.Errorf("无法识别的链接格式")
	}
	scheme = strings.ToLower(scheme)
	switch scheme {
	case "vmess":
		return parseVmess(rest)
	case "vless":
		return parseUserinfo("vless", rest, "uuid")
	case "trojan":
		return parseUserinfo("trojan", rest, "password")
	case "ss":
		return parseSS(rest)
	case "hysteria2":
		return parseUserinfo("hysteria2", rest, "password")
	case "tuic":
		return parseUserinfo("tuic", rest, "uuid")
	}
	return nil, fmt.Errorf("不支持的协议: %s", scheme)
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

func splitName(rest string) (head, name string) {
	if idx := strings.Index(rest, "#"); idx >= 0 {
		name, _ = url.QueryUnescape(rest[idx+1:])
		return rest[:idx], name
	}
	return rest, ""
}

func parseQuery(raw string) map[string]string {
	out := map[string]string{}
	if idx := strings.Index(raw, "?"); idx >= 0 {
		q, _ := url.ParseQuery(raw[idx+1:])
		for k, v := range q {
			if len(v) > 0 {
				out[k] = v[0]
			}
		}
	}
	return out
}

func parseVmess(rest string) (*Node, error) {
	body, err := decodeB64(rest)
	if err != nil {
		return nil, fmt.Errorf("vmess 链接 base64 解码失败: %w", err)
	}
	var v struct {
		Add      string          `json:"add"`
		Port     string          `json:"port"`
		ID       string          `json:"id"`
		AID      any             `json:"aid"`
		Scy      string          `json:"scy"`
		Net      string          `json:"net"`
		TLS      string          `json:"tls"`
		SNI      string          `json:"sni"`
		Host     string          `json:"host"`
		Path     string          `json:"path"`
		ALPN     json.RawMessage `json:"alpn"`
		Name     string          `json:"ps"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, fmt.Errorf("vmess JSON 解析失败: %w", err)
	}
	port, _ := strconv.Atoi(v.Port)
	aid := 0
	switch n := v.AID.(type) {
	case float64:
		aid = int(n)
	case string:
		aid, _ = strconv.Atoi(n)
	}
	n := &Node{
		Protocol: "vmess",
		Name:     v.Name,
		Server:   v.Add,
		Port:     port,
		UUID:     v.ID,
		AlterID:  aid,
		Security: v.Scy,
		Network:  v.Net,
		TLS:      strings.EqualFold(v.TLS, "tls"),
		SNI:      v.SNI,
		Host:     v.Host,
		Path:     v.Path,
		RawLink:  "vmess://" + rest,
	}
	if len(v.ALPN) > 0 {
		var alpnArr []string
		if err := json.Unmarshal(v.ALPN, &alpnArr); err == nil {
			n.ALPN = alpnArr
		} else {
			var alpnStr string
			_ = json.Unmarshal(v.ALPN, &alpnStr)
			if alpnStr != "" {
				n.ALPN = strings.Split(alpnStr, ",")
			}
		}
	}
	return n, nil
}

func parseUserinfo(protocol, rest, idField string) (*Node, error) {
	head, name := splitName(rest)
	q := parseQuery(head)
	userInfo, serverPort, _ := strings.Cut(head, "@")
	hostPort := strings.Split(serverPort, "?")[0]
	server, portStr, _ := strings.Cut(hostPort, ":")
	port, _ := strconv.Atoi(strings.Split(portStr, "/")[0])
	user, pass, hasPass := strings.Cut(userInfo, ":")
	n := &Node{
		Protocol: protocol,
		Name:     name,
		Server:   server,
		Port:     port,
		Network:  q["type"],
		SNI:      q["sni"],
		Host:     q["host"],
		Path:     q["path"],
		Flow:     q["flow"],
		ServiceName: q["serviceName"],
		Security: q["security"],
		RawLink:  protocol + "://" + rest,
	}
	if alpn := q["alpn"]; alpn != "" {
		n.ALPN = strings.Split(alpn, ",")
	}
	if insecure := q["allowInsecure"]; insecure == "1" || strings.EqualFold(insecure, "true") {
		n.AllowInsecure = true
	}
	if insecure := q["insecure"]; insecure == "1" || strings.EqualFold(insecure, "true") {
		n.AllowInsecure = true
	}
	if idField == "uuid" {
		n.UUID = user
		if hasPass {
			n.Password = pass
		}
	} else {
		n.Password = user
		if hasPass {
			n.UUID = pass
		}
	}
	if n.Security == "" {
		n.TLS = q["tls"] != "" || q["security"] == "tls" || protocol == "hysteria2"
	} else {
		n.TLS = n.Security == "tls"
	}
	return n, nil
}

func parseSS(rest string) (*Node, error) {
	head, name := splitName(rest)
	// ss://base64(method:password@server:port)#name 或 ss://base64(method:password)@server:port#name
	var userInfo, serverPort string
	if idx := strings.Index(head, "@"); idx >= 0 {
		userInfo, serverPort = head[:idx], head[idx+1:]
	} else {
		decoded, err := decodeB64(head)
		if err != nil {
			return nil, fmt.Errorf("ss 链接 base64 解码失败: %w", err)
		}
		userInfo, serverPort, _ = strings.Cut(string(decoded), "@")
	}
	decoded, err := decodeB64(userInfo)
	if err != nil {
		return nil, fmt.Errorf("ss 用户信息 base64 解码失败: %w", err)
	}
	method, password, _ := strings.Cut(string(decoded), ":")
	server, portStr, _ := strings.Cut(serverPort, ":")
	port, _ := strconv.Atoi(strings.Split(portStr, "/")[0])
	return &Node{
		Protocol: "shadowsocks",
		Name:     name,
		Server:   server,
		Port:     port,
		Method:   method,
		Password: password,
		RawLink:  "ss://" + rest,
	}, nil
}

// ValidateNode 按契约校验节点字段。
func ValidateNode(n *Node) error {
	if !isSupportedProtocol(n.Protocol) {
		return fmt.Errorf("不支持的协议: %s", n.Protocol)
	}
	if strings.TrimSpace(n.Server) == "" {
		return fmt.Errorf("服务器地址不能为空")
	}
	if n.Port < 1 || n.Port > 65535 {
		return fmt.Errorf("端口需在 1–65535")
	}
	switch n.Protocol {
	case "vmess", "vless", "tuic":
		if strings.TrimSpace(n.UUID) == "" {
			return fmt.Errorf("%s 需要 uuid", n.Protocol)
		}
	case "shadowsocks":
		if n.Method == "" || n.Password == "" {
			return fmt.Errorf("shadowsocks 需要 method 与 password")
		}
	case "trojan", "hysteria2":
		if n.Password == "" {
			return fmt.Errorf("%s 需要 password", n.Protocol)
		}
	}
	if net.ParseIP(n.Server) == nil && !isHostname(n.Server) {
		return fmt.Errorf("服务器地址非法")
	}
	return nil
}

func isHostname(h string) bool {
	if len(h) == 0 || len(h) > 253 {
		return false
	}
	for _, part := range strings.Split(h, ".") {
		if part == "" || len(part) > 63 {
			return false
		}
		for _, c := range part {
			if !(c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
				return false
			}
		}
	}
	return true
}
