//go:build linux

package helper

import (
	"os"
	"syscall"
)

func otaFileOwner(fi os.FileInfo) (int, int) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		return int(st.Uid), int(st.Gid)
	}
	return 0, 0
}

func otaApplyOwner(path string, uid, gid int, symlink bool) error {
	if symlink {
		return os.Lchown(path, uid, gid)
	}
	return os.Chown(path, uid, gid)
}
