package rules

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/model"
)

// ---------- fakes ----------

type memStore struct {
	mu    sync.Mutex
	rules map[string]*model.Rule
	logs  []*model.RuleLog
	next  int64
}

func newMemStore() *memStore {
	return &memStore{rules: map[string]*model.Rule{}}
}

func (m *memStore) ListRules() ([]*model.Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*model.Rule, 0, len(m.rules))
	for _, r := range m.rules {
		out = append(out, cloneRule(r))
	}
	return out, nil
}

func (m *memStore) GetRule(id string) (*model.Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rules[id]
	if !ok {
		return nil, nil
	}
	return cloneRule(r), nil
}

func (m *memStore) SaveRule(r *model.Rule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rules[r.ID] = cloneRule(r)
	return nil
}

func (m *memStore) DeleteRule(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rules, id)
	return nil
}

func (m *memStore) AppendRuleLog(l *model.RuleLog) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	cp := *l
	m.logs = append(m.logs, &cp)
	return m.next, nil
}

func (m *memStore) ListRuleLogs(ruleID string, limit int) ([]*model.RuleLog, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*model.RuleLog, 0)
	for i := len(m.logs) - 1; i >= 0; i-- {
		l := m.logs[i]
		if ruleID != "" && l.RuleID != ruleID {
			continue
		}
		cp := *l
		out = append(out, &cp)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *memStore) PruneRuleLogs(beforeMS int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.logs[:0]
	var n int64
	for _, l := range m.logs {
		if l.TS < beforeMS {
			n++
		} else {
			kept = append(kept, l)
		}
	}
	m.logs = kept
	return n, nil
}

type fakeCmd struct {
	DeviceID string
	Command  string
	Params   map[string]any
	Source   string
}

type fakeCtl struct {
	mu       sync.Mutex
	devices  map[string]*model.Device
	cmds     []fakeCmd
	execErr  error
	blockCmd chan struct{}
}

func newFakeCtl() *fakeCtl {
	return &fakeCtl{devices: map[string]*model.Device{}}
}

func (f *fakeCtl) Add(d *model.Device) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.devices[d.ID] = d
}

func (f *fakeCtl) ExecuteCommand(ctx context.Context, deviceID, command string, params map[string]any, source string) (*model.CommandResult, error) {
	f.mu.Lock()
	block := f.blockCmd
	err := f.execErr
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	f.mu.Lock()
	f.cmds = append(f.cmds, fakeCmd{DeviceID: deviceID, Command: command, Params: cloneParams(params), Source: source})
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &model.CommandResult{DeviceID: deviceID, Command: command, OK: true, Message: "published"}, nil
}

func (f *fakeCtl) GetDevice(id string) (*model.Device, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.devices[id]
	if !ok {
		return nil, false
	}
	cp := *d
	return &cp, true
}

func (f *fakeCtl) ListDevices() []*model.Device {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*model.Device, 0, len(f.devices))
	for _, d := range f.devices {
		cp := *d
		out = append(out, &cp)
	}
	return out
}

func (f *fakeCtl) telemetry(devID, key string, v any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.devices[devID]; ok {
		if d.State == nil {
			d.State = map[string]model.PropState{}
		}
		d.State[key] = model.PropState{Key: key, Value: v, TS: time.Now().UnixMilli()}
	}
}

type fakeNotifier struct {
	mu      sync.Mutex
	msgs    []model.Notification
	failErr error
	failAll bool
}

func (n *fakeNotifier) SendChannel(ctx context.Context, channel string, msg model.Notification) ([]model.NotifyResult, error) {
	n.mu.Lock()
	n.msgs = append(n.msgs, msg)
	err := n.failErr
	fail := n.failAll
	n.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if fail {
		return []model.NotifyResult{{Channel: channel, OK: false, Detail: "boom"}}, nil
	}
	return []model.NotifyResult{{Channel: channel, OK: true}}, nil
}

func (n *fakeNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.msgs)
}

// ---------- test harness ----------

type harness struct {
	eng    *Engine
	bus    *bus.Bus
	st     *memStore
	ctl    *fakeCtl
	nt     *fakeNotifier
	ctx    context.Context
	cancel context.CancelFunc
}

func newHarness(t *testing.T, rules ...*model.Rule) *harness {
	t.Helper()
	return newHarnessD(t, nil, rules...)
}

