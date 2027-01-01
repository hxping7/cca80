// Package registry is the device registry: it owns the in-memory device
// table, ingests normalised adapter events, dispatches commands, buffers
// telemetry writes and tracks online/offline state.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/model"
	"firerouter-iot/internal/store"
)

var (
	ErrNotFound            = errors.New("device not found")
	ErrExists              = errors.New("device already exists")
	ErrDeviceDisabled      = errors.New("device disabled")
	ErrUnsupportedProtocol = errors.New("unsupported protocol")
	ErrUnsupportedCommand  = errors.New("unsupported command")
	ErrInvalidParams       = errors.New("invalid params")
)

// Registry is the central device registry.
type Registry struct {
	store    *store.Store
	bus      *bus.Bus
	settings func() model.Settings
	logger   *slog.Logger

	mu       sync.RWMutex
	devices  map[string]*model.Device
	adapters map[string]adapter.Adapter

	// telemetry write buffer
	tmu  sync.Mutex
	tbuf []model.TelemetryPoint

	// dirty devices waiting for debounced persistence
	pmu   sync.Mutex
	dirty map[string]struct{}

	auditMu sync.RWMutex
	auditFn func(username, action, target, detail string)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	ingested     atomic.Uint64
	unknownDrop  atomic.Uint64
	telemetryBuf atomic.Int64
	lastFlushErr atomic.Value // string
}

// New creates a registry.
func New(st *store.Store, b *bus.Bus, settings func() model.Settings, logger *slog.Logger) *Registry {
	if logger == nil {
		logger = slog.Default()
	}
	if settings == nil {
		settings = func() model.Settings { return model.DefaultSettings() }
	}
	return &Registry{
		store:    st,
		bus:      b,
		settings: settings,
		logger:   logger,
		devices:  make(map[string]*model.Device),
		adapters: make(map[string]adapter.Adapter),
		dirty:    make(map[string]struct{}),
	}
}

// SetAuditHook registers a callback for rule-originated commands.
func (r *Registry) SetAuditHook(fn func(username, action, target, detail string)) {
	r.auditMu.Lock()
	r.auditFn = fn
	r.auditMu.Unlock()
}

func (r *Registry) audit(username, action, target, detail string) {
	r.auditMu.RLock()
	fn := r.auditFn
	r.auditMu.RUnlock()
	if fn != nil {
		fn(username, action, target, detail)
	}
}

// RegisterAdapter registers a protocol adapter.
func (r *Registry) RegisterAdapter(a adapter.Adapter) {
	if a == nil {
		return
	}
	r.mu.Lock()
	r.adapters[a.Name()] = a
	r.mu.Unlock()
}

// Adapter returns the adapter for a protocol (may be nil).
func (r *Registry) Adapter(protocol string) adapter.Adapter {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.adapters[protocol]
}

// Load reads all devices from the store into memory.
func (r *Registry) Load() error {
	list, err := r.store.ListDevices()
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range list {
		if d.State == nil {
			d.State = map[string]model.PropState{}
		}
		if d.Config == nil {
			d.Config = map[string]any{}
		}
		if d.ID == "" {
			continue
		}
		r.devices[d.ID] = d
	}
	return nil
}

// Start launches the background loops (telemetry flush, debounced persist,
// online watchdog).
func (r *Registry) Start(ctx context.Context) {
	r.ctx, r.cancel = context.WithCancel(ctx)
	r.wg.Add(3)
	go r.flushLoop()
	go r.persistLoop()
	go r.watchdogLoop()
}

// Stop stops background loops and flushes pending data.
func (r *Registry) Stop() {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	r.FlushTelemetry()
	r.flushDirty()
}

// Stats returns internal counters.
func (r *Registry) Stats() (ingested, unknownDropped uint64, buffered int) {
	r.tmu.Lock()
	buffered = len(r.tbuf)
	r.tmu.Unlock()
	return r.ingested.Load(), r.unknownDrop.Load(), buffered
}

// ---------- lookups / copies ----------

func (r *Registry) findLocked(protocol, address string) *model.Device {
	if protocol == "ble" {
		na := normalizeMAC(address)
		for _, d := range r.devices {
			if d.Protocol == "ble" && normalizeMAC(d.Address) == na {
				return d
			}
		}
		return nil
	}
	for _, d := range r.devices {
		if d.Protocol == protocol && (d.Address == address || (d.Address == "" && d.ID == address)) {
			return d
		}
	}
	return nil
}

