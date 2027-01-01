//go:build linux

package helper

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	ioctlBLKRRPART = 0x125F
	blkGetSize64   = 0x80081272
)

type otaDataDeviceInfo struct {
	State           string `json:"state"` // absent | pending | ready | unknown
	Dev             string `json:"dev"`
	Start           uint64 `json:"start,omitempty"`
	End             uint64 `json:"end,omitempty"`
	UUID            string `json:"uuid,omitempty"`
	Label           string `json:"label,omitempty"`
	P1Start         uint64 `json:"p1_start"`
	P1Sectors       uint64 `json:"p1_sectors"`
	P1End           uint64 `json:"p1_end"`
	P1BlockSize     uint64 `json:"p1_block_size"`
	ResizeRequired  bool   `json:"resize_required"`
	ResizeBlocks    uint64 `json:"resize_blocks,omitempty"`
	DiskSectors     uint64 `json:"disk_sectors"`
	P2CapacityBytes uint64 `json:"p2_capacity_bytes"`
}

func otaDevBlockSectors(dev string) (uint64, error) {
	// sysfs 在正常系统与 initramfs devtmpfs 下都可用。
	if raw, err := os.ReadFile(filepath.Join("/sys/class/block", filepath.Base(dev), "size")); err == nil {
		s := strings.TrimSpace(string(raw))
		if v, err := strconv.ParseUint(s, 10, 64); err == nil && v > 0 {
			return v, nil
		}
	}
	f, err := os.Open(dev)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var size uint64
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), blkGetSize64, uintptr(unsafe.Pointer(&size)))
	if errno != 0 {
		return 0, fmt.Errorf("BLKGETSIZE64: %w", errno)
	}
	return size / 512, nil
}

func otaReadDevAt(dev string, off int64, n int) ([]byte, error) {
	f, err := os.Open(dev)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, off); err != nil {
		return nil, err
	}
	return buf, nil
}

func otaReadExt4SuperAt(dev string, startSector uint64) (otaExt4Super, error) {
	sb, err := otaReadDevAt(dev, int64(startSector)*512+1024, 1024)
	if err != nil {
		return otaExt4Super{}, err
	}
	return otaParseExt4Super(sb), nil
}

func otaInspectDataDevice(dev string, wantStart uint64) (otaDataDeviceInfo, error) {
	info := otaDataDeviceInfo{Dev: dev, State: "unknown"}
	if wantStart == 0 {
		wantStart = otaDataDefaultStartSect
	}
	if !strings.HasPrefix(dev, "/dev/") {
		return info, fmt.Errorf("非法设备路径: %s", dev)
	}
	if fi, err := os.Stat(dev); err != nil {
		return info, err
	} else if fi.Mode()&os.ModeDevice == 0 {
		return info, fmt.Errorf("不是块设备: %s", dev)
	}
	diskSectors, err := otaDevBlockSectors(dev)
	if err != nil {
		return info, err
	}
	info.DiskSectors = diskSectors
	if diskSectors < 4096 {
		return info, fmt.Errorf("设备扇区数异常: %d", diskSectors)
	}
	mbr, err := otaReadDevAt(dev, 0, 512)
	if err != nil {
		return info, err
	}
	parts, err := otaParseMbr(mbr)
	if err != nil {
		return info, err
	}
	p1, p2 := parts[0], parts[1]
	if p1.Type != 0x83 || p1.StartSector == 0 || p1.Sectors == 0 {
		return info, errors.New("MBR 中 p1 分区条目缺失或类型异常")
	}
	info.P1Start = p1.StartSector
	info.P1Sectors = p1.Sectors
	info.P1End = p1.StartSector + p1.Sectors - 1
	if p1.StartSector+p1.Sectors > diskSectors {
		return info, fmt.Errorf("p1 超出设备范围: end=%d disk=%d", info.P1End, diskSectors)
	}
	p1sb, err := otaReadExt4SuperAt(dev, p1.StartSector)
	if err != nil {
		return info, err
	}
	if !p1sb.Valid {
		return info, errors.New("p1 不是合法 ext4 文件系统")
	}
	info.P1BlockSize = p1sb.BlockSize

	tailEnd := diskSectors - 1
	if diskSectors > otaDataTailReserveSect+1 {
		tailEnd = diskSectors - otaDataTailReserveSect - 1
	}
	info.State = "absent"
	info.Start = wantStart
	info.End = tailEnd

	if p2.Type != 0 {
		start := p2.StartSector
		end := p2.StartSector + p2.Sectors - 1
		if start == 0 || p2.Sectors == 0 || end >= diskSectors {
			info.State = "unknown"
			return info, nil
		}
		sb, err := otaReadExt4SuperAt(dev, start)
		if err == nil && sb.Valid {
			info.Label = sb.Label
			info.UUID = sb.UUID
			switch sb.Label {
			case otaDataLabel:
				info.State = "ready"
				info.Start = start
				info.End = end
				info.P2CapacityBytes = p2.Sectors * 512
				return info, nil
			case otaDataPendingLabel:
				info.State = "pending"
				info.Start = start
				info.End = end
				info.P2CapacityBytes = p2.Sectors * 512
				return info, nil
			default:
				info.State = "unknown"
				return info, nil
			}
		}
		// p2 有非空条目但没有合法 ext4 super：未知分区，绝不能覆盖。
		info.State = "unknown"
		return info, nil
	}

	if info.Start > tailEnd || info.Start <= info.P1Start {
		return info, fmt.Errorf("数据分区起始扇区非法: start=%d tail=%d", info.Start, tailEnd)
	}
	p2Sectors := tailEnd - info.Start + 1
	info.P2CapacityBytes = p2Sectors * 512
	// 旧布局 p1 占过了数据分区起点：需要离线缩小旧 rootfs。
	if info.P1End >= info.Start {
		info.ResizeRequired = true
		if info.P1BlockSize == 0 {
			return info, errors.New("p1 文件系统块大小异常")
		}
		targetSectors := info.Start - info.P1Start
		targetBytes := targetSectors * 512
		info.ResizeBlocks = targetBytes / info.P1BlockSize
		if info.ResizeBlocks == 0 {
			return info, errors.New("p1 缩小目标大小异常")
		}
	}
	return info, nil
}

