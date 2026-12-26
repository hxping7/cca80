// Package sysinfo collects lightweight host/process metrics for the system
// status page. Linux-specific files degrade gracefully on other platforms.
package sysinfo

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MemInfo is host memory in MB.
type MemInfo struct {
	TotalMB     float64 `json:"total_mb"`
	UsedMB      float64 `json:"used_mb"`
	AvailableMB float64 `json:"available_mb"`
	SwapTotalMB float64 `json:"swap_total_mb"`
	SwapUsedMB  float64 `json:"swap_used_mb"`
}

// LoadAvg is the 1/5/15 minute load average.
type LoadAvg struct {
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

// DiskInfo is filesystem usage of the data directory.
type DiskInfo struct {
	TotalMB    float64 `json:"total_mb"`
	UsedMB     float64 `json:"used_mb"`
	AvailMB    float64 `json:"avail_mb"`
	UsePercent float64 `json:"use_percent"`
}

// Snapshot is a point-in-time metrics snapshot.
type Snapshot struct {
	Hostname   string
	Kernel     string
	CPUs       int
	Mem        MemInfo
	Load       LoadAvg
	CPUTempC   *float64
	RSSMB      float64
	RSSPeakMB  float64
	HeapMB     float64
	SysMB      float64
	Goroutines int
	NumGC      uint32
	Disk       DiskInfo
}

// Collect gathers a snapshot. dataDir is used for disk usage.
func Collect(dataDir string) Snapshot {
	var s Snapshot
	s.Hostname, _ = os.Hostname()
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		s.Kernel = strings.TrimSpace(string(b))
	}
	s.CPUs = runtime.NumCPU()
	s.Mem = readMemInfo()
	s.Load = readLoadAvg()
	s.CPUTempC = readCPUTemp()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	s.HeapMB = round1(float64(ms.HeapAlloc) / (1024 * 1024))
	s.SysMB = round1(float64(ms.Sys) / (1024 * 1024))
	s.Goroutines = runtime.NumGoroutine()
	s.NumGC = ms.NumGC
	rssKB, hwmKB := readProcStatus()
	s.RSSMB = round1(float64(rssKB) / 1024)
	s.RSSPeakMB = round1(float64(hwmKB) / 1024)
	if s.RSSPeakMB < s.RSSMB {
		s.RSSPeakMB = s.RSSMB
	}
	if dataDir != "" {
		if total, avail, ok := diskFree(dataDir); ok {
			used := total - avail
			s.Disk = DiskInfo{
				TotalMB:    round1(float64(total) / (1024 * 1024)),
				UsedMB:     round1(float64(used) / (1024 * 1024)),
				AvailMB:    round1(float64(avail) / (1024 * 1024)),
				UsePercent: round1(float64(used) * 100 / float64(total)),
			}
		}
	}
	return s
}

func round1(v float64) float64 {
	if v != v { // NaN
		return 0
	}
	return float64(int64(v*10+0.5)) / 10
}

func readProcStatus() (rssKB, hwmKB int64) {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "VmRSS:"):
			rssKB = parseKB(line)
		case strings.HasPrefix(line, "VmHWM:"):
			hwmKB = parseKB(line)
		}
	}
	return
}

func parseKB(line string) int64 {
	fields := strings.Fields(line)
	if len(fields) >= 2 {
		if n, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
			return n
		}
	}
	return 0
}

func readMemInfo() MemInfo {
	var m MemInfo
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return m
	}
	defer f.Close()
	vals := map[string]float64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		i := strings.IndexByte(line, ':')
		if i < 0 {
			continue
		}
		key := line[:i]
		fields := strings.Fields(line[i+1:])
		if len(fields) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}
		vals[key] = v / 1024 // kB -> MB
	}
	m.TotalMB = round1(vals["MemTotal"])
	m.AvailableMB = round1(vals["MemAvailable"])
	if m.AvailableMB == 0 {
		m.AvailableMB = round1(vals["MemFree"] + vals["Buffers"] + vals["Cached"])
	}
	m.UsedMB = round1(m.TotalMB - m.AvailableMB)
	m.SwapTotalMB = round1(vals["SwapTotal"])
	m.SwapUsedMB = round1(vals["SwapTotal"] - vals["SwapFree"])
	return m
}

func readLoadAvg() LoadAvg {
	var l LoadAvg
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return l
	}
	fields := strings.Fields(string(b))
	if len(fields) >= 3 {
		l.Load1, _ = strconv.ParseFloat(fields[0], 64)
		l.Load5, _ = strconv.ParseFloat(fields[1], 64)
		l.Load15, _ = strconv.ParseFloat(fields[2], 64)
	}
	return l
}

func readCPUTemp() *float64 {
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	var best *float64
	for _, z := range zones {
		tb, err := os.ReadFile(filepath.Join(z, "temp"))
		if err != nil {
			continue
		}
		mc, err := strconv.ParseFloat(strings.TrimSpace(string(tb)), 64)
		if err != nil {
			continue
		}
		c := mc / 1000
		if c < -50 || c > 200 {
			continue
		}
		typ, _ := os.ReadFile(filepath.Join(z, "type"))
		t := strings.ToLower(strings.TrimSpace(string(typ)))
		if strings.Contains(t, "cpu") || strings.Contains(t, "soc") || strings.Contains(t, "sunxi") || strings.Contains(t, "thermal") || strings.Contains(t, "gpu") {
			v := round1(c)
			return &v
		}
		if best == nil {
			v := round1(c)
			best = &v
		}
	}
	return best
}

var (
	svcMu      sync.Mutex
	svcCache   map[string]string
	svcCacheAt time.Time
)

// Services returns `systemctl is-active` state for the given unit names,
// cached for 5 seconds. Returns "unknown" when systemctl is unavailable.
func Services(names ...string) map[string]string {
	svcMu.Lock()
	defer svcMu.Unlock()
	if svcCache != nil && time.Since(svcCacheAt) < 5*time.Second {
		out := make(map[string]string, len(names))
		for _, n := range names {
			if v, ok := svcCache[n]; ok {
				out[n] = v
			} else {
				out[n] = "unknown"
			}
		}
		return out
	}
	out := make(map[string]string, len(names))
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	args := append([]string{"is-active"}, names...)
	b, err := exec.CommandContext(ctx, "systemctl", args...).Output()
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i, n := range names {
		if i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			out[n] = strings.TrimSpace(lines[i])
		} else if err != nil {
			out[n] = "unknown"
		} else {
			out[n] = "unknown"
		}
	}
	// `systemctl is-active` returns non-zero when any unit is inactive; the
	// output is still valid, so only treat empty output as unknown.
	if len(lines) == 0 || strings.TrimSpace(string(b)) == "" {
		if _, statErr := os.Stat("/run/systemd/system"); statErr != nil {
			for _, n := range names {
				out[n] = "unknown"
			}
		} else {
			// fall back to per-unit queries
			for _, n := range names {
				ctx2, cancel2 := context.WithTimeout(context.Background(), 1500*time.Millisecond)
				ob, _ := exec.CommandContext(ctx2, "systemctl", "is-active", n).Output()
				cancel2()
				v := strings.TrimSpace(string(ob))
				if v == "" {
					v = "unknown"
				}
				out[n] = v
			}
		}
	}
	svcCache = out
	svcCacheAt = time.Now()
	cp := make(map[string]string, len(names))
	for _, n := range names {
		cp[n] = out[n]
	}
	return cp
}
