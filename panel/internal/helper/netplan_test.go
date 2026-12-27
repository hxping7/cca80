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

func TestRenderNetplanGenericNoWiFi(t *testing.T) {
	generic := `network:
  version: 2
  renderer: networkd
  ethernets:
    eth0:
      dhcp4: no
      optional: true
  dummy-devices:
    ccadummy0:
      dhcp4: no
  bridges:
    br0:
      interfaces: [eth0, ccadummy0]
      macaddress: "04:e6:76:32:f7:75"
      dhcp4: no
`
	out, err := RenderNetplan(generic, "Home WiFi", "secret-123", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{
		"renderer: networkd", "ccadummy0:", "br0:", "04:e6:76:32:f7:75",
	} {
		if !strings.Contains(out, keep) {
			t.Errorf("通用模板保留内容缺失: %s\n%s", keep, out)
		}
	}
	for _, want := range []string{
		"\n  wifis:\n",
		"\n    wlan0:\n",
		"\n      dhcp4: true\n",
		"\n      optional: true\n",
		"\n      regulatory-domain: CN\n",
		"\n      access-points:\n",
		"\n        'Home WiFi':\n",
		"\n          password: 'secret-123'\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("生成的 WiFi 配置缺少 %q:\n%s", want, out)
		}
	}
	// 不再写死上游网关/路由/DNS（由上游 DHCP 下发）。
	for _, unwanted := range []string{"192.168.1.254", "\n      routes:\n", "\n      nameservers:\n"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("生成的 WiFi 配置不应包含硬编码 %q:\n%s", unwanted, out)
		}
	}
	if !NetplanWiFiConfigured(out) {
		t.Error("生成的配置应被识别为已配置 WiFi")
	}
	// 再次调用应走最小替换路径，仍保留 wlan0 其余配置。
	out2, err := RenderNetplan(out, "Office", "pw-456789", true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out2, "Home WiFi") || !strings.Contains(out2, "'Office':") || !strings.Contains(out2, "hidden: true") {
		t.Errorf("二次替换失败:\n%s", out2)
	}
	if strings.Count(out2, "wifis:") != 1 || strings.Count(out2, "wlan0:") != 1 {
		t.Errorf("二次替换不应重复追加 wifis/wlan0:\n%s", out2)
	}
}

func TestRenderNetplanGenericWithEmptyWifis(t *testing.T) {
	generic := `network:
  version: 2
  wifis: {}
  ethernets:
    eth0:
      dhcp4: no
`
	out, err := RenderNetplan(generic, "Net", "pw123456", false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, "wifis:") != 1 || !strings.Contains(out, "\n  wifis:\n") || !strings.Contains(out, "access-points:") {
		t.Errorf("wifis: {} 应被替换为完整块:\n%s", out)
	}
	if !NetplanWiFiConfigured(out) {
		t.Error("应识别为已配置 WiFi")
	}
}

