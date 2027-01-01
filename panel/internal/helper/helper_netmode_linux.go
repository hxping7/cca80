//go:build linux

package helper

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"firerouter-panel/internal/deviceprofile"
	"firerouter-panel/internal/networkcfg"
)

const (
	apConfPath       = "/etc/firerouter/hostapd.conf"
	apUnit           = "firerouter-ap.service"
	modeRollbackSecs = 180
	relaydUnit       = "relayd.service"
)

// validateNetplanCandidate 在临时 root-dir 下执行 netplan generate 校验候选配置。
func validateNetplanCandidate(p *deviceprofile.Profile, candidate string) error {
	tmpRoot, err := os.MkdirTemp("", "netplan-validate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpRoot)
	tmpNetplan := filepath.Join(tmpRoot, "etc", "netplan")
	if err := os.MkdirAll(tmpNetplan, 0o700); err != nil {
		return err
	}
	if entries, err := os.ReadDir(netplanDir); err == nil {
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".yaml") && !strings.HasSuffix(e.Name(), ".yml") {
				continue
			}
			data, _ := os.ReadFile(filepath.Join(netplanDir, e.Name()))
			_ = os.WriteFile(filepath.Join(tmpNetplan, e.Name()), data, 0o600)
		}
	}
	_ = os.WriteFile(filepath.Join(tmpNetplan, p.Network.NetplanFile), []byte(candidate), 0o600)
	_, err = runCmd("netplan", "generate", "--root-dir", tmpRoot)
	return err
}

func backupFileIfExists(backupDir, name, path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_ = os.WriteFile(filepath.Join(backupDir, name), raw, 0o600)
	return true
}

// backupModeFiles 备份 netplan + 统一网络设置 + 派生的 relayd/DHCP/hostapd 配置。
func backupModeFiles(backupDir string) {
	backupNetplan(backupDir)
	backupFileIfExists(backupDir, "network.json", settingsFile)
	backupFileIfExists(backupDir, "relayd.env", relaydEnvFile)
	backupFileIfExists(backupDir, "dhcp.env", dhcpEnvFile)
	backupFileIfExists(backupDir, "setup-dnsmasq.conf", dnsmasqConfFile)
	backupFileIfExists(backupDir, "hostapd.conf", apConfPath)
}

// restoreYamlFiles 从备份目录恢复所有 netplan yaml 文件。
func restoreYamlFiles(backupDir string) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".yaml") && !strings.HasSuffix(e.Name(), ".yml") {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(backupDir, e.Name()))
		if rerr != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(netplanDir, e.Name()), data, 0o600)
	}
}

// restoreModeFiles 恢复统一设置和派生配置；返回是否需要按恢复后的设置重新渲染派生文件。
func restoreModeFiles(backupDir string) bool {
	needRegen := false
	restore := func(name, target string, mode os.FileMode) bool {
		raw, err := os.ReadFile(filepath.Join(backupDir, name))
		if err != nil {
			return false
		}
		_ = os.MkdirAll(filepath.Dir(target), 0o755)
		if werr := writeAtomic(target, raw, mode); werr != nil {
			_ = os.WriteFile(target, raw, mode)
		}
		return true
	}
	if restore("network.json", settingsFile, 0o644) {
		// restored
	} else {
		_ = os.Remove(settingsFile)
		needRegen = true
	}
	if !restore("relayd.env", relaydEnvFile, 0o644) {
		needRegen = true
	}
	if !restore("dhcp.env", dhcpEnvFile, 0o644) {
		needRegen = true
	}
	if !restore("setup-dnsmasq.conf", dnsmasqConfFile, 0o644) {
		needRegen = true
	}
	if !restore("hostapd.conf", apConfPath, 0o600) {
		_ = os.Remove(apConfPath)
	}
	return needRegen
}

// teardownAPMode 停止并禁用 AP 服务（切回 STA relayd 模式时调用）。
func teardownAPMode() {
	_, _ = runCmd("systemctl", "stop", apUnit)
	_, _ = runCmd("systemctl", "disable", apUnit)
}

