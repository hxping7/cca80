//go:build linux

package helper

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"firerouter-panel/internal/deviceprofile"
	"firerouter-panel/internal/networkcfg"
)

const (
	netplanDir       = "/etc/netplan"
	pendingFile      = "/run/firerouter/panel-net.json"
	runtimeProxy     = "/run/firerouter/panel-proxy.json"
	backupRoot       = "/var/lib/firerouter/panel/backups"
	runtimeDir       = "/var/lib/firerouter/panel"
	relaydEnvFile    = "/etc/firerouter/relayd.env"
	setupDhcpUnit    = "firerouter-setup-dhcp.service"
	rollbackSecs     = 120
	mgmtRollbackSecs = 180
)

func runCmd(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.Output()
	return string(out), err
}

func runLinux(cmd string, args []string) int {
	switch cmd {
	case "wifi-scan":
		return cmdWifiScan()
	case "wifi-status":
		return cmdWifiStatus()
	case "setup-status":
		return cmdSetupStatus()
	case "bt-status":
		return cmdBTStatus()
	case "bt-power":
		return cmdBTPower(args)
	case "bt-scan":
		return cmdBTScan(args)
	case "bt-pair":
		return cmdBTPair(args)
	case "bt-connect":
		return cmdBTConnect(args)
	case "bt-disconnect":
		return cmdBTDisconnect(args)
	case "bt-remove":
		return cmdBTRemove(args)
	case "net-init":
		return cmdNetInit(args)
	case "wifi-connect":
		return cmdWifiConnect(args)
	case "extra-set":
		return cmdExtraSet(args)
	case "mgmt-set":
		return cmdMgmtSet(args)
	case "dhcp-set":
		return cmdDHCPSet(args)
	case "dhcp-reconcile":
		return cmdDHCPReconcile()
	case "net-mode-set":
		return cmdNetModeSet(args)
	case "net-confirm":
		return cmdNetConfirm(args)
	case "net-rollback":
		return cmdNetRollback(args)
	case "proxy-start":
		return cmdProxyStart(args)
	case "proxy-stop":
		return cmdProxyStop()
	case "proxy-status":
		return cmdProxyStatus()
	case "audio-status":
		return cmdAudioStatus()
	case "ota-status":
		return cmdOtaStatus()
	case "ota-arm":
		return cmdOtaArm(args)
	case "ota-disarm":
		return cmdOtaDisarm()
	case "ota-reboot":
		return cmdOtaReboot()
	case "ota-snapshot":
		return cmdOtaSnapshot(args)
	case "ota-restore":
		return cmdOtaRestore(args)
	case "ota-kernel-apply":
		return cmdOtaKernelApply(args)
	case "ota-boot-apply":
		return cmdOtaBootApply(args)
	case "ota-data-info":
		return cmdOtaDataInfo(args)
	case "ota-data-usage":
		return cmdOtaDataUsage(args)
	case "ota-data-copy":
		return cmdOtaDataCopy(args)
	case "ota-data-partition":
		return cmdOtaDataPartition(args)
	case "ssh-status":
		return cmdSshStatus()
	case "ssh-config-set":
		return cmdSshConfigSet(args)
	case "ssh-authorized-add":
		return cmdSshAuthorizedAdd(args)
	case "ssh-authorized-remove":
		return cmdSshAuthorizedRemove(args)
	case "ssh-service":
		return cmdSshService(args)
	case "ssh-root-password":
		return cmdSshRootPassword(args)
	case "share-init":
		return cmdShareInit()
	case "share-status":
		return cmdShareStatus()
	case "share-settings-set":
		return cmdShareSettingsSet(args)
	case "share-user-set":
		return cmdShareUserSet(args)
	case "share-user-delete":
		return cmdShareUserDelete(args)
	case "share-set":
		return cmdShareSet(args)
	case "share-delete":
		return cmdShareDelete(args)
	case "migrate-legacy":
		return cmdMigrateLegacy(args)
	}
	return writeErr("unknown_command", cmd)
}

// --- WiFi 扫描 / 状态 ---

func cmdWifiScan() int {
	p := activeProfile()
	iface := p.WiFiInterfaceName()
	if iface == "" {
		return writeErr("wifi_unsupported", "当前设备 profile 未启用 WiFi")
	}
	// 首启通用镜像尚未配置无线接口，接口可能处于 DOWN，先置 UP 再扫描。
	_, _ = runCmd("ip", "link", "set", iface, "up")
	// 先触发一次扫描；EBUSY 时再 dump 缓存
	_, _ = runCmd("iw", "dev", iface, "scan", "trigger")
	time.Sleep(3 * time.Second)
	out, err := runCmd("iw", "dev", iface, "scan", "dump")
	if err != nil {
		out, err = runCmd("iw", "dev", iface, "scan")
		if err != nil {
			return writeErr("iw_failed", "扫描失败: "+err.Error())
		}
	}
	writeOK(map[string]any{"networks": parseIwScan(out)})
	return 0
}

func parseIwScan(out string) []map[string]any {
	type netEnt struct {
		ssid, bssid, security string
		freq, channel         int
		signal                float64
	}
	var list []netEnt
	var cur *netEnt
	flush := func() {
		if cur != nil && cur.ssid != "" {
			list = append(list, *cur)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "BSS ") {
			flush()
			bssid := strings.TrimSpace(strings.TrimPrefix(t, "BSS "))
			if i := strings.Index(bssid, "("); i >= 0 {
				bssid = strings.TrimSpace(bssid[:i])
			}
			cur = &netEnt{bssid: bssid}
			continue
		}
		if cur == nil {
			continue
		}
		switch {
		case strings.HasPrefix(t, "SSID:"):
			cur.ssid = strings.TrimSpace(strings.TrimPrefix(t, "SSID:"))
		case strings.HasPrefix(t, "signal:"):
			fmt.Sscanf(strings.TrimPrefix(t, "signal:"), "%f", &cur.signal)
		case strings.HasPrefix(t, "freq:"):
			fmt.Sscanf(strings.TrimPrefix(t, "freq:"), "%d", &cur.freq)
			cur.channel = channelFromFreq(cur.freq)
		case strings.HasPrefix(t, "capability:"):
			if strings.Contains(t, "Privacy") {
				cur.security = "wep"
			}
		case strings.HasPrefix(t, "RSN:"):
			cur.security = "wpa2"
		case strings.HasPrefix(t, "WPA:"):
			if cur.security == "" || cur.security == "wep" {
				cur.security = "wpa"
			}
		}
	}
	flush()

	// 同 SSID 保留信号最强；按信号降序
	best := map[string]int{}
	filtered := make([]map[string]any, 0, len(list))
	for i, n := range list {
		if n.ssid == "" {
			continue
		}
		if j, ok := best[n.ssid]; ok {
			if list[j].signal >= n.signal {
				continue
			}
		}
		best[n.ssid] = i
	}
	for _, i := range best {
		n := list[i]
		if n.security == "" {
			n.security = "open"
		}
		filtered = append(filtered, map[string]any{
			"ssid": n.ssid, "bssid": n.bssid, "freq_mhz": n.freq,
			"channel": n.channel, "signal_dbm": n.signal, "security": n.security,
		})
	}
	// 降序
	for i := 0; i < len(filtered); i++ {
		for j := i + 1; j < len(filtered); j++ {
			a, _ := filtered[i]["signal_dbm"].(float64)
			b, _ := filtered[j]["signal_dbm"].(float64)
			if b > a {
				filtered[i], filtered[j] = filtered[j], filtered[i]
			}
		}
	}
	return filtered
}

// collectWifiDNS 返回 WiFi STA 接口的真实上游 DNS，避免把 systemd-resolved
// 本机 stub（/etc/resolv.conf 里的 127.0.0.53）错误展示给用户。
func collectWifiDNS(iface string) []string {
	if iface != "" {
		if out, err := runCmd("resolvectl", "dns", iface); err == nil {
			if dns := ParseResolvectlDNS(out); len(dns) > 0 {
				return dns
			}
		}
		if out, err := runCmd("resolvectl", "status", iface); err == nil {
			if dns := ParseResolvectlStatusDNS(out); len(dns) > 0 {
				return dns
			}
		}
	}
	for _, p := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if dns := ParseResolvConfDNS(string(raw)); len(dns) > 0 {
			return dns
		}
	}
	return nil
}

func collectWifiStatus(p *deviceprofile.Profile) map[string]any {
	iface := p.WiFiInterfaceName()
	status := map[string]any{"interface": iface, "connected": false, "supported": iface != ""}
	if iface == "" {
		return status
	}
	link, err := runCmd("iw", "dev", iface, "link")
	if err == nil && !strings.Contains(link, "Not connected") {
		for _, line := range strings.Split(link, "\n") {
			f := strings.Fields(line)
			if len(f) == 0 {
				continue
			}
			switch f[0] {
			case "Connected":
				status["connected"] = true
				if len(f) >= 3 && f[1] == "to" {
					status["bssid"] = f[2]
				}
			case "SSID:":
				status["ssid"] = strings.TrimSpace(strings.Join(f[1:], " "))
				status["connected"] = true
			case "BSSID:", "bssid":
				if len(f) >= 2 {
					status["bssid"] = f[1]
				}
			case "signal:":
				var v float64
				fmt.Sscanf(strings.Join(f[1:], " "), "%f", &v)
				status["signal_dbm"] = v
			case "freq:":
				var v int
				fmt.Sscanf(strings.Join(f[1:], " "), "%d", &v)
				status["freq_mhz"] = v
			}
		}
	}
	if addr, err := runCmd("ip", "-4", "addr", "show", "dev", iface); err == nil {
		for _, line := range strings.Split(addr, "\n") {
			if strings.Contains(line, "inet ") {
				f := strings.Fields(line)
				if len(f) >= 2 {
					status["ip"] = strings.Split(f[1], "/")[0]
				}
			}
		}
	}
	if rt, err := runCmd("ip", "route", "show", "default", "dev", iface); err == nil {
		f := strings.Fields(rt)
		for i, v := range f {
			if v == "via" && i+1 < len(f) {
				status["gateway"] = f[i+1]
			}
		}
	}
	if dns := collectWifiDNS(iface); len(dns) > 0 {
		status["dns"] = dns
	}
	return status
}

func cmdWifiStatus() int {
	p := activeProfile()
	s := loadNetworkSettings(p)
	st := collectWifiStatus(p)
	st["network_mode"] = s.NetworkMode()
	st["ap_active"] = unitActive(apUnit)
	st["ap_configured"] = s.APConfigured()
	st["ap_ssid"] = s.WiFiAP.SSID
	st["ap_channel"] = s.WiFiAP.Channel
	st["ap_hidden"] = s.WiFiAP.Hidden
	writeOK(map[string]any{"status": st})
	return 0
}

// netplanWiFiConfiguredFor 读取设备 profile 指定的 netplan 判断是否已配置真实 WiFi SSID。
func netplanWiFiConfiguredFor(p *deviceprofile.Profile) bool {
	if p.WiFiInterfaceName() == "" {
		return false
	}
	raw, err := os.ReadFile(netplanPath(p))
	if err != nil {
		return false
	}
	return NetplanWiFiConfigured(string(raw))
}

func netplanWiFiConfigured() bool {
	return netplanWiFiConfiguredFor(activeProfile())
}

func unitActive(unit string) bool {
	out, err := runCmd("systemctl", "is-active", unit)
	return err == nil && strings.TrimSpace(out) == "active"
}

// cmdSetupStatus 供面板初始化向导判断首启状态、网络模式与网络就绪情况。
func cmdSetupStatus() int {
	p := activeProfile()
	s := loadNetworkSettings(p)
	mode := s.NetworkMode()
	ws := collectWifiStatus(p)
	cidr, ip, _ := readMgmtInfo()
	wifiConfigured := netplanWiFiConfiguredFor(p)
	apActive := unitActive(apUnit)
	addrOK, _, _ := checkMgmt(p)
	apReady := s.APConfigured() && apActive && addrOK
	networkReady := true
	wifiRequired := false
	switch mode {
	case networkcfg.ModeWiredAP:
		networkReady = apReady
		wifiRequired = false
	default:
		wifiRequired = p.RequiresWiFiSetup()
		if wifiRequired {
			networkReady = wifiConfigured
		}
	}
	caps := p.WiFiCapabilities()
	iface := p.WiFiInterfaceName()
	apSupported := p.SupportsWiFiAP()
	ports := p.EthernetPorts()
	supportedModes := []string{}
	if p.Features.WiFi && iface != "" {
		supportedModes = append(supportedModes, networkcfg.ModeWiFiSTARelayd)
	}
	if apSupported && len(ports) > 0 {
		supportedModes = append(supportedModes, networkcfg.ModeWiredAP)
	}
	routerNote := "当前设备仅 1 个有线网口，只能使用有线 AP 模式；多网口路由模式需要至少 2 个网口"
	if len(ports) >= 2 {
		routerNote = "当前构建尚未实现多网口路由模式（WAN/LAN 分流与 NAT），请使用 WiFi STA（relayd）或有线 AP 模式"
	}
	out := map[string]any{
		"profile_id":            p.ID,
		"profile_display_name":  p.DisplayName,
		"wifi_required":         wifiRequired,
		"network_ready":         networkReady,
		"wifi_configured":       wifiConfigured,
		"wifi_connected":        ws["connected"],
		"management_cidr":       cidr,
		"management_ip":         ip,
		"management_interface":  p.ManagementInterfaceName(),
		"relayd_mode":           p.UsesRelayd(),
		"network_mode":          mode,
		"supported_modes":       supportedModes,
		"wifi_ap_supported":     apSupported,
		"ap_sta_supported":      p.SupportsAPSTA(),
		"ap_sta_note":           caps.APSTANote,
		"ap_configured":         s.APConfigured(),
		"ap_active":             apActive,
		"ap_ssid":               s.WiFiAP.SSID,
		"ap_channel":            s.WiFiAP.Channel,
		"ap_hidden":             s.WiFiAP.Hidden,
		"ap_country_code":       s.WiFiAP.CountryCode,
		"ap_password_set":       s.WiFiAP.Password != "",
		"ap_channel_default":    caps.APChannelDefault,
		"ap_channel_max":        caps.APChannelMax,
		"ethernet_ports":        ports,
		"ethernet_port_count":   len(ports),
		"router_mode_supported": false,
		"router_mode_note":      routerNote,
		"setup_dhcp_active":     unitActive(setupDhcpUnit),
		"relayd_active":         mode == networkcfg.ModeWiFiSTARelayd && p.UsesRelayd() && unitActive(relaydUnit),
		"dhcp_server":           dhcpStatusMap(p, s),
	}
	if ssid, ok := ws["ssid"]; ok {
		out["ssid"] = ssid
	}
	if wifiIP, ok := ws["ip"]; ok {
		out["wifi_ip"] = wifiIP
	}
	writeOK(out)
	return 0
}

