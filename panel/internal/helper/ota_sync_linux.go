//go:build linux

package helper

import "syscall"

// otaSyncFilesystem 在 OTA 操作完成后落盘，避免断电时未提交的 ext4 元数据丢失。
func otaSyncFilesystem() {
	syscall.Sync()
}
