package proxy

import "fmt"

// ErrXrayUnsupported xray 不支持当前节点协议。
var ErrXrayUnsupported = fmt.Errorf("xray_unsupported_protocol")

// buildXray 生成 xray 配置；hysteria2/tuic 返回 ErrXrayUnsupported。
func buildXray(n *Node, rules []Rule, routingMode string, socksPort, httpPort int) (map[string]any, error) {
	out, err := xrayOutbound(n)
	if err != nil {
		return nil, err
	}
	final := "proxy"
	if routingMode == "direct" {
		final = "direct"
	}
	xrayRuleList := xrayRules(rules)
	xrayRuleList = append(xrayRuleList, map[string]any{
		"type": "field", "network": "tcp,udp", "outboundTag": final,
	})
	return map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"inbounds": []map[string]any{
			{"tag": "socks-in", "listen": "127.0.0.1", "port": socksPort, "protocol": "socks",
				"settings": map[string]any{"auth": "noauth", "udp": true}},
			{"tag": "http-in", "listen": "127.0.0.1", "port": httpPort, "protocol": "http"},
		},
		"outbounds": []map[string]any{
			out,
			{"protocol": "freedom", "tag": "direct"},
			{"protocol": "blackhole", "tag": "block"},
		},
		"routing": map[string]any{
			"domainStrategy": "AsIs",
			"rules":          xrayRuleList,
			"balancers":      []any{},
		},
	}, nil
}

func xrayOutbound(n *Node) (map[string]any, error) {
	stream := xrayStream(n)
	switch n.Protocol {
	case "vmess":
		user := map[string]any{"id": n.UUID, "alterId": n.AlterID}
		if n.Security != "" {
			user["security"] = n.Security
		}
		return map[string]any{
			"protocol": "vmess", "tag": "proxy",
			"settings": map[string]any{"vnext": []map[string]any{
				{"address": n.Server, "port": n.Port, "users": []map[string]any{user}},
			}},
			"streamSettings": stream,
		}, nil
	case "vless":
		user := map[string]any{"id": n.UUID, "encryption": "none"}
		if n.Flow != "" {
			user["flow"] = n.Flow
		}
		return map[string]any{
			"protocol": "vless", "tag": "proxy",
			"settings": map[string]any{"vnext": []map[string]any{
				{"address": n.Server, "port": n.Port, "users": []map[string]any{user}},
			}},
			"streamSettings": stream,
		}, nil
	case "trojan":
		return map[string]any{
			"protocol": "trojan", "tag": "proxy",
			"settings": map[string]any{"servers": []map[string]any{
				{"address": n.Server, "port": n.Port, "password": n.Password},
			}},
			"streamSettings": stream,
		}, nil
	case "shadowsocks":
		return map[string]any{
			"protocol": "shadowsocks", "tag": "proxy",
			"settings": map[string]any{"servers": []map[string]any{
				{"address": n.Server, "port": n.Port, "method": n.Method, "password": n.Password},
			}},
		}, nil
	}
	return nil, ErrXrayUnsupported
}

func xrayStream(n *Node) map[string]any {
	stream := map[string]any{}
	if n.Network != "" {
		stream["network"] = n.Network
	}
	security := "none"
	if n.TLS {
		security = "tls"
		tls := map[string]any{"serverName": sni(n), "allowInsecure": n.AllowInsecure}
		if len(n.ALPN) > 0 {
			tls["alpn"] = n.ALPN
		}
		stream["tlsSettings"] = tls
	}
	stream["security"] = security
	if n.Network == "ws" {
		ws := map[string]any{}
		if n.Path != "" {
			ws["path"] = n.Path
		}
		if n.Host != "" {
			ws["headers"] = map[string]any{"Host": n.Host}
		}
		stream["wsSettings"] = ws
	}
	if n.ServiceName != "" {
		stream["grpcSettings"] = map[string]any{"serviceName": n.ServiceName}
	}
	return stream
}

func xrayRules(rules []Rule) []map[string]any {
	out := make([]map[string]any, 0, len(rules))
	for _, r := range rules {
		rule := map[string]any{"type": "field", "outboundTag": r.Action}
		switch r.Type {
		case "domain":
			rule["domain"] = []string{"full:" + r.Value}
		case "domain_suffix":
			rule["domain"] = []string{"domain:" + r.Value}
		case "ip_cidr":
			rule["ip"] = []string{r.Value}
		case "port":
			rule["port"] = r.Value
		}
		out = append(out, rule)
	}
	return out
}
