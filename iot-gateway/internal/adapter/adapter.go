// Package adapter defines the protocol adapter contract (docs/CONTRACT.md).
package adapter

import (
	"context"
	"fmt"

	"firerouter-iot/internal/model"
)

// Command is a protocol-neutral command sent to a device.
type Command struct {
	Name   string         `json:"name"`
	Params map[string]any `json:"params,omitempty"`
}

// DeviceCandidate is a discovered (not yet registered) device.
type DeviceCandidate struct {
	Protocol     string             `json:"protocol"`
	Address      string             `json:"address"`
	Name         string             `json:"name,omitempty"`
	Model        string             `json:"model,omitempty"`
	Vendor       string             `json:"vendor,omitempty"`
	RSSI         *int               `json:"rssi,omitempty"`
	Services     []string           `json:"services,omitempty"`
	Extra        map[string]any     `json:"extra,omitempty"`
	Capabilities []model.Capability `json:"capabilities,omitempty"`
}

// Adapter is implemented by every protocol adapter (mqtt, ble, ...).
type Adapter interface {
	// Name returns the protocol name ("mqtt", "ble").
	Name() string
	// Start starts background work (listeners, periodic scans...). It must be
	// non-blocking or return promptly when ctx is done.
	Start(ctx context.Context) error
	// Stop releases resources.
	Stop(ctx context.Context) error
	// Discover returns currently known device candidates (may be empty).
	Discover(ctx context.Context) ([]DeviceCandidate, error)
	// Command sends a command to a registered device. dev is the registry
	// snapshot of the device (never nil).
	Command(ctx context.Context, dev *model.Device, cmd Command) error
}

// Inbound kinds. Adapters normalise raw protocol messages into Inbound
// messages and hand them to the handler supplied at construction time
// (registry.Ingest in production).
const (
	KindTelemetry     = "telemetry"      // Key + Value (+Unit) for one key
	KindState         = "state"          // Data is a merged map of key -> value (e.g. JSON object payloads)
	KindAvailability  = "availability"   // Online != nil
	KindEvent         = "event"          // Name + Data
	KindMeta          = "meta"           // Data: name/model/vendor/firmware/room/capabilities
	KindCommandResult = "command_result" // Data: {command, ok, message, ...}
)

// Inbound is a normalised device message produced by an adapter.
type Inbound struct {
	Protocol     string             `json:"protocol"`
	Address      string             `json:"address"`         // device address / topic namespace
	Style        string             `json:"style,omitempty"` // MQTT style inferred from topic: cca80 | tasmota | esphome (used on auto-register)
	Kind         string             `json:"kind"`
	Key          string             `json:"key,omitempty"` // telemetry key / event name
	Value        any                `json:"value,omitempty"`
	Unit         string             `json:"unit,omitempty"`
	Data         map[string]any     `json:"data,omitempty"`   // meta / state / event payload
	Online       *bool              `json:"online,omitempty"` // availability
	Name         string             `json:"name,omitempty"`   // event name or suggested device name
	RSSI         *int               `json:"rssi,omitempty"`
	TS           int64              `json:"ts,omitempty"`            // unix ms; 0 = now
	AutoRegister bool               `json:"auto_register,omitempty"` // adapter suggests auto registration
	DefaultName  string             `json:"default_name,omitempty"`
	DefaultCaps  []model.Capability `json:"default_caps,omitempty"`
	Config       map[string]any     `json:"config,omitempty"` // extra device config to store on auto-register
}

// InboundHandler consumes normalised inbound messages (registry.Ingest).
type InboundHandler func(ctx context.Context, in Inbound)

// ErrUnavailable signals that an adapter's underlying transport / controller
// is currently unavailable (e.g. BLE hci0 down). API maps it to HTTP 409
// with error code "ble_unavailable" (or "<proto>_unavailable").
type ErrUnavailable struct {
	Protocol string
	Reason   string
	Detail   string
}

func (e *ErrUnavailable) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s unavailable: %s (%s)", e.Protocol, e.Reason, e.Detail)
	}
	return fmt.Sprintf("%s unavailable: %s", e.Protocol, e.Reason)
}

// IsUnavailable extracts *ErrUnavailable from err.
func IsUnavailable(err error) (*ErrUnavailable, bool) {
	for err != nil {
		if ue, ok := err.(*ErrUnavailable); ok {
			return ue, true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return nil, false
		}
		err = u.Unwrap()
	}
	return nil, false
}
