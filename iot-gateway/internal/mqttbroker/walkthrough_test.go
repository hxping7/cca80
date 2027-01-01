package mqttbroker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/model"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// MQTT 走读回归测试（docs/MQTT_CODE_WALKTHROUGH.md）。
// 每个用例对应一个走读发现的缺陷，先红后绿。

// waitUntil polls cond until true or timeout.
func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", msg)
}

func (h *testHarness) snapshot() []adapter.Inbound {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]adapter.Inbound, len(h.inbounds))
	copy(out, h.inbounds)
	return out
}

func countByKind(ins []adapter.Inbound, kind string) int {
	n := 0
	for _, in := range ins {
		if in.Kind == kind {
			n++
		}
	}
	return n
}

// Bug a: 一条 live publish 必须且只入站一次（不允许 inline 订阅 + OnPublish 双投）。
func TestPublishIngestedExactlyOnce(t *testing.T) {
	port := freePort(t)
	h := newHarness(t, port)
	admin := connectClient(t, port, "admin-once", "admin", "admin-pass-123")
	defer admin.Disconnect(250)

	// 1) non-retained single-key telemetry (QoS1)
	tok := admin.Publish("cca80/esp32-1/telemetry/temperature", 1, false, "21.5")
	tok.WaitTimeout(2 * time.Second)
	if err := tok.Error(); err != nil {
		t.Fatalf("publish telemetry: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool { return h.countInbound() >= 1 }, "telemetry inbound")
	time.Sleep(350 * time.Millisecond)
	ins := h.snapshot()
	if len(ins) != 1 {
		t.Fatalf("non-retained telemetry ingested %d times, want exactly 1: %+v", len(ins), ins)
	}
	if ins[0].Kind != adapter.KindTelemetry || ins[0].Key != "temperature" {
		t.Fatalf("unexpected inbound: %+v", ins[0])
	}

	// 2) non-retained QoS0 event
	tok = admin.Publish("cca80/esp32-1/event/button", 0, false, `{"name":"button","data":{"n":1}}`)
	tok.WaitTimeout(2 * time.Second)
	waitUntil(t, 3*time.Second, func() bool { return h.countInbound() >= 2 }, "event inbound")
	time.Sleep(300 * time.Millisecond)
	ins = h.snapshot()
	if len(ins) != 2 {
		t.Fatalf("after QoS0 event total inbounds=%d, want 2: %+v", len(ins), ins)
	}

	// 3) retained meta publish → ingested exactly once
	tok = admin.Publish("cca80/esp32-1/meta", 1, true, `{"name":"ESP-1","model":"ESP32"}`)
	tok.WaitTimeout(2 * time.Second)
	waitUntil(t, 3*time.Second, func() bool { return h.countInbound() >= 3 }, "meta inbound")
	time.Sleep(300 * time.Millisecond)
	ins = h.snapshot()
	if len(ins) != 3 || countByKind(ins, adapter.KindMeta) != 1 {
		t.Fatalf("retained meta should add exactly 1 inbound, inbounds=%d meta=%d: %+v",
			len(ins), countByKind(ins, adapter.KindMeta), ins)
	}

	// 4) second retained meta publish (update) → adds exactly one more, still no inline replay fan-out
	tok = admin.Publish("cca80/esp32-1/meta", 1, true, `{"name":"ESP-1b"}`)
	tok.WaitTimeout(2 * time.Second)
	waitUntil(t, 3*time.Second, func() bool { return countByKind(h.snapshot(), adapter.KindMeta) >= 2 }, "meta#2 inbound")
	time.Sleep(300 * time.Millisecond)
	ins = h.snapshot()
	if len(ins) != 4 || countByKind(ins, adapter.KindMeta) != 2 {
		t.Fatalf("second retained meta should add exactly 1 inbound, inbounds=%d meta=%d: %+v",
			len(ins), countByKind(ins, adapter.KindMeta), ins)
	}
}

// Bug b: 同 ClientID 接管重连后，旧连接断开不得删除新连接的 entry。
func TestSameClientIDTakeoverKeepsNewEntry(t *testing.T) {
	port := freePort(t)
	h := newHarness(t, port)

	oldCli := connectClient(t, port, "esp32-1", "dev1", "dev-secret-123")
	defer oldCli.Disconnect(50)

	// Second connection with the same ClientID takes over.
	newCli := connectClient(t, port, "esp32-1", "dev1", "dev-secret-123")
	defer newCli.Disconnect(250)

	// Wait for old connection to be torn down (broker kicks it).
	waitUntil(t, 3*time.Second, func() bool { return !oldCli.IsConnected() }, "old client disconnected")
	time.Sleep(250 * time.Millisecond)

	if !newCli.IsConnected() {
		t.Fatal("new client was disconnected after takeover")
	}
	// New connection must still be authorised: subscribe own command topic.
	token := newCli.Subscribe("cca80/esp32-1/set", 1, nil)
	token.WaitTimeout(2 * time.Second)
	if err := token.Error(); err != nil {
		t.Fatalf("new client subscribe after takeover: %v", err)
	}
	if st, ok := token.(*mqtt.SubscribeToken); ok {
		if code := st.Result()["cca80/esp32-1/set"]; code > 2 {
			t.Fatalf("new client after takeover lost ACL: suback=%d", code)
		}
	}
	// Publish own telemetry must be accepted and ingested once.
	tok := newCli.Publish("cca80/esp32-1/telemetry/temperature", 1, false, "22.2")
	tok.WaitTimeout(2 * time.Second)
	if err := tok.Error(); err != nil {
		t.Fatalf("new client publish after takeover: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		for _, in := range h.snapshot() {
			if in.Kind == adapter.KindTelemetry && in.Key == "temperature" {
				return true
			}
		}
		return false
	}, "telemetry from new client")
	time.Sleep(200 * time.Millisecond)
	if !newCli.IsConnected() {
		t.Fatal("new client got disconnected when publishing after takeover")
	}
	st := h.svc.Status()
	if len(st.Clients) != 1 || st.Clients[0].Username != "dev1" {
		t.Fatalf("status clients after takeover = %+v", st.Clients)
	}
}

// Bug d: status 无客户端时 clients 必须是 JSON 数组 []，不能是 null。
func TestStatusClientsJSONIsEmptyArray(t *testing.T) {
	h := New(Config{Enabled: false}, nil, nil, nil, nil)
	st := h.Status()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}
	if strings.Contains(string(b), `"clients":null`) || !strings.Contains(string(b), `"clients":[]`) {
		t.Fatalf("status JSON must contain clients:[], got %s", b)
	}
}

