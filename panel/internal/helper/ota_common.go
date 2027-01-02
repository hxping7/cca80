package helper

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// OTA 固定路径（与 initramfs 的 ota/initramfs/firerouter-ota 脚本保持一致）。
const (
	otaDir               = "/var/lib/firerouter/ota"
	otaDataStagingDir    = "/mnt/firerouter-data/ota"
	otaStagedFile        = otaDir + "/firmware.img.gz"
	otaStagedFileRootfs  = otaDir + "/rootfs.img.gz"
	otaStagedFileKernel  = otaDir + "/kernel.tar.gz"
	otaStagedFileBoot    = otaDir + "/boot.img.gz"
	otaFlagDir           = "/etc/firerouter/ota"
	otaPendingFile       = otaFlagDir + "/pending"
	otaInitrdReady       = otaFlagDir + "/initrd-ready"
	otaRestoreResultFile = otaDir + "/restore-result.json"
	otaMaxImageSize      = int64(8) << 30 // 8 GiB 上限，防止异常参数

	// otaKinds
	otaKindFull   = "full"
	otaKindRootfs = "rootfs"
	otaKindKernel = "kernel"
	otaKindBoot   = "boot"

	// Bootloader 载荷对应 eMMC raw sector 16..8191（保留 sector 0 的 MBR 分区表）。
	otaBootOffset       = int64(8192)
	otaBootPayloadBytes = int64(4<<20) - otaBootOffset
)

// validSHA256Hex 校验 64 位十六进制 sha256（大小写均可，忽略首尾空白不允许）。
func validSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// parsePositiveInt64 只接受纯十进制正整数（不接受 + / 空白 / 科学计数法）。
func parsePositiveInt64(s string, max int64) (int64, bool) {
	if s == "" || len(s) > 19 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	if max > 0 && v > max {
		return 0, false
	}
	return v, true
}

// otaFindEMMCDevice 扫描 sysBlockDir（生产为 /sys/block），返回 device/type 为
// "MMC" 的整盘块设备名（如 mmcblk1 / mmcblk2）。eMMC 编号随内核 MMC 控制器
// 探测顺序变化，不能写死 mmcblk2；SD 卡 type 为 "SD"，boot 分区名含 "boot" 均排除。
func otaFindEMMCDevice(sysBlockDir string) string {
	entries, err := os.ReadDir(sysBlockDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "mmcblk") || strings.Contains(name, "boot") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(sysBlockDir, name, "device", "type"))
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(raw)) == "MMC" {
			return name
		}
	}
	return ""
}

func otaNormalizeKind(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		return otaKindFull
	}
	return k
}

func otaKindValid(kind string) bool {
	switch kind {
	case otaKindFull, otaKindRootfs, otaKindKernel, otaKindBoot:
		return true
	}
	return false
}

// otaStagingDir 返回当前 OTA 上传包暂存目录。优先使用独立数据分区 p2 上的
// /mnt/firerouter-data/ota（空间远大于 2 GiB 的 p1 rootfs，且重启后不丢），
// 目录不存在时回退到 p1 的 /var/lib/firerouter/ota（旧布局/首次迁移兼容）。
func otaSelectStagingDir(dataDir, fallback string) string {
	if fi, err := os.Stat(dataDir); err == nil && fi.IsDir() {
		return dataDir
	}
	return fallback
}

func otaStagingDir() string {
	return otaSelectStagingDir(otaDataStagingDir, otaDir)
}

func otaStagedFileForKindAt(dir, kind string) string {
	name := "firmware.img.gz"
	switch kind {
	case otaKindRootfs:
		name = "rootfs.img.gz"
	case otaKindKernel:
		name = "kernel.tar.gz"
	case otaKindBoot:
		name = "boot.img.gz"
	}
	return filepath.Join(dir, name)
}

func otaStagedFileForKind(kind string) string {
	return otaStagedFileForKindAt(otaStagingDir(), kind)
}

func otaValidKernelRelease(rel string) bool {
	if len(rel) == 0 || len(rel) > 64 {
		return false
	}
	for i := 0; i < len(rel); i++ {
		c := rel[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '+' || c == '-'
		if !ok {
			return false
		}
		if i == 0 && (c == '.' || c == '-' || c == '+') {
			return false
		}
	}
	return !strings.Contains(rel, "..")
}

// formatOtaPending 生成 initramfs 读取的 key=value 待写入标记内容。
// kind 缺省按 full 兼容旧脚本；kernel_release 仅 kernel 模式写入。
func formatOtaPending(kind, sha256 string, size int64, imgSHA256 string, imgSize int64, kernelRelease string) string {
	s := "kind=" + kind + "\n" +
		"sha256=" + strings.ToLower(sha256) + "\n" +
		"size=" + strconv.FormatInt(size, 10) + "\n" +
		"img_sha256=" + strings.ToLower(imgSHA256) + "\n" +
		"img_size=" + strconv.FormatInt(imgSize, 10) + "\n"
	if kernelRelease != "" {
		s += "kernel_release=" + kernelRelease + "\n"
	}
	return s
}