func cloneDevice(d *model.Device) *model.Device {
	if d == nil {
		return nil
	}
	c := *d
	if d.Config != nil {
		c.Config = deepCopyMap(d.Config)
	} else {
		c.Config = nil
	}
	if d.Capabilities != nil {
		c.Capabilities = make([]model.Capability, len(d.Capabilities))
		for i, cp := range d.Capabilities {
			cc := cp
			if cp.Options != nil {
				cc.Options = append([]string(nil), cp.Options...)
			}
			c.Capabilities[i] = cc
		}
	}
	if d.State != nil {
		c.State = make(map[string]model.PropState, len(d.State))
		for k, v := range d.State {
			c.State[k] = v
		}
	} else {
		c.State = map[string]model.PropState{}
	}
	if d.RSSI != nil {
		v := *d.RSSI
		c.RSSI = &v
	}
	if d.Battery != nil {
		v := *d.Battery
		c.Battery = &v
	}
	return &c
}

func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func normalizeMAC(s string) string {
	s = strings.TrimSpace(strings.ToUpper(s))
	s = strings.ReplaceAll(s, "-", ":")
	return s
}

func slug(s string) string {
	var b strings.Builder
	for _, ch := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(ch) && ch < 128, unicode.IsDigit(ch), ch == '-', ch == '_':
			b.WriteRune(ch)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "dev"
	}
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

// normalizeValue converts numeric types to float64 (JSON-friendly) and keeps
// bool/string.
func normalizeValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case bool, string:
		return x
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case uint:
		return float64(x)
	case uint64:
		return float64(x)
	case uint32:
		return float64(x)
	default:
		return fmt.Sprint(x)
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(x), "%g", &f); err == nil {
			return f, true
		}
		return 0, false
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// inferCapability maps well-known telemetry keys to capabilities.
func inferCapability(key string) (model.Capability, bool) {
	k := strings.ToLower(key)
	switch k {
	case "temperature", "temp":
		return model.Capability{Key: key, Kind: "sensor", Unit: "°C", Label: "温度"}, true
	case "humidity", "hum":
		return model.Capability{Key: key, Kind: "sensor", Unit: "%", Label: "湿度"}, true
	case "battery":
		return model.Capability{Key: key, Kind: "sensor", Unit: "%", Label: "电量"}, true
	case "rssi":
		return model.Capability{Key: key, Kind: "sensor", Unit: "dBm", Label: "信号"}, true
	case "pressure":
		return model.Capability{Key: key, Kind: "sensor", Unit: "hPa", Label: "气压"}, true
	case "illuminance", "lux":
		return model.Capability{Key: key, Kind: "sensor", Unit: "lx", Label: "光照"}, true
	case "co2":
		return model.Capability{Key: key, Kind: "sensor", Unit: "ppm", Label: "CO₂"}, true
	case "power_w":
		return model.Capability{Key: key, Kind: "sensor", Unit: "W", Label: "功率"}, true
	case "voltage":
		return model.Capability{Key: key, Kind: "sensor", Unit: "V", Label: "电压"}, true
	case "current":
		return model.Capability{Key: key, Kind: "sensor", Unit: "A", Label: "电流"}, true
	case "energy":
		return model.Capability{Key: key, Kind: "sensor", Unit: "kWh", Label: "电量"}, true
	case "power", "power1", "power2", "switch", "relay", "state", "light":
		return model.Capability{Key: key, Kind: "enum", Options: []string{"ON", "OFF"}, Command: "set", Writable: true, Label: "开关"}, true
	case "brightness":
		return model.Capability{Key: key, Kind: "number", Command: "set", Writable: true, Label: "亮度"}, true
	case "motion", "contact", "door", "occupancy":
		return model.Capability{Key: key, Kind: "binary", Label: "状态"}, true
	case "button":
		return model.Capability{Key: key, Kind: "button", Label: "按键"}, true
	}
	return model.Capability{}, false
}