// Bug f: Command 必须尊重 ctx 取消；非法地址/key/topic 必须返回 ErrInvalidParams。
func TestCommandContextCanceledDoesNotPublish(t *testing.T) {
	port := freePort(t)
	h := newHarness(t, port)

	dev := connectClient(t, port, "esp32-1", "dev1", "dev-secret-123")
	defer dev.Disconnect(250)
	var got atomic.Int32
	sub := dev.Subscribe("cca80/esp32-1/set", 1, func(_ mqtt.Client, _ mqtt.Message) { got.Add(1) })
	sub.WaitTimeout(2 * time.Second)
	if err := sub.Error(); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := h.svc.Command(ctx, &model.Device{ID: "mqtt-esp32-1", Address: "esp32-1", Style: StyleCCA80}, adapter.Command{
		Name: "set", Params: map[string]any{"power": "ON"},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx: err=%v, want context.Canceled", err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := got.Load(); n != 0 {
		t.Fatalf("canceled command was published %d times", n)
	}
}

func TestBuildCommandRejectsInjectedTopics(t *testing.T) {
	cases := []struct {
		name string
		dev  *model.Device
		cmd  adapter.Command
	}{
		{"cca80 addr slash", &model.Device{Address: "a/b"}, adapter.Command{Name: "set", Params: map[string]any{"power": "ON"}}},
		{"cca80 addr plus", &model.Device{Address: "a+"}, adapter.Command{Name: "set", Params: map[string]any{"power": "ON"}}},
		{"cca80 addr hash", &model.Device{Address: "a#"}, adapter.Command{Name: "set", Params: map[string]any{"power": "ON"}}},
		{"cca80 addr ctrl", &model.Device{Address: "a\x01b"}, adapter.Command{Name: "set", Params: map[string]any{"power": "ON"}}},
		{"cca80 set key empty", &model.Device{Address: "esp32-1"}, adapter.Command{Name: "set:", Params: map[string]any{}}},
		{"cca80 set key slash", &model.Device{Address: "esp32-1"}, adapter.Command{Name: "set:a/b", Params: map[string]any{"value": 1}}},
		{"cca80 set key plus", &model.Device{Address: "esp32-1"}, adapter.Command{Name: "set:power+", Params: map[string]any{"value": 1}}},
		{"cca80 set key hash", &model.Device{Address: "esp32-1"}, adapter.Command{Name: "set:power#", Params: map[string]any{"value": 1}}},
		{"cca80 set key ctrl", &model.Device{Address: "esp32-1"}, adapter.Command{Name: "set:power\x7f", Params: map[string]any{"value": 1}}},
		{"tasmota addr slash", &model.Device{Address: "s31/x", Style: StyleTasmota}, adapter.Command{Name: "read"}},
		{"tasmota param key slash", &model.Device{Address: "plug-1", Style: StyleTasmota}, adapter.Command{Name: "set", Params: map[string]any{"a/b": "1"}}},
		{"tasmota param key hash", &model.Device{Address: "plug-1", Style: StyleTasmota}, adapter.Command{Name: "set", Params: map[string]any{"a#": "1"}}},
		{"esphome addr slash", &model.Device{Address: "n/1", Style: StyleESPHome}, adapter.Command{Name: "set", Params: map[string]any{"relay": "ON"}}},
		{"esphome key slash", &model.Device{Address: "node-1", Style: StyleESPHome}, adapter.Command{Name: "set", Params: map[string]any{"a/b": "ON"}}},
		{"esphome key hash", &model.Device{Address: "node-1", Style: StyleESPHome}, adapter.Command{Name: "set", Params: map[string]any{"a#": "ON"}}},
		{"esphome prefix inject", &model.Device{Address: "node-1", Style: StyleESPHome, Config: map[string]any{"topic_prefix": "node/1#"}}, adapter.Command{Name: "set", Params: map[string]any{"relay": "ON"}}},
		{"esphome override wildcard", &model.Device{Address: "node-1", Style: StyleESPHome, Config: map[string]any{"command_topics": map[string]any{"relay": "bad/#"}}}, adapter.Command{Name: "set", Params: map[string]any{"relay": "ON"}}},
		{"esphome override plus", &model.Device{Address: "node-1", Style: StyleESPHome, Config: map[string]any{"command_topics": map[string]any{"relay": "bad/+/cmd"}}}, adapter.Command{Name: "set", Params: map[string]any{"relay": "ON"}}},
		{"esphome override ctrl", &model.Device{Address: "node-1", Style: StyleESPHome, Config: map[string]any{"command_topics": map[string]any{"relay": "bad/\x01"}}}, adapter.Command{Name: "set", Params: map[string]any{"relay": "ON"}}},
		{"esphome override empty", &model.Device{Address: "node-1", Style: StyleESPHome, Config: map[string]any{"command_topics": map[string]any{"relay": ""}}}, adapter.Command{Name: "set", Params: map[string]any{"relay": "ON"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := buildCommand(tc.dev, tc.cmd)
			if !errors.Is(err, ErrInvalidParams) {
				t.Fatalf("err=%v (plan=%+v), want ErrInvalidParams", err, plan)
			}
		})
	}
}

// Valid commands keep working after validation is added.
func TestBuildCommandValidStillWorks(t *testing.T) {
	plan, err := buildCommand(&model.Device{Address: "esp32-1"}, adapter.Command{Name: "set:power", Params: map[string]any{"value": "ON"}})
	if err != nil || len(plan.topics) != 1 || plan.topics[0] != "cca80/esp32-1/set/power" || string(plan.payloads[0]) != "ON" {
		t.Fatalf("cca80 set:<key> plan=%+v err=%v", plan, err)
	}
	plan, err = buildCommand(&model.Device{Address: "plug-1", Style: StyleTasmota}, adapter.Command{Name: "set", Params: map[string]any{"power": "on"}})
	if err != nil || plan.topics[0] != "cmnd/plug-1/POWER" || string(plan.payloads[0]) != "ON" {
		t.Fatalf("tasmota plan=%+v err=%v", plan, err)
	}
	plan, err = buildCommand(&model.Device{Address: "node-1", Style: StyleESPHome, Config: map[string]any{
		"topic_prefix":   "home/node1",
		"command_topics": map[string]any{"relay": "home/node1/switch/relay/command"},
	}}, adapter.Command{Name: "set", Params: map[string]any{"relay": "ON", "brightness": 128}})
	if err != nil || len(plan.topics) != 2 {
		t.Fatalf("esphome plan=%+v err=%v", plan, err)
	}
}

// Bug g: Reconfigure/Stop 必须等待 worker 退出且不消费旧队列中的残余消息。
func TestReconfigureWaitsWorkerAndDropsStaleInbound(t *testing.T) {
	port := freePort(t)
	started := make(chan struct{})
	gate := make(chan struct{})
	var processed atomic.Int32
	var firstOnce sync.Once

	svc := New(Config{Bind: "127.0.0.1", Port: port, Enabled: true},
		func(username, password string) (AuthInfo, bool) {
			if username == "admin" && password == "pw-123456" {
				return AuthInfo{Username: "admin", Role: "admin"}, true
			}
			return AuthInfo{}, false
		},
		func(_ context.Context, in adapter.Inbound) {
			firstOnce.Do(func() {
				close(started)
				<-gate
			})
			processed.Add(1)
		},
		nil, nil)
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = svc.Stop(context.Background()) }()

	cli := connectClient(t, port, "admin-reconf", "admin", "pw-123456")
	defer cli.Disconnect(100)

	// First message blocks inside the worker.
	tok := cli.Publish("cca80/esp32-1/telemetry/temperature", 1, false, "20")
	tok.WaitTimeout(2 * time.Second)
	waitUntil(t, 3*time.Second, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	}, "worker entered handler")

	// Queue more messages behind the blocked one.
	for i := 0; i < 3; i++ {
		cli.Publish("cca80/esp32-1/telemetry/temperature", 1, false, "21")
	}
	time.Sleep(150 * time.Millisecond)

	reconfDone := make(chan error, 1)
	go func() {
		reconfDone <- svc.Reconfigure(context.Background(), Config{Bind: "127.0.0.1", Port: port, Enabled: false})
	}()
	select {
	case <-reconfDone:
		t.Fatal("Reconfigure returned before the worker finished the in-flight message")
	case <-time.After(200 * time.Millisecond):
	}
	close(gate)
	select {
	case err := <-reconfDone:
		if err != nil {
			t.Fatalf("reconfigure: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Reconfigure did not return after worker unblocked")
	}
	afterStop := processed.Load()
	if afterStop != 1 {
		t.Fatalf("processed=%d right after stop, want 1 (in-flight only)", afterStop)
	}
	time.Sleep(300 * time.Millisecond)
	if got := processed.Load(); got != afterStop {
		t.Fatalf("stale queued messages were processed after stop: %d -> %d", afterStop, got)
	}
}

// Bug h: 解析健壮性 —— 非法 JSON / null / 尾随垃圾 / 超大 payload 不得进入入站；
// binary_sensor "1"/"0" 必须是 bool；任何输入不得 panic。
func TestParseInboundRobustness(t *testing.T) {
	big := make([]byte, maxInboundPayloadBytes+100)
	for i := range big {
		big[i] = 'a'
	}
	deep := strings.Repeat("[", 400) + strings.Repeat("]", 400)
	cases := []struct {
		name      string
		topic     string
		payload   string
		wantCount int
	}{
		{"trailing garbage", "cca80/esp32-1/meta", `{"name":"x"} trailing`, 0},
		{"two objects", "cca80/esp32-1/meta", `{"name":"x"}{"name":"y"}`, 0},
		{"json null meta", "cca80/esp32-1/meta", `null`, 0},
		{"json null telemetry", "cca80/esp32-1/telemetry", `null`, 0},
		{"json array", "cca80/esp32-1/telemetry", `[1,2,3]`, 0},
		{"empty payload object", "cca80/esp32-1/telemetry", ``, 0},
		{"oversize meta payload", "cca80/esp32-1/meta", `{"name":"` + string(big) + `"}`, 0},
		{"deep nested json", "cca80/esp32-1/meta", `{"name":"x","deep":` + deep + `}`, 1},
		{"empty topic", "", `{"a":1}`, 0},
		{"empty topic segment", "cca80//telemetry", `{"a":1}`, 0},
		{"double slash segment", "cca80/esp32-1//telemetry", `{"a":1}`, 0},
		{"trailing slash telemetry", "cca80/esp32-1/telemetry/", `22`, 0},
		{"gateway namespace ignored", "cca80/gateway/telemetry", `{"a":1}`, 0},
		{"esphome binary_sensor 1", "node-1/binary_sensor/door/state", `1`, 1},
		{"esphome binary_sensor 0", "node-1/binary_sensor/door/state", `0`, 1},
		{"esphome binary_sensor ON", "node-1/binary_sensor/door/state", `ON`, 1},
		{"esphome sensor numeric", "node-1/sensor/temp/state", `23.5`, 1},
		{"esphome unknown component", "node-1/text_sensor/foo/state", `x`, 0},
		{"tasmota bad json", "tele/s31/SENSOR", `{not json`, 0},
		{"tasmota lwt", "tele/s31/LWT", `Offline`, 1},
		{"cca80 result not object", "cca80/esp32-1/result", `"ok"`, 0},
		{"cca80 unknown kind", "cca80/esp32-1/whatever", `1`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("ParseInbound panicked: %v", r)
				}
			}()
			got := ParseInbound(tc.topic, []byte(tc.payload))
			if len(got) != tc.wantCount {
				t.Fatalf("ParseInbound(%q, %d bytes) = %d inbounds, want %d: %+v", tc.topic, len(tc.payload), len(got), tc.wantCount, got)
			}
		})
	}

	// binary_sensor "1"/"0" must decode to bool.
	for _, tc := range []struct {
		payload string
		want    bool
	}{{"1", true}, {"0", false}, {"ON", true}, {"OFF", false}} {
		got := ParseInbound("node-1/binary_sensor/door/state", []byte(tc.payload))
		if len(got) != 1 {
			t.Fatalf("binary_sensor %q: %d inbounds", tc.payload, len(got))
		}
		v, ok := got[0].Value.(bool)
		if !ok || v != tc.want {
			t.Fatalf("binary_sensor %q value=%#v, want bool %v", tc.payload, got[0].Value, tc.want)
		}
	}
}