// --- 蓝牙 ---

// runBT 调用 bluetoothctl 并清理 ANSI/CR 输出。
func runBT(args ...string) (string, error) {
	out, err := runCmd("bluetoothctl", args...)
	return cleanBTOutput(out), err
}

func collectBTStatus() map[string]any {
	st := map[string]any{"hci": "hci0", "available": false, "powered": false}
	out, err := runBT("show")
	if err != nil {
		st["error"] = "蓝牙控制器未就绪（hci0 DOWN 或固件未加载）"
		return st
	}
	avail, powered, address, name, discovering := parseBTShow(out)
	if !avail {
		st["error"] = "蓝牙控制器未就绪（hci0 DOWN 或固件未加载）"
		return st
	}
	st["available"] = true
	st["powered"] = powered
	st["address"] = address
	st["name"] = name
	st["discovering"] = discovering
	return st
}

func cmdBTStatus() int {
	writeOK(map[string]any{"status": collectBTStatus()})
	return 0
}

func btControllerAvailable() bool {
	out, err := runBT("show")
	if err != nil {
		return false
	}
	avail, _, _, _, _ := parseBTShow(out)
	return avail
}

// btReadyError 检查控制器可用且已上电；返回空串表示可用。
func btReadyError() string {
	out, err := runBT("show")
	if err != nil {
		return "蓝牙控制器未就绪（hci0 DOWN 或固件未加载）"
	}
	avail, powered, _, _, _ := parseBTShow(out)
	if !avail {
		return "蓝牙控制器未就绪（hci0 DOWN 或固件未加载）"
	}
	if !powered {
		return "蓝牙未开启，请先开启蓝牙电源"
	}
	return ""
}

func cmdBTPower(args []string) int {
	on, ok := flagBool(args, "on")
	if !ok {
		return writeErr("missing_argument", "缺少 --on")
	}
	if !btControllerAvailable() {
		return writeErr("bluetooth_unavailable", "蓝牙控制器未就绪（hci0 DOWN 或固件未加载）")
	}
	action := "off"
	if on {
		action = "on"
	}
	if out, err := runBT("power", action); err != nil {
		return writeErr("bluetooth_unavailable", "电源操作失败: "+btFailureReason(out, err.Error()))
	}
	return cmdBTStatus()
}

func cmdBTScan(args []string) int {
	secs := 8
	if v, ok := flagString(args, "seconds"); ok {
		fmt.Sscanf(v, "%d", &secs)
	}
	if secs < 3 || secs > 15 {
		return writeErr("invalid_argument", "seconds 需在 3–15")
	}
	if !btControllerAvailable() {
		return writeErr("bluetooth_unavailable", "蓝牙控制器未就绪（hci0 DOWN 或固件未加载）")
	}
	// 单次阻塞扫描（--timeout N 自行退出），不再额外 sleep
	if out, err := runBT("--timeout", fmt.Sprint(secs), "scan", "on"); err != nil {
		return writeErr("bluetooth_unavailable", "扫描失败: "+btFailureReason(out, err.Error()))
	}
	devices, err := listBTDevices()
	if err != nil {
		return writeErr("bluetooth_unavailable", "读取设备失败: "+err.Error())
	}
	writeOK(map[string]any{"devices": devices, "status": collectBTStatus()})
	return 0
}

// listBTDevices 共享读取蓝牙设备列表并标注 paired/connected。
func listBTDevices() ([]map[string]any, error) {
	paired := map[string]bool{}
	connected := map[string]bool{}
	if out, err := runBT("devices", "Paired"); err == nil {
		for _, d := range parseBTDevices(out) {
			paired[d["mac"].(string)] = true
		}
	}
	if out, err := runBT("devices", "Connected"); err == nil {
		for _, d := range parseBTDevices(out) {
			connected[d["mac"].(string)] = true
		}
	}
	out, err := runBT("devices")
	if err != nil {
		return nil, err
	}
	devices := parseBTDevices(out)
	for _, d := range devices {
		mac := d["mac"].(string)
		d["paired"] = paired[mac]
		d["connected"] = connected[mac]
	}
	return devices, nil
}

// readBTInfo 读取并解析 bluetoothctl info 输出。
func readBTInfo(mac string) (btInfo, string, error) {
	out, err := runBT("info", mac)
	return parseBTInfo(out), out, err
}

// btMACArg 严格解析 --mac XX:XX:XX:XX:XX:XX。
func btMACArg(args []string) (string, string) {
	if len(args) != 2 || args[0] != "--mac" {
		return "", "参数格式应为 --mac XX:XX:XX:XX:XX:XX"
	}
	mac, err := NormalizeBTMAC(args[1])
	if err != nil {
		return "", err.Error()
	}
	return mac, ""
}

func writeBTActionOK(devices []map[string]any, status map[string]any, message string) int {
	if devices == nil {
		devices = []map[string]any{}
	}
	payload := map[string]any{"devices": devices, "status": status}
	if message != "" {
		payload["message"] = message
	}
	writeOK(payload)
	return 0
}

func btActionError(code, msg string) int {
	return writeErr(code, msg)
}

