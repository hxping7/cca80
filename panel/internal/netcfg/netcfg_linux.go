//go:build linux

package netcfg

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"firerouter-panel/internal/deviceprofile"
	"firerouter-panel/internal/networkcfg"
)

const (
	settingsPath  = "/etc/firerouter/panel/network.json"
	relaydEnvPath = "/etc/firerouter/relayd.env"
	dhcpEnvPath   = "/etc/firerouter/dhcp.env"
	setupDhcpUnit = "firerouter-setup-dhcp.service"
)

func pendingFilePath() string { return "/run/firerouter/panel-net.json" }

func cidrIP(cidr string) string {
	host, _, err := net.ParseCIDR(cidr)
	if err != nil {
		ip, _, cut := strings.Cut(cidr, "/")
		if cut {
			return ip
		}
		return ""
	}
	return host.String()
}

type ipAddr struct {
	Ifname      string   `json:"ifname"`
	Operstate   string   `json:"operstate"`
	MTU         int      `json:"mtu"`
	Address     string   `json:"address"`
	Flags       []string `json:"flags"`
	AddressData []struct {
		Family string `json:"family"`
		Local  string `json:"local"`
		Prefix int    `json:"prefixlen"`
		Label  string `json:"label"`
	} `json:"addr_info"`
}

type ipRoute struct {
	Dst     string `json:"dst"`
	Gateway string `json:"gateway"`
	Dev     string `json:"dev"`
	Metric  int    `json:"metric"`
	Table   any    `json:"table"`
}

func runJSON(args ...string) ([]byte, error) {
	return exec.Command("ip", args...).Output()
}

func parseSimpleEnv(path string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(k)] = v
	}
	return out
}

// readConfiguredSettings 读取权威网络设置；文件不存在时从旧镜像的分散配置迁移出视图。
func readConfiguredSettings(p *deviceprofile.Profile) networkcfg.Settings {
	if s, err := networkcfg.Load(settingsPath); err == nil {
		if norm, verr := networkcfg.ValidateSettings(s, p); verr == nil {
			return norm
		}
	}
	s := networkcfg.Defaults(p)
	if env := parseSimpleEnv(relaydEnvPath); env["MGMT_CIDR"] != "" {
		if c, err := networkcfg.ValidateMgmtCIDR(env["MGMT_CIDR"]); err == nil && c != s.ManagementCIDR {
			if adjusted, aerr := networkcfg.ApplyManagementCIDR(s, c, p); aerr == nil {
				s = adjusted
			}
		}
	} else if p.ManagementLabel() != "" {
		labelFile := filepath.Join("/etc/systemd/network", "10-netplan-"+bridgeIface(p)+".network.d", "10-mgmt-label.conf")
		if raw, err := os.ReadFile(labelFile); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "Address=") {
					if c, cerr := networkcfg.ValidateMgmtCIDR(strings.TrimPrefix(line, "Address=")); cerr == nil && c != s.ManagementCIDR {
						if adjusted, aerr := networkcfg.ApplyManagementCIDR(s, c, p); aerr == nil {
							s = adjusted
						}
					}
				}
			}
		}
	}
	if env := parseSimpleEnv(dhcpEnvPath); len(env) > 0 {
		d := s.DHCPServer
		if v, ok := env["DHCP_ENABLED"]; ok {
			d.Enabled = v == "1" || v == "true"
		}
		if v, ok := env["DHCP_AUTO"]; ok {
			d.Auto = v == "1" || v == "true"
		}
		if v := env["DHCP_START"]; v != "" {
			d.Start = v
		}
		if v := env["DHCP_END"]; v != "" {
			d.End = v
		}
		if v := env["DHCP_GATEWAY"]; v != "" {
			d.Gateway = v
		}
		if v, ok := env["DHCP_DNS"]; ok {
			d.DNS = nil
			for _, item := range strings.Split(v, ",") {
				if item = strings.TrimSpace(item); item != "" {
					d.DNS = append(d.DNS, item)
				}
			}
		}
		if networkcfg.ValidateDHCPServer(d, s.ManagementCIDR) == nil {
			s.DHCPServer = d
		}
	}
	return s
}

func bridgeIface(p *deviceprofile.Profile) string {
	if iface := p.BridgeInterfaceName(); iface != "" {
		return iface
	}
	return p.ManagementInterfaceName()
}

func parseTableNumber(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case string:
		switch t {
		case "", "main":
			return 0
		default:
			n, _ := strconv.Atoi(t)
			return n
		}
	}
	return 0
}

