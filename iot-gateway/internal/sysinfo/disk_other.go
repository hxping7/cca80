//go:build !linux

package sysinfo

// diskFree is only implemented on Linux (the gateway's target platform).
func diskFree(path string) (total, avail uint64, ok bool) {
	return 0, 0, false
}