func otaKV(kv [][2]string) {
	for _, p := range kv {
		fmt.Printf("%s=%s\n", p[0], p[1])
	}
}

func cmdOtaDataInfo(args []string) int {
	dev, _ := flagString(args, "dev")
	if dev == "" {
		return writeErr("invalid_argument", "缺少参数 --dev")
	}
	var wantStart uint64 = otaDataDefaultStartSect
	if raw, ok := flagString(args, "data-start"); ok && raw != "" {
		v, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || v == 0 {
			return writeErr("invalid_argument", "非法 --data-start")
		}
		wantStart = v
	}
	info, err := otaInspectDataDevice(dev, wantStart)
	if err != nil {
		return writeErr("ota_data_info_failed", err.Error())
	}
	if format, _ := flagString(args, "format"); format == "kv" {
		resizeReq := "false"
		if info.ResizeRequired {
			resizeReq = "true"
		}
		otaKV([][2]string{
			{"state", info.State},
			{"start", strconv.FormatUint(info.Start, 10)},
			{"end", strconv.FormatUint(info.End, 10)},
			{"uuid", info.UUID},
			{"label", info.Label},
			{"p1_start", strconv.FormatUint(info.P1Start, 10)},
			{"p1_sectors", strconv.FormatUint(info.P1Sectors, 10)},
			{"p1_end", strconv.FormatUint(info.P1End, 10)},
			{"p1_block_size", strconv.FormatUint(info.P1BlockSize, 10)},
			{"resize_required", resizeReq},
			{"resize_blocks", strconv.FormatUint(info.ResizeBlocks, 10)},
			{"disk_sectors", strconv.FormatUint(info.DiskSectors, 10)},
			{"p2_capacity_bytes", strconv.FormatUint(info.P2CapacityBytes, 10)},
		})
		return 0
	}
	writeOK(map[string]any{"info": info})
	return 0
}

func cmdOtaDataUsage(args []string) int {
	root, _ := flagString(args, "root")
	if root == "" {
		return writeErr("invalid_argument", "缺少参数 --root")
	}
	u, err := otaDataUsageAt(root)
	if err != nil {
		return writeErr("ota_data_usage_failed", err.Error())
	}
	if format, _ := flagString(args, "format"); format == "kv" {
		otaKV([][2]string{
			{"bytes", strconv.FormatInt(u.Bytes, 10)},
			{"files", strconv.Itoa(u.Files)},
			{"dirs", strconv.Itoa(u.Dirs)},
			{"paths", strings.Join(u.Paths, ",")},
		})
		return 0
	}
	writeOK(map[string]any{"usage": u})
	return 0
}

