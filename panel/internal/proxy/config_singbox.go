package proxy

import "fmt"

func sni(n *Node) string {
	if n.SNI != "" {
		return n.SNI
	}
	return n.Server
}

func tlsBlock(n *Node) map[string]any {
	if !n.TLS {
		return nil
	}
	t := map[string]any{
		"enabled":     true,
		"server_name": sni(n),
		"insecure":    n.AllowInsecure,
	}
	if len(n.ALPN) > 0 {
		t["alpn"] = n.ALPN
	}
	return t
}

func wsTransport(n *Node) map[string]any {
	if n.Network != "ws" {
		return nil
	}
	tr := map[string]any{"type": "ws"}
	if n.Path != "" {
		tr["path"] = n.Path
	}
	if n.Host != "" {
		tr["headers"] = map[string]any{"Host": n.Host}
	}
	return tr
}

// buildSingBox 生成 sing-box 配置。
func buildSingBox(n *Node, rules []Rule, routingMode string, socksPort, httpPort int) (map[string]any, error) {
	out, err := singBoxOutbound(n)
	if err != nil {
		return nil, err
	}
	final := "proxy"
	if routingMode == "direct" {
		final = "direct"
	}
	return map[string]any{
		"log": map[string]any{"level": "warn"},
		"inbounds": []map[string]any{
			{"type": "socks", "tag": "socks-in", "listen": "127.0.0.1", "listen_port": socksPort},
			{"type": "http", "tag": "http-in", "listen": "127.0.0.1", "listen_port": httpPort},
		},
		"outbounds": []map[string]any{
			out,
			{"type": "direct", "tag": "direct"},
			{"type": "block", "tag": "block"},
		},
		"route": map[string]any{
			"rules": singBoxRules(rules),
			"final": final,
		},
	}, nil
}

func singBoxOutbound(n *Node) (map[string]any, error) {
	base := map[string]any{"tag": "proxy", "server": n.Server, "server_port": n.Port}
	switch n.Protocol {
	case "vmess":
		base["type"] = "vmess"
		base["uuid"] = n.UUID
		base["alter_id"] = n.AlterID
		if n.Security != "" {
			base["security"] = n.Security
		}
		if t := tlsBlock(n); t != nil {
			base["tls"] = t
		}
		if tr := wsTransport(n); tr != nil {
			base["transport"] = tr
		}
	case "vless":
		base["type"] = "vless"
		base["uuid"] = n.UUID
		if n.Flow != "" {
			base["flow"] = n.Flow
		}
		if t := tlsBlock(n); t != nil {
			base["tls"] = t
		}
		if tr := wsTransport(n); tr != nil {
			base["transport"] = tr
		}
	case "trojan":
		base["type"] = "trojan"
		base["password"] = n.Password
		if t := tlsBlock(n); t != nil {
			base["tls"] = t
		}
	case "shadowsocks":
		base["type"] = "shadowsocks"
		base["method"] = n.Method
		base["password"] = n.Password
	case "hysteria2":
		base["type"] = "hysteria2"
		base["password"] = n.Password
		if t := tlsBlock(n); t != nil {
			base["tls"] = t
		}
	case "tuic":
		base["type"] = "tuic"
		base["uuid"] = n.UUID
		if n.Password != "" {
			base["password"] = n.Password
		}
		// TUIC 强制 TLS
		t := tlsBlock(n)
		if t == nil {
			t = map[string]any{"enabled": true, "server_name": sni(n)}
		} else {
			t["enabled"] = true
		}
		base["tls"] = t
	default:
		return nil, fmt.Errorf("sing-box 不支持协议: %s", n.Protocol)
	}
	return base, nil
}

func singBoxRules(rules []Rule) []map[string]any {
	out := make([]map[string]any, 0, len(rules))
	for _, r := range rules {
		rule := map[string]any{"outbound": r.Action}
		switch r.Type {
		case "domain":
			rule["domain"] = []string{r.Value}
		case "domain_suffix":
			rule["domain_suffix"] = []string{r.Value}
		case "ip_cidr":
			rule["ip_cidr"] = []string{r.Value}
		case "port":
			rule["port"] = r.Value
		}
		out = append(out, rule)
	}
	return out
}
