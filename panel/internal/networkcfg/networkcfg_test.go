package networkcfg

import (
	"strings"
	"testing"

	"firerouter-panel/internal/deviceprofile"
)

func mustProfile(t *testing.T) *deviceprofile.Profile {
	t.Helper()
	p := deviceprofile.BuiltinCubieboard4()
	return &p
}

func TestDefaultsCubieboard4(t *testing.T) {
	p := mustProfile(t)
	s := Defaults(p)
	if s.ManagementCIDR != "192.168.1.253/24" {
		t.Fatalf("mgmt=%q", s.ManagementCIDR)
	}
	if s.DHCPServer.Start != "192.168.1.200" || s.DHCPServer.End != "192.168.1.240" ||
		s.DHCPServer.Gateway != "192.168.1.253" || !s.DHCPServer.Enabled || !s.DHCPServer.Auto {
		t.Fatalf("unexpected dhcp defaults: %+v", s.DHCPServer)
	}
	if len(s.ExtraAddresses) != 0 {
		t.Fatalf("extra defaults should be empty: %v", s.ExtraAddresses)
	}
}

func TestValidateSettings(t *testing.T) {
	p := mustProfile(t)
	good := Defaults(p)
	if _, err := ValidateSettings(good, p); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}

	badCases := []struct {
		name   string
		mutate func(*Settings)
	}{
		{"mgmt network addr", func(s *Settings) { s.ManagementCIDR = "192.168.1.0/24" }},
		{"mgmt broadcast", func(s *Settings) { s.ManagementCIDR = "192.168.1.255/24" }},
		{"mgmt loopback", func(s *Settings) { s.ManagementCIDR = "127.0.0.1/24" }},
		{"extra dup", func(s *Settings) { s.ExtraAddresses = []string{"192.168.1.250/24", "192.168.1.250/24"} }},
		{"extra equals mgmt", func(s *Settings) { s.ExtraAddresses = []string{"192.168.1.253/24"} }},
		{"extra inside dhcp pool", func(s *Settings) { s.ExtraAddresses = []string{"192.168.1.220/24"} }},
		{"dhcp start>end", func(s *Settings) { s.DHCPServer.Start, s.DHCPServer.End = "192.168.1.240", "192.168.1.200" }},
		{"dhcp outside subnet", func(s *Settings) { s.DHCPServer.Start, s.DHCPServer.End = "192.168.2.200", "192.168.2.240" }},
		{"dhcp contains mgmt", func(s *Settings) { s.DHCPServer.Start, s.DHCPServer.End = "192.168.1.200", "192.168.1.253" }},
		{"dhcp bad dns", func(s *Settings) { s.DHCPServer.DNS = []string{"not-an-ip"} }},
	}
	for _, tc := range badCases {
		s := Defaults(p)
		tc.mutate(&s)
		if _, err := ValidateSettings(s, p); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestDisabledDHCPWithEmptyPoolAllowed(t *testing.T) {
	p := mustProfile(t)
	s := Defaults(p)
	s.DHCPServer = DHCPServer{Enabled: false, Auto: false}
	got, err := ValidateSettings(s, p)
	if err != nil {
		t.Fatalf("disabled empty DHCP should be valid: %v", err)
	}
	if got.DHCPServer.Gateway != "192.168.1.253" {
		t.Fatalf("gateway should default to mgmt IP, got %q", got.DHCPServer.Gateway)
	}
}

func TestApplyManagementCIDRRecalculatesPool(t *testing.T) {
	p := mustProfile(t)
	s := Defaults(p)
	out, err := ApplyManagementCIDR(s, "192.168.10.253/24", p)
	if err != nil {
		t.Fatalf("ApplyManagementCIDR: %v", err)
	}
	if out.ManagementCIDR != "192.168.10.253/24" {
		t.Fatalf("mgmt=%q", out.ManagementCIDR)
	}
	if out.DHCPServer.Gateway != "192.168.10.253" || out.DHCPServer.Start != "192.168.10.200" || out.DHCPServer.End != "192.168.10.240" {
		t.Fatalf("DHCP not recalculated: %+v", out.DHCPServer)
	}
	if !out.DHCPServer.Enabled || !out.DHCPServer.Auto {
		t.Fatalf("DHCP enabled/auto should be preserved: %+v", out.DHCPServer)
	}

	// 显式保留自定义地址池：同一新网段内合法范围应保留。
	custom := Defaults(p)
	custom.DHCPServer.Start, custom.DHCPServer.End = "192.168.10.50", "192.168.10.90"
	again, err := ApplyManagementCIDR(custom, "192.168.10.253/24", p)
	if err != nil {
		t.Fatalf("ApplyManagementCIDR custom: %v", err)
	}
	if again.DHCPServer.Start != "192.168.10.50" || again.DHCPServer.End != "192.168.10.90" {
		t.Fatalf("valid custom pool should be kept: %+v", again.DHCPServer)
	}

	// 显式关闭 DHCP：换网段后保持关闭，但地址池重算。
	off := Defaults(p)
	off.DHCPServer.Enabled, off.DHCPServer.Auto = false, false
	outOff, err := ApplyManagementCIDR(off, "192.168.11.253/24", p)
	if err != nil {
		t.Fatalf("ApplyManagementCIDR disabled: %v", err)
	}
	if outOff.DHCPServer.Enabled || outOff.DHCPServer.Auto {
		t.Fatalf("disabled DHCP should remain disabled: %+v", outOff.DHCPServer)
	}
	if outOff.DHCPServer.Start != "192.168.11.200" || outOff.DHCPServer.End != "192.168.11.240" {
		t.Fatalf("pool should still be recalculated: %+v", outOff.DHCPServer)
	}

	// 新管理 IP 与现有额外地址冲突应拒绝。
	conflict := Defaults(p)
	conflict.ExtraAddresses = []string{"192.168.10.253/24"}
	if _, err := ApplyManagementCIDR(conflict, "192.168.10.253/24", p); err == nil {
		t.Fatalf("expected conflict error")
	}
}

func TestDeriveDHCPRangeSmallAndTinySubnets(t *testing.T) {
	cases := []string{"192.168.5.253/24", "10.0.0.1/26", "172.16.0.10/28"}
	for _, cidr := range cases {
		s, e, ok := deriveDHCPRange(cidr)
		if !ok || s == "" || e == "" {
			t.Errorf("%s: expected range, got ok=%v %q-%q", cidr, ok, s, e)
			continue
		}
		d := DHCPServer{Enabled: true, Auto: true, Start: s, End: e, Gateway: cidrHostIP(cidr)}
		if err := ValidateDHCPServer(d, cidr); err != nil {
			t.Errorf("%s: derived pool %s-%s invalid: %v", cidr, s, e, err)
		}
	}
	for _, cidr := range []string{"192.168.1.1/31", "192.168.1.1/32"} {
		if _, _, ok := deriveDHCPRange(cidr); ok {
			t.Errorf("%s: expected no DHCP pool", cidr)
		}
	}
}

func TestRenderOutputsUseProfileAndSettings(t *testing.T) {
	p := mustProfile(t)
	s := Defaults(p)
	s.ExtraAddresses = []string{"192.168.1.250/24"}
	relayd := RenderRelaydEnv(p, s)
	for _, want := range []string{
		"NETWORK_MODE=relayd-sta-repeater", "NETPLAN_FILE=20-firerouter.yaml",
		"MGMT_IP=192.168.1.253", "MGMT_CIDR=192.168.1.253/24",
		"BRIDGE_IF=br0", "UPLINK_IF=wlan0", "WIFI_IF=wlan0",
		"BRIDGE_MAC_MODE=uplink", "UPLINK_PROMISC=1", "MGMT_LABEL=br0:1",
		"POLICY_TABLE_MAIN=16800", "POLICY_TABLE_UPSTREAM=16801", "POLICY_TABLE_LAN=16802",
		"ROUTE_METRIC_DEFAULT=100", "ROUTE_METRIC_LINK=150", "SETUP_REQUIRES_WIFI=1", "UPLINK_GATEWAY=from-dhcp",
	} {
		if !strings.Contains(relayd, want) {
			t.Errorf("relayd env missing %q:\n%s", want, relayd)
		}
	}
	dhcp := RenderDHCPEnv(p, s)
	for _, want := range []string{"DHCP_ENABLED=1", "DHCP_AUTO=1", "DHCP_IF=br0", "DHCP_START=192.168.1.200", "DHCP_END=192.168.1.240", "DHCP_GATEWAY=192.168.1.253", "DHCP_DNS=223.5.5.5,114.114.114.114"} {
		if !strings.Contains(dhcp, want) {
			t.Errorf("dhcp env missing %q:\n%s", want, dhcp)
		}
	}
	dns := RenderDNSMasq(p, s)
	for _, want := range []string{"interface=br0", "dhcp-range=192.168.1.200,192.168.1.240,255.255.255.0,15m", "dhcp-option=option:router,192.168.1.253", "dhcp-option=option:dns-server,223.5.5.5,114.114.114.114"} {
		if !strings.Contains(dns, want) {
			t.Errorf("dnsmasq missing %q:\n%s", want, dns)
		}
	}
	dropin := RenderMgmtDropin(p, s)
	if !strings.Contains(dropin, "Address=192.168.1.253/24") || !strings.Contains(dropin, "Label=br0:1") {
		t.Errorf("mgmt dropin unexpected:\n%s", dropin)
	}
	extra := RenderExtraDropin(s)
	if !strings.Contains(extra, "Address=192.168.1.250/24") {
		t.Errorf("extra dropin unexpected:\n%s", extra)
	}
}

func TestRenderDisabledDHCPOmitsRange(t *testing.T) {
	p := mustProfile(t)
	s := Defaults(p)
	s.DHCPServer.Enabled, s.DHCPServer.Auto = false, false
	if env := RenderDHCPEnv(p, s); !strings.Contains(env, "DHCP_ENABLED=0") || !strings.Contains(env, "DHCP_AUTO=0") {
		t.Fatalf("disabled env unexpected:\n%s", env)
	}
	if dns := RenderDNSMasq(p, s); strings.Contains(dns, "dhcp-range=") || !strings.Contains(dns, "interface=br0") {
		t.Fatalf("dnsmasq disabled unexpected:\n%s", dns)
	}
}

func TestLoadSaveRoundTrip(t *testing.T) {
	path := t.TempDir() + "/sub/network.json"
	p := mustProfile(t)
	s := Defaults(p)
	s.ExtraAddresses = []string{"192.168.1.250/24"}
	if err := Save(path, s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.ManagementCIDR != s.ManagementCIDR || len(got.ExtraAddresses) != 1 || got.DHCPServer.Start != s.DHCPServer.Start ||
		strings.Join(got.DHCPServer.DNS, ",") != strings.Join(s.DHCPServer.DNS, ",") {
		t.Fatalf("roundtrip mismatch:\n got=%+v\nwant=%+v", got, s)
	}
	fallback := LoadOrDefault(t.TempDir()+"/missing.json", p)
	if fallback.ManagementCIDR != "192.168.1.253/24" {
		t.Fatalf("LoadOrDefault fallback unexpected: %+v", fallback)
	}
}

func TestWiFiAPModeSettingsAndRender(t *testing.T) {
	p := mustProfile(t)
	s := Defaults(p)
	if s.NetworkMode() != ModeWiFiSTARelayd || s.APConfigured() {
		t.Fatalf("default mode should be wifi_sta_relayd without AP config: %+v", s)
	}
	if s.WiFiAP.Channel != 6 || s.WiFiAP.CountryCode != "CN" {
		t.Fatalf("AP defaults unexpected: %+v", s.WiFiAP)
	}
	if !strings.Contains(RenderRelaydEnv(p, s), "PANEL_NETWORK_MODE=wifi_sta_relayd") {
		t.Fatalf("relayd env missing default PANEL_NETWORK_MODE:\n%s", RenderRelaydEnv(p, s))
	}

	s.Mode = ModeWiredAP
	s.WiFiAP = WiFiAP{SSID: "CCA80-AP", Password: "ap-pass-123", Hidden: true, Channel: 11, CountryCode: "cn"}
	got, err := ValidateSettings(s, p)
	if err != nil {
		t.Fatalf("valid wired_ap settings rejected: %v", err)
	}
	if got.NetworkMode() != ModeWiredAP || !got.APConfigured() {
		t.Fatalf("validated wired_ap state unexpected: %+v", got)
	}
	if got.WiFiAP.CountryCode != "CN" {
		t.Fatalf("country code should be normalized to CN, got %q", got.WiFiAP.CountryCode)
	}
	env := RenderRelaydEnv(p, got)
	if !strings.Contains(env, "PANEL_NETWORK_MODE=wired_ap") {
		t.Fatalf("relayd env missing wired_ap mode:\n%s", env)
	}
	conf := RenderHostAPD(p, got)
	for _, want := range []string{
		"interface=wlan0\n", "bridge=br0\n", "driver=nl80211\n",
		"country_code=CN\n", "ssid=CCA80-AP\n", "hw_mode=g\n", "channel=11\n",
		"ignore_broadcast_ssid=1\n", "wpa=2\n", "wpa_passphrase=ap-pass-123\n",
		"wpa_key_mgmt=WPA-PSK\n", "rsn_pairwise=CCMP\n",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("hostapd.conf missing %q:\n%s", want, conf)
		}
	}

	// ApplyManagementCIDR 应保留网络模式与 AP 配置。
	recalc, err := ApplyManagementCIDR(got, "192.168.10.253/24", p)
	if err != nil {
		t.Fatalf("ApplyManagementCIDR: %v", err)
	}
	if recalc.NetworkMode() != ModeWiredAP || recalc.WiFiAP.SSID != "CCA80-AP" || recalc.WiFiAP.Channel != 11 || !recalc.WiFiAP.Hidden {
		t.Fatalf("ApplyManagementCIDR dropped mode/AP fields: %+v", recalc)
	}

	badCases := []struct {
		name   string
		mutate func(*Settings)
	}{
		{"empty ssid", func(s *Settings) { s.WiFiAP.SSID = "" }},
		{"ssid too long", func(s *Settings) { s.WiFiAP.SSID = strings.Repeat("A", 33) }},
		{"ssid control char", func(s *Settings) { s.WiFiAP.SSID = "Bad\nSSID" }},
		{"password too short", func(s *Settings) { s.WiFiAP.Password = "1234567" }},
		{"password too long", func(s *Settings) { s.WiFiAP.Password = strings.Repeat("p", 64) }},
		{"password non-ascii", func(s *Settings) { s.WiFiAP.Password = "pass中文1234" }},
		{"channel 0 after default? out of range", func(s *Settings) { s.WiFiAP.Channel = 14 }},
		{"country invalid", func(s *Settings) { s.WiFiAP.CountryCode = "USA" }},
		{"unknown mode", func(s *Settings) { s.Mode = "router_mode" }},
	}
	for _, tc := range badCases {
		s := got
		tc.mutate(&s)
		if _, err := ValidateSettings(s, p); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}

	// 未声明支持 AP 的 profile 拒绝 wired_ap；无网口 profile 拒绝 wired_ap。
	noAP := deviceprofile.BuiltinCubieboard4()
	noAP.Network.WiFi.AP = false
	if _, err := ValidateSettings(got, &noAP); err == nil {
		t.Error("profile without WiFi AP should reject wired_ap")
	}
	noEth := deviceprofile.BuiltinCubieboard4()
	noEth.Network.EthernetPorts = nil
	noEth.Network.LAN.Interfaces = nil
	if _, err := ValidateSettings(got, &noEth); err == nil {
		t.Error("profile without ethernet ports should reject wired_ap")
	}
}
