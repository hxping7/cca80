//go:build linux

package helper

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	sshMainConfigPath = "/etc/ssh/sshd_config"
	sshServiceUnit    = "ssh.service"
	sshBackupSubdir   = "ssh"
)

type sshEffectiveConfig struct {
	Port            int
	PermitRootLogin string
	PasswordAuth    bool
	PubkeyAuth      bool
}

func findSSHDBinary() string {
	for _, p := range []string{"/usr/sbin/sshd", "/usr/bin/sshd"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("sshd"); err == nil {
		return p
	}
	return ""
}

func runSSHCmd(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	s := string(out)
	if err != nil {
		msg := strings.TrimSpace(s)
		if msg == "" {
			msg = err.Error()
		}
		return s, fmt.Errorf("%v: %s", err, msg)
	}
	return s, nil
}

func shortSSHError(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(strings.ReplaceAll(err.Error(), "\n", " ")), " ")
	runes := []rune(s)
	if len(runes) > 300 {
		s = string(runes[:300]) + "…"
	}
	return s
}

func sshServiceActive() bool {
	out, _ := runSSHCmd(5*time.Second, "systemctl", "is-active", sshServiceUnit)
	s := strings.TrimSpace(out)
	return s == "active" || s == "reloading"
}

func sshServiceEnabled() bool {
	out, _ := runSSHCmd(5*time.Second, "systemctl", "is-enabled", sshServiceUnit)
	s := strings.TrimSpace(out)
	return s == "enabled" || s == "enabled-runtime"
}

// sshHasManagedInclude 确认主配置在全局选项前 Include 了 sshd_config.d，
// 否则 drop-in 中的端口/认证选项可能被主配置前面的显式值覆盖。
func sshHasManagedInclude() bool {
	data, err := os.ReadFile(sshMainConfigPath)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		fields := strings.Fields(t)
		if len(fields) == 0 {
			continue
		}
		k := strings.ToLower(fields[0])
		if k == "include" && len(fields) > 1 && strings.Contains(strings.Join(fields[1:], " "), "sshd_config.d") {
			return true
		}
		if k == "match" {
			return false
		}
		switch k {
		case "port", "permitrootlogin", "passwordauthentication", "pubkeyauthentication", "kbdinteractiveauthentication":
			return false
		}
	}
	return false
}

func applySSHConfigFile(path string, vals map[string]string, depth int) {
	if depth > 4 {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		fields := strings.Fields(t)
		if len(fields) == 0 {
			continue
		}
		k := strings.ToLower(fields[0])
		if k == "match" {
			// 只解析全局段；面板写入的选项均在全局段。
			return
		}
		if k == "include" {
			pattern := strings.TrimSpace(t[len(fields[0]):])
			if pattern == "" {
				continue
			}
			if !filepath.IsAbs(pattern) {
				pattern = filepath.Join(filepath.Dir(path), pattern)
			}
			matches, _ := filepath.Glob(pattern)
			sort.Strings(matches)
			for _, m := range matches {
				// 防止 Include 指向 /etc/ssh 外部目录。
				clean := filepath.Clean(m)
				if !strings.HasPrefix(clean, "/etc/ssh/") {
					continue
				}
				applySSHConfigFile(clean, vals, depth+1)
			}
			continue
		}
		if _, exists := vals[k]; exists {
			continue
		}
		if len(fields) >= 2 {
			switch k {
			case "port", "permitrootlogin", "passwordauthentication", "pubkeyauthentication":
				vals[k] = strings.Join(fields[1:], " ")
			}
		}
	}
}

func parseSSHConfigValues(vals map[string]string) sshEffectiveConfig {
	cfg := sshEffectiveConfig{
		Port:            22,
		PermitRootLogin: "prohibit-password",
		PasswordAuth:    true,
		PubkeyAuth:      true,
	}
	if p, err := strconv.Atoi(strings.TrimSpace(vals["port"])); err == nil && p >= 1 && p <= 65535 {
		cfg.Port = p
	}
	if pr, err := NormalizePermitRootLogin(vals["permitrootlogin"]); err == nil {
		cfg.PermitRootLogin = pr
	}
	if v, ok := vals["passwordauthentication"]; ok {
		cfg.PasswordAuth = strings.EqualFold(strings.TrimSpace(v), "yes")
	}
	if v, ok := vals["pubkeyauthentication"]; ok {
		cfg.PubkeyAuth = strings.EqualFold(strings.TrimSpace(v), "yes")
	}
	return cfg
}

