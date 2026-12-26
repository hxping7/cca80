// Package sysinfo 采集系统状态（主机、内存、磁盘、服务、温度等）。
package sysinfo

import (
	"os"
	"runtime"
	"time"
)

// MemInfo 内存/交换信息（字节）。
type MemInfo struct {
	Total     int64   `json:"total"`
	Used      int64   `json:"used"`
	Available int64   `json:"available"`
	Percent   float64 `json:"percent"`
}

// DiskInfo 磁盘信息（字节）。
type DiskInfo struct {
	Path      string  `json:"path"`
	Total     int64   `json:"total"`
	Used      int64   `json:"used"`
	Available int64   `json:"available"`
	Percent   float64 `json:"percent"`
}

// PanelInfo 面板自身信息。
type PanelInfo struct {
	Version   string `json:"version"`
	StartedAt string `json:"started_at"`
	PID       int    `json:"pid"`
}

// Status 系统状态响应体。
type Status struct {
	Hostname  string            `json:"hostname"`
	OS        string            `json:"os"`
	Kernel    string            `json:"kernel"`
	Arch      string            `json:"arch"`
	UptimeSec int64             `json:"uptime_seconds"`
	Load      []float64         `json:"load"`
	CPUTempC  *float64          `json:"cpu_temp_c"`
	Memory    MemInfo           `json:"memory"`
	Swap      MemInfo           `json:"swap"`
	Disk      DiskInfo          `json:"disk"`
	Time      string            `json:"time"`
	Panel     PanelInfo         `json:"panel"`
	Services  map[string]string `json:"services"`
}

// Service 系统状态采集服务。
type Service struct {
	Version   string
	StartedAt string
	PID       int
}

// New 构造 Service。
func New(version string) *Service {
	return &Service{
		Version:   version,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		PID:       os.Getpid(),
	}
}

// Status 采集当前系统状态；proxyState 由面板代理模块提供（active/inactive/unknown）。
func (s *Service) Status(proxyState string) Status {
	hostname, _ := os.Hostname()
	st := Status{
		Hostname: hostname,
		OS:       readOSRelease(),
		Kernel:   readKernel(),
		Arch:     readArch(),
		UptimeSec: readUptime(),
		Load:     readLoad(),
		CPUTempC: readTemp(),
		Memory:   readMemory(),
		Swap:     readSwap(),
		Disk:     readDisk(),
		Time:     time.Now().UTC().Format(time.RFC3339),
		Panel: PanelInfo{
			Version:   s.Version,
			StartedAt: s.StartedAt,
			PID:       s.PID,
		},
		Services: map[string]string{
			"panel":    "active",
			"relayd":   serviceActive("relayd.service"),
			"networkd": serviceActive("systemd-networkd.service"),
			"bluetooth": serviceActive("bluetooth.service"),
			"proxy":    proxyState,
		},
	}
	if st.Load == nil {
		st.Load = []float64{0, 0, 0}
	}
	return st
}

func runtimeArch() string { return runtime.GOARCH }