// Bug c（ACL 即时刷新）：ApplyUserChange 后在线连接的 publish/subscribe/投递立即按新 ACL。
// 该测试引用新增 API，修复前预期编译/断言失败。
func TestApplyUserChangeRefreshesLiveACL(t *testing.T) {
	port := freePort(t)
	var mu sync.Mutex
	auths := map[string]AuthInfo{
		"admin": {Username: "admin", Role: "admin"},
		"dev1":  {Username: "dev1", Role: "device", DeviceID: "esp32-1", DeviceAddress: "esp32-1"},
	}
	passed := map[string]string{"admin": "admin-pass-123", "dev1": "dev-secret-123"}
	inbounds := make(chan adapter.Inbound, 32)

	svc := New(Config{Bind: "127.0.0.1", Port: port, Enabled: true},
		func(username, password string) (AuthInfo, bool) {
			if password == "" || passed[username] != password {
				return AuthInfo{}, false
			}
			mu.Lock()
			defer mu.Unlock()
			a, ok := auths[username]
			return a, ok
		},
		func(_ context.Context, in adapter.Inbound) { inbounds <- in },
		nil, nil)
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = svc.Stop(context.Background()) }()

	dev := connectClient(t, port, "esp32-1", "dev1", "dev-secret-123")
	defer dev.Disconnect(100)
	admin := connectClient(t, port, "admin-refresh", "admin", "admin-pass-123")
	defer admin.Disconnect(100)

	// dev1 publishes own telemetry: allowed.
	tok := dev.Publish("cca80/esp32-1/telemetry/temperature", 1, false, "20")
	tok.WaitTimeout(2 * time.Second)
	if err := tok.Error(); err != nil {
		t.Fatalf("own publish: %v", err)
	}

	// Change dev1 to readonly (device_id cleared). Existing connection must
	// immediately lose publish rights (and be disconnected on violation).
	rules := model.MQTTUser{Username: "dev1", Role: "readonly", Enabled: true}
	_ = svc.ApplyUserChange(rules, "")
	waitUntil(t, 2*time.Second, func() bool {
		// Give the hook a moment to observe the updated entry, then publish.
		tok := dev.Publish("cca80/esp32-1/telemetry/temperature", 1, false, "21")
		tok.WaitTimeout(500 * time.Millisecond)
		return !dev.IsConnected()
	}, "readonly role applied to live connection")

	// Disable a second connection: ApplyUserChange with Enabled=false disconnects it.
	dev2 := connectClient(t, port, "esp32-1-b", "dev1", "dev-secret-123")
	waitUntil(t, 2*time.Second, func() bool { return len(svc.Status().Clients) == 2 }, "dev2 connected")
	n := svc.ApplyUserChange(model.MQTTUser{Username: "dev1", Role: "device", DeviceID: "esp32-1", Enabled: false}, "esp32-1")
	if n < 1 {
		t.Fatalf("ApplyUserChange(disable) disconnected=%d, want >=1", n)
	}
	waitUntil(t, 2*time.Second, func() bool { return !dev2.IsConnected() }, "disabled user connection dropped")
	dev2.Disconnect(50)
}