func ensureCapability(dev *model.Device, key string) {
	for _, c := range dev.Capabilities {
		if c.Key == key {
			return
		}
	}
	if c, ok := inferCapability(key); ok {
		dev.Capabilities = append(dev.Capabilities, c)
	}
}

// ---------- Ingest ----------

// Ingest consumes one normalised inbound message from an adapter.
func (r *Registry) Ingest(ctx context.Context, in adapter.Inbound) {
	if in.Protocol == "" || in.Address == "" {
		return
	}
	r.ingested.Add(1)
	now := in.TS
	if now == 0 {
		now = time.Now().UnixMilli()
	}
	st := r.settings()

	var events []bus.Event
	var dbEvents []model.DeviceEvent
	var created *model.Device
	var metaUpdated bool

	r.mu.Lock()
	dev := r.findLocked(in.Protocol, in.Address)
	if dev == nil {
		if !st.AutoRegister || !(in.AutoRegister || in.Kind == adapter.KindMeta) {
			r.mu.Unlock()
			r.unknownDrop.Add(1)
			return
		}
		dev = r.createAutoLocked(in, now)
		if dev == nil {
			r.mu.Unlock()
			r.unknownDrop.Add(1)
			return
		}
		created = cloneDevice(dev)
	}

	switch in.Kind {
	case adapter.KindMeta:
		if r.applyMetaLocked(dev, in, now) {
			metaUpdated = true
			r.markDirtyLocked(dev.ID)
		}
		if in.RSSI != nil {
			v := *in.RSSI
			dev.RSSI = &v
		}
		dev.LastSeen = now
		dev.Online = true

	case adapter.KindTelemetry:
		events = append(events, r.applyTelemetryLocked(dev, in.Key, in.Value, in.Unit, now)...)

	case adapter.KindState:
		for k, v := range in.Data {
			events = append(events, r.applyTelemetryLocked(dev, k, v, "", now)...)
		}

	case adapter.KindAvailability:
		if in.Online != nil {
			online := *in.Online
			if online {
				dev.LastSeen = now
			}
			if in.RSSI != nil {
				v := *in.RSSI
				dev.RSSI = &v
			}
			changed := dev.Online != online
			dev.Online = online
			dev.UpdatedAt = now
			r.markDirtyLocked(dev.ID)
			events = append(events, bus.Event{
				Type: bus.EvDeviceAvailability, DeviceID: dev.ID, Value: online,
				Data: map[string]any{"online": online}, TS: now,
			})
			if changed || online {
				r.markDirtyLocked(dev.ID)
			}
		}

	case adapter.KindEvent:
		name := in.Name
		data := in.Data
		if data == nil {
			data = map[string]any{}
		}
		if name == "" {
			if n, ok := data["name"].(string); ok {
				name = n
			}
		}
		dbEvents = append(dbEvents, model.DeviceEvent{DeviceID: dev.ID, Type: "event", Name: name, Data: data, TS: now})
		events = append(events, bus.Event{
			Type: bus.EvDeviceEvent, DeviceID: dev.ID,
			Data: map[string]any{"name": name, "data": data}, TS: now,
		})
		dev.LastSeen = now

	case adapter.KindCommandResult:
		data := in.Data
		if data == nil {
			data = map[string]any{}
		}
		name := in.Key
		if name == "" {
			if n, ok := data["command"].(string); ok {
				name = n
			}
		}
		dbEvents = append(dbEvents, model.DeviceEvent{DeviceID: dev.ID, Type: "command_result", Name: name, Data: data, TS: now})
		events = append(events, bus.Event{
			Type: bus.EvDeviceEvent, DeviceID: dev.ID,
			Data: map[string]any{"name": "command_result", "command": name, "data": data}, TS: now,
		})
		dev.LastSeen = now
	}

	if in.Kind == adapter.KindTelemetry || in.Kind == adapter.KindState || in.Kind == adapter.KindAvailability {
		stateCopy := make(map[string]model.PropState, len(dev.State))
		for k, v := range dev.State {
			stateCopy[k] = v
		}
		data := map[string]any{
			"state":     stateCopy,
			"online":    dev.Online,
			"last_seen": dev.LastSeen,
			"battery":   dev.Battery,
			"rssi":      dev.RSSI,
		}
		events = append(events, bus.Event{Type: bus.EvDeviceState, DeviceID: dev.ID, Data: data, TS: now})
	}
	if metaUpdated {
		events = append(events, bus.Event{
			Type: bus.EvDeviceChanged, DeviceID: dev.ID,
			Data: map[string]any{"action": "updated", "device": cloneDevice(dev), "device_id": dev.ID}, TS: now,
		})
	}
	if created != nil {
		events = append(events, bus.Event{
			Type: bus.EvDeviceChanged, DeviceID: created.ID,
			Data: map[string]any{"action": "created", "device": created, "device_id": created.ID}, TS: now,
		})
	}
	r.mu.Unlock()

	for i := range dbEvents {
		e := dbEvents[i]
		if err := r.store.AppendEvent(&e); err != nil {
			r.logger.Warn("append device event failed", "device", e.DeviceID, "err", err)
		}
	}
	for _, ev := range events {
		r.bus.Publish(ev)
	}
}

