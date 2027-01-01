// Package sharecfg 定义 firerouter 文件共享的统一配置模型与纯校验/渲染逻辑。
//
// 用户在面板「共享管理」中只配置一次：同一批用户（用户名/密码）和共享目录
// （名称/路径/只读或读写权限）同时供 Samba（SMB）与 WebDAV 使用。
// 本包不接触真实系统；Linux 下的文件/用户/服务操作在 internal/helper/share_linux.go，
// WebDAV 服务在 cmd/firerouter-webdav。
package sharecfg

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	ConfigDir            = "/etc/firerouter/shares"
	ConfigPath           = "/etc/firerouter/shares/config.json"
	SambaConfigPath      = "/etc/samba/smb.conf"
	SambaBackupSubdir    = "shares"
	DefaultWebDAVPort    = 8081
	ShareUserGecos       = "firerouter-share"
	ConfigVersion        = 1
	MinPasswordRunes     = 8
	MaxPasswordRunes     = 128
	MaxUsernameLen       = 32
	MaxShareNameLen      = 32
	MaxPathBytes         = 512
	MaxCommentRunes      = 120
	WebDAVUnit           = "firerouter-webdav.service"
	SambaUnit            = "smbd.service"
	passwordIterations   = 100000
	minUsernameLen       = 2
	shareNameRestPattern = `^[a-z0-9][a-z0-9_-]{0,31}$`
)

// Settings 是协议级设置（同时作用于全部共享用户/目录）。
type Settings struct {
	SambaEnabled  bool `json:"samba_enabled"`
	WebDAVEnabled bool `json:"webdav_enabled"`
	WebDAVPort    int  `json:"webdav_port"`
}

