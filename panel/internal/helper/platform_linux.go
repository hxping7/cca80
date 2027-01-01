//go:build linux

package helper

import (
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
	settingsFile    = "/etc/firerouter/panel/network.json"
	dhcpEnvFile     = "/etc/firerouter/dhcp.env"
	dnsmasqConfFile = "/etc/firerouter/setup-dnsmasq.conf"
	setupDoneFile   = "/var/lib/firerouter/panel/setup-done"
)

func activeProfile() *deviceprofile.Profile {
	return deviceprofile.Resolve()
}

func netplanPath(p *deviceprofile.Profile) string {
	return filepath.Join(netplanDir, p.Network.NetplanFile)
}

func bridgeDropinDir(p *deviceprofile.Profile) string {
	iface := p.BridgeInterfaceName()
	if iface == "" {
		iface = p.ManagementInterfaceName()
	}
	return filepath.Join("/etc/systemd/network", "10-netplan-"+iface+".network.d")
}

func mgmtLabelPath(p *deviceprofile.Profile) string {
	return filepath.Join(bridgeDropinDir(p), "10-mgmt-label.conf")
}

func extraConfPath(p *deviceprofile.Profile) string {
	return filepath.Join(bridgeDropinDir(p), "20-panel-extra.conf")
}

func parseEnvFile(path string) map[string]string {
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
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		v = strings.ReplaceAll(v, `'\''`, `'`)
		out[k] = v
	}
	return out
}

func envBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func splitCSV(v string) []string {
	var out []string
	for _, item := range strings.Split(v, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

// legacySettings 用于从旧镜像的分散配置文件迁移出统一网络设置。
func legacySettings(p *deviceprofile.Profile) networkcfg.Settings {
	s := networkcfg.Defaults(p)
	defaultCIDR := s.ManagementCIDR

	var dhcpFromEnv *networkcfg.DHCPServer
	if env := parseEnvFile(dhcpEnvFile); len(env) > 0 {
		d := s.DHCPServer
		if v, ok := env["DHCP_ENABLED"]; ok {
			d.Enabled = envBool(v)
		}
		if v, ok := env["DHCP_AUTO"]; ok {
			d.Auto = envBool(v)
		}
		if v := strings.TrimSpace(env["DHCP_START"]); v != "" {
			d.Start = v
		}
		if v := strings.TrimSpace(env["DHCP_END"]); v != "" {
			d.End = v
		}
		if v := strings.TrimSpace(env["DHCP_GATEWAY"]); v != "" {
			d.Gateway = v
		}
		if v, ok := env["DHCP_DNS"]; ok {
			d.DNS = splitCSV(v)
		}
		dhcpFromEnv = &d
	}

	legacyCIDR := ""
	if env := parseEnvFile(relaydEnvFile); env["MGMT_CIDR"] != "" {
		if c, err := networkcfg.ValidateMgmtCIDR(env["MGMT_CIDR"]); err == nil {
			legacyCIDR = c
		}
	}
	if legacyCIDR == "" {
		if raw, err := os.ReadFile(mgmtLabelPath(p)); err == nil {
			if c, err := parseMgmtLabel(string(raw)); err == nil {
				legacyCIDR = c
			}
		}
	}
	if legacyCIDR != "" && legacyCIDR != defaultCIDR {
		if adjusted, err := networkcfg.ApplyManagementCIDR(s, legacyCIDR, p); err == nil {
			s = adjusted
		} else if s.ManagementCIDR == defaultCIDR {
			s.ManagementCIDR = legacyCIDR
		}
	}

	if dhcpFromEnv != nil {
		if err := networkcfg.ValidateDHCPServer(*dhcpFromEnv, s.ManagementCIDR); err == nil {
			s.DHCPServer = *dhcpFromEnv
		} else if dhcpFromEnv.Start != "" || dhcpFromEnv.End != "" || dhcpFromEnv.Enabled || dhcpFromEnv.Auto {
			// 旧 DHCP env 与新管理网段不一致时保留新推导出的地址池，仅沿用开关偏好。
			s.DHCPServer.Enabled = dhcpFromEnv.Enabled
			s.DHCPServer.Auto = dhcpFromEnv.Auto
		}
	}

	// 迁移额外地址 drop-in。
	if raw, err := os.ReadFile(extraConfPath(p)); err == nil {
		var extras []string
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "Address=") {
				c := strings.TrimSpace(strings.TrimPrefix(line, "Address="))
				if norm, err := networkcfg.ValidateSingleExtraCIDR(c); err == nil {
					extras = append(extras, norm)
				}
			}
		}
		if normalized, err := networkcfg.ValidateExtraCIDRs(extras); err == nil {
			s.ExtraAddresses = normalized
		}
	}

	if normalized, err := networkcfg.ValidateSettings(s, p); err == nil {
		return normalized
	}
	return networkcfg.Defaults(p)
}

