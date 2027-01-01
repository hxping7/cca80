// Package helper 实现受限 root helper 的子命令分发与参数校验。
//
// 真实系统变更逻辑在 *_linux.go；非 Linux 平台编译为 stub，返回 helper_unavailable。
package helper

import (
	"encoding/json"
	"fmt"
	"os"
)

// Run 执行 helper 子命令，返回进程退出码。
func Run(argv []string) int {
	if len(argv) == 0 {
		writeErr("no_command", "缺少子命令")
		return 2
	}
	cmd := argv[0]
	args := argv[1:]
	switch cmd {
	case "wifi-scan", "wifi-status", "setup-status", "bt-status", "bt-power", "bt-scan",
		"bt-pair", "bt-connect", "bt-disconnect", "bt-remove",
		"wifi-connect", "extra-set", "mgmt-set", "net-confirm", "net-rollback",
		"net-init", "dhcp-set", "dhcp-reconcile", "net-mode-set",
		"proxy-start", "proxy-stop", "proxy-status", "audio-status",
		"ota-status", "ota-arm", "ota-disarm", "ota-reboot",
		"ota-snapshot", "ota-restore", "ota-kernel-apply", "ota-boot-apply",
		"ota-data-info", "ota-data-usage", "ota-data-copy", "ota-data-partition",
		"ssh-status", "ssh-config-set", "ssh-authorized-add", "ssh-authorized-remove",
		"ssh-service", "ssh-root-password",
		"share-init", "share-status", "share-settings-set", "share-user-set", "share-user-delete",
		"share-set", "share-delete", "migrate-legacy":
		return runLinux(cmd, args)
	}
	writeErr("unknown_command", "未知子命令: "+cmd)
	return 2
}

func writeJSON(v any) {
	_ = json.NewEncoder(os.Stdout).Encode(v)
}

func writeOK(v any) {
	m := map[string]any{"ok": true}
	if vm, ok := v.(map[string]any); ok {
		for k, x := range vm {
			m[k] = x
		}
	}
	writeJSON(m)
}

func writeErr(code, msg string) int {
	writeJSON(map[string]any{"ok": false, "error": map[string]any{"code": code, "message": msg}})
	return 1
}

// flagString 提取 --name value 参数。
func flagString(args []string, name string) (string, bool) {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--"+name {
			return args[i+1], true
		}
	}
	return "", false
}

// flagBool 提取 --name true|false 参数。
func flagBool(args []string, name string) (bool, bool) {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--"+name {
			v := args[i+1]
			return v == "true" || v == "1", true
		}
	}
	return false, false
}

// requireString 校验必填字符串参数。
func requireString(args []string, name string) (string, int, bool) {
	v, ok := flagString(args, name)
	if !ok || v == "" {
		return "", writeErr("missing_argument", "缺少参数 --"+name), false
	}
	return v, 0, true
}

var _ = fmt.Sprintf