// applyTelemetryLocked applies one telemetry point; caller holds r.mu.
func (r *Registry) applyTelemetryLocked(dev *model.Device, key string, rawVal any, unit string, now int64) []bus.Event {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	val := normalizeValue(rawVal)
	if val == nil {
		return nil
	}
	dev.State[key] = model.PropState{Key: key, Value: val, Unit: unit, TS: now}
	switch key {
	case "battery":
		if f, ok := toFloat(val); ok {
			v := f
			dev.Battery = &v
		}
	case "rssi":
		if f, ok := toFloat(val); ok {
			v := int(f)
			dev.RSSI = &v
		}
	}
	ensureCapability(dev, key)
	wasOnline := dev.Online
	dev.Online = true
	dev.LastSeen = now
	dev.UpdatedAt = now
	r.markDirtyLocked(dev.ID)
	r.enqueueTelemetry(dev.ID, key, val, unit, now)

	events := []bus.Event{{
		Type: bus.EvTelemetry, DeviceID: dev.ID, Key: key, Value: val,
		Data: map[string]any{"unit": unit}, TS: now,
	}}
	if !wasOnline {
		events = append(events, bus.Event{
			Type: bus.EvDeviceAvailability, DeviceID: dev.ID, Value: true,
			Data: map[string]any{"online": true}, TS: now,
		})
	}
	return events
}