func cmdOtaDataCopy(args []string) int {
	root, _ := flagString(args, "root")
	if root == "" {
		return writeErr("invalid_argument", "缺少参数 --root")
	}
	data, _ := flagString(args, "data")
	if data == "" {
		return writeErr("invalid_argument", "缺少参数 --data")
	}
	res, err := otaCopyUserData(root, data)
	if err != nil {
		return writeErr("ota_data_copy_failed", err.Error())
	}
	if format, _ := flagString(args, "format"); format == "kv" {
		otaKV([][2]string{
			{"files", strconv.Itoa(res.Files)},
			{"bytes", strconv.FormatInt(res.Bytes, 10)},
			{"paths", strings.Join(res.Paths, ";")},
			{"warnings", strings.Join(res.Warnings, ";")},
		})
		return 0
	}
	writeOK(map[string]any{"result": res})
	return 0
}

// cmdOtaDataPartition 修改 MBR：可选把 p1 缩到数据分区起始前，并写入 p2 条目；
// 随后通知内核重新读取分区表（BLKRRPART）。
func cmdOtaDataPartition(args []string) int {
	dev, _ := flagString(args, "dev")
	if dev == "" || !strings.HasPrefix(dev, "/dev/") {
		return writeErr("invalid_argument", "缺少或非法的 --dev")
	}
	startRaw, _ := flagString(args, "start")
	endRaw, _ := flagString(args, "end")
	start, err1 := strconv.ParseUint(startRaw, 10, 64)
	end, err2 := strconv.ParseUint(endRaw, 10, 64)
	if err1 != nil || err2 != nil || start == 0 || end <= start {
		return writeErr("invalid_argument", "缺少或非法的 --start/--end 扇区")
	}
	shrink, _ := flagBool(args, "shrink-p1")
	if fi, err := os.Stat(dev); err != nil || fi.Mode()&os.ModeDevice == 0 {
		return writeErr("ota_data_invalid", "目标不是块设备: "+dev)
	}
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		return writeErr("ota_data_invalid", "打开设备失败: "+err.Error())
	}
	defer f.Close()
	mbr := make([]byte, 512)
	if _, err := f.ReadAt(mbr, 0); err != nil {
		return writeErr("ota_data_invalid", "读取 MBR 失败: "+err.Error())
	}
	parts, err := otaParseMbr(mbr)
	if err != nil {
		return writeErr("ota_data_invalid", err.Error())
	}
	p1 := parts[0]
	if p1.Type != 0x83 || p1.StartSector == 0 || p1.Sectors == 0 {
		return writeErr("ota_data_invalid", "MBR p1 条目异常")
	}
	p1Sectors := p1.Sectors
	if shrink {
		if start <= p1.StartSector {
			return writeErr("ota_data_invalid", "数据分区起点不大于 p1 起点")
		}
		p1Sectors = start - p1.StartSector
		if err := otaSetMbrPartition(mbr, 1, 0x83, p1.StartSector, p1Sectors); err != nil {
			return writeErr("ota_data_invalid", err.Error())
		}
	}
	p2Sectors := end - start + 1
	if err := otaSetMbrPartition(mbr, 2, 0x83, start, p2Sectors); err != nil {
		return writeErr("ota_data_invalid", err.Error())
	}
	// 清空主分区表剩余条目，避免镜像残留条目与 p2 重叠。
	_ = otaSetMbrPartition(mbr, 3, 0, 0, 0)
	_ = otaSetMbrPartition(mbr, 4, 0, 0, 0)
	if _, err := f.WriteAt(mbr, 0); err != nil {
		return writeErr("ota_data_invalid", "写回 MBR 失败: "+err.Error())
	}
	if err := f.Sync(); err != nil {
		return writeErr("ota_data_invalid", "同步 MBR 失败: "+err.Error())
	}
	// 通知内核重新扫描分区表；分区节点由 devtmpfs 自动生成。
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), ioctlBLKRRPART, 0)
	rrErr := ""
	if errno != 0 {
		rrErr = errno.Error()
	}
	time.Sleep(300 * time.Millisecond)
	writeOK(map[string]any{
		"dev":        dev,
		"p1_start":   p1.StartSector,
		"p1_sectors": p1Sectors,
		"p2_start":   start,
		"p2_sectors": p2Sectors,
		"reread":     rrErr == "",
		"reread_err": rrErr,
	})
	return 0
}
