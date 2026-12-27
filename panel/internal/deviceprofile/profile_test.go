package deviceprofile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuiltinCubieboard4(t *testing.T) {
	p := BuiltinCubieboard4()
	if err := p.Validate(); err != nil {
		t.Fatalf("builtin profile invalid: %v", err)
	}
	if p.ID != "cubieboard4" || p.Network.Mode != ModeRelaydSTARepeater || !p.UsesRelayd() {
		t.Fatalf("unexpected builtin profile: %+v", p)
	}
	if p.ManagementInterfaceName() != "br0" || p.BridgeInterfaceName() != "br0" ||
		p.DHCPInterfaceName() != "br0" || p.ManagementLabel() != "br0:1" {
		t.Fatalf("unexpected interface helpers: mgmt=%q bridge=%q dhcp=%q label=%q",
			p.ManagementInterfaceName(), p.BridgeInterfaceName(), p.DHCPInterfaceName(), p.ManagementLabel())
	}
	if !p.RequiresWiFiSetup() || !p.BridgeMACFollowsUplink() || !p.UplinkPromisc() {
		t.Fatalf("unexpected CC-A80 flags")
	}
	if got := p.PolicyTableList(); len(got) != 3 || got[0] != 16800 || got[1] != 16801 || got[2] != 16802 {
		t.Fatalf("unexpected policy tables: %v", got)
	}
}

func TestRepoCubieboard4ProfileMatchesBuiltin(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "boards", "cubieboard4", "profile.json"))
	if err != nil {
		t.Fatalf("read repo profile: %v", err)
	}
	path := filepath.Join(t.TempDir(), "device.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	b := BuiltinCubieboard4()
	b.Normalize()
	if p.ID != b.ID || p.Network.Mode != b.Network.Mode || p.Network.NetplanFile != b.Network.NetplanFile ||
		p.Network.Management.DefaultCIDR != b.Network.Management.DefaultCIDR ||
		p.Network.Routing.Tables != b.Network.Routing.Tables || p.Network.Routing.Metrics != b.Network.Routing.Metrics ||
		p.Network.FirstBootDHCP.Start != b.Network.FirstBootDHCP.Start || p.Network.FirstBootDHCP.End != b.Network.FirstBootDHCP.End ||
		p.Features != b.Features {
		t.Fatalf("repo profile diverges from builtin:\nrepo=%+v\nbuiltin=%+v", p, b)
	}
}

func TestResolveFallsBackToBuiltin(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{not-json`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvProfilePath, bad)
	p := Resolve()
	if p == nil || p.ID != "cubieboard4" {
		t.Fatalf("expected fallback cubieboard4, got %+v", p)
	}

	t.Setenv(EnvProfilePath, filepath.Join(t.TempDir(), "missing.json"))
	if got := Resolve(); got == nil || got.ID != "cubieboard4" {
		t.Fatalf("expected fallback for missing file, got %+v", got)
	}
}

func TestMinimalNonRelaydProfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "device.json")
	raw := `{
  "schema": 1,
  "id": "demo-router",
  "display_name": "Demo Router",
  "arch": "arm64",
  "features": {"wifi": false, "bluetooth": false, "relayd": false, "audio": false},
  "network": {
    "mode": "standalone",
    "uplink": {"kind": "ethernet", "interface": "eth0"},
    "lan": {"interfaces": ["eth1"], "bridge": "br-lan"},
    "management": {"interface": "br-lan", "default_cidr": "192.168.50.1/24"},
    "first_boot_dhcp": {"enabled": true, "start": "192.168.50.100", "end": "192.168.50.150"}
  }
}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if p.UsesRelayd() || p.RequiresWiFiSetup() {
		t.Fatalf("standalone ethernet profile should not use relayd / require WiFi setup")
	}
	if p.WiFiInterfaceName() != "" || p.UplinkInterfaceName() != "eth0" || p.BridgeInterfaceName() != "br-lan" {
		t.Fatalf("unexpected helpers: wifi=%q uplink=%q bridge=%q", p.WiFiInterfaceName(), p.UplinkInterfaceName(), p.BridgeInterfaceName())
	}
	if p.DHCPInterfaceName() != "br-lan" || p.ManagementInterfaceName() != "br-lan" {
		t.Fatalf("unexpected dhcp/mgmt interface")
	}
}

func TestValidateRejectsUnsafeFields(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Profile)
	}{
		{"bad id", func(p *Profile) { p.ID = "bad id!" }},
		{"bad bridge", func(p *Profile) { p.Network.LAN.Bridge = "bad bridge" }},
		{"bad netplan", func(p *Profile) { p.Network.NetplanFile = "../../etc/passwd" }},
		{"bad mgmt cidr", func(p *Profile) { p.Network.Management.DefaultCIDR = "192.168.1.0/24" }},
		{"duplicate table", func(p *Profile) { p.Network.Routing.Tables.Upstream = p.Network.Routing.Tables.Main }},
	}
	for _, tc := range cases {
		p := BuiltinCubieboard4()
		tc.mutate(&p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}
}