// applyMetaLocked fills metadata from an inbound meta message.
func (r *Registry) applyMetaLocked(dev *model.Device, in adapter.Inbound, now int64) bool {
	changed := false
	m := in.Data
	if m == nil {
		m = map[string]any{}
	}
	str := func(k string) string {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	if v := str("name"); v != "" && (dev.Name == "" || dev.Source == "auto" || dev.Name == dev.Address) && dev.Name != v {
		dev.Name = v
		changed = true
	}
	if v := str("model"); v != "" && dev.Model != v {
		dev.Model = v
		changed = true
	}
	if v := str("vendor"); v != "" && dev.Vendor != v {
		dev.Vendor = v
		changed = true
	}
	if v := str("firmware"); v != "" && dev.Firmware != v {
		dev.Firmware = v
		changed = true
	}
	if v := str("room"); v != "" && dev.Room == "" {
		dev.Room = v
		changed = true
	}
	if rawCaps, ok := m["capabilities"]; ok && rawCaps != nil {
		raw, err := json.Marshal(rawCaps)
		if err == nil {
			var caps []model.Capability
			if err := json.Unmarshal(raw, &caps); err == nil && len(caps) > 0 {
				allValid := true
				for _, c := range caps {
					if strings.TrimSpace(c.Key) == "" {
						allValid = false
						break
					}
				}
				if allValid {
					dev.Capabilities = caps
					changed = true
				}
			}
		}
	}
	if v := str("address_type"); v != "" {
		if dev.Config == nil {
			dev.Config = map[string]any{}
		}
		if dev.Config["address_type"] != v {
			dev.Config["address_type"] = v
			changed = true
		}
	}
	if svcs, ok := m["services"].([]any); ok && len(svcs) > 0 {
		if dev.Config == nil {
			dev.Config = map[string]any{}
		}
		if _, exists := dev.Config["services"]; !exists {
			dev.Config["services"] = svcs
			changed = true
		}
	}
	if changed {
		dev.UpdatedAt = now
	}
	return changed
}

// createAutoLocked auto-registers a device for an unknown address.
func (r *Registry) createAutoLocked(in adapter.Inbound, now int64) *model.Device {
	addr := in.Address
	proto := in.Protocol
	var baseID, name string
	switch proto {
	case "ble":
		addr = normalizeMAC(addr)
		baseID = "ble-" + strings.ToLower(strings.ReplaceAll(addr, ":", ""))
		name = addr
	default:
		baseID = "mqtt-" + slug(addr)
		name = in.Address
	}
	id := baseID
	for i := 2; ; i++ {
		if _, exists := r.devices[id]; !exists {
			break
		}
		id = fmt.Sprintf("%s-%d", baseID, i)
		if i > 1000 {
			return nil
		}
	}
	if in.DefaultName != "" {
		name = in.DefaultName
	}
	caps := append([]model.Capability(nil), in.DefaultCaps...)
	if len(caps) == 0 {
		seen := map[string]bool{}
		addKey := func(k string) {
			k = strings.TrimSpace(k)
			if k == "" || seen[k] {
				return
			}
			seen[k] = true
			if c, ok := inferCapability(k); ok {
				caps = append(caps, c)
			}
		}
		addKey(in.Key)
		for k := range in.Data {
			addKey(k)
		}
		if in.Kind == adapter.KindEvent || in.Kind == adapter.KindCommandResult || in.Kind == adapter.KindAvailability {
			caps = caps[:0]
		}
	}
	cfg := deepCopyMap(in.Config)
	if cfg == nil {
		cfg = map[string]any{}
	}
	style := in.Style
	if proto == "mqtt" && style == "" {
		style = "cca80"
	}
	dev := &model.Device{
		ID:           id,
		Name:         name,
		Room:         "",
		Protocol:     proto,
		Address:      addr,
		Style:        style,
		Source:       "auto",
		Config:       cfg,
		Capabilities: caps,
		State:        map[string]model.PropState{},
		Enabled:      true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if in.RSSI != nil {
		v := *in.RSSI
		dev.RSSI = &v
	}
	r.devices[id] = dev
	r.markDirtyLocked(id)
	r.logger.Info("auto-registered device", "id", id, "protocol", proto, "address", addr, "style", style)
	return dev
}

// ---------- telemetry buffer / persistence ----------

func (r *Registry) enqueueTelemetry(deviceID, key string, value any, unit string, ts int64) {
	const maxBuf = 5000
	r.tmu.Lock()
	if len(r.tbuf) >= maxBuf {
		// Drop the oldest quarter to bound memory.
		drop := maxBuf / 4
		r.tbuf = append(r.tbuf[:0], r.tbuf[drop:]...)
	}
	r.tbuf = append(r.tbuf, model.TelemetryPoint{DeviceID: deviceID, Key: key, Value: value, Unit: unit, TS: ts})
	n := len(r.tbuf)
	r.tmu.Unlock()
	r.telemetryBuf.Store(int64(n))
}

// FlushTelemetry writes buffered telemetry points to SQLite.
func (r *Registry) FlushTelemetry() {
	r.tmu.Lock()
	if len(r.tbuf) == 0 {
		r.tmu.Unlock()
		return
	}
	batch := r.tbuf
	r.tbuf = nil
	r.telemetryBuf.Store(0)
	r.tmu.Unlock()

	// Filter points belonging to deleted devices.
	r.mu.RLock()
	n := 0
	for _, p := range batch {
		if _, ok := r.devices[p.DeviceID]; ok {
			batch[n] = p
			n++
		}
	}
	r.mu.RUnlock()
	batch = batch[:n]
	if len(batch) == 0 {
		return
	}
	if err := r.store.InsertTelemetryBatch(batch); err != nil {
		r.logger.Warn("telemetry batch insert failed", "rows", len(batch), "err", err)
		r.lastFlushErr.Store(err.Error())
		r.tmu.Lock()
		// Re-queue at the head, bounded.
		if len(batch) > 2000 {
			batch = batch[len(batch)-2000:]
		}
		r.tbuf = append(batch, r.tbuf...)
		if len(r.tbuf) > 5000 {
			r.tbuf = r.tbuf[len(r.tbuf)-5000:]
		}
		r.tmu.Unlock()
		return
	}
}

func (r *Registry) markDirtyLocked(id string) {
	r.pmu.Lock()
	r.dirty[id] = struct{}{}
	r.pmu.Unlock()
}

func (r *Registry) flushDirty() {
	r.pmu.Lock()
	if len(r.dirty) == 0 {
		r.pmu.Unlock()
		return
	}
	ids := make([]string, 0, len(r.dirty))
	for id := range r.dirty {
		ids = append(ids, id)
		delete(r.dirty, id)
	}
	r.pmu.Unlock()

	for _, id := range ids {
		r.mu.RLock()
		d := cloneDevice(r.devices[id])
		r.mu.RUnlock()
		if d == nil {
			continue
		}
		if err := r.store.SaveDevice(d); err != nil {
			r.logger.Warn("persist device failed", "id", id, "err", err)
			r.markDirtyLocked(id)
		}
	}
}

func (r *Registry) flushLoop() {
	defer r.wg.Done()
	t := time.NewTicker(1500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
			r.FlushTelemetry()
		}
	}
}

func (r *Registry) persistLoop() {
	defer r.wg.Done()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
			r.flushDirty()
		}
	}
}

