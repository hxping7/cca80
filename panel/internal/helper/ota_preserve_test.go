package helper

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func otaTestWrite(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func otaTestRead(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func otaTestNotExist(t *testing.T, root, rel string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
		t.Fatalf("%s should not exist, err=%v", rel, err)
	}
}

func otaTestSymlinkOrSkip(t *testing.T, target, link string) bool {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		_ = os.Remove(link)
		t.Logf("skip symlink assertion on this platform: %v", err)
		return false
	}
	return true
}

func TestOtaPreserveSnapshotRestore(t *testing.T) {
	oldRoot := t.TempDir()
	newRoot := t.TempDir()
	tmp := t.TempDir()
	archive := filepath.Join(tmp, "config.tar.gz")

	// --- 旧系统：用户配置 + 共享用户 + Samba passdb + IoT DB ---
	otaTestWrite(t, oldRoot, "etc/netplan/20-firerouter.yaml", "network:\n  version: 2\n  # old wifi\n")
	otaTestWrite(t, oldRoot, "etc/netplan/old-wifi.yaml", "old: yes\n")
	otaTestWrite(t, oldRoot, "etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf", "[Address]\nAddress=192.168.10.253/24\nLabel=br0:1\n")
	otaTestWrite(t, oldRoot, "etc/systemd/network/10-netplan-wlan0.network.d/10-promisc.conf", "[Link]\nPromiscuous=yes\n")
	otaTestWrite(t, oldRoot, "etc/firerouter/panel/network.json", `{"management_cidr":"192.168.10.253/24"}`)
	otaTestWrite(t, oldRoot, "etc/firerouter/relayd.env", "MGMT_IP=192.168.10.253\n")
	otaTestWrite(t, oldRoot, "etc/firerouter/dhcp.env", "DHCP_ENABLED=1\n")
	otaTestWrite(t, oldRoot, "etc/firerouter/setup-dnsmasq.conf", "interface=br0\n")
	otaTestWrite(t, oldRoot, "etc/firerouter/panel/proxy/config.json", `{"outbounds":[]}`)
	otaTestWrite(t, oldRoot, "var/lib/firerouter/panel/data.json", `{"admin_password_hash":"oldhash"}`)
	otaTestWrite(t, oldRoot, "var/lib/firerouter/panel/setup-done", "2026-12-27T00:00:00Z\n")
	otaTestWrite(t, oldRoot, "etc/firerouter/shares/config.json", `{"users":[{"username":"alice"}]}`)
	otaTestWrite(t, oldRoot, "etc/samba/smb.conf", "# old managed smb.conf\n[global]\n")
	otaTestWrite(t, oldRoot, "var/lib/samba/private/passdb.tdb", "OLD-PASSDB")
	otaTestWrite(t, oldRoot, "var/lib/samba/private/secrets.tdb", "OLD-SECRETS")
	otaTestWrite(t, oldRoot, "etc/firerouter/iot/config.json", `{"http_port":8090,"old":true}`)
	otaTestWrite(t, oldRoot, "var/lib/firerouter/iot/iot.db", "OLD-IOT-DB")
	otaTestWrite(t, oldRoot, "var/lib/firerouter/iot/iot.db-wal", "OLD-IOT-WAL")
	otaTestWrite(t, oldRoot, "var/lib/bluetooth/adapter1/info", "Name=OldSpeaker\n")
	otaTestWrite(t, oldRoot, "root/.ssh/authorized_keys", "ssh-ed25519 AAAAold cca80\n")
	otaTestWrite(t, oldRoot, "etc/ssh/sshd_config.d/10-firerouter-panel.conf", "Port 2222\nPermitRootLogin yes\n")
	otaTestWrite(t, oldRoot, "etc/hostname", "cubieboard4\n")
	otaTestWrite(t, oldRoot, "etc/hosts", "127.0.0.1 localhost cubieboard4\n")
	otaTestWrite(t, oldRoot, "etc/timezone", "Asia/Shanghai\n")
	otaTestWrite(t, oldRoot, "etc/systemd/system/firerouter-proxy.service", "[Unit]\nDescription=old proxy\n")
	otaTestWrite(t, oldRoot, "usr/local/bin/sing-box", "OLD-SINGBOX-BIN")

	// 账号数据库：旧系统 root 口令 + 共享用户 alice/bob；新系统新增 newsvc 服务账户。
	oldPasswd := "root:x:0:0:root:/root:/bin/bash\n" +
		"cca80:x:997:982::/var/lib/firerouter/panel:/usr/sbin/nologin\n" +
		"alice:x:1000:1000:firerouter-share:/home/alice:/usr/sbin/nologin\n" +
		"bob:x:1001:1001:firerouter-share:/home/bob:/usr/sbin/nologin\n"
	newPasswd := "root:x:0:0:root:/root:/bin/bash\n" +
		"cca80:x:997:982::/var/lib/firerouter/panel:/usr/sbin/nologin\n" +
		"newsvc:x:996:996::/var/lib/newsvc:/usr/sbin/nologin\n"
	oldShadow := "root:$6$oldroot$HASH:20000:0:99999:7:::\n" +
		"cca80:!:20000::::::\n" +
		"alice:$6$alice$HASH:20000:0:99999:7:::\n" +
		"bob:$6$bob$HASH:20000:0:99999:7:::\n"
	newShadow := "root:$6$newroot$HASH:20000:0:99999:7:::\n" +
		"cca80:!:20000::::::\n" +
		"newsvc:!:20000::::::\n"
	oldGroup := "root:x:0:\ncca80:x:982:\nalice:x:1000:\nbob:x:1001:\n"
	newGroup := "root:x:0:\ncca80:x:982:\nnewsvc:x:996:\n"
	oldGshadow := "root:*::\ncca80:!::\nalice:!::\nbob:!::\n"
	newGshadow := "root:*::\ncca80:!::\nnewsvc:!::\n"
	otaTestWrite(t, oldRoot, "etc/passwd", oldPasswd)
	otaTestWrite(t, oldRoot, "etc/shadow", oldShadow)
	otaTestWrite(t, oldRoot, "etc/group", oldGroup)
	otaTestWrite(t, oldRoot, "etc/gshadow", oldGshadow)

	// 旧系统的符号链接（部分平台无权限时跳过对应断言）。
	_ = os.MkdirAll(filepath.Join(oldRoot, "etc", "systemd", "system", "multi-user.target.wants"), 0o755)
	symlinks := map[string]string{}
	if otaTestSymlinkOrSkip(t, "/usr/share/zoneinfo/Asia/Shanghai", filepath.Join(oldRoot, "etc", "localtime")) {
		symlinks["etc/localtime"] = "/usr/share/zoneinfo/Asia/Shanghai"
	}
	if otaTestSymlinkOrSkip(t, "/etc/systemd/system/firerouter-proxy.service", filepath.Join(oldRoot, "etc", "systemd", "system", "multi-user.target.wants", "firerouter-proxy.service")) {
		symlinks["etc/systemd/system/multi-user.target.wants/firerouter-proxy.service"] = "/etc/systemd/system/firerouter-proxy.service"
	}

	// --- 新镜像默认配置（应被旧配置覆盖或保留不相关默认文件）---
	otaTestWrite(t, newRoot, "etc/netplan/20-firerouter.yaml", "network:\n  version: 2\n  # generic new default\n")
	otaTestWrite(t, newRoot, "etc/netplan/99-new-default.yaml", "new-default: true\n")
	otaTestWrite(t, newRoot, "etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf", "[Address]\nAddress=192.168.1.253/24\nLabel=br0:1\n")
	otaTestWrite(t, newRoot, "etc/firerouter/panel/network.json", `{"management_cidr":"192.168.1.253/24"}`)
	otaTestWrite(t, newRoot, "etc/firerouter/panel/panel.env", "FIREROUTER_ADDR=0.0.0.0:80\n")
	otaTestWrite(t, newRoot, "etc/firerouter/sso.key", "NEW-SSO-KEY\n")
	otaTestWrite(t, newRoot, "etc/firerouter/ota/initrd-ready", "new-initrd\n")
	otaTestWrite(t, newRoot, "etc/firerouter/relayd.env", "MGMT_IP=192.168.1.253\n")
	otaTestWrite(t, newRoot, "etc/firerouter/dhcp.env", "DHCP_ENABLED=1\n# new\n")
	otaTestWrite(t, newRoot, "etc/firerouter/setup-dnsmasq.conf", "interface=br0\n# new\n")
	otaTestWrite(t, newRoot, "var/lib/firerouter/panel/data.json", `{"admin_password_hash":"newhash"}`)
	otaTestWrite(t, newRoot, "etc/firerouter/shares/config.json", `{"users":[]}`)
	otaTestWrite(t, newRoot, "etc/samba/smb.conf", "# new default\n")
	otaTestWrite(t, newRoot, "var/lib/samba/private/new-placeholder", "new")
	otaTestWrite(t, newRoot, "etc/firerouter/iot/config.json", `{"http_port":8090,"new":true}`)
	otaTestWrite(t, newRoot, "var/lib/firerouter/iot/new-placeholder", "new")
	if err := os.MkdirAll(filepath.Join(newRoot, "var/lib/bluetooth"), 0o755); err != nil {
		t.Fatal(err)
	}
	otaTestWrite(t, newRoot, "etc/passwd", newPasswd)
	otaTestWrite(t, newRoot, "etc/shadow", newShadow)
	otaTestWrite(t, newRoot, "etc/group", newGroup)
	otaTestWrite(t, newRoot, "etc/gshadow", newGshadow)
	otaTestWrite(t, newRoot, "etc/hostname", "generic\n")
	otaTestWrite(t, newRoot, "etc/systemd/system/multi-user.target.wants/firerouter-panel.service", "existing want\n")

	stats, err := otaSnapshotConfig(oldRoot, archive)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if stats.Files < 15 || stats.Bytes <= 0 {
		t.Fatalf("unexpected snapshot stats: %+v", stats)
	}
	if fi, err := os.Stat(archive); err != nil || fi.Size() == 0 {
		t.Fatalf("archive not created: %v", err)
	}

	res := OtaRestoreConfig(newRoot, archive)
	if res.Status != "ok" {
		t.Fatalf("restore failed: %+v", res)
	}
	if !res.AccountsMerged {
		t.Fatalf("accounts should be merged: %+v", res)
	}
	if res.RestoredFiles < 15 {
		t.Fatalf("unexpected restored count: %+v", res)
	}

	// 目录替换 / 文件回写
	if got := otaTestRead(t, newRoot, "etc/netplan/20-firerouter.yaml"); !strings.Contains(got, "old wifi") {
		t.Fatalf("old netplan not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/netplan/old-wifi.yaml"); !strings.Contains(got, "old: yes") {
		t.Fatalf("old extra netplan not restored: %q", got)
	}
	otaTestNotExist(t, newRoot, "etc/netplan/99-new-default.yaml")
	if got := otaTestRead(t, newRoot, "etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf"); !strings.Contains(got, "192.168.10.253/24") {
		t.Fatalf("mgmt label not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/panel/network.json"); !strings.Contains(got, "192.168.10.253/24") {
		t.Fatalf("network.json not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "var/lib/firerouter/panel/data.json"); !strings.Contains(got, "oldhash") {
		t.Fatalf("data.json not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "var/lib/firerouter/panel/setup-done"); !strings.Contains(got, "2026-12-27") {
		t.Fatalf("setup-done not restored: %q", got)
	}
	// 不在白名单的新镜像文件必须保留
	if got := otaTestRead(t, newRoot, "etc/firerouter/panel/panel.env"); !strings.Contains(got, "FIREROUTER_ADDR") {
		t.Fatalf("panel.env should be kept from new image: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/sso.key"); got != "NEW-SSO-KEY\n" {
		t.Fatalf("sso.key should be kept from new image: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/ota/initrd-ready"); got != "new-initrd\n" {
		t.Fatalf("initrd-ready should be kept: %q", got)
	}
	// IoT / Samba / 蓝牙 / SSH / 代理
	if got := otaTestRead(t, newRoot, "var/lib/firerouter/iot/iot.db"); got != "OLD-IOT-DB" {
		t.Fatalf("iot.db not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "var/lib/firerouter/iot/iot.db-wal"); got != "OLD-IOT-WAL" {
		t.Fatalf("iot.db-wal not restored: %q", got)
	}
	otaTestNotExist(t, newRoot, "var/lib/firerouter/iot/new-placeholder")
	if got := otaTestRead(t, newRoot, "var/lib/samba/private/passdb.tdb"); got != "OLD-PASSDB" {
		t.Fatalf("passdb.tdb not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "var/lib/samba/private/secrets.tdb"); got != "OLD-SECRETS" {
		t.Fatalf("secrets.tdb not restored: %q", got)
	}
	otaTestNotExist(t, newRoot, "var/lib/samba/private/new-placeholder")
	if got := otaTestRead(t, newRoot, "var/lib/bluetooth/adapter1/info"); !strings.Contains(got, "OldSpeaker") {
		t.Fatalf("bluetooth pairing not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "root/.ssh/authorized_keys"); !strings.Contains(got, "AAAAold") {
		t.Fatalf("authorized_keys not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/ssh/sshd_config.d/10-firerouter-panel.conf"); !strings.Contains(got, "Port 2222") {
		t.Fatalf("ssh dropin not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/panel/proxy/config.json"); !strings.Contains(got, "outbounds") {
		t.Fatalf("proxy config not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "usr/local/bin/sing-box"); got != "OLD-SINGBOX-BIN" {
		t.Fatalf("sing-box binary not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/systemd/system/firerouter-proxy.service"); !strings.Contains(got, "old proxy") {
		t.Fatalf("proxy unit not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/systemd/system/multi-user.target.wants/firerouter-panel.service"); got != "existing want\n" {
		t.Fatalf("unrelated wants entry changed: %q", got)
	}
	for rel, want := range symlinks {
		got, err := os.Readlink(filepath.Join(newRoot, filepath.FromSlash(rel)))
		if err != nil || got != want {
			t.Fatalf("symlink %s not restored: got=%q err=%v", rel, got, err)
		}
	}

	// 账号表合并结果
	mergedPasswd := otaTestRead(t, newRoot, "etc/passwd")
	rootLines := 0
	for _, ln := range otaSplitLines([]byte(mergedPasswd)) {
		if otaLineKey(ln) == "root" {
			rootLines++
		}
	}
	if rootLines != 1 || !strings.Contains(mergedPasswd, "newsvc:") ||
		!strings.Contains(mergedPasswd, "alice:x:1000:1000:firerouter-share:") || !strings.Contains(mergedPasswd, "bob:x:1001:") {
		t.Fatalf("passwd merge wrong:\n%s", mergedPasswd)
	}
	mergedShadow := otaTestRead(t, newRoot, "etc/shadow")
	if !strings.Contains(mergedShadow, "root:$6$oldroot$HASH:") || strings.Contains(mergedShadow, "newroot") ||
		!strings.Contains(mergedShadow, "newsvc:!") || !strings.Contains(mergedShadow, "alice:$6$alice$HASH") {
		t.Fatalf("shadow merge wrong:\n%s", mergedShadow)
	}
	mergedGroup := otaTestRead(t, newRoot, "etc/group")
	if !strings.Contains(mergedGroup, "newsvc:x:996:") || !strings.Contains(mergedGroup, "alice:x:1000:") || !strings.Contains(mergedGroup, "bob:x:1001:") {
		t.Fatalf("group merge wrong:\n%s", mergedGroup)
	}
	mergedGshadow := otaTestRead(t, newRoot, "etc/gshadow")
	if !strings.Contains(mergedGshadow, "newsvc:!::") || !strings.Contains(mergedGshadow, "alice:!::") {
		t.Fatalf("gshadow merge wrong:\n%s", mergedGshadow)
	}

	// 结果文件
	rawResult := otaTestRead(t, newRoot, otaRestoreResultRel)
	var persisted OtaRestoreResult
	if err := json.Unmarshal([]byte(rawResult), &persisted); err != nil {
		t.Fatalf("restore result json invalid: %v\n%s", err, rawResult)
	}
	if persisted.Status != "ok" || persisted.Time == "" || !persisted.AccountsMerged {
		t.Fatalf("unexpected persisted result: %+v", persisted)
	}

	// 幂等：重复恢复到同一 root 不应重复追加账号
	res2 := OtaRestoreConfig(newRoot, archive)
	if res2.Status != "ok" {
		t.Fatalf("second restore failed: %+v", res2)
	}
	mergedPasswd2 := otaTestRead(t, newRoot, "etc/passwd")
	if strings.Count(mergedPasswd2, "alice:x:1000:1000:") != 1 || strings.Count(mergedPasswd2, "newsvc:x:996:") != 1 || strings.Count(mergedPasswd2, "root:x:0:0:") != 1 {
		t.Fatalf("second restore duplicated entries:\n%s", mergedPasswd2)
	}
}

func TestOtaRestoreRejectsBadArchives(t *testing.T) {
	root := t.TempDir()
	otaTestWrite(t, root, "etc/passwd", "root:x:0:0:root:/root:/bin/bash\n")

	// 非法 gzip
	bad := filepath.Join(t.TempDir(), "bad.tar.gz")
	if err := os.WriteFile(bad, []byte("not gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := OtaRestoreConfig(root, bad)
	if res.Status != "failed" || res.Error == "" {
		t.Fatalf("expected failed for non-gzip, got %+v", res)
	}

	// 路径穿越条目
	evil := filepath.Join(t.TempDir(), "evil.tar.gz")
	f, err := os.Create(evil)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	manifest, _ := json.Marshal(otaPreserveManifest{Version: otaPreserveVersion, CreatedAt: time.Now().UTC().Format(time.RFC3339)})
	entries := []struct {
		name string
		body []byte
	}{
		{otaSnapshotManifestEntry, manifest},
		{"../evil.txt", []byte("pwn")},
	}
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	parentEvil := filepath.Join(filepath.Dir(root), "evil.txt")
	_ = os.Remove(parentEvil)
	res = OtaRestoreConfig(root, evil)
	if res.Status != "failed" || !strings.Contains(res.Error, "非法路径") {
		t.Fatalf("expected path traversal failure, got %+v", res)
	}
	if _, err := os.Stat(parentEvil); err == nil {
		t.Fatalf("path traversal wrote outside root")
	}
}

func TestOtaSnapshotMissingOptional(t *testing.T) {
	oldRoot := t.TempDir()
	otaTestWrite(t, oldRoot, "etc/passwd", "root:x:0:0:root:/root:/bin/bash\n")
	archive := filepath.Join(t.TempDir(), "cfg.tar.gz")
	stats, err := otaSnapshotConfig(oldRoot, archive)
	if err != nil {
		t.Fatalf("snapshot minimal root: %v", err)
	}
	if stats.Files != 1 {
		t.Fatalf("expected only passwd captured, got %+v", stats)
	}
	// 确认归档可正常读取并使用内存中的 gzip 完整性校验
	if fi, err := os.Stat(archive); err != nil || fi.Size() == 0 {
		t.Fatalf("archive missing: %v", err)
	}
	raw, err := os.ReadFile(archive)
	if err != nil || !bytes.HasPrefix(raw, []byte{0x1f, 0x8b}) {
		t.Fatalf("archive is not gzip")
	}
}

func TestOtaSnapshotMapsLegacyNamespace(t *testing.T) {
	oldRoot := t.TempDir()
	newRoot := t.TempDir()
	archive := filepath.Join(t.TempDir(), "legacy-cfg.tar.gz")
	// 旧系统：只有 cca80-* 路径（热部署新版 helper 后从旧系统发起 OTA 的场景）。
	otaTestWrite(t, oldRoot, "etc/cca80-panel/network.json", `{"management_cidr":"192.168.10.253/24"}`)
	otaTestWrite(t, oldRoot, "etc/cca80-panel/proxy/config.json", `{"outbounds":[]}`)
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/data.json", `{"admin_password_hash":"oldhash"}`)
	otaTestWrite(t, oldRoot, "etc/default/cca80-relayd", "MGMT_IP=192.168.10.253\n")
	otaTestWrite(t, oldRoot, "etc/default/cca80-dhcp", "DHCP_ENABLED=1\n")
	otaTestWrite(t, oldRoot, "etc/cca80/setup-dnsmasq.conf", "interface=br0\n")
	otaTestWrite(t, oldRoot, "etc/cca80/hostapd.conf", "interface=wlan0\n")
	otaTestWrite(t, oldRoot, "etc/cca80-shares/config.json", `{"users":[{"username":"alice"}]}`)
	otaTestWrite(t, oldRoot, "etc/ssh/sshd_config.d/10-cca80-panel.conf", "Port 2222\n")
	otaTestWrite(t, oldRoot, "etc/cca80-iot/config.json", `{"data_dir":"/var/lib/cca80-iot"}`)
	otaTestWrite(t, oldRoot, "var/lib/cca80-iot/iot.db", "OLD-IOT-DB")
	otaTestWrite(t, oldRoot, "etc/systemd/system/cca80-proxy.service", "[Unit]\nDescription=CCA80 panel proxy\n")
	_ = os.MkdirAll(filepath.Join(oldRoot, "etc/systemd/system/multi-user.target.wants"), 0o755)
	symlinkOK := otaTestSymlinkOrSkip(t,
		"../cca80-proxy.service",
		filepath.Join(oldRoot, "etc/systemd/system/multi-user.target.wants/cca80-proxy.service"))

	stats, err := otaSnapshotConfig(oldRoot, archive)
	if err != nil {
		t.Fatalf("snapshot legacy root: %v", err)
	}
	if stats.Files < 8 {
		t.Fatalf("legacy snapshot captured too few files: %+v", stats)
	}

	// 新镜像默认值。
	otaTestWrite(t, newRoot, "etc/firerouter/panel/network.json", `{"management_cidr":"192.168.1.253/24"}`)
	otaTestWrite(t, newRoot, "var/lib/firerouter/panel/data.json", `{"admin_password_hash":"newhash"}`)
	otaTestWrite(t, newRoot, "etc/firerouter/iot/config.json", `{"data_dir":"/var/lib/firerouter/iot","new":true}`)
	otaTestWrite(t, newRoot, "var/lib/firerouter/iot/new-placeholder", "new")

	res := OtaRestoreConfig(newRoot, archive)
	if res.Status != "ok" {
		t.Fatalf("restore legacy archive failed: %+v", res)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/panel/network.json"); !strings.Contains(got, "192.168.10.253/24") {
		t.Fatalf("legacy network.json not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/panel/proxy/config.json"); !strings.Contains(got, "outbounds") {
		t.Fatalf("legacy proxy config not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "var/lib/firerouter/panel/data.json"); !strings.Contains(got, "oldhash") {
		t.Fatalf("legacy data.json not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/relayd.env"); !strings.Contains(got, "192.168.10.253") {
		t.Fatalf("legacy relayd env not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/dhcp.env"); !strings.Contains(got, "DHCP_ENABLED=1") {
		t.Fatalf("legacy dhcp env not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/setup-dnsmasq.conf"); !strings.Contains(got, "interface=br0") {
		t.Fatalf("legacy dnsmasq conf not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/hostapd.conf"); !strings.Contains(got, "interface=wlan0") {
		t.Fatalf("legacy hostapd conf not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/shares/config.json"); !strings.Contains(got, "alice") {
		t.Fatalf("legacy shares config not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/ssh/sshd_config.d/10-firerouter-panel.conf"); !strings.Contains(got, "Port 2222") {
		t.Fatalf("legacy sshd drop-in not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/iot/config.json"); !strings.Contains(got, "cca80-iot") {
		t.Fatalf("legacy iot config not mapped: %q", got)
	}
	if got := otaTestRead(t, newRoot, "var/lib/firerouter/iot/iot.db"); got != "OLD-IOT-DB" {
		t.Fatalf("legacy iot db not mapped: %q", got)
	}
	otaTestNotExist(t, newRoot, "var/lib/firerouter/iot/new-placeholder")
	if got := otaTestRead(t, newRoot, "etc/systemd/system/firerouter-proxy.service"); !strings.Contains(got, "CCA80 panel proxy") {
		t.Fatalf("legacy proxy unit not mapped: %q", got)
	}
	if symlinkOK {
		target, err := os.Readlink(filepath.Join(newRoot, "etc/systemd/system/multi-user.target.wants/firerouter-proxy.service"))
		if err != nil || target != "../firerouter-proxy.service" {
			t.Fatalf("legacy proxy wants symlink target = %q err=%v", target, err)
		}
	}
}
