package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"firerouter-iot/internal/model"
	"firerouter-iot/internal/registry"
)

func anyToInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case float32:
		return int(x)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n)
		}
	}
	return 0
}

func jsonToMap(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

func (s *Server) handleBLEStatus(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.BLE == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "available": false, "state": "disabled", "error": "BLE 适配器未初始化"})
		return
	}
	writeJSON(w, http.StatusOK, s.deps.BLE.StatusJSON())
}

func (s *Server) handleBLERecover(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.BLE == nil {
		writeErr(w, http.StatusConflict, "ble_disabled", "BLE 适配器未初始化", nil)
		return
	}
	res, err := s.deps.BLE.Recover(r.Context())
	if err != nil {
		if se := s.deps.ClassifyError; se != nil {
			if e := se(err); e != nil {
				writeErr(w, e.Status, e.Code, e.Message, e.Details)
				return
			}
		}
		writeErr(w, http.StatusInternalServerError, "ble_recover_failed", err.Error(), nil)
		return
	}
	m := jsonToMap(res)
	ok, _ := m["success"].(bool)
	detail := "success=" + boolStr(ok)
	if e, _ := m["error"].(string); e != "" {
		detail += " error=" + e
	}
	s.audit(r, sess.Username, "ble_recover", "ble", detail)
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "result": res})
}

func (s *Server) handleBLEScan(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.BLE == nil {
		writeErr(w, http.StatusConflict, "ble_unavailable", "BLE 适配器未初始化", nil)
		return
	}
	var req struct {
		DurationSec int `json:"duration_sec"`
	}
	if r.Body != nil {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid_json", "JSON 解析失败: "+err.Error(), nil)
			return
		}
	}
	dur := req.DurationSec
	if dur == 0 {
		dur = 8
		if st := s.deps.Settings; st != nil {
			if v := st.Current().BLE.ScanDurationSec; v > 0 {
				dur = v
			}
		}
	}
	if dur < 2 || dur > 60 {
		writeErr(w, http.StatusBadRequest, "invalid_params", "duration_sec 需在 2..60 之间", nil)
		return
	}
	if err := s.deps.BLE.StartScan(r.Context(), time.Duration(dur)*time.Second); err != nil {
		if s.deps.ClassifyError != nil {
			if se := s.deps.ClassifyError(err); se != nil {
				writeErr(w, se.Status, se.Code, se.Message, se.Details)
				return
			}
		}
		writeErr(w, http.StatusConflict, "ble_unavailable", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "ble_scan", "ble", "duration_sec="+itoa(dur))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "scanning": true, "duration_sec": dur, "started_at": time.Now().UnixMilli()})
}

func (s *Server) handleBLEStopScan(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.BLE == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	_ = s.deps.BLE.StopScan()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleBLEScanResults(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.BLE == nil {
		writeJSON(w, http.StatusOK, map[string]any{"scanning": false, "started_at": 0, "duration_sec": 0, "remaining_sec": 0, "results": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, s.deps.BLE.ScanJSON())
}

func (s *Server) handleBLEDevices(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.BLE == nil {
		writeJSON(w, http.StatusOK, map[string]any{"scanning": false, "results": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, s.deps.BLE.ScanJSON())
}

func (s *Server) handleBLERead(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	mac := r.PathValue("mac")
	if err := registry.ValidateAddress("ble", mac); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_address", err.Error(), nil)
		return
	}
	if s.deps.BLE == nil {
		writeErr(w, http.StatusConflict, "ble_unavailable", "BLE 适配器未初始化", nil)
		return
	}
	if avail, reason, msg := s.deps.BLE.Available(); !avail {
		if msg == "" {
			msg = "BLE 当前不可用"
		}
		writeErr(w, http.StatusConflict, "ble_unavailable", msg, map[string]any{"reason_code": reason})
		return
	}
	res, err := s.deps.BLE.ReadGATT(r.Context(), mac)
	if err != nil {
		if s.deps.ClassifyError != nil {
			if se := s.deps.ClassifyError(err); se != nil {
				writeErr(w, se.Status, se.Code, se.Message, se.Details)
				return
			}
		}
		writeErr(w, http.StatusBadGateway, "ble_gatt_error", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "ble_read", mac, "")
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBLEImport(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	var req struct {
		Address     string `json:"address"`
		Name        string `json:"name"`
		Room        string `json:"room"`
		DeviceID    string `json:"device_id"`
		AddressType string `json:"address_type"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Address = strings.TrimSpace(req.Address)
	if err := registry.ValidateAddress("ble", req.Address); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_address", err.Error(), nil)
		return
	}
	mac := strings.ToUpper(strings.ReplaceAll(req.Address, "-", ":"))
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "BLE 设备 " + mac
	}
	cfg := map[string]any{}
	if req.AddressType != "" {
		cfg["address_type"] = req.AddressType
	}
	dev := &model.Device{
		ID:       strings.TrimSpace(req.DeviceID),
		Name:     name,
		Room:     strings.TrimSpace(req.Room),
		Protocol: "ble",
		Address:  mac,
		Source:   "manual",
		Enabled:  true,
		Config:   cfg,
	}
	out, err := s.deps.Registry.Create(dev)
	if err != nil {
		if errors.Is(err, registry.ErrExists) {
			details := map[string]any{}
			for _, d := range s.deps.Registry.List() {
				if d.Protocol == "ble" && strings.EqualFold(d.Address, mac) {
					details["device_id"] = d.ID
					break
				}
			}
			writeErr(w, http.StatusConflict, "device_exists", "该 BLE 设备已导入", details)
			return
		}
		writeErr(w, http.StatusBadRequest, "invalid_device", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "ble_import", out.ID, mac)
	writeJSON(w, http.StatusCreated, out)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