func (r *Registry) watchdogLoop() {
	defer r.wg.Done()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
			r.checkOnlineTimeouts()
		}
	}
}

func (r *Registry) checkOnlineTimeouts() {
	st := r.settings()
	timeoutSec := st.OnlineTimeoutSec
	if timeoutSec <= 0 {
		return
	}
	now := time.Now().UnixMilli()
	var events []bus.Event
	r.mu.Lock()
	for _, d := range r.devices {
		if !d.Online || d.LastSeen <= 0 {
			continue
		}
		t := timeoutSec
		if v, ok := d.Config["online_timeout_sec"]; ok {
			if f, ok := toFloat(v); ok && f > 0 {
				t = int(f)
			}
		}
		if now-d.LastSeen > int64(t)*1000 {
			d.Online = false
			d.UpdatedAt = now
			r.markDirtyLocked(d.ID)
			events = append(events, bus.Event{
				Type: bus.EvDeviceAvailability, DeviceID: d.ID, Value: false,
				Data: map[string]any{"online": false, "reason": "timeout"}, TS: now,
			})
		}
	}
	r.mu.Unlock()
	for _, ev := range events {
		r.bus.Publish(ev)
	}
}

// ---------- CRUD ----------

// Get returns a copy of a device.
func (r *Registry) Get(id string) (*model.Device, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[id]
	if !ok {
		return nil, false
	}
	return cloneDevice(d), true
}

