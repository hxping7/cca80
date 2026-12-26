package helper

import (
	"strings"
	"testing"
)

const sampleNetplan = `network:
  version: 2
  ethernets:
    eth0:
      dhcp4: false
  bridges:
    br0:
      interfaces: [eth0, ccadummy0]
      addresses: [192.168.1.253/24]
      routes:
        - to: default
          via: 192.168.1.1
      nameservers:
        addresses: [192.168.1.1]
  wifis:
    wlan0:
      access-points:
        "@PHICOMM_9F":
          password: "old-pass"
`

func TestRenderNetplanPreservesRest(t *testing.T) {
	out, err := RenderNetplan(sampleNetplan, "Home", "new-pass-123", false)
	if err != nil {
		t.Fatal(err)
	}
	// 其余关键配置逐字节保留
	for _, keep := range []string{
		"version: 2", "dhcp4: false", "br0:", "interfaces: [eth0, ccadummy0]",
		"192.168.1.253/24", "to: default", "via: 192.168.1.1",
		"addresses: [192.168.1.1]",
	} {
		if !strings.Contains(out, keep) {
			t.Errorf("保留内容缺失: %s", keep)
		}
	}
	if strings.Contains(out, "PHICOMM_9F") {
		t.Error("旧 SSID 未被替换")
	}
	if !strings.Contains(out, "'Home':") {
		t.Errorf("新 SSID 未写入: %s", out)
	}
	if !strings.Contains(out, "password: 'new-pass-123'") {
		t.Errorf("密码未写入: %s", out)
	}
}

func TestRenderNetplanEmptyPassword(t *testing.T) {
	out, err := RenderNetplan(sampleNetplan, "OpenNet", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "'OpenNet':\n          {}") {
		t.Errorf("无密码应写 {}: %s", out)
	}
}

func TestRenderNetplanHidden(t *testing.T) {
	out, err := RenderNetplan(sampleNetplan, "HiddenNet", "pw123456", true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "hidden: true") {
		t.Errorf("hidden 未写入: %s", out)
	}
}

func TestRenderNetplanQuoteEscape(t *testing.T) {
	out, err := RenderNetplan(sampleNetplan, "O'Neil", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "'O''Neil':") {
		t.Errorf("单引号未翻倍转义: %s", out)
	}
}

func TestRenderNetplanControlChar(t *testing.T) {
	if _, err := RenderNetplan(sampleNetplan, "Bad\nSSID", "pw", false); err == nil {
		t.Error("含换行 SSID 应报错")
	}
	if _, err := RenderNetplan(sampleNetplan, "Good", "bad\rtab", false); err == nil {
		t.Error("含回车密码应报错")
	}
}

func TestValidateExtraCIDR(t *testing.T) {
	good := []string{"192.168.1.10/24", "10.0.0.5/32", "192.168.1.253/24"}
	for _, c := range good {
		if err := ValidateExtraCIDR(c); err != nil {
			t.Errorf("合法 CIDR 被拒: %s: %v", c, err)
		}
	}
	bad := []string{
		"192.168.1.0/24",   // 网络地址
		"192.168.1.255/24", // 广播地址
		"fd00::1/64",       // 非 IPv4
		"192.168.1.5/33",   // 前缀非法
		"not-a-cidr",
	}
	for _, c := range bad {
		if err := ValidateExtraCIDR(c); err == nil {
			t.Errorf("非法 CIDR 未被拒: %s", c)
		}
	}
}

func TestValidateMgmtCIDR(t *testing.T) {
	good := map[string]string{
		"192.168.10.253/24": "192.168.10.253/24",
		"192.168.11.253/24": "192.168.11.253/24",
		"192.168.1.253":     "192.168.1.253/24", // 裸 IP 默认 /24
		"192.168.10.253":    "192.168.10.253/24",
		"10.20.30.40/32":    "10.20.30.40/32",
	}
	for in, want := range good {
		got, err := ValidateMgmtCIDR(in)
		if err != nil {
			t.Errorf("合法管理 CIDR 被拒: %s: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("规范化 %s = %s, want %s", in, got, want)
		}
	}
	bad := []string{
		"",
		"not-a-cidr",
		"fd00::1/64",
		"192.168.1.0/24",   // 网络地址
		"192.168.1.255/24", // 广播地址
		"192.168.1.5/33",   // 前缀越界
		"192.168.1.5/0",    // 前缀下界
		"0.0.0.0/8",
		"0.1.2.3/24",
		"127.0.0.1/8",
		"169.254.10.1/16",
		"224.0.0.1/24", // 组播
		"240.0.0.1/24", // 保留
		"255.255.255.255",
	}
	for _, c := range bad {
		if _, err := ValidateMgmtCIDR(c); err == nil {
			t.Errorf("非法管理 CIDR 未被拒: %s", c)
		}
	}
}

func TestMgmtConflictsWithExtra(t *testing.T) {
	if !mgmtConflictsWithExtra("192.168.1.253", []string{"192.168.1.253/24"}) {
		t.Error("mgmt=.253 应冲突于额外地址 192.168.1.253/24")
	}
	if mgmtConflictsWithExtra("192.168.1.250", []string{"192.168.1.253/24"}) {
		t.Error("mgmt=.250 时 192.168.1.253 应允许作为额外地址")
	}
}

func TestChannelFromFreq(t *testing.T) {
	cases := map[int]int{2412: 1, 2437: 6, 2472: 13, 5180: 36, 5825: 165}
	for freq, want := range cases {
		if got := channelFromFreq(freq); got != want {
			t.Errorf("freq %d = channel %d, want %d", freq, got, want)
		}
	}
	if channelFromFreq(9000) != 0 {
		t.Error("未知频率应返回 0")
	}
}
