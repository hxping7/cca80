//go:build !linux

package helper

import "os"

// 非 Linux 主机（开发/Windows 单测）不保留属主；真正恢复发生在板端 Linux。
func otaFileOwner(fi os.FileInfo) (int, int) { return 0, 0 }

func otaApplyOwner(path string, uid, gid int, symlink bool) error { return nil }
