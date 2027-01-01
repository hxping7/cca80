package api

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"firerouter-iot/internal/model"
	"firerouter-iot/internal/mqttbroker"
	"firerouter-iot/internal/store"
)

var mqttUsernameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{2,32}$`)

func (s *Server) handleMQTTStatus(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.MQTT == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "running": false, "clients": []any{}, "stats": map[string]any{}})
		return
	}
	writeJSON(w, http.StatusOK, s.deps.MQTT.StatusJSON())
}

func (s *Server) handleListMQTTUsers(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	users, err := s.deps.Store.ListMQTTUsers()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	if users == nil {
		users = []model.MQTTUser{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

func validMQTTRole(role string) bool {
	return role == "admin" || role == "device" || role == "readonly"
}

// mqttDeviceAddress resolves the MQTT namespace address of a device (falls
// back to the device id when the device has no explicit address).
func (s *Server) mqttDeviceAddress(deviceID string) string {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return ""
	}
	if d, ok := s.deps.Registry.Get(deviceID); ok && d != nil {
		if a := strings.TrimSpace(d.Address); a != "" {
			return a
		}
	}
	return deviceID
}

func writeInvalidTopics(w http.ResponseWriter) {
	writeErr(w, http.StatusBadRequest, "invalid_topics",
		"topics 仅允许 role=device 使用，且每项必须是合法的 MQTT 过滤器并以 cca80/<device_id>/... 或 cca80/<device_address>/... 开头（禁止 #、越权命名空间、$SYS、空项）", nil)
}

func (s *Server) handleCreateMQTTUser(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	var req struct {
		Username string   `json:"username"`
		Password string   `json:"password"`
		Role     string   `json:"role"`
		DeviceID string   `json:"device_id"`
		Topics   []string `json:"topics"`
		Enabled  *bool    `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if !mqttUsernameRe.MatchString(req.Username) {
		writeErr(w, http.StatusBadRequest, "invalid_user", "username 需为 2..32 位字母/数字/下划线/短横线/点", nil)
		return
	}
	if len(req.Password) < 6 {
		writeErr(w, http.StatusBadRequest, "invalid_user", "password 至少 6 位", nil)
		return
	}
	if !validMQTTRole(req.Role) {
		writeErr(w, http.StatusBadRequest, "invalid_user", "role 必须为 admin / device / readonly", nil)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	req.DeviceID = strings.TrimSpace(req.DeviceID)
	deviceAddr := ""
	if req.Role == "device" {
		if req.DeviceID == "" {
			writeErr(w, http.StatusBadRequest, "invalid_user", "role=device 时必须指定 device_id", nil)
			return
		}
		if _, ok := s.deps.Registry.Get(req.DeviceID); !ok {
			writeErr(w, http.StatusBadRequest, "invalid_user", "device_id 对应的设备不存在", nil)
			return
		}
		deviceAddr = s.mqttDeviceAddress(req.DeviceID)
	} else {
		req.DeviceID = ""
	}
	topics, err := mqttbroker.ValidateTopics(req.Role, req.DeviceID, deviceAddr, req.Topics)
	if err != nil {
		writeInvalidTopics(w)
		return
	}
	u := &model.MQTTUser{Username: req.Username, Role: req.Role, DeviceID: req.DeviceID, Topics: topics, Enabled: enabled}
	if err := s.deps.Store.SaveMQTTUser(u, store.HashPassword(req.Password), true); err != nil {
		if errors.Is(err, store.ErrExists) {
			writeErr(w, http.StatusConflict, "user_exists", "MQTT 账号已存在", nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	s.audit(r, sess.Username, "mqtt_user_create", u.Username, "role="+u.Role+" device="+u.DeviceID)
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleUpdateMQTTUser(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	username := r.PathValue("username")
	cur, _, ok, err := s.deps.Store.GetMQTTUser(username)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "user_not_found", "MQTT 账号不存在", nil)
		return
	}
	var req struct {
		Password *string   `json:"password"`
		Role     *string   `json:"role"`
		DeviceID *string   `json:"device_id"`
		Topics   *[]string `json:"topics"`
		Enabled  *bool     `json:"enabled"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Password != nil && *req.Password != "" {
		if len(*req.Password) < 6 {
			writeErr(w, http.StatusBadRequest, "invalid_user", "password 至少 6 位", nil)
			return
		}
	}
	if req.Role != nil {
		if !validMQTTRole(*req.Role) {
			writeErr(w, http.StatusBadRequest, "invalid_user", "role 必须为 admin / device / readonly", nil)
			return
		}
		cur.Role = *req.Role
	}
	if req.DeviceID != nil {
		cur.DeviceID = strings.TrimSpace(*req.DeviceID)
	}
	deviceAddr := ""
	if cur.Role == "device" {
		if cur.DeviceID == "" {
			writeErr(w, http.StatusBadRequest, "invalid_user", "role=device 时必须指定 device_id", nil)
			return
		}
		if _, ok := s.deps.Registry.Get(cur.DeviceID); !ok {
			writeErr(w, http.StatusBadRequest, "invalid_user", "device_id 对应的设备不存在", nil)
			return
		}
		deviceAddr = s.mqttDeviceAddress(cur.DeviceID)
	} else {
		cur.DeviceID = ""
	}
	if req.Topics != nil {
		cur.Topics = *req.Topics
	}
	topics, err := mqttbroker.ValidateTopics(cur.Role, cur.DeviceID, deviceAddr, cur.Topics)
	if err != nil {
		writeInvalidTopics(w)
		return
	}
	cur.Topics = topics
	if req.Enabled != nil {
		cur.Enabled = *req.Enabled
	}
	hash := ""
	if req.Password != nil && *req.Password != "" {
		hash = store.HashPassword(*req.Password)
	}
	if err := s.deps.Store.SaveMQTTUser(&cur, hash, false); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user_not_found", "MQTT 账号不存在", nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	// Push the change to the broker: online connections of this account get
	// the new ACL immediately; disabling the account disconnects them.
	disconnected := 0
	if s.deps.MQTT != nil {
		disconnected = s.deps.MQTT.ApplyUserChange(cur, deviceAddr)
	}
	detail := "role=" + cur.Role + " enabled=" + boolStr(cur.Enabled)
	if hash != "" {
		detail += " password_changed"
	}
	if disconnected > 0 {
		detail += " disconnected=" + strconv.Itoa(disconnected)
	}
	s.audit(r, sess.Username, "mqtt_user_update", cur.Username, detail)
	writeJSON(w, http.StatusOK, cur)
}

func (s *Server) handleDeleteMQTTUser(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	username := r.PathValue("username")
	if _, _, ok, _ := s.deps.Store.GetMQTTUser(username); !ok {
		writeErr(w, http.StatusNotFound, "user_not_found", "MQTT 账号不存在", nil)
		return
	}
	if err := s.deps.Store.DeleteMQTTUser(username); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	// A deleted account must lose access immediately: disconnect all of its
	// online connections.
	disconnected := 0
	if s.deps.MQTT != nil {
		disconnected = s.deps.MQTT.ApplyUserChange(model.MQTTUser{Username: username, Enabled: false}, "")
	}
	detail := ""
	if disconnected > 0 {
		detail = "disconnected=" + strconv.Itoa(disconnected)
	}
	s.audit(r, sess.Username, "mqtt_user_delete", username, detail)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