// 读 ACL 即时生效：移除额外 topics 后，已订阅的投递立即被拒（连接保留）。
func TestApplyUserChangeRefreshesReadACL(t *testing.T) {
	port := freePort(t)
	var mu sync.Mutex
	auths := map[string]AuthInfo{
		"admin": {Username: "admin", Role: "admin"},
		"dev1":  {Username: "dev1", Role: "device", DeviceID: "esp32-1", DeviceAddress: "esp32-1", Topics: []string{"cca80/esp32-2/#"}},
	}
	svc := New(Config{Bind: "127.0.0.1", Port: port, Enabled: true},
		func(username, password string) (AuthInfo, bool) {
			if username == "admin" && password == "admin-pass-123" {
				return AuthInfo{Username: "admin", Role: "admin"}, true
			}
			if username == "dev1" && password == "dev-secret-123" {
				mu.Lock()
				defer mu.Unlock()
				return auths["dev1"], true
			}
			return AuthInfo{}, false
		},
		func(context.Context, adapter.Inbound) {}, nil, nil)
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = svc.Stop(context.Background()) }()

	dev := connectClient(t, port, "esp32-1", "dev1", "dev-secret-123")
	defer dev.Disconnect(100)
	admin := connectClient(t, port, "admin-read", "admin", "admin-pass-123")
	defer admin.Disconnect(100)

	var got atomic.Int32
	sub := dev.Subscribe("cca80/esp32-2/telemetry", 1, func(_ mqtt.Client, _ mqtt.Message) { got.Add(1) })
	sub.WaitTimeout(2 * time.Second)
	if err := sub.Error(); err != nil {
		t.Fatalf("subscribe extra topic: %v", err)
	}
	tok := admin.Publish("cca80/esp32-2/telemetry", 1, false, `{"temperature":1}`)
	tok.WaitTimeout(2 * time.Second)
	waitUntil(t, 2*time.Second, func() bool { return got.Load() == 1 }, "delivery under extra topic")

	// Remove the extra topic: next delivery must be denied while connection stays.
	svc.ApplyUserChange(model.MQTTUser{Username: "dev1", Role: "device", DeviceID: "esp32-1", Enabled: true}, "esp32-1")
	tok = admin.Publish("cca80/esp32-2/telemetry", 1, false, `{"temperature":2}`)
	tok.WaitTimeout(2 * time.Second)
	time.Sleep(350 * time.Millisecond)
	if got.Load() != 1 {
		t.Fatalf("delivery after topic removal = %d, want 1", got.Load())
	}
	if !dev.IsConnected() {
		t.Fatal("read ACL denial must not disconnect the client")
	}
}