func loadNetworkSettings(p *deviceprofile.Profile) networkcfg.Settings {
	if s, err := networkcfg.Load(settingsFile); err == nil {
		if normalized, verr := networkcfg.ValidateSettings(s, p); verr == nil {
			return normalized
		}
	}
	return legacySettings(p)
}

// writeAllNetworkFiles 把统一设置渲染到所有系统配置文件。
func writeAllNetworkFiles(p *deviceprofile.Profile, s networkcfg.Settings) (networkcfg.Settings, error) {
	norm, err := networkcfg.ValidateSettings(s, p)
	if err != nil {
		return networkcfg.Settings{}, err
	}
	if err := os.MkdirAll(filepath.Dir(settingsFile), 0o755); err != nil {
		return networkcfg.Settings{}, err
	}
	if err := os.MkdirAll(filepath.Dir(dhcpEnvFile), 0o755); err != nil {
		return networkcfg.Settings{}, err
	}
	if err := os.MkdirAll(filepath.Dir(dnsmasqConfFile), 0o755); err != nil {
		return networkcfg.Settings{}, err
	}
	if err := os.MkdirAll(filepath.Dir(relaydEnvFile), 0o755); err != nil {
		return networkcfg.Settings{}, err
	}
	if err := os.MkdirAll(bridgeDropinDir(p), 0o755); err != nil {
		return networkcfg.Settings{}, err
	}
	if err := writeAtomic(relaydEnvFile, []byte(networkcfg.RenderRelaydEnv(p, norm)), 0o644); err != nil {
		return networkcfg.Settings{}, err
	}
	if err := writeAtomic(dhcpEnvFile, []byte(networkcfg.RenderDHCPEnv(p, norm)), 0o644); err != nil {
		return networkcfg.Settings{}, err
	}
	if err := writeAtomic(dnsmasqConfFile, []byte(networkcfg.RenderDNSMasq(p, norm)), 0o644); err != nil {
		return networkcfg.Settings{}, err
	}
	if err := writeAtomic(mgmtLabelPath(p), []byte(networkcfg.RenderMgmtDropin(p, norm)), 0o644); err != nil {
		return networkcfg.Settings{}, err
	}
	if len(norm.ExtraAddresses) == 0 {
		_ = os.Remove(extraConfPath(p))
	} else if err := writeAtomic(extraConfPath(p), []byte(networkcfg.RenderExtraDropin(norm)), 0o600); err != nil {
		return networkcfg.Settings{}, err
	}
	if norm.NetworkMode() == networkcfg.ModeWiredAP {
		if err := os.MkdirAll(filepath.Dir(apConfPath), 0o755); err != nil {
			return networkcfg.Settings{}, err
		}
		if err := writeAtomic(apConfPath, []byte(networkcfg.RenderHostAPD(p, norm)), 0o600); err != nil {
			return networkcfg.Settings{}, err
		}
	}
	if err := networkcfg.Save(settingsFile, norm); err != nil {
		return networkcfg.Settings{}, fmt.Errorf("写入网络设置失败: %w", err)
	}
	return norm, nil
}

func writeNetworkSettingsOnly(s networkcfg.Settings) error {
	if _, err := networkcfg.ValidateSettings(s, activeProfile()); err != nil {
		return err
	}
	return networkcfg.Save(settingsFile, s)
}