func readEffectiveSSHConfig(sshd string) (sshEffectiveConfig, error) {
	vals := map[string]string{}
	var dumpErr error
	if sshd != "" {
		if out, err := runSSHCmd(15*time.Second, sshd, "-T"); err == nil {
			vals = ParseSSHDConfigOutput(out)
			return parseSSHConfigValues(vals), nil
		} else {
			dumpErr = err
		}
	}
	// 回退：按 OpenSSH “首次出现优先”语义解析主配置及 Include 的 drop-in；
	// 用于 chroot/首次启动前 /run/sshd 尚未创建导致 sshd -T 失败的场景。
	applySSHConfigFile(sshMainConfigPath, vals, 0)
	if len(vals) == 0 {
		if dumpErr != nil {
			return sshEffectiveConfig{}, dumpErr
		}
		return sshEffectiveConfig{}, fmt.Errorf("无法读取 %s", sshMainConfigPath)
	}
	return parseSSHConfigValues(vals), nil
}

func sshRootPasswordSet() bool {
	data, err := os.ReadFile("/etc/shadow")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "root:") {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 2 {
			return false
		}
		h := fields[1]
		if h == "" || strings.HasPrefix(h, "!") || h == "*" || h == "x" {
			return false
		}
		return true
	}
	return false
}

func collectSSHHostFingerprints() []SSHHostFingerprint {
	out := []SSHHostFingerprint{}
	files, _ := filepath.Glob("/etc/ssh/ssh_host_*_key.pub")
	sort.Strings(files)
	seen := map[string]bool{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			k, err := ParseAuthorizedKeyLine(t)
			if err != nil {
				break
			}
			if seen[k.Fingerprint] {
				break
			}
			seen[k.Fingerprint] = true
			out = append(out, SSHHostFingerprint{
				Type:        friendlySSHKeyType(k.Type),
				Fingerprint: k.Fingerprint,
				Comment:     k.Comment,
			})
			break
		}
	}
	return out
}

func collectSSHStatus() *SSHStatus {
	st := &SSHStatus{
		Service:          sshServiceUnit,
		ConfigFile:       SSHManagedConfigPath,
		AuthorizedKeys:   []SSHAuthorizedKey{},
		HostFingerprints: []SSHHostFingerprint{},
	}
	sshd := findSSHDBinary()
	if sshd == "" {
		st.Supported = false
		st.Error = "未安装 openssh-server（未找到 sshd）"
		return st
	}
	st.Supported = true
	st.Active = sshServiceActive()
	st.Enabled = sshServiceEnabled()
	if _, err := os.Stat(SSHManagedConfigPath); err == nil {
		st.Managed = true
	}
	cfg, err := readEffectiveSSHConfig(sshd)
	if err != nil {
		st.Error = "读取 SSH 配置失败: " + shortSSHError(err)
		st.Port = 22
		st.PermitRootLogin = "prohibit-password"
		st.PasswordAuthentication = true
		st.PubkeyAuthentication = true
	} else {
		st.Port = cfg.Port
		st.PermitRootLogin = cfg.PermitRootLogin
		st.PasswordAuthentication = cfg.PasswordAuth
		st.PubkeyAuthentication = cfg.PubkeyAuth
	}
	if data, err := os.ReadFile(SSHAuthorizedKeysPath); err == nil {
		st.AuthorizedKeys = ParseAuthorizedKeysContent(string(data))
	}
	st.HostFingerprints = collectSSHHostFingerprints()
	st.RootPasswordSet = sshRootPasswordSet()
	return st
}

func cmdSshStatus() int {
	writeOK(map[string]any{"status": collectSSHStatus()})
	return 0
}

func restoreSSHDropIn(old []byte, existed bool) {
	if existed {
		_ = writeAtomic(SSHManagedConfigPath, old, 0644)
	} else {
		_ = os.Remove(SSHManagedConfigPath)
	}
}

func backupSSHDropIn(old []byte) {
	dir := filepath.Join(backupRoot, sshBackupSubdir, time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, filepath.Base(SSHManagedConfigPath)), old, 0600)
}

