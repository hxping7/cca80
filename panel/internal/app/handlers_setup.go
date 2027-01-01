package app

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"firerouter-panel/internal/helperclient"
)

const setupDoneFile = "setup-done"

// setupCompleted 表示初始化向导已完成或已显式跳过（标记保存在面板数据目录）。
func (a *App) setupCompleted() bool {
	_, err := os.Stat(filepath.Join(a.store.Dir(), setupDoneFile))
	return err == nil
}

// handleSetupStatus 返回首启向导状态；
// setup_required = 尚未完成/跳过向导 且 设备网络尚未就绪：
//   - 需要 WiFi 上行的设备（如 CC-A80）：network_ready 由 helper 按是否已配置 WiFi 计算；
//   - 无 WiFi / 纯有线设备：network_ready=true，可仅配置管理地址和 DHCP 后完成向导。
func (a *App) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	out, err := a.net.SetupStatus(r.Context())
	if err != nil {
		if errors.Is(err, helperclient.ErrUnavailable) {
			WriteJSON(w, http.StatusOK, map[string]any{
				"helper_available":  false,
				"setup_required":    false,
				"setup_completed":   a.setupCompleted(),
				"network_ready":     false,
				"wifi_required":     false,
				"wifi_configured":   false,
				"wifi_connected":    false,
				"network_mode":      "wifi_sta_relayd",
				"wifi_ap_supported": false,
				"ap_sta_supported":  false,
				"ap_active":         false,
				"ap_configured":     false,
				"supported_modes":   []string{},
				"ethernet_ports":    []string{},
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
	networkReady := wifiConfigured
	if v, ok := out["network_ready"].(bool); ok {
		networkReady = v
	}
	completed := a.setupCompleted()
	out["helper_available"] = true
	out["setup_completed"] = completed
	out["setup_required"] = !completed && !networkReady
	WriteJSON(w, http.StatusOK, out)
}

// handleSetupComplete 将初始化向导标记为已完成/已跳过（幂等），并通知 helper 同步 DHCP 服务。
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
	// 自动模式 DHCP 在向导结束后应停止；显式常驻 DHCP 保持运行。旧 helper 无该子命令时忽略错误。
	_ = a.net.ReconcileDHCP(r.Context())
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "setup_completed": true})
}
