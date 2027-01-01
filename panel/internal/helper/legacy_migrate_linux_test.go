//go:build linux

package helper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustWriteLegacyFile(t *testing.T, root, rel, content string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func mustSymlinkLegacy(t *testing.T, root, rel, target string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
}

func legacyExists(root, rel string) bool {
	_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil
}

func legacyRead(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func TestMigrateLegacyFullNamespace(t *testing.T) {
	root := t.TempDir()
	// 新镜像内置单元已存在（完整迁移路径）。
	for _, u := range []string{
		"etc/systemd/system/firerouter-panel.service",
		"etc/systemd/system/firerouter-webdav.service",
		"etc/systemd/system/firerouter-iot.service",
		"etc/systemd/system/firerouter-ap.service",
		"etc/systemd/system/firerouter-mgmt-ip.service",
		"etc/systemd/system/firerouter-setup-dhcp.service",
		"etc/systemd/system/firerouter-relayd-guard.service",
		"etc/systemd/system/firerouter-relayd-guard.timer",
	} {
		mustWriteLegacyFile(t, root, u, "[Unit]\n", 0o644)
	}
	mustWriteLegacyFile(t, root, "etc/firerouter/panel/panel.env", "FIREROUTER_DEFAULT=1\n", 0o640)
	mustWriteLegacyFile(t, root, "etc/cca80-panel/network.json", `{"management_cidr":"192.168.1.253/24","note":"/etc/cca80-panel/x"}`, 0o640)
	mustWriteLegacyFile(t, root, "var/lib/cca80-panel/data.json", `{"admin_password_hash":"keep"}`, 0o600)
	mustWriteLegacyFile(t, root, "etc/cca80/setup-dnsmasq.conf", "dhcp-range=192.168.1.10,192.168.1.100\n", 0o644)
	mustWriteLegacyFile(t, root, "etc/cca80/hostapd.conf", "interface=wlan0\n", 0o600)
	mustWriteLegacyFile(t, root, "etc/default/cca80-relayd", "MGMT_CIDR=192.168.1.253/24\nCCA80_X=1\n", 0o644)
	mustWriteLegacyFile(t, root, "etc/default/cca80-dhcp", "DHCP_ENABLED=1\n", 0o644)
	mustWriteLegacyFile(t, root, "etc/netplan/20-br0-cca80.yaml", "network:\n  version: 2\n", 0o600)
	mustWriteLegacyFile(t, root, "etc/ssh/sshd_config.d/10-cca80-panel.conf", "PasswordAuthentication yes\n", 0o644)
	mustWriteLegacyFile(t, root, "etc/systemd/system/cca80-panel.service", "[Unit]\nDescription=old panel\n", 0o644)
	mustWriteLegacyFile(t, root, "etc/systemd/system/cca80-ap.service", "[Unit]\n", 0o644)
	mustWriteLegacyFile(t, root, "etc/systemd/system/cca80-proxy.service", "[Unit]\nDescription=CCA80 panel proxy\n[Service]\nExecStart=/bin/true run -c /etc/cca80-panel/proxy/config.json\n", 0o644)
	mustSymlinkLegacy(t, root, "etc/systemd/system/multi-user.target.wants/cca80-panel.service", "../cca80-panel.service")
	mustSymlinkLegacy(t, root, "etc/systemd/system/multi-user.target.wants/firerouter-panel.service", "../firerouter-panel.service")
	mustSymlinkLegacy(t, root, "etc/systemd/system/multi-user.target.wants/cca80-ap.service", "../cca80-ap.service")
	mustSymlinkLegacy(t, root, "etc/systemd/system/multi-user.target.wants/cca80-proxy.service", "../cca80-proxy.service")
	mustWriteLegacyFile(t, root, "run/cca80-panel-net.json", `{"pending":true}`, 0o600)

	// IoT 旧命名空间。
	mustWriteLegacyFile(t, root, "etc/cca80-iot/config.json", `{"http_bind":"127.0.0.1","data_dir":"/var/lib/cca80-iot","sso_key_file":"/etc/firerouter/sso.key","ble":{"helper_path":"/usr/local/libexec/cca80-iot-helper"}}`, 0o640)
	mustWriteLegacyFile(t, root, "etc/cca80-iot/environment", "CCA80_IOT_LOG_LEVEL=debug\n", 0o640)
	mustWriteLegacyFile(t, root, "var/lib/cca80-iot/iot.db", "sqlite-data", 0o600)

	res := migrateLegacyAt(root)
	if len(res.Errors) > 0 {
		t.Fatalf("unexpected migration errors: %v", res.Errors)
	}

	// 目录/文件存在且旧配置覆盖新默认。
	if got := legacyRead(t, root, "etc/firerouter/panel/network.json"); !strings.Contains(got, "192.168.1.253/24") {
		t.Fatalf("panel network config not migrated: %q", got)
	}
	if legacyExists(root, "etc/cca80-panel/network.json") {
		t.Fatal("old etc/cca80-panel still exists")
	}
	if got := legacyRead(t, root, "var/lib/firerouter/panel/data.json"); !strings.Contains(got, "keep") {
		t.Fatalf("panel data not migrated: %q", got)
	}
	if got := legacyRead(t, root, "etc/firerouter/setup-dnsmasq.conf"); !strings.Contains(got, "dhcp-range") {
		t.Fatalf("dnsmasq config not migrated: %q", got)
	}
	if got := legacyRead(t, root, "etc/firerouter/relayd.env"); !strings.Contains(got, "FIREROUTER_X=1") {
		t.Fatalf("relayd env not rewritten: %q", got)
	}
	if got := legacyRead(t, root, "etc/netplan/20-firerouter.yaml"); !strings.Contains(got, "version: 2") {
		t.Fatalf("netplan not migrated: %q", got)
	}
	if got := legacyRead(t, root, "etc/firerouter/iot/config.json"); !strings.Contains(got, "/var/lib/firerouter/iot") || !strings.Contains(got, "firerouter-iot-helper") || strings.Contains(got, "cca80") {
		t.Fatalf("iot config not rewritten: %q", got)
	}
	if got := legacyRead(t, root, "var/lib/firerouter/iot/iot.db"); got != "sqlite-data" {
		t.Fatalf("iot db not migrated: %q", got)
	}

	// 旧单元清理与新 wants 链接目标。
	if legacyExists(root, "etc/systemd/system/cca80-panel.service") {
		t.Fatal("old panel unit should be removed")
	}
	if legacyExists(root, "etc/systemd/system/multi-user.target.wants/cca80-panel.service") {
		t.Fatal("old panel wants link should be removed")
	}
	target, err := os.Readlink(filepath.Join(root, "etc/systemd/system/multi-user.target.wants/firerouter-panel.service"))
	if err != nil || target != "../firerouter-panel.service" {
		t.Fatalf("panel wants link target = %q err=%v", target, err)
	}
	target, err = os.Readlink(filepath.Join(root, "etc/systemd/system/multi-user.target.wants/firerouter-ap.service"))
	if err != nil || target != "../firerouter-ap.service" {
		t.Fatalf("ap wants link target = %q err=%v", target, err)
	}
	proxy := legacyRead(t, root, "etc/systemd/system/firerouter-proxy.service")
	if !strings.Contains(proxy, "FireRouter panel proxy") || !strings.Contains(proxy, "/etc/firerouter/panel/proxy/config.json") {
		t.Fatalf("proxy unit not rewritten: %q", proxy)
	}
	if got := legacyRead(t, root, "run/firerouter/panel-net.json"); !strings.Contains(got, "pending") {
		t.Fatalf("runtime net file not migrated: %q", got)
	}
}

func TestMigrateLegacyPartialDeployKeepsIoTAndAP(t *testing.T) {
	root := t.TempDir()
	// 只安装了新 panel/webdav，尚未安装新 iot/ap 单元。
	for _, u := range []string{
		"etc/systemd/system/firerouter-panel.service",
		"etc/systemd/system/firerouter-webdav.service",
	} {
		mustWriteLegacyFile(t, root, u, "[Unit]\n", 0o644)
	}
	mustWriteLegacyFile(t, root, "etc/cca80-panel/network.json", `{"management_cidr":"192.168.1.253/24"}`, 0o640)
	mustWriteLegacyFile(t, root, "etc/systemd/system/cca80-panel.service", "[Unit]\n", 0o644)
	mustWriteLegacyFile(t, root, "etc/systemd/system/cca80-iot.service", "[Unit]\n", 0o644)
	mustWriteLegacyFile(t, root, "etc/systemd/system/cca80-ap.service", "[Unit]\n", 0o644)
	mustSymlinkLegacy(t, root, "etc/systemd/system/multi-user.target.wants/cca80-ap.service", "../cca80-ap.service")
	mustWriteLegacyFile(t, root, "etc/cca80-iot/config.json", `{"data_dir":"/var/lib/cca80-iot"}`, 0o640)
	mustWriteLegacyFile(t, root, "var/lib/cca80-iot/iot.db", "old-db", 0o600)

	res := migrateLegacyAt(root)
	if len(res.Errors) > 0 {
		t.Fatalf("unexpected migration errors: %v", res.Errors)
	}
	if !legacyExists(root, "etc/firerouter/panel/network.json") {
		t.Fatal("panel config should still be migrated")
	}
	if legacyExists(root, "etc/systemd/system/cca80-panel.service") {
		t.Fatal("old panel unit should be removed when new panel unit exists")
	}
	// 新 IoT 未安装：旧配置/数据/单元必须原样保留，避免旧服务重启后缺配置。
	if !legacyExists(root, "etc/cca80-iot/config.json") || !legacyExists(root, "var/lib/cca80-iot/iot.db") {
		t.Fatal("legacy iot config/data should be kept when new iot unit is absent")
	}
	if legacyExists(root, "etc/firerouter/iot/config.json") {
		t.Fatal("iot config should not be moved without new iot install")
	}
	if !legacyExists(root, "etc/systemd/system/cca80-iot.service") {
		t.Fatal("old iot unit should be kept without new iot unit")
	}
	// 新 AP 单元未安装：旧 ap 单元和 wants 链接保持原样。
	if !legacyExists(root, "etc/systemd/system/cca80-ap.service") || !legacyExists(root, "etc/systemd/system/multi-user.target.wants/cca80-ap.service") {
		t.Fatal("legacy ap unit/link should be kept when new ap unit is absent")
	}
}