func newHarnessD(t *testing.T, devs []*model.Device, rules ...*model.Rule) *harness {
	t.Helper()
	b := bus.New()
	st := newMemStore()
	for i, r := range rules {
		cp := cloneRule(r)
		if cp.ID == "" {
			cp.ID = fmt.Sprintf("rule-%d", i+1)
		}
		_ = st.SaveRule(cp)
	}
	ctl := newFakeCtl()
	for _, d := range devs {
		ctl.Add(d)
	}
	nt := &fakeNotifier{}
	eng := New(b, st, ctl, nt, nil)
	ctx, cancel := context.WithCancel(context.Background())
	if err := eng.Start(ctx); err != nil {
		cancel()
		t.Fatalf("start: %v", err)
	}
	return &harness{eng: eng, bus: b, st: st, ctl: ctl, nt: nt, ctx: ctx, cancel: cancel}
}

func (h *harness) stop() { h.eng.Stop(); h.cancel() }

func (h *harness) publish(ev bus.Event) { h.bus.Publish(ev) }

func (h *harness) telemetry(devID, key string, v any) {
	h.ctl.telemetry(devID, key, v)
	h.publish(bus.Event{Type: bus.EvTelemetry, DeviceID: devID, Key: key, Value: v, TS: time.Now().UnixMilli()})
}

func waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(msg)
}

func (h *harness) cmdCount() int {
	h.ctl.mu.Lock()
	defer h.ctl.mu.Unlock()
	return len(h.ctl.cmds)
}

func (h *harness) logCount() int {
	h.st.mu.Lock()
	defer h.st.mu.Unlock()
	return len(h.st.logs)
}

func baseThresholdRule() *model.Rule {
	return &model.Rule{
		Name:    "高温告警",
		Enabled: true,
		Trigger: model.Trigger{Type: "threshold", DeviceID: "d1", Key: "temperature", Op: ">", Value: 25},
		Actions: []model.Action{
			{Type: "device_command", DeviceID: "d1", Command: "set", Params: map[string]any{"power": "ON"}},
		},
	}
}

// ---------- tests ----------

func TestThresholdBasic(t *testing.T) {
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h := newHarness(t, baseThresholdRule())
	h.ctl.Add(d1)
	defer h.stop()

	h.telemetry("d1", "temperature", 20)
	time.Sleep(150 * time.Millisecond)
	if h.cmdCount() != 0 {
		t.Fatalf("should not fire below threshold")
	}

	h.telemetry("d1", "temperature", 30)
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "threshold should fire once")

	h.ctl.mu.Lock()
	cmd := h.ctl.cmds[0]
	h.ctl.mu.Unlock()
	if cmd.DeviceID != "d1" || cmd.Command != "set" {
		t.Errorf("cmd = %+v", cmd)
	}
	if cmd.Source != "rule:"+h.st.rules[ruleID(t, h)].ID {
		t.Errorf("source = %q", cmd.Source)
	}
	if h.logCount() != 1 {
		t.Errorf("logs = %d", h.logCount())
	}
	logs, _ := h.st.ListRuleLogs("", 10)
	if logs[0].Status != "success" {
		t.Errorf("status = %q", logs[0].Status)
	}
}

func ruleID(t *testing.T, h *harness) string {
	t.Helper()
	rules := h.eng.List()
	if len(rules) != 1 {
		t.Fatalf("rules = %d", len(rules))
	}
	return rules[0].ID
}

func TestThresholdForSec(t *testing.T) {
	rule := baseThresholdRule()
	rule.Trigger.ForSec = 1
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h := newHarness(t, rule)
	h.ctl.Add(d1)
	defer h.stop()

	h.telemetry("d1", "temperature", 30)
	time.Sleep(400 * time.Millisecond)
	if h.cmdCount() != 0 {
		t.Fatalf("for_sec should not fire early")
	}
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "for_sec should fire after 1s")
}

func TestThresholdHysteresis(t *testing.T) {
	rule := baseThresholdRule()
	rule.Trigger.Hysteresis = 2
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h := newHarness(t, rule)
	h.ctl.Add(d1)
	defer h.stop()

	h.telemetry("d1", "temperature", 30)
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "first fire")

	// 26 is inside the band (25±2): still suppressed, no re-arm.
	h.telemetry("d1", "temperature", 26)
	time.Sleep(150 * time.Millisecond)
	h.telemetry("d1", "temperature", 30)
	time.Sleep(200 * time.Millisecond)
	if h.cmdCount() != 1 {
		t.Fatalf("hysteresis should keep armed off, cmds=%d", h.cmdCount())
	}

	// 22 leaves the band (below 25-2): re-arm.
	h.telemetry("d1", "temperature", 22)
	time.Sleep(150 * time.Millisecond)
	h.telemetry("d1", "temperature", 30)
	waitFor(t, func() bool { return h.cmdCount() == 2 }, "should re-fire after leaving band")
}

