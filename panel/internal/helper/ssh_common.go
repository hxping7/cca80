package helper

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SSH 配置与授权公钥管理的纯校验/解析逻辑（跨平台可单测）。
// Linux 下的文件读写与服务操作在 ssh_linux.go。

const (
	SSHManagedConfigPath  = "/etc/ssh/sshd_config.d/10-firerouter-panel.conf"
	SSHAuthorizedKeysPath = "/root/.ssh/authorized_keys"
	SSHMaxKeyInputBytes   = 64 << 10
	SSHMaxKeysPerAdd      = 32
)

var sshFingerprintRe = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

// SSHAuthorizedKey 是返回给前端的公钥摘要（不包含完整公钥体）。
type SSHAuthorizedKey struct {
	Type        string `json:"type"`
	Bits        int    `json:"bits"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment"`
}

// SSHHostFingerprint 是 SSH 主机密钥指纹摘要。
type SSHHostFingerprint struct {
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
}

// SSHStatus 是 helper ssh-status 返回的状态结构。
type SSHStatus struct {
	Supported              bool                 `json:"supported"`
	Service                string               `json:"service"`
	Active                 bool                 `json:"active"`
	Enabled                bool                 `json:"enabled"`
	Port                   int                  `json:"port"`
	PermitRootLogin        string               `json:"permit_root_login"`
	PasswordAuthentication bool                 `json:"password_authentication"`
	PubkeyAuthentication   bool                 `json:"pubkey_authentication"`
	Managed                bool                 `json:"managed"`
	ConfigFile             string               `json:"config_file"`
	RootPasswordSet        bool                 `json:"root_password_set"`
	AuthorizedKeys         []SSHAuthorizedKey   `json:"authorized_keys"`
	HostFingerprints       []SSHHostFingerprint `json:"host_fingerprints"`
	Error                  string               `json:"error,omitempty"`
}

// ValidateSSHPort 校验允许配置的 SSH 端口，并拒绝与面板/本机服务冲突的端口。
func ValidateSSHPort(p int) error {
	if p < 1 || p > 65535 {
		return fmt.Errorf("SSH 端口需在 1–65535 之间")
	}
	switch p {
	case 80:
		return fmt.Errorf("80 端口已被 firerouter 面板占用，请换用其他端口")
	case 1883:
		return fmt.Errorf("1883 端口已被 MQTT 服务占用，请换用其他端口")
	case 8090:
		return fmt.Errorf("8090 端口已被 firerouterIoT 回环 API 占用，请换用其他端口")
	}
	return nil
}

// NormalizeSSHPort 解析并校验 SSH 端口字符串。
func NormalizeSSHPort(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("缺少 SSH 端口")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("SSH 端口必须是十进制整数（1–65535）")
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("SSH 端口非法")
	}
	if err := ValidateSSHPort(n); err != nil {
		return 0, err
	}
	return n, nil
}

// NormalizePermitRootLogin 归一化 PermitRootLogin 取值。
func NormalizePermitRootLogin(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "yes":
		return "yes", nil
	case "no":
		return "no", nil
	case "prohibit-password", "without-password":
		return "prohibit-password", nil
	default:
		return "", fmt.Errorf("PermitRootLogin 仅支持 prohibit-password / yes / no")
	}
}

// ParseSSHBoolArg 严格解析 --xxx true|false 参数值。
func ParseSSHBoolArg(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	default:
		return false, fmt.Errorf("布尔参数仅支持 true/false")
	}
}

// FormatSSHDDropIn 生成面板托管的 sshd_config.d drop-in 配置。
func FormatSSHDDropIn(port int, permitRootLogin string, passwordAuth, pubkeyAuth bool) (string, error) {
	if err := ValidateSSHPort(port); err != nil {
		return "", err
	}
	pr, err := NormalizePermitRootLogin(permitRootLogin)
	if err != nil {
		return "", err
	}
	b := func(v bool) string {
		if v {
			return "yes"
		}
		return "no"
	}
	var sb strings.Builder
	sb.WriteString("# Managed by firerouter panel (/ssh); do not edit manually.\n")
	sb.WriteString(fmt.Sprintf("Port %d\n", port))
	sb.WriteString(fmt.Sprintf("PermitRootLogin %s\n", pr))
	sb.WriteString(fmt.Sprintf("PasswordAuthentication %s\n", b(passwordAuth)))
	sb.WriteString(fmt.Sprintf("PubkeyAuthentication %s\n", b(pubkeyAuth)))
	sb.WriteString("KbdInteractiveAuthentication no\n")
	return sb.String(), nil
}

// ParseSSHDConfigOutput 解析 `sshd -T` 输出（每行 "key value"）。
func ParseSSHDConfigOutput(out string) map[string]string {
	vals := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		fields := strings.Fields(t)
		if len(fields) < 2 {
			continue
		}
		k := strings.ToLower(fields[0])
		if _, exists := vals[k]; exists {
			continue
		}
		vals[k] = strings.Join(fields[1:], " ")
	}
	return vals
}

