//go:build linux

package sysinfo

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func readOSRelease() string {
	raw, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return "Linux"
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			v := strings.TrimPrefix(line, "PRETTY_NAME=")
			return strings.Trim(v, "\"")
		}
	}
	return "Linux"
}

func readKernel() string {
	u, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(u))
}

func readArch() string {
	var u syscall.Utsname
	if err := syscall.Uname(&u); err != nil {
		return runtimeArch()
	}
	return strings.TrimRight(string(u.Machine[:]), "\x00")
}

func readUptime() int64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f, err := strconv.ParseFloat(strings.Fields(string(raw))[0], 64)
	if err != nil {
		return 0
	}
	return int64(f)
}

func readLoad() []float64 {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return nil
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 3 {
		return nil
	}
	load := make([]float64, 3)
	for i := 0; i < 3; i++ {
		v, _ := strconv.ParseFloat(fields[i], 64)
		load[i] = v
	}
	return load
}

func readTemp() *float64 {
	raw, err := os.ReadFile("/sys/class/thermal/thermal_zone0/temp")
	if err != nil {
		return nil
	}
	milli, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil
	}
	v := float64(milli) / 1000.0
	return &v
}

func parseMeminfo() map[string]int64 {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return map[string]int64{}
	}
	out := map[string]int64{}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.ParseInt(fields[1], 10, 64)
		out[strings.TrimSuffix(fields[0], ":")] = v * 1024
	}
	return out
}

func readMemory() MemInfo {
	m := parseMeminfo()
	total := m["MemTotal"]
	avail := m["MemAvailable"]
	if avail == 0 {
		avail = m["MemFree"] + m["Buffers"] + m["Cached"]
	}
	used := total - avail
	pct := 0.0
	if total > 0 {
		pct = float64(used) * 100 / float64(total)
	}
	return MemInfo{Total: total, Used: used, Available: avail, Percent: pct}
}

func readSwap() MemInfo {
	m := parseMeminfo()
	total := m["SwapTotal"]
	free := m["SwapFree"]
	used := total - free
	pct := 0.0
	if total > 0 {
		pct = float64(used) * 100 / float64(total)
	}
	return MemInfo{Total: total, Used: used, Available: free, Percent: pct}
}

func readDisk() DiskInfo {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return DiskInfo{Path: "/"}
	}
	total := int64(st.Blocks) * int64(st.Bsize)
	avail := int64(st.Bavail) * int64(st.Bsize)
	used := total - int64(st.Bfree)*int64(st.Bsize)
	pct := 0.0
	if total > 0 {
		pct = float64(used) * 100 / float64(total)
	}
	return DiskInfo{Path: "/", Total: total, Used: used, Available: avail, Percent: pct}
}

func serviceActive(name string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "is-active", name)
	out, _ := cmd.Output()
	s := strings.TrimSpace(string(out))
	if s != "" {
		return s
	}
	return "unknown"
}