// ValidateTopics 单元测试（acl.go）。
func TestValidateTopics(t *testing.T) {
	type tc struct {
		name   string
		role   string
		devID  string
		addr   string
		in     []string
		wantOK bool
		want   []string
	}
	cases := []tc{
		{"device empty", "device", "esp32-1", "esp32-1", nil, true, []string{}},
		{"device own subtree", "device", "esp32-1", "esp32-1", []string{"cca80/esp32-1/telemetry/#"}, true, []string{"cca80/esp32-1/telemetry/#"}},
		{"device address subtree", "device", "mqtt-esp32-1", "esp32-1", []string{"cca80/esp32-1/state", "cca80/mqtt-esp32-1/event/#"}, true, []string{"cca80/esp32-1/state", "cca80/mqtt-esp32-1/event/#"}},
		{"device plus inside subtree", "device", "esp32-1", "esp32-1", []string{"cca80/esp32-1/+/state"}, true, []string{"cca80/esp32-1/+/state"}},
		{"device trim dedup", "device", "esp32-1", "esp32-1", []string{" cca80/esp32-1/a ", "cca80/esp32-1/a"}, true, []string{"cca80/esp32-1/a"}},
		{"reject hash", "device", "esp32-1", "esp32-1", []string{"#"}, false, nil},
		{"reject cca80 plus hash", "device", "esp32-1", "esp32-1", []string{"cca80/+/#"}, false, nil},
		{"reject other ns", "device", "esp32-1", "esp32-1", []string{"cca80/other/#"}, false, nil},
		{"reject sys", "device", "esp32-1", "esp32-1", []string{"$SYS/#"}, false, nil},
		{"reject prefix only", "device", "esp32-1", "esp32-1", []string{"cca80/esp32-1"}, false, nil},
		{"reject prefix boundary", "device", "esp32-1", "esp32-1", []string{"cca80/esp32-10/#"}, false, nil},
		{"reject empty entry", "device", "esp32-1", "esp32-1", []string{""}, false, nil},
		{"reject blank entry", "device", "esp32-1", "esp32-1", []string{"  "}, false, nil},
		{"reject invalid filter +mid", "device", "esp32-1", "esp32-1", []string{"cca80/esp32-1/te+lemetry"}, false, nil},
		{"reject hash mid", "device", "esp32-1", "esp32-1", []string{"cca80/esp32-1/#/x"}, false, nil},
		{"reject admin topics", "admin", "", "", []string{"cca80/esp32-1/#"}, false, nil},
		{"admin empty ok", "admin", "", "", []string{}, true, []string{}},
		{"readonly topics rejected", "readonly", "", "", []string{"cca80/a/#"}, false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ValidateTopics(c.role, c.devID, c.addr, c.in)
			if c.wantOK {
				if err != nil {
					t.Fatalf("unexpected err: %v", err)
				}
				if len(got) != len(c.want) {
					t.Fatalf("got %v want %v", got, c.want)
				}
				for i := range c.want {
					if got[i] != c.want[i] {
						t.Fatalf("got %v want %v", got, c.want)
					}
				}
			} else if !errors.Is(err, ErrInvalidTopics) {
				t.Fatalf("err=%v got=%v, want ErrInvalidTopics", err, got)
			}
		})
	}
}

// FuzzParseInbound 保证任意 topic/payload 都不 panic（普通 go test 只跑种子语料）。
func FuzzParseInbound(f *testing.F) {
	seeds := []struct{ topic, payload string }{
		{"cca80/esp32-1/telemetry", `{"temperature":23.4,"humidity":{"value":50,"unit":"%"}}`},
		{"cca80/esp32-1/telemetry/temp", `23.4`},
		{"cca80/esp32-1/meta", `{"name":"x","capabilities":[{"key":"power","kind":"switch"}]}`},
		{"cca80/esp32-1/event/button", `{"name":"button","data":{"n":1}}`},
		{"cca80/esp32-1/result", `{"command":"set","ok":true}`},
		{"cca80/esp32-1/availability", `online`},
		{"tele/s31/SENSOR", `{"ENERGY":{"Power":12,"Voltage":230},"AM2301":{"Temperature":21.5}}`},
		{"tele/s31/LWT", `Online`},
		{"stat/s31/RESULT", `{"POWER":"ON"}`},
		{"node-1/sensor/temp/state", `23.5`},
		{"node-1/binary_sensor/door/state", `1`},
		{"node-1/switch/relay/availability", `offline`},
		{"node-1/status", `online`},
		{"", ``},
		{"cca80//telemetry", `null`},
		{"a/b/c/d/e", `{`},
	}
	for _, s := range seeds {
		f.Add(s.topic, []byte(s.payload))
	}
	f.Fuzz(func(t *testing.T, topic string, payload []byte) {
		_ = ParseInbound(topic, payload)
		_, _ = buildCommand(&model.Device{Address: "esp32-1"}, adapter.Command{Name: "set", Params: map[string]any{"value": string(payload)}})
	})
}

// 走读额外发现：mochi 在 OnConnectAuthenticate 之前调用 OnConnect，
// 修复前 connected 事件对新连接永不触发；修复后在鉴权成功时发出。
func TestClientLifecycleEvents(t *testing.T) {
	port := freePort(t)
	h := newHarness(t, port)
	c := connectClient(t, port, "admin-life", "admin", "admin-pass-123")

	hasEvent := func() (connected, disconnected bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, ev := range h.events {
			if ev.Type != bus.EvMqttClient {
				continue
			}
			if ev.Data["client_id"] != "admin-life" {
				continue
			}
			switch ev.Data["action"] {
			case "connected":
				connected = true
			case "disconnected":
				disconnected = true
			}
		}
		return
	}
	waitUntil(t, 2*time.Second, func() bool { c1, _ := hasEvent(); return c1 }, "connected event")
	c.Disconnect(150)
	waitUntil(t, 2*time.Second, func() bool { _, d := hasEvent(); return d }, "disconnected event")
}
