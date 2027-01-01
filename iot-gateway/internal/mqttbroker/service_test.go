package mqttbroker

import (
	"context"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/model"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// freePort returns a free TCP port on loopback for test listeners.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

type testHarness struct {
	svc      *Service
	inbounds []adapter.Inbound
	events   []bus.Event
	mu       sync.Mutex
}

func newHarness(t *testing.T, port int) *testHarness {
	h := &testHarness{}

	auth := func(username, password string) (AuthInfo, bool) {
		switch username {
		case "admin":
			if password == "admin-pass-123" {
				return AuthInfo{Username: "admin", Role: "admin"}, true
			}
		case "dev1":
			if password == "dev-secret-123" {
				return AuthInfo{Username: "dev1", Role: "device", DeviceID: "esp32-1", DeviceAddress: "esp32-1"}, true
			}
		case "ro":
			if password == "ro-pass-123" {
				return AuthInfo{Username: "ro", Role: "readonly"}, true
			}
		}
		return AuthInfo{}, false
	}

	h.svc = New(
		Config{Bind: "127.0.0.1", Port: port, Enabled: true},
		auth,
		func(_ context.Context, in adapter.Inbound) {
			h.mu.Lock()
			h.inbounds = append(h.inbounds, in)
			h.mu.Unlock()
		},
		func(ev bus.Event) {
			h.mu.Lock()
			h.events = append(h.events, ev)
			h.mu.Unlock()
		},
		nil,
	)
	if err := h.svc.Start(context.Background()); err != nil {
		t.Fatalf("broker start: %v", err)
	}
	t.Cleanup(func() { _ = h.svc.Stop(context.Background()) })
	return h
}

func (h *testHarness) waitInbound(t *testing.T, wantKind, wantKey string, timeout time.Duration) *adapter.Inbound {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		for i := range h.inbounds {
			in := &h.inbounds[i]
			if in.Kind == wantKind && (wantKey == "" || in.Key == wantKey) {
				h.mu.Unlock()
				return in
			}
		}
		h.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for inbound %s/%s", wantKind, wantKey)
	return nil
}

func (h *testHarness) countInbound() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.inbounds)
}

func connectClient(t *testing.T, port int, clientID, user, pass string) mqtt.Client {
	opts := mqtt.NewClientOptions().
		AddBroker("tcp://127.0.0.1:" + itoa(port)).
		SetClientID(clientID).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectRetry(false).
		SetConnectTimeout(2 * time.Second)
	if user != "" {
		opts.SetUsername(user).SetPassword(pass)
	}
	c := mqtt.NewClient(opts)
	token := c.Connect()
	token.WaitTimeout(3 * time.Second)
	if err := token.Error(); err != nil {
		t.Fatalf("connect %s (%s): %v", clientID, user, err)
	}
	return c
}

func itoa(v int) string {
	return strconv.Itoa(v)
}

// subackResult returns the granted QOS / denial code for a subscription.
func subackResult(t *testing.T, c mqtt.Client, topic string) byte {
	t.Helper()
	token := c.Subscribe(topic, 1, nil)
	token.WaitTimeout(2 * time.Second)
	if err := token.Error(); err != nil {
		t.Fatalf("subscribe %q: %v", topic, err)
	}
	st, ok := token.(*mqtt.SubscribeToken)
	if !ok {
		t.Fatalf("unexpected token type %T", token)
	}
	return st.Result()[topic]
}

func TestAnonymousRejected(t *testing.T) {
	port := freePort(t)
	_ = newHarness(t, port)

	opts := mqtt.NewClientOptions().
		AddBroker("tcp://127.0.0.1:" + itoa(port)).
		SetClientID("anon-1").
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectRetry(false)
	c := mqtt.NewClient(opts)
	token := c.Connect()
	token.WaitTimeout(3 * time.Second)
	if token.Error() == nil {
		ct, ok := token.(*mqtt.ConnectToken)
		if !ok || ct.ReturnCode() != 5 {
			t.Fatalf("anonymous must be rejected, returnCode=%d", ct.ReturnCode())
		}
	}
}

