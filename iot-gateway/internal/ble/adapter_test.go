package ble

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/model"
)

func testConfig() Config {
	return Config{
		Enabled:            true,
		Fake:               true,
		HCI:                "hci0",
		ScanDurationSec:    8,
		ScanIntervalSec:    60,
		OnlineTimeoutSec:   90,
		RecoverCooldownSec: 30,
	}
}

func testAdapter(in *[]adapter.Inbound) *Adapter {
	h := func(_ context.Context, inb adapter.Inbound) {
		*in = append(*in, inb)
	}
	return New(testConfig(), h, slog.Default())
}

func TestStatusFakeAvailable(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer a.Stop(context.Background())

	st := a.Status()
	if !st.Available || st.State != StateFake || st.Backend != "fake" {
		t.Fatalf("status=%+v", st)
	}
	if st.Controller.HCI != "hci0" {
		t.Fatalf("hci=%s", st.Controller.HCI)
	}
}

func TestStatusUnavailableClassification(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	fb := a.backend.(*fakeBackend)
	fb.setUnavailable(ReasonHciDown, "controller down")
	a.probe()

	st := a.Status()
	if st.Available {
		t.Fatal("should be unavailable")
	}
	if st.ReasonCode != ReasonHciDown {
		t.Fatalf("reason=%s", st.ReasonCode)
	}
	if st.State != StateUnavailable {
		t.Fatalf("state=%s", st.State)
	}
}