func TestNetplanWiFiConfigured(t *testing.T) {
	cases := map[string]bool{
		sampleNetplan: true,
		`network:
  version: 2
  wifis:
    wlan0:
      access-points: {}
`: false,
		`network:
  version: 2
  wifis:
    wlan0:
      access-points:
        "YOUR_WIFI_SSID":
          password: "YOUR_WIFI_PASSWORD"
`: false,
		`network:
  version: 2
  wifis:
    wlan0:
      access-points:
        # not configured yet
      routes:
        - to: default
`: false,
		`network:
  version: 2
  ethernets:
    eth0:
      dhcp4: no
`: false,
	}
	for input, want := range cases {
		if got := NetplanWiFiConfigured(input); got != want {
			t.Errorf("NetplanWiFiConfigured = %v, want %v for:\n%s", got, want, input)
		}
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

func TestRenderNetplanAP(t *testing.T) {
	out, err := RenderNetplanAP(sampleNetplan, "br0")
	if err != nil {
		t.Fatalf("RenderNetplanAP: %v", err)
	}
	if strings.Contains(out, "wifis:") || strings.Contains(out, "PHICOMM_9F") {
		t.Errorf("AP 模式应移除 wifis 块:\n%s", out)
	}
	if !strings.Contains(out, "    br0:\n      dhcp4: yes\n      interfaces: [eth0, ccadummy0]\n") {
		t.Errorf("AP 模式 br0 应开启 dhcp4: yes:\n%s", out)
	}
	// 保留管理静态地址/路由/其他配置。
	for _, keep := range []string{"192.168.1.253/24", "to: default", "via: 192.168.1.1", "eth0:\n      dhcp4: false"} {
		if !strings.Contains(out, keep) {
			t.Errorf("AP netplan 丢失 %q:\n%s", keep, out)
		}
	}
	if strings.Count(out, "wifis:") != 0 {
		t.Errorf("不应残留 wifis:\n%s", out)
	}

	// 无 wifis 块的 netplan 也应安全开启 br0 dhcp4 并插入到 bridge 子项顶部。
	generic := `network:
  version: 2
  renderer: networkd
  ethernets:
    eth0:
      dhcp4: no
      optional: true
  bridges:
    br0:
      interfaces: [eth0]
      addresses: [192.168.1.253/24]
`
	out2, err := RenderNetplanAP(generic, "br0")
	if err != nil {
		t.Fatalf("RenderNetplanAP generic: %v", err)
	}
	if !strings.Contains(out2, "    br0:\n      dhcp4: yes\n") {
		t.Errorf("无 dhcp4 时应插入 dhcp4: yes:\n%s", out2)
	}
	// 幂等：再次调用不重复插入。
	out3, err := RenderNetplanAP(out2, "br0")
	if err != nil {
		t.Fatalf("RenderNetplanAP idempotent: %v", err)
	}
	if strings.Count(out3, "dhcp4: yes") != 1 {
		t.Errorf("重复调用不应插入多个 dhcp4: yes:\n%s", out3)
	}
	if _, err := RenderNetplanAP(sampleNetplan, ""); err == nil {
		t.Error("空 bridge 应报错")
	}
	if _, err := RenderNetplanAP(generic, "br9"); err == nil {
		t.Error("不存在的 bridge 应报错")
	}
}

func TestRenderNetplanSTAFromAP(t *testing.T) {
	// 先切到 AP 模式（无 wifis、br0 dhcp4 yes），再切回 STA。
	apNetplan, err := RenderNetplanAP(sampleNetplan, "br0")
	if err != nil {
		t.Fatal(err)
	}
	out, err := RenderNetplanSTA(apNetplan, "br0", NetplanWiFiOptions{
		Interface: "wlan0", RegulatoryDomain: "CN", SSID: "Home", Password: "new-pass-123", Hidden: true,
	})
	if err != nil {
		t.Fatalf("RenderNetplanSTA: %v", err)
	}
	if !strings.Contains(out, "    br0:\n      dhcp4: no\n      interfaces: [eth0, ccadummy0]\n") {
		t.Errorf("切回 STA 后 br0 应恢复 dhcp4: no:\n%s", out)
	}
	for _, want := range []string{"\n  wifis:\n", "\n    wlan0:\n", "\n      access-points:\n", "'Home':", "password: 'new-pass-123'", "hidden: true"} {
		if !strings.Contains(out, want) {
			t.Errorf("STA netplan 缺少 %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "wifis:") != 1 || strings.Count(out, "br0:") != 1 {
		t.Errorf("不应重复 wifis/br0:\n%s", out)
	}
	if !NetplanWiFiConfigured(out) {
		t.Errorf("应识别为已配置 WiFi:\n%s", out)
	}
	if _, err := RenderNetplanSTA(apNetplan, "br9", NetplanWiFiOptions{SSID: "Home", Password: "pw123456"}); err == nil {
		t.Error("不存在的 bridge 应报错")
	}
}

func TestRenderNetplanAPStripEdgeCases(t *testing.T) {
	// wifis 在 ethernets 之前，且块内带注释与空行，后面还有兄弟块。
	src := `network:
  version: 2
  wifis:
    wlan0:
      # comment inside wifis
      dhcp4: true
      access-points:
        "Old":
          password: "pw"

  ethernets:
    eth0:
      dhcp4: false
  bridges:
    br0:
      interfaces: [eth0, ccadummy0]
      dhcp4: no
`
	out, err := RenderNetplanAP(src, "br0")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "wifis") || strings.Contains(out, "Old") || strings.Contains(out, "wlan0") {
		t.Errorf("wifis 块应被完整移除:\n%s", out)
	}
	for _, keep := range []string{"  ethernets:\n", "    eth0:\n", "  bridges:\n", "    br0:\n"} {
		if !strings.Contains(out, keep) {
			t.Errorf("兄弟块被误删 %q:\n%s", keep, out)
		}
	}
	if !strings.Contains(out, "      dhcp4: yes\n") {
		t.Errorf("br0 dhcp4 未改为 yes:\n%s", out)
	}
}
