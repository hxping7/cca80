package netcfg

import (
	"strings"
	"testing"
)

func TestValidateExtraCIDRs(t *testing.T) {
	// 通用校验：不再在面板层硬编码排除 192.168.1.253（冲突由 helper 按当前管理 IP 判定）。
	good := []string{"192.168.1.250/24", "10.0.0.5/8", "192.168.1.253/24"}
	out, err := ValidateExtraCIDRs(good)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 {
		t.Fatalf("out = %v", out)
	}
}

func TestValidateExtraCIDRsBad(t *testing.T) {
	bad := [][]string{
		{"192.168.1.0/24"},   // 网络地址
		{"192.168.1.255/24"}, // 广播地址
		{"192.168.1.1/33"},   // 前缀越界
		{"not-a-cidr"},
		{"192.168.1.250/24", "192.168.1.250/24"}, // 重复条目
		{"10.0.0.1/8", "10.0.0.2/8", "10.0.0.3/8", "10.0.0.4/8", "10.0.0.5/8"}, // 超过 4 个
	}
	for _, b := range bad {
		if _, err := ValidateExtraCIDRs(b); err == nil {
			t.Fatalf("expected error for %v", b)
		}
	}
}

func TestValidateMgmtCIDR(t *testing.T) {
	good := map[string]string{
		"192.168.10.253/24":  "192.168.10.253/24",
		"192.168.11.253/24":  "192.168.11.253/24",
		"192.168.1.253":      "192.168.1.253/24", // 裸 IP -> /24
		"192.168.10.253":     "192.168.10.253/24",
		"10.20.30.40/32":     "10.20.30.40/32",
		" 192.168.1.252/24 ": "192.168.1.252/24",
	}
	for in, want := range good {
		got, err := ValidateMgmtCIDR(in)
		if err != nil {
			t.Errorf("good mgmt CIDR rejected: %s: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("normalize %q = %q, want %q", in, got, want)
		}
	}
	bad := []string{
		"",
		"not-a-cidr",
		"fd00::1/64",
		"192.168.1.0/24",   // 网络地址
		"192.168.1.255/24", // 广播地址
		"192.168.1.5/33",   // 前缀越界
		"192.168.1.5/0",    // 前缀 0
		"0.0.0.0/8",        // 0/8
		"0.1.2.3/24",
		"127.0.0.1/8",     // loopback
		"169.254.10.1/16", // link-local
		"224.0.0.1/24",    // multicast
		"239.1.2.3/24",    // multicast
		"240.0.0.1/24",    // reserved
		"255.255.255.255", // broadcast
	}
	for _, c := range bad {
		if _, err := ValidateMgmtCIDR(c); err == nil {
			t.Errorf("bad mgmt CIDR accepted: %s", c)
		}
	}
}

func TestValidateSSIDPassword(t *testing.T) {
	if err := ValidateSSID(""); err == nil {
		t.Fatal("empty ssid rejected")
	}
	if err := ValidateSSID(strings.Repeat("x", 33)); err == nil {
		t.Fatal("33-byte ssid rejected")
	}
	if err := ValidateWiFiPassword("short"); err == nil {
		t.Fatal("short password rejected")
	}
	if err := ValidateWiFiPassword(""); err != nil {
		t.Fatal("empty password allowed")
	}
	if err := ValidateWiFiPassword("longenough123"); err != nil {
		t.Fatal(err)
	}
}
