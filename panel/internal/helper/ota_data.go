package helper

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// OTA 用户数据无损保留（独立数据分区）。
//
// 固件镜像只占 eMMC 前 2 GiB，eMMC 其余空间划为 p2 数据分区（ext4，卷标
// firerouter-data），升级前把共享文件、站点附件、音乐、备份与代理运行数据保存
// 到 p2；full/rootfs 升级只覆盖 p1/镜像区，p2 数据块不受影响。新系统首次启动
// 通过 /etc/fstab 把 p2 挂到 /mnt/firerouter-data，并把各数据目录 bind mount
// 回原有路径，因此对应用与用户完全透明。
//
// 首次从"单分区占满整块 eMMC"的旧布局升级时，initramfs 会先离线缩小旧 p1
// 文件系统并让出 p2 起始扇区（默认 3 GiB 处），再格式化 p2 并复制数据；任何
// 一步失败都会在覆盖 p1 之前中止升级，旧系统仍可启动、数据不丢。

const (
	// ext4 卷标上限 16 字节（s_volume_name），两个卷标都必须 <=16 字符。
	otaDataLabel            = "firerouter-data" // 15 chars
	otaDataPendingLabel     = "firerouter-pend" // 15 chars
	otaDataDefaultStartSect = uint64(6291456)   // 3 GiB / 512：高于 2 GiB 镜像区并留 1 GiB 余量
	otaDataTailReserveSect  = uint64(2048)      // eMMC 末尾保留 1 MiB
	otaDataMountPoint       = "/mnt/firerouter-data"
	otaDataStagingRel       = "ota" // p2 上的 OTA 上传包暂存目录（面板/helper/initramfs 约定）
	otaDataFstabBegin       = "# >>> firerouter-data (managed by OTA)"
	otaDataFstabEnd         = "# <<< firerouter-data"
)

type otaDataPathSpec struct {
	NewRel    string
	LegacyRel string
	Owner     string // shares | panel
}

// 需要无损保留的用户数据目录（目标路径为 FireRouter 新命名空间；旧 CC-A80 路径作为迁移源）。
var otaDataPathSpecs = []otaDataPathSpec{
	{NewRel: "srv/shares", LegacyRel: "", Owner: "shares"},
	{NewRel: "var/lib/firerouter/panel/site", LegacyRel: "var/lib/cca80-panel/site", Owner: "panel"},
	{NewRel: "var/lib/firerouter/panel/music", LegacyRel: "var/lib/cca80-panel/music", Owner: "panel"},
	{NewRel: "var/lib/firerouter/panel/backups", LegacyRel: "var/lib/cca80-panel/backups", Owner: "panel"},
	{NewRel: "var/lib/firerouter/panel/proxy/configs", LegacyRel: "var/lib/cca80-panel/proxy/configs", Owner: "panel"},
	{NewRel: "var/lib/firerouter/panel/proxy/runtime", LegacyRel: "var/lib/cca80-panel/proxy/runtime", Owner: "panel"},
}

type otaDataUsage struct {
	Bytes int64    `json:"bytes"`
	Files int      `json:"files"`
	Dirs  int      `json:"dirs"`
	Paths []string `json:"paths,omitempty"`
}

