package helper

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// OTA 配置保留（升级不丢配置）：
//
// initramfs 在覆盖 eMMC 之前，调用 `ota-snapshot` 把旧系统 rootfs 里的用户配置
// 打包到 RAM（tar.gz）；整盘写入新镜像后挂载新 p1，再调用 `ota-restore` 把
// 配置合并/回写到新系统。本文件是纯 Go 的文件/归档/账号合并逻辑，不依赖
// 外部命令（initramfs 只有 klibc 工具），也便于在非 Linux 主机上单测。
//
// 保留范围只包含“配置/状态”，刻意不包含大体积用户数据（共享目录文件、
// 站点上传附件、音乐音频、面板备份等）。共享用户是真实 Linux 账户，Samba
// 密码在 /var/lib/samba/private 的 TDB 中，因此账号表按“追加旧账户 + 保留
// 新系统内置账户 + root 口令沿用旧系统”的方式合并。

const (
	otaPreserveVersion       = 1
	otaPreserveMaxBytes      = int64(256) << 20 // 配置归档未压缩上限（防止异常大文件吃尽 RAM）
	otaRestoreResultRel      = "var/lib/firerouter/ota/restore-result.json"
	otaAccountFileMaxBytes   = int64(4) << 20
	otaSnapshotManifestEntry = "manifest.json"
)

// 整目录替换的配置目录（恢复时先清空新镜像中的同名目录，再完整还原旧目录）。
var otaPreserveReplaceDirs = []string{
	"etc/netplan",
	"etc/systemd/network",
	"etc/firerouter/iot",
	"etc/firerouter/panel/proxy",
	"var/lib/firerouter/iot",
	"var/lib/samba/private",
	"var/lib/bluetooth",
	"root/.ssh",
}

// 单文件/单符号链接保留的配置项（存在才打包，缺失则保持新镜像默认）。
var otaPreserveFiles = []string{
	"etc/firerouter/relayd.env",
	"etc/firerouter/dhcp.env",
	"etc/firerouter/setup-dnsmasq.conf",
	"etc/firerouter/hostapd.conf",
	"etc/firerouter/panel/network.json",
	"etc/firerouter/shares/config.json",
	"etc/samba/smb.conf",
	"etc/ssh/sshd_config.d/10-firerouter-panel.conf",
	"etc/systemd/system/multi-user.target.wants/firerouter-ap.service",
	"etc/hostname",
	"etc/hosts",
	"etc/timezone",
	"etc/localtime",
	"var/lib/firerouter/panel/data.json",
	"var/lib/firerouter/panel/setup-done",
	"etc/systemd/system/firerouter-proxy.service",
	"etc/systemd/system/multi-user.target.wants/firerouter-proxy.service",
	// 用户自行安装的代理核心（面板不负责下载安装；缺失则忽略）。
	"usr/local/bin/sing-box",
	"usr/local/bin/xray",
}

// 旧 CC-A80 命名空间到 FireRouter 命名空间的映射：当旧 rootfs 上仍只有旧路径时，
// 快照按新路径归档，从而保证“先热部署新版 helper 再从旧系统发起 OTA”同样不丢配置。
var otaLegacyPreserveMap = map[string]string{
	"etc/firerouter/iot":                                                  "etc/cca80-iot",
	"etc/firerouter/panel/proxy":                                          "etc/cca80-panel/proxy",
	"var/lib/firerouter/iot":                                              "var/lib/cca80-iot",
	"etc/firerouter/relayd.env":                                           "etc/default/cca80-relayd",
	"etc/firerouter/dhcp.env":                                             "etc/default/cca80-dhcp",
	"etc/firerouter/setup-dnsmasq.conf":                                   "etc/cca80/setup-dnsmasq.conf",
	"etc/firerouter/hostapd.conf":                                         "etc/cca80/hostapd.conf",
	"etc/firerouter/panel/network.json":                                   "etc/cca80-panel/network.json",
	"etc/firerouter/shares/config.json":                                   "etc/cca80-shares/config.json",
	"etc/ssh/sshd_config.d/10-firerouter-panel.conf":                      "etc/ssh/sshd_config.d/10-cca80-panel.conf",
	"etc/systemd/system/multi-user.target.wants/firerouter-ap.service":    "etc/systemd/system/multi-user.target.wants/cca80-ap.service",
	"var/lib/firerouter/panel/data.json":                                  "var/lib/cca80-panel/data.json",
	"var/lib/firerouter/panel/setup-done":                                 "var/lib/cca80-panel/setup-done",
	"etc/systemd/system/firerouter-proxy.service":                         "etc/systemd/system/cca80-proxy.service",
	"etc/systemd/system/multi-user.target.wants/firerouter-proxy.service": "etc/systemd/system/multi-user.target.wants/cca80-proxy.service",
}

