package sharecfg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeUsername(t *testing.T) {
	good := map[string]string{
		"alice":     "alice",
		"  Bob_01 ": "bob_01",
		"home-user": "home-user",
		"ab":        "ab",
	}
	for in, want := range good {
		got, err := NormalizeUsername(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeUsername(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{"", "a", "1abc", "-abc", "_svc", "root", "admin", "cca80", "firerouter-iot", "systemd-x", "中文名", "bad name", "UPPER!"}
	for _, in := range bad {
		if _, err := NormalizeUsername(in); err == nil {
			t.Fatalf("NormalizeUsername(%q) accepted, want error", in)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	if err := ValidatePassword("abcd1234"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	if err := ValidatePassword("密码12345678"); err != nil {
		t.Fatalf("unicode password rejected: %v", err)
	}
	for _, bad := range []string{"", "1234567", strings.Repeat("a", 129), "abc\ndefgh", "abc\tdefgh"} {
		if err := ValidatePassword(bad); err == nil {
			t.Fatalf("password %q accepted, want error", bad)
		}
	}
}

func TestNormalizeShareName(t *testing.T) {
	good := map[string]string{
		"Media":     "media",
		" share_1 ": "share_1",
		"a":         "a",
		"my-share":  "my-share",
	}
	for in, want := range good {
		got, err := NormalizeShareName(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeShareName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "bad name", "中文", "-abc", "_abc", "a/b", "a\\b", "global", "printers", "homes", strings.Repeat("a", 33)} {
		if _, err := NormalizeShareName(in); err == nil {
			t.Fatalf("NormalizeShareName(%q) accepted, want error", in)
		}
	}
}

func TestNormalizeSharePath(t *testing.T) {
	good := map[string]string{
		"/srv/shares/media": "/srv/shares/media",
		"/mnt/usb/":         "/mnt/usb",
		"/home/cca80/docs":  "/home/cca80/docs",
	}
	for in, want := range good {
		got, err := NormalizeSharePath(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeSharePath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"", "relative/path", "./srv", "/", "/etc", "/etc/samba", "/usr/local", "/boot", "/proc",
		"/sys", "/dev", "/run", "/root", "/var/lib/firerouter/panel", "/var/lib/firerouter/panel/x",
		"/var/log", "/opt/firerouter/panel", "/srv/../etc", "/srv/a/b/../c", "/srv/bad\npath", "/srv/bad\x00x",
	}
	for _, in := range bad {
		if got, err := NormalizeSharePath(in); err == nil {
			t.Fatalf("NormalizeSharePath(%q) = %q accepted, want error", in, got)
		}
	}
}

func TestValidateWebDAVPort(t *testing.T) {
	if err := ValidateWebDAVPort(8081); err != nil {
		t.Fatalf("8081 rejected: %v", err)
	}
	for _, p := range []int{0, -1, 65536, 22, 80, 139, 445, 1883, 8090} {
		if err := ValidateWebDAVPort(p); err == nil {
			t.Fatalf("port %d accepted, want error", p)
		}
	}
}

func TestPasswordHashVerify(t *testing.T) {
	salt := NewSalt()
	hash := HashPassword("s3cret-pass", salt)
	if len(hash) != 64 || !isHexLen(hash, 64) {
		t.Fatalf("unexpected hash %q", hash)
	}
	if !VerifyPassword("s3cret-pass", salt, hash) {
		t.Fatal("correct password rejected")
	}
	if VerifyPassword("wrong-pass", salt, hash) {
		t.Fatal("wrong password accepted")
	}
	if VerifyPassword("s3cret-pass", "other-salt", hash) {
		t.Fatal("wrong salt accepted")
	}
	if VerifyPassword("s3cret-pass", "", "") {
		t.Fatal("empty hash accepted")
	}
	if HashPassword("s3cret-pass", salt) != hash {
		t.Fatal("hash not deterministic")
	}
}

func sampleConfig() Config {
	salt := NewSalt()
	return Config{
		Version: ConfigVersion,
		Settings: Settings{
			SambaEnabled:  true,
			WebDAVEnabled: true,
			WebDAVPort:    8081,
		},
		Users: []User{
			{Username: "bob", Salt: salt, PasswordHash: HashPassword("bob-pass-123", salt)},
			{Username: "alice", Salt: salt, PasswordHash: HashPassword("alice-pass-123", salt)},
		},
		Shares: []Share{
			{ID: "id-media", Name: "media", Path: "/srv/shares/media", Comment: "影音库", ACL: map[string]string{"bob": "rw", "alice": "ro", "ghost": "rw"}},
			{ID: "id-empty", Name: "empty", Path: "/srv/shares/empty", ACL: map[string]string{}},
			{ID: "id-read", Name: "readonly", Path: "/srv/shares/ro", ACL: map[string]string{"alice": "ro"}},
		},
	}
}

func TestRenderSambaConfig(t *testing.T) {
	cfg := sampleConfig()
	NormalizeConfig(&cfg)
	out := RenderSambaConfig(cfg)
	for _, want := range []string{
		"# Managed by firerouter panel (/shares); DO NOT EDIT MANUALLY.",
		"[global]",
		"security = user",
		"map to guest = never",
		"disable netbios = yes",
		"smb ports = 445",
		"follow symlinks = no",
		"wide links = no",
		"[media]",
		"path = /srv/shares/media",
		"comment = 影音库",
		"read only = yes",
		"valid users = alice, bob",
		"write list = bob",
		"force user = root",
		"create mask = 0664",
		"directory mask = 0775",
		"[readonly]",
		"valid users = alice",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("smb.conf missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ghost") {
		t.Fatalf("smb.conf leaked unknown ACL user:\n%s", out)
	}
	if strings.Contains(out, "[empty]") {
		t.Fatalf("smb.conf should omit ACL-empty share:\n%s", out)
	}
	if strings.Contains(out, "write list = alice") {
		t.Fatalf("read-only user listed as writer:\n%s", out)
	}
	// media 在 readonly 之前（按名称排序）
	if strings.Index(out, "[media]") > strings.Index(out, "[readonly]") {
		t.Fatalf("shares not sorted by name:\n%s", out)
	}
	if strings.Contains(out, "write list") && strings.Count(out, "write list = ") != 1 {
		t.Fatalf("unexpected write list count:\n%s", out)
	}
}

func TestBuildStatusNoSecrets(t *testing.T) {
	cfg := sampleConfig()
	NormalizeConfig(&cfg)
	st := BuildStatus(cfg, true, true, true, false)
	if !st.SambaSupported || !st.SambaActive || !st.WebDAVSupported || st.WebDAVActive {
		t.Fatalf("unexpected runtime flags: %+v", st)
	}
	if len(st.Users) != 2 || st.Users[0].Username != "alice" || !st.Users[0].PasswordSet {
		t.Fatalf("unexpected users: %+v", st.Users)
	}
	if len(st.Shares) != 3 {
		t.Fatalf("unexpected shares: %+v", st.Shares)
	}
	for _, sh := range st.Shares {
		if sh.Name == "media" {
			if len(sh.ACL) != 2 || sh.ACL["alice"] != "ro" || sh.ACL["bob"] != "rw" {
				t.Fatalf("unexpected media ACL: %+v", sh.ACL)
			}
		}
	}
	if st.Users == nil || st.Shares == nil {
		t.Fatal("status slices must be non-nil")
	}
}

func TestLoadConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg, exists, err := LoadConfigFile(path)
	if err != nil || exists {
		t.Fatalf("missing file: exists=%v err=%v", exists, err)
	}
	if !cfg.Settings.SambaEnabled || !cfg.Settings.WebDAVEnabled || cfg.Settings.WebDAVPort != 8081 || len(cfg.Users) != 0 {
		t.Fatalf("unexpected default config: %+v", cfg)
	}
	cfg = sampleConfig()
	NormalizeConfig(&cfg)
	data, err := MarshalConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, exists, err := LoadConfigFile(path)
	if err != nil || !exists {
		t.Fatalf("load saved config: exists=%v err=%v", exists, err)
	}
	if len(loaded.Users) != 2 || len(loaded.Shares) != 3 {
		t.Fatalf("unexpected loaded config: %+v", loaded)
	}
	if strings.Contains(string(data), "bob-pass-123") || strings.Contains(string(data), "alice-pass-123") {
		t.Fatal("plaintext password persisted in config")
	}
	// 损坏配置不能被静默忽略
	if err := os.WriteFile(path, []byte("{bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadConfigFile(path); err == nil {
		t.Fatal("malformed config accepted")
	}
	// 危险路径必须拒绝
	bad := cfg
	bad.Shares = []Share{{ID: "x", Name: "etc", Path: "/etc", ACL: map[string]string{}}}
	data, _ = MarshalConfig(bad)
	os.WriteFile(path, data, 0600)
	if _, _, err := LoadConfigFile(path); err == nil {
		t.Fatal("config containing /etc share accepted")
	}
}

func TestNormalizeACLAndDeleteFiltering(t *testing.T) {
	cfg := sampleConfig()
	NormalizeConfig(&cfg)
	acl, err := NormalizeACL(map[string]string{"Alice": "RW", "bob": " ro "}, cfg.Users)
	if err != nil {
		t.Fatalf("valid ACL rejected: %v", err)
	}
	if acl["alice"] != "rw" || acl["bob"] != "ro" {
		t.Fatalf("ACL not normalized: %+v", acl)
	}
	if _, err := NormalizeACL(map[string]string{"carol": "rw"}, cfg.Users); err == nil {
		t.Fatal("ACL with unknown user accepted")
	}
	if _, err := NormalizeACL(map[string]string{"alice": "admin"}, cfg.Users); err == nil {
		t.Fatal("ACL with invalid access accepted")
	}
	if SortedACLUsers(map[string]string{"bob": "rw", "alice": "ro", "ghost": "rw"}, map[string]bool{"alice": true, "bob": true})[0] != "alice" {
		t.Fatal("SortedACLUsers not sorted/filtered")
	}
}

func TestValidateConfigShape(t *testing.T) {
	cfg := sampleConfig()
	NormalizeConfig(&cfg)
	if err := ValidateConfigShape(cfg); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	bad := cfg
	bad.Shares = append([]Share(nil), cfg.Shares...)
	bad.Shares[0].Name = "Media"
	if err := ValidateConfigShape(bad); err == nil {
		t.Fatal("non-normalized share name accepted")
	}
	bad = cfg
	bad.Users = append([]User(nil), cfg.Users...)
	bad.Users[0].PasswordHash = "deadbeef"
	if err := ValidateConfigShape(bad); err == nil {
		t.Fatal("short password hash accepted")
	}
}