func TestThresholdCooldown(t *testing.T) {
	rule := baseThresholdRule()
	rule.CooldownSec = 5
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h := newHarness(t, rule)
	h.ctl.Add(d1)
	defer h.stop()

	h.telemetry("d1", "temperature", 30)
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "first fire")

	last := h.st.rules[ruleID(t, h)].LastTriggeredAt
	h.telemetry("d1", "temperature", 31)
	time.Sleep(200 * time.Millisecond)
	if h.cmdCount() != 1 {
		t.Fatalf("cooldown should skip, cmds=%d", h.cmdCount())
	}
	if got := h.st.rules[ruleID(t, h)].LastTriggeredAt; got != last {
		t.Errorf("LastTriggeredAt must not update on cooldown skip: %d vs %d", got, last)
	}
}

func TestThresholdValueTypes(t *testing.T) {
	for _, v := range []any{30, 30.0, "30", json.Number("30")} {
		rule := baseThresholdRule()
		d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
		h := newHarness(t, rule)
		h.ctl.Add(d1)
		h.telemetry("d1", "temperature", v)
		waitFor(t, func() bool { return h.cmdCount() == 1 }, "value type should convert")
		h.stop()
	}
}

func TestStateOnlineEdge(t *testing.T) {
	rule := &model.Rule{
		Name:    "上线通知",
		Enabled: true,
		Trigger: model.Trigger{Type: "state", DeviceID: "d1", Key: "online", Value: "online"},
		Actions: []model.Action{{Type: "device_command", DeviceID: "d1", Command: "set"}},
	}
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: false}
	h := newHarnessD(t, []*model.Device{d1}, rule)
	defer h.stop()

	h.publish(bus.Event{Type: bus.EvDeviceAvailability, DeviceID: "d1", Data: map[string]any{"online": false}})
	time.Sleep(120 * time.Millisecond)
	if h.cmdCount() != 0 {
		t.Fatalf("offline must not fire")
	}
	h.publish(bus.Event{Type: bus.EvDeviceAvailability, DeviceID: "d1", Data: map[string]any{"online": true}})
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "online edge should fire")
}

func TestStateOnlineInitialNoFire(t *testing.T) {
	rule := &model.Rule{
		Name:    "上线通知",
		Enabled: true,
		Trigger: model.Trigger{Type: "state", DeviceID: "d1", Key: "online"},
		Actions: []model.Action{{Type: "device_command", DeviceID: "d1", Command: "set"}},
	}
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h := newHarnessD(t, []*model.Device{d1}, rule)
	defer h.stop()

	// Already online at startup: another online event must not fire.
	h.publish(bus.Event{Type: bus.EvDeviceAvailability, DeviceID: "d1", Data: map[string]any{"online": true}})
	time.Sleep(150 * time.Millisecond)
	if h.cmdCount() != 0 {
		t.Fatalf("initial online must not fire, cmds=%d", h.cmdCount())
	}
}

func TestStatePropertyEdge(t *testing.T) {
	rule := &model.Rule{
		Name:    "开关打开",
		Enabled: true,
		Trigger: model.Trigger{Type: "state", DeviceID: "d1", Key: "power", Op: "==", Value: "ON"},
		Actions: []model.Action{{Type: "device_command", DeviceID: "d1", Command: "set"}},
	}
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h := newHarness(t, rule)
	h.ctl.Add(d1)
	defer h.stop()

	h.telemetry("d1", "power", "OFF")
	time.Sleep(100 * time.Millisecond)
	h.telemetry("d1", "power", "ON")
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "ON edge should fire")
	h.telemetry("d1", "power", "ON")
	time.Sleep(120 * time.Millisecond)
	if h.cmdCount() != 1 {
		t.Fatalf("steady state must not re-fire, cmds=%d", h.cmdCount())
	}
}

