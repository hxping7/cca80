package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/model"
	"firerouter-iot/internal/registry"
	"firerouter-iot/internal/store"
)

// mapServiceError maps registry/store errors to HTTP errors.
func (s *Server) deviceServiceErr(err error) *ServiceError {
	switch {
	case errors.Is(err, registry.ErrNotFound) || errors.Is(err, store.ErrNotFound):
		return Errf(http.StatusNotFound, "device_not_found", "设备不存在")
	case errors.Is(err, registry.ErrExists):
		return Errf(http.StatusConflict, "device_exists", "设备已存在（ID 或地址重复）")
	case errors.Is(err, registry.ErrDeviceDisabled):
		return Errf(http.StatusConflict, "device_disabled", "设备已禁用")
	case errors.Is(err, registry.ErrUnsupportedProtocol):
		return Errf(http.StatusBadRequest, "unsupported_protocol", "协议适配器不可用")
	case errors.Is(err, registry.ErrUnsupportedCommand):
		return Errf(http.StatusBadRequest, "unsupported_command", "不支持的命令")
	case errors.Is(err, registry.ErrInvalidParams):
		return Errf(http.StatusBadRequest, "invalid_params", "命令参数不合法")
	}
	if ue, ok := adapter.IsUnavailable(err); ok {
		return Errf(http.StatusConflict, ue.Protocol+"_unavailable", "%s", ue.Error()).WithDetails(map[string]any{"reason_code": ue.Reason})
	}
	if s.deps.ClassifyError != nil {
		if se := s.deps.ClassifyError(err); se != nil {
			return se
		}
	}
	return nil
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	q := r.URL.Query()
	room, protocol, onlineF, search := q.Get("room"), q.Get("protocol"), q.Get("online"), strings.ToLower(strings.TrimSpace(q.Get("q")))
	all := s.deps.Registry.List()
	items := make([]*model.Device, 0, len(all))
	onlineCount := 0
	for _, d := range all {
		if d.Online {
			onlineCount++
		}
		if room != "" && d.Room != room {
			continue
		}
		if protocol != "" && d.Protocol != protocol {
			continue
		}
		switch onlineF {
		case "1", "true":
			if !d.Online {
				continue
			}
		case "0", "false":
			if d.Online {
				continue
			}
		}
		if search != "" {
			hay := strings.ToLower(d.Name + " " + d.ID + " " + d.Room + " " + d.Address + " " + d.Model + " " + d.Protocol)
			if !strings.Contains(hay, search) {
				continue
			}
		}
		items = append(items, d)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "online": onlineCount})
}

type deviceRequest struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Room         string             `json:"room"`
	Protocol     string             `json:"protocol"`
	Address      string             `json:"address"`
	Style        string             `json:"style"`
	Model        string             `json:"model"`
	Vendor       string             `json:"vendor"`
	Firmware     string             `json:"firmware"`
	Source       string             `json:"source"`
	Enabled      *bool              `json:"enabled"`
	Capabilities []model.Capability `json:"capabilities"`
	Config       map[string]any     `json:"config"`
}