func cmdSshConfigSet(args []string) int {
	portRaw, code, ok := requireString(args, "port")
	if !ok {
		return code
	}
	permitRaw, code, ok := requireString(args, "permit-root-login")
	if !ok {
		return code
	}
	passRaw, ok := flagString(args, "password-auth")
	if !ok {
		return writeErr("missing_argument", "缺少参数 --password-auth")
	}
	pubRaw, ok := flagString(args, "pubkey-auth")
	if !ok {
		return writeErr("missing_argument", "缺少参数 --pubkey-auth")
	}
	port, err := NormalizeSSHPort(portRaw)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	permit, err := NormalizePermitRootLogin(permitRaw)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	pass, err := ParseSSHBoolArg(passRaw)
	if err != nil {
		return writeErr("invalid_argument", "--password-auth: "+err.Error())
	}
	pub, err := ParseSSHBoolArg(pubRaw)
	if err != nil {
		return writeErr("invalid_argument", "--pubkey-auth: "+err.Error())
	}
	sshd := findSSHDBinary()
	if sshd == "" {
		return writeErr("ssh_unsupported", "未安装 openssh-server（未找到 sshd）")
	}
	if !sshHasManagedInclude() {
		return writeErr("ssh_unsupported", "/etc/ssh/sshd_config 未在全局选项前 Include sshd_config.d，无法安全应用面板 SSH 配置")
	}
	content, err := FormatSSHDDropIn(port, permit, pass, pub)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	_ = os.MkdirAll("/run/sshd", 0755)
	if err := os.MkdirAll(filepath.Dir(SSHManagedConfigPath), 0755); err != nil {
		return writeErr("ssh_apply_failed", "创建 sshd_config.d 目录失败: "+err.Error())
	}
	old, readErr := os.ReadFile(SSHManagedConfigPath)
	existed := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return writeErr("ssh_apply_failed", "读取现有 SSH 面板配置失败: "+readErr.Error())
	}
	if existed {
		backupSSHDropIn(old)
	}
	if err := writeAtomic(SSHManagedConfigPath, []byte(content), 0644); err != nil {
		return writeErr("ssh_apply_failed", "写入 SSH 配置失败: "+err.Error())
	}
	if _, err := runSSHCmd(15*time.Second, sshd, "-t"); err != nil {
		restoreSSHDropIn(old, existed)
		return writeErr("ssh_validation_failed", "sshd 配置校验失败，已恢复原配置："+shortSSHError(err))
	}
	wasActive := sshServiceActive()
	if wasActive {
		if _, err := runSSHCmd(20*time.Second, "systemctl", "restart", sshServiceUnit); err != nil {
			restoreSSHDropIn(old, existed)
			_, _ = runSSHCmd(20*time.Second, "systemctl", "restart", sshServiceUnit)
			return writeErr("ssh_service_failed", "SSH 服务重启失败，已恢复原配置："+shortSSHError(err))
		}
		time.Sleep(300 * time.Millisecond)
		if !sshServiceActive() {
			restoreSSHDropIn(old, existed)
			_, _ = runSSHCmd(20*time.Second, "systemctl", "restart", sshServiceUnit)
			return writeErr("ssh_service_failed", "SSH 服务重启后未处于 active，已恢复原配置")
		}
	}
	writeOK(map[string]any{
		"status":  collectSSHStatus(),
		"message": "SSH 配置已保存并生效",
	})
	return 0
}

func cmdSshAuthorizedAdd(args []string) int {
	keysB64, code, ok := requireString(args, "keys-b64")
	if !ok {
		return code
	}
	raw, err := base64.StdEncoding.DecodeString(keysB64)
	if err != nil || len(raw) > SSHMaxKeyInputBytes {
		return writeErr("ssh_invalid_key", "公钥内容编码非法或超过 64 KiB")
	}
	entries, err := ParseSSHKeyEntries(string(raw))
	if err != nil {
		return writeErr("ssh_invalid_key", err.Error())
	}
	oldBytes, readErr := os.ReadFile(SSHAuthorizedKeysPath)
	existed := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return writeErr("ssh_apply_failed", "读取 authorized_keys 失败: "+readErr.Error())
	}
	oldContent := string(oldBytes)
	rawLines := []string{}
	if existed {
		for _, l := range strings.Split(strings.TrimRight(oldContent, "\n"), "\n") {
			if strings.TrimSpace(l) != "" {
				rawLines = append(rawLines, l)
			}
		}
	}
	existingFPs := map[string]bool{}
	for _, k := range ParseAuthorizedKeysContent(oldContent) {
		existingFPs[k.Fingerprint] = true
	}
	added, skipped := 0, 0
	addLines := []string{}
	for _, e := range entries {
		fp := e.Authorized.Fingerprint
		if existingFPs[fp] {
			skipped++
			continue
		}
		existingFPs[fp] = true
		added++
		addLines = append(addLines, e.Line)
	}
	if added > 0 {
		dir := filepath.Dir(SSHAuthorizedKeysPath)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return writeErr("ssh_apply_failed", "创建 "+dir+" 失败: "+err.Error())
		}
		_ = os.Chmod(dir, 0700)
		lines := append(rawLines, addLines...)
		data := strings.Join(lines, "\n") + "\n"
		if err := writeAtomic(SSHAuthorizedKeysPath, []byte(data), 0600); err != nil {
			return writeErr("ssh_apply_failed", "写入 authorized_keys 失败: "+err.Error())
		}
		_ = os.Chmod(SSHAuthorizedKeysPath, 0600)
	}
	msg := fmt.Sprintf("已添加 %d 个公钥", added)
	if skipped > 0 {
		msg += fmt.Sprintf("，跳过 %d 个重复公钥", skipped)
	}
	if added == 0 && skipped > 0 {
		msg = "公钥已存在，未重复添加"
	}
	writeOK(map[string]any{
		"status":  collectSSHStatus(),
		"added":   added,
		"skipped": skipped,
		"message": msg,
	})
	return 0
}

