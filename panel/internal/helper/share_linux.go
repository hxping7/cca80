//go:build linux

package helper

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"firerouter-panel/internal/envcompat"
	"firerouter-panel/internal/sharecfg"
)

const (
	shareBackupDirDefault = "/var/lib/firerouter/panel/backups/shares"
	webdavBinaryDefault   = "/opt/firerouter/panel/firerouter-webdav"
	webdavUnitDefault     = sharecfg.WebDAVUnit
	sambaUnitDefault      = sharecfg.SambaUnit
)

func shareConfigPath() string {
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_SHARES_CONFIG")); v != "" {
		return v
	}
	return sharecfg.ConfigPath
}

func sambaConfPath() string {
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_SAMBA_CONF")); v != "" {
		return v
	}
	return sharecfg.SambaConfigPath
}

func shareBackupDir() string {
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_SHARE_BACKUP_DIR")); v != "" {
		return v
	}
	return shareBackupDirDefault
}

func webdavBinaryPath() string {
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_WEBDAV_BIN")); v != "" {
		return v
	}
	return webdavBinaryDefault
}

type shareErr struct {
	code string
	msg  string
}

func (e *shareErr) Error() string { return e.code + ": " + e.msg }

func sew(code, msg string) *shareErr { return &shareErr{code: code, msg: msg} }

func writeShareErr(e *shareErr) int { return writeErr(e.code, e.msg) }

func shareShortErr(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(strings.ReplaceAll(err.Error(), "\n", " ")), " ")
	r := []rune(s)
	if len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

