//go:build linux

package helper

import (
	"compress/gzip"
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
	"time"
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
	path := otaStagingDir()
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
	kindRaw, _ := flagString(args, "kind")
	kind := otaNormalizeKind(kindRaw)
	if !otaKindValid(kind) {
		return writeErr("invalid_argument", "--kind 需为 full / rootfs / kernel / boot")
	}
	kernelRelease, _ := flagString(args, "kernel-release")
	kernelRelease = strings.TrimSpace(kernelRelease)
	if kind == otaKindKernel && !otaValidKernelRelease(kernelRelease) {
		return writeErr("invalid_argument", "--kernel-release 非法或缺失")
	}
	if kind != otaKindKernel {
		kernelRelease = ""
	}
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
		return writeErr("invalid_argument", "--img-size 需为正整数（解压后载荷字节数）")
	}

	if _, err := os.Stat(otaInitrdReady); err != nil {
		return writeErr("ota_not_supported", "当前系统未启用 OTA（缺少 initramfs 写入支持），请先烧录支持 OTA 的新镜像")
	}
	if _, err := os.Stat("/boot/uInitrd"); err != nil {
		return writeErr("ota_not_supported", "未找到 /boot/uInitrd，无法在重启时执行升级")
	}
	if _, err := os.Stat(otaPendingFile); err == nil {
		return writeErr("ota_pending_exists", "已存在待执行的升级标记，请先解除或直接重启完成升级")
	}
	stagedFile := otaStagedFileForKind(kind)
	fi, err := os.Lstat(stagedFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return writeErr("ota_staged_missing", "未找到已上传的升级包，请先上传升级包")
		}
		return writeErr("ota_staged_missing", "无法读取已上传的升级包："+err.Error())
	}
	if !fi.Mode().IsRegular() {
		return writeErr("ota_staged_invalid", "暂存升级包不是普通文件")
	}
	if fi.Size() != size {
		return writeErr("ota_size_mismatch", fmt.Sprintf("暂存升级包大小不一致（实际 %d，声明 %d），请重新上传", fi.Size(), size))
	}
	gotSHA, _, err := sha256File(stagedFile)
	if err != nil {
		return writeErr("ota_hash_failed", "读取暂存升级包失败："+err.Error())
	}
	if gotSHA != sha {
		return writeErr("ota_sha_mismatch", "暂存升级包 sha256 与声明不一致，请重新上传或重新校验")
	}
	disk := otaDiskBytes()
	switch kind {
	case otaKindFull:
		if disk > 0 && imgSize > disk {
			return writeErr("ota_image_too_large", fmt.Sprintf("镜像大小 %d 字节超过 eMMC 容量 %d 字节", imgSize, disk))
		}
	case otaKindRootfs:
		if disk > 0 {
			if maxPart := disk - otaBootOffset; maxPart > 0 && imgSize > maxPart {
				return writeErr("ota_image_too_large", fmt.Sprintf("rootfs 镜像大小 %d 字节超过 p1 可用容量 %d 字节", imgSize, maxPart))
			}
		}
	case otaKindKernel:
		if free := otaFreeBytes(); free > 0 {
			const reserve = int64(64 << 20)
			if imgSize+reserve > free {
				return writeErr("ota_no_space", fmt.Sprintf("升级内核需要约 %d MB 可用空间，当前仅剩 %d MB", (imgSize+reserve)>>20, free>>20))
			}
		}
	case otaKindBoot:
		if imgSize != otaBootPayloadBytes {
			return writeErr("invalid_argument", fmt.Sprintf("bootloader 载荷大小必须为 %d 字节", otaBootPayloadBytes))
		}
	}

	if err := os.MkdirAll(otaFlagDir, 0o755); err != nil {
		return writeErr("ota_arm_failed", "创建 OTA 标记目录失败："+err.Error())
	}
	content := formatOtaPending(kind, sha, size, imgSHA, imgSize, kernelRelease)
	if err := writeAtomic(otaPendingFile, []byte(content), 0o600); err != nil {
		return writeErr("ota_arm_failed", "写入 OTA 标记失败："+err.Error())
	}
	_ = os.Chmod(otaPendingFile, 0o600)
	syscall.Sync()
	msg := "已写入升级标记；重启后将由 initramfs 校验并执行升级"
	switch kind {
	case otaKindRootfs:
		msg = "已写入升级标记；重启后仅更新 rootfs 分区（保留 bootloader 并恢复用户配置）"
	case otaKindKernel:
		msg = "已写入升级标记；重启后仅更新内核/DTB/initrd/模块（不覆盖 rootfs 配置）"
	case otaKindBoot:
		msg = "已写入升级标记；重启后仅更新 raw bootloader（保留 MBR 分区表）"
	}
	out := map[string]any{
		"kind":       kind,
		"sha256":     sha,
		"size":       size,
		"img_sha256": imgSHA,
		"img_size":   imgSize,
		"message":    msg,
	}
	if kernelRelease != "" {
		out["kernel_release"] = kernelRelease
	}
	writeOK(out)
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