// ensureAPRunning 确保 AP 服务处于启用并运行状态。
func ensureAPRunning(p *deviceprofile.Profile) {
	if p == nil || !p.SupportsWiFiAP() {
		return
	}
	_, _ = runCmd("systemctl", "daemon-reload")
	_, _ = runCmd("systemctl", "enable", apUnit)
	_, _ = runCmd("systemctl", "reset-failed", apUnit)
	_, _ = runCmd("systemctl", "restart", "--no-block", apUnit)
}

func apInterfaceInAPMode(p *deviceprofile.Profile) bool {
	iface := p.WiFiInterfaceName()
	if iface == "" {
		return false
	}
	out, err := runCmd("iw", "dev", iface, "info")
	if err != nil {
		// iw 不可用时以 systemd 状态为准
		return true
	}
	return strings.Contains(out, "type AP")
}

// waitForAP 等待 hostapd active、管理地址存在且 wlan0 进入 AP 模式。
func waitForAP(p *deviceprofile.Profile) bool {
	for i := 0; i < 40; i++ {
		if i > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		if !unitActive(apUnit) {
			if i%6 == 4 {
				_, _ = runCmd("systemctl", "reset-failed", apUnit)
				_, _ = runCmd("systemctl", "restart", "--no-block", apUnit)
			}
			continue
		}
		addrOK, _, _ := checkMgmt(p)
		if !addrOK {
			continue
		}
		if !apInterfaceInAPMode(p) {
			continue
		}
		return true
	}
	return false
}

// restoreNetworkFilesAndServices 按备份恢复 netplan/统一设置/派生配置并重启对应网络服务。
// 用于 wifi-connect（AP→STA 或普通 STA 配置）和 net-mode-set 的超时/手动回滚。
func restoreNetworkFilesAndServices(backupDir string, p *deviceprofile.Profile) {
	restoreYamlFiles(backupDir)
	needRegen := restoreModeFiles(backupDir)
	s := loadNetworkSettings(p)
	if needRegen {
		if norm, err := writeAllNetworkFiles(p, s); err == nil {
			s = norm
		}
	}
	_, _ = runCmd("netplan", "apply")
	_ = alignBridgeMAC(p)
	if s.NetworkMode() == networkcfg.ModeWiredAP {
		_, _ = runCmd("systemctl", "stop", relaydUnit)
		ensureAPRunning(p)
		syncDHCPService(p, s)
		return
	}
	teardownAPMode()
	if p.UsesRelayd() && netplanWiFiConfiguredFor(p) {
		syncDHCPService(p, s)
		_, _ = runCmd("systemctl", "reset-failed", relaydUnit)
		_, _ = runCmd("systemctl", "restart", "--no-block", relaydUnit)
		return
	}
	if p.UsesRelayd() {
		_, _ = runCmd("systemctl", "stop", relaydUnit)
	}
	syncDHCPService(p, s)
}

func decodeB64Arg(args []string, name string) ([]byte, bool) {
	raw, ok := flagString(args, name)
	if !ok {
		return nil, false
	}
	out, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, false
	}
	return out, true
}