func TestEventMatch(t *testing.T) {
	rule := &model.Rule{
		Name:    "按钮",
		Enabled: true,
		Trigger: model.Trigger{Type: "event", DeviceID: "d1", Key: "button"},
		Actions: []model.Action{{Type: "device_command", DeviceID: "d1", Command: "set"}},
	}
	h := newHarness(t, rule)
	defer h.stop()

	// Other device, other event name: no fire.
	h.publish(bus.Event{Type: bus.EvDeviceEvent, DeviceID: "d2", Data: map[string]any{"name": "button"}})
	h.publish(bus.Event{Type: bus.EvDeviceEvent, DeviceID: "d1", Data: map[string]any{"name": "switch"}})
	time.Sleep(120 * time.Millisecond)
	if h.cmdCount() != 0 {
		t.Fatalf("filtered event must not fire")
	}
	h.publish(bus.Event{Type: bus.EvDeviceEvent, DeviceID: "d1", Data: map[string]any{"name": "button"}})
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "matching event should fire")
}

func TestEventAnyDevice(t *testing.T) {
	rule := &model.Rule{
		Name:    "任意按钮",
		Enabled: true,
		Trigger: model.Trigger{Type: "event", Key: "button"},
		Actions: []model.Action{{Type: "device_command", Command: "set"}},
	}
	h := newHarness(t, rule)
	defer h.stop()

	h.publish(bus.Event{Type: bus.EvDeviceEvent, DeviceID: "d7", Data: map[string]any{"name": "button"}})
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "any-device event should fire")
}

func TestScheduleEvery(t *testing.T) {
	rule := &model.Rule{
		Name:    "周期",
		Enabled: true,
		Trigger: model.Trigger{Type: "schedule", EverySec: 5},
		Actions: []model.Action{{Type: "notify", Message: "tick"}},
	}
	h := newHarness(t, rule)
	defer h.stop()

	fixed := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	h.eng.now = func() time.Time { return fixed }

	h.eng.checkSchedules(h.ctx)
	waitFor(t, func() bool { return h.nt.count() == 1 }, "first schedule tick should fire")
	// Same interval: not again.
	h.eng.checkSchedules(h.ctx)
	time.Sleep(100 * time.Millisecond)
	if h.nt.count() != 1 {
		t.Fatalf("same interval must not re-fire, msgs=%d", h.nt.count())
	}
	// Advance 6s: eligible again.
	h.eng.now = func() time.Time { return fixed.Add(6 * time.Second) }
	h.eng.checkSchedules(h.ctx)
	waitFor(t, func() bool { return h.nt.count() == 2 }, "after interval should fire again")
}

func TestScheduleAt(t *testing.T) {
	rule := &model.Rule{
		Name:    "每日",
		Enabled: true,
		Trigger: model.Trigger{Type: "schedule", At: "10:00"},
		Actions: []model.Action{{Type: "notify", Message: "daily"}},
	}
	h := newHarness(t, rule)
	defer h.stop()

	h.eng.now = func() time.Time { return time.Date(2026, 12, 25, 10, 0, 30, 0, time.Local) }
	h.eng.checkSchedules(h.ctx)
	waitFor(t, func() bool { return h.nt.count() == 1 }, "matching HH:MM should fire")
	// Same day: not again.
	h.eng.checkSchedules(h.ctx)
	time.Sleep(100 * time.Millisecond)
	if h.nt.count() != 1 {
		t.Fatalf("same day must not re-fire, msgs=%d", h.nt.count())
	}
	// Another minute: no fire.
	h.eng.now = func() time.Time { return time.Date(2026, 12, 25, 10, 1, 0, 0, time.Local) }
	h.eng.checkSchedules(h.ctx)
	time.Sleep(100 * time.Millisecond)
	if h.nt.count() != 1 {
		t.Fatalf("other minute must not fire, msgs=%d", h.nt.count())
	}
}

