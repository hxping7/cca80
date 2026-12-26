package helper

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
)

func makeEd25519AuthorizedKey(t *testing.T, comment string) (string, string) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	appendStr := func(dst []byte, b []byte) []byte {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(b)))
		return append(append(dst, n[:]...), b...)
	}
	blob := appendStr(nil, []byte("ssh-ed25519"))
	blob = appendStr(blob, pub)
	line := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
	if comment != "" {
		line += " " + comment
	}
	return line, sshFingerprint(blob)
}

func TestSSHConfigValidationAndFormat(t *testing.T) {
	for _, raw := range []string{"22", "2222", "65535"} {
		p, err := NormalizeSSHPort(raw)
		if err != nil {
			t.Fatalf("port %q rejected: %v", raw, err)
		}
		if p < 1 || p > 65535 {
			t.Fatalf("bad parsed port %d", p)
		}
	}
	for _, raw := range []string{"", "0", "-1", "65536", "abc", "22.0", " 22a", "+22", "80", "1883", "8090"} {
		if _, err := NormalizeSSHPort(raw); err == nil {
			t.Fatalf("bad port %q accepted", raw)
		}
	}
	for _, in := range []string{"yes", "YES", "no", "prohibit-password", "without-password"} {
		if _, err := NormalizePermitRootLogin(in); err != nil {
			t.Fatalf("permit root %q rejected: %v", in, err)
		}
	}
	for _, in := range []string{"", "true", "forced-commands-only", "root"} {
		if _, err := NormalizePermitRootLogin(in); err == nil {
			t.Fatalf("bad permit root %q accepted", in)
		}
	}
	cfg, err := FormatSSHDDropIn(2222, "without-password", false, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Port 2222\n",
		"PermitRootLogin prohibit-password\n",
		"PasswordAuthentication no\n",
		"PubkeyAuthentication yes\n",
		"KbdInteractiveAuthentication no\n",
	} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("drop-in missing %q:\n%s", want, cfg)
		}
	}
}

func TestSSHConfigDumpParse(t *testing.T) {
	out := "port 2222\npermitrootlogin without-password\npasswordauthentication no\npubkeyauthentication yes\nkbdinteractiveauthentication no\nport 22\n"
	m := ParseSSHDConfigOutput(out)
	if m["port"] != "2222" || m["permitrootlogin"] != "without-password" || m["passwordauthentication"] != "no" || m["pubkeyauthentication"] != "yes" {
		t.Fatalf("unexpected parsed dump: %#v", m)
	}
}

func TestSSHRootPasswordValidation(t *testing.T) {
	if err := ValidateRootPassword("Abcd1234"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	if err := ValidateRootPassword("密码Abcd1234"); err != nil {
		t.Fatalf("valid unicode password rejected: %v", err)
	}
	for _, bad := range []string{"", "short1", "1234567", strings.Repeat("a", 129), "abcd\n1234", "abcd\t1234", "abcd\x001234"} {
		if err := ValidateRootPassword(bad); err == nil {
			t.Fatalf("bad password accepted: %q", bad)
		}
	}
}

func TestAuthorizedKeyParseAndValidate(t *testing.T) {
	line, fp := makeEd25519AuthorizedKey(t, "hxp@laptop")
	if err := ValidateSSHKeyFingerprint(fp); err != nil {
		t.Fatalf("generated fingerprint rejected: %v (%s)", err, fp)
	}
	k, err := ParseAuthorizedKeyLine("  " + line + "  ")
	if err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if k.Type != "ssh-ed25519" || k.Bits != 256 || k.Fingerprint != fp || k.Comment != "hxp@laptop" {
		t.Fatalf("unexpected parsed key: %#v", k)
	}
	keys := ParseAuthorizedKeysContent("# comment\n\n" + line + "\ninvalid line\n")
	if len(keys) != 1 || keys[0].Fingerprint != fp {
		t.Fatalf("unexpected listed keys: %#v", keys)
	}
	line2, _ := makeEd25519AuthorizedKey(t, "second")
	if err := ValidateAuthorizedKeysInput(line + "\n\n" + line2 + "\n"); err != nil {
		t.Fatalf("multiline keys rejected: %v", err)
	}
	for _, bad := range []string{
		"", "   \n# only comment\n",
		"ssh-ed25519", "ssh-ed25519 not-base64",
		"command=\"echo hi\" " + line,
		"ssh-unknown AAAAC3NzaC1lZDI1NTE5AAAAIA==",
		"ssh-ed25519 " + base64.StdEncoding.EncodeToString([]byte("not-a-key")),
	} {
		if err := ValidateAuthorizedKeysInput(bad); err == nil {
			t.Fatalf("bad key input accepted: %q", bad)
		}
	}
	for _, bad := range []string{"", "SHA256:short", "sha256:" + fp[7:], "MD5:aa:bb", fp + "="} {
		if err := ValidateSSHKeyFingerprint(bad); err == nil {
			t.Fatalf("bad fingerprint accepted: %q", bad)
		}
	}
}