// ValidateRootPassword 校验将写入 root 的 SSH/串口密码。
func ValidateRootPassword(pw string) error {
	if !utf8.ValidString(pw) {
		return fmt.Errorf("密码包含非法 UTF-8 字符")
	}
	n := utf8.RuneCountInString(pw)
	if n < 8 {
		return fmt.Errorf("root 密码至少 8 位")
	}
	if n > 128 {
		return fmt.Errorf("root 密码不能超过 128 位")
	}
	for _, r := range pw {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("root 密码不能包含控制字符或换行")
		}
	}
	return nil
}

// ValidateSSHKeyFingerprint 校验 SHA256:... 指纹格式。
func ValidateSSHKeyFingerprint(fp string) error {
	if !sshFingerprintRe.MatchString(strings.TrimSpace(fp)) {
		return fmt.Errorf("指纹需为 SHA256: 加 43 位 Base64（无填充）格式")
	}
	return nil
}

type sshKeyKind int

const (
	sshKeyEd25519 sshKeyKind = iota
	sshKeyRSA
	sshKeyECDSA
	sshKeySKEd25519
	sshKeySKECDSA
)

var sshKeyKinds = map[string]sshKeyKind{
	"ssh-ed25519":                        sshKeyEd25519,
	"ssh-rsa":                            sshKeyRSA,
	"ecdsa-sha2-nistp256":                sshKeyECDSA,
	"ecdsa-sha2-nistp384":                sshKeyECDSA,
	"ecdsa-sha2-nistp521":                sshKeyECDSA,
	"sk-ssh-ed25519@openssh.com":         sshKeySKEd25519,
	"sk-ecdsa-sha2-nistp256@openssh.com": sshKeySKECDSA,
}

type parsedSSHKey struct {
	Authorized SSHAuthorizedKey
	KeyType    string
	KeyBase64  string
	Comment    string
	Line       string
}

func readSSHString(blob []byte, off *int) ([]byte, error) {
	if *off+4 > len(blob) {
		return nil, fmt.Errorf("公钥数据截断")
	}
	n := int(binary.BigEndian.Uint32(blob[*off : *off+4]))
	*off += 4
	if n < 0 || n > 16384 || *off+n > len(blob) {
		return nil, fmt.Errorf("公钥字段长度非法")
	}
	out := blob[*off : *off+n]
	*off += n
	return out, nil
}

func mpintBits(b []byte) int {
	// SSH mpint 为正整数时最高位为 1 会在前面补 0x00。
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	if len(b) == 0 {
		return 0
	}
	bits := (len(b)-1)*8 + bitLen8(b[0])
	return bits
}

func bitLen8(v byte) int {
	n := 0
	for v > 0 {
		n++
		v >>= 1
	}
	return n
}

func friendlySSHKeyType(t string) string {
	switch t {
	case "ssh-ed25519":
		return "ED25519"
	case "ssh-rsa":
		return "RSA"
	case "ecdsa-sha2-nistp256":
		return "ECDSA-256"
	case "ecdsa-sha2-nistp384":
		return "ECDSA-384"
	case "ecdsa-sha2-nistp521":
		return "ECDSA-521"
	case "sk-ssh-ed25519@openssh.com":
		return "SK-ED25519"
	case "sk-ecdsa-sha2-nistp256@openssh.com":
		return "SK-ECDSA-256"
	default:
		return strings.ToUpper(t)
	}
}