func findShareTool(name string) string {
	for _, p := range []string{"/usr/sbin/" + name, "/usr/bin/" + name, "/sbin/" + name, "/bin/" + name, "/usr/local/sbin/" + name, "/usr/local/bin/" + name} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0111 != 0 {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func sambaAvailable() bool {
	return findShareTool("smbd") != "" && findShareTool("smbpasswd") != "" &&
		findShareTool("pdbedit") != "" && findShareTool("testparm") != ""
}

func webdavAvailable() bool {
	st, err := os.Stat(webdavBinaryPath())
	return err == nil && !st.IsDir() && st.Mode()&0111 != 0
}

// loadShareConfig 读取统一共享配置；文件不存在时返回默认配置（不落盘）。
func loadShareConfig() (sharecfg.Config, bool, error) {
	cfg, exists, err := sharecfg.LoadConfigFile(shareConfigPath())
	if err != nil {
		return sharecfg.DefaultConfig(), exists, err
	}
	return cfg, exists, nil
}

// saveShareConfig 原子写入统一共享配置（root:root 0640，目录 0750）。
func saveShareConfig(cfg sharecfg.Config) error {
	sharecfg.NormalizeConfig(&cfg)
	if err := sharecfg.ValidateConfigShape(cfg); err != nil {
		return err
	}
	cfg.Version = sharecfg.ConfigVersion
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	data, err := sharecfg.MarshalConfig(cfg)
	if err != nil {
		return err
	}
	p := shareConfigPath()
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0750)
	if err := writeAtomic(p, data, 0640); err != nil {
		return err
	}
	_ = os.Chmod(p, 0640)
	return nil
}

func shareServiceActive(unit string) bool {
	out, _ := runSSHCmd(5*time.Second, "systemctl", "is-active", unit)
	s := strings.TrimSpace(out)
	return s == "active" || s == "reloading"
}

func shareServiceEnabled(unit string) bool {
	out, _ := runSSHCmd(5*time.Second, "systemctl", "is-enabled", unit)
	s := strings.TrimSpace(out)
	return s == "enabled" || s == "enabled-runtime"
}

func runShareCmdWithInput(timeout time.Duration, input string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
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

// --- Samba 账户（Unix 系统账户 + smbpasswd/pdbedit）---

type passwdEntry struct {
	exists bool
	gecos  string
	home   string
	shell  string
}

func lookupPasswdEntry(username string) passwdEntry {
	getent := findShareTool("getent")
	if getent == "" {
		return passwdEntry{}
	}
	out, err := runSSHCmd(5*time.Second, getent, "passwd", username)
	if err != nil {
		return passwdEntry{}
	}
	line := strings.TrimSpace(strings.Split(out, "\n")[0])
	fields := strings.Split(line, ":")
	if len(fields) < 7 || fields[0] != username {
		return passwdEntry{}
	}
	return passwdEntry{exists: true, gecos: fields[4], home: fields[5], shell: fields[6]}
}

func sambaAccounts() map[string]bool {
	out := map[string]bool{}
	pdbedit := findShareTool("pdbedit")
	if pdbedit == "" {
		return out
	}
	txt, err := runSSHCmd(8*time.Second, pdbedit, "-L")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(txt, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i := strings.IndexByte(line, ':'); i > 0 {
			out[strings.ToLower(line[:i])] = true
		}
	}
	return out
}

// ensureShareUnixUser 确保共享用户对应的受限 Unix 账户存在（仅由本面板创建，nologin、无 home）。
func ensureShareUnixUser(username string) error {
	entry := lookupPasswdEntry(username)
	if entry.exists {
		if entry.gecos != sharecfg.ShareUserGecos {
			return sew("share_user_conflict", fmt.Sprintf("系统已存在同名账户 %q，不能作为共享用户；请更换用户名", username))
		}
		return nil
	}
	useradd := findShareTool("useradd")
	if useradd == "" {
		return sew("share_samba_unsupported", "未找到 useradd，无法创建共享系统账户")
	}
	if _, err := runSSHCmd(10*time.Second, useradd, "--no-create-home", "--shell", "/usr/sbin/nologin", "--comment", sharecfg.ShareUserGecos, "--user-group", username); err != nil {
		return sew("share_apply_failed", "创建共享账户失败："+shareShortErr(err))
	}
	return nil
}

// setSambaPassword 创建/更新 Samba passdb 密码；smbpasswd -s 从标准输入读取密码。
func setSambaPassword(username, password string) error {
	smbpasswd := findShareTool("smbpasswd")
	if smbpasswd == "" {
		return sew("share_samba_unsupported", "未安装 samba-common-bin（未找到 smbpasswd）")
	}
	exists := sambaAccounts()[username]
	var args []string
	var input string
	if exists {
		// 已存在：root 身份更新密码只读两次新密码（-s 静默）。
		args = []string{"-s", username}
		input = password + "\n" + password + "\n"
	} else {
		args = []string{"-s", "-a", username}
		input = password + "\n" + password + "\n"
	}
	if _, err := runShareCmdWithInput(15*time.Second, input, smbpasswd, args...); err != nil {
		return sew("share_apply_failed", "设置 Samba 密码失败："+shareShortErr(err))
	}
	if !sambaAccounts()[username] {
		return sew("share_apply_failed", "设置 Samba 密码后未在 passdb 中找到用户 "+username)
	}
	return nil
}

func removeSambaAccount(username string) {
	if !sambaAvailable() {
		return
	}
	pdbedit := findShareTool("pdbedit")
	if pdbedit != "" && sambaAccounts()[username] {
		_, _ = runSSHCmd(10*time.Second, pdbedit, "-x", "-u", username)
	}
	entry := lookupPasswdEntry(username)
	if entry.exists && entry.gecos == sharecfg.ShareUserGecos {
		if userdel := findShareTool("userdel"); userdel != "" {
			_, _ = runSSHCmd(10*time.Second, userdel, username)
		}
	}
}

// validateSambaConf 使用 testparm 校验待写入的 smb.conf。
func validateSambaConf(content string) error {
	testparm := findShareTool("testparm")
	if testparm == "" {
		return nil
	}
	f, err := os.CreateTemp("", "firerouter-smbconf-*.conf")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if out, err := runSSHCmd(15*time.Second, testparm, "-s", tmp); err != nil {
		return fmt.Errorf("testparm 校验失败: %s", shareShortErr(err))
	} else {
		_ = out
	}
	return nil
}

// ensureShareDirectories 创建不存在的共享目录；已存在但不是目录则报错。
func ensureShareDirectories(cfg sharecfg.Config) error {
	for _, sh := range cfg.Shares {
		if len(sh.ACL) == 0 {
			continue
		}
		st, err := os.Stat(sh.Path)
		if err == nil {
			if !st.IsDir() {
				return sew("share_path_invalid", fmt.Sprintf("共享 %q 的路径 %s 已存在但不是目录", sh.Name, sh.Path))
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return sew("share_path_invalid", fmt.Sprintf("无法访问共享 %q 的路径 %s：%s", sh.Name, sh.Path, shareShortErr(err)))
		}
		if err := os.MkdirAll(sh.Path, 0775); err != nil {
			return sew("share_apply_failed", fmt.Sprintf("创建共享目录 %s 失败：%s", sh.Path, shareShortErr(err)))
		}
	}
	return nil
}

// --- 配置应用（写文件 + 切换服务 + 失败回滚）---

type shareFileState struct {
	configPath string
	configRaw  []byte
	configHad  bool
	smbPath    string
	smbRaw     []byte
	smbHad     bool
}

func snapshotShareFiles() shareFileState {
	st := shareFileState{configPath: shareConfigPath(), smbPath: sambaConfPath()}
	if b, err := os.ReadFile(st.configPath); err == nil {
		st.configRaw, st.configHad = b, true
	}
	if b, err := os.ReadFile(st.smbPath); err == nil {
		st.smbRaw, st.smbHad = b, true
	}
	return st
}

func backupShareFilesAudit(st shareFileState, cfgText, smbText []byte) {
	dir := filepath.Join(shareBackupDir(), time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	if st.configHad {
		_ = os.WriteFile(filepath.Join(dir, "config.json.prev"), st.configRaw, 0600)
	}
	if st.smbHad {
		_ = os.WriteFile(filepath.Join(dir, "smb.conf.prev"), st.smbRaw, 0600)
	}
	_ = os.WriteFile(filepath.Join(dir, "config.json.new"), cfgText, 0600)
	_ = os.WriteFile(filepath.Join(dir, "smb.conf.new"), smbText, 0600)
}

func restoreShareFiles(st shareFileState) {
	if st.configHad {
		_ = writeAtomic(st.configPath, st.configRaw, 0640)
		_ = os.Chmod(st.configPath, 0640)
	} else {
		_ = os.Remove(st.configPath)
	}
	if st.smbHad {
		_ = writeAtomic(st.smbPath, st.smbRaw, 0644)
		_ = os.Chmod(st.smbPath, 0644)
	} else {
		_ = os.Remove(st.smbPath)
	}
}

// enableShareUnitIfNeeded 仅在单元尚未 enable 时执行 systemctl enable。
// 板端 systemctl enable smbd.service 会触发 systemd-sysv-install 同步 SysV 脚本
// （实测约 10s），已启用时重复 enable 既慢又可能超过短超时导致整个共享配置回滚。
func enableShareUnitIfNeeded(unit string) error {
	if shareServiceEnabled(unit) {
		return nil
	}
	_, err := runSSHCmd(30*time.Second, "systemctl", "enable", unit)
	return err
}

// reconcileShareServices 根据配置启用/停用 Samba 与 WebDAV 服务；strict=true 时校验服务确实 active。
func reconcileShareServices(cfg sharecfg.Config, strict bool) *shareErr {
	if sambaAvailable() {
		if cfg.Settings.SambaEnabled {
			if err := enableShareUnitIfNeeded(sambaUnitDefault); err != nil {
				if strict {
					return sew("share_apply_failed", "启用 smbd.service 失败："+shareShortErr(err))
				}
			}
			if _, err := runSSHCmd(20*time.Second, "systemctl", "restart", sambaUnitDefault); err != nil {
				if strict {
					return sew("share_apply_failed", "启动 smbd.service 失败："+shareShortErr(err))
				}
			}
			time.Sleep(400 * time.Millisecond)
			if strict && !shareServiceActive(sambaUnitDefault) {
				return sew("share_apply_failed", "smbd.service 重启后未处于 active，请检查 Samba 配置/日志")
			}
		} else {
			_, _ = runSSHCmd(20*time.Second, "systemctl", "disable", "--now", sambaUnitDefault)
			if strict && shareServiceActive(sambaUnitDefault) {
				return sew("share_apply_failed", "停止 smbd.service 失败")
			}
		}
	}
	if webdavAvailable() {
		if cfg.Settings.WebDAVEnabled {
			if err := enableShareUnitIfNeeded(webdavUnitDefault); err != nil {
				if strict {
					return sew("share_apply_failed", "启用 firerouter-webdav.service 失败："+shareShortErr(err))
				}
			}
			if _, err := runSSHCmd(20*time.Second, "systemctl", "restart", webdavUnitDefault); err != nil {
				if strict {
					return sew("share_apply_failed", "启动 firerouter-webdav.service 失败："+shareShortErr(err))
				}
			}
			time.Sleep(600 * time.Millisecond)
			if strict && !shareServiceActive(webdavUnitDefault) {
				return sew("share_apply_failed", "firerouter-webdav.service 重启后未处于 active，请检查端口 "+fmt.Sprint(cfg.Settings.WebDAVPort)+" 是否被占用")
			}
		} else {
			_, _ = runSSHCmd(20*time.Second, "systemctl", "disable", "--now", webdavUnitDefault)
			if strict && shareServiceActive(webdavUnitDefault) {
				return sew("share_apply_failed", "停止 firerouter-webdav.service 失败")
			}
		}
	}
	return nil
}

// applyShareConfig 是统一写入流程：
// 校验 → 建目录 → testparm 预检 → (账户变更) → 写 config.json/smb.conf → 切换服务；
// 任一步失败回滚配置文件并尽力恢复原服务状态。
// accountApply 可为 nil；accountRollback 在写文件/服务失败时尽力撤销账户变更。
func applyShareConfig(oldCfg, newCfg sharecfg.Config, accountApply func() *shareErr, accountRollback func()) (sharecfg.Config, *shareErr) {
	sharecfg.NormalizeConfig(&newCfg)
	if newCfg.Settings.SambaEnabled && !sambaAvailable() {
		return oldCfg, sew("share_samba_unsupported", "系统未安装 Samba（缺少 smbd/smbpasswd/pdbedit/testparm），请先关闭 Samba 或安装 samba samba-common-bin")
	}
	if newCfg.Settings.WebDAVEnabled && !webdavAvailable() {
		return oldCfg, sew("share_webdav_unsupported", "未找到 WebDAV 服务程序（"+webdavBinaryPath()+"），无法启用 WebDAV")
	}
	if err := sharecfg.ValidateConfigShape(newCfg); err != nil {
		return oldCfg, sew("invalid_argument", err.Error())
	}
	if err := ensureShareDirectories(newCfg); err != nil {
		return oldCfg, err.(*shareErr)
	}
	smbText := sharecfg.RenderSambaConfig(newCfg)
	if sambaAvailable() {
		if err := validateSambaConf(smbText); err != nil {
			return oldCfg, sew("share_validation_failed", "生成的 Samba 配置未通过 testparm 校验："+shareShortErr(err))
		}
	}
	newCfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	cfgBytes, err := sharecfg.MarshalConfig(newCfg)
	if err != nil {
		return oldCfg, sew("share_apply_failed", "序列化共享配置失败："+err.Error())
	}
	st := snapshotShareFiles()
	backupShareFilesAudit(st, cfgBytes, []byte(smbText))

	if accountApply != nil {
		if e := accountApply(); e != nil {
			if accountRollback != nil {
				accountRollback()
			}
			return oldCfg, e
		}
	}
	fail := func(e *shareErr) (sharecfg.Config, *shareErr) {
		restoreShareFiles(st)
		_ = reconcileShareServices(oldCfg, false)
		if accountRollback != nil {
			accountRollback()
		}
		return oldCfg, e
	}
	p := shareConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0750); err != nil {
		return fail(sew("share_apply_failed", "创建共享配置目录失败："+err.Error()))
	}
	_ = os.Chmod(filepath.Dir(p), 0750)
	if err := writeAtomic(p, cfgBytes, 0640); err != nil {
		return fail(sew("share_apply_failed", "写入共享配置失败："+err.Error()))
	}
	_ = os.Chmod(p, 0640)
	if sambaAvailable() {
		sp := sambaConfPath()
		if err := os.MkdirAll(filepath.Dir(sp), 0755); err != nil {
			return fail(sew("share_apply_failed", "创建 Samba 配置目录失败："+err.Error()))
		}
		if err := writeAtomic(sp, []byte(smbText), 0644); err != nil {
			return fail(sew("share_apply_failed", "写入 smb.conf 失败："+err.Error()))
		}
		_ = os.Chmod(sp, 0644)
	}
	if e := reconcileShareServices(newCfg, true); e != nil {
		return fail(e)
	}
	return newCfg, nil
}

func shareStatusFor(cfg sharecfg.Config, cfgErr error, configFile string) sharecfg.Status {
	st := sharecfg.BuildStatus(cfg, sambaAvailable(), shareServiceActive(sambaUnitDefault), webdavAvailable(), shareServiceActive(webdavUnitDefault))
	if configFile != "" {
		st.ConfigFile = configFile
	}
	if cfgErr != nil {
		st.Error = "共享配置损坏：" + shareShortErr(cfgErr)
	}
	return st
}

func shareSuccess(newCfg sharecfg.Config, msg string) int {
	writeOK(map[string]any{
		"status":  shareStatusFor(newCfg, nil, shareConfigPath()),
		"message": msg,
	})
	return 0
}

// --- 子命令 ---

func cmdShareInit() int {
	cfg, _, err := loadShareConfig()
	if err != nil {
		return writeErr("share_apply_failed", err.Error())
	}
	sharecfg.NormalizeConfig(&cfg)
	if err := saveShareConfig(cfg); err != nil {
		return writeErr("share_apply_failed", "写入默认共享配置失败："+err.Error())
	}
	if sambaAvailable() {
		smb := sharecfg.RenderSambaConfig(cfg)
		if err := validateSambaConf(smb); err != nil {
			return writeErr("share_validation_failed", "生成的 Samba 配置未通过 testparm 校验："+shareShortErr(err))
		}
		sp := sambaConfPath()
		if err := os.MkdirAll(filepath.Dir(sp), 0755); err != nil {
			return writeErr("share_apply_failed", err.Error())
		}
		if err := writeAtomic(sp, []byte(smb), 0644); err != nil {
			return writeErr("share_apply_failed", "写入 smb.conf 失败："+err.Error())
		}
		_ = os.Chmod(sp, 0644)
	}
	writeOK(map[string]any{
		"status":  shareStatusFor(cfg, nil, shareConfigPath()),
		"message": "共享基础配置已初始化",
	})
	return 0
}

func cmdShareStatus() int {
	cfg, exists, err := loadShareConfig()
	if err != nil {
		st := sharecfg.BuildStatus(sharecfg.DefaultConfig(), sambaAvailable(), shareServiceActive(sambaUnitDefault), webdavAvailable(), shareServiceActive(webdavUnitDefault))
		st.ConfigFile = shareConfigPath()
		st.Error = "共享配置损坏：" + shareShortErr(err)
		writeOK(map[string]any{"status": st})
		return 0
	}
	if !exists {
		if e := saveShareConfig(cfg); e != nil {
			st := shareStatusFor(cfg, nil, shareConfigPath())
			st.Error = "初始化共享配置失败：" + shareShortErr(e)
			writeOK(map[string]any{"status": st})
			return 0
		}
	}
	writeOK(map[string]any{"status": shareStatusFor(cfg, nil, shareConfigPath())})
	return 0
}

func cmdShareSettingsSet(args []string) int {
	sambaRaw, ok := flagString(args, "samba-enabled")
	if !ok {
		return writeErr("missing_argument", "缺少参数 --samba-enabled")
	}
	webdavRaw, ok := flagString(args, "webdav-enabled")
	if !ok {
		return writeErr("missing_argument", "缺少参数 --webdav-enabled")
	}
	portRaw, code, ok := requireString(args, "webdav-port")
	if !ok {
		return code
	}
	sambaEnabled, err := ParseSSHBoolArg(sambaRaw)
	if err != nil {
		return writeErr("invalid_argument", "--samba-enabled: "+err.Error())
	}
	webdavEnabled, err := ParseSSHBoolArg(webdavRaw)
	if err != nil {
		return writeErr("invalid_argument", "--webdav-enabled: "+err.Error())
	}
	var port int
	if _, err := fmt.Sscanf(portRaw, "%d", &port); err != nil || fmt.Sprintf("%d", port) != strings.TrimSpace(portRaw) {
		return writeErr("invalid_argument", "WebDAV 端口需为 1–65535 的整数")
	}
	if err := sharecfg.ValidateWebDAVPort(port); err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	oldCfg, _, e := loadShareConfig()
	if e != nil {
		return writeErr("share_apply_failed", "读取共享配置失败："+shareShortErr(e))
	}
	newCfg := oldCfg
	newCfg.Settings = sharecfg.Settings{SambaEnabled: sambaEnabled, WebDAVEnabled: webdavEnabled, WebDAVPort: port}
	if sambaEnabled && !sambaAvailable() {
		return writeErr("share_samba_unsupported", "系统未安装 Samba（缺少 smbd/smbpasswd/pdbedit/testparm）")
	}
	if webdavEnabled && !webdavAvailable() {
		return writeErr("share_webdav_unsupported", "未找到 WebDAV 服务程序（"+webdavBinaryPath()+"）")
	}
	finalCfg, serr := applyShareConfig(oldCfg, newCfg, nil, nil)
	if serr != nil {
		return writeShareErr(serr)
	}
	return shareSuccess(finalCfg, "协议设置已保存并生效")
}

func decodeSharePassword(args []string) (string, bool, int, bool) {
	raw, ok := flagString(args, "password-b64")
	if !ok {
		return "", false, 0, true
	}
	if raw == "" {
		return "", false, 0, true
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) > 1024 {
		return "", false, writeErr("invalid_argument", "密码编码非法"), false
	}
	return string(b), true, 0, true
}

func cmdShareUserSet(args []string) int {
	usernameRaw, code, ok := requireString(args, "username")
	if !ok {
		return code
	}
	username, err := sharecfg.NormalizeUsername(usernameRaw)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	createRaw, ok := flagString(args, "create")
	if !ok {
		return writeErr("missing_argument", "缺少参数 --create")
	}
	create, err := ParseSSHBoolArg(createRaw)
	if err != nil {
		return writeErr("invalid_argument", "--create: "+err.Error())
	}
	password, hasPassword, code, ok := decodeSharePassword(args)
	if !ok {
		return code
	}
	oldCfg, _, e := loadShareConfig()
	if e != nil {
		return writeErr("share_apply_failed", "读取共享配置："+shareShortErr(e))
	}
	idx := oldCfg.UserIndex(username)
	if create {
		if idx >= 0 {
			return writeErr("share_user_exists", "共享用户 "+username+" 已存在")
		}
		if !hasPassword {
			return writeErr("invalid_argument", "新建共享用户必须设置密码（至少 8 位）")
		}
	} else {
		if idx < 0 {
			return writeErr("share_user_not_found", "共享用户 "+username+" 不存在")
		}
	}
	if hasPassword {
		if err := sharecfg.ValidatePassword(password); err != nil {
			return writeErr("invalid_argument", err.Error())
		}
	}
	newCfg := oldCfg
	newCfg.Users = append([]sharecfg.User(nil), oldCfg.Users...)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	wasNew := idx < 0
	if wasNew {
		newCfg.Users = append(newCfg.Users, sharecfg.User{Username: username, CreatedAt: nowStr, UpdatedAt: nowStr})
		idx = len(newCfg.Users) - 1
	}
	if hasPassword {
		salt := sharecfg.NewSalt()
		newCfg.Users[idx].Salt = salt
		newCfg.Users[idx].PasswordHash = sharecfg.HashPassword(password, salt)
		newCfg.Users[idx].UpdatedAt = nowStr
	}

	var accountApply func() *shareErr
	var accountRollback func()
	if sambaAvailable() {
		accountApply = func() *shareErr {
			if err := ensureShareUnixUser(username); err != nil {
				return err.(*shareErr)
			}
			if hasPassword {
				if err := setSambaPassword(username, password); err != nil {
					return err.(*shareErr)
				}
			} else if !sambaAccounts()[username] {
				return sew("share_apply_failed", "用户 "+username+" 尚未设置 Samba 密码，请填写新密码以同步")
			}
			return nil
		}
		if wasNew {
			accountRollback = func() { removeSambaAccount(username) }
		}
	}
	finalCfg, serr := applyShareConfig(oldCfg, newCfg, accountApply, accountRollback)
	if serr != nil {
		return writeShareErr(serr)
	}
	msg := "共享用户已更新"
	if wasNew {
		msg = "共享用户已创建，Samba 与 WebDAV 共用该账号密码"
	} else if hasPassword {
		msg = "共享用户密码已更新（Samba 与 WebDAV 同时生效）"
	}
	return shareSuccess(finalCfg, msg)
}

func cmdShareUserDelete(args []string) int {
	usernameRaw, code, ok := requireString(args, "username")
	if !ok {
		return code
	}
	username, err := sharecfg.NormalizeUsername(usernameRaw)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	oldCfg, _, e := loadShareConfig()
	if e != nil {
		return writeErr("share_apply_failed", "读取共享配置："+shareShortErr(e))
	}
	idx := oldCfg.UserIndex(username)
	if idx < 0 {
		return writeErr("share_user_not_found", "共享用户 "+username+" 不存在")
	}
	newCfg := oldCfg
	newCfg.Users = append([]sharecfg.User(nil), oldCfg.Users...)
	newCfg.Users = append(newCfg.Users[:idx], newCfg.Users[idx+1:]...)
	newCfg.Shares = append([]sharecfg.Share(nil), oldCfg.Shares...)
	for i := range newCfg.Shares {
		acl := map[string]string{}
		for u, a := range newCfg.Shares[i].ACL {
			if u != username {
				acl[u] = a
			}
		}
		newCfg.Shares[i].ACL = acl
	}
	// 先应用配置（写文件+重启服务），成功后再清理 Samba/Unix 账户。
	finalCfg, serr := applyShareConfig(oldCfg, newCfg, nil, nil)
	if serr != nil {
		return writeShareErr(serr)
	}
	removeSambaAccount(username)
	return shareSuccess(finalCfg, "共享用户已删除，并已从所有共享权限中移除")
}

func decodeBase64Arg(args []string, name string, maxLen int) ([]byte, int, bool) {
	raw, ok := flagString(args, name)
	if !ok {
		return nil, writeErr("missing_argument", "缺少参数 --"+name), false
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) > maxLen {
		return nil, writeErr("invalid_argument", "--"+name+" 编码非法或过大"), false
	}
	return b, 0, true
}

func cmdShareSet(args []string) int {
	idRaw, ok := flagString(args, "id")
	if !ok {
		return writeErr("missing_argument", "缺少参数 --id（新建请传空字符串）")
	}
	id := strings.TrimSpace(idRaw)
	nameRaw, code, ok := requireString(args, "name")
	if !ok {
		return code
	}
	name, err := sharecfg.NormalizeShareName(nameRaw)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	pathRaw, code, ok := requireString(args, "path")
	if !ok {
		return code
	}
	sharePath, err := sharecfg.NormalizeSharePath(pathRaw)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	commentBytes, code, ok := decodeBase64Arg(args, "comment-b64", 4096)
	if !ok {
		return code
	}
	comment := sharecfg.NormalizeComment(string(commentBytes))
	if err := sharecfg.ValidateComment(comment); err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	aclBytes, code, ok := decodeBase64Arg(args, "acl-b64", 16<<10)
	if !ok {
		return code
	}
	acl := map[string]string{}
	if err := json.Unmarshal(aclBytes, &acl); err != nil {
		return writeErr("invalid_argument", "共享权限 JSON 非法")
	}
	oldCfg, _, e := loadShareConfig()
	if e != nil {
		return writeErr("share_apply_failed", "读取共享配置："+shareShortErr(e))
	}
	newCfg := oldCfg
	newCfg.Shares = append([]sharecfg.Share(nil), oldCfg.Shares...)
	nowStr := time.Now().UTC().Format(time.RFC3339)
	var idx int
	if id == "" {
		if oldCfg.ShareIndexByName(name) >= 0 {
			return writeErr("share_name_exists", "共享名称 "+name+" 已存在")
		}
		idx = len(newCfg.Shares)
		newCfg.Shares = append(newCfg.Shares, sharecfg.Share{ID: sharecfg.NewShareID(), CreatedAt: nowStr})
	} else {
		idx = oldCfg.ShareIndexByID(id)
		if idx < 0 {
			return writeErr("share_not_found", "共享不存在或已被删除")
		}
	}
	if other := newCfg.ShareIndexByName(name); other >= 0 && other != idx {
		return writeErr("share_name_exists", "共享名称 "+name+" 已被其他共享使用")
	}
	normACL, err := sharecfg.NormalizeACL(acl, oldCfg.Users)
	if err != nil {
		return writeErr("invalid_argument", err.Error())
	}
	if len(normACL) == 0 {
		return writeErr("invalid_argument", "请至少为一个共享用户分配只读或读写权限")
	}
	sh := &newCfg.Shares[idx]
	sh.Name = name
	sh.Path = sharePath
	sh.Comment = comment
	sh.ACL = normACL
	sh.UpdatedAt = nowStr
	finalCfg, serr := applyShareConfig(oldCfg, newCfg, nil, nil)
	if serr != nil {
		return writeShareErr(serr)
	}
	msg := "共享已创建，已同时发布到 Samba 与 WebDAV"
	if id != "" {
		msg = "共享已更新，Samba 与 WebDAV 配置已同步"
	}
	return shareSuccess(finalCfg, msg)
}

func cmdShareDelete(args []string) int {
	id, code, ok := requireString(args, "id")
	if !ok {
		return code
	}
	oldCfg, _, e := loadShareConfig()
	if e != nil {
		return writeErr("share_apply_failed", "读取共享配置："+shareShortErr(e))
	}
	idx := oldCfg.ShareIndexByID(id)
	if idx < 0 {
		return writeErr("share_not_found", "共享不存在或已被删除")
	}
	newCfg := oldCfg
	newCfg.Shares = append([]sharecfg.Share(nil), oldCfg.Shares...)
	newCfg.Shares = append(newCfg.Shares[:idx], newCfg.Shares[idx+1:]...)
	finalCfg, serr := applyShareConfig(oldCfg, newCfg, nil, nil)
	if serr != nil {
		return writeShareErr(serr)
	}
	return shareSuccess(finalCfg, "共享已删除，已从 Samba 与 WebDAV 下架（目录文件保留）")
}

var _ = path.Clean
