//go:build windows

package netcfg

func pendingFilePath() string { return `C:\Windows\Temp\cca80-panel-net.json` }

func readOverview() Overview {
	return Overview{
		Interfaces:     []Interface{},
		Routes:         []Route{},
		DNS:            []string{},
		ManagementIP:   "",
		ManagementCIDR: "",
		ExtraAddresses: []string{},
		Relayd:         Relayd{},
	}
}
