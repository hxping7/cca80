package helper

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Kernel 组件升级（仅升级 kernel / DTB / initrd / modules）：
// 归档格式 .kernel.tar.gz，第一个条目为 manifest.json，随后是 boot/* 与
// lib/modules/<kernel_release>/*。initramfs 挂载 p1 rw 后调用 ota-kernel-apply，
// 先把条目解压到同一文件系统的临时目录，再逐项替换（失败自动回滚），
// 最后原子切换 boot/zImage、boot/uInitrd、boot/dtb 符号链接。
// 该流程不覆盖 rootfs 其余文件，用户配置完全不受影响。

const (
	otaKernelManifestVersion = 1
	otaKernelBoard           = "cubieboard4"
	otaKernelBoardDTB        = "sun9i-a80-cubieboard4.dtb"
	otaKernelMaxBytes        = int64(1) << 30
	otaKernelMaxEntries      = 20000
)

type otaKernelManifest struct {
	Format        int    `json:"format"`
	Kind          string `json:"kind"`
	Board         string `json:"board"`
	KernelRelease string `json:"kernel_release"`
}

type otaKernelApplied struct {
	target    string
	backup    string
	hadOld    bool
	installed bool
}

func otaKernelRel(name string) (string, bool) {
	n := strings.TrimPrefix(name, "./")
	n = strings.TrimSuffix(n, "/")
	if n == "" || n == "." || strings.Contains(n, "\\") || strings.HasPrefix(n, "/") {
		return "", false
	}
	return otaValidArchiveRel(n)
}

// otaKernelModulesRoot 确认并返回 root 下真实的 modules 目录。
// Armbian/Debian trixie 使用 usrmerge：/lib -> usr/lib，此时 /lib/modules 实际是
// /usr/lib/modules；只放行这一标准相对链接，且 usr 与 usr/lib 都必须是真实目录。
func otaKernelModulesRoot(root string) (string, error) {
	libPath := filepath.Join(root, "lib")
	fi, err := os.Lstat(libPath)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(libPath, 0o755); err != nil {
			return "", err
		}
		return filepath.Join(libPath, "modules"), nil
	}
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		link, err := os.Readlink(libPath)
		if err != nil {
			return "", err
		}
		if filepath.Clean(link) != "usr/lib" {
			return "", fmt.Errorf("lib 符号链接指向不允许的目标: %s", link)
		}
		usrPath := filepath.Join(root, "usr")
		ufi, err := os.Lstat(usrPath)
		if err != nil {
			return "", err
		}
		if ufi.Mode()&os.ModeSymlink != 0 || !ufi.IsDir() {
			return "", fmt.Errorf("usr 不是真实目录: %s", usrPath)
		}
		usrLib := filepath.Join(usrPath, "lib")
		lfi, err := os.Lstat(usrLib)
		if err != nil {
			return "", err
		}
		if lfi.Mode()&os.ModeSymlink != 0 || !lfi.IsDir() {
			return "", fmt.Errorf("usr/lib 不是真实目录: %s", usrLib)
		}
		modRoot := filepath.Join(usrLib, "modules")
		if err := os.MkdirAll(modRoot, 0o755); err != nil {
			return "", err
		}
		return modRoot, nil
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("lib 不是目录: %s", libPath)
	}
	if err := otaSafeParents(root, "lib/modules/x"); err != nil {
		return "", err
	}
	modRoot := filepath.Join(libPath, "modules")
	if err := os.MkdirAll(modRoot, 0o755); err != nil {
		return "", err
	}
	return modRoot, nil
}

func otaKernelPathAllowed(rel, release string) bool {
	if rel == "boot" || rel == "lib" || rel == "lib/modules" {
		return true
	}
	if strings.HasPrefix(rel, "boot/") {
		return true
	}
	modRoot := "lib/modules/" + release
	return rel == modRoot || strings.HasPrefix(rel, modRoot+"/")
}