func readOverview() Overview {
	p := deviceprofile.Resolve()
	s := readConfiguredSettings(p)
	mode := s.NetworkMode()
	caps := p.WiFiCapabilities()
	activeNetworkMode := mode == networkcfg.ModeWiFiSTARelayd
	o := Overview{
		ProfileID:           p.ID,
		ProfileName:         p.DisplayName,
		Interfaces:          []Interface{},
		Routes:              []Route{},
		DNS:                 readResolvDNS(),
		ManagementInterface: p.ManagementInterfaceName(),
		ManagementLabel:     p.ManagementLabel(),
		BridgeInterface:     p.BridgeInterfaceName(),
		UplinkInterface:     p.UplinkInterfaceName(),
		WiFiInterface:       p.WiFiInterfaceName(),
		RelaydMode:          p.UsesRelayd() && activeNetworkMode,
		NetworkMode:         mode,
		APSupported:         p.SupportsWiFiAP(),
		APSTASupported:      p.SupportsAPSTA(),
		APSTANote:           caps.APSTANote,
		APConfigured:        s.APConfigured(),
		APSSID:              s.WiFiAP.SSID,
		APChannel:           s.WiFiAP.Channel,
		APHidden:            s.WiFiAP.Hidden,
		EthernetPorts:       p.EthernetPorts(),
		ExtraAddresses:      []string{},
		ManagementCIDR:      s.ManagementCIDR,
		ManagementIP:        cidrIP(s.ManagementCIDR),
	}
	if mode == networkcfg.ModeWiredAP {
		if out, err := exec.Command("systemctl", "is-active", "firerouter-ap.service").Output(); err == nil {
			o.APActive = strings.TrimSpace(string(out)) == "active"
		}
	}
	mgmtIface := p.ManagementInterfaceName()
	mgmtIP := o.ManagementIP
	mgmtLabel := p.ManagementLabel()

	if addrRaw, err := runJSON("-j", "addr", "show"); err == nil {
		var addrs []ipAddr
		if json.Unmarshal(addrRaw, &addrs) == nil {
			for _, a := range addrs {
				ifc := Interface{Name: a.Ifname, MAC: a.Address, State: a.Operstate, MTU: a.MTU,
					Flags: a.Flags, RxBytes: readSysUint(a.Ifname, "rx_bytes"), TxBytes: readSysUint(a.Ifname, "tx_bytes")}
				if ifc.Flags == nil {
					ifc.Flags = []string{}
				}
				for _, ad := range a.AddressData {
					if ad.Family != "inet" {
						continue
					}
					cidr := ad.Local + "/" + strconv.Itoa(ad.Prefix)
					ifc.Addresses = append(ifc.Addresses, Address{
						Family: "inet", Address: ad.Local, Prefix: ad.Prefix, CIDR: cidr, Label: ad.Label,
					})
					if a.Ifname != mgmtIface {
						continue
					}
					if mgmtIP == "" && mgmtLabel != "" && ad.Label == mgmtLabel {
						mgmtIP = ad.Local
						o.ManagementIP = ad.Local
						o.ManagementCIDR = cidr
						continue
					}
					if mgmtIP != "" && ad.Local == mgmtIP {
						o.ManagementIP = ad.Local
						o.ManagementCIDR = cidr
					} else {
						o.ExtraAddresses = append(o.ExtraAddresses, cidr)
					}
				}
				o.Interfaces = append(o.Interfaces, ifc)
			}
		}
	}

	// 主路由表 + relayd 策略路由表。
	if routeRaw, err := runJSON("-j", "route", "show"); err == nil {
		var routes []ipRoute
		if json.Unmarshal(routeRaw, &routes) == nil {
			for _, r := range routes {
				o.Routes = append(o.Routes, Route{Dst: r.Dst, Gateway: r.Gateway, Dev: r.Dev, Metric: r.Metric})
				if r.Dst == "default" {
					o.Relayd.RouteOK = true
				}
			}
		}
	}
	if o.RelaydMode && p.UsesRelayd() {
		seenTable := map[int]bool{}
		for _, table := range p.PolicyTableList() {
			if seenTable[table] || table == 0 {
				continue
			}
			seenTable[table] = true
			raw, err := runJSON("-j", "route", "show", "table", strconv.Itoa(table))
			if err != nil {
				continue
			}
			var routes []ipRoute
			if json.Unmarshal(raw, &routes) != nil {
				continue
			}
			for _, r := range routes {
				o.Routes = append(o.Routes, Route{Dst: r.Dst, Gateway: r.Gateway, Dev: r.Dev, Metric: r.Metric, Table: table})
			}
		}
	}

	if o.RelaydMode && p.UsesRelayd() {
		if ruleOut, err := exec.Command("ip", "rule", "show").Output(); err == nil {
			rules := string(ruleOut)
			o.Relayd.RulesOK = true
			for _, table := range []int{p.Network.Routing.Tables.Main, p.Network.Routing.Tables.LAN} {
				if table > 0 && !strings.Contains(rules, strconv.Itoa(table)) {
					o.Relayd.RulesOK = false
					break
				}
			}
		}
		if svc, err := exec.Command("systemctl", "is-active", "relayd.service").Output(); err == nil {
			o.Relayd.Active = strings.TrimSpace(string(svc)) == "active"
		}
	}

	// DHCP 服务状态。
	o.DHCPServer = DHCPServer{
		Enabled:   s.DHCPServer.Enabled,
		Auto:      s.DHCPServer.Auto,
		Interface: p.DHCPInterfaceName(),
		Start:     s.DHCPServer.Start,
		End:       s.DHCPServer.End,
		Gateway:   s.DHCPServer.Gateway,
		DNS:       append([]string{}, s.DHCPServer.DNS...),
	}
	if out, err := exec.Command("systemctl", "is-active", setupDhcpUnit).Output(); err == nil {
		o.DHCPServer.Active = strings.TrimSpace(string(out)) == "active"
	}
	return o
}

func readSysUint(ifname, stat string) int64 {
	b, err := os.ReadFile("/sys/class/net/" + ifname + "/statistics/" + stat)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}

func readResolvDNS() []string {
	for _, path := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var dns []string
		for _, line := range strings.Split(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 && f[0] == "nameserver" && !strings.HasPrefix(f[1], "127.") {
				dns = append(dns, f[1])
			}
		}
		if len(dns) > 0 {
			return dns
		}
	}
	return []string{}
}