type otaDataCopyResult struct {
	Files    int      `json:"files"`
	Bytes    int64    `json:"bytes"`
	Paths    []string `json:"paths,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

func otaDataRelValid(rel string) bool {
	if rel == "" || strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") {
		return false
	}
	clean := path.Clean(rel)
	return clean == rel && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}

func otaResolveDataSource(root string, spec otaDataPathSpec) (string, os.FileInfo, bool, error) {
	candidates := []string{spec.NewRel}
	if spec.LegacyRel != "" && spec.LegacyRel != spec.NewRel {
		candidates = append(candidates, spec.LegacyRel)
	}
	for _, rel := range candidates {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Lstat(abs)
		if err == nil {
			return rel, fi, true, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", nil, false, fmt.Errorf("读取数据目录 %s 失败: %w", rel, err)
		}
	}
	return "", nil, false, nil
}

// otaDataUsageAt 统计旧 rootfs 需要迁移到数据分区的用户数据体积。
func otaDataUsageAt(root string) (otaDataUsage, error) {
	var u otaDataUsage
	if root == "" {
		return u, errors.New("root 不能为空")
	}
	var walk func(abs string) error
	walk = func(abs string) error {
		fi, err := os.Lstat(abs)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			return nil
		case fi.IsDir():
			u.Dirs++
			entries, err := os.ReadDir(abs)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if err := walk(filepath.Join(abs, e.Name())); err != nil {
					return err
				}
			}
			return nil
		case fi.Mode().IsRegular():
			u.Files++
			u.Bytes += fi.Size()
			return nil
		default:
			return nil
		}
	}
	for _, spec := range otaDataPathSpecs {
		srcRel, fi, ok, err := otaResolveDataSource(root, spec)
		if err != nil {
			return u, err
		}
		if !ok {
			continue
		}
		if !fi.IsDir() {
			u.Paths = append(u.Paths, srcRel)
			if fi.Mode().IsRegular() {
				u.Files++
				u.Bytes += fi.Size()
			}
			continue
		}
		u.Paths = append(u.Paths, srcRel)
		if err := walk(filepath.Join(root, filepath.FromSlash(srcRel))); err != nil {
			return u, fmt.Errorf("统计 %s 失败: %w", srcRel, err)
		}
	}
	return u, nil
}

func otaCopyRegularFile(src, dst string, mode os.FileMode) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode&0o777)
	if err != nil {
		return 0, err
	}
	n, cpErr := io.Copy(out, in)
	closeErr := out.Close()
	if cpErr != nil {
		return n, cpErr
	}
	if closeErr != nil {
		return n, closeErr
	}
	if err := os.Chmod(dst, mode&0o777); err != nil {
		return n, err
	}
	return n, nil
}

// otaCopyTree 递归复制数据文件（保留权限/属主/符号链接）；不跟随符号链接。
func otaCopyTree(src, dst string, res *otaDataCopyResult) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	uid, gid := otaFileOwner(fi)
	mode := fi.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		link, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		_ = os.Remove(dst)
		if err := os.Symlink(link, dst); err != nil {
			return err
		}
		return otaApplyOwner(dst, uid, gid, true)
	case mode.IsDir():
		if err := os.MkdirAll(dst, mode.Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := otaCopyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), res); err != nil {
				return err
			}
		}
		if err := os.Chmod(dst, mode.Perm()); err != nil {
			return err
		}
		return otaApplyOwner(dst, uid, gid, false)
	case mode.IsRegular():
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		n, err := otaCopyRegularFile(src, dst, mode.Perm())
		if err != nil {
			return err
		}
		if err := otaApplyOwner(dst, uid, gid, false); err != nil {
			return err
		}
		res.Files++
		res.Bytes += n
		return nil
	default:
		res.Warnings = append(res.Warnings, "跳过特殊文件 "+src)
		return nil
	}
}

// otaCopyUserData 把旧 rootfs 中所有用户数据目录复制到 p2 数据分区挂载点。
func otaCopyUserData(root, dataMnt string) (otaDataCopyResult, error) {
	var res otaDataCopyResult
	if root == "" || dataMnt == "" {
		return res, errors.New("root/data 不能为空")
	}
	if fi, err := os.Stat(dataMnt); err != nil || !fi.IsDir() {
		return res, fmt.Errorf("数据分区挂载点不可用: %s", dataMnt)
	}
	for _, spec := range otaDataPathSpecs {
		if !otaDataRelValid(spec.NewRel) {
			return res, fmt.Errorf("非法数据路径: %s", spec.NewRel)
		}
		dest := filepath.Join(dataMnt, filepath.FromSlash(spec.NewRel))
		srcRel, fi, ok, err := otaResolveDataSource(root, spec)
		if err != nil {
			return res, err
		}
		if !ok {
			// 旧系统没有该目录：在数据分区建空目录占位，后续 bind mount 仍可用。
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return res, err
			}
			res.Paths = append(res.Paths, spec.NewRel+" (empty)")
			continue
		}
		if !fi.IsDir() {
			res.Warnings = append(res.Warnings, "数据路径不是目录，跳过: "+srcRel)
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return res, err
			}
			continue
		}
		if err := otaCopyTree(filepath.Join(root, filepath.FromSlash(srcRel)), dest, &res); err != nil {
			return res, fmt.Errorf("复制 %s 失败: %w", srcRel, err)
		}
		res.Paths = append(res.Paths, srcRel+" -> "+spec.NewRel)
	}
	return res, nil
}

func otaParsePasswdID(content []byte, usernames ...string) (int, int, string, bool) {
	lines := strings.Split(string(content), "\n")
	for _, want := range usernames {
		for _, ln := range lines {
			ln = strings.TrimSpace(ln)
			if ln == "" || strings.HasPrefix(ln, "#") {
				continue
			}
			parts := strings.Split(ln, ":")
			if len(parts) < 4 || parts[0] != want {
				continue
			}
			uid, err1 := strconv.Atoi(parts[2])
			gid, err2 := strconv.Atoi(parts[3])
			if err1 == nil && err2 == nil && uid >= 0 && gid >= 0 {
				return uid, gid, want, true
			}
		}
	}
	return 0, 0, "", false
}

func otaParseGroupGID(content []byte, names ...string) (int, string, bool) {
	lines := strings.Split(string(content), "\n")
	for _, want := range names {
		for _, ln := range lines {
			parts := strings.Split(strings.TrimSpace(ln), ":")
			if len(parts) < 3 || parts[0] != want {
				continue
			}
			gid, err := strconv.Atoi(parts[2])
			if err == nil && gid >= 0 {
				return gid, want, true
			}
		}
	}
	return 0, "", false
}

// otaChownTree 递归设置数据目录属主（不跟随符号链接）。
func otaChownTree(abs string, uid, gid int) error {
	return filepath.Walk(abs, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		symlink := fi.Mode()&os.ModeSymlink != 0
		return otaApplyOwner(p, uid, gid, symlink)
	})
}

// otaWriteDataFstab 在 root/etc/fstab 中写入数据分区挂载与 bind mount 条目。
func otaWriteDataFstab(root, fsUUID string) error {
	if root == "" || fsUUID == "" {
		return errors.New("root/uuid 不能为空")
	}
	for _, r := range fsUUID {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') || r == '-') {
			return fmt.Errorf("非法文件系统 UUID: %q", fsUUID)
		}
	}
	fstabAbs := otaDestPath(root, "etc/fstab")
	old, err := os.ReadFile(fstabAbs)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var kept []string
	inBlock := false
	for _, ln := range strings.Split(string(old), "\n") {
		trim := strings.TrimSpace(ln)
		if trim == otaDataFstabBegin {
			inBlock = true
			continue
		}
		if inBlock {
			if trim == otaDataFstabEnd {
				inBlock = false
			}
			continue
		}
		if trim != "" {
			kept = append(kept, ln)
		}
	}
	var b strings.Builder
	for _, ln := range kept {
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	b.WriteString(otaDataFstabBegin + "\n")
	b.WriteString(fmt.Sprintf("UUID=%s %s ext4 defaults,noatime,nofail 0 2\n", fsUUID, otaDataMountPoint))
	for _, spec := range otaDataPathSpecs {
		b.WriteString(fmt.Sprintf("%s/%s %s none bind,nofail,x-systemd.requires-mounts-for=%s 0 0\n",
			otaDataMountPoint, spec.NewRel, "/"+spec.NewRel, otaDataMountPoint))
	}
	b.WriteString(otaDataFstabEnd + "\n")
	return otaWriteFileAtomic(root, "etc/fstab", []byte(b.String()), 0o644, 0, 0)
}

// otaLinkDataPartition 把数据分区接入新系统：
//   - 在 p2 上确保数据目录存在，并把面板数据目录属主设为新系统的 firerouter（或 cca80）用户；
//   - 在新 rootfs 中创建挂载点/目录并写 /etc/fstab（p2 挂载 + bind mounts）。
func otaLinkDataPartition(root, dataMnt, fsUUID string, res *OtaRestoreResult) error {
	if root == "" || dataMnt == "" || fsUUID == "" {
		return errors.New("root/data-mnt/uuid 不能为空")
	}
	if fi, err := os.Stat(dataMnt); err != nil || !fi.IsDir() {
		return fmt.Errorf("数据分区挂载点不可用: %s", dataMnt)
	}
	if res == nil {
		res = &OtaRestoreResult{}
	}

	// 查找新系统面板运行用户（firerouter，兼容旧 cca80）。
	var uid, gid int
	uid, gid = 0, 0
	ownerName := ""
	if raw, err := os.ReadFile(otaDestPath(root, "etc/passwd")); err == nil {
		if u, g, name, ok := otaParsePasswdID(raw, "firerouter", "cca80"); ok {
			uid, gid, ownerName = u, g, name
		}
	}
	if raw, err := os.ReadFile(otaDestPath(root, "etc/group")); err == nil {
		if g, gname, ok := otaParseGroupGID(raw, "firerouter", "cca80"); ok {
			_ = gname
			if ownerName != "" && (gname == ownerName || ownerName == "firerouter") {
				gid = g
			}
		}
	}

	// p2 上的 OTA 暂存目录：面板上传大固件包优先落到这里，避免占用 2 GiB 的 p1。
	stageAbs := filepath.Join(dataMnt, filepath.FromSlash(otaDataStagingRel))
	if err := os.MkdirAll(stageAbs, 0o750); err != nil {
		return fmt.Errorf("创建 OTA 暂存目录 %s 失败: %w", otaDataStagingRel, err)
	}
	if err := os.Chmod(stageAbs, 0o750); err != nil {
		return fmt.Errorf("设置 OTA 暂存目录权限失败: %w", err)
	}
	if ownerName != "" {
		if err := otaApplyOwner(stageAbs, uid, gid, false); err != nil {
			return fmt.Errorf("设置 OTA 暂存目录属主失败: %w", err)
		}
	}

	for _, spec := range otaDataPathSpecs {
		if !otaDataRelValid(spec.NewRel) {
			return fmt.Errorf("非法数据路径: %s", spec.NewRel)
		}
		srcAbs := filepath.Join(dataMnt, filepath.FromSlash(spec.NewRel))
		if fi, err := os.Stat(srcAbs); err != nil || !fi.IsDir() {
			if err := os.MkdirAll(srcAbs, 0o755); err != nil {
				return fmt.Errorf("创建数据目录 %s 失败: %w", spec.NewRel, err)
			}
		}
		if spec.Owner == "panel" && ownerName != "" {
			if err := otaChownTree(srcAbs, uid, gid); err != nil {
				return fmt.Errorf("设置 %s 属主失败: %w", spec.NewRel, err)
			}
		}

		// 新 rootfs 中的 bind mount 目标目录。
		destAbs := otaDestPath(root, spec.NewRel)
		if err := os.MkdirAll(filepath.Dir(destAbs), 0o755); err != nil {
			return err
		}
		if fi, err := os.Lstat(destAbs); err == nil {
			if fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
				// 保留已有目录即可；bind mount 会覆盖其内容。
			} else {
				if err := os.RemoveAll(destAbs); err != nil {
					return err
				}
				if err := os.MkdirAll(destAbs, 0o755); err != nil {
					return err
				}
			}
		} else if errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(destAbs, 0o755); err != nil {
				return err
			}
		} else {
			return err
		}
	}
	if err := os.MkdirAll(otaDestPath(root, strings.TrimPrefix(otaDataMountPoint, "/")), 0o755); err != nil {
		return err
	}
	if err := otaWriteDataFstab(root, fsUUID); err != nil {
		return err
	}
	res.DataPreserved = true
	res.DataMount = otaDataMountPoint
	return nil
}

// ---- MBR / ext4 纯字节辅助（便于单测） ----

type otaMbrPartition struct {
	Index       int
	Status      byte
	Type        byte
	StartSector uint64
	Sectors     uint64
}

func otaFormatExt4UUID(b []byte) string {
	if len(b) < 16 {
		return ""
	}
	h := hex.EncodeToString(b[:16])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func otaParseMbr(sector []byte) ([]otaMbrPartition, error) {
	if len(sector) < 512 || sector[510] != 0x55 || sector[511] != 0xAA {
		return nil, errors.New("MBR 签名缺失")
	}
	out := make([]otaMbrPartition, 0, 4)
	for i := 0; i < 4; i++ {
		off := 446 + i*16
		p := otaMbrPartition{
			Index:       i + 1,
			Status:      sector[off],
			Type:        sector[off+4],
			StartSector: uint64(binary.LittleEndian.Uint32(sector[off+8 : off+12])),
			Sectors:     uint64(binary.LittleEndian.Uint32(sector[off+12 : off+16])),
		}
		out = append(out, p)
	}
	return out, nil
}

func otaSetMbrPartition(sector []byte, index int, ptype byte, start, sectors uint64) error {
	if len(sector) < 512 || index < 1 || index > 4 {
		return errors.New("MBR/分区索引非法")
	}
	if ptype == 0 {
		for i := 446 + (index-1)*16; i < 446+index*16; i++ {
			sector[i] = 0
		}
		return nil
	}
	if start == 0 || sectors == 0 || start > 0xFFFFFFFF || sectors > 0xFFFFFFFF || start+sectors > 0x100000000 {
		return fmt.Errorf("分区参数超出 MBR 范围 start=%d sectors=%d", start, sectors)
	}
	off := 446 + (index-1)*16
	sector[off] = 0
	sector[off+1], sector[off+2], sector[off+3] = 0xFE, 0xFF, 0xFF
	sector[off+4] = ptype
	sector[off+5], sector[off+6], sector[off+7] = 0xFE, 0xFF, 0xFF
	binary.LittleEndian.PutUint32(sector[off+8:off+12], uint32(start))
	binary.LittleEndian.PutUint32(sector[off+12:off+16], uint32(sectors))
	return nil
}

type otaExt4Super struct {
	Valid     bool
	BlockSize uint64
	UUID      string
	Label     string
}

func otaParseExt4Super(sb []byte) otaExt4Super {
	var out otaExt4Super
	if len(sb) < 256 {
		return out
	}
	if binary.LittleEndian.Uint16(sb[56:58]) != 0xEF53 {
		return out
	}
	logBlock := binary.LittleEndian.Uint32(sb[24:28])
	if logBlock > 6 {
		return out
	}
	out.BlockSize = uint64(1024) << logBlock
	out.UUID = otaFormatExt4UUID(sb[104:120])
	raw := sb[120:136]
	if i := strings.IndexByte(string(raw), 0); i >= 0 {
		raw = raw[:i]
	}
	out.Label = string(raw)
	out.Valid = out.UUID != "" && out.BlockSize > 0
	return out
}