func TestScanAggregationAndSort(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	if err := a.StartScan(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	_ = a.StopScan()

	results := a.ScanResults()
	if len(results) != 2 {
		t.Fatalf("results=%d", len(results))
	}
	// RSSI descending: -58 before -72.
	if results[0].RSSI < results[1].RSSI {
		t.Fatalf("not sorted: %+v", results)
	}
	if results[0].Address != "AA:BB:CC:00:00:01" {
		t.Fatalf("first=%s", results[0].Address)
	}

	// At least one online availability inbound.
	var online bool
	for _, m := range in {
		if m.Kind == adapter.KindAvailability && m.Online != nil && *m.Online {
			online = true
		}
	}
	if !online {
		t.Fatal("expected online availability inbound")
	}
}

func TestOnlineTimeoutReportsOffline(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	_ = a.StartScan(200 * time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	_ = a.StopScan()

	// Age every cached device beyond the online timeout.
	a.mu.Lock()
	for k := range a.results {
		r := a.results[k]
		r.LastSeen = time.Now().Add(-120 * time.Second).UnixMilli()
		a.results[k] = r
	}
	a.mu.Unlock()

	a.checkOnlineTimeout()

	var offline bool
	for _, m := range in {
		if m.Kind == adapter.KindAvailability && m.Online != nil && !*m.Online {
			offline = true
		}
	}
	if !offline {
		t.Fatal("expected offline availability inbound after timeout")
	}
}

func TestCommandReadReportsTelemetry(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	dev := &model.Device{Address: "AA:BB:CC:00:00:01"}
	if err := a.Command(context.Background(), dev, adapter.Command{Name: "read"}); err != nil {
		t.Fatal(err)
	}

	var hasTemp, hasBattery bool
	for _, m := range in {
		if m.Kind == adapter.KindTelemetry && m.Key == "temperature" {
			hasTemp = true
		}
		if m.Kind == adapter.KindTelemetry && m.Key == "battery" {
			hasBattery = true
		}
	}
	if !hasTemp || !hasBattery {
		t.Fatalf("missing telemetry: temp=%v battery=%v", hasTemp, hasBattery)
	}

	g, err := a.ReadGATT(context.Background(), "AA:BB:CC:00:00:01")
	if err != nil {
		t.Fatal(err)
	}
	if g.Readings["temperature"] != 23.4 {
		t.Fatalf("readings=%v", g.Readings)
	}
}

func TestCommandInvalidAndUnsupported(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	dev := &model.Device{Address: "AA:BB:CC:00:00:01"}

	if err := a.Command(context.Background(), dev, adapter.Command{Name: "explode"}); !errors.Is(err, ErrUnsupportedCommand) {
		t.Fatalf("err=%v", err)
	}
	if err := a.Command(context.Background(), dev, adapter.Command{Name: "set", Params: nil}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("err=%v", err)
	}
	if err := a.Command(context.Background(), dev, adapter.Command{Name: "set", Params: map[string]any{"characteristic": "2a19"}}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("err=%v", err)
	}
	if err := a.Command(context.Background(), dev, adapter.Command{
		Name:   "write",
		Params: map[string]any{"characteristic": "2a19", "value": "5a"},
	}); err != nil {
		t.Fatalf("valid write should succeed on fake: %v", err)
	}
}

func TestUnavailableErrors(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	fb := a.backend.(*fakeBackend)
	fb.setUnavailable(ReasonNoController, "no adapter")
	a.probe()
	defer a.Stop(context.Background())

	if _, err := a.Discover(context.Background()); err == nil {
		t.Fatal("expected unavailable error")
	} else if _, ok := adapter.IsUnavailable(err); !ok {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}

	if err := a.StartScan(100 * time.Millisecond); err == nil {
		t.Fatal("expected unavailable on scan")
	} else if _, ok := adapter.IsUnavailable(err); !ok {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}

	if _, err := a.ReadGATT(context.Background(), "AA:BB:CC:00:00:01"); err == nil {
		t.Fatal("expected unavailable on read")
	}

	dev := &model.Device{Address: "AA:BB:CC:00:00:01"}
	if err := a.Command(context.Background(), dev, adapter.Command{Name: "read"}); err == nil {
		t.Fatal("expected unavailable on command")
	}
}

func TestRecoverCooldown(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	res, err := a.Recover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || len(res.Steps) == 0 {
		t.Fatalf("result=%+v", res)
	}

	if _, err := a.Recover(context.Background()); !errors.Is(err, ErrRecoverCooldown) {
		t.Fatalf("expected cooldown error, got %v", err)
	}

	st := a.Status()
	if st.Recovery.NextAllowedAt == 0 {
		t.Fatal("next_allowed_at should be set")
	}
}

func TestApplySettingsToggle(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	a.ApplySettings(false, false, 5, 30, 60)
	st := a.Status()
	if st.Enabled || st.Tracking.PeriodicScan {
		t.Fatalf("should be disabled: %+v", st)
	}

	a.ApplySettings(true, true, 5, 30, 60)
	st = a.Status()
	if !st.Enabled || !st.Tracking.PeriodicScan {
		t.Fatalf("should be enabled: %+v", st)
	}
	if st.Tracking.IntervalSec != 30 || st.Tracking.OnlineTimeoutSec != 60 {
		t.Fatalf("tracking=%+v", st.Tracking)
	}

	// Zero/negative inputs must fall back to the lower bounds.
	a.ApplySettings(true, true, -3, 0, -5)
	st = a.Status()
	if st.Tracking.IntervalSec != 60 || st.Tracking.OnlineTimeoutSec != 90 {
		t.Fatalf("tracking=%+v", st.Tracking)
	}
}

func TestParseStepLinePlain(t *testing.T) {
	step, ok := parseStepLine("STEP|hciconfig_up|OK|controller hci0 is UP")
	if !ok || !step.OK || step.Name != "hciconfig_up" {
		t.Fatalf("step=%+v ok=%v", step, ok)
	}
	step, ok = parseStepLine("STEP|restart_bluetooth|FAIL|unit restart failed")
	if !ok || step.OK {
		t.Fatalf("step=%+v", step)
	}
}

func TestParseStepLineJSON(t *testing.T) {
	step, ok := parseStepLine(`{"step":"probe","ok":true,"detail":"ok"}`)
	if !ok || !step.OK || step.Name != "probe" || step.Detail != "ok" {
		t.Fatalf("step=%+v ok=%v", step, ok)
	}
}

func TestWriteCommandTextFallback(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	dev := &model.Device{Address: "AA:BB:CC:00:00:01"}
	if err := a.Command(context.Background(), dev, adapter.Command{
		Name:   "write",
		Params: map[string]any{"characteristic": "2a19", "value": "hello"},
	}); err != nil {
		t.Fatal(err)
	}
	fb := a.backend.(*fakeBackend)
	got := fb.lastWrites["AA:BB:CC:00:00:01/2a19"]
	if string(got) != "hello" {
		t.Fatalf("write=%q", got)
	}

	// Explicit hex encoding.
	if err := a.Command(context.Background(), dev, adapter.Command{
		Name:   "write",
		Params: map[string]any{"characteristic": "2a19", "value": "5a", "encoding": "hex"},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRunRecoverHelperPresentButFails(t *testing.T) {
	f, err := os.CreateTemp("", "cca80-helper-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())

	cfg := testConfig()
	cfg.HelperPath = f.Name()
	cfg.SudoPath = "definitely-no-sudo-binary"
	res := runRecover(context.Background(), cfg, slog.Default())
	if res.Success {
		t.Fatal("expected failure when helper cannot be executed")
	}
	if len(res.Steps) == 0 {
		t.Fatal("expected recorded steps")
	}
}

func TestObserveMergeOnRepeat(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())

	_ = a.StartScan(150 * time.Millisecond)
	time.Sleep(80 * time.Millisecond)
	_ = a.StopScan()
	_ = a.StartScan(150 * time.Millisecond)
	time.Sleep(80 * time.Millisecond)
	_ = a.StopScan()

	results := a.ScanResults()
	for _, r := range results {
		if r.SeenCount < 2 {
			t.Fatalf("seen count should increment: %+v", r)
		}
	}
}

func TestDiscoverCandidates(t *testing.T) {
	var in []adapter.Inbound
	a := testAdapter(&in)
	_ = a.Start(context.Background())
	defer a.Stop(context.Background())
	_ = a.StartScan(200 * time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	_ = a.StopScan()

	cands, err := a.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates=%d", len(cands))
	}
	if cands[0].Protocol != "ble" {
		t.Fatalf("protocol=%s", cands[0].Protocol)
	}
}