func cmdSshAuthorizedRemove(args []string) int {
	fp, code, ok := requireString(args, "fingerprint")
	if !ok {
		return code
	}
	fp = strings.TrimSpace(fp)
	if err := ValidateSSHKeyFingerprint(fp); err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	data, err := os.ReadFile(SSHAuthorizedKeysPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return writeErr("ssh_key_not_found", "未找到该公钥（authorized_keys 不存在）")
		}
		return writeErr("ssh_apply_failed", "读取 authorized_keys 失败: "+err.Error())
	}
	kept := []string{}
	removed := 0
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		t := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if t == "" {
			continue
		}
		if !strings.HasPrefix(t, "#") {
			if p, err := parseAuthorizedKey(t); err == nil && p.Authorized.Fingerprint == fp {
				removed++
				continue
			}
		}
		kept = append(kept, line)
	}
	if removed == 0 {
		return writeErr("ssh_key_not_found", "未找到该公钥（可能已被删除）")
	}
	out := ""
	if len(kept) > 0 {
		out = strings.Join(kept, "\n") + "\n"
	}
	if err := writeAtomic(SSHAuthorizedKeysPath, []byte(out), 0600); err != nil {
		return writeErr("ssh_apply_failed", "写入 authorized_keys 失败: "+err.Error())
	}
	_ = os.Chmod(SSHAuthorizedKeysPath, 0600)
	writeOK(map[string]any{
		"status":  collectSSHStatus(),
		"removed": removed,
		"message": "已删除 SSH 公钥",
	})
	return 0
}

func cmdSshService(args []string) int {
	action, code, ok := requireString(args, "action")
	if !ok {
		return code
	}
	action = strings.ToLower(strings.TrimSpace(action))
	var sysArgs []string
	var msg string
	switch action {
	case "start":
		sysArgs = []string{"start", sshServiceUnit}
		msg = "SSH 服务已启动"
	case "stop":
		sysArgs = []string{"stop", sshServiceUnit}
		msg = "SSH 服务已停止"
	case "restart":
		sysArgs = []string{"restart", sshServiceUnit}
		msg = "SSH 服务已重启"
	case "enable":
		sysArgs = []string{"enable", sshServiceUnit}
		msg = "SSH 已设为开机自启"
	case "disable":
		sysArgs = []string{"disable", sshServiceUnit}
		msg = "SSH 已取消开机自启"
	default:
		return writeErr("invalid_argument", "action 仅支持 start/stop/restart/enable/disable")
	}
	if findSSHDBinary() == "" {
		return writeErr("ssh_unsupported", "未安装 openssh-server（未找到 sshd）")
	}
	if _, err := runSSHCmd(25*time.Second, "systemctl", sysArgs...); err != nil {
		return writeErr("ssh_service_failed", "SSH 服务操作失败："+shortSSHError(err))
	}
	if action == "start" || action == "restart" {
		time.Sleep(400 * time.Millisecond)
		if !sshServiceActive() {
			return writeErr("ssh_service_failed", "SSH 服务操作后未处于 active 状态，请检查 sshd 配置")
		}
	}
	writeOK(map[string]any{
		"status":  collectSSHStatus(),
		"message": msg,
	})
	return 0
}

func cmdSshRootPassword(args []string) int {
	pwB64, code, ok := requireString(args, "password-b64")
	if !ok {
		return code
	}
	raw, err := base64.StdEncoding.DecodeString(pwB64)
	if err != nil {
		return writeErr("invalid_argument", "密码编码非法")
	}
	pw := string(raw)
	if err := ValidateRootPassword(pw); err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "chpasswd")
	cmd.Stdin = strings.NewReader("root:" + pw + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return writeErr("ssh_password_failed", "设置 root 密码失败："+shortSSHError(fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))))
	}
	writeOK(map[string]any{
		"status":  collectSSHStatus(),
		"message": "root 密码已更新（用于 SSH 密码登录与串口登录）",
	})
	return 0
}