func sshFingerprint(blob []byte) string {
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

func sanitizeSSHComment(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	runes := []rune(s)
	if len(runes) > 100 {
		s = string(runes[:100])
	}
	return s
}

func parseAuthorizedKey(line string) (parsedSSHKey, error) {
	var out parsedSSHKey
	raw := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
	if raw == "" {
		return out, fmt.Errorf("公钥行为空")
	}
	if strings.HasPrefix(raw, "#") {
		return out, fmt.Errorf("注释行不是公钥")
	}
	fields := strings.Fields(raw)
	if len(fields) < 2 {
		return out, fmt.Errorf("公钥格式非法：需要 “密钥类型 Base64 [注释]”")
	}
	keyType := fields[0]
	kind, ok := sshKeyKinds[keyType]
	if !ok {
		if strings.Contains(keyType, "ssh-") || strings.HasPrefix(keyType, "ecdsa-") {
			return out, fmt.Errorf("不支持的公钥类型: %s", keyType)
		}
		return out, fmt.Errorf("公钥格式非法：应以密钥类型开头（如 ssh-ed25519 AAAA...），不支持带 options 前缀的条目")
	}
	b64 := fields[1]
	blob, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return out, fmt.Errorf("公钥 Base64 解码失败")
	}
	if len(blob) < 4 || len(blob) > 16384 {
		return out, fmt.Errorf("公钥长度非法")
	}
	off := 0
	tb, err := readSSHString(blob, &off)
	if err != nil {
		return out, err
	}
	if string(tb) != keyType {
		return out, fmt.Errorf("公钥内类型与声明类型 %s 不一致", keyType)
	}
	bits := 0
	switch kind {
	case sshKeyEd25519:
		pk, err := readSSHString(blob, &off)
		if err != nil {
			return out, err
		}
		if len(pk) != 32 {
			return out, fmt.Errorf("Ed25519 公钥长度非法")
		}
		bits = 256
	case sshKeySKEd25519:
		pk, err := readSSHString(blob, &off)
		if err != nil {
			return out, err
		}
		if len(pk) != 32 {
			return out, fmt.Errorf("SK-Ed25519 公钥长度非法")
		}
		if _, err := readSSHString(blob, &off); err != nil {
			return out, err
		}
		bits = 256
	case sshKeyRSA:
		e, err := readSSHString(blob, &off)
		if err != nil {
			return out, err
		}
		n, err := readSSHString(blob, &off)
		if err != nil {
			return out, err
		}
		if len(e) == 0 || len(n) == 0 {
			return out, fmt.Errorf("RSA 公钥字段为空")
		}
		bits = mpintBits(n)
		if bits < 512 {
			return out, fmt.Errorf("RSA 公钥位数过小（%d bit）", bits)
		}
	case sshKeyECDSA:
		curve, err := readSSHString(blob, &off)
		if err != nil {
			return out, err
		}
		q, err := readSSHString(blob, &off)
		if err != nil {
			return out, err
		}
		wantCurve := strings.TrimPrefix(keyType, "ecdsa-sha2-")
		if string(curve) != wantCurve || len(q) == 0 {
			return out, fmt.Errorf("ECDSA 公钥曲线或点格式非法")
		}
		switch wantCurve {
		case "nistp256":
			bits = 256
		case "nistp384":
			bits = 384
		case "nistp521":
			bits = 521
		default:
			return out, fmt.Errorf("不支持的 ECDSA 曲线: %s", wantCurve)
		}
	case sshKeySKECDSA:
		curve, err := readSSHString(blob, &off)
		if err != nil {
			return out, err
		}
		q, err := readSSHString(blob, &off)
		if err != nil {
			return out, err
		}
		if _, err := readSSHString(blob, &off); err != nil {
			return out, err
		}
		if string(curve) != "nistp256" || len(q) == 0 {
			return out, fmt.Errorf("SK-ECDSA 公钥格式非法")
		}
		bits = 256
	}
	if off != len(blob) {
		return out, fmt.Errorf("公钥数据末尾存在多余字节")
	}
	comment := sanitizeSSHComment(strings.Join(fields[2:], " "))
	fp := sshFingerprint(blob)
	norm := keyType + " " + b64
	if comment != "" {
		norm += " " + comment
	}
	out = parsedSSHKey{
		Authorized: SSHAuthorizedKey{Type: keyType, Bits: bits, Fingerprint: fp, Comment: comment},
		KeyType:    keyType,
		KeyBase64:  b64,
		Comment:    comment,
		Line:       norm,
	}
	return out, nil
}

// ParseAuthorizedKeyLine 解析并校验单行 OpenSSH 公钥。
func ParseAuthorizedKeyLine(line string) (SSHAuthorizedKey, error) {
	p, err := parseAuthorizedKey(line)
	if err != nil {
		return SSHAuthorizedKey{}, err
	}
	return p.Authorized, nil
}

// ParseAuthorizedKeysContent 列出 authorized_keys 文件内容中的合法公钥（忽略注释/空行/非法行）。
func ParseAuthorizedKeysContent(content string) []SSHAuthorizedKey {
	keys := []SSHAuthorizedKey{}
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		p, err := parseAuthorizedKey(t)
		if err != nil {
			continue
		}
		keys = append(keys, p.Authorized)
	}
	return keys
}

// ParseSSHKeyEntries 解析多行公钥文本（忽略空行和 # 注释行），并限制数量与总长度。
func ParseSSHKeyEntries(text string) ([]parsedSSHKey, error) {
	if len(text) > SSHMaxKeyInputBytes {
		return nil, fmt.Errorf("公钥内容过长（上限 64 KiB）")
	}
	entries := []parsedSSHKey{}
	seen := map[string]bool{}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		t := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		p, err := parseAuthorizedKey(t)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行：%s", i+1, err.Error())
		}
		if seen[p.Authorized.Fingerprint] {
			continue
		}
		seen[p.Authorized.Fingerprint] = true
		entries = append(entries, p)
		if len(entries) > SSHMaxKeysPerAdd {
			return nil, fmt.Errorf("单次最多添加 %d 个公钥", SSHMaxKeysPerAdd)
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("未找到有效公钥（请粘贴 ssh-ed25519 / ssh-rsa / ecdsa-sha2-... 开头的公钥）")
	}
	return entries, nil
}

// ValidateAuthorizedKeysInput 校验多行公钥文本（供面板在调用 helper 前快速返回 400）。
func ValidateAuthorizedKeysInput(text string) error {
	_, err := ParseSSHKeyEntries(text)
	return err
}