func setupDoneExists() bool {
	_, err := os.Stat(setupDoneFile)
	return err == nil
}

func autoDHCPAllowed(p *deviceprofile.Profile, s networkcfg.Settings) bool {
	d := s.DHCPServer
	if !d.Enabled || strings.TrimSpace(d.Start) == "" || strings.TrimSpace(d.End) == "" {
		return false
	}
	if d.Auto {
		// 有线 AP 桥接模式下 eth0/AP 与上级路由器同一二层网络，自动 DHCP 会与上游冲突，始终不启用；
		// 仅用户显式常驻开启（Auto=false）时才运行。
		if s.NetworkMode() == networkcfg.ModeWiredAP {
			return false
		}
		if setupDoneExists() {
			return false
		}
		if p.RequiresWiFiSetup() && netplanWiFiConfiguredFor(p) {
			return false
		}
	}
	return true
}

func stopSetupDhcp() {
	_, _ = runCmd("systemctl", "stop", setupDhcpUnit)
}

func syncDHCPService(p *deviceprofile.Profile, s networkcfg.Settings) {
	if !autoDHCPAllowed(p, s) {
		stopSetupDhcp()
		return
	}
	// 兼容热部署到旧镜像：确保 DHCP 服务依赖的派生配置存在。
	if _, err := os.Stat(dhcpEnvFile); err != nil {
		_ = os.MkdirAll(filepath.Dir(dhcpEnvFile), 0o755)
		_ = writeAtomic(dhcpEnvFile, []byte(networkcfg.RenderDHCPEnv(p, s)), 0o644)
	}
	if _, err := os.Stat(dnsmasqConfFile); err != nil {
		_ = os.MkdirAll(filepath.Dir(dnsmasqConfFile), 0o755)
		_ = writeAtomic(dnsmasqConfFile, []byte(networkcfg.RenderDNSMasq(p, s)), 0o644)
	}
	_, _ = runCmd("systemctl", "reset-failed", setupDhcpUnit)
	_, _ = runCmd("systemctl", "restart", setupDhcpUnit)
}

func dhcpStatusMap(p *deviceprofile.Profile, s networkcfg.Settings) map[string]any {
	return map[string]any{
		"enabled":   s.DHCPServer.Enabled,
		"auto":      s.DHCPServer.Auto,
		"active":    unitActive(setupDhcpUnit),
		"interface": p.DHCPInterfaceName(),
		"start":     s.DHCPServer.Start,
		"end":       s.DHCPServer.End,
		"gateway":   s.DHCPServer.Gateway,
		"dns":       append([]string{}, s.DHCPServer.DNS...),
	}
}

// readMgmtInfo 从统一网络设置读取当前管理 IP（CIDR 与 IP）。
func readMgmtInfo() (string, string, error) {
	s := loadNetworkSettings(activeProfile())
	if strings.TrimSpace(s.ManagementCIDR) == "" {
		return "", "", fmt.Errorf("未找到管理地址设置")
	}
	return s.ManagementCIDR, mgmtIPOf(s.ManagementCIDR), nil
}

func readMgmtCIDR() (string, error) {
	cidr, _, err := readMgmtInfo()
	return cidr, err
}

// readExtraAddresses 读取当前统一设置中的额外地址列表。
func readExtraAddresses() []string {
	s := loadNetworkSettings(activeProfile())
	return append([]string{}, s.ExtraAddresses...)
}

func parseMgmtLabel(raw string) (string, error) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Address=") {
			return ValidateMgmtCIDR(strings.TrimPrefix(line, "Address="))
		}
	}
	return "", fmt.Errorf("未找到 Address=")
}

