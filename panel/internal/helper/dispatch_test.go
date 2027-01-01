package helper

import (
	"io"
	"os"
	"strings"
	"testing"
)

// TestSetupStatusDispatchAllowed 回归：setup-status 必须通过 Run() 外层白名单
// 进入 runLinux，不能返回 unknown_command（否则 /api/setup/status 永远 502）。
func TestSetupStatusDispatchAllowed(t *testing.T) {
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := Run([]string{"setup-status"})
	_ = w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	_ = r.Close()
	s := string(out)
	if strings.Contains(s, "unknown_command") || strings.Contains(s, "未知子命令") {
		t.Fatalf("setup-status rejected by dispatch: code=%d out=%s", code, s)
	}
	if !strings.Contains(s, `"ok":`) {
		t.Fatalf("setup-status produced no JSON result: code=%d out=%s", code, s)
	}
}

// TestSshDispatchAllowed 回归：SSH 管理子命令必须通过 Run() 外层白名单，不能返回 unknown_command。
func TestSshDispatchAllowed(t *testing.T) {
	for _, cmd := range []string{"ssh-status", "ssh-config-set", "ssh-authorized-add", "ssh-authorized-remove", "ssh-service", "ssh-root-password"} {
		old := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		_ = Run([]string{cmd})
		_ = w.Close()
		os.Stdout = old
		out, _ := io.ReadAll(r)
		_ = r.Close()
		s := string(out)
		if strings.Contains(s, "unknown_command") || strings.Contains(s, "未知子命令") {
			t.Fatalf("%s rejected by dispatch: out=%s", cmd, s)
		}
		if !strings.Contains(s, `"ok":`) {
			t.Fatalf("%s produced no JSON result: out=%s", cmd, s)
		}
	}
}

// TestOtaDispatchAllowed 回归：OTA 子命令必须通过 Run() 外层白名单，不能返回 unknown_command。
func TestOtaDispatchAllowed(t *testing.T) {
	for _, cmd := range []string{"ota-status", "ota-arm", "ota-disarm", "ota-reboot", "ota-snapshot", "ota-restore", "ota-kernel-apply", "ota-boot-apply", "ota-data-info", "ota-data-usage", "ota-data-copy", "ota-data-partition"} {
		old := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		_ = Run([]string{cmd})
		_ = w.Close()
		os.Stdout = old
		out, _ := io.ReadAll(r)
		_ = r.Close()
		s := string(out)
		if strings.Contains(s, "unknown_command") || strings.Contains(s, "未知子命令") {
			t.Fatalf("%s rejected by dispatch: out=%s", cmd, s)
		}
		if !strings.Contains(s, `"ok":`) {
			t.Fatalf("%s produced no JSON result: out=%s", cmd, s)
		}
	}
}

// TestNetworkPlatformDispatchAllowed 回归：Phase 0 新增的网络平台化子命令必须通过 Run() 外层白名单。
func TestNetworkPlatformDispatchAllowed(t *testing.T) {
	for _, cmd := range []string{"net-init", "dhcp-set", "dhcp-reconcile"} {
		old := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		_ = Run([]string{cmd})
		_ = w.Close()
		os.Stdout = old
		out, _ := io.ReadAll(r)
		_ = r.Close()
		s := string(out)
		if strings.Contains(s, "unknown_command") || strings.Contains(s, "未知子命令") {
			t.Fatalf("%s rejected by dispatch: out=%s", cmd, s)
		}
		if !strings.Contains(s, `"ok":`) {
			t.Fatalf("%s produced no JSON result: out=%s", cmd, s)
		}
	}
}

// TestShareDispatchAllowed 回归：共享管理子命令必须通过 Run() 外层白名单，不能返回 unknown_command。
func TestShareDispatchAllowed(t *testing.T) {
	for _, cmd := range []string{"share-init", "share-status", "share-settings-set", "share-user-set", "share-user-delete", "share-set", "share-delete"} {
		old := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		_ = Run([]string{cmd})
		_ = w.Close()
		os.Stdout = old
		out, _ := io.ReadAll(r)
		_ = r.Close()
		s := string(out)
		if strings.Contains(s, "unknown_command") || strings.Contains(s, "未知子命令") {
			t.Fatalf("%s rejected by dispatch: out=%s", cmd, s)
		}
		if !strings.Contains(s, `"ok":`) {
			t.Fatalf("%s produced no JSON result: out=%s", cmd, s)
		}
	}
}

func TestOtaValidationHelpers(t *testing.T) {
	good := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if !validSHA256Hex(good) {
		t.Fatal("valid sha rejected")
	}
	if !validSHA256Hex(strings.ToUpper(good)) {
		t.Fatal("uppercase sha rejected")
	}
	for _, bad := range []string{"", "abc", good[:63], good + "0", strings.Repeat("g", 64), " " + good[:63]} {
		if validSHA256Hex(bad) {
			t.Fatalf("invalid sha accepted: %q", bad)
		}
	}
	if v, ok := parsePositiveInt64("12345", 100000); !ok || v != 12345 {
		t.Fatalf("parse positive failed: %d %v", v, ok)
	}
	for _, bad := range []string{"0", "-1", "+1", "1.5", " 12", "12 ", "", "abc", "99999999999999999999999"} {
		if _, ok := parsePositiveInt64(bad, 100000); ok {
			t.Fatalf("invalid int accepted: %q", bad)
		}
	}
	if _, ok := parsePositiveInt64("100001", 100000); ok {
		t.Fatal("over max accepted")
	}
	got := formatOtaPending(otaKindFull, strings.ToUpper(good), 10, strings.ToUpper(good), 20, "")
	want := "kind=full\nsha256=" + good + "\nsize=10\nimg_sha256=" + good + "\nimg_size=20\n"
	if got != want {
		t.Fatalf("formatOtaPending mismatch:\n%s", got)
	}
	gotK := formatOtaPending(otaKindKernel, good, 10, good, 20, "6.12.123-legacy-sunxi")
	if !strings.Contains(gotK, "kind=kernel\n") || !strings.Contains(gotK, "kernel_release=6.12.123-legacy-sunxi\n") {
		t.Fatalf("formatOtaPending kernel mismatch:\n%s", gotK)
	}
}
