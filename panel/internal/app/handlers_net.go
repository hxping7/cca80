package app

import (
	"errors"
	"net/http"

	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/netcfg"
)

func (a *App) handleNetOverview(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, a.net.Overview())
}

func (a *App) handleWifiStatus(w http.ResponseWriter, r *http.Request) {
	st, err := a.net.WifiStatus(r.Context())
	if err != nil {
		if errors.Is(err, helperclient.ErrUnavailable) {
			WriteJSON(w, http.StatusOK, map[string]any{
				"interface": "wlan0", "connected": false, "error": "helper_unavailable",
			})
			return
		}
		WriteError(w, http.StatusBadGateway, "helper_error", err.Error())
		return
	}
	if st == nil {
		st = map[string]any{"interface": "wlan0", "connected": false}
	}
	WriteJSON(w, http.StatusOK, st)
}

func (a *App) handleWifiScan(w http.ResponseWriter, r *http.Request) {
	nets, err := a.net.WifiScan(r.Context())
	if err != nil {
		writeHelperError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"networks": nets})
}

type wifiConnectReq struct {
	SSID     string `json:"ssid"`
	Password string `json:"password"`
	Hidden   bool   `json:"hidden"`
}

func (a *App) handleWifiConnect(w http.ResponseWriter, r *http.Request) {
	var req wifiConnectReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if err := netcfg.ValidateSSID(req.SSID); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	if err := netcfg.ValidateWiFiPassword(req.Password); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	out, err := a.net.WifiConnect(r.Context(), req.SSID, req.Password, req.Hidden)
	if err != nil {
		writeHelperError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "pending_id": out["pending_id"],
		"expires_at": out["expires_at"], "message": "配置已下发，待确认后生效"})
}

type netModeReq struct {
	Mode     string `json:"mode"`
	SSID     string `json:"ssid"`
	Password string `json:"password"`
	Hidden   bool   `json:"hidden"`
	Channel  int    `json:"channel"`
}

// handleNetModeSet 两阶段切换网络模式（当前支持 wired_ap：有线网口上行 + WiFi AP）。
func (a *App) handleNetModeSet(w http.ResponseWriter, r *http.Request) {
	var req netModeReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if req.Mode != "" && req.Mode != "wired_ap" {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "当前仅支持 wired_ap 模式的模式切换接口；WiFi STA 请使用连接 WiFi")
		return
	}
	if err := netcfg.ValidateSSID(req.SSID); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	if err := netcfg.ValidateWiFiPassword(req.Password); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "AP 密码"+err.Error())
		return
	}
	if req.Password == "" {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "AP 密码不能为空（至少 8 位）")
		return
	}
	if req.Channel < 0 || req.Channel > 13 {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "AP 信道需在 1–13 之间（0 表示使用默认信道）")
		return
	}
	out, err := a.net.NetworkModeSet(r.Context(), "wired_ap", req.SSID, req.Password, req.Hidden, req.Channel)
	if err != nil {
		writeHelperError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"pending_id": out["pending_id"],
		"expires_at": out["expires_at"],
		"target":     out["target"],
		"mode":       out["mode"],
		"message":    "AP 模式已应用，待确认后保持",
	})
}

type idReq struct {
	ID string `json:"id"`
}

