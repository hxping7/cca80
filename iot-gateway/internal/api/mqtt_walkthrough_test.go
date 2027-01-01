package api

import (
	"strings"
	"testing"

	"firerouter-iot/internal/mqttbroker"
)

// MQTT 走读回归测试（API 层）。

// 契约：GET /api/mqtt/status 无客户端时 clients 必须是数组 []，不能是 null。
func TestMQTTStatusClientsArrayWhenEmpty(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	tok, _ := e.login("AdminPass123")
	// Use a real, disabled broker service so Status() is the production shape.
	svc := mqttbroker.New(mqttbroker.Config{}, nil, nil, nil, nil)
	e.mqtt.status = svc.Status()

	r := e.do("GET", "/api/mqtt/status", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("status code=%d body=%s", r.code, r.body)
	}
	if strings.Contains(string(r.body), `"clients":null`) {
		t.Fatalf("clients must be [] not null: %s", r.body)
	}
	if !strings.Contains(string(r.body), `"clients":[]`) {
		t.Fatalf("clients must be []: %s", r.body)
	}
}

// 契约：role=device 的 topics 仅允许以 cca80/<D>/... 或 cca80/<A>/... 开头的合法过滤器。
func TestMQTTUserTopicsValidation(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	tok, _ := e.login("AdminPass123")
	if r := e.do("POST", "/api/devices", map[string]any{"name": "esp", "protocol": "mqtt", "address": "esp32-1"}, tok, nil); r.code != 201 {
		t.Fatalf("create device: %d %s", r.code, r.body)
	}

	badTopics := []any{
		[]string{"#"},
		[]string{"cca80/+/#"},
		[]string{"cca80/other/#"},
		[]string{"$SYS/#"},
		[]string{""},
		[]string{"   "},
		[]string{"cca80/esp32-1"},
		[]string{"cca80/esp32-1/te+metry"},
		[]string{"cca80/esp32-1/a#"},
		[]string{"cca80/esp32-1/#/x"},
		[]string{"cca80/esp32-10/#"},
		[]string{"other/esp32-1/#"},
		[]string{"/cca80/esp32-1/#"},
		[]string{"cca80/esp32-1/#", "#"},
	}
	for i, topics := range badTopics {
		r := e.do("POST", "/api/mqtt/users", map[string]any{
			"username": "dev-bad", "password": "secret1", "role": "device", "device_id": "mqtt-esp32-1", "topics": topics,
		}, tok, nil)
		if r.code != 400 || errCode(t, r) != "invalid_topics" {
			t.Fatalf("bad topics #%d %v: code=%d body=%s", i, topics, r.code, r.body)
		}
	}

	// Non-device roles must not carry extra topics.
	if r := e.do("POST", "/api/mqtt/users", map[string]any{
		"username": "adm-1", "password": "secret1", "role": "admin", "topics": []string{"cca80/esp32-1/#"},
	}, tok, nil); r.code != 400 || errCode(t, r) != "invalid_topics" {
		t.Fatalf("admin with topics: code=%d body=%s", r.code, r.body)
	}

	// Valid topics: trimmed, deduplicated, only allowed namespace.
	r := e.do("POST", "/api/mqtt/users", map[string]any{
		"username": "dev-ok", "password": "secret1", "role": "device", "device_id": "mqtt-esp32-1",
		"topics": []string{" cca80/esp32-1/telemetry/# ", "cca80/esp32-1/state", "cca80/esp32-1/state", "cca80/esp32-1/cmd/+/x"},
	}, tok, nil)
	if r.code != 201 {
		t.Fatalf("valid topics create: %d %s", r.code, r.body)
	}
	u := r.json(t)
	topics, _ := u["topics"].([]any)
	want := []string{"cca80/esp32-1/telemetry/#", "cca80/esp32-1/state", "cca80/esp32-1/cmd/+/x"}
	if len(topics) != len(want) {
		t.Fatalf("topics not normalised: %v", topics)
	}
	for i := range want {
		if topics[i] != want[i] {
			t.Fatalf("topics[%d]=%v want %q", i, topics[i], want[i])
		}
	}

	// Update rejects bad topics.
	if r := e.do("PUT", "/api/mqtt/users/dev-ok", map[string]any{"topics": []string{"#"}}, tok, nil); r.code != 400 || errCode(t, r) != "invalid_topics" {
		t.Fatalf("update bad topics: code=%d body=%s", r.code, r.body)
	}
	// Update with valid topics succeeds and notifies the broker with device address.
	r = e.do("PUT", "/api/mqtt/users/dev-ok", map[string]any{"topics": []string{"cca80/esp32-1/telemetry/#"}}, tok, nil)
	if r.code != 200 {
		t.Fatalf("update good topics: %d %s", r.code, r.body)
	}
	if len(e.mqtt.applied) == 0 {
		t.Fatal("update did not notify broker (ApplyUserChange)")
	}
	last := e.mqtt.applied[len(e.mqtt.applied)-1]
	if last.Username != "dev-ok" || last.Role != "device" || !last.Enabled || last.DeviceAddress != "esp32-1" ||
		len(last.Topics) != 1 || last.Topics[0] != "cca80/esp32-1/telemetry/#" {
		t.Fatalf("applied change = %+v", last)
	}
}

// 契约：PUT 禁用/修改与 DELETE 必须通知 broker 刷新或断开在线连接（CONTRACT §3.4）。
func TestMQTTUserChangeNotifiesBroker(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	tok, _ := e.login("AdminPass123")
	if r := e.do("POST", "/api/devices", map[string]any{"name": "esp", "protocol": "mqtt", "address": "esp32-1"}, tok, nil); r.code != 201 {
		t.Fatalf("create device: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/api/mqtt/users", map[string]any{
		"username": "dev-live", "password": "secret1", "role": "device", "device_id": "mqtt-esp32-1",
	}, tok, nil); r.code != 201 {
		t.Fatalf("create user: %d %s", r.code, r.body)
	}
	e.mqtt.dropCount = 2

	// Disable: ApplyUserChange must be called with Enabled=false and device address.
	r := e.do("PUT", "/api/mqtt/users/dev-live", map[string]any{"enabled": false}, tok, nil)
	if r.code != 200 {
		t.Fatalf("disable update: %d %s", r.code, r.body)
	}
	if len(e.mqtt.applied) != 1 {
		t.Fatalf("applied=%v, want 1 call", e.mqtt.applied)
	}
	if a := e.mqtt.applied[0]; a.Username != "dev-live" || a.Enabled || a.Role != "device" || a.DeviceAddress != "esp32-1" {
		t.Fatalf("disable applied=%+v", a)
	}

	// Role change with topics -> applied with new role and validated topics.
	r = e.do("PUT", "/api/mqtt/users/dev-live", map[string]any{"role": "readonly", "enabled": true}, tok, nil)
	if r.code != 200 {
		t.Fatalf("role update: %d %s", r.code, r.body)
	}
	if a := e.mqtt.applied[len(e.mqtt.applied)-1]; a.Role != "readonly" || a.DeviceAddress != "" || !a.Enabled {
		t.Fatalf("role applied=%+v", a)
	}

	// Delete: disconnect remaining connections (Enabled=false notification).
	e.mqtt.dropCount = 1
	if r := e.do("DELETE", "/api/mqtt/users/dev-live", nil, tok, nil); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	if a := e.mqtt.applied[len(e.mqtt.applied)-1]; a.Username != "dev-live" || a.Enabled {
		t.Fatalf("delete applied=%+v", a)
	}
}
