package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"firerouter-iot/internal/api"
	"firerouter-iot/internal/ble"
	"firerouter-iot/internal/model"
	"firerouter-iot/internal/mqttbroker"
	"firerouter-iot/internal/store"
)

// settingsManager owns the runtime-mutable Settings: deep-merge of partial
// patches, validation, persistence and side effects (MQTT broker hot
// reconfigure, BLE adapter reconfiguration).
type settingsManager struct {
	mu      sync.RWMutex
	st      *store.Store
	current model.Settings
	mqtt    *mqttbroker.Service
	ble     *ble.Adapter
	logger  *slog.Logger
}

func (m *settingsManager) Current() model.Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current
}

func (m *settingsManager) Apply(patch map[string]any) (model.Settings, bool, error) {
	if patch == nil {
		return m.Current(), false, api.Errf(http.StatusBadRequest, "invalid_settings", "请求体必须是 JSON 对象")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	prev := m.current
	curMap, err := structToMap(prev)
	if err != nil {
		return prev, false, err
	}
	clean := sanitizePatch(patch)
	merged := deepMerge(curMap, clean)
	nextJSON, err := json.Marshal(merged)
	if err != nil {
		return prev, false, api.Errf(http.StatusBadRequest, "invalid_settings", "合并设置失败: %v", err)
	}
	next := prev
	if err := json.Unmarshal(nextJSON, &next); err != nil {
		return prev, false, api.Errf(http.StatusBadRequest, "invalid_settings", "设置字段类型不合法: %v", err)
	}
	// ntfy_token: "__keep__" (or absent) keeps the stored token; empty string clears it.
	if ntfyPatch, ok := clean["notify"].(map[string]any); ok {
		if tok, ok := ntfyPatch["ntfy_token"].(string); ok {
			if tok == "__keep__" {
				next.Notify.NtfyToken = prev.Notify.NtfyToken
			}
		}
	} else {
		next.Notify.NtfyToken = prev.Notify.NtfyToken
	}
	if err := validateSettings(&next); err != nil {
		return prev, false, api.Errf(http.StatusBadRequest, "invalid_settings", "%s", err.Error())
	}
	if err := m.st.SaveSettings(next); err != nil {
		return prev, false, fmt.Errorf("save settings: %w", err)
	}
	m.current = next

	mqttChanged := prev.MQTT != next.MQTT
	restarted := false
	var mqttErr error
	if mqttChanged && m.mqtt != nil {
		if err := m.mqtt.Reconfigure(context.Background(), mqttbroker.Config{Bind: next.MQTT.Bind, Port: next.MQTT.Port, Enabled: next.MQTT.Enabled}); err != nil {
			mqttErr = err
			m.logger.Warn("mqtt reconfigure after settings update failed", "err", err)
		} else {
			restarted = true
		}
	}
	if prev.BLE != next.BLE && m.ble != nil {
		m.ble.ApplySettings(next.BLE.Enabled, next.BLE.PeriodicScan, next.BLE.ScanDurationSec, next.BLE.ScanIntervalSec, next.BLE.OnlineTimeoutSec)
	}
	if mqttErr != nil {
		return next, false, api.Errf(http.StatusConflict, "mqtt_bind_failed", "MQTT 监听 %s:%d 启动失败: %v", next.MQTT.Bind, next.MQTT.Port, mqttErr).
			WithDetails(map[string]any{"bind": next.MQTT.Bind, "port": next.MQTT.Port})
	}
	return next, restarted, nil
}

// sanitizePatch drops read-only keys the UI may echo back (mqtt running
// status etc.) and returns a plain JSON-typed copy of the patch.
func sanitizePatch(patch map[string]any) map[string]any {
	out := make(map[string]any, len(patch))
	for k, v := range patch {
		switch k {
		case "saved_at", "updated_at", "mqtt_running", "mqtt_status":
			continue
		case "mqtt":
			if sub, ok := v.(map[string]any); ok {
				c := make(map[string]any, len(sub))
				for sk, sv := range sub {
					if sk == "running" || sk == "error" || sk == "clients" || sk == "stats" {
						continue
					}
					c[sk] = sv
				}
				out[k] = c
				continue
			}
		}
		out[k] = v
	}
	return out
}

func structToMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// deepMerge merges src into a copy of dst: nested objects are merged
// recursively, scalars and arrays replace.
func deepMerge(dst, src map[string]any) map[string]any {
	out := make(map[string]any, len(dst)+len(src))
	for k, v := range dst {
		out[k] = v
	}
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := out[k].(map[string]any); ok {
				out[k] = deepMerge(dm, sm)
				continue
			}
			out[k] = deepMerge(map[string]any{}, sm)
			continue
		}
		out[k] = v
	}
	return out
}

