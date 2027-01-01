//go:build windows

package netcfg

import (
	"firerouter-panel/internal/deviceprofile"
	"firerouter-panel/internal/networkcfg"
)

func pendingFilePath() string { return `C:\Windows\Temp\firerouter-panel-net.json` }

// readOverview 在非 Linux 测试宿主上返回设备 profile 与默认网络设置，供集成测试验证 API 形状。
// 真实网卡/路由/DHCP 状态只在板端 Linux 上采集。
func readOverview() Overview {
	p := deviceprofile.Resolve()
	s := networkcfg.Defaults(p)
	caps := p.WiFiCapabilities()
	return Overview{
		ProfileID:           p.ID,
		ProfileName:         p.DisplayName,
		Interfaces:          []Interface{},
		Routes:              []Route{},
		DNS:                 []string{},
		ManagementIP:        stringsCutIP(s.ManagementCIDR),
		ManagementCIDR:      s.ManagementCIDR,
		ManagementInterface: p.ManagementInterfaceName(),
		ManagementLabel:     p.ManagementLabel(),
		BridgeInterface:     p.BridgeInterfaceName(),
		UplinkInterface:     p.UplinkInterfaceName(),
		WiFiInterface:       p.WiFiInterfaceName(),
		RelaydMode:          p.UsesRelayd() && s.NetworkMode() != networkcfg.ModeWiredAP,
		NetworkMode:         s.NetworkMode(),
		APSupported:         p.SupportsWiFiAP(),
		APSTASupported:      p.SupportsAPSTA(),
		APSTANote:           caps.APSTANote,
		APConfigured:        s.APConfigured(),
		APSSID:              s.WiFiAP.SSID,
		APChannel:           s.WiFiAP.Channel,
		APHidden:            s.WiFiAP.Hidden,
		EthernetPorts:       p.EthernetPorts(),
		ExtraAddresses:      []string{},
		Relayd:              Relayd{},
		DHCPServer: DHCPServer{
			Enabled:   s.DHCPServer.Enabled,
			Auto:      s.DHCPServer.Auto,
			Active:    false,
			Interface: p.DHCPInterfaceName(),
			Start:     s.DHCPServer.Start,
			End:       s.DHCPServer.End,
			Gateway:   s.DHCPServer.Gateway,
			DNS:       append([]string{}, s.DHCPServer.DNS...),
		},
	}
}

func stringsCutIP(cidr string) string {
	for i := 0; i < len(cidr); i++ {
		if cidr[i] == '/' {
			return cidr[:i]
		}
	}
	return cidr
}
