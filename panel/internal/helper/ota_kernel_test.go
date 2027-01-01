//go:build linux

package helper

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func otaKernelTestArchive(t *testing.T, release string, mutate func([]struct {
	name string
	typ  byte
	data []byte
	link string
}) []struct {
	name string
	typ  byte
	data []byte
	link string
}) string {
	t.Helper()
	type ent = struct {
		name string
		typ  byte
		data []byte
		link string
	}
	mf, _ := json.Marshal(otaKernelManifest{Format: 1, Kind: otaKindKernel, Board: otaKernelBoard, KernelRelease: release})
	entries := []ent{
		{"manifest.json", tar.TypeReg, mf, ""},
		{"boot/", tar.TypeDir, nil, ""},
		{"boot/vmlinuz-" + release, tar.TypeReg, []byte("NEW-KERNEL-" + release), ""},
		{"boot/uInitrd-" + release, tar.TypeReg, []byte("NEW-UINITRD-" + release), ""},
		{"boot/initrd.img-" + release, tar.TypeReg, []byte("NEW-INITRD-" + release), ""},
		{"boot/dtb-" + release + "/", tar.TypeDir, nil, ""},
		{"boot/dtb-" + release + "/" + otaKernelBoardDTB, tar.TypeReg, []byte("NEW-DTB-" + release), ""},
		{"boot/System.map-" + release, tar.TypeReg, []byte("NEW-SYSMAP"), ""},
		{"boot/config-" + release, tar.TypeReg, []byte("NEW-CONFIG"), ""},
		{"boot/zImage", tar.TypeSymlink, nil, "vmlinuz-" + release},
		{"boot/uInitrd", tar.TypeSymlink, nil, "uInitrd-" + release},
		{"boot/dtb", tar.TypeSymlink, nil, "dtb-" + release},
		{"lib/modules/" + release + "/", tar.TypeDir, nil, ""},
		{"lib/modules/" + release + "/modules.dep", tar.TypeReg, []byte("modules.dep"), ""},
		{"lib/modules/" + release + "/kernel/foo.ko", tar.TypeReg, []byte("KO"), ""},
	}
	if mutate != nil {
		entries = mutate(entries)
	}
	p := filepath.Join(t.TempDir(), "kernel.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := gzip.NewWriter(f)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: e.typ, Linkname: e.link}
		if e.typ == tar.TypeDir {
			hdr.Mode = 0o755
		}
		if e.typ == tar.TypeReg {
			hdr.Size = int64(len(e.data))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write(e.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func otaWriteTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func otaReadTestLink(t *testing.T, root, rel string) string {
	t.Helper()
	got, err := os.Readlink(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("readlink %s: %v", rel, err)
	}
	return got
}

func TestOtaKernelApplySuccessAndIdempotent(t *testing.T) {
	root := t.TempDir()
	// 旧系统内核与用户配置
	otaWriteTestFile(t, root, "boot/vmlinuz-6.12.100-old", "OLD-KERNEL")
	otaWriteTestFile(t, root, "boot/uInitrd-6.12.100-old", "OLD-UINITRD")
	otaWriteTestFile(t, root, "boot/initrd.img-6.12.100-old", "OLD-INITRD")
	otaWriteTestFile(t, root, "boot/dtb-6.12.100-old/"+otaKernelBoardDTB, "OLD-DTB")
	otaWriteTestFile(t, root, "lib/modules/6.12.100-old/modules.dep", "old")
	otaWriteTestFile(t, root, "etc/netplan/20-br0.yaml", "wifi: keep-me\n")
	otaWriteTestFile(t, root, "var/lib/firerouter/panel/data.json", `{"admin_password_hash":"keep"}`)
	for name, target := range map[string]string{
		"zImage":  "vmlinuz-6.12.100-old",
		"uInitrd": "uInitrd-6.12.100-old",
		"dtb":     "dtb-6.12.100-old",
	} {
		if err := os.Symlink(target, filepath.Join(root, "boot", name)); err != nil {
			t.Fatal(err)
		}
	}

	rel := "6.12.123-legacy-sunxi"
	archive := otaKernelTestArchive(t, rel, nil)
	res, err := OtaKernelApply(root, archive)
	if err != nil {
		t.Fatalf("OtaKernelApply: %v (%+v)", err, res)
	}
	if res.Status != "ok" || res.Mode != otaKindKernel || res.KernelRelease != rel {
		t.Fatalf("unexpected result: %+v", res)
	}
	for name, want := range map[string]string{
		"zImage":  "vmlinuz-" + rel,
		"uInitrd": "uInitrd-" + rel,
		"dtb":     "dtb-" + rel,
	} {
		if got := otaReadTestLink(t, root, "boot/"+name); got != want {
			t.Fatalf("symlink %s=%q want %q", name, got, want)
		}
	}
	for relPath, want := range map[string]string{
		"boot/vmlinuz-" + rel:                       "NEW-KERNEL-" + rel,
		"boot/uInitrd-" + rel:                       "NEW-UINITRD-" + rel,
		"boot/initrd.img-" + rel:                    "NEW-INITRD-" + rel,
		"boot/dtb-" + rel + "/" + otaKernelBoardDTB: "NEW-DTB-" + rel,
		"boot/System.map-" + rel:                    "NEW-SYSMAP",
		"boot/config-" + rel:                        "NEW-CONFIG",
		"lib/modules/" + rel + "/modules.dep":       "modules.dep",
		"lib/modules/" + rel + "/kernel/foo.ko":     "KO",
	} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath)))
		if err != nil || string(raw) != want {
			t.Fatalf("file %s = %q err=%v want %q", relPath, raw, err, want)
		}
	}
	// 用户配置与旧版本内核文件保持不变
	if raw, _ := os.ReadFile(filepath.Join(root, "etc/netplan/20-br0.yaml")); string(raw) != "wifi: keep-me\n" {
		t.Fatalf("user config changed: %q", raw)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "var/lib/firerouter/panel/data.json")); !strings.Contains(string(raw), "keep") {
		t.Fatalf("panel config changed: %q", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "boot/vmlinuz-6.12.100-old")); err != nil {
		t.Fatalf("old kernel removed: %v", err)
	}
	// 结果文件
	var persisted OtaRestoreResult
	raw, err := os.ReadFile(filepath.Join(root, otaRestoreResultRel))
	if err != nil || json.Unmarshal(raw, &persisted) != nil {
		t.Fatalf("result json missing/invalid: %v %s", err, raw)
	}
	if persisted.Status != "ok" || persisted.Mode != otaKindKernel || persisted.KernelRelease != rel {
		t.Fatalf("persisted result: %+v", persisted)
	}
	// 无临时目录残留
	matches, _ := filepath.Glob(filepath.Join(root, "var/tmp/firerouter-ota-kernel-*"))
	if len(matches) != 0 {
		t.Fatalf("temp dirs left behind: %v", matches)
	}

	// 重复应用同一版本应成功（覆盖同名文件并保留用户配置）
	res2, err := OtaKernelApply(root, archive)
	if err != nil || res2.Status != "ok" {
		t.Fatalf("second apply failed: %+v err=%v", res2, err)
	}
	if got := otaReadTestLink(t, root, "boot/zImage"); got != "vmlinuz-"+rel {
		t.Fatalf("symlink after reapply: %q", got)
	}
}

func TestOtaKernelApplyUsrMergeLibSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "usr", "lib", "modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("usr/lib", filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	otaWriteTestFile(t, root, "boot/vmlinuz-6.12.100-old", "OLD-KERNEL")
	otaWriteTestFile(t, root, "usr/lib/modules/6.12.100-old/modules.dep", "old")
	otaWriteTestFile(t, root, "etc/netplan/20-br0.yaml", "wifi: keep-me\n")
	for name, target := range map[string]string{
		"zImage":  "vmlinuz-6.12.100-old",
		"uInitrd": "uInitrd-6.12.100-old",
		"dtb":     "dtb-6.12.100-old",
	} {
		if err := os.Symlink(target, filepath.Join(root, "boot", name)); err != nil {
			t.Fatal(err)
		}
	}

	rel := "6.12.123-legacy-sunxi"
	archive := otaKernelTestArchive(t, rel, nil)
	res, err := OtaKernelApply(root, archive)
	if err != nil {
		t.Fatalf("OtaKernelApply usrmerge: %v (%+v)", err, res)
	}
	if res.Status != "ok" || res.Mode != otaKindKernel || res.KernelRelease != rel {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got, _ := os.Readlink(filepath.Join(root, "lib")); got != "usr/lib" {
		t.Fatalf("lib symlink changed: %q", got)
	}
	for _, relPath := range []string{
		"usr/lib/modules/" + rel + "/modules.dep",
		"usr/lib/modules/" + rel + "/kernel/foo.ko",
		"lib/modules/" + rel + "/modules.dep",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(relPath))); err != nil {
			t.Fatalf("expected %s installed: %v", relPath, err)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "etc/netplan/20-br0.yaml")); string(raw) != "wifi: keep-me\n" {
		t.Fatalf("user config changed: %q", raw)
	}
}