func cmdBTPair(args []string) int {
	mac, argErr := btMACArg(args)
	if argErr != "" {
		return writeErr("invalid_argument", argErr)
	}
	if msg := btReadyError(); msg != "" {
		return writeErr("bluetooth_unavailable", msg)
	}
	// 未知/未扫描 MAC 直接返回可读失败，不等待 12s 配对超时。
	info, infoOut, _ := readBTInfo(mac)
	if !info.Found {
		return btActionError("bluetooth_pair_failed", btPairErrMessage(infoOut))
	}
	if pout, perr := runBT("pairable", "on"); perr != nil {
		return btActionError("bluetooth_pair_failed", btPairErrMessage(pout, perr.Error()))
	}
	out, err := runBT("--agent", "NoInputNoOutput", "--timeout", "12", "pair", mac)
	info, infoOut, _ = readBTInfo(mac)
	if !info.Paired {
		outs := []string{out, infoOut}
		if err != nil {
			outs = append(outs, err.Error())
		}
		return btActionError("bluetooth_pair_failed", btPairErrMessage(outs...))
	}
	msg := "配对成功，已自动信任"
	if tout, terr := runBT("trust", mac); terr != nil {
		_ = tout
		msg = "配对成功，但自动信任失败，请检查设备状态"
	}
	devices, lerr := listBTDevices()
	if lerr != nil {
		return writeErr("bluetooth_unavailable", "读取设备失败: "+lerr.Error())
	}
	st := collectBTStatus()
	st["paired"] = true
	return writeBTActionOK(devices, st, msg)
}

func cmdBTConnect(args []string) int {
	mac, argErr := btMACArg(args)
	if argErr != "" {
		return writeErr("invalid_argument", argErr)
	}
	if msg := btReadyError(); msg != "" {
		return writeErr("bluetooth_unavailable", msg)
	}
	info, infoOut, _ := readBTInfo(mac)
	if !info.Found {
		return btActionError("bluetooth_connect_failed", btConnectErrMessage(infoOut))
	}
	if !info.Paired {
		return btActionError("bluetooth_connect_failed", "连接失败：设备尚未配对，请先配对")
	}
	msg := "设备已连接"
	if !info.Connected {
		out, err := runBT("--timeout", "12", "connect", mac)
		info, infoOut, _ = readBTInfo(mac)
		if !info.Connected {
			outs := []string{out, infoOut}
			if err != nil {
				outs = append(outs, err.Error())
			}
			return btActionError("bluetooth_connect_failed", btConnectErrMessage(outs...))
		}
		msg = "连接成功"
	}
	devices, lerr := listBTDevices()
	if lerr != nil {
		return writeErr("bluetooth_unavailable", "读取设备失败: "+lerr.Error())
	}
	return writeBTActionOK(devices, collectBTStatus(), msg)
}

func cmdBTDisconnect(args []string) int {
	mac, argErr := btMACArg(args)
	if argErr != "" {
		return writeErr("invalid_argument", argErr)
	}
	if msg := btReadyError(); msg != "" {
		return writeErr("bluetooth_unavailable", msg)
	}
	before, beforeOut, _ := readBTInfo(mac)
	if !before.Found {
		return btActionError("bluetooth_disconnect_failed", "断开失败：设备不存在或不可用（尚未配对/未扫描到）")
	}
	out, err := runBT("--timeout", "10", "disconnect", mac)
	after, afterOut, _ := readBTInfo(mac)
	if after.Connected {
		outs := []string{out, afterOut, beforeOut}
		if err != nil {
			outs = append(outs, err.Error())
		}
		return btActionError("bluetooth_disconnect_failed", btDisconnectErrMessage(outs...))
	}
	msg := "已断开连接"
	if !before.Connected {
		msg = "设备未连接"
	}
	devices, lerr := listBTDevices()
	if lerr != nil {
		return writeErr("bluetooth_unavailable", "读取设备失败: "+lerr.Error())
	}
	return writeBTActionOK(devices, collectBTStatus(), msg)
}

func cmdBTRemove(args []string) int {
	mac, argErr := btMACArg(args)
	if argErr != "" {
		return writeErr("invalid_argument", argErr)
	}
	if msg := btReadyError(); msg != "" {
		return writeErr("bluetooth_unavailable", msg)
	}
	before, beforeOut, _ := readBTInfo(mac)
	if !before.Found || !before.Paired {
		return btActionError("bluetooth_remove_failed", "移除配对失败：设备不存在或未配对")
	}
	out, err := runBT("remove", mac)
	devices, lerr := listBTDevices()
	if lerr != nil {
		return writeErr("bluetooth_unavailable", "读取设备失败: "+lerr.Error())
	}
	for _, d := range devices {
		if d["mac"].(string) == mac {
			outs := []string{out, beforeOut}
			if err != nil {
				outs = append(outs, err.Error())
			}
			return btActionError("bluetooth_remove_failed", btRemoveErrMessage(outs...))
		}
	}
	return writeBTActionOK(devices, collectBTStatus(), "已移除配对")
}

// --- 网络两阶段变更 ---

