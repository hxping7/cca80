package registry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/model"
	"firerouter-iot/internal/store"
)

type fakeAdapter struct {
	name   string
	mu     sync.Mutex
	cmds   []adapter.Command
	lastID string
	cmdErr error
}

func (f *fakeAdapter) Name() string                    { return f.name }
func (f *fakeAdapter) Start(ctx context.Context) error { return nil }
func (f *fakeAdapter) Stop(ctx context.Context) error  { return nil }
func (f *fakeAdapter) Discover(ctx context.Context) ([]adapter.DeviceCandidate, error) {
	return nil, nil
}
func (f *fakeAdapter) Command(ctx context.Context, dev *model.Device, cmd adapter.Command) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	f.lastID = dev.ID
	return f.cmdErr
}

type env struct {
	st   *store.Store
	b    *bus.Bus
	reg  *Registry
	ad   *fakeAdapter
	sub  *bus.Subscription
	stMu sync.Mutex
	cur  model.Settings
}

func newEnv(t *testing.T, mutate func(*model.Settings)) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "iot.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	e := &env{st: st, b: bus.New(), cur: model.DefaultSettings()}
	if mutate != nil {
		mutate(&e.cur)
	}
	e.reg = New(st, e.b, func() model.Settings { e.stMu.Lock(); defer e.stMu.Unlock(); return e.cur }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.ad = &fakeAdapter{name: "mqtt"}
	e.reg.RegisterAdapter(e.ad)
	e.sub = e.b.Subscribe(256)
	t.Cleanup(func() { e.sub.Close() })
	return e
}

func (e *env) drain() []bus.Event {
	var out []bus.Event
	for {
		select {
		case ev := <-e.sub.C:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func boolPtr(b bool) *bool { return &b }

func TestIngestAutoRegisterAndState(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()

	// unknown, auto_register on
	e.reg.Ingest(ctx, adapter.Inbound{
		Protocol: "mqtt", Address: "esp32-1", Style: "cca80", Kind: adapter.KindTelemetry,
		Key: "temperature", Value: 23.4, Unit: "°C", AutoRegister: true,
	})
	d, ok := e.reg.Get("mqtt-esp32-1")
	if !ok {
		t.Fatalf("device not auto-registered; devices=%v", e.reg.List())
	}
	if d.Name != "esp32-1" || d.Protocol != "mqtt" || d.Address != "esp32-1" || d.Style != "cca80" || d.Source != "auto" || !d.Online {
		t.Fatalf("auto device fields wrong: %+v", d)
	}
	if len(d.Capabilities) != 1 || d.Capabilities[0].Key != "temperature" || d.Capabilities[0].Unit != "°C" {
		t.Fatalf("capabilities wrong: %+v", d.Capabilities)
	}
	if st, ok := d.State["temperature"]; !ok || st.Value != 23.4 || st.Unit != "°C" || st.TS == 0 {
		t.Fatalf("state wrong: %+v", d.State)
	}

	events := e.drain()
	var sawCreated, sawTelemetry, sawState, sawOnline bool
	for _, ev := range events {
		switch ev.Type {
		case bus.EvDeviceChanged:
			if ev.Data["action"] == "created" {
				sawCreated = true
			}
		case bus.EvTelemetry:
			if ev.Key == "temperature" && ev.Value == 23.4 {
				sawTelemetry = true
			}
			if ev.Data["unit"] != "°C" {
				t.Fatalf("telemetry unit missing: %+v", ev)
			}
		case bus.EvDeviceState:
			if _, ok := ev.Data["state"]; ok {
				sawState = true
			}
		case bus.EvDeviceAvailability:
			if ev.Value == true {
				sawOnline = true
			}
		}
	}
	if !sawCreated || !sawTelemetry || !sawState || !sawOnline {
		t.Fatalf("missing events: created=%v telemetry=%v state=%v online=%v", sawCreated, sawTelemetry, sawState, sawOnline)
	}

	// second telemetry adds battery/rssi; no duplicate device
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "esp32-1", Kind: adapter.KindTelemetry, Key: "battery", Value: 87, Unit: "%", AutoRegister: true})
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "esp32-1", Kind: adapter.KindTelemetry, Key: "rssi", Value: -61.0, AutoRegister: true})
	if n := len(e.reg.List()); n != 1 {
		t.Fatalf("expected 1 device, got %d", n)
	}
	d, _ = e.reg.Get("mqtt-esp32-1")
	if d.Battery == nil || *d.Battery != 87 || d.RSSI == nil || *d.RSSI != -61 {
		t.Fatalf("battery/rssi not tracked: %+v", d)
	}
	if len(d.Capabilities) != 3 {
		t.Fatalf("capabilities not extended: %+v", d.Capabilities)
	}

	// meta updates name/model/caps; availability offline
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "esp32-1", Kind: adapter.KindMeta, AutoRegister: true, Data: map[string]any{
		"name": "客厅温湿度", "model": "ESP32-DevKit", "vendor": "自研", "firmware": "1.2.0", "room": "客厅",
		"capabilities": []any{map[string]any{"key": "temperature", "kind": "sensor", "unit": "°C"}, map[string]any{"key": "power", "kind": "enum", "writable": true, "command": "set", "options": []any{"ON", "OFF"}}},
	}})
	d, _ = e.reg.Get("mqtt-esp32-1")
	if d.Name != "客厅温湿度" || d.Model != "ESP32-DevKit" || d.Room != "客厅" || len(d.Capabilities) != 2 {
		t.Fatalf("meta not applied: %+v", d)
	}
	e.drain()

	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "esp32-1", Kind: adapter.KindAvailability, Online: boolPtr(false)})
	d, _ = e.reg.Get("mqtt-esp32-1")
	if d.Online {
		t.Fatal("device should be offline")
	}
	found := false
	for _, ev := range e.drain() {
		if ev.Type == bus.EvDeviceAvailability && ev.Value == false {
			found = true
		}
	}
	if !found {
		t.Fatal("offline event not published")
	}

	// state kind merges multiple keys
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "esp32-1", Kind: adapter.KindState, AutoRegister: true, Data: map[string]any{"power": "ON", "brightness": 128.0}})
	d, _ = e.reg.Get("mqtt-esp32-1")
	if d.State["power"].Value != "ON" || d.State["brightness"].Value != 128.0 || !d.Online {
		t.Fatalf("state merge failed: %+v", d.State)
	}
	e.drain()
}

