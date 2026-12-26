// Package bus is the in-process event bus connecting adapters, the device
// registry, the rule engine, history and the SSE API stream.
package bus

import (
	"sync"
	"sync/atomic"
	"time"
)

// EventType identifies a bus event. The values are also the SSE event names
// used on /api/events/stream (see docs/CONTRACT.md).
type EventType string

const (
	EvTelemetry          EventType = "telemetry"           // {device_id,key,value,unit,ts}
	EvDeviceState        EventType = "device_state"        // {device_id,state:{...}} full state snapshot (for UI refresh)
	EvDeviceAvailability EventType = "device_availability" // {device_id,online,ts}
	EvDeviceEvent        EventType = "device_event"        // {device_id,type,name,data,ts}
	EvDeviceChanged      EventType = "device_changed"      // {action:created|updated|deleted,device?,device_id}
	EvRuleTriggered      EventType = "rule_triggered"      // {rule_id,rule_name,log:{...}}
	EvRuleLog            EventType = "rule_log"            // rule log appended (fired / skipped / manual)
	EvMqttClient         EventType = "mqtt_client"         // {action:connected|disconnected,client_id,username,remote}
	EvBleStatus          EventType = "ble_status"          // {status:{...}}
)

// Event is one message on the bus.
type Event struct {
	Type     EventType      `json:"type"`
	DeviceID string         `json:"device_id,omitempty"`
	Key      string         `json:"key,omitempty"`
	Value    any            `json:"value,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
	TS       int64          `json:"ts"`               // unix ms
	Source   string         `json:"source,omitempty"` // e.g. "rule:<id>" for commands issued by rules
}

// Subscription is a bus subscription.
type Subscription struct {
	C  <-chan Event
	ch chan Event
	b  *Bus
}

// Close cancels the subscription.
func (s *Subscription) Close() {
	s.b.unsubscribe(s)
}

type subscriber struct {
	ch chan Event
}

// Bus is a non-blocking fan-out event bus: slow subscribers drop events
// instead of blocking publishers.
type Bus struct {
	mu     sync.RWMutex
	subs   map[*subscriber]struct{}
	closed bool

	published atomic.Uint64
	dropped   atomic.Uint64
	lastEvent atomic.Int64
}

// New creates a new bus.
func New() *Bus {
	return &Bus{subs: make(map[*subscriber]struct{})}
}

// Subscribe registers a subscriber with the given channel buffer (min 1).
func (b *Bus) Subscribe(buffer int) *Subscription {
	if buffer < 1 {
		buffer = 1
	}
	s := &subscriber{ch: make(chan Event, buffer)}
	b.mu.Lock()
	if !b.closed {
		b.subs[s] = struct{}{}
	}
	b.mu.Unlock()
	return &Subscription{C: s.ch, ch: s.ch, b: b}
}

func (b *Bus) unsubscribe(s *Subscription) {
	b.mu.Lock()
	// subs keyed by subscriber pointer; find by channel identity
	for sub := range b.subs {
		if sub.ch == s.ch {
			delete(b.subs, sub)
			close(sub.ch)
			break
		}
	}
	b.mu.Unlock()
}

// Publish delivers ev to all subscribers without blocking. TS is stamped if 0.
func (b *Bus) Publish(ev Event) {
	if ev.TS == 0 {
		ev.TS = time.Now().UnixMilli()
	}
	b.published.Add(1)
	b.lastEvent.Store(ev.TS)
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for sub := range b.subs {
		select {
		case sub.ch <- ev:
		default:
			// Drop for slow consumer.
			b.dropped.Add(1)
		}
	}
}

// Close closes all subscriptions and stops delivery.
func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for sub := range b.subs {
		delete(b.subs, sub)
		close(sub.ch)
	}
}

// Stats returns lightweight counters for /api/system/status.
func (b *Bus) Stats() (subscribers int, published uint64, dropped uint64, lastEvent int64) {
	b.mu.RLock()
	n := len(b.subs)
	b.mu.RUnlock()
	return n, b.published.Load(), b.dropped.Load(), b.lastEvent.Load()
}
