//go:build linux

package helper

import (
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// migrateLegacyResult 描述旧 CC-A80 命名空间到 FireRouter 命名空间的迁移结果。
type migrateLegacyResult struct {
	Root      string   `json:"root"`
	Moved     []string `json:"moved"`
	Rewritten []string `json:"rewritten"`
	Removed   []string `json:"removed"`
	Errors    []string `json:"errors,omitempty"`
}

// legacyDirMoves 目录整体/递归合并迁移：旧路径 → 新路径。
var legacyDirMoves = [][2]string{
	{"etc/cca80-panel", "etc/firerouter/panel"},
	{"etc/cca80-iot", "etc/firerouter/iot"},
	{"etc/cca80-shares", "etc/firerouter/shares"},
	{"etc/cca80-ota", "etc/firerouter/ota"},
	{"var/lib/cca80-panel", "var/lib/firerouter/panel"},
	{"var/lib/cca80-iot", "var/lib/firerouter/iot"},
	{"var/lib/cca80-ota", "var/lib/firerouter/ota"},
	{"var/lib/cca80-shares", "var/lib/firerouter/shares"},
	{"run/cca80", "run/firerouter"},
}

// legacyFileMoves 单文件重命名迁移（覆盖新镜像中的默认模板）。
var legacyFileMoves = [][2]string{
	{"etc/cca80/setup-dnsmasq.conf", "etc/firerouter/setup-dnsmasq.conf"},
	{"etc/cca80/hostapd.conf", "etc/firerouter/hostapd.conf"},
	{"etc/default/cca80-relayd", "etc/firerouter/relayd.env"},
	{"etc/default/cca80-dhcp", "etc/firerouter/dhcp.env"},
	{"etc/netplan/20-br0-cca80.yaml", "etc/netplan/20-firerouter.yaml"},
	{"etc/netplan/20-relayd-cca80.yaml", "etc/netplan/20-relayd.yaml"},
	{"etc/ssh/sshd_config.d/10-cca80-panel.conf", "etc/ssh/sshd_config.d/10-firerouter-panel.conf"},
	{"etc/systemd/system/cca80-proxy.service", "etc/systemd/system/firerouter-proxy.service"},
	{"etc/systemd/system/multi-user.target.wants/cca80-proxy.service", "etc/systemd/system/multi-user.target.wants/firerouter-proxy.service"},
	{"etc/systemd/system/multi-user.target.wants/cca80-ap.service", "etc/systemd/system/multi-user.target.wants/firerouter-ap.service"},
	{"run/cca80-panel-net.json", "run/firerouter/panel-net.json"},
	{"run/cca80-panel-proxy.json", "run/firerouter/panel-proxy.json"},
}

// legacyUnitsToRemove 旧单元文件及 wants 链接。只有新同名单元已存在时才删除旧单元，
// 避免只热部署了部分组件时重启后缺少对应服务。
type legacyUnitRule struct {
	Old   string
	Guard string
}

var legacyUnitsToRemove = []legacyUnitRule{
	{"etc/systemd/system/cca80-panel.service", "etc/systemd/system/firerouter-panel.service"},
	{"etc/systemd/system/cca80-webdav.service", "etc/systemd/system/firerouter-webdav.service"},
	{"etc/systemd/system/cca80-iot.service", "etc/systemd/system/firerouter-iot.service"},
	{"etc/systemd/system/cca80-ap.service", "etc/systemd/system/firerouter-ap.service"},
	{"etc/systemd/system/cca80-setup-dhcp.service", "etc/systemd/system/firerouter-setup-dhcp.service"},
	{"etc/systemd/system/cca80-mgmt-ip.service", "etc/systemd/system/firerouter-mgmt-ip.service"},
	{"etc/systemd/system/cca80-relayd-guard.service", "etc/systemd/system/firerouter-relayd-guard.service"},
	{"etc/systemd/system/cca80-relayd-guard.timer", "etc/systemd/system/firerouter-relayd-guard.timer"},
	{"etc/systemd/system/multi-user.target.wants/cca80-panel.service", "etc/systemd/system/firerouter-panel.service"},
	{"etc/systemd/system/multi-user.target.wants/cca80-webdav.service", "etc/systemd/system/firerouter-webdav.service"},
	{"etc/systemd/system/multi-user.target.wants/cca80-iot.service", "etc/systemd/system/firerouter-iot.service"},
	{"etc/systemd/system/multi-user.target.wants/cca80-setup-dhcp.service", "etc/systemd/system/firerouter-setup-dhcp.service"},
	{"etc/systemd/system/multi-user.target.wants/cca80-mgmt-ip.service", "etc/systemd/system/firerouter-mgmt-ip.service"},
	{"etc/systemd/system/timers.target.wants/cca80-relayd-guard.timer", "etc/systemd/system/firerouter-relayd-guard.timer"},
}

func cmdMigrateLegacy(args []string) int {
	root := "/"
	if r, ok := flagString(args, "root"); ok && r != "" {
		root = r
	}
	res := migrateLegacyAt(root)
	status := 0
	if len(res.Errors) > 0 {
		status = 1
	}
	writeJSON(map[string]any{
		"ok":        len(res.Errors) == 0,
		"migrated":  len(res.Moved),
		"rewritten": len(res.Rewritten),
		"removed":   len(res.Removed),
		"details":   res,
	})
	return status
}

func migrateLegacyAt(root string) *migrateLegacyResult {
	res := &migrateLegacyResult{Root: root}
	abs := func(rel string) string {
		return filepath.Join(root, filepath.FromSlash(rel))
	}

	exists := func(rel string) bool {
		_, err := os.Lstat(abs(rel))
		return err == nil
	}
	newIoTInstalled := exists("etc/systemd/system/firerouter-iot.service") || exists("opt/firerouter/iot/firerouter-iot")
	newAPInstalled := exists("etc/systemd/system/firerouter-ap.service")

	// 先删除旧 unit/链接，避免新旧两套服务并存。
	for _, rule := range legacyUnitsToRemove {
		if !exists(rule.Guard) {
			continue
		}
		p := abs(rule.Old)
		if _, err := os.Lstat(p); err == nil {
			if err := os.Remove(p); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("remove %s: %v", rule.Old, err))
			} else {
				res.Removed = append(res.Removed, rule.Old)
			}
		}
	}

	for _, m := range legacyDirMoves {
		if (m[0] == "etc/cca80-iot" || m[0] == "var/lib/cca80-iot") && !newIoTInstalled {
			// 新 IoT 网关尚未安装时保留旧配置/数据，旧服务仍可继续运行。
			continue
		}
		src, dst := abs(m[0]), abs(m[1])
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		if err := mergeMove(src, dst); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("merge %s -> %s: %v", m[0], m[1], err))
			continue
		}
		res.Moved = append(res.Moved, m[0]+" -> "+m[1])
	}

	for _, m := range legacyFileMoves {
		if m[0] == "etc/systemd/system/multi-user.target.wants/cca80-ap.service" && !newAPInstalled {
			continue
		}
		src, dst := abs(m[0]), abs(m[1])
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		if err := moveReplace(src, dst); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("move %s -> %s: %v", m[0], m[1], err))
			continue
		}
		res.Moved = append(res.Moved, m[0]+" -> "+m[1])
	}

	// 清零旧命名命名空间：迁移后的旧目录由 mergeMove 删除；旧 /etc/cca80 空目录顺手清理。
	for _, rel := range []string{"etc/cca80", "etc/cca80-panel", "etc/cca80-iot", "etc/cca80-shares", "etc/cca80-ota", "var/lib/cca80-panel", "var/lib/cca80-iot", "var/lib/cca80-ota", "var/lib/cca80-shares"} {
		p := abs(rel)
		if entries, err := os.ReadDir(p); err == nil && len(entries) == 0 {
			_ = os.Remove(p)
		}
	}

	// 迁移后的文本配置：替换环境变量前缀与残留旧路径。
	textRewrites := []string{
		"etc/firerouter/panel/panel.env",
		"etc/firerouter/iot/environment",
		"etc/firerouter/iot/config.json",
		"etc/firerouter/relayd.env",
		"etc/firerouter/dhcp.env",
		"etc/firerouter/setup-dnsmasq.conf",
		"etc/firerouter/hostapd.conf",
		"etc/ssh/sshd_config.d/10-firerouter-panel.conf",
		"etc/netplan/20-firerouter.yaml",
		"etc/systemd/system/firerouter-proxy.service",
	}
	for _, rel := range textRewrites {
		p := abs(rel)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := string(b)
		ns := s
		mode := os.FileMode(0o600)
		if fi, err := os.Stat(p); err == nil {
			mode = fi.Mode().Perm()
		}
		ns = strings.ReplaceAll(ns, "CCA80_", "FIREROUTER_")
		ns = strings.ReplaceAll(ns, "/etc/cca80-panel", "/etc/firerouter/panel")
		ns = strings.ReplaceAll(ns, "/etc/cca80-iot", "/etc/firerouter/iot")
		ns = strings.ReplaceAll(ns, "/etc/cca80-shares", "/etc/firerouter/shares")
		ns = strings.ReplaceAll(ns, "/etc/cca80-ota", "/etc/firerouter/ota")
		ns = strings.ReplaceAll(ns, "/etc/cca80/", "/etc/firerouter/")
		ns = strings.ReplaceAll(ns, "/var/lib/cca80-panel", "/var/lib/firerouter/panel")
		ns = strings.ReplaceAll(ns, "/var/lib/cca80-iot", "/var/lib/firerouter/iot")
		ns = strings.ReplaceAll(ns, "/var/lib/cca80-ota", "/var/lib/firerouter/ota")
		ns = strings.ReplaceAll(ns, "/run/cca80-panel-net.json", "/run/firerouter/panel-net.json")
		ns = strings.ReplaceAll(ns, "/run/cca80-panel-proxy.json", "/run/firerouter/panel-proxy.json")
		ns = strings.ReplaceAll(ns, "/opt/cca80-panel", "/opt/firerouter/panel")
		ns = strings.ReplaceAll(ns, "/opt/cca80-iot", "/opt/firerouter/iot")
		ns = strings.ReplaceAll(ns, "cca80-panel-helper", "firerouter-panel-helper")
		ns = strings.ReplaceAll(ns, "cca80-iot-helper", "firerouter-iot-helper")
		ns = strings.ReplaceAll(ns, "CCA80 panel proxy", "FireRouter panel proxy")
		if ns != s {
			if err := writeAtomic(p, []byte(ns), mode); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("rewrite %s: %v", rel, err))
			} else {
				res.Rewritten = append(res.Rewritten, rel)
			}
		}
	}

	// 调整所有权；路径前缀仅用于测试，不碰宿主账号。
	if filepath.Clean(root) == "/" {
		if uid, gid, err := lookupIDs("firerouter"); err == nil {
			_ = chownTree(abs("etc/firerouter/panel"), 0, gid, true)
			_ = chownTree(abs("var/lib/firerouter/panel"), uid, gid, true)
			_ = chownTree(abs("var/lib/firerouter/ota"), uid, gid, true)
			_ = os.Chown(abs("etc/firerouter/relayd.env"), 0, 0)
			_ = os.Chown(abs("etc/firerouter/dhcp.env"), 0, 0)
		}
		if uidI, gidI, err := lookupIDs("firerouter-iot"); err == nil && newIoTInstalled {
			_ = chownTree(abs("etc/firerouter/iot"), 0, gidI, true)
			_ = chownTree(abs("var/lib/firerouter/iot"), uidI, gidI, true)
		}
	}

	if len(res.Moved) == 0 && len(res.Rewritten) == 0 && len(res.Removed) == 0 && len(res.Errors) == 0 {
		res.Rewritten = []string{}
	}
	return res
}