func TestIngestAutoRegisterDisabled(t *testing.T) {
	e := newEnv(t, func(s *model.Settings) { s.AutoRegister = false })
	ctx := context.Background()
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "unknown", Kind: adapter.KindTelemetry, Key: "temperature", Value: 1.0, AutoRegister: true})
	if len(e.reg.List()) != 0 {
		t.Fatal("auto_register=false should drop unknown devices")
	}
	_, dropped, _ := e.reg.Stats()
	if dropped != 1 {
		t.Fatalf("unknown dropped=%d", dropped)
	}
	// explicit manual device still works
	_, err := e.reg.Create(&model.Device{ID: "manual-1", Name: "手动", Protocol: "mqtt", Address: "manual-1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "manual-1", Kind: adapter.KindTelemetry, Key: "temperature", Value: 2.0})
	d, _ := e.reg.Get("manual-1")
	if d.State["temperature"].Value != 2.0 {
		t.Fatal("manual device did not ingest")
	}
}

func TestIngestEventAndCommandResult(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "dev-e", Kind: adapter.KindTelemetry, Key: "temperature", Value: 1.0, AutoRegister: true})
	e.drain()
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "dev-e", Kind: adapter.KindEvent, Name: "button", Data: map[string]any{"value": "single"}})
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "dev-e", Kind: adapter.KindCommandResult, Data: map[string]any{"command": "set", "ok": true}})

	evs, err := e.st.ListEvents("mqtt-dev-e", 10)
	if err != nil || len(evs) != 2 {
		t.Fatalf("events: %+v err=%v", evs, err)
	}
	if evs[0].Type != "command_result" || evs[1].Type != "event" || evs[1].Name != "button" {
		t.Fatalf("event rows wrong: %+v", evs)
	}
	var sawButton bool
	for _, ev := range e.drain() {
		if ev.Type == bus.EvDeviceEvent && ev.Data["name"] == "button" {
			sawButton = true
		}
	}
	if !sawButton {
		t.Fatal("event bus message missing")
	}
}

func TestTelemetryFlushAndPersistence(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "dev-p", Kind: adapter.KindTelemetry, Key: "temperature", Value: 25.5, Unit: "°C", AutoRegister: true})
	e.reg.FlushTelemetry()
	pts, err := e.st.QueryTelemetry("mqtt-dev-p", "temperature", 0, 0, 10)
	if err != nil || len(pts) != 1 || pts[0].Value != 25.5 {
		t.Fatalf("telemetry not flushed: %+v err=%v", pts, err)
	}
	e.reg.flushDirty()

	// reload into a fresh registry (simulates service restart)
	reg2 := New(e.st, bus.New(), func() model.Settings { return model.DefaultSettings() }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := reg2.Load(); err != nil {
		t.Fatal(err)
	}
	d, ok := reg2.Get("mqtt-dev-p")
	if !ok || d.State["temperature"].Value != 25.5 || !d.Online {
		t.Fatalf("device state not persisted: %+v ok=%v", d, ok)
	}
}