func TestBadPasswordRejected(t *testing.T) {
	port := freePort(t)
	_ = newHarness(t, port)

	opts := mqtt.NewClientOptions().
		AddBroker("tcp://127.0.0.1:" + itoa(port)).
		SetClientID("dev1-bad").
		SetUsername("dev1").
		SetPassword("wrong-password").
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectRetry(false)
	c := mqtt.NewClient(opts)
	token := c.Connect()
	token.WaitTimeout(3 * time.Second)
	if token.Error() == nil {
		ct, _ := token.(*mqtt.ConnectToken)
		t.Fatalf("bad password must be rejected, returnCode=%d", ct.ReturnCode())
	}
}

func TestAdminTelemetryReachesHandler(t *testing.T) {
	port := freePort(t)
	h := newHarness(t, port)

	admin := connectClient(t, port, "admin-cli", "admin", "admin-pass-123")
	defer admin.Disconnect(250)

	token := admin.Publish("cca80/esp32-1/telemetry", 1, false, `{"temperature":23.1,"humidity":51}`)
	token.WaitTimeout(2 * time.Second)
	if err := token.Error(); err != nil {
		t.Fatalf("publish: %v", err)
	}

	in := h.waitInbound(t, adapter.KindTelemetry, "temperature", 3*time.Second)
	if in.Value.(float64) != 23.1 || in.Style != StyleCCA80 || in.Address != "esp32-1" {
		t.Errorf("inbound = %+v", in)
	}
	h.waitInbound(t, adapter.KindTelemetry, "humidity", 2*time.Second)
}

func TestDeviceACLOwnNamespace(t *testing.T) {
	port := freePort(t)
	h := newHarness(t, port)

	dev := connectClient(t, port, "esp32-1", "dev1", "dev-secret-123")
	defer dev.Disconnect(250)

	// Own command topic subscription granted.
	if code := subackResult(t, dev, "cca80/esp32-1/set"); code > 2 {
		t.Errorf("own set topic suback code=%d, want <=2", code)
	}
	// Own telemetry publish accepted and ingested.
	token := dev.Publish("cca80/esp32-1/telemetry", 1, false, `{"battery":87}`)
	token.WaitTimeout(2 * time.Second)
	if err := token.Error(); err != nil {
		t.Fatalf("own publish: %v", err)
	}
	h.waitInbound(t, adapter.KindTelemetry, "battery", 3*time.Second)

	// Other namespace subscription rejected (concrete + wildcard bypass).
	if code := subackResult(t, dev, "cca80/esp32-2/#"); code != 0x80 {
		t.Errorf("other namespace suback code=%d, want 0x80", code)
	}
	if code := subackResult(t, dev, "cca80/+/telemetry"); code != 0x80 {
		t.Errorf("wildcard + suback code=%d, want 0x80", code)
	}
	if code := subackResult(t, dev, "cca80/#"); code != 0x80 {
		t.Errorf("wildcard # suback code=%d, want 0x80", code)
	}

	// Publish to another namespace must be refused (connection dropped).
	token = dev.Publish("cca80/esp32-2/telemetry", 1, false, `{"temperature":1}`)
	token.WaitTimeout(2 * time.Second)
	_ = token.Error()
	time.Sleep(100 * time.Millisecond)
	if dev.IsConnected() {
		t.Error("device publishing to another namespace must be disconnected")
	}
}