func validateSettings(s *model.Settings) error {
	s.SiteName = strings.TrimSpace(s.SiteName)
	if s.SiteName == "" {
		s.SiteName = "firerouterIoT"
	}
	if len(s.SiteName) > 64 {
		return fmt.Errorf("site_name 过长（最多 64 字符）")
	}
	if s.OnlineTimeoutSec < 0 || s.OnlineTimeoutSec > 86400 {
		return fmt.Errorf("online_timeout_sec 需在 0..86400 之间（0 表示禁用）")
	}

	// MQTT
	s.MQTT.Bind = strings.TrimSpace(s.MQTT.Bind)
	if s.MQTT.Bind == "" {
		s.MQTT.Bind = "0.0.0.0"
	}
	if net.ParseIP(s.MQTT.Bind) == nil && s.MQTT.Bind != "localhost" {
		return fmt.Errorf("mqtt.bind 必须是合法 IP（如 0.0.0.0 / 127.0.0.1）")
	}
	if s.MQTT.Port < 1024 || s.MQTT.Port > 65535 {
		return fmt.Errorf("mqtt.port 需在 1024..65535 之间（服务以非 root 用户运行，不能绑定特权端口）")
	}

	// Notify
	n := &s.Notify
	n.WebhookURL = strings.TrimSpace(n.WebhookURL)
	n.NtfyURL = strings.TrimSpace(n.NtfyURL)
	n.NtfyTopic = strings.TrimSpace(n.NtfyTopic)
	if n.TimeoutSec == 0 {
		n.TimeoutSec = 8
	}
	if n.TimeoutSec < 1 || n.TimeoutSec > 60 {
		return fmt.Errorf("notify.timeout_sec 需在 1..60 之间")
	}
	if n.WebhookURL != "" {
		if err := validateHTTPURL(n.WebhookURL); err != nil {
			return fmt.Errorf("notify.webhook_url 不合法: %v", err)
		}
	}
	if n.NtfyURL != "" {
		if err := validateHTTPURL(n.NtfyURL); err != nil {
			return fmt.Errorf("notify.ntfy_url 不合法: %v", err)
		}
	}
	if n.Enabled && n.WebhookURL == "" && (n.NtfyURL == "" || n.NtfyTopic == "") {
		return fmt.Errorf("启用通知时至少需配置 webhook_url 或 ntfy_url + ntfy_topic")
	}
	if len(n.NtfyTopic) > 128 {
		return fmt.Errorf("notify.ntfy_topic 过长")
	}

	// Retention
	r := &s.Retention
	if r.TelemetryDays < 1 || r.TelemetryDays > 365 {
		return fmt.Errorf("retention.telemetry_days 需在 1..365 之间")
	}
	if r.RuleLogDays < 1 || r.RuleLogDays > 365 {
		return fmt.Errorf("retention.rule_log_days 需在 1..365 之间")
	}
	if r.EventDays < 1 || r.EventDays > 365 {
		return fmt.Errorf("retention.event_days 需在 1..365 之间")
	}
	if r.MaxTelemetryRows < 1000 || r.MaxTelemetryRows > 20000000 {
		return fmt.Errorf("retention.max_telemetry_rows 需在 1000..20000000 之间")
	}
	if r.MaxDBSizeMB < 8 || r.MaxDBSizeMB > 2048 {
		return fmt.Errorf("retention.max_db_size_mb 需在 8..2048 之间")
	}

	// BLE
	b := &s.BLE
	if b.ScanDurationSec < 2 || b.ScanDurationSec > 60 {
		return fmt.Errorf("ble.scan_duration_sec 需在 2..60 之间")
	}
	if b.ScanIntervalSec < 10 || b.ScanIntervalSec > 3600 {
		return fmt.Errorf("ble.scan_interval_sec 需在 10..3600 之间")
	}
	if b.OnlineTimeoutSec < 10 || b.OnlineTimeoutSec > 86400 {
		return fmt.Errorf("ble.online_timeout_sec 需在 10..86400 之间")
	}
	if b.OnlineTimeoutSec < b.ScanIntervalSec {
		return fmt.Errorf("ble.online_timeout_sec 不应小于 ble.scan_interval_sec")
	}
	return nil
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("仅支持 http:// 或 https://")
	}
	if u.Host == "" {
		return fmt.Errorf("缺少主机名")
	}
	return nil
}