func readSysfsTrim(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// alignBridgeMAC 在 relayd 3 地址模式下把桥接口 MAC 对齐为上行接口 MAC，
// 不再依赖特定板卡的固定 MAC 常量。
func alignBridgeMAC(p *deviceprofile.Profile) error {
	if !p.BridgeMACFollowsUplink() {
		return nil
	}
	bridge := p.BridgeInterfaceName()
	uplink := p.UplinkInterfaceName()
	var upMAC, brMAC string
	for i := 0; i < 20; i++ {
		upMAC = readSysfsTrim("/sys/class/net/" + uplink + "/address")
		brMAC = readSysfsTrim("/sys/class/net/" + bridge + "/address")
		if upMAC != "" && brMAC != "" {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if upMAC == "" || brMAC == "" {
		return fmt.Errorf("无法读取 %s 或 %s 的 MAC 地址", bridge, uplink)
	}
	if strings.EqualFold(upMAC, brMAC) {
		return nil
	}
	if _, err := runCmd("ip", "link", "set", "dev", bridge, "address", upMAC); err == nil {
		return nil
	}
	// 个别内核在接口 UP 时拒绝修改桥 MAC：短暂 down/up 后重试。
	if _, err := runCmd("ip", "link", "set", "dev", bridge, "down"); err != nil {
		return err
	}
	_, setErr := runCmd("ip", "link", "set", "dev", bridge, "address", upMAC)
	_, _ = runCmd("ip", "link", "set", "dev", bridge, "up")
	if setErr != nil {
		return setErr
	}
	return nil
}

// cmdNetInit 按设备 profile 初始化统一网络设置与所有系统配置文件；已有用户设置默认保留。
func cmdNetInit(args []string) int {
	p := activeProfile()
	force, _ := flagBool(args, "force")
	mgmtArg, hasMgmt := flagString(args, "mgmt-cidr")
	if strings.TrimSpace(mgmtArg) == "" {
		mgmtArg = p.Network.Management.DefaultCIDR
	}
	mgmtNorm, err := networkcfg.ValidateMgmtCIDR(mgmtArg)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}

	var s networkcfg.Settings
	existing := false
	if _, err := os.Stat(settingsFile); err == nil && !force {
		s = loadNetworkSettings(p)
		existing = true
	} else {
		s = networkcfg.Defaults(p)
		if hasMgmt && mgmtNorm != s.ManagementCIDR {
			adjusted, aerr := networkcfg.ApplyManagementCIDR(s, mgmtNorm, p)
			if aerr != nil {
				return writeErr("invalid_argument", aerr.Error())
			}
			s = adjusted
		}
	}
	norm, err := writeAllNetworkFiles(p, s)
	if err != nil {
		if os.IsPermission(err) {
			return writeErr("permission_denied", err.Error())
		}
		return writeErr("write_failed", err.Error())
	}
	writeOK(map[string]any{
		"profile_id":         p.ID,
		"management_cidr":    norm.ManagementCIDR,
		"existing_preserved": existing,
		"network":            norm,
	})
	return 0
}

// cmdDHCPSet 显式开启/关闭管理网 DHCP 服务并更新地址池。
func cmdDHCPSet(args []string) int {
	enabled, ok := flagBool(args, "enabled")
	if !ok {
		return writeErr("missing_argument", "缺少参数 --enabled true|false")
	}
	if readPending() != nil {
		return writeErr("pending_exists", "已有待确认的网络变更，请先确认或回滚后再提交")
	}
	p := activeProfile()
	s := loadNetworkSettings(p)
	before := s

	s.DHCPServer.Enabled = enabled
	s.DHCPServer.Auto = false
	if v, ok := flagString(args, "start"); ok {
		s.DHCPServer.Start = strings.TrimSpace(v)
	}
	if v, ok := flagString(args, "end"); ok {
		s.DHCPServer.End = strings.TrimSpace(v)
	}
	s.DHCPServer.Gateway = mgmtIPOf(s.ManagementCIDR)
	if len(s.DHCPServer.DNS) == 0 {
		s.DHCPServer.DNS = append([]string{}, p.Network.FirstBootDHCP.DNS...)
	}
	if enabled && (strings.TrimSpace(s.DHCPServer.Start) == "" || strings.TrimSpace(s.DHCPServer.End) == "") {
		def := networkcfg.DefaultDHCPServerForMgmt(s.ManagementCIDR, p)
		if def.Start == "" || def.End == "" {
			return writeErr("invalid_argument", "当前管理网段无法自动生成 DHCP 地址池，请手动指定起止地址")
		}
		s.DHCPServer.Start, s.DHCPServer.End = def.Start, def.End
		if len(s.DHCPServer.DNS) == 0 {
			s.DHCPServer.DNS = def.DNS
		}
	}
	norm, err := networkcfg.ValidateSettings(s, p)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}

	// 备份可能被修改的三个文件，失败时回滚。
	backupDir, err := os.MkdirTemp("", "firerouter-dhcp-backup-")
	if err != nil {
		return writeErr("backup_failed", err.Error())
	}
	defer os.RemoveAll(backupDir)
	backup := func(name, path string) {
		if raw, rerr := os.ReadFile(path); rerr == nil {
			_ = os.WriteFile(filepath.Join(backupDir, name), raw, 0o600)
		}
	}
	backup("network.json", settingsFile)
	backup("firerouter-dhcp", dhcpEnvFile)
	backup("setup-dnsmasq.conf", dnsmasqConfFile)
	restore := func() {
		restoreOne := func(name, path string) {
			if raw, rerr := os.ReadFile(filepath.Join(backupDir, name)); rerr == nil {
				_ = os.MkdirAll(filepath.Dir(path), 0o755)
				if werr := writeAtomic(path, raw, 0o644); werr != nil {
					_ = os.WriteFile(path, raw, 0o644)
				}
			}
		}
		restoreOne("network.json", settingsFile)
		restoreOne("firerouter-dhcp", dhcpEnvFile)
		restoreOne("setup-dnsmasq.conf", dnsmasqConfFile)
	}

	if err := os.MkdirAll(filepath.Dir(dnsmasqConfFile), 0o755); err != nil {
		return writeErr("internal", err.Error())
	}
	// 先用临时文件校验 dnsmasq 语法，再写入正式配置。
	if _, lookErr := exec.LookPath("dnsmasq"); lookErr == nil {
		tmpConf, terr := os.CreateTemp("", "firerouter-dnsmasq-*.conf")
		if terr == nil {
			tmpPath := tmpConf.Name()
			_, _ = tmpConf.WriteString(networkcfg.RenderDNSMasq(p, norm))
			_ = tmpConf.Close()
			_, testErr := runCmd("dnsmasq", "--test", "--conf-file="+tmpPath)
			_ = os.Remove(tmpPath)
			if testErr != nil {
				return writeErr("dnsmasq_invalid", "dnsmasq 配置校验失败: "+testErr.Error())
			}
		}
	}
	if err := networkcfg.Save(settingsFile, norm); err != nil {
		return writeErr("write_failed", err.Error())
	}
	if err := writeAtomic(dhcpEnvFile, []byte(networkcfg.RenderDHCPEnv(p, norm)), 0o644); err != nil {
		restore()
		return writeErr("write_failed", err.Error())
	}
	if err := writeAtomic(dnsmasqConfFile, []byte(networkcfg.RenderDNSMasq(p, norm)), 0o644); err != nil {
		restore()
		return writeErr("write_failed", err.Error())
	}

	syncDHCPService(p, norm)
	time.Sleep(400 * time.Millisecond)
	if enabled {
		if out, ferr := runCmd("systemctl", "is-failed", setupDhcpUnit); ferr == nil && strings.TrimSpace(out) == "failed" {
			restore()
			syncDHCPService(p, before)
			return writeErr("dhcp_start_failed", "DHCP 服务启动失败，已回滚设置")
		}
	}
	writeOK(map[string]any{
		"dhcp_server": dhcpStatusMap(p, norm),
		"settings":    norm,
		"message":     "DHCP 设置已保存",
	})
	return 0
}

// cmdDHCPReconcile 按当前设置与初始化状态同步 DHCP 服务（例如向导完成后停掉 auto DHCP）。
func cmdDHCPReconcile() int {
	p := activeProfile()
	s := loadNetworkSettings(p)
	syncDHCPService(p, s)
	writeOK(map[string]any{"dhcp_server": dhcpStatusMap(p, s)})
	return 0
}
