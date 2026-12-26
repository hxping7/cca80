//go:build windows

package sysinfo

import "time"

func readOSRelease() string  { return "Windows (dev)" }
func readKernel() string     { return "windows" }
func readArch() string       { return runtimeArch() }
func readUptime() int64      { return 0 }
func readLoad() []float64    { return nil }
func readTemp() *float64     { return nil }
func readMemory() MemInfo    { return MemInfo{} }
func readSwap() MemInfo      { return MemInfo{} }
func readDisk() DiskInfo     { return DiskInfo{Path: "/"} }
func serviceActive(name string) string { return "unknown" }

var _ = time.Now