func lookupIDs(name string) (int, int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return 0, 0, err
	}
	if g, err := user.LookupGroup(name); err == nil {
		if gv, e := strconv.Atoi(g.Gid); e == nil {
			gid = gv
		}
	}
	return uid, gid, nil
}

func chownTree(p string, uid, gid int, recursive bool) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if err := os.Lchown(p, uid, gid); err != nil {
		return err
	}
	if !recursive || !fi.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return err
	}
	for _, e := range entries {
		_ = chownTree(filepath.Join(p, e.Name()), uid, gid, true)
	}
	return nil
}

// mergeMove 将 src 目录内容递归移动到 dst；同名目录合并，同名文件由旧配置覆盖新默认。
func mergeMove(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return moveReplace(src, dst)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		sp := filepath.Join(src, e.Name())
		dp := filepath.Join(dst, e.Name())
		sfi, err := os.Lstat(sp)
		if err != nil {
			return err
		}
		dfi, derr := os.Lstat(dp)
		if sfi.IsDir() && derr == nil && dfi.IsDir() {
			if err := mergeMove(sp, dp); err != nil {
				return err
			}
			continue
		}
		if err := moveReplace(sp, dp); err != nil {
			return err
		}
	}
	return os.Remove(src)
}

func moveReplace(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if fi, err := os.Lstat(src); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		// systemd wants 链接等符号链接：重写目标里的旧命名再重建，避免链接指向旧单元。
		if target, rerr := os.Readlink(src); rerr == nil {
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
			if err := os.Symlink(strings.ReplaceAll(target, "cca80", "firerouter"), dst); err != nil {
				return err
			}
			return os.Remove(src)
		}
	}
	if _, err := os.Lstat(dst); err == nil {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// 跨文件系统退回复制+删除。
	if err := copyTree(src, dst); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func copyTree(src, dst string) error {
	sfi, err := os.Stat(src)
	if err != nil {
		return err
	}
	if sfi.IsDir() {
		if err := os.MkdirAll(dst, sfi.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if !sfi.Mode().IsRegular() {
		// 符号链接等：尽力重建链接。
		target, err := os.Readlink(src)
		if err == nil {
			_ = os.Remove(dst)
			return os.Symlink(target, dst)
		}
		return fmt.Errorf("unsupported special file %s", src)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, sfi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
