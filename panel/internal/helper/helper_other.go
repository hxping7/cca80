//go:build !linux

package helper

// runLinux 在非 Linux 平台为 stub：返回 helper_unavailable。
func runLinux(cmd string, args []string) int {
	return writeErr("helper_unavailable", "当前平台不支持 root helper")
}