func (a *App) handleNetConfirm(w http.ResponseWriter, r *http.Request) {
	var req idReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil || req.ID == "" {
		WriteError(w, http.StatusBadRequest, "bad_request", "缺少 id")
		return
	}
	pending := a.net.ReadPending()
	if pending == nil || pending.ID != req.ID {
		WriteError(w, http.StatusConflict, "no_pending", "没有匹配的待确认变更")
		return
	}
	if err := a.net.Confirm(r.Context(), req.ID); err != nil {
		writeHelperError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleNetRollback(w http.ResponseWriter, r *http.Request) {
	var req idReq
	_ = DecodeJSON(r, 8<<20, &req)
	pending := a.net.ReadPending()
	if pending == nil {
		WriteError(w, http.StatusConflict, "no_pending", "当前没有待回滚的变更")
		return
	}
	if req.ID != "" && pending.ID != req.ID {
		WriteError(w, http.StatusConflict, "no_pending", "待回滚变更与 id 不匹配")
		return
	}
	if err := a.net.Rollback(r.Context(), req.ID); err != nil {
		writeHelperError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type mgmtIPReq struct {
	CIDR string `json:"cidr"`
}

// handleNetMgmtIP 两阶段修改 br0 管理 IP：校验/规范化后调用 helper mgmt-set。
func (a *App) handleNetMgmtIP(w http.ResponseWriter, r *http.Request) {
	var req mgmtIPReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	cidr, err := netcfg.ValidateMgmtCIDR(req.CIDR)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	out, err := a.net.MgmtSet(r.Context(), cidr)
	if err != nil {
		writeHelperError(w, err)
		return
	}
	unchanged, _ := out["unchanged"].(bool)
	if unchanged || out["pending_id"] == nil || out["pending_id"] == "" {
		msg, _ := out["message"].(string)
		if msg == "" {
			msg = "管理 IP 未变化"
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok": true, "unchanged": true, "target": cidr, "message": msg,
		})
		return
	}
	target, _ := out["target"].(string)
	if target == "" {
		target = cidr
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"pending_id": out["pending_id"],
		"expires_at": out["expires_at"],
		"target":     target,
		"message":    "管理 IP 已应用，待确认；请在倒计时内从新地址访问面板并点击「确认保持」，否则将自动回滚",
	})
}

type extraReq struct {
	Addresses []string `json:"addresses"`
}

func (a *App) handleNetExtra(w http.ResponseWriter, r *http.Request) {
	var req extraReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	cidrs, err := netcfg.ValidateExtraCIDRs(req.Addresses)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	out, err := a.net.ExtraSet(r.Context(), cidrs)
	if err != nil {
		writeHelperError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "pending_id": out["pending_id"], "expires_at": out["expires_at"]})
}

type dhcpReq struct {
	Enabled *bool  `json:"enabled"`
	Start   string `json:"start"`
	End     string `json:"end"`
}

// handleNetDHCP 显式开启/关闭管理面 DHCP 服务并保存地址池范围。
func (a *App) handleNetDHCP(w http.ResponseWriter, r *http.Request) {
	var req dhcpReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if req.Enabled == nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "缺少 enabled")
		return
	}
	out, err := a.net.SetDHCP(r.Context(), *req.Enabled, req.Start, req.End)
	if err != nil {
		writeHelperError(w, err)
		return
	}
	resp := map[string]any{"ok": true, "message": "DHCP 设置已保存"}
	if v, ok := out["dhcp_server"]; ok {
		resp["dhcp_server"] = v
	}
	if msg, ok := out["message"].(string); ok && msg != "" {
		resp["message"] = msg
	}
	WriteJSON(w, http.StatusOK, resp)
}

func writeHelperError(w http.ResponseWriter, err error) {
	var he *helperclient.HelperError
	if errors.Is(err, helperclient.ErrUnavailable) {
		WriteError(w, http.StatusBadGateway, "helper_unavailable", "helper 不可用："+err.Error())
		return
	}
	if errors.As(err, &he) {
		switch he.Code {
		case "invalid_argument":
			WriteError(w, http.StatusBadRequest, he.Code, he.Message)
		case "pending_exists", "wifi_not_configured", "wifi_unsupported",
			"wifi_ap_unsupported", "wired_port_missing", "ap_unsupported":
			WriteError(w, http.StatusConflict, he.Code, he.Message)
		default:
			WriteError(w, http.StatusBadGateway, he.Code, he.Message)
		}
		return
	}
	WriteError(w, http.StatusInternalServerError, "helper_error", err.Error())
}