func TestActionsOrderAndTemplates(t *testing.T) {
	rule := &model.Rule{
		Name:    "高温联动",
		Enabled: true,
		Trigger: model.Trigger{Type: "threshold", DeviceID: "d1", Key: "temperature", Op: ">", Value: 25},
		Actions: []model.Action{
			{Type: "notify", Message: "{{device.name}} {{device_id}} {{key}} {{value}} {{rule.name}} {{time}}"},
			{Type: "device_command", DeviceID: "d1", Command: "set", Params: map[string]any{
				"power": "{{value}}", "dev": "{{device_id}}", "name": "{{device.name}}",
			}},
		},
	}
	d1 := &model.Device{ID: "d1", Name: "客厅温湿度", Online: true}
	h := newHarness(t, rule)
	h.ctl.Add(d1)
	defer h.stop()

	h.telemetry("d1", "temperature", 30.5)
	waitFor(t, func() bool { return h.cmdCount() == 1 && h.nt.count() == 1 }, "notify + command should run")

	h.ctl.mu.Lock()
	cmd := h.ctl.cmds[0]
	h.ctl.mu.Unlock()
	if cmd.Params["power"] != "30.5" {
		t.Errorf("value param = %v", cmd.Params["power"])
	}
	if cmd.Params["dev"] != "d1" || cmd.Params["name"] != "客厅温湿度" {
		t.Errorf("device params = %v", cmd.Params)
	}
	h.nt.mu.Lock()
	msg := h.nt.msgs[0]
	h.nt.mu.Unlock()
	if msg.RuleID == "" {
		t.Errorf("notification missing rule id: %+v", msg)
	}
	if !contains(msg.Message, "客厅温湿度") || !contains(msg.Message, "d1") || !contains(msg.Message, "temperature") || !contains(msg.Message, "30.5") || !contains(msg.Message, "高温联动") {
		t.Errorf("message = %q", msg.Message)
	}
}

func TestPartialStatus(t *testing.T) {
	rule := &model.Rule{
		Name:    "部分失败",
		Enabled: true,
		Trigger: model.Trigger{Type: "state", DeviceID: "d1", Key: "online"},
		Actions: []model.Action{
			{Type: "device_command", DeviceID: "d1", Command: "set"},
			{Type: "notify", Message: "hi"},
		},
	}
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h := newHarness(t, rule)
	h.ctl.Add(d1)
	h.ctl.execErr = context.DeadlineExceeded
	defer h.stop()

	h.publish(bus.Event{Type: bus.EvDeviceAvailability, DeviceID: "d1", Data: map[string]any{"online": true}})
	waitFor(t, func() bool { return h.logCount() == 1 }, "log should be written")

	logs, _ := h.st.ListRuleLogs("", 10)
	if logs[0].Status != "partial" {
		t.Errorf("status = %q", logs[0].Status)
	}
	if len(logs[0].Steps) != 2 {
		t.Errorf("steps = %d", len(logs[0].Steps))
	}
	if logs[0].Steps[0].OK || !logs[0].Steps[1].OK {
		t.Errorf("steps = %+v", logs[0].Steps)
	}
}

func TestDelayAction(t *testing.T) {
	rule := &model.Rule{
		Name:    "延迟",
		Enabled: true,
		Trigger: model.Trigger{Type: "schedule", EverySec: 5},
		Actions: []model.Action{
			{Type: "delay", DelaySec: 1},
			{Type: "notify", Message: "after delay"},
		},
	}
	h := newHarness(t, rule)
	defer h.stop()

	start := time.Now()
	h.eng.checkSchedules(h.ctx)
	waitFor(t, func() bool { return h.nt.count() == 1 }, "delayed notify should run")
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Errorf("delay too short: %v", elapsed)
	}
}

func TestRunNowIgnoresDisabledAndCooldown(t *testing.T) {
	rule := baseThresholdRule()
	rule.Enabled = false
	h := newHarness(t, rule)
	defer h.stop()

	log, err := h.eng.RunNow(context.Background(), ruleID(t, h))
	if err != nil {
		t.Fatalf("run now: %v", err)
	}
	if h.cmdCount() != 1 {
		t.Fatalf("RunNow should execute disabled rule")
	}
	if log.Status != "success" {
		t.Errorf("status = %q", log.Status)
	}
	if h.st.rules[ruleID(t, h)].LastTriggeredAt != 0 {
		t.Errorf("RunNow must not update LastTriggeredAt")
	}
}

