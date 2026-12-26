//go:build linux

package netcfg

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	mgmtLabelPath = "/etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf"
	relaydEnvPath = "/etc/default/cca80-relayd"
)

func pendingFilePath() string { return "/run/cca80-panel-net.json" }

// readConfiguredMgmtCIDR 从权威管理配置读取当前管理 CIDR：
// 优先 10-mgmt-label.conf 的 Address=，其次 /etc/default/cca80-relayd 的 MGMT_CIDR=。
func readConfiguredMgmtCIDR() (string, string) {
	if raw, err := os.ReadFile(mgmtLabelPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "Address=") {
				if cidr, err := ValidateMgmtCIDR(strings.TrimPrefix(line, "Address=")); err == nil {
					return cidr, cidrIP(cidr)
				}
			}
		}
	}
	if raw, err := os.ReadFile(relaydEnvPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "MGMT_CIDR=") {
				val := strings.Trim(strings.TrimPrefix(line, "MGMT_CIDR="), "\"'")
				if cidr, err := ValidateMgmtCIDR(val); err == nil {
					return cidr, cidrIP(cidr)
				}
			}
		}
	}
	return "", ""
}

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
}

func runJSON(args ...string) ([]byte, error) {
	return exec.Command("ip", args...).Output()
}

func readOverview() Overview {
	o := Overview{Interfaces: []Interface{}, Routes: []Route{}, DNS: readResolvDNS(), ExtraAddresses: []string{}}
	mgmtCIDR, mgmtIP := readConfiguredMgmtCIDR()
	if mgmtCIDR != "" {
		o.ManagementCIDR = mgmtCIDR
		o.ManagementIP = mgmtIP
	}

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
					if a.Ifname != "br0" {
						continue
					}
					// 权威配置缺失时，以 br0:1 标签兜底识别当前管理地址。
					if mgmtIP == "" && ad.Label == "br0:1" {
						mgmtIP = ad.Local
						mgmtCIDR = cidr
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

	if ruleOut, err := exec.Command("ip", "rule", "show").Output(); err == nil {
		rules := string(ruleOut)
		o.Relayd.RulesOK = strings.Contains(rules, "16800") && strings.Contains(rules, "16802")
	}

	if svc, err := exec.Command("systemctl", "is-active", "relayd.service").Output(); err == nil {
		o.Relayd.Active = strings.TrimSpace(string(svc)) == "active"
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