func TestOtaKernelApplyRejectsUnsafeLibSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "usr", "lib", "modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../usr/lib", filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	otaWriteTestFile(t, root, "boot/vmlinuz-old", "OLD-KERNEL")
	if err := os.Symlink("vmlinuz-old", filepath.Join(root, "boot", "zImage")); err != nil {
		t.Fatal(err)
	}
	rel := "6.12.123-legacy-sunxi"
	res, err := OtaKernelApply(root, otaKernelTestArchive(t, rel, nil))
	if err == nil || res.Status != "failed" {
		t.Fatalf("expected unsafe lib symlink rejection, got %+v err=%v", res, err)
	}
	if got := otaReadTestLink(t, root, "boot/zImage"); got != "vmlinuz-old" {
		t.Fatalf("boot symlink modified on failed apply: %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "usr", "lib", "modules", rel)); !os.IsNotExist(err) {
		t.Fatalf("new modules installed on failed apply: %v", err)
	}
}

func TestOtaKernelApplyRejectsBadArchiveWithoutTouchingRoot(t *testing.T) {
	root := t.TempDir()
	otaWriteTestFile(t, root, "boot/vmlinuz-old", "OLD-KERNEL")
	otaWriteTestFile(t, root, "etc/netplan/20-br0.yaml", "keep")
	if err := os.Symlink("vmlinuz-old", filepath.Join(root, "boot", "zImage")); err != nil {
		t.Fatal(err)
	}
	rel := "6.12.123-legacy-sunxi"
	// 缺少必需的 boot/uInitrd-<rel>
	archive := otaKernelTestArchive(t, rel, func(entries []struct {
		name string
		typ  byte
		data []byte
		link string
	}) []struct {
		name string
		typ  byte
		data []byte
		link string
	} {
		out := make([]struct {
			name string
			typ  byte
			data []byte
			link string
		}, 0, len(entries))
		for _, e := range entries {
			if strings.HasPrefix(e.name, "boot/uInitrd-") {
				continue
			}
			out = append(out, e)
		}
		return out
	})
	res, err := OtaKernelApply(root, archive)
	if err == nil || res.Status != "failed" {
		t.Fatalf("expected failure, got %+v err=%v", res, err)
	}
	if got := otaReadTestLink(t, root, "boot/zImage"); got != "vmlinuz-old" {
		t.Fatalf("boot symlink modified on failed apply: %q", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(root, "etc/netplan/20-br0.yaml")); string(raw) != "keep" {
		t.Fatalf("config modified on failed apply: %q", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "boot/vmlinuz-"+rel)); !os.IsNotExist(err) {
		t.Fatalf("new kernel file installed on failed apply: %v", err)
	}
	var persisted OtaRestoreResult
	raw, _ := os.ReadFile(filepath.Join(root, otaRestoreResultRel))
	if json.Unmarshal(raw, &persisted) != nil || persisted.Status != "failed" || persisted.Mode != otaKindKernel || persisted.Error == "" {
		t.Fatalf("failed result not persisted: %s", raw)
	}
}