func TestCrudPersist(t *testing.T) {
	h := newHarness(t)
	defer h.stop()

	r, err := h.eng.Create(&model.Rule{
		Name:    "新建",
		Enabled: true,
		Trigger: model.Trigger{Type: "event", Key: "button"},
		Actions: []model.Action{{Type: "notify", Message: "hi"}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if r.ID == "" || r.CreatedAt == 0 {
		t.Errorf("rule = %+v", r)
	}
	if _, ok := h.st.rules[r.ID]; !ok {
		t.Error("rule not persisted")
	}

	r.Name = "改名"
	upd, err := h.eng.Update(r.ID, r)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if h.st.rules[r.ID].Name != "改名" || upd.Name != "改名" {
		t.Error("update not persisted")
	}

	if err := h.eng.Delete(r.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := h.st.rules[r.ID]; ok {
		t.Error("rule not deleted")
	}
}

func TestGetReturnsCopy(t *testing.T) {
	h := newHarness(t, baseThresholdRule())
	defer h.stop()

	r, _ := h.eng.Get(ruleID(t, h))
	r.Name = "被改了"
	r.Actions[0].Command = "read"
	r2, _ := h.eng.Get(ruleID(t, h))
	if r2.Name == "被改了" || r2.Actions[0].Command == "read" {
		t.Error("Get must return a deep copy")
	}
}

func TestConcurrentSkip(t *testing.T) {
	rule := baseThresholdRule()
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h := newHarness(t, rule)
	h.ctl.Add(d1)
	h.ctl.blockCmd = make(chan struct{})
	defer h.stop()

	h.telemetry("d1", "temperature", 30)
	time.Sleep(150 * time.Millisecond)
	// Second fire attempt while first action blocks: must be skipped.
	h.telemetry("d1", "temperature", 31)
	time.Sleep(150 * time.Millisecond)
	close(h.ctl.blockCmd)
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "concurrent second fire should be skipped")
}

func TestRuleTriggeredPublished(t *testing.T) {
	h := newHarness(t, baseThresholdRule())
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h.ctl.Add(d1)
	defer h.stop()

	sub := h.bus.Subscribe(16)
	defer sub.Close()

	h.telemetry("d1", "temperature", 30)
	waitFor(t, func() bool { return h.logCount() == 1 }, "fire")

	gotTriggered, gotLog := false, false
	timeout := time.After(500 * time.Millisecond)
	for !gotTriggered || !gotLog {
		select {
		case ev := <-sub.C:
			switch ev.Type {
			case bus.EvRuleTriggered:
				gotTriggered = true
			case bus.EvRuleLog:
				gotLog = true
			}
		case <-timeout:
			t.Fatalf("events not published: triggered=%v log=%v", gotTriggered, gotLog)
		}
	}
}

func TestLogsWrapperAndCleanup(t *testing.T) {
	h := newHarness(t, baseThresholdRule())
	d1 := &model.Device{ID: "d1", Name: "客厅", Online: true}
	h.ctl.Add(d1)
	defer h.stop()

	h.telemetry("d1", "temperature", 30)
	waitFor(t, func() bool { return h.logCount() == 1 }, "fire")

	all, err := h.eng.Logs("", 10)
	if err != nil || len(all) != 1 {
		t.Fatalf("all logs = %d, %v", len(all), err)
	}
	one, err := h.eng.Logs("rule-1", 10)
	if err != nil || len(one) != 1 {
		t.Fatalf("filtered logs = %d, %v", len(one), err)
	}
	miss, _ := h.eng.Logs("nope", 10)
	if len(miss) != 0 {
		t.Errorf("missing rule logs = %d", len(miss))
	}

	// Availability event carrying the flag in Value instead of Data.
	h.publish(bus.Event{Type: bus.EvDeviceAvailability, DeviceID: "d1", Value: false})
	// Deleted device: cleanup must not panic.
	h.publish(bus.Event{Type: bus.EvDeviceChanged, DeviceID: "d1", Data: map[string]any{"action": "deleted"}})
	time.Sleep(100 * time.Millisecond)
}

func TestEventValueMatch(t *testing.T) {
	rule := &model.Rule{
		Name:    "按钮值",
		Enabled: true,
		Trigger: model.Trigger{Type: "event", Key: "button", Value: "ON"},
		Actions: []model.Action{{Type: "device_command", Command: "set"}},
	}
	h := newHarness(t, rule)
	defer h.stop()

	h.publish(bus.Event{Type: bus.EvDeviceEvent, DeviceID: "d1", Data: map[string]any{"name": "button", "data": map[string]any{"value": "OFF"}}})
	time.Sleep(100 * time.Millisecond)
	if h.cmdCount() != 0 {
		t.Fatalf("non-matching value must not fire")
	}
	h.publish(bus.Event{Type: bus.EvDeviceEvent, DeviceID: "d1", Data: map[string]any{"name": "button", "data": map[string]any{"value": "ON"}}})
	waitFor(t, func() bool { return h.cmdCount() == 1 }, "matching value should fire")
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
