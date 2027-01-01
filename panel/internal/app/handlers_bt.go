package app

import (
	"errors"
	"net/http"
	"strconv"

	"firerouter-panel/internal/bluetooth"
	"firerouter-panel/internal/helper"
	"firerouter-panel/internal/helperclient"
)

func (a *App) handleBTStatus(w http.ResponseWriter, r *http.Request) {
	st, err := a.bt.Status(r.Context())
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "bt_error", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

type btPowerReq struct {
	On bool `json:"on"`
}

func (a *App) handleBTPower(w http.ResponseWriter, r *http.Request) {
	var req btPowerReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	st, err := a.bt.Power(r.Context(), req.On)
	if err != nil {
		writeBTError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
}

type btScanReq struct {
	Seconds int `json:"seconds"`
}

func (a *App) handleBTScan(w http.ResponseWriter, r *http.Request) {
	var req btScanReq
	_ = DecodeJSON(r, 8<<20, &req)
	if req.Seconds == 0 {
		req.Seconds = 8
	}
	if req.Seconds < 3 || req.Seconds > 15 {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "seconds 需在 3–15")
		return
	}
	devs, st, err := a.bt.Scan(r.Context(), req.Seconds)
	if err != nil {
		writeBTError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "devices": devs, "status": st})
}

func (a *App) handleBTDevices(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"devices": a.bt.Devices()})
}

type btMACReq struct {
	MAC string `json:"mac"`
}

// decodeBTMAC 解析并校验 {mac:"..."}，非法返回 400 invalid_argument。
func decodeBTMAC(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req btMACReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return "", false
	}
	mac, err := helper.NormalizeBTMAC(req.MAC)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return "", false
	}
	return mac, true
}

func writeBTActionResult(w http.ResponseWriter, res bluetooth.OperationResult, err error) {
	if err != nil {
		writeBTError(w, err)
		return
	}
	devs := res.Devices
	if devs == nil {
		devs = []bluetooth.Device{}
	}
	payload := map[string]any{"ok": true, "devices": devs, "status": res.Status}
	if res.Message != "" {
		payload["message"] = res.Message
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (a *App) handleBTPair(w http.ResponseWriter, r *http.Request) {
	mac, ok := decodeBTMAC(w, r)
	if !ok {
		return
	}
	res, err := a.bt.Pair(r.Context(), mac)
	writeBTActionResult(w, res, err)
}

func (a *App) handleBTConnect(w http.ResponseWriter, r *http.Request) {
	mac, ok := decodeBTMAC(w, r)
	if !ok {
		return
	}
	res, err := a.bt.Connect(r.Context(), mac)
	writeBTActionResult(w, res, err)
}

func (a *App) handleBTDisconnect(w http.ResponseWriter, r *http.Request) {
	mac, ok := decodeBTMAC(w, r)
	if !ok {
		return
	}
	res, err := a.bt.Disconnect(r.Context(), mac)
	writeBTActionResult(w, res, err)
}

func (a *App) handleBTRemove(w http.ResponseWriter, r *http.Request) {
	mac, ok := decodeBTMAC(w, r)
	if !ok {
		return
	}
	res, err := a.bt.Remove(r.Context(), mac)
	writeBTActionResult(w, res, err)
}

func writeBTError(w http.ResponseWriter, err error) {
	var he *helperclient.HelperError
	switch {
	case errors.Is(err, helperclient.ErrUnavailable):
		WriteError(w, http.StatusConflict, "bluetooth_unavailable", "蓝牙控制器不可用或 helper 未配置")
	case errors.As(err, &he):
		switch he.Code {
		case "invalid_argument":
			WriteError(w, http.StatusBadRequest, he.Code, he.Message)
		case "bluetooth_unavailable", "bluetooth_pair_failed", "bluetooth_connect_failed",
			"bluetooth_disconnect_failed", "bluetooth_remove_failed":
			WriteError(w, http.StatusConflict, he.Code, he.Message)
		default:
			// 未知 helper 错误保留原始 code/message，不伪装成蓝牙不可用。
			WriteError(w, http.StatusBadGateway, he.Code, he.Message)
		}
	default:
		WriteError(w, http.StatusBadGateway, "bluetooth_error", err.Error())
	}
}

var _ = strconv.Itoa