func cmdWifiConnect(args []string) int {
	p := activeProfile()
	iface := p.WiFiInterfaceName()
	if iface == "" {
		return writeErr("wifi_unsupported", "当前设备 profile 未启用 WiFi")
	}
	ssidB64, code, ok := requireString(args, "ssid-b64")
	if !ok {
		return code
	}
	pwB64, code, ok := requireString(args, "password-b64")
	if !ok {
		return code
	}
	hidden, _ := flagBool(args, "hidden")
	ssid, err := base64.StdEncoding.DecodeString(ssidB64)
	if err != nil {
		return writeErr("invalid_argument", "ssid base64 非法")
	}
	pw, _ := base64.StdEncoding.DecodeString(pwB64)
	if len(ssid) == 0 || len(ssid) > 32 {
		return writeErr("invalid_argument", "SSID 长度非法")
	}
	if len(pw) != 0 && (len(pw) < 8 || len(pw) > 63) {
		return writeErr("invalid_argument", "密码长度非法")
	}
	if pending := readPending(); pending != nil {
		return writeErr("pending_exists", "已有待确认的网络变更，请先确认或回滚后再提交")
	}

	settings := loadNetworkSettings(p)
	wasAP := settings.NetworkMode() == networkcfg.ModeWiredAP

	targetNetplan := netplanPath(p)
	original, err := os.ReadFile(targetNetplan)
	if err != nil {
		return writeErr("netplan_read_failed", "读取现有 netplan 失败: "+err.Error())
	}
	regDomain := p.Network.Uplink.RegulatoryDomain
	if regDomain == "" {
		regDomain = "CN"
	}
	opts := NetplanWiFiOptions{
		Interface: iface, RegulatoryDomain: regDomain,
		SSID: string(ssid), Password: string(pw), Hidden: hidden,
	}
	var candidate string
	if wasAP {
		// 从有线 AP 模式切回 WiFi STA+relayd：恢复 br0 dhcp4=no 并写入 wlan0 STA 配置。
		candidate, err = RenderNetplanSTA(string(original), p.BridgeInterfaceName(), opts)
	} else {
		candidate, err = RenderNetplanFor(string(original), opts)
	}
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}

	pendingID := newID()
	backupDir := filepath.Join(backupRoot, "net-"+pendingID)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return writeErr("backup_failed", err.Error())
	}
	backupModeFiles(backupDir)

	if err := validateNetplanCandidate(p, candidate); err != nil {
		return writeErr("netplan_invalid", "候选配置校验失败: "+err.Error())
	}

	rollback := func() {
		stopTimer(pendingID)
		restoreNetworkFilesAndServices(backupDir, p)
	}

	if err := writeAtomic(targetNetplan, []byte(candidate), 0o600); err != nil {
		rollback()
		return writeErr("write_failed", err.Error())
	}
	if wasAP {
		next := settings
		next.Mode = networkcfg.ModeWiFiSTARelayd
		if _, werr := writeAllNetworkFiles(p, next); werr != nil {
			rollback()
			return writeErr("write_failed", werr.Error())
		}
	}
	armedAt := time.Now()
	if err := armRollbackTimer(pendingID, rollbackSecs); err != nil {
		rollback()
		return writeErr("rollback_timer_failed", err.Error())
	}
	// 仅自动模式的临时 DHCP 在应用 WiFi 前停止，避免与上游路由器 DHCP 冲突；
	// 用户显式常驻开启的 DHCP 服务保持不变。
	explicitDHCP := settings.DHCPServer.Enabled && !settings.DHCPServer.Auto
	if !explicitDHCP {
		stopSetupDhcp()
	}
	if wasAP {
		teardownAPMode()
	}
	if _, err := runCmd("netplan", "apply"); err != nil {
		rollback()
		return writeErr("netplan_apply_failed", err.Error())
	}
	if err := alignBridgeMAC(p); err != nil {
		rollback()
		return writeErr("bridge_mac_failed", "桥 MAC 对齐失败: "+err.Error())
	}
	if p.UsesRelayd() {
		// 未配置 WiFi 时 relayd.service 会被 ExecCondition 跳过；显式 reset-failed 并
		// 非阻塞重启，waitForWifiConnect 轮询等待 relayd 规则与上行接口就绪。
		_, _ = runCmd("systemctl", "reset-failed", "relayd.service")
		_, _ = runCmd("systemctl", "restart", "--no-block", "relayd.service")
	}
	if !waitForWifiConnect(string(ssid), p) {
		rollback()
		return writeErr("validation_failed", "连接校验失败，已回滚")
	}
	expiresAt := armedAt.Add(rollbackSecs * time.Second)
	writePending(pendingID, "wifi", backupDir, expiresAt, string(ssid))
	writeOK(map[string]any{"pending_id": pendingID,
		"expires_at": expiresAt.Format(time.RFC3339), "target": string(ssid)})
	return 0
}

func waitForWifiConnect(ssid string, p *deviceprofile.Profile) bool {
	iface := p.WiFiInterfaceName()
	// 最多等待约 30s：涵盖无线接口关联、DHCP、relayd ExecStartPre（等待上行 IPv4）
	// 与策略规则/路由建立。处于 activating 的 relayd 不重启，避免打断 precheck。
	for i := 0; i < 60; i++ {
		if i > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		link, err := runCmd("iw", "dev", iface, "link")
		linked := err == nil && !strings.Contains(link, "Not connected") &&
			strings.Contains(link, "SSID: "+ssid)
		if !linked {
			continue
		}
		addrOK, rulesOK, relaydOK := checkMgmt(p)
		if !p.UsesRelayd() {
			wifiAddr, _ := runCmd("ip", "-4", "addr", "show", "dev", iface)
			if addrOK && strings.Contains(wifiAddr, "inet ") {
				return true
			}
			continue
		}
		if addrOK && rulesOK && relaydOK {
			return true
		}
		act, _ := runCmd("systemctl", "is-active", "relayd.service")
		state := strings.TrimSpace(act)
		if !relaydOK && state != "activating" && i%4 == 2 {
			_, _ = runCmd("systemctl", "reset-failed", "relayd.service")
			_, _ = runCmd("systemctl", "restart", "--no-block", "relayd.service")
		} else if relaydOK && !rulesOK && i%4 == 3 {
			_, _ = runCmd("systemctl", "restart", "--no-block", "relayd.service")
		}
	}
	return false
}