// cmdOtaRestore：写入新 rootfs 后，把 RAM 中的配置归档恢复到新 p1。
func cmdOtaRestore(args []string) int {
	root, _ := flagString(args, "root")
	if root == "" {
		return writeErr("invalid_argument", "缺少参数 --root")
	}
	in, _ := flagString(args, "in")
	if in == "" {
		return writeErr("invalid_argument", "缺少参数 --in")
	}
	mode, _ := flagString(args, "mode")
	mode = otaNormalizeKind(mode)
	if mode != otaKindFull && mode != otaKindRootfs {
		mode = otaKindFull
	}
	dataMnt, _ := flagString(args, "data-mnt")
	dataUUID, _ := flagString(args, "data-uuid")
	res := otaRestoreConfigModeData(root, in, mode, dataMnt, dataUUID)
	writeJSON(map[string]any{
		"ok":     res.Status == "ok",
		"result": res,
	})
	if res.Status != "ok" {
		return 1
	}
	return 0
}

// cmdOtaBootApply：把 RAM 中的 raw bootloader 载荷写入 eMMC sector 16..8191，
// 保留 sector 0 的 MBR 分区表，并在 root 上记录升级结果。
func cmdOtaBootApply(args []string) int {
	root, _ := flagString(args, "root")
	if root == "" {
		return writeErr("invalid_argument", "缺少参数 --root")
	}
	dev, _ := flagString(args, "dev")
	if dev == "" || !strings.HasPrefix(dev, "/dev/") {
		return writeErr("invalid_argument", "缺少或非法的 --dev（需为 /dev/... 块设备）")
	}
	in, _ := flagString(args, "in")
	if in == "" {
		return writeErr("invalid_argument", "缺少参数 --in")
	}
	if fi, err := os.Stat(dev); err != nil || fi.Mode()&os.ModeDevice == 0 {
		return writeErr("ota_boot_invalid", "bootloader 目标不是块设备："+dev)
	}
	f, err := os.Open(in)
	if err != nil {
		return writeErr("ota_boot_invalid", "打开 bootloader 载荷失败："+err.Error())
	}
	gzr, err := gzip.NewReader(f)
	if err != nil {
		_ = f.Close()
		return writeErr("ota_boot_invalid", "bootloader 载荷不是合法 gzip："+err.Error())
	}
	payload, rerr := io.ReadAll(io.LimitReader(gzr, otaBootPayloadBytes+1))
	_ = gzr.Close()
	_ = f.Close()
	failResult := func(msg string) int {
		res := OtaRestoreResult{Mode: otaKindBoot, Status: "failed", Time: time.Now().UTC().Format(time.RFC3339), Error: msg}
		_ = writeOtaResultFile(root, res)
		return writeErr("ota_boot_failed", msg)
	}
	if rerr != nil {
		return failResult("解压 bootloader 载荷失败：" + rerr.Error())
	}
	if int64(len(payload)) != otaBootPayloadBytes {
		return failResult(fmt.Sprintf("bootloader 载荷大小为 %d 字节，应为 %d 字节", len(payload), otaBootPayloadBytes))
	}
	if string(payload[4:12]) != "eGON.BT0" {
		return failResult("bootloader 载荷缺少全志 eGON.BT0 头")
	}
	df, err := os.OpenFile(dev, os.O_WRONLY, 0)
	if err != nil {
		return failResult("打开 eMMC 设备失败：" + err.Error())
	}
	defer df.Close()
	old := make([]byte, len(payload))
	oldN, oldErr := df.ReadAt(old, otaBootOffset)
	n, werr := df.WriteAt(payload, otaBootOffset)
	if werr == nil && n != len(payload) {
		werr = io.ErrShortWrite
	}
	if werr != nil {
		if oldErr == nil && oldN == len(old) {
			_, _ = df.WriteAt(old, otaBootOffset)
		}
		_ = df.Sync()
		return failResult("写入 bootloader 失败：" + werr.Error())
	}
	if serr := df.Sync(); serr != nil {
		if oldErr == nil && oldN == len(old) {
			_, _ = df.WriteAt(old, otaBootOffset)
			_ = df.Sync()
		}
		return failResult("同步 bootloader 写入失败：" + serr.Error())
	}
	res := OtaRestoreResult{Mode: otaKindBoot, Status: "ok", Time: time.Now().UTC().Format(time.RFC3339)}
	if err := writeOtaResultFile(root, res); err != nil {
		res.Warnings = append(res.Warnings, "写入升级结果失败: "+err.Error())
	}
	writeJSON(map[string]any{
		"ok":     true,
		"mode":   otaKindBoot,
		"offset": otaBootOffset,
		"size":   len(payload),
		"result": res,
	})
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