// OtaKernelApply 将 kernel 升级包 in 应用到 root（已挂载的 p1），并写升级结果文件。
func OtaKernelApply(root, in string) (res OtaRestoreResult, retErr error) {
	res = OtaRestoreResult{Mode: otaKindKernel, Status: "failed", Time: time.Now().UTC().Format(time.RFC3339)}
	rootOK := false
	if fi, err := os.Stat(root); err == nil && fi.IsDir() {
		rootOK = true
	}
	finish := func(err error) (OtaRestoreResult, error) {
		if err != nil {
			res.Status = "failed"
			res.Error = err.Error()
		} else {
			res.Status = "ok"
			res.Error = ""
		}
		if rootOK {
			if werr := writeOtaResultFile(root, res); werr != nil {
				res.Warnings = append(res.Warnings, "写入升级结果失败: "+werr.Error())
			}
			// 关键：helper 返回后调用方可能立刻断电/重启，必须先把元数据刷盘。
			otaSyncFilesystem()
		}
		return res, err
	}
	if root == "" || in == "" {
		return finish(errors.New("root/in 不能为空"))
	}
	if !rootOK {
		return finish(errors.New("rootfs 根目录不可用"))
	}
	if err := otaSafeParents(root, "var/tmp"); err != nil {
		return finish(fmt.Errorf("var/tmp 不安全: %w", err))
	}
	var tmpBase string
	if err := os.MkdirAll(filepath.Join(root, "var", "tmp"), 0o755); err != nil {
		return finish(fmt.Errorf("创建临时目录失败: %w", err))
	}
	tmpBase = filepath.Join(root, "var", "tmp")
	stageDir, err := os.MkdirTemp(tmpBase, "firerouter-ota-kernel-*")
	if err != nil {
		return finish(fmt.Errorf("创建内核临时目录失败: %w", err))
	}
	backupDir := stageDir + "-backup"
	defer func() {
		_ = os.RemoveAll(stageDir)
		_ = os.RemoveAll(backupDir)
	}()

	f, err := os.Open(in)
	if err != nil {
		return finish(fmt.Errorf("打开内核升级包失败: %w", err))
	}
	defer f.Close()
	gzr, err := gzip.NewReader(f)
	if err != nil {
		return finish(fmt.Errorf("内核升级包不是合法 gzip: %w", err))
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)

	hdr, err := tr.Next()
	if err != nil {
		return finish(fmt.Errorf("读取 manifest.json 失败: %w", err))
	}
	mname, ok := otaKernelRel(hdr.Name)
	if !ok || mname != "manifest.json" || (hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA) {
		return finish(errors.New("内核升级包第一个条目必须是 manifest.json"))
	}
	if hdr.Size <= 0 || hdr.Size > 64<<10 {
		return finish(errors.New("manifest.json 大小异常"))
	}
	rawManifest, err := io.ReadAll(io.LimitReader(tr, 64<<10))
	if err != nil || int64(len(rawManifest)) != hdr.Size {
		return finish(errors.New("读取 manifest.json 失败"))
	}
	var manifest otaKernelManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		return finish(fmt.Errorf("manifest.json 损坏: %w", err))
	}
	if manifest.Format != otaKernelManifestVersion || manifest.Kind != otaKindKernel {
		return finish(fmt.Errorf("不支持的 manifest（format=%d kind=%q）", manifest.Format, manifest.Kind))
	}
	if manifest.Board != "" && manifest.Board != otaKernelBoard {
		return finish(fmt.Errorf("升级包属于板型 %q，不是 %s", manifest.Board, otaKernelBoard))
	}
	release := manifest.KernelRelease
	if !otaValidKernelRelease(release) {
		return finish(fmt.Errorf("kernel_release 非法: %q", release))
	}
	res.KernelRelease = release

	expectedLinks := map[string]string{
		"boot/zImage":  "vmlinuz-" + release,
		"boot/uInitrd": "uInitrd-" + release,
		"boot/dtb":     "dtb-" + release,
	}
	seenReg := map[string]bool{}
	seenLink := map[string]bool{}
	var total int64
	entries := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return finish(fmt.Errorf("读取内核归档失败: %w", err))
		}
		entries++
		if entries > otaKernelMaxEntries {
			return finish(errors.New("内核归档条目过多"))
		}
		rel, ok := otaKernelRel(hdr.Name)
		if !ok {
			return finish(fmt.Errorf("内核归档包含非法路径: %s", hdr.Name))
		}
		if rel == "manifest.json" {
			return finish(errors.New("manifest.json 重复或位置异常"))
		}
		if !otaKernelPathAllowed(rel, release) {
			return finish(fmt.Errorf("内核归档包含不允许的路径: %s", rel))
		}
		if seenReg[rel] || seenLink[rel] {
			return finish(fmt.Errorf("内核归档条目重复: %s", rel))
		}
		dest := filepath.Join(stageDir, filepath.FromSlash(rel))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return finish(fmt.Errorf("创建目录 %s 失败: %w", rel, err))
			}
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size < 0 || total+hdr.Size > otaKernelMaxBytes {
				return finish(fmt.Errorf("内核归档解压后超过上限（%d MB）", otaKernelMaxBytes>>20))
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return finish(fmt.Errorf("创建目录失败: %w", err))
			}
			mode := hdr.FileInfo().Mode().Perm()
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return finish(fmt.Errorf("写入 %s 失败: %w", rel, err))
			}
			n, cpErr := io.Copy(out, tr)
			closeErr := out.Close()
			if cpErr != nil || closeErr != nil || n != hdr.Size {
				if cpErr == nil {
					cpErr = closeErr
				}
				if cpErr == nil {
					cpErr = fmt.Errorf("写入字节数不匹配（%d != %d）", n, hdr.Size)
				}
				return finish(fmt.Errorf("解压 %s 失败: %w", rel, cpErr))
			}
			_ = os.Chmod(dest, mode)
			_ = otaApplyOwner(dest, hdr.Uid, hdr.Gid, false)
			total += n
			seenReg[rel] = true
		case tar.TypeSymlink:
			want, isExpected := expectedLinks[rel]
			if !isExpected || hdr.Linkname != want {
				return finish(fmt.Errorf("不允许的符号链接: %s -> %s", rel, hdr.Linkname))
			}
			seenLink[rel] = true
		default:
			return finish(fmt.Errorf("不支持的归档条目类型 %d（%s）", hdr.Typeflag, rel))
		}
	}
	if _, err := io.Copy(io.Discard, gzr); err != nil {
		return finish(fmt.Errorf("内核归档 gzip 校验失败: %w", err))
	}

	requiredReg := []string{
		"boot/vmlinuz-" + release,
		"boot/uInitrd-" + release,
		"boot/initrd.img-" + release,
		"boot/dtb-" + release + "/" + otaKernelBoardDTB,
		"lib/modules/" + release + "/modules.dep",
	}
	for _, p := range requiredReg {
		fi, err := os.Lstat(filepath.Join(stageDir, filepath.FromSlash(p)))
		if err != nil || !fi.Mode().IsRegular() {
			return finish(fmt.Errorf("内核升级包缺少必需文件 %s", p))
		}
	}

	// 确保 boot 是真实目录；并解析 lib/modules（兼容 Debian usrmerge /lib -> usr/lib）。
	if err := otaSafeParents(root, "boot/x"); err != nil {
		return finish(fmt.Errorf("boot 父目录不安全: %w", err))
	}
	if err := os.MkdirAll(filepath.Join(root, "boot"), 0o755); err != nil {
		return finish(fmt.Errorf("创建 boot 失败: %w", err))
	}
	modRoot, err := otaKernelModulesRoot(root)
	if err != nil {
		return finish(fmt.Errorf("lib/modules 父目录不安全: %w", err))
	}

	var applied []otaKernelApplied
	rollback := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			a := applied[i]
			if a.installed {
				_ = os.RemoveAll(a.target)
			}
			if a.hadOld {
				_ = os.MkdirAll(filepath.Dir(a.target), 0o755)
				_ = os.Rename(a.backup, a.target)
			}
		}
	}

	installPath := func(rel string) error {
		src := filepath.Join(stageDir, filepath.FromSlash(rel))
		if _, err := os.Lstat(src); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil // 可选文件（System.map/config）缺失时跳过
			}
			return err
		}
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if rel == "lib/modules" || strings.HasPrefix(rel, "lib/modules/") {
			suffix := strings.TrimPrefix(strings.TrimPrefix(rel, "lib/modules"), "/")
			dst = filepath.Join(modRoot, filepath.FromSlash(suffix))
		}
		backup := filepath.Join(backupDir, filepath.FromSlash(rel))
		rec := otaKernelApplied{target: dst, backup: backup}
		if _, err := os.Lstat(dst); err == nil {
			if err := os.MkdirAll(filepath.Dir(backup), 0o755); err != nil {
				return err
			}
			if err := os.Rename(dst, backup); err != nil {
				return fmt.Errorf("备份旧文件 %s 失败: %w", rel, err)
			}
			rec.hadOld = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		applied = append(applied, rec)
		if err := os.Rename(src, dst); err != nil {
			return fmt.Errorf("替换 %s 失败: %w", rel, err)
		}
		applied[len(applied)-1].installed = true
		return nil
	}

	targets := []string{
		"boot/vmlinuz-" + release,
		"boot/uInitrd-" + release,
		"boot/initrd.img-" + release,
		"boot/dtb-" + release,
		"boot/System.map-" + release,
		"boot/config-" + release,
		"lib/modules/" + release,
	}
	for _, rel := range targets {
		if err := installPath(rel); err != nil {
			rollback()
			return finish(err)
		}
	}

	// 原子切换启动符号链接（兼容已有 symlink / 普通文件）。
	links := []struct{ rel, target string }{
		{"boot/zImage", "vmlinuz-" + release},
		{"boot/uInitrd", "uInitrd-" + release},
		{"boot/dtb", "dtb-" + release},
	}
	for _, ln := range links {
		dst := filepath.Join(root, filepath.FromSlash(ln.rel))
		backup := filepath.Join(backupDir, filepath.FromSlash(ln.rel))
		rec := otaKernelApplied{target: dst, backup: backup}
		if _, err := os.Lstat(dst); err == nil {
			if err := os.MkdirAll(filepath.Dir(backup), 0o755); err != nil {
				rollback()
				return finish(err)
			}
			if err := os.Rename(dst, backup); err != nil {
				rollback()
				return finish(fmt.Errorf("备份旧链接 %s 失败: %w", ln.rel, err))
			}
			rec.hadOld = true
		} else if !errors.Is(err, os.ErrNotExist) {
			rollback()
			return finish(err)
		}
		applied = append(applied, rec)
		tmp := dst + ".ota-new"
		_ = os.Remove(tmp)
		if err := os.Symlink(ln.target, tmp); err != nil {
			rollback()
			return finish(fmt.Errorf("创建符号链接 %s 失败: %w", ln.rel, err))
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			rollback()
			return finish(fmt.Errorf("切换启动链接 %s 失败: %w", ln.rel, err))
		}
		applied[len(applied)-1].installed = true
	}
	return finish(nil)
}

// cmdOtaKernelApply：initramfs 挂载 p1 rw 后调用，把 kernel 升级包应用到 root。
func cmdOtaKernelApply(args []string) int {
	root, _ := flagString(args, "root")
	if root == "" {
		return writeErr("invalid_argument", "缺少参数 --root")
	}
	in, _ := flagString(args, "in")
	if in == "" {
		return writeErr("invalid_argument", "缺少参数 --in")
	}
	res, err := OtaKernelApply(root, in)
	writeJSON(map[string]any{
		"ok":     err == nil,
		"result": res,
	})
	if err != nil {
		return 1
	}
	return 0
}