func cmdExtraSet(args []string) int {
	p := activeProfile()
	cidrsStr, ok := flagString(args, "cidrs")
	if !ok {
		return writeErr("missing_argument", "缺少 --cidrs")
	}
	if pending := readPending(); pending != nil {
		return writeErr("pending_exists", "已有待确认的网络变更，请先确认或回滚后再提交")
	}
	s := loadNetworkSettings(p)
	curMgmtIP := mgmtIPOf(s.ManagementCIDR)
	cidrs, err := networkcfg.ValidateExtraCIDRs(strings.Split(cidrsStr, ","))
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	for _, norm := range cidrs {
		if mgmtIPOf(norm) == curMgmtIP {
			return writeErr("invalid_argument", "不能与当前管理 IP 重复: "+norm)
		}
	}
	s.ExtraAddresses = cidrs
	norm, err := networkcfg.ValidateSettings(s, p)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}

	pendingID := newID()
	backupDir := filepath.Join(backupRoot, "net-"+pendingID)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return writeErr("backup_failed", err.Error())
	}
	backupFile := func(name, path string) {
		if raw, rerr := os.ReadFile(path); rerr == nil {
			_ = os.WriteFile(filepath.Join(backupDir, name), raw, 0o600)
		}
	}
	backupFile("network.json", settingsFile)
	backupFile("20-panel-extra.conf", extraConfPath(p))

	if err := os.MkdirAll(filepath.Dir(settingsFile), 0o755); err != nil {
		return writeErr("internal", err.Error())
	}
	if err := networkcfg.Save(settingsFile, norm); err != nil {
		return writeErr("write_failed", err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(extraConfPath(p)), 0o755); err != nil {
		restoreBackup("extra", backupDir, p)
		return writeErr("internal", err.Error())
	}
	if len(cidrs) == 0 {
		_ = os.Remove(extraConfPath(p))
	} else if err := writeAtomic(extraConfPath(p), []byte(networkcfg.RenderExtraDropin(norm)), 0o600); err != nil {
		restoreBackup("extra", backupDir, p)
		return writeErr("write_failed", err.Error())
	}
	armedAt := time.Now()
	if err := armRollbackTimer(pendingID, rollbackSecs); err != nil {
		restoreBackup("extra", backupDir, p)
		return writeErr("rollback_timer_failed", err.Error())
	}
	_, _ = runCmd("networkctl", "reload")
	_ = alignBridgeMAC(p)
	if p.UsesRelayd() && netplanWiFiConfiguredFor(p) {
		_, _ = runCmd("systemctl", "restart", "relayd.service")
	}
	// networkd 的 reload 是异步的：轮询等待新地址生效，避免误判后回滚。
	valid := false
	for i := 0; i < 16; i++ {
		if validateExtras(cidrs, p) {
			valid = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !valid {
		restoreBackup("extra", backupDir, p)
		stopTimer(pendingID)
		return writeErr("validation_failed", "额外地址校验失败，已回滚")
	}
	expiresAt := armedAt.Add(rollbackSecs * time.Second)
	target := strings.Join(cidrs, ", ")
	if target == "" {
		target = "无（清空额外地址）"
	}
	writePending(pendingID, "extra", backupDir, expiresAt, target)
	writeOK(map[string]any{"pending_id": pendingID,
		"expires_at": expiresAt.Format(time.RFC3339), "target": target})
	return 0
}

// cmdMgmtSet 两阶段修改管理 IP：校验 → 备份 → 写统一设置/派生配置 → 先武装回滚定时器 →
// networkctl reload + 对齐桥 MAC + （relayd 模式）重启 relayd → 轮询校验 → 写 pending(action=mgmt,target)。
func cmdMgmtSet(args []string) int {
	rawCIDR, ok := flagString(args, "cidr")
	if !ok {
		return writeErr("missing_argument", "缺少 --cidr")
	}
	cidr, err := networkcfg.ValidateMgmtCIDR(rawCIDR)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	if pending := readPending(); pending != nil {
		return writeErr("pending_exists", "已有待确认的网络变更，请先确认或回滚后再提交")
	}
	p := activeProfile()
	s := loadNetworkSettings(p)
	curCIDR := s.ManagementCIDR
	if cidr == curCIDR {
		writeOK(map[string]any{"ok": true, "unchanged": true, "target": cidr,
			"message": "管理 IP 未变化（" + cidr + "）"})
		return 0
	}
	norm, err := networkcfg.ApplyManagementCIDR(s, cidr, p)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	newIP := mgmtIPOf(cidr)
	extras := norm.ExtraAddresses

	pendingID := newID()
	backupDir := filepath.Join(backupRoot, "net-"+pendingID)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return writeErr("backup_failed", err.Error())
	}
	backupFile := func(name, path string) {
		if raw, rerr := os.ReadFile(path); rerr == nil {
			_ = os.WriteFile(filepath.Join(backupDir, name), raw, 0o600)
		}
	}
	backupFile("network.json", settingsFile)
	backupFile("10-mgmt-label.conf", mgmtLabelPath(p))
	backupFile("relayd.env", relaydEnvFile)
	backupFile("dhcp.env", dhcpEnvFile)
	backupFile("setup-dnsmasq.conf", dnsmasqConfFile)

	written, err := writeAllNetworkFiles(p, norm)
	if err != nil {
		restoreBackup("mgmt", backupDir, p)
		return writeErr("write_failed", err.Error())
	}

	armedAt := time.Now()
	if err := armRollbackTimer(pendingID, mgmtRollbackSecs); err != nil {
		restoreBackup("mgmt", backupDir, p)
		return writeErr("rollback_timer_failed", err.Error())
	}
	_, _ = runCmd("networkctl", "reload")
	_ = alignBridgeMAC(p)
	if p.UsesRelayd() && netplanWiFiConfiguredFor(p) {
		_, _ = runCmd("systemctl", "restart", "relayd.service")
	}
	syncDHCPService(p, written)

	valid := false
	lastErr := "timeout"
	for i := 0; i < 24; i++ {
		if err := validateMgmtApplied(cidr, curCIDR, newIP, extras, p); err == nil {
			valid = true
			break
		} else {
			lastErr = err.Error()
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !valid {
		restoreBackup("mgmt", backupDir, p)
		stopTimer(pendingID)
		return writeErr("validation_failed", "管理 IP 校验失败，已回滚: "+lastErr)
	}
	expiresAt := armedAt.Add(mgmtRollbackSecs * time.Second)
	writePending(pendingID, "mgmt", backupDir, expiresAt, cidr)
	writeOK(map[string]any{
		"pending_id": pendingID,
		"expires_at": expiresAt.Format(time.RFC3339),
		"target":     cidr,
		"message":    "管理 IP 已应用，待确认",
	})
	return 0
}

// validateMgmtApplied 校验管理 IP 切换后的运行态（按设备 profile 动态检查）。
func validateMgmtApplied(newCIDR, oldCIDR, newIP string, extras []string, p *deviceprofile.Profile) error {
	mgmtIface := p.ManagementInterfaceName()
	out, err := runCmd("ip", "-4", "addr", "show", "dev", mgmtIface)
	if err != nil {
		return fmt.Errorf("读取 %s 地址失败: %v", mgmtIface, err)
	}
	if !strings.Contains(out, "inet "+newCIDR+" ") && !strings.Contains(out, "inet "+newCIDR+"\n") {
		return fmt.Errorf("%s 未出现新管理地址 %s", mgmtIface, newCIDR)
	}
	if newCIDR != oldCIDR && strings.Contains(out, "inet "+oldCIDR+" ") {
		return fmt.Errorf("旧管理地址 %s 仍存在", oldCIDR)
	}
	for _, ex := range extras {
		exIP := mgmtIPOf(ex)
		if exIP == "" {
			continue
		}
		if !strings.Contains(out, "inet "+exIP+"/") {
			return fmt.Errorf("原有额外地址 %s 丢失", ex)
		}
	}
	// 尚未配置 WiFi 时 relayd 由 ExecCondition 跳过，不应要求其 active/规则生效。
	if !p.UsesRelayd() || !netplanWiFiConfiguredFor(p) {
		return nil
	}
	if act, err := runCmd("systemctl", "is-active", "relayd.service"); err != nil || strings.TrimSpace(act) != "active" {
		return fmt.Errorf("relayd 未处于 active")
	}
	if pidOut, err := runCmd("systemctl", "show", "relayd.service", "-p", "MainPID", "--value"); err == nil {
		pid := strings.TrimSpace(pidOut)
		if pid != "" && pid != "0" {
			if raw, err := os.ReadFile("/proc/" + pid + "/cmdline"); err == nil {
				cmdline := strings.ReplaceAll(string(raw), "\x00", " ")
				if !strings.Contains(cmdline, "-L "+newIP) {
					return fmt.Errorf("relayd 启动参数未使用新管理 IP（-L %s）", newIP)
				}
			}
		}
	}
	rules, err := runCmd("ip", "rule", "show")
	if err != nil {
		return fmt.Errorf("读取策略路由失败: %v", err)
	}
	for _, table := range []int{p.Network.Routing.Tables.Main, p.Network.Routing.Tables.LAN} {
		if table > 0 && !strings.Contains(rules, strconv.Itoa(table)) {
			return fmt.Errorf("relayd 策略规则 %d 缺失", table)
		}
	}
	mainTable := p.Network.Routing.Tables.Main
	rt, err := runCmd("ip", "route", "show", "table", strconv.Itoa(mainTable))
	if err != nil || !strings.Contains(rt, "src "+newIP) {
		return fmt.Errorf("table %d 路由未使用新管理 IP（src %s）", mainTable, newIP)
	}
	return nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func cmdNetConfirm(args []string) int {
	id, code, ok := requireString(args, "id")
	if !ok {
		return code
	}
	pending := readPending()
	if pending == nil || pending.ID != id {
		return writeErr("no_pending", "没有匹配的待确认变更")
	}
	stopTimer(pending.ID)
	_ = os.Remove(pendingFile)
	pruneBackups(3)
	writeOK(map[string]any{"ok": true})
	return 0
}

func cmdNetRollback(args []string) int {
	id, _ := flagString(args, "id")
	pending := readPending()
	if pending == nil || (id != "" && pending.ID != id) {
		writeOK(map[string]any{"ok": true, "skipped": true})
		return 0
	}
	restoreBackup(pending.Action, pending.Backup, activeProfile())
	stopTimer(pending.ID)
	_ = os.Remove(pendingFile)
	writeOK(map[string]any{"ok": true})
	return 0
}

// --- 代理核心 ---

func cmdProxyStart(args []string) int {
	core, code, ok := requireString(args, "core")
	if !ok {
		return code
	}
	configPath, code, ok := requireString(args, "config")
	if !ok {
		return code
	}
	if !allowedProxyConfig(configPath) {
		return writeErr("invalid_argument", "配置路径不在允许目录内")
	}
	if core != "sing-box" && core != "xray" {
		return writeErr("invalid_argument", "core 非法")
	}
	cfg, err := os.ReadFile(configPath)
	if err != nil {
		return writeErr("invalid_argument", "配置文件不存在: "+err.Error())
	}
	if !json.Valid(cfg) {
		return writeErr("invalid_argument", "配置文件不是合法 JSON")
	}
	corePath, err := exec.LookPath(core)
	if err != nil {
		return writeErr("core_not_installed", "未找到核心 "+core)
	}
	_ = os.MkdirAll("/etc/firerouter/panel/proxy", 0o755)
	_ = os.WriteFile("/etc/firerouter/panel/proxy/config.json", cfg, 0o644)
	unit := renderProxyUnit(core, corePath)
	_ = os.WriteFile("/etc/systemd/system/firerouter-proxy.service", []byte(unit), 0o644)
	_, _ = runCmd("systemctl", "daemon-reload")
	_, _ = runCmd("systemctl", "enable", "firerouter-proxy.service")
	_, _ = runCmd("systemctl", "restart", "firerouter-proxy.service")

	active := false
	for i := 0; i < 6; i++ {
		time.Sleep(500 * time.Millisecond)
		if out, err := runCmd("systemctl", "is-active", "firerouter-proxy.service"); err == nil &&
			strings.TrimSpace(out) == "active" {
			active = true
			break
		}
	}
	if !active {
		writeProxyRuntime(false, core, corePath, 0)
		return writeErr("proxy_start_failed", "代理服务未处于 active")
	}
	pid := readMainPID()
	writeProxyRuntime(true, core, corePath, pid)
	writeOK(map[string]any{"status": map[string]any{
		"running": true, "core": core, "core_path": corePath, "pid": pid,
	}})
	return 0
}

func cmdProxyStop() int {
	_, _ = runCmd("systemctl", "stop", "firerouter-proxy.service")
	writeProxyRuntime(false, "", "", 0)
	writeOK(map[string]any{"status": map[string]any{"running": false}})
	return 0
}

func cmdProxyStatus() int {
	st := map[string]any{"running": false}
	if raw, err := os.ReadFile(runtimeProxy); err == nil {
		_ = json.Unmarshal(raw, &st)
	}
	active := false
	if out, err := runCmd("systemctl", "is-active", "firerouter-proxy.service"); err == nil {
		active = strings.TrimSpace(out) == "active"
	}
	st["running"] = active
	writeOK(map[string]any{"status": st})
	return 0
}

func cmdAudioStatus() int {
	cards, _ := runCmd("aplay", "-l")
	writeOK(map[string]any{"audio": map[string]any{"aplay": cards}})
	return 0
}

// --- 内部辅助 ---

func allowedProxyConfig(p string) bool {
	abs, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	if strings.HasPrefix(abs, filepath.Join(runtimeDir, "proxy", "runtime")+string(os.PathSeparator)) {
		return true
	}
	return strings.HasPrefix(abs, "/tmp/firerouter-panel-")
}

func renderProxyUnit(core, corePath string) string {
	execStart := corePath + " run -c /etc/firerouter/panel/proxy/config.json"
	if core == "xray" {
		execStart = corePath + " run -config /etc/firerouter/panel/proxy/config.json"
	}
	return "[Unit]\nDescription=FireRouter panel proxy\nAfter=network.target\n\n" +
		"[Service]\nExecStart=" + execStart + "\nRestart=on-failure\n\n" +
		"[Install]\nWantedBy=multi-user.target\n"
}

func armRollbackTimer(id string, secs int) error {
	unit := "firerouter-netrollback-" + id
	// AccuracySec=1s: systemd timers default to up to 1 minute of slack, which
	// would let rollback fire well after the UI countdown expires.
	_, err := runCmd("systemd-run", "--unit", unit, "--on-active="+fmt.Sprint(secs)+"s",
		"--timer-property=AccuracySec=1s",
		"/usr/local/libexec/firerouter-panel-helper", "net-rollback", "--id", id)
	return err
}

func stopTimer(id string) {
	_, _ = runCmd("systemctl", "stop", "firerouter-netrollback-"+id+".timer")
	_, _ = runCmd("systemctl", "disable", "firerouter-netrollback-"+id+".timer")
}

func checkMgmt(p *deviceprofile.Profile) (addrOK, rulesOK, relaydOK bool) {
	cidr, err := readMgmtCIDR()
	if err != nil || cidr == "" {
		return
	}
	mgmtIface := p.ManagementInterfaceName()
	out, err := runCmd("ip", "-4", "addr", "show", "dev", mgmtIface)
	if err == nil && strings.Contains(out, "inet "+cidr+" ") {
		addrOK = true
	}
	if !p.UsesRelayd() || !netplanWiFiConfiguredFor(p) {
		return addrOK, true, true
	}
	rules, err := runCmd("ip", "rule", "show")
	if err == nil {
		rulesOK = true
		for _, table := range []int{p.Network.Routing.Tables.Main, p.Network.Routing.Tables.LAN} {
			if table > 0 && !strings.Contains(rules, strconv.Itoa(table)) {
				rulesOK = false
				break
			}
		}
	}
	if out, err := runCmd("systemctl", "is-active", "relayd.service"); err == nil {
		relaydOK = strings.TrimSpace(out) == "active"
	}
	return
}

func validateExtras(cidrs []string, p *deviceprofile.Profile) bool {
	curMgmtIP := mgmtIPOf(loadNetworkSettings(p).ManagementCIDR)
	addrOK, rulesOK, relaydOK := checkMgmt(p)
	if !addrOK || !rulesOK || !relaydOK {
		return false
	}
	mgmtIface := p.ManagementInterfaceName()
	out, err := runCmd("ip", "-4", "addr", "show", mgmtIface)
	if err != nil {
		return false
	}
	if len(cidrs) == 0 {
		// 清空后额外地址应消失，只保留管理地址
		for _, line := range strings.Split(out, "\n") {
			if !strings.Contains(line, "inet ") {
				continue
			}
			ip := strings.Split(strings.Fields(line)[1], "/")[0]
			if ip != curMgmtIP {
				return false
			}
		}
		return true
	}
	for _, c := range cidrs {
		ip := mgmtIPOf(c)
		if !strings.Contains(out, "inet "+ip+"/") {
			return false
		}
	}
	return true
}

func backupNetplan(backupDir string) {
	entries, err := os.ReadDir(netplanDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		data, _ := os.ReadFile(filepath.Join(netplanDir, e.Name()))
		_ = os.WriteFile(filepath.Join(backupDir, e.Name()), data, 0o600)
	}
}

func restoreBackup(action, backupDir string, p *deviceprofile.Profile) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return
	}
	restoreFile := func(name, target string, mode os.FileMode) bool {
		for _, e := range entries {
			if e.Name() != name {
				continue
			}
			data, rerr := os.ReadFile(filepath.Join(backupDir, e.Name()))
			if rerr != nil {
				return false
			}
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			if werr := writeAtomic(target, data, mode); werr != nil {
				_ = os.WriteFile(target, data, mode)
			}
			return true
		}
		return false
	}

	switch action {
	case "wifi", "mode":
		// 回滚 netplan/统一设置/派生配置并按恢复后的模式重启 AP 或 relayd。
		restoreNetworkFilesAndServices(backupDir, p)
		return
	case "extra":
		if !restoreFile("network.json", settingsFile, 0o644) {
			_ = os.Remove(settingsFile)
		}
		if !restoreFile("20-panel-extra.conf", extraConfPath(p), 0o600) {
			_ = os.Remove(extraConfPath(p))
		}
		_, _ = runCmd("networkctl", "reload")
		_ = alignBridgeMAC(p)
		if p.UsesRelayd() && netplanWiFiConfiguredFor(p) {
			_, _ = runCmd("systemctl", "restart", "relayd.service")
		}
		return
	case "mgmt":
		restoredSettings := restoreFile("network.json", settingsFile, 0o644)
		if !restoredSettings {
			_ = os.Remove(settingsFile)
		}
		restoreFile("10-mgmt-label.conf", mgmtLabelPath(p), 0o644)
		restoreFile("relayd.env", relaydEnvFile, 0o644)
		dhcpRestored := restoreFile("dhcp.env", dhcpEnvFile, 0o644)
		dnsmasqRestored := restoreFile("setup-dnsmasq.conf", dnsmasqConfFile, 0o644)
		s := loadNetworkSettings(p)
		oldCIDR := s.ManagementCIDR
		if !dhcpRestored || !dnsmasqRestored {
			_ = os.MkdirAll(filepath.Dir(dhcpEnvFile), 0o755)
			_ = os.MkdirAll(filepath.Dir(dnsmasqConfFile), 0o755)
			_ = writeAtomic(dhcpEnvFile, []byte(networkcfg.RenderDHCPEnv(p, s)), 0o644)
			_ = writeAtomic(dnsmasqConfFile, []byte(networkcfg.RenderDNSMasq(p, s)), 0o644)
		}
		_, _ = runCmd("networkctl", "reload")
		_ = alignBridgeMAC(p)
		relaydActiveExpected := p.UsesRelayd() && netplanWiFiConfiguredFor(p)
		if relaydActiveExpected {
			_, _ = runCmd("systemctl", "restart", "relayd.service")
		}
		syncDHCPService(p, s)
		if oldCIDR != "" {
			// 等待旧管理地址恢复与（WiFi 已配置时）relayd active（最长 10s），即使超时也保留已恢复的配置文件。
			for i := 0; i < 20; i++ {
				time.Sleep(500 * time.Millisecond)
				out, ierr := runCmd("ip", "-4", "addr", "show", "dev", p.ManagementInterfaceName())
				ok := ierr == nil && strings.Contains(out, "inet "+oldCIDR+" ")
				if ok && relaydActiveExpected {
					act, _ := runCmd("systemctl", "is-active", "relayd.service")
					ok = strings.TrimSpace(act) == "active"
				}
				if ok {
					break
				}
			}
		}
		return
	}
	if p.UsesRelayd() && netplanWiFiConfiguredFor(p) {
		_, _ = runCmd("systemctl", "restart", "relayd.service")
	}
}

func pruneBackups(keep int) {
	entries, err := os.ReadDir(backupRoot)
	if err != nil {
		return
	}
	type dir struct {
		name string
		mod  time.Time
	}
	var dirs []dir
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "net-") {
			info, _ := e.Info()
			dirs = append(dirs, dir{e.Name(), info.ModTime()})
		}
	}
	for i := 0; i < len(dirs); i++ {
		for j := i + 1; j < len(dirs); j++ {
			if dirs[j].mod.After(dirs[i].mod) {
				dirs[i], dirs[j] = dirs[j], dirs[i]
			}
		}
	}
	for i := keep; i < len(dirs); i++ {
		_ = os.RemoveAll(filepath.Join(backupRoot, dirs[i].name))
	}
}