func (s *Server) handleCreateDevice(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	var req deviceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, "invalid_device", "name 必填", nil)
		return
	}
	if len([]rune(req.Name)) > 80 {
		writeErr(w, http.StatusBadRequest, "invalid_device", "name 过长（≤80）", nil)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	dev := &model.Device{
		ID:           strings.TrimSpace(req.ID),
		Name:         req.Name,
		Room:         strings.TrimSpace(req.Room),
		Protocol:     req.Protocol,
		Address:      req.Address,
		Style:        req.Style,
		Model:        req.Model,
		Vendor:       req.Vendor,
		Firmware:     req.Firmware,
		Source:       "manual",
		Enabled:      enabled,
		Capabilities: req.Capabilities,
		Config:       req.Config,
	}
	if req.Source == "auto" {
		dev.Source = "auto"
	}
	if len([]rune(dev.Room)) > 40 {
		writeErr(w, http.StatusBadRequest, "invalid_device", "room 过长（≤40）", nil)
		return
	}
	for _, c := range dev.Capabilities {
		if strings.TrimSpace(c.Key) == "" {
			writeErr(w, http.StatusBadRequest, "invalid_device", "capabilities 每项必须有 key", nil)
			return
		}
	}
	out, err := s.deps.Registry.Create(dev)
	if err != nil {
		if errors.Is(err, registry.ErrExists) {
			// Provide the conflicting device id when possible.
			addr := strings.TrimSpace(req.Address)
			if req.Protocol == "ble" {
				addr = strings.ToUpper(strings.ReplaceAll(addr, "-", ":"))
			}
			details := map[string]any{}
			for _, d := range s.deps.Registry.List() {
				if d.ID == dev.ID || (addr != "" && d.Address == addr) {
					details["device_id"] = d.ID
					break
				}
			}
			writeErr(w, http.StatusConflict, "device_exists", "设备已存在（ID 或地址重复）", details)
			return
		}
		if strings.Contains(err.Error(), "不支持") || strings.Contains(err.Error(), "必填") || strings.Contains(err.Error(), "格式") || strings.Contains(err.Error(), "只能") || strings.Contains(err.Error(), "长度") || strings.Contains(err.Error(), "长度") {
			writeErr(w, http.StatusBadRequest, "invalid_device", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "device_create", out.ID, out.Name+" ("+out.Protocol+")")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetDevice(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	d, ok := s.deps.Registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "device_not_found", "设备不存在", nil)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

type devicePatch struct {
	Name         *string         `json:"name"`
	Room         *string         `json:"room"`
	Enabled      *bool           `json:"enabled"`
	Model        *string         `json:"model"`
	Vendor       *string         `json:"vendor"`
	Firmware     *string         `json:"firmware"`
	Style        *string         `json:"style"`
	Address      *string         `json:"address"`
	Capabilities json.RawMessage `json:"capabilities"`
	Config       json.RawMessage `json:"config"`
}

func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	cur, ok := s.deps.Registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "device_not_found", "设备不存在", nil)
		return
	}
	var p devicePatch
	if !decodeJSON(w, r, &p) {
		return
	}
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		if name == "" {
			writeErr(w, http.StatusBadRequest, "invalid_device", "name 不能为空", nil)
			return
		}
		if len([]rune(name)) > 80 {
			writeErr(w, http.StatusBadRequest, "invalid_device", "name 过长（≤80）", nil)
			return
		}
		cur.Name = name
	}
	if p.Room != nil {
		if len([]rune(*p.Room)) > 40 {
			writeErr(w, http.StatusBadRequest, "invalid_device", "room 过长（≤40）", nil)
			return
		}
		cur.Room = strings.TrimSpace(*p.Room)
	}
	if p.Enabled != nil {
		cur.Enabled = *p.Enabled
	}
	if p.Model != nil {
		cur.Model = *p.Model
	}
	if p.Vendor != nil {
		cur.Vendor = *p.Vendor
	}
	if p.Firmware != nil {
		cur.Firmware = *p.Firmware
	}
	if p.Style != nil {
		cur.Style = *p.Style
	}
	if p.Address != nil {
		cur.Address = *p.Address
	}
	if len(p.Capabilities) > 0 && string(p.Capabilities) != "null" {
		var caps []model.Capability
		if err := json.Unmarshal(p.Capabilities, &caps); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_device", "capabilities 格式错误", nil)
			return
		}
		for _, c := range caps {
			if strings.TrimSpace(c.Key) == "" {
				writeErr(w, http.StatusBadRequest, "invalid_device", "capabilities 每项必须有 key", nil)
				return
			}
		}
		if caps == nil {
			caps = []model.Capability{}
		}
		cur.Capabilities = caps
	}
	if len(p.Config) > 0 && string(p.Config) != "null" {
		var cfg map[string]any
		if err := json.Unmarshal(p.Config, &cfg); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_device", "config 格式错误", nil)
			return
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		cur.Config = cfg
	}
	out, err := s.deps.Registry.Update(id, cur)
	if err != nil {
		if se := s.deviceServiceErr(err); se != nil {
			writeErr(w, se.Status, se.Code, se.Message, se.Details)
			return
		}
		if strings.Contains(err.Error(), "不可修改") || strings.Contains(err.Error(), "不支持") || strings.Contains(err.Error(), "格式") || strings.Contains(err.Error(), "只能") {
			writeErr(w, http.StatusBadRequest, "invalid_device", err.Error(), nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "device_update", id, out.Name)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	if err := s.deps.Registry.Delete(id); err != nil {
		if errors.Is(err, registry.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device_not_found", "设备不存在", nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "device_delete", id, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeviceCommand(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	var req struct {
		Command string         `json:"command"`
		Params  map[string]any `json:"params"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Command = strings.TrimSpace(req.Command)
	if req.Command == "" {
		writeErr(w, http.StatusBadRequest, "invalid_params", "command 必填", nil)
		return
	}
	dev, ok := s.deps.Registry.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "device_not_found", "设备不存在", nil)
		return
	}
	if !dev.Enabled {
		writeErr(w, http.StatusConflict, "device_disabled", "设备已禁用", nil)
		return
	}

	// BLE synchronous GATT read has a richer result than a plain command.
	if dev.Protocol == "ble" && req.Command == "read" {
		if s.deps.BLE == nil {
			writeErr(w, http.StatusConflict, "ble_unavailable", "BLE 适配器不可用", nil)
			return
		}
		if avail, reason, msg := s.deps.BLE.Available(); !avail {
			if msg == "" {
				msg = "BLE 当前不可用"
			}
			writeErr(w, http.StatusConflict, "ble_unavailable", msg, map[string]any{"reason_code": reason})
			return
		}
		res, err := s.deps.BLE.ReadGATT(r.Context(), dev.Address)
		if err != nil {
			if se := s.deviceServiceErr(err); se != nil {
				writeErr(w, se.Status, se.Code, se.Message, se.Details)
			} else if s.deps.ClassifyError != nil && s.deps.ClassifyError(err) != nil {
				se := s.deps.ClassifyError(err)
				writeErr(w, se.Status, se.Code, se.Message, se.Details)
			} else {
				writeErr(w, http.StatusBadGateway, "ble_gatt_error", err.Error(), nil)
			}
			return
		}
		var data map[string]any
		if raw, err := json.Marshal(res); err == nil {
			_ = json.Unmarshal(raw, &data)
		}
		s.deps.Registry.RecordEvent(dev.ID, "command", "read", map[string]any{"command": "read", "source": "api:" + sess.Username, "ok": true, "readings": data["readings"]})
		s.audit(r, sess.Username, "device_command", id, "command=read")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"result": map[string]any{
				"device_id": dev.ID, "command": "read", "ok": true, "message": "ok",
				"data": data, "ts": time.Now().UnixMilli(),
			},
		})
		return
	}

	res, err := s.deps.Registry.ExecuteCommand(r.Context(), id, req.Command, req.Params, "api:"+sess.Username)
	if err != nil {
		if se := s.deviceServiceErr(err); se != nil {
			writeErr(w, se.Status, se.Code, se.Message, se.Details)
		} else {
			writeErr(w, http.StatusBadGateway, "adapter_error", err.Error(), nil)
		}
		return
	}
	detail := "command=" + req.Command
	if len(req.Params) > 0 {
		if raw, e := json.Marshal(req.Params); e == nil {
			detail += " params=" + string(raw)
		}
	}
	s.audit(r, sess.Username, "device_command", id, detail)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (s *Server) handleDeviceTelemetry(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	if _, ok := s.deps.Registry.Get(id); !ok {
		writeErr(w, http.StatusNotFound, "device_not_found", "设备不存在", nil)
		return
	}
	q := r.URL.Query()
	key := strings.TrimSpace(q.Get("key"))
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 200
	}
	items, err := s.deps.Store.QueryTelemetry(id, key, from, to, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device_id": id, "count": len(items), "items": items})
}

func (s *Server) handleDeviceEvents(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	id := r.PathValue("id")
	if _, ok := s.deps.Registry.Get(id); !ok {
		writeErr(w, http.StatusNotFound, "device_not_found", "设备不存在", nil)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	items, err := s.deps.Store.ListEvents(id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleRooms(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	type roomInfo struct {
		Name   string `json:"name"`
		Count  int    `json:"count"`
		Online int    `json:"online"`
	}
	m := map[string]*roomInfo{}
	for _, d := range s.deps.Registry.List() {
		name := d.Room
		if name == "" {
			name = "未分配"
		}
		ri := m[name]
		if ri == nil {
			ri = &roomInfo{Name: name}
			m[name] = ri
		}
		ri.Count++
		if d.Online {
			ri.Online++
		}
	}
	out := make([]*roomInfo, 0, len(m))
	for _, ri := range m {
		out = append(out, ri)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}