// 账号数据库：不整文件覆盖，恢复时与旧系统做“追加 + root 口令沿用”合并。
var otaPreserveAccountFiles = []string{
	"etc/passwd",
	"etc/shadow",
	"etc/group",
	"etc/gshadow",
}

type otaPreserveManifest struct {
	Version   int    `json:"version"`
	CreatedAt string `json:"created_at"`
}

// OtaRestoreResult 是写入新系统 /var/lib/firerouter/ota/restore-result.json 的结果，
// 同时由 helper ota-status 读取后在面板上展示“上次升级”状态。
// Mode 取 full / rootfs / kernel / boot，用于区分整盘、rootfs、内核与 bootloader 升级。
type OtaRestoreResult struct {
	Mode           string   `json:"mode,omitempty"`
	KernelRelease  string   `json:"kernel_release,omitempty"`
	Status         string   `json:"status"` // ok / failed
	Time           string   `json:"time"`
	RestoredFiles  int      `json:"restored_files"`
	AccountsMerged bool     `json:"accounts_merged"`
	DataPreserved  bool     `json:"data_preserved,omitempty"`
	DataMount      string   `json:"data_mount,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
	Error          string   `json:"error,omitempty"`
}

type otaSnapshotStats struct {
	Files    int
	Bytes    int64
	Warnings []string
}

func otaInList(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func otaReplaceDirFor(rel string) string {
	for _, d := range otaPreserveReplaceDirs {
		if rel == d || strings.HasPrefix(rel, d+"/") {
			return d
		}
	}
	return ""
}

func otaValidArchiveRel(name string) (string, bool) {
	rel := strings.TrimSuffix(name, "/")
	if rel == "" || strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") {
		return "", false
	}
	rel = path.Clean(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") {
		return "", false
	}
	return rel, true
}

// otaSnapshotConfig 把 root 下的白名单配置打包到 out（tar.gz，0600）。
func otaSnapshotConfig(root, out string) (otaSnapshotStats, error) {
	var stats otaSnapshotStats
	if root == "" || out == "" {
		return stats, errors.New("root/out 不能为空")
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return stats, fmt.Errorf("root 不可用: %s", root)
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return stats, fmt.Errorf("创建归档失败: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = f.Close()
			_ = os.Remove(out)
		}
	}()
	gz, err := gzip.NewWriterLevel(f, gzip.BestSpeed)
	if err != nil {
		return stats, err
	}
	tw := tar.NewWriter(gz)

	writeManifest := func() error {
		raw, _ := json.Marshal(otaPreserveManifest{Version: otaPreserveVersion, CreatedAt: time.Now().UTC().Format(time.RFC3339)})
		hdr := &tar.Header{
			Name:     otaSnapshotManifestEntry,
			Mode:     0o600,
			Size:     int64(len(raw)),
			Typeflag: tar.TypeReg,
			ModTime:  time.Now().UTC(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(raw)
		return err
	}
	if err := writeManifest(); err != nil {
		return stats, err
	}

	budget := otaPreserveMaxBytes
	// 1) 账号文件：体积很小且必须保留，不受 budget 限制。
	for _, rel := range otaPreserveAccountFiles {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Lstat(abs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return stats, fmt.Errorf("读取 %s 失败: %w", rel, err)
		}
		if err := otaAddTarPath(tw, root, rel, rel, fi, &stats, &budget, false, false); err != nil {
			return stats, err
		}
	}
	// 解析快照源路径：旧命名空间存在时优先按新路径归档（热部署新版 helper 后旧 rootfs 兼容）。
	resolveSource := func(newRel string) (string, os.FileInfo, bool, error) {
		if legacyRel, ok := otaLegacyPreserveMap[newRel]; ok {
			abs := filepath.Join(root, filepath.FromSlash(legacyRel))
			fi, err := os.Lstat(abs)
			if err == nil {
				return legacyRel, fi, true, nil
			}
			if !errors.Is(err, os.ErrNotExist) {
				return "", nil, false, fmt.Errorf("读取 %s 失败: %w", legacyRel, err)
			}
		}
		abs := filepath.Join(root, filepath.FromSlash(newRel))
		fi, err := os.Lstat(abs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", nil, false, nil
			}
			return "", nil, false, fmt.Errorf("读取 %s 失败: %w", newRel, err)
		}
		return newRel, fi, false, nil
	}
	// 2) 整目录配置。
	for _, rel := range otaPreserveReplaceDirs {
		srcRel, fi, legacyMapped, err := resolveSource(rel)
		if err != nil {
			return stats, err
		}
		if fi == nil {
			continue
		}
		if err := otaAddTarPath(tw, root, srcRel, rel, fi, &stats, &budget, true, legacyMapped); err != nil {
			return stats, err
		}
	}
	// 3) 单文件配置。
	for _, rel := range otaPreserveFiles {
		srcRel, fi, legacyMapped, err := resolveSource(rel)
		if err != nil {
			return stats, err
		}
		if fi == nil {
			continue
		}
		if err := otaAddTarPath(tw, root, srcRel, rel, fi, &stats, &budget, true, legacyMapped); err != nil {
			return stats, err
		}
	}
	if err := tw.Close(); err != nil {
		return stats, err
	}
	if err := gz.Close(); err != nil {
		return stats, err
	}
	if err := f.Sync(); err != nil {
		return stats, err
	}
	if err := f.Close(); err != nil {
		return stats, err
	}
	_ = os.Chmod(out, 0o600)
	cleanup = false
	return stats, nil
}

func otaAddTarPath(tw *tar.Writer, root, srcRel, arcRel string, fi os.FileInfo, stats *otaSnapshotStats, budget *int64, allowSkip, legacyMapped bool) error {
	abs := filepath.Join(root, filepath.FromSlash(srcRel))
	uid, gid := otaFileOwner(fi)
	mode := int64(fi.Mode().Perm())
	switch {
	case fi.IsDir():
		hdr := &tar.Header{
			Name:     arcRel + "/",
			Mode:     mode,
			Typeflag: tar.TypeDir,
			ModTime:  fi.ModTime().UTC(),
			Uid:      uid,
			Gid:      gid,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		entries, err := os.ReadDir(abs)
		if err != nil {
			return fmt.Errorf("读取目录 %s 失败: %w", arcRel, err)
		}
		for _, e := range entries {
			childSrcRel := srcRel + "/" + e.Name()
			childArcRel := arcRel + "/" + e.Name()
			childAbs := filepath.Join(abs, e.Name())
			cfi, err := os.Lstat(childAbs)
			if err != nil {
				return fmt.Errorf("读取 %s 失败: %w", childArcRel, err)
			}
			if err := otaAddTarPath(tw, root, childSrcRel, childArcRel, cfi, stats, budget, allowSkip, legacyMapped); err != nil {
				return err
			}
		}
		return nil
	case fi.Mode()&os.ModeSymlink != 0:
		link, err := os.Readlink(abs)
		if err != nil {
			return err
		}
		if legacyMapped {
			link = strings.ReplaceAll(link, "cca80", "firerouter")
		}
		hdr := &tar.Header{
			Name:     arcRel,
			Mode:     mode,
			Typeflag: tar.TypeSymlink,
			Linkname: link,
			ModTime:  fi.ModTime().UTC(),
			Uid:      uid,
			Gid:      gid,
		}
		return tw.WriteHeader(hdr)
	case fi.Mode().IsRegular():
		if allowSkip && fi.Size() > *budget {
			stats.Warnings = append(stats.Warnings, fmt.Sprintf("跳过超出配置归档上限的文件 %s（%d 字节）", arcRel, fi.Size()))
			return nil
		}
		f, err := os.Open(abs)
		if err != nil {
			return fmt.Errorf("打开 %s 失败: %w", arcRel, err)
		}
		defer f.Close()
		hdr := &tar.Header{
			Name:     arcRel,
			Mode:     mode,
			Size:     fi.Size(),
			Typeflag: tar.TypeReg,
			ModTime:  fi.ModTime().UTC(),
			Uid:      uid,
			Gid:      gid,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		n, err := io.Copy(tw, f)
		if err != nil {
			return err
		}
		if n != fi.Size() {
			return fmt.Errorf("%s 读取长度不一致", arcRel)
		}
		*budget -= fi.Size()
		stats.Files++
		stats.Bytes += fi.Size()
		return nil
	default:
		stats.Warnings = append(stats.Warnings, "跳过不支持的文件类型 "+arcRel)
		return nil
	}
}

type otaAccountBlob struct {
	data []byte
	mode os.FileMode
	uid  int
	gid  int
}

// OtaRestoreConfig 把归档 in 恢复到 root（新系统 p1 挂载点），并写出结果文件。
// 返回的 result.Status 为 "ok" 或 "failed"；默认 mode 标记为 full。
func OtaRestoreConfig(root, in string) OtaRestoreResult {
	return otaRestoreConfigMode(root, in, otaKindFull)
}

func otaRestoreConfigMode(root, in, mode string) OtaRestoreResult {
	return otaRestoreConfigModeData(root, in, mode, "", "")
}

func otaRestoreConfigModeData(root, in, mode, dataMnt, dataUUID string) OtaRestoreResult {
	if mode == "" {
		mode = otaKindFull
	}
	res := OtaRestoreResult{Mode: mode, Status: "failed", Time: time.Now().UTC().Format(time.RFC3339)}
	if root == "" || in == "" {
		res.Error = "root/in 不能为空"
		return res
	}
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		res.Error = "新系统根目录不可用"
		return res
	}
	finish := func() OtaRestoreResult {
		if len(res.Warnings) > 0 {
			res.Warnings = uniqueStrings(res.Warnings)
		}
		if res.Status == "ok" {
			res.Error = ""
		}
		if err := writeOtaResultFile(root, res); err != nil {
			res.Warnings = append(res.Warnings, "写入升级结果失败: "+err.Error())
		}
		return res
	}

	f, err := os.Open(in)
	if err != nil {
		res.Error = "打开配置归档失败: " + err.Error()
		return finish()
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		res.Error = "配置归档不是合法 gzip: " + err.Error()
		return finish()
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	hdr, err := tr.Next()
	if err != nil {
		res.Error = "读取配置归档清单失败: " + err.Error()
		return finish()
	}
	if strings.TrimSuffix(hdr.Name, "/") != otaSnapshotManifestEntry || hdr.Typeflag != tar.TypeReg {
		res.Error = "配置归档缺少 manifest.json"
		return finish()
	}
	rawManifest, err := io.ReadAll(io.LimitReader(tr, 64<<10))
	if err != nil {
		res.Error = "读取配置归档清单失败: " + err.Error()
		return finish()
	}
	var manifest otaPreserveManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		res.Error = "配置归档清单损坏: " + err.Error()
		return finish()
	}
	if manifest.Version != otaPreserveVersion {
		res.Error = fmt.Sprintf("不支持的配置归档版本 %d", manifest.Version)
		return finish()
	}

	cleared := map[string]bool{}
	singleSeen := map[string]bool{}
	accounts := map[string]otaAccountBlob{}
	var failures []string
	addFailure := func(msg string) {
		failures = append(failures, msg)
		if len(failures) > 12 {
			failures = failures[:12]
		}
	}

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			addFailure("读取归档失败: " + err.Error())
			break
		}
		rel, ok := otaValidArchiveRel(hdr.Name)
		if !ok {
			addFailure("归档包含非法路径: " + hdr.Name)
			continue
		}
		if otaInList(otaPreserveAccountFiles, rel) {
			if hdr.Typeflag != tar.TypeReg {
				addFailure("账号文件类型异常: " + rel)
				continue
			}
			data, err := io.ReadAll(io.LimitReader(tr, otaAccountFileMaxBytes+1))
			if err != nil {
				addFailure("读取 " + rel + " 失败: " + err.Error())
				continue
			}
			if int64(len(data)) > otaAccountFileMaxBytes {
				addFailure("账号文件过大: " + rel)
				continue
			}
			accounts[rel] = otaAccountBlob{
				data: data,
				mode: hdr.FileInfo().Mode().Perm(),
				uid:  hdr.Uid,
				gid:  hdr.Gid,
			}
			continue
		}
		replaceRoot := otaReplaceDirFor(rel)
		if replaceRoot == "" && !otaInList(otaPreserveFiles, rel) {
			addFailure("归档包含非白名单路径: " + rel)
			continue
		}
		dest := otaDestPath(root, rel)

		if replaceRoot != "" {
			if !cleared[replaceRoot] {
				rootDest := otaDestPath(root, replaceRoot)
				if err := otaSafeParents(root, replaceRoot); err != nil {
					addFailure(err.Error())
					continue
				}
				if err := os.RemoveAll(rootDest); err != nil {
					addFailure("清空 " + replaceRoot + " 失败: " + err.Error())
					continue
				}
				cleared[replaceRoot] = true
			}
		} else if !singleSeen[rel] {
			if err := otaSafeParents(root, rel); err != nil {
				addFailure(err.Error())
				continue
			}
			if err := os.RemoveAll(dest); err != nil {
				addFailure("删除旧目标 " + rel + " 失败: " + err.Error())
				continue
			}
			singleSeen[rel] = true
		}
		if err := otaExtractTarEntry(root, rel, dest, hdr, tr); err != nil {
			addFailure(rel + ": " + err.Error())
			continue
		}
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			res.RestoredFiles++
		}
	}

	// 账号合并：保留新镜像内置账户，追加旧系统的共享/自定义账户；root 口令沿用旧系统。
	for _, rel := range otaPreserveAccountFiles {
		blob, ok := accounts[rel]
		if !ok {
			continue
		}
		dest := otaDestPath(root, rel)
		newData, err := os.ReadFile(dest)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			addFailure("读取新系统 " + rel + " 失败: " + err.Error())
			continue
		}
		merged := otaMergeAccountFile(rel, newData, blob.data)
		mode := blob.mode
		if mode == 0 {
			mode = 0o644
			if rel == "etc/shadow" || rel == "etc/gshadow" {
				mode = 0o640
			}
		}
		uid, gid := blob.uid, blob.gid
		if uid == 0 && gid == 0 {
			uid, gid = 0, 0
		}
		if err := otaWriteFileAtomic(root, rel, merged, mode, uid, gid); err != nil {
			addFailure("写入 " + rel + " 失败: " + err.Error())
			continue
		}
		res.AccountsMerged = true
		res.RestoredFiles++
	}

	// 用户数据分区接入：写入 fstab 与 bind mount 目录，并把面板数据目录属主切到新系统用户。
	// 数据文件本体在升级全程保留在 p2，不经过 RAM，也不受 p1 覆写影响。
	if dataMnt != "" || dataUUID != "" {
		if dataMnt == "" || dataUUID == "" {
			addFailure("数据分区参数不完整（需同时提供挂载点与 UUID）")
		} else if err := otaLinkDataPartition(root, dataMnt, dataUUID, &res); err != nil {
			addFailure("接入用户数据分区失败: " + err.Error())
		}
	}

	if len(failures) > 0 {
		res.Status = "failed"
		res.Error = strings.Join(failures, "; ")
	} else {
		res.Status = "ok"
	}
	return finish()
}

func writeOtaResultFile(root string, res OtaRestoreResult) error {
	raw, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	return otaWriteFileAtomic(root, otaRestoreResultRel, append(raw, '\n'), 0o644, 0, 0)
}

func otaDestPath(root, rel string) string {
	return filepath.Join(root, filepath.FromSlash(rel))
}

// otaSafeParents 确认 rel 的每一级父目录都是真实目录（不是符号链接），
// 防止归档/旧 rootfs 中异常的符号链接把恢复文件引到 root 之外。
func otaSafeParents(root, rel string) error {
	parts := strings.Split(rel, "/")
	if len(parts) <= 1 {
		return nil
	}
	cur := root
	for _, comp := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, comp)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("父目录是符号链接: %s", cur)
		}
		if !fi.IsDir() {
			return fmt.Errorf("父路径不是目录: %s", cur)
		}
	}
	return nil
}

func otaExtractTarEntry(root, rel, dest string, hdr *tar.Header, tr *tar.Reader) error {
	if err := otaSafeParents(root, rel); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	mode := hdr.FileInfo().Mode().Perm()
	switch hdr.Typeflag {
	case tar.TypeDir:
		if err := os.MkdirAll(dest, mode); err != nil {
			return err
		}
		if err := os.Chmod(dest, mode); err != nil {
			return err
		}
		return otaApplyOwner(dest, hdr.Uid, hdr.Gid, false)
	case tar.TypeReg, tar.TypeRegA:
		f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(f, tr)
		closeErr := f.Close()
		if cpErr != nil {
			return cpErr
		}
		if closeErr != nil {
			return closeErr
		}
		if err := os.Chmod(dest, mode); err != nil {
			return err
		}
		return otaApplyOwner(dest, hdr.Uid, hdr.Gid, false)
	case tar.TypeSymlink:
		if err := os.Symlink(hdr.Linkname, dest); err != nil {
			return err
		}
		return otaApplyOwner(dest, hdr.Uid, hdr.Gid, true)
	default:
		return fmt.Errorf("不支持的归档条目类型 %d", hdr.Typeflag)
	}
}

func otaWriteFileAtomic(root, rel string, data []byte, mode os.FileMode, uid, gid int) error {
	dest := otaDestPath(root, rel)
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := dest + ".ota-tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := otaApplyOwner(tmp, uid, gid, false); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dest)
}

// otaMergeAccountFile 合并 passwd/shadow/group/gshadow：
//   - passwd/shadow 的 root 行使用旧系统（保留 root 口令/登录 shell）；
//   - 新系统已有同名条目保留新系统定义（避免新镜像新增服务账户失效）；
//   - 旧系统独有的条目（共享用户及其组等）按原顺序追加。
func otaMergeAccountFile(rel string, newData, oldData []byte) []byte {
	oldLines := otaSplitLines(oldData)
	if len(oldLines) == 0 {
		return newData
	}
	newLines := otaSplitLines(newData)
	newKeys := map[string]int{}
	for i, ln := range newLines {
		if k := otaLineKey(ln); k != "" {
			newKeys[k] = i
		}
	}
	oldByKey := map[string]string{}
	for _, ln := range oldLines {
		if k := otaLineKey(ln); k != "" {
			if _, ok := oldByKey[k]; !ok {
				oldByKey[k] = ln
			}
		}
	}
	if rel == "etc/passwd" || rel == "etc/shadow" {
		if oldRoot, ok := oldByKey["root"]; ok {
			if idx, exists := newKeys["root"]; exists {
				newLines[idx] = oldRoot
			} else {
				newLines = append(newLines, oldRoot)
				newKeys["root"] = len(newLines) - 1
			}
		}
	}
	appended := map[string]bool{}
	for _, ln := range oldLines {
		k := otaLineKey(ln)
		if k == "" {
			continue
		}
		if (rel == "etc/passwd" || rel == "etc/shadow") && k == "root" {
			continue
		}
		if _, exists := newKeys[k]; exists || appended[k] {
			continue
		}
		newLines = append(newLines, ln)
		appended[k] = true
	}
	if len(newLines) == 0 {
		return newData
	}
	return []byte(strings.Join(newLines, "\n") + "\n")
}

func otaSplitLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func otaLineKey(line string) string {
	if line == "" {
		return ""
	}
	i := strings.IndexByte(line, ':')
	if i <= 0 {
		return ""
	}
	return line[:i]
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