func writePending(id, action, backup string, expiresAt time.Time, target string) {
	p := map[string]any{"id": id, "action": action, "backup": backup,
		"expires_at": expiresAt.Format(time.RFC3339)}
	if target != "" {
		p["target"] = target
	}
	raw, _ := json.Marshal(p)
	_ = writeAtomic(pendingFile, raw, 0o644)
}

func readPending() *PendingFile {
	raw, err := os.ReadFile(pendingFile)
	if err != nil {
		return nil
	}
	var p PendingFile
	if json.Unmarshal(raw, &p) != nil || p.ID == "" {
		return nil
	}
	return &p
}

// PendingFile pending 状态文件结构。
type PendingFile struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	Backup    string `json:"backup"`
	ExpiresAt string `json:"expires_at"`
	Target    string `json:"target,omitempty"`
}

func readMainPID() int {
	out, err := runCmd("systemctl", "show", "firerouter-proxy.service", "-p", "MainPID", "--value")
	if err != nil {
		return 0
	}
	var pid int
	fmt.Sscanf(strings.TrimSpace(out), "%d", &pid)
	return pid
}

func writeProxyRuntime(running bool, core, corePath string, pid int) {
	st := map[string]any{"running": running, "core": core, "core_path": corePath, "pid": pid}
	raw, _ := json.Marshal(st)
	_ = os.WriteFile(runtimeProxy, raw, 0o644)
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}
