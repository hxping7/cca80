package proxy

import (
	"fmt"
	"net"
	"strings"
)

var ruleTypes = map[string]bool{"domain": true, "domain_suffix": true, "ip_cidr": true, "port": true}
var ruleActions = map[string]bool{"direct": true, "proxy": true, "block": true}

// ValidateRule 校验路由规则。
func ValidateRule(r *Rule) error {
	if !ruleTypes[r.Type] {
		return fmt.Errorf("规则类型非法: %s", r.Type)
	}
	if !ruleActions[r.Action] {
		return fmt.Errorf("规则动作非法: %s", r.Action)
	}
	v := strings.TrimSpace(r.Value)
	if v == "" {
		return fmt.Errorf("规则值不能为空")
	}
	switch r.Type {
	case "ip_cidr":
		if _, _, err := net.ParseCIDR(v); err != nil {
			return fmt.Errorf("ip_cidr 非法: %w", err)
		}
	case "port":
		if _, _, err := ParsePortRange(v); err != nil {
			return err
		}
	case "domain", "domain_suffix":
		if strings.Contains(v, "://") || strings.ContainsAny(v, " \t") {
			return fmt.Errorf("域名值非法")
		}
	}
	return nil
}

// ParsePortRange 解析端口或端口范围 a-b。
func ParsePortRange(v string) (int, int, error) {
	if strings.Contains(v, "-") {
		a, b, ok := strings.Cut(v, "-")
		if !ok {
			return 0, 0, fmt.Errorf("端口范围非法")
		}
		p1, err1 := strconvAtoi(a)
		p2, err2 := strconvAtoi(b)
		if err1 != nil || err2 != nil || p1 < 1 || p2 > 65535 || p1 > p2 {
			return 0, 0, fmt.Errorf("端口范围非法: %s", v)
		}
		return p1, p2, nil
	}
	p, err := strconvAtoi(v)
	if err != nil || p < 1 || p > 65535 {
		return 0, 0, fmt.Errorf("端口需在 1–65535: %s", v)
	}
	return p, p, nil
}

func strconvAtoi(s string) (int, error) {
	return atoi(s)
}