// User 是统一共享用户：同一份密码同时用于 Samba 与 WebDAV。
// 配置文件只保存加盐迭代哈希，不保存明文密码。
type User struct {
	Username     string `json:"username"`
	Salt         string `json:"salt"`
	PasswordHash string `json:"password_hash"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// Share 是一个共享目录，同时通过 Samba 和 WebDAV 发布。
// ACL 的 key 为用户名，value 为 "ro"（只读）或 "rw"（读写）。
type Share struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Path      string            `json:"path"`
	Comment   string            `json:"comment,omitempty"`
	ACL       map[string]string `json:"acl"`
	CreatedAt string            `json:"created_at,omitempty"`
	UpdatedAt string            `json:"updated_at,omitempty"`
}

// Config 是 /etc/firerouter/shares/config.json 的完整结构（仅 root 可读）。
type Config struct {
	Version   int      `json:"version"`
	Settings  Settings `json:"settings"`
	Users     []User   `json:"users"`
	Shares    []Share  `json:"shares"`
	UpdatedAt string   `json:"updated_at,omitempty"`
}

// UserStatus 是返回给前端的用户摘要（绝不含盐/哈希）。
type UserStatus struct {
	Username    string `json:"username"`
	PasswordSet bool   `json:"password_set"`
}

// ShareStatus 是返回给前端的共享目录摘要。
type ShareStatus struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Path    string            `json:"path"`
	Comment string            `json:"comment,omitempty"`
	ACL     map[string]string `json:"acl"`
}

// Status 是 helper share-status / 面板 API 的状态结构。
type Status struct {
	SambaSupported  bool          `json:"samba_supported"`
	SambaActive     bool          `json:"samba_active"`
	SambaEnabled    bool          `json:"samba_enabled"`
	WebDAVSupported bool          `json:"webdav_supported"`
	WebDAVActive    bool          `json:"webdav_active"`
	WebDAVEnabled   bool          `json:"webdav_enabled"`
	WebDAVPort      int           `json:"webdav_port"`
	ConfigFile      string        `json:"config_file"`
	Users           []UserStatus  `json:"users"`
	Shares          []ShareStatus `json:"shares"`
	Error           string        `json:"error,omitempty"`
}

// Result 是写操作返回给面板的结果。
type Result struct {
	Status  *Status `json:"status"`
	Message string  `json:"message"`
}

var (
	usernameRe  = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
	shareNameRe = regexp.MustCompile(shareNameRestPattern)
	aclAccess   = map[string]bool{"ro": true, "rw": true}
	// 禁止作为共享用户名的系统/服务账户（同时禁止 systemd-* 前缀）。
	reservedUsernames = map[string]bool{
		"root": true, "admin": true, "administrator": true, "cca80": true, "cca80-iot": true, "firerouter": true, "firerouter-iot": true,
		"nobody": true, "nogroup": true, "daemon": true, "bin": true, "sys": true, "sync": true,
		"games": true, "man": true, "lp": true, "mail": true, "news": true, "uucp": true,
		"proxy": true, "www-data": true, "backup": true, "list": true, "irc": true, "gnats": true,
		"messagebus": true, "sshd": true, "_apt": true, "tss": true, "uuidd": true, "tcpdump": true,
		"usbmux": true, "dnsmasq": true, "avahi": true, "polkitd": true, "rtkit": true, "ntp": true,
		"systemd-network": true, "systemd-timesync": true, "systemd-resolve": true, "systemd-journal-remote": true,
		"systemd-coredump": true, "systemd-oom": true, "dhcpcd": true, "bluetooth": true,
	}
	// 不允许作为共享路径的顶层目录（以及其下所有子路径）。
	deniedPathRoots = []string{
		"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/proc", "/root", "/run",
		"/sbin", "/sys", "/usr", "/var/log", "/var/lib/firerouter/panel", "/var/lib/firerouter/ota",
		"/var/lib/firerouter/iot", "/opt/firerouter/panel", "/var/lib/cca80-panel", "/var/lib/cca80-ota", "/var/lib/cca80-iot", "/opt/cca80-panel",
	}
)

// DefaultConfig 返回初始统一共享配置：默认启用 Samba 与 WebDAV（8081），无用户/共享。
func DefaultConfig() Config {
	return Config{
		Version: ConfigVersion,
		Settings: Settings{
			SambaEnabled:  true,
			WebDAVEnabled: true,
			WebDAVPort:    DefaultWebDAVPort,
		},
		Users:  []User{},
		Shares: []Share{},
	}
}

// NormalizeConfig 规范化配置：版本、空切片、排序、用户名小写、过滤无效 ACL。
func NormalizeConfig(cfg *Config) {
	if cfg.Version < 1 {
		cfg.Version = ConfigVersion
	}
	if cfg.Settings.WebDAVPort == 0 {
		cfg.Settings.WebDAVPort = DefaultWebDAVPort
	}
	if cfg.Users == nil {
		cfg.Users = []User{}
	}
	if cfg.Shares == nil {
		cfg.Shares = []Share{}
	}
	for i := range cfg.Users {
		cfg.Users[i].Username = strings.ToLower(strings.TrimSpace(cfg.Users[i].Username))
	}
	sort.Slice(cfg.Users, func(i, j int) bool { return cfg.Users[i].Username < cfg.Users[j].Username })
	validUsers := map[string]bool{}
	for _, u := range cfg.Users {
		validUsers[u.Username] = true
	}
	for i := range cfg.Shares {
		sh := &cfg.Shares[i]
		sh.Name = strings.ToLower(strings.TrimSpace(sh.Name))
		if sh.ACL == nil {
			sh.ACL = map[string]string{}
		}
		clean := map[string]string{}
		for u, a := range sh.ACL {
			u = strings.ToLower(strings.TrimSpace(u))
			a = strings.ToLower(strings.TrimSpace(a))
			if validUsers[u] && aclAccess[a] {
				clean[u] = a
			}
		}
		sh.ACL = clean
	}
	sort.Slice(cfg.Shares, func(i, j int) bool { return cfg.Shares[i].Name < cfg.Shares[j].Name })
}

// LoadConfigFile 读取配置文件；文件不存在时返回默认配置与 exists=false。
func LoadConfigFile(path string) (cfg Config, exists bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultConfig(), false, nil
		}
		return DefaultConfig(), false, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), true, fmt.Errorf("解析共享配置失败: %w", err)
	}
	NormalizeConfig(&cfg)
	if err := ValidateConfigShape(cfg); err != nil {
		return DefaultConfig(), true, err
	}
	return cfg, true, nil
}

// MarshalConfig 输出带缩进、末尾换行的 JSON。
func MarshalConfig(cfg Config) ([]byte, error) {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// ValidateConfigShape 校验已加载配置的基本字段（防止手工改坏配置后生成危险 smb.conf）。
func ValidateConfigShape(cfg Config) error {
	if err := ValidateWebDAVPort(cfg.Settings.WebDAVPort); err != nil {
		return fmt.Errorf("配置中的 WebDAV 端口非法: %w", err)
	}
	seenUsers := map[string]bool{}
	for _, u := range cfg.Users {
		if err := ValidateUsername(u.Username); err != nil {
			return fmt.Errorf("配置中的用户名 %q 非法: %w", u.Username, err)
		}
		if seenUsers[u.Username] {
			return fmt.Errorf("配置中存在重复用户名 %q", u.Username)
		}
		seenUsers[u.Username] = true
		if u.Salt == "" || !isHexLen(u.PasswordHash, 64) {
			return fmt.Errorf("用户 %q 的密码哈希格式非法", u.Username)
		}
	}
	seenNames := map[string]bool{}
	seenIDs := map[string]bool{}
	for _, sh := range cfg.Shares {
		if _, err := NormalizeShareName(sh.Name); err != nil || sh.Name != strings.ToLower(strings.TrimSpace(sh.Name)) {
			return fmt.Errorf("配置中的共享名称 %q 非法", sh.Name)
		}
		if seenNames[sh.Name] {
			return fmt.Errorf("配置中存在重复共享名称 %q", sh.Name)
		}
		seenNames[sh.Name] = true
		if sh.ID == "" || seenIDs[sh.ID] {
			return fmt.Errorf("共享 %q 的 ID 为空或重复", sh.Name)
		}
		seenIDs[sh.ID] = true
		clean, err := NormalizeSharePath(sh.Path)
		if err != nil || clean != sh.Path {
			return fmt.Errorf("共享 %q 的路径 %q 非法", sh.Name, sh.Path)
		}
		if err := ValidateComment(sh.Comment); err != nil {
			return fmt.Errorf("共享 %q 的备注非法: %w", sh.Name, err)
		}
		for u, a := range sh.ACL {
			if !seenUsers[u] || !aclAccess[a] {
				return fmt.Errorf("共享 %q 的权限项 %q=%q 非法", sh.Name, u, a)
			}
		}
	}
	return nil
}

// NewSalt 生成 16 字节随机盐（hex）。
func NewSalt() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(b)
}

// NewShareID 生成 12 位 hex 的共享 ID。
func NewShareID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// HashPassword 与面板账户一致：随机盐 + 100000 次迭代 SHA-256。
func HashPassword(password, salt string) string {
	h := sha256.Sum256([]byte(salt + ":" + password))
	for i := 0; i < passwordIterations; i++ {
		h = sha256.Sum256(h[:])
	}
	return hex.EncodeToString(h[:])
}

// VerifyPassword 恒定时间校验共享用户密码。
func VerifyPassword(password, salt, want string) bool {
	if salt == "" || len(want) != 64 {
		return false
	}
	return constantTimeEqual(HashPassword(password, salt), want)
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	out := 0
	for i := range a {
		out |= int(a[i] ^ b[i])
	}
	return out == 0
}

func isHexLen(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ValidateUsername 校验规范化后的共享用户名。
func ValidateUsername(username string) error {
	if username == "" {
		return fmt.Errorf("用户名不能为空")
	}
	if len(username) < minUsernameLen || len(username) > MaxUsernameLen {
		return fmt.Errorf("用户名长度需为 %d–%d 位", minUsernameLen, MaxUsernameLen)
	}
	if !usernameRe.MatchString(username) {
		return fmt.Errorf("用户名需以小写字母开头，仅包含小写字母、数字、下划线和连字符")
	}
	if reservedUsernames[username] || strings.HasPrefix(username, "systemd-") || strings.HasPrefix(username, "_") {
		return fmt.Errorf("用户名 %q 为系统保留名称，请换一个用户名", username)
	}
	return nil
}

// NormalizeUsername 去空白、转小写并校验。
func NormalizeUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(raw))
	if err := ValidateUsername(u); err != nil {
		return "", err
	}
	return u, nil
}

// ValidatePassword 校验共享用户密码（8–128 个字符，不允许控制字符）。
func ValidatePassword(pw string) error {
	if !utf8.ValidString(pw) {
		return fmt.Errorf("密码包含非法 UTF-8 字符")
	}
	n := utf8.RuneCountInString(pw)
	if n < MinPasswordRunes {
		return fmt.Errorf("密码至少 %d 位", MinPasswordRunes)
	}
	if n > MaxPasswordRunes {
		return fmt.Errorf("密码不能超过 %d 位", MaxPasswordRunes)
	}
	for _, r := range pw {
		if r == '\n' || r == '\r' || r == 0 || unicode.IsControl(r) {
			return fmt.Errorf("密码不能包含换行或控制字符")
		}
	}
	return nil
}

// NormalizeShareName 转小写、去空白并校验（同时用作 smb.conf 节名和 WebDAV URL 前缀）。
func NormalizeShareName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		return "", fmt.Errorf("共享名称不能为空")
	}
	if len(name) > MaxShareNameLen {
		return "", fmt.Errorf("共享名称不能超过 %d 位", MaxShareNameLen)
	}
	if !shareNameRe.MatchString(name) {
		return "", fmt.Errorf("共享名称仅支持小写字母、数字、-、_（以字母或数字开头，1–%d 位）", MaxShareNameLen)
	}
	switch name {
	case "global", "printers", "homes", "ipc$":
		return "", fmt.Errorf("共享名称 %q 为 Samba 保留名称，请换一个名称", name)
	}
	return name, nil
}

// ValidateWebDAVPort 校验 WebDAV 端口并拒绝已知保留端口。
func ValidateWebDAVPort(p int) error {
	if p < 1 || p > 65535 {
		return fmt.Errorf("WebDAV 端口需为 1–65535 的整数")
	}
	switch p {
	case 22:
		return fmt.Errorf("22 端口为 SSH 默认端口，请换用其他端口")
	case 53, 67, 68, 80, 137, 138, 139, 443, 445, 1883, 1900, 5353, 8090:
		return fmt.Errorf("%d 端口已被本机系统/面板/Samba/MQTT/firerouterIoT 服务占用，请换用其他端口（默认 %d）", p, DefaultWebDAVPort)
	}
	return nil
}

// NormalizeComment 规范化共享备注：单行、最多 120 个字符。
func NormalizeComment(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", " "), "\n", " "))
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > MaxCommentRunes {
		s = string(r[:MaxCommentRunes])
	}
	return s
}

// ValidateComment 校验备注不含控制字符。
func ValidateComment(s string) error {
	if len([]rune(s)) > MaxCommentRunes {
		return fmt.Errorf("备注不能超过 %d 个字符", MaxCommentRunes)
	}
	for _, r := range s {
		if r == '\n' || r == '\r' || r == 0 || unicode.IsControl(r) {
			return fmt.Errorf("备注不能包含换行或控制字符")
		}
	}
	return nil
}

// NormalizeSharePath 规范化并校验共享目录绝对路径。
// 拒绝根目录、系统敏感目录（/etc /usr /boot /proc /sys 等）及其子路径、包含 .. 的路径和换行/控制字符。
func NormalizeSharePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", fmt.Errorf("共享路径不能为空")
	}
	if len(p) > MaxPathBytes {
		return "", fmt.Errorf("共享路径过长（上限 %d 字节）", MaxPathBytes)
	}
	for _, r := range p {
		if r == 0 || r == '\n' || r == '\r' || unicode.IsControl(r) {
			return "", fmt.Errorf("共享路径不能包含换行或控制字符")
		}
	}
	// 生产环境（Linux）只接受 POSIX 绝对路径；Windows 仅用于本地单测/开发，
	// 允许盘符绝对路径，使 sharedav 的 os.Root 行为可以在 Windows 上测试。
	if runtime.GOOS == "windows" && len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		segs := strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
		for _, seg := range segs {
			if seg == ".." {
				return "", fmt.Errorf("共享路径不能包含 .. 路径段")
			}
		}
		clean := filepath.Clean(p)
		if clean == filepath.VolumeName(clean)+`\` {
			return "", fmt.Errorf("不能将整个磁盘根目录设为共享路径")
		}
		return clean, nil
	}
	if !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("共享路径必须是绝对路径（以 / 开头）")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("共享路径不能包含 .. 路径段")
		}
	}
	clean := path.Clean(p)
	if clean == "/" {
		return "", fmt.Errorf("不能将整个根目录 / 设为共享路径")
	}
	for _, deny := range deniedPathRoots {
		if clean == deny || strings.HasPrefix(clean, deny+"/") {
			return "", fmt.Errorf("共享路径不能位于系统目录 %s 下", deny)
		}
	}
	return clean, nil
}

// NormalizeACL 校验并规范化共享权限映射（用户名必须已存在；权限只能是 ro/rw）。
func NormalizeACL(acl map[string]string, users []User) (map[string]string, error) {
	known := map[string]bool{}
	for _, u := range users {
		known[u.Username] = true
	}
	out := map[string]string{}
	for rawUser, rawAccess := range acl {
		u := strings.ToLower(strings.TrimSpace(rawUser))
		a := strings.ToLower(strings.TrimSpace(rawAccess))
		if u == "" {
			continue
		}
		if !known[u] {
			return nil, fmt.Errorf("共享用户 %q 不存在，请先在用户列表中添加", u)
		}
		if !aclAccess[a] {
			return nil, fmt.Errorf("用户 %q 的权限只能为 ro（只读）或 rw（读写）", u)
		}
		out[u] = a
	}
	return out, nil
}

// SortedACLUsers 返回共享中按用户名排序的 ACL 用户名列表。
func SortedACLUsers(acl map[string]string, existing map[string]bool) []string {
	users := make([]string, 0, len(acl))
	for u, a := range acl {
		if existing[u] && aclAccess[a] {
			users = append(users, u)
		}
	}
	sort.Strings(users)
	return users
}

func sanitizeSambaLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == 0 || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// RenderSambaConfig 根据统一配置生成完整的 /etc/samba/smb.conf。
// 读权限由 valid users/只读 + write list 控制；force user = root 保证与 WebDAV（root）
// 创建的文件归属一致，任意共享目录（含 USB 挂载）都能统一读写。
func RenderSambaConfig(cfg Config) string {
	var sb strings.Builder
	sb.WriteString("# Managed by firerouter panel (/shares); DO NOT EDIT MANUALLY.\n")
	sb.WriteString("[global]\n")
	sb.WriteString("   workgroup = WORKGROUP\n")
	sb.WriteString("   server string = firerouter CC-A80\n")
	sb.WriteString("   server role = standalone server\n")
	sb.WriteString("   security = user\n")
	sb.WriteString("   passdb backend = tdbsam\n")
	sb.WriteString("   map to guest = never\n")
	sb.WriteString("   disable netbios = yes\n")
	sb.WriteString("   smb ports = 445\n")
	sb.WriteString("   load printers = no\n")
	sb.WriteString("   printing = bsd\n")
	sb.WriteString("   printcap name = /dev/null\n")
	sb.WriteString("   usershare max shares = 0\n")
	sb.WriteString("   logging = file\n")
	sb.WriteString("   log file = /var/log/samba/log.%m\n")
	sb.WriteString("   max log size = 1000\n")
	sb.WriteString("   server min protocol = SMB2_02\n")
	sb.WriteString("   unix extensions = no\n")
	sb.WriteString("   follow symlinks = no\n")
	sb.WriteString("   wide links = no\n")

	existing := map[string]bool{}
	for _, u := range cfg.Users {
		existing[u.Username] = true
	}
	shares := append([]Share(nil), cfg.Shares...)
	sort.Slice(shares, func(i, j int) bool { return shares[i].Name < shares[j].Name })
	for _, sh := range shares {
		validUsers := SortedACLUsers(sh.ACL, existing)
		if len(validUsers) == 0 {
			continue
		}
		var writers []string
		for _, u := range validUsers {
			if sh.ACL[u] == "rw" {
				writers = append(writers, u)
			}
		}
		sb.WriteString("\n[" + sanitizeSambaLine(sh.Name) + "]\n")
		if c := NormalizeComment(sh.Comment); c != "" {
			sb.WriteString("   comment = " + c + "\n")
		}
		sb.WriteString("   path = " + sanitizeSambaLine(sh.Path) + "\n")
		sb.WriteString("   browseable = yes\n")
		sb.WriteString("   guest ok = no\n")
		sb.WriteString("   read only = yes\n")
		sb.WriteString("   valid users = " + strings.Join(validUsers, ", ") + "\n")
		if len(writers) > 0 {
			sb.WriteString("   write list = " + strings.Join(writers, ", ") + "\n")
		}
		sb.WriteString("   force user = root\n")
		sb.WriteString("   create mask = 0664\n")
		sb.WriteString("   directory mask = 0775\n")
		sb.WriteString("   force create mode = 0664\n")
		sb.WriteString("   force directory mode = 0775\n")
	}
	return sb.String()
}

// UserIndex 返回用户名下标，找不到返回 -1。
func (c *Config) UserIndex(username string) int {
	for i := range c.Users {
		if c.Users[i].Username == username {
			return i
		}
	}
	return -1
}

// ShareIndexByID 返回共享 ID 下标，找不到返回 -1。
func (c *Config) ShareIndexByID(id string) int {
	for i := range c.Shares {
		if c.Shares[i].ID == id {
			return i
		}
	}
	return -1
}

// ShareIndexByName 按规范化后的共享名称查找下标，找不到返回 -1。
func (c *Config) ShareIndexByName(name string) int {
	for i := range c.Shares {
		if c.Shares[i].Name == name {
			return i
		}
	}
	return -1
}

// ActiveWebDAVShares 返回供 WebDAV 服务挂载的共享（ACL 非空）。
func (c Config) ActiveWebDAVShares() []Share {
	var out []Share
	for _, sh := range c.Shares {
		if len(sh.ACL) > 0 {
			out = append(out, sh)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// BuildStatus 由配置与运行时探测结果生成返回给前端的状态（不含密码盐/哈希）。
func BuildStatus(cfg Config, sambaSupported, sambaActive, webdavSupported, webdavActive bool) Status {
	st := Status{
		SambaSupported:  sambaSupported,
		SambaActive:     sambaActive,
		SambaEnabled:    cfg.Settings.SambaEnabled,
		WebDAVSupported: webdavSupported,
		WebDAVActive:    webdavActive,
		WebDAVEnabled:   cfg.Settings.WebDAVEnabled,
		WebDAVPort:      cfg.Settings.WebDAVPort,
		ConfigFile:      ConfigPath,
		Users:           make([]UserStatus, 0, len(cfg.Users)),
		Shares:          make([]ShareStatus, 0, len(cfg.Shares)),
	}
	for _, u := range cfg.Users {
		st.Users = append(st.Users, UserStatus{
			Username:    u.Username,
			PasswordSet: u.Salt != "" && u.PasswordHash != "",
		})
	}
	for _, sh := range cfg.Shares {
		acl := map[string]string{}
		for u, a := range sh.ACL {
			acl[u] = a
		}
		st.Shares = append(st.Shares, ShareStatus{
			ID:      sh.ID,
			Name:    sh.Name,
			Path:    sh.Path,
			Comment: sh.Comment,
			ACL:     acl,
		})
	}
	return st
}