func TestOnlineWatchdog(t *testing.T) {
	e := newEnv(t, func(s *model.Settings) { s.OnlineTimeoutSec = 1 })
	ctx := context.Background()
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "wd", Kind: adapter.KindTelemetry, Key: "temperature", Value: 1.0, AutoRegister: true})
	e.drain()

	// make LastSeen old enough
	e.reg.mu.Lock()
	d := e.reg.devices["mqtt-wd"]
	d.LastSeen = time.Now().UnixMilli() - 5000
	e.reg.mu.Unlock()

	e.reg.checkOnlineTimeouts()
	d2, _ := e.reg.Get("mqtt-wd")
	if d2.Online {
		t.Fatal("watchdog should mark device offline")
	}
	found := false
	for _, ev := range e.drain() {
		if ev.Type == bus.EvDeviceAvailability && ev.Value == false && ev.Data["reason"] == "timeout" {
			found = true
		}
	}
	if !found {
		t.Fatal("watchdog offline event missing")
	}
}

func TestCRUDAndValidation(t *testing.T) {
	e := newEnv(t, nil)
	if _, err := e.reg.Create(&model.Device{Name: "x", Protocol: "zigbee", Address: "a"}); err == nil {
		t.Fatal("unsupported protocol accepted")
	}
	if _, err := e.reg.Create(&model.Device{Name: "x", Protocol: "mqtt", Address: "bad address!"}); err == nil {
		t.Fatal("invalid mqtt address accepted")
	}
	if _, err := e.reg.Create(&model.Device{Name: "x", Protocol: "ble", Address: "not-a-mac"}); err == nil {
		t.Fatal("invalid ble address accepted")
	}
	d, err := e.reg.Create(&model.Device{Name: "客厅温湿度", Room: "客厅", Protocol: "mqtt", Address: "esp32-1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != "mqtt-esp32-1" || d.Style != "cca80" || d.Source != "manual" || d.CreatedAt == 0 {
		t.Fatalf("created defaults wrong: %+v", d)
	}
	e.drain()
	if _, err := e.reg.Create(&model.Device{Name: "dup", Protocol: "mqtt", Address: "esp32-1"}); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate address: %v", err)
	}
	if _, err := e.reg.Create(&model.Device{ID: "mqtt-esp32-1", Name: "dup id", Protocol: "mqtt", Address: "esp32-2"}); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate id: %v", err)
	}

	// BLE create
	bd, err := e.reg.Create(&model.Device{Name: "BLE 温湿度", Protocol: "ble", Address: "aa:bb:cc:dd:ee:01", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if bd.ID != "ble-aabbccddee01" || bd.Address != "AA:BB:CC:DD:EE:01" {
		t.Fatalf("ble device wrong: %+v", bd)
	}
	// BLE ingest matches by MAC case-insensitively
	e.reg.Ingest(context.Background(), adapter.Inbound{Protocol: "ble", Address: "AA:BB:CC:DD:EE:01", Kind: adapter.KindTelemetry, Key: "battery", Value: 90.0, Unit: "%"})
	bd, _ = e.reg.Get(bd.ID)
	if !bd.Online || bd.Battery == nil || *bd.Battery != 90 {
		t.Fatalf("ble ingest failed: %+v", bd)
	}

	// Update
	upd := *d
	upd.Name = "新名字"
	upd.Room = "卧室"
	upd.Enabled = false
	upd.Config = map[string]any{"online_timeout_sec": 30}
	upd.State = map[string]model.PropState{} // must be ignored
	upd.Online = true                        // must be ignored
	out, err := e.reg.Update(d.ID, &upd)
	if err != nil {
		t.Fatal(err)
	}
	if out.Name != "新名字" || out.Room != "卧室" || out.Enabled || out.Online {
		t.Fatalf("update wrong: %+v", out)
	}
	if out.Config["online_timeout_sec"].(float64) != 30 {
		t.Fatalf("config not updated: %+v", out.Config)
	}
	// duplicate address conflict
	if _, err := e.reg.Update(bd.ID, &model.Device{Name: "冲突", Protocol: "ble", Address: "aa:bb:cc:dd:ee:01"}); err != nil {
		t.Fatalf("self update should succeed: %v", err)
	}
	// delete
	if err := e.reg.Delete(d.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.reg.Delete(d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if _, ok := e.reg.Get(d.ID); ok {
		t.Fatal("device still present")
	}
}

func TestExecuteCommand(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	e.reg.Ingest(ctx, adapter.Inbound{Protocol: "mqtt", Address: "dev-c", Kind: adapter.KindTelemetry, Key: "temperature", Value: 1.0, AutoRegister: true})
	e.drain()

	res, err := e.reg.ExecuteCommand(ctx, "mqtt-dev-c", "set", map[string]any{"power": "ON"}, "api:admin")
	if err != nil || !res.OK || res.Message != "published" {
		t.Fatalf("command failed: %+v err=%v", res, err)
	}
	e.ad.mu.Lock()
	if len(e.ad.cmds) != 1 || e.ad.cmds[0].Name != "set" || e.ad.cmds[0].Params["power"] != "ON" || e.ad.lastID != "mqtt-dev-c" {
		t.Fatalf("adapter did not receive command: %+v", e.ad.cmds)
	}
	e.ad.mu.Unlock()

	// command recorded as device event
	evs, _ := e.st.ListEvents("mqtt-dev-c", 10)
	if len(evs) == 0 || evs[0].Type != "command" || evs[0].Name != "set" {
		t.Fatalf("command event missing: %+v", evs)
	}

	if _, err := e.reg.ExecuteCommand(ctx, "nope", "set", nil, "test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := e.reg.ExecuteCommand(ctx, "mqtt-dev-c", "", nil, "test"); !errors.Is(err, ErrUnsupportedCommand) {
		t.Fatalf("expected ErrUnsupportedCommand, got %v", err)
	}
	// disable device -> ErrDeviceDisabled
	cur, _ := e.reg.Get("mqtt-dev-c")
	cur.Enabled = false
	if _, err := e.reg.Update("mqtt-dev-c", cur); err != nil {
		t.Fatal(err)
	}
	if _, err := e.reg.ExecuteCommand(ctx, "mqtt-dev-c", "set", nil, "test"); !errors.Is(err, ErrDeviceDisabled) {
		t.Fatalf("expected ErrDeviceDisabled, got %v", err)
	}
	// unsupported protocol
	_, _ = e.reg.Create(&model.Device{ID: "ble-x", Name: "b", Protocol: "ble", Address: "AA:BB:CC:DD:EE:99", Enabled: true})
	res, err = e.reg.ExecuteCommand(ctx, "ble-x", "read", nil, "test")
	if !errors.Is(err, ErrUnsupportedProtocol) || (res != nil && res.OK) {
		t.Fatalf("expected ErrUnsupportedProtocol, got res=%+v err=%v", res, err)
	}
	// adapter error surfaces
	e.ad.cmdErr = errors.New("boom")
	cur.Enabled = true
	_, _ = e.reg.Update("mqtt-dev-c", cur)
	res, err = e.reg.ExecuteCommand(ctx, "mqtt-dev-c", "set", nil, "test")
	if err == nil || res.OK {
		t.Fatalf("adapter error not surfaced: %+v %v", res, err)
	}
}

func TestHelpers(t *testing.T) {
	if got := slug("ESP 32/1!"); got != "esp-32-1" {
		t.Fatalf("slug=%q", got)
	}
	if got := normalizeMAC("aa-bb-cc-dd-ee-ff"); got != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("normalizeMAC=%q", got)
	}
	if v := normalizeValue(int64(5)); v != float64(5) {
		t.Fatalf("normalizeValue int64=%#v", v)
	}
	if v := normalizeValue("x"); v != "x" {
		t.Fatalf("normalizeValue string=%#v", v)
	}
	if f, ok := toFloat("12.5"); !ok || f != 12.5 {
		t.Fatal("toFloat string")
	}
	if _, ok := toFloat("abc"); ok {
		t.Fatal("toFloat abc should fail")
	}
	if err := ValidateAddress("mqtt", "a.b_c-1"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAddress("ble", "AA:BB:CC:DD:EE:FF"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAddress("ble", "AA:BB:CC:DD:EE"); err == nil {
		t.Fatal("short mac accepted")
	}
	if err := ValidateAddress("zigbee", "x"); err == nil {
		t.Fatal("unknown protocol accepted")
	}
}
