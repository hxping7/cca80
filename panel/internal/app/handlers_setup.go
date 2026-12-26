package app

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"cca80-panel/internal/helperclient"
)

const setupDoneFile = "setup-done"

// setupCompleted 表示初始化向导已完成或已显式跳过（标记保存在面板数据目录）。
func (a *App) setupCompleted() bool {
	_, err := os.Stat(filepath.Join(a.store.Dir(), setupDoneFile))
	return err == nil
}

// handleSetupStatus 返回首启向导状态；
// setup_required = 尚未完成/跳过向导 且 netplan 中尚未配置 WiFi SSID。
func (a *App) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	out, err := a.net.SetupStatus(r.Context())
	if err != nil {
		if errors.Is(err, helperclient.ErrUnavailable) {
			WriteJSON(w, http.StatusOK, map[string]any{
				"helper_available": false,
				"setup_required":   false,
				"setup_completed":  a.setupCompleted(),
				"wifi_configured":  false,
				"wifi_connected":   false,
			})
			return
		}
		writeHelperError(w, err)
		return
	}
	if out == nil {
		out = map[string]any{}
	}
	wifiConfigured, _ := out["wifi_configured"].(bool)
	completed := a.setupCompleted()
	out["helper_available"] = true
	out["setup_completed"] = completed
	out["setup_required"] = !completed && !wifiConfigured
	WriteJSON(w, http.StatusOK, out)
}

// handleSetupComplete 将初始化向导标记为已完成/已跳过（幂等）。
func (a *App) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	dir := a.store.Dir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		WriteError(w, http.StatusInternalServerError, "setup_mark_failed", "写入初始化状态失败: "+err.Error())
		return
	}
	path := filepath.Join(dir, setupDoneFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		WriteError(w, http.StatusInternalServerError, "setup_mark_failed", "写入初始化状态失败: "+err.Error())
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		WriteError(w, http.StatusInternalServerError, "setup_mark_failed", "写入初始化状态失败: "+err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "setup_completed": true})
}