func TestReadOnlyACL(t *testing.T) {
	port := freePort(t)
	_ = newHarness(t, port)

	ro := connectClient(t, port, "ro-1", "ro", "ro-pass-123")
	defer ro.Disconnect(250)

	if code := subackResult(t, ro, "cca80/#"); code > 2 {
		t.Errorf("readonly cca80/# suback code=%d, want <=2", code)
	}

	// Publishing telemetry is refused.
	token := ro.Publish("cca80/esp32-1/telemetry", 1, false, `{"temperature":1}`)
	token.WaitTimeout(2 * time.Second)
	_ = token.Error()
	time.Sleep(100 * time.Millisecond)
	if ro.IsConnected() {
		t.Error("readonly publishing telemetry must be disconnected")
	}

	// A fresh readonly client may publish ping.
	ro2 := connectClient(t, port, "ro-2", "ro", "ro-pass-123")
	defer ro2.Disconnect(250)
	token = ro2.Publish("cca80/ping", 0, false, "hello")
	token.WaitTimeout(2 * time.Second)
	if err := token.Error(); err != nil {
		t.Errorf("ping publish: %v", err)
	}
}

func TestCommandPublishToDeviceTopic(t *testing.T) {
	port := freePort(t)
	h := newHarness(t, port)

	dev := connectClient(t, port, "esp32-1", "dev1", "dev-secret-123")
	defer dev.Disconnect(250)

	type msg struct {
		topic   string
		payload string
	}
	var mu sync.Mutex
	var msgs []msg
	token := dev.Subscribe("cca80/esp32-1/set", 1, func(_ mqtt.Client, m mqtt.Message) {
		mu.Lock()
		msgs = append(msgs, msg{topic: m.Topic(), payload: string(m.Payload())})
		mu.Unlock()
	})
	token.WaitTimeout(2 * time.Second)
	if err := token.Error(); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	devModel := &model.Device{ID: "mqtt-esp32-1", Address: "esp32-1", Style: StyleCCA80}
	if err := h.svc.Command(context.Background(), devModel, adapter.Command{
		Name:   "set",
		Params: map[string]any{"power": "ON"},
	}); err != nil {
		t.Fatalf("command: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		if len(msgs) > 0 {
			mu.Unlock()
			break
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(msgs) == 0 {
		t.Fatal("device did not receive command message")
	}
	if msgs[0].topic != "cca80/esp32-1/set" {
		t.Errorf("topic = %q", msgs[0].topic)
	}
	want := `{"command":"set","params":{"power":"ON"}}`
	if msgs[0].payload != want {
		t.Errorf("payload = %q, want %q", msgs[0].payload, want)
	}
}

func TestReconfigureDisableAndEnable(t *testing.T) {
	port1 := freePort(t)
	h := newHarness(t, port1)

	if st := h.svc.Status(); !st.Running || st.Port != port1 {
		t.Errorf("initial status = %+v", st)
	}

	if err := h.svc.Reconfigure(context.Background(), Config{Bind: "127.0.0.1", Port: port1, Enabled: false}); err != nil {
		t.Fatalf("reconfigure disable: %v", err)
	}
	if st := h.svc.Status(); st.Running {
		t.Error("disabled broker must not be running")
	}

	port2 := freePort(t)
	if err := h.svc.Reconfigure(context.Background(), Config{Bind: "127.0.0.1", Port: port2, Enabled: true}); err != nil {
		t.Fatalf("reconfigure enable: %v", err)
	}
	st := h.svc.Status()
	if !st.Running || st.Port != port2 {
		t.Errorf("reconfigured status = %+v", st)
	}

	// A client can connect on the new port.
	c := connectClient(t, port2, "admin-2", "admin", "admin-pass-123")
	defer c.Disconnect(250)
}

func TestBrokerNotRunningCommandUnavailable(t *testing.T) {
	h := New(Config{Enabled: false}, nil, nil, nil, nil)
	if err := h.Start(context.Background()); err != nil {
		t.Fatalf("start disabled: %v", err)
	}
	err := h.Command(context.Background(), &model.Device{Address: "x"}, adapter.Command{Name: "set"})
	if _, ok := err.(*adapter.ErrUnavailable); !ok {
		t.Errorf("expected ErrUnavailable, got %v", err)
	}
}
