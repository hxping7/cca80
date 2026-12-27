//go:build linux

package helper

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func cmdOtaStatus() int {
	supported := false
	if _, err := os.Stat(otaInitrdReady); err == nil {
		if _, err2 := os.Stat("/boot/uInitrd"); err2 == nil {
			supported = true
		}
	}
	_, armedErr := os.Stat(otaPendingFile)
	var lastRestore any
	if raw, err := os.ReadFile(otaRestoreResultFile); err == nil {
		var r OtaRestoreResult
		if json.Unmarshal(raw, &r) == nil && r.Status != "" {
			lastRestore = r
		}
	}
	writeOK(map[string]any{
		"supported":     supported,
		"pending_armed": armedErr == nil,
		"free_bytes":    otaFreeBytes(),
		"disk_bytes":    otaDiskBytes(),
		"last_restore":  lastRestore,
	})
	return 0
}

// otaFreeBytes 返回 OTA 暂存目录所在文件系统的可用空间；目录不存在时回退到 /var/lib。
func otaFreeBytes() int64 {
	path := otaDir
	if _, err := os.Stat(path); err != nil {
		path = "/var/lib"
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	// Bavail 是普通用户可用块数，比 Bfree 更保守（ext4 保留块不计）。
	return int64(st.Bavail) * int64(st.Bsize)
}

// otaDiskBytes 返回 eMMC 整盘字节数（动态识别 sysfs 中 type=MMC 的 mmcblk*，
// /sys/block/<dev>/size 单位为 512B 扇区；设备名可能是 mmcblk1 或 mmcblk2）。
func otaDiskBytes() int64 {
	name := otaFindEMMCDevice("/sys/block")
	if name == "" {
		return 0
	}
	raw, err := os.ReadFile("/sys/block/" + name + "/size")
	if err != nil {
		return 0
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || n == 0 {
		return 0
	}
	return int64(n) * 512
}

func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func cmdOtaArm(args []string) int {
	sha, _ := flagString(args, "sha256")
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !validSHA256Hex(sha) {
		return writeErr("invalid_argument", "--sha256 需为 64 位十六进制字符串")
	}
	sizeStr, _ := flagString(args, "size")
	size, ok := parsePositiveInt64(sizeStr, otaMaxImageSize)
	if !ok {
		return writeErr("invalid_argument", "--size 需为正整数（压缩包字节数）")
	}
	imgSHA, _ := flagString(args, "img-sha256")
	imgSHA = strings.ToLower(strings.TrimSpace(imgSHA))
	if !validSHA256Hex(imgSHA) {
		return writeErr("invalid_argument", "--img-sha256 需为 64 位十六进制字符串")
	}
	imgSizeStr, _ := flagString(args, "img-size")
	imgSize, ok := parsePositiveInt64(imgSizeStr, otaMaxImageSize)
	if !ok {
		return writeErr("invalid_argument", "--img-size 需为正整数（解压后镜像字节数）")
	}

	if _, err := os.Stat(otaInitrdReady); err != nil {
		return writeErr("ota_not_supported", "当前系统未启用 OTA（缺少 initramfs 写入支持），请先烧录支持 OTA 的新镜像")
	}
	if _, err := os.Stat("/boot/uInitrd"); err != nil {
		return writeErr("ota_not_supported", "未找到 /boot/uInitrd，无法在重启时写入固件")
	}
	if _, err := os.Stat(otaPendingFile); err == nil {
		return writeErr("ota_pending_exists", "已存在待执行的固件写入标记，请先解除或直接重启完成升级")
	}
	fi, err := os.Lstat(otaStagedFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return writeErr("ota_staged_missing", "未找到已上传的固件文件，请先上传固件")
		}
		return writeErr("ota_staged_missing", "无法读取已上传的固件文件："+err.Error())
	}
	if !fi.Mode().IsRegular() {
		return writeErr("ota_staged_invalid", "暂存固件不是普通文件")
	}
	if fi.Size() != size {
		return writeErr("ota_size_mismatch", fmt.Sprintf("暂存固件大小不一致（实际 %d，声明 %d），请重新上传", fi.Size(), size))
	}
	gotSHA, _, err := sha256File(otaStagedFile)
	if err != nil {
		return writeErr("ota_hash_failed", "读取暂存固件失败："+err.Error())
	}
	if gotSHA != sha {
		return writeErr("ota_sha_mismatch", "暂存固件 sha256 与声明不一致，请重新上传或重新校验")
	}
	if disk := otaDiskBytes(); disk > 0 && imgSize > disk {
		return writeErr("ota_image_too_large", fmt.Sprintf("镜像大小 %d 字节超过 eMMC 容量 %d 字节", imgSize, disk))
	}

	if err := os.MkdirAll(otaFlagDir, 0o755); err != nil {
		return writeErr("ota_arm_failed", "创建 OTA 标记目录失败："+err.Error())
	}
	content := formatOtaPending(sha, size, imgSHA, imgSize)
	if err := writeAtomic(otaPendingFile, []byte(content), 0o600); err != nil {
		return writeErr("ota_arm_failed", "写入 OTA 标记失败："+err.Error())
	}
	_ = os.Chmod(otaPendingFile, 0o600)
	syscall.Sync()
	writeOK(map[string]any{
		"sha256":     sha,
		"size":       size,
		"img_sha256": imgSHA,
		"img_size":   imgSize,
		"message":    "已写入升级标记；重启后将由 initramfs 校验并写入 eMMC",
	})
	return 0
}

func cmdOtaDisarm() int {
	if err := os.Remove(otaPendingFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return writeErr("ota_disarm_failed", "删除 OTA 标记失败："+err.Error())
	}
	syscall.Sync()
	writeOK(map[string]any{"pending_armed": false, "message": "已解除固件写入标记"})
	return 0
}

// cmdOtaSnapshot：initramfs 写盘前把旧系统 rootfs 的配置打包到 RAM 归档。
func cmdOtaSnapshot(args []string) int {
	root, _ := flagString(args, "root")
	if root == "" {
		return writeErr("invalid_argument", "缺少参数 --root")
	}
	out, _ := flagString(args, "out")
	if out == "" {
		return writeErr("invalid_argument", "缺少参数 --out")
	}
	stats, err := otaSnapshotConfig(root, out)
	if err != nil {
		return writeErr("ota_snapshot_failed", err.Error())
	}
	writeOK(map[string]any{
		"out":      out,
		"files":    stats.Files,
		"bytes":    stats.Bytes,
		"warnings": stats.Warnings,
	})
	return 0
}

// cmdOtaRestore：整盘写入新镜像后，把 RAM 中的配置归档恢复到新 p1。
func cmdOtaRestore(args []string) int {
	root, _ := flagString(args, "root")
	if root == "" {
		return writeErr("invalid_argument", "缺少参数 --root")
	}
	in, _ := flagString(args, "in")
	if in == "" {
		return writeErr("invalid_argument", "缺少参数 --in")
	}
	res := OtaRestoreConfig(root, in)
	writeJSON(map[string]any{
		"ok":     res.Status == "ok",
		"result": res,
	})
	if res.Status != "ok" {
		return 1
	}
	return 0
}

func cmdOtaReboot() int {
	if _, err := runCmd("systemctl", "reboot", "--no-block"); err != nil {
		// 兜底：systemd/dbus 异常时直接触发内核重启，确保标记写入后一定自动重启。
		syscall.Sync()
		if rerr := syscall.Reboot(syscall.LINUX_REBOOT_CMD_RESTART); rerr != nil {
			return writeErr("ota_reboot_failed", "触发重启失败："+err.Error()+"；直接重启失败："+rerr.Error())
		}
	}
	writeOK(map[string]any{"rebooting": true, "message": "系统即将重启"})
	return 0
}