// cmdNetModeSet 两阶段切换网络模式；当前实现“有线网口上行 + WiFi AP”模式。
// WiFi STA（relayd）模式由 wifi-connect 负责（含从 AP 切回 STA 的自动回退）。
func cmdNetModeSet(args []string) int {
	p := activeProfile()
	mode, _ := flagString(args, "mode")
	if strings.TrimSpace(mode) == "" {
		mode = networkcfg.ModeWiredAP
	}
	if mode != networkcfg.ModeWiredAP {
		return writeErr("invalid_argument", "net-mode-set 仅支持 wired_ap 模式；WiFi STA 请使用 wifi-connect")
	}
	if !p.SupportsWiFiAP() {
		return writeErr("wifi_ap_unsupported", "当前设备无线模块未声明支持 AP 模式")
	}
	if p.EthernetPortCount() < 1 {
		return writeErr("wired_port_missing", "当前设备没有可用有线网口，无法使用有线 AP 模式")
	}
	if _, err := exec.LookPath("hostapd"); err != nil {
		return writeErr("ap_unsupported", "系统未安装 hostapd，无法启用 AP 模式")
	}
	if pending := readPending(); pending != nil {
		return writeErr("pending_exists", "已有待确认的网络变更，请先确认或回滚后再提交")
	}
	ssidRaw, ok := decodeB64Arg(args, "ssid-b64")
	if !ok {
		return writeErr("invalid_argument", "ssid-b64 缺失或 base64 非法")
	}
	pwRaw, ok := decodeB64Arg(args, "password-b64")
	if !ok {
		return writeErr("invalid_argument", "password-b64 缺失或 base64 非法")
	}
	hidden, _ := flagBool(args, "hidden")
	channel := 0
	if v, ok := flagString(args, "channel"); ok {
		if _, err := fmt.Sscanf(v, "%d", &channel); err != nil {
			return writeErr("invalid_argument", "channel 非法")
		}
	}

	s := loadNetworkSettings(p)
	caps := p.WiFiCapabilities()
	s.Mode = networkcfg.ModeWiredAP
	s.WiFiAP = networkcfg.WiFiAP{
		SSID:        string(ssidRaw),
		Password:    string(pwRaw),
		Hidden:      hidden,
		Channel:     channel,
		CountryCode: s.WiFiAP.CountryCode,
	}
	if s.WiFiAP.CountryCode == "" {
		s.WiFiAP.CountryCode = caps.APCountryCode
	}
	norm, err := networkcfg.ValidateSettings(s, p)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}

	targetNetplan := netplanPath(p)
	original, err := os.ReadFile(targetNetplan)
	if err != nil {
		return writeErr("netplan_read_failed", "读取现有 netplan 失败: "+err.Error())
	}
	candidate, err := RenderNetplanAP(string(original), p.BridgeInterfaceName())
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	if err := validateNetplanCandidate(p, candidate); err != nil {
		return writeErr("netplan_invalid", "AP 模式候选 netplan 校验失败: "+err.Error())
	}

	pendingID := newID()
	backupDir := filepath.Join(backupRoot, "net-"+pendingID)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return writeErr("backup_failed", err.Error())
	}
	backupModeFiles(backupDir)

	rollback := func() {
		stopTimer(pendingID)
		restoreNetworkFilesAndServices(backupDir, p)
	}
	if err := os.MkdirAll(filepath.Dir(apConfPath), 0o755); err != nil {
		rollback()
		return writeErr("internal", err.Error())
	}
	if err := writeAtomic(apConfPath, []byte(networkcfg.RenderHostAPD(p, norm)), 0o600); err != nil {
		rollback()
		return writeErr("write_failed", err.Error())
	}
	if _, err := writeAllNetworkFiles(p, norm); err != nil {
		rollback()
		return writeErr("write_failed", err.Error())
	}
	if err := writeAtomic(targetNetplan, []byte(candidate), 0o600); err != nil {
		rollback()
		return writeErr("write_failed", err.Error())
	}
	armedAt := time.Now()
	if err := armRollbackTimer(pendingID, modeRollbackSecs); err != nil {
		rollback()
		return writeErr("rollback_timer_failed", err.Error())
	}

	explicitDHCP := norm.DHCPServer.Enabled && !norm.DHCPServer.Auto
	if !explicitDHCP {
		stopSetupDhcp()
	}
	_, _ = runCmd("systemctl", "stop", relaydUnit)
	if _, err := runCmd("netplan", "apply"); err != nil {
		rollback()
		return writeErr("netplan_apply_failed", err.Error())
	}
	if err := alignBridgeMAC(p); err != nil {
		rollback()
		return writeErr("bridge_mac_failed", "桥 MAC 对齐失败: "+err.Error())
	}
	ensureAPRunning(p)
	if !waitForAP(p) {
		rollback()
		return writeErr("validation_failed", "AP 模式校验失败，已回滚")
	}
	expiresAt := armedAt.Add(modeRollbackSecs * time.Second)
	target := "AP：" + norm.WiFiAP.SSID
	writePending(pendingID, "mode", backupDir, expiresAt, target)
	writeOK(map[string]any{
		"pending_id": pendingID,
		"expires_at": expiresAt.Format(time.RFC3339),
		"target":     target,
		"mode":       norm.Mode,
		"ap_ssid":    norm.WiFiAP.SSID,
		"ap_channel": norm.WiFiAP.Channel,
	})
	return 0
}
