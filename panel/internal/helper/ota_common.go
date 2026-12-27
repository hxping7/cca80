package helper

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// OTA 固定路径（与 initramfs 的 ota/initramfs/cca80-ota 脚本保持一致）。
const (
	otaDir          = "/var/lib/cca80-ota"
	otaStagedFile   = otaDir + "/firmware.img.gz"
	otaFlagDir      = "/etc/cca80-ota"
	otaPendingFile       = otaFlagDir + "/pending"
	otaInitrdReady       = otaFlagDir + "/initrd-ready"
	otaRestoreResultFile = otaDir + "/restore-result.json"
	otaMaxImageSize      = int64(8) << 30 // 8 GiB 上限，防止异常参数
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

// formatOtaPending 生成 initramfs 读取的 key=value 待写入标记内容。
func formatOtaPending(sha256 string, size int64, imgSHA256 string, imgSize int64) string {
	return "sha256=" + strings.ToLower(sha256) + "\n" +
		"size=" + strconv.FormatInt(size, 10) + "\n" +
		"img_sha256=" + strings.ToLower(imgSHA256) + "\n" +
		"img_size=" + strconv.FormatInt(imgSize, 10) + "\n"
}