// List returns copies of all devices sorted by room, name, id.
func (r *Registry) List() []*model.Device {
	r.mu.RLock()
	out := make([]*model.Device, 0, len(r.devices))
	for _, d := range r.devices {
		out = append(out, cloneDevice(d))
	}
	r.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Room != out[j].Room {
			return out[i].Room < out[j].Room
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// GenerateDeviceID builds a default device id for protocol/address.
func GenerateDeviceID(protocol, address string) string {
	switch protocol {
	case "ble":
		return "ble-" + strings.ToLower(strings.ReplaceAll(normalizeMAC(address), ":", ""))
	default:
		return "mqtt-" + slug(address)
	}
}

// ValidateAddress checks the address format for a protocol.
func ValidateAddress(protocol, address string) error {
	switch protocol {
	case "mqtt":
		if address == "" || len(address) > 48 {
			return fmt.Errorf("address 长度需为 1..48")
		}
		for _, ch := range address {
			ok := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' || ch == '.'
			if !ok {
				return fmt.Errorf("address 只能包含字母、数字、下划线、短横线、点")
			}
		}
		return nil
	case "ble":
		na := normalizeMAC(address)
		parts := strings.Split(na, ":")
		if len(parts) != 6 {
			return fmt.Errorf("BLE 地址需为 MAC 格式 AA:BB:CC:DD:EE:FF")
		}
		for _, p := range parts {
			if len(p) != 2 {
				return fmt.Errorf("BLE 地址需为 MAC 格式 AA:BB:CC:DD:EE:FF")
			}
			for _, ch := range p {
				if !((ch >= '0' && ch <= '9') || (ch >= 'A' && ch <= 'F')) {
					return fmt.Errorf("BLE 地址需为 MAC 格式 AA:BB:CC:DD:EE:FF")
				}
			}
		}
		return nil
	default:
		return fmt.Errorf("不支持的协议 %q", protocol)
	}
}

// Create registers a new device.
func (r *Registry) Create(d *model.Device) (*model.Device, error) {
	if d == nil {
		return nil, errors.New("empty device")
	}
	d.Protocol = strings.ToLower(strings.TrimSpace(d.Protocol))
	if d.Protocol != "mqtt" && d.Protocol != "ble" {
		return nil, fmt.Errorf("不支持的协议 %q", d.Protocol)
	}
	d.Address = strings.TrimSpace(d.Address)
	if d.Protocol == "ble" {
		d.Address = normalizeMAC(d.Address)
	}
	if d.Address == "" {
		if d.Protocol == "mqtt" {
			d.Address = strings.TrimSpace(d.ID)
		}
		if d.Address == "" {
			return nil, errors.New("address 必填")
		}
	}
	if err := ValidateAddress(d.Protocol, d.Address); err != nil {
		return nil, err
	}
	if d.Protocol == "mqtt" {
		if d.Style == "" {
			d.Style = "cca80"
		}
		if d.Style != "cca80" && d.Style != "tasmota" && d.Style != "esphome" {
			return nil, fmt.Errorf("不支持的 style %q", d.Style)
		}
	} else {
		d.Style = ""
	}
	if d.ID == "" {
		d.ID = GenerateDeviceID(d.Protocol, d.Address)
	}
	if d.Source == "" {
		d.Source = "manual"
	}
	now := time.Now().UnixMilli()
	if d.CreatedAt == 0 {
		d.CreatedAt = now
	}
	d.UpdatedAt = now
	if d.State == nil {
		d.State = map[string]model.PropState{}
	}
	if d.Config == nil {
		d.Config = map[string]any{}
	}

	r.mu.Lock()
	if _, exists := r.devices[d.ID]; exists {
		r.mu.Unlock()
		return nil, ErrExists
	}
	for _, other := range r.devices {
		if other.Protocol == d.Protocol && other.Address == d.Address {
			r.mu.Unlock()
			return nil, ErrExists
		}
	}
	cp := cloneDevice(d)
	r.devices[cp.ID] = cp
	r.markDirtyLocked(cp.ID)
	r.mu.Unlock()

	if err := r.store.SaveDevice(cp); err != nil {
		r.mu.Lock()
		delete(r.devices, cp.ID)
		r.mu.Unlock()
		return nil, err
	}
	out := cloneDevice(cp)
	r.bus.Publish(bus.Event{
		Type: bus.EvDeviceChanged, DeviceID: out.ID,
		Data: map[string]any{"action": "created", "device": out, "device_id": out.ID},
	})
	return out, nil
}

// Update replaces the editable fields of a device. Immutable/runtime fields
// (id, source, state, online, last_seen, rssi, battery, created_at) are
// preserved from the current device.
func (r *Registry) Update(id string, updated *model.Device) (*model.Device, error) {
	if updated == nil {
		return nil, errors.New("empty device")
	}
	r.mu.Lock()
	cur, ok := r.devices[id]
	if !ok {
		r.mu.Unlock()
		return nil, ErrNotFound
	}
	next := cloneDevice(cur)
	next.Name = updated.Name
	next.Room = updated.Room
	next.Enabled = updated.Enabled
	next.Model = updated.Model
	next.Vendor = updated.Vendor
	next.Firmware = updated.Firmware
	if updated.Protocol != "" && updated.Protocol != cur.Protocol {
		r.mu.Unlock()
		return nil, errors.New("protocol 不可修改")
	}
	newAddr := strings.TrimSpace(updated.Address)
	if next.Protocol == "ble" {
		newAddr = normalizeMAC(newAddr)
	}
	if newAddr != "" && newAddr != cur.Address {
		if err := ValidateAddress(next.Protocol, newAddr); err != nil {
			r.mu.Unlock()
			return nil, err
		}
		for _, other := range r.devices {
			if other.ID != id && other.Protocol == next.Protocol && other.Address == newAddr {
				r.mu.Unlock()
				return nil, ErrExists
			}
		}
		next.Address = newAddr
	}
	if next.Protocol == "mqtt" && updated.Style != "" {
		if updated.Style != "cca80" && updated.Style != "tasmota" && updated.Style != "esphome" {
			r.mu.Unlock()
			return nil, fmt.Errorf("不支持的 style %q", updated.Style)
		}
		next.Style = updated.Style
	}
	if updated.Capabilities != nil {
		next.Capabilities = append([]model.Capability(nil), updated.Capabilities...)
	}
	if updated.Config != nil {
		next.Config = deepCopyMap(updated.Config)
	}
	next.UpdatedAt = time.Now().UnixMilli()
	r.devices[id] = next
	r.markDirtyLocked(id)
	out := cloneDevice(next)
	r.mu.Unlock()

	if err := r.store.SaveDevice(out); err != nil {
		return nil, err
	}
	r.bus.Publish(bus.Event{
		Type: bus.EvDeviceChanged, DeviceID: out.ID,
		Data: map[string]any{"action": "updated", "device": out, "device_id": out.ID},
	})
	return out, nil
}

// Delete removes a device and its history.
func (r *Registry) Delete(id string) error {
	r.mu.Lock()
	if _, ok := r.devices[id]; !ok {
		r.mu.Unlock()
		return ErrNotFound
	}
	delete(r.devices, id)
	r.mu.Unlock()
	if err := r.store.DeleteDevice(id); err != nil {
		return err
	}
	r.bus.Publish(bus.Event{
		Type: bus.EvDeviceChanged, DeviceID: id,
		Data: map[string]any{"action": "deleted", "device_id": id},
	})
	return nil
}

// ---------- commands ----------

// ExecuteCommand dispatches a protocol command to a device (implements
// model.DeviceController).
func (r *Registry) ExecuteCommand(ctx context.Context, deviceID, command string, params map[string]any, source string) (*model.CommandResult, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, ErrUnsupportedCommand
	}
	r.mu.RLock()
	cur, ok := r.devices[deviceID]
	var dev *model.Device
	var ad adapter.Adapter
	if ok {
		dev = cloneDevice(cur)
		ad = r.adapters[dev.Protocol]
	}
	r.mu.RUnlock()
	if !ok || dev == nil {
		return nil, ErrNotFound
	}
	if !dev.Enabled {
		return nil, ErrDeviceDisabled
	}
	if ad == nil {
		return nil, ErrUnsupportedProtocol
	}
	if params == nil {
		params = map[string]any{}
	}
	now := time.Now().UnixMilli()
	err := ad.Command(ctx, dev, adapter.Command{Name: command, Params: params})
	if err != nil {
		return &model.CommandResult{DeviceID: deviceID, Command: command, Params: params, OK: false, Message: err.Error(), TS: now}, err
	}
	msg := "dispatched"
	if dev.Protocol == "mqtt" {
		msg = "published"
	}
	res := &model.CommandResult{DeviceID: deviceID, Command: command, Params: params, OK: true, Message: msg, TS: now}
	data := map[string]any{"command": command, "params": params, "source": source, "ok": true}
	r.RecordEvent(deviceID, "command", command, data)
	if strings.HasPrefix(source, "rule:") {
		r.audit("rule:"+strings.TrimPrefix(source, "rule:"), "device_command", deviceID, fmt.Sprintf("command=%s params=%v", command, params))
	}
	return res, nil
}

// RecordEvent persists a device event and publishes it on the bus.
func (r *Registry) RecordEvent(deviceID, typ, name string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	now := time.Now().UnixMilli()
	e := model.DeviceEvent{DeviceID: deviceID, Type: typ, Name: name, Data: data, TS: now}
	if err := r.store.AppendEvent(&e); err != nil {
		r.logger.Warn("append device event failed", "device", deviceID, "err", err)
	}
	evName := typ
	evData := map[string]any{"type": typ, "name": name, "data": data}
	if typ == "command" {
		evData["name"] = "command"
	} else if typ == "event" || typ == "command_result" {
		evData["name"] = name
	}
	r.bus.Publish(bus.Event{Type: bus.EvDeviceEvent, DeviceID: deviceID, Data: evData, TS: now})
	_ = evName
}
