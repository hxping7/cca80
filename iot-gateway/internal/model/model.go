// Package model contains the shared data model of firerouter-iot.
// Every package (store, registry, rules, api, mqttbroker, ble) uses these
// types; JSON tags are part of the public HTTP contract (see docs/CONTRACT.md).
package model

import "context"

// ---------- Devices ----------

// Capability describes one controllable / observable aspect of a device.
type Capability struct {
	Key      string   `json:"key"`                // e.g. temperature, humidity, battery, power, brightness
	Kind     string   `json:"kind"`               // sensor | binary | enum | number | text | button
	Unit     string   `json:"unit,omitempty"`     // °C, %, W, V, lux ...
	Command  string   `json:"command,omitempty"`  // command name used to change this capability, e.g. "set"
	Writable bool     `json:"writable,omitempty"` // true if the gateway can control this capability
	Options  []string `json:"options,omitempty"`  // enum options (e.g. ["ON","OFF"])
	Label    string   `json:"label,omitempty"`    // optional display label
}

// PropState is the latest known value of one device property/telemetry key.
type PropState struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
	Unit  string `json:"unit,omitempty"`
	TS    int64  `json:"ts"` // unix milliseconds
}

// Device is the unified device model persisted as JSON in SQLite.
type Device struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Room         string               `json:"room"`
	Protocol     string               `json:"protocol"` // mqtt | ble
	Model        string               `json:"model,omitempty"`
	Vendor       string               `json:"vendor,omitempty"`
	Firmware     string               `json:"firmware,omitempty"`
	Source       string               `json:"source"`            // auto | manual
	Address      string               `json:"address,omitempty"` // MQTT: topic namespace / device key; BLE: MAC (AA:BB:CC:DD:EE:FF)
	Style        string               `json:"style,omitempty"`   // MQTT only: cca80 | tasmota | esphome
	Config       map[string]any       `json:"config,omitempty"`  // adapter specific (topic_prefix, address_type, ...)
	Capabilities []Capability         `json:"capabilities,omitempty"`
	State        map[string]PropState `json:"state,omitempty"` // latest telemetry / property states
	Online       bool                 `json:"online"`
	LastSeen     int64                `json:"last_seen"` // unix ms, 0 = never
	RSSI         *int                 `json:"rssi,omitempty"`
	Battery      *float64             `json:"battery,omitempty"`
	Enabled      bool                 `json:"enabled"`
	CreatedAt    int64                `json:"created_at"` // unix ms
	UpdatedAt    int64                `json:"updated_at"` // unix ms
}

// DeviceSummary is a lightweight projection used by list endpoints? Currently
// the API returns full Device objects; kept for future use.
type TelemetryPoint struct {
	DeviceID string `json:"device_id,omitempty"`
	Key      string `json:"key"`
	Value    any    `json:"value"`
	Unit     string `json:"unit,omitempty"`
	TS       int64  `json:"ts"`
}

// DeviceEvent is an event attached to a device (button press, command, result...).
type DeviceEvent struct {
	ID       int64          `json:"id,omitempty"`
	DeviceID string         `json:"device_id,omitempty"`
	Type     string         `json:"type"` // event | command | command_result | discovery | online | offline
	Name     string         `json:"name,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
	TS       int64          `json:"ts"`
}

// CommandResult is returned by the registry when a command is dispatched.
type CommandResult struct {
	DeviceID string         `json:"device_id"`
	Command  string         `json:"command"`
	Params   map[string]any `json:"params,omitempty"`
	OK       bool           `json:"ok"`
	Message  string         `json:"message,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
	TS       int64          `json:"ts"`
}

// ---------- Rules ----------

// Trigger describes when a rule fires.
//
//	type=threshold : telemetry value of device_id/key compares with op/value (ForSec, Hysteresis supported)
//	type=state     : device availability ("online"/"offline") or property value change to Value (edge triggered)
//	type=event     : device event with Name=Key (device_id optional = any device)
//	type=schedule  : every_sec interval or daily at "HH:MM" (Days: 0=Sunday..6=Saturday, empty=every day)
type Trigger struct {
	Type       string  `json:"type"`
	DeviceID   string  `json:"device_id,omitempty"`
	Key        string  `json:"key,omitempty"`
	Op         string  `json:"op,omitempty"` // > >= < <= == !=
	Value      any     `json:"value,omitempty"`
	ForSec     int     `json:"for_sec,omitempty"`    // condition must hold this long before firing
	Hysteresis float64 `json:"hysteresis,omitempty"` // re-arm margin for threshold triggers
	At         string  `json:"at,omitempty"`         // "HH:MM" for schedule
	Days       []int   `json:"days,omitempty"`       // schedule days (0=Sun)
	EverySec   int     `json:"every_sec,omitempty"`  // schedule interval
}

// Action is one step executed when a rule fires.
//
//	type=device_command : send command to DeviceID (or trigger device when empty), with Params
//	type=notify         : send notification via Channel ("", "webhook", "ntfy") with Title/Message templates
//	type=delay          : wait DelaySec seconds (1..300)
type Action struct {
	Type     string         `json:"type"`
	DeviceID string         `json:"device_id,omitempty"`
	Command  string         `json:"command,omitempty"`
	Params   map[string]any `json:"params,omitempty"`
	Channel  string         `json:"channel,omitempty"`
	Title    string         `json:"title,omitempty"`
	Message  string         `json:"message,omitempty"`
	DelaySec int            `json:"delay_sec,omitempty"`
}

// Rule is one automation/scene rule.
type Rule struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description,omitempty"`
	Enabled         bool     `json:"enabled"`
	Trigger         Trigger  `json:"trigger"`
	Actions         []Action `json:"actions"`
	CooldownSec     int      `json:"cooldown_sec,omitempty"`
	CreatedAt       int64    `json:"created_at"`
	UpdatedAt       int64    `json:"updated_at"`
	LastTriggeredAt int64    `json:"last_triggered_at,omitempty"` // unix ms, 0 = never
}

// ActionStep records the outcome of one action inside a rule log.
type ActionStep struct {
	Type   string `json:"type"`
	Target string `json:"target,omitempty"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
	TS     int64  `json:"ts"`
}

// RuleLog records one rule execution.
type RuleLog struct {
	ID         int64        `json:"id"`
	RuleID     string       `json:"rule_id"`
	RuleName   string       `json:"rule_name"`
	TS         int64        `json:"ts"`                // unix ms (start)
	Status     string       `json:"status"`            // success | partial | failed | skipped
	Trigger    string       `json:"trigger,omitempty"` // human readable trigger summary
	Message    string       `json:"message,omitempty"`
	Steps      []ActionStep `json:"steps,omitempty"`
	DurationMS int64        `json:"duration_ms"`
}

// ---------- MQTT users ----------

// MQTTUser is the metadata (without password hash) of an MQTT account.
type MQTTUser struct {
	Username  string   `json:"username"`
	Role      string   `json:"role"`                // admin | device | readonly
	DeviceID  string   `json:"device_id,omitempty"` // role=device: the device id / topic namespace it is bound to
	Topics    []string `json:"topics,omitempty"`    // optional extra allowed topic filters (publish+subscribe)
	Enabled   bool     `json:"enabled"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
}

// ---------- Settings ----------

type MQTTSettings struct {
	Enabled bool   `json:"enabled"`
	Bind    string `json:"bind"`
	Port    int    `json:"port"`
}

type NotifySettings struct {
	Enabled    bool   `json:"enabled"`
	WebhookURL string `json:"webhook_url"`
	NtfyURL    string `json:"ntfy_url"`
	NtfyTopic  string `json:"ntfy_topic"`
	NtfyToken  string `json:"ntfy_token"`
	TimeoutSec int    `json:"timeout_sec"`
}

type RetentionSettings struct {
	TelemetryDays    int `json:"telemetry_days"`     // default 7
	RuleLogDays      int `json:"rule_log_days"`      // default 14
	EventDays        int `json:"event_days"`         // default 14
	MaxTelemetryRows int `json:"max_telemetry_rows"` // default 200000
	MaxDBSizeMB      int `json:"max_db_size_mb"`     // default 96
}

type BLESettings struct {
	Enabled          bool `json:"enabled"`
	PeriodicScan     bool `json:"periodic_scan"`
	ScanDurationSec  int  `json:"scan_duration_sec"`
	ScanIntervalSec  int  `json:"scan_interval_sec"`
	OnlineTimeoutSec int  `json:"online_timeout_sec"`
}

// Settings is the runtime-mutable gateway configuration stored in SQLite (kv).
type Settings struct {
	SiteName         string            `json:"site_name"`
	AutoRegister     bool              `json:"auto_register"`
	OnlineTimeoutSec int               `json:"online_timeout_sec"` // default 300; 0 disables timeout
	MQTT             MQTTSettings      `json:"mqtt"`
	Notify           NotifySettings    `json:"notify"`
	Retention        RetentionSettings `json:"retention"`
	BLE              BLESettings       `json:"ble"`
}

// DefaultSettings returns the built-in defaults.
func DefaultSettings() Settings {
	return Settings{
		SiteName:         "firerouterIoT",
		AutoRegister:     true,
		OnlineTimeoutSec: 300,
		MQTT: MQTTSettings{
			Enabled: true,
			Bind:    "0.0.0.0",
			Port:    1883,
		},
		Notify: NotifySettings{
			Enabled:    false,
			TimeoutSec: 8,
		},
		Retention: RetentionSettings{
			TelemetryDays:    7,
			RuleLogDays:      14,
			EventDays:        14,
			MaxTelemetryRows: 200000,
			MaxDBSizeMB:      96,
		},
		BLE: BLESettings{
			Enabled:          true,
			PeriodicScan:     true,
			ScanDurationSec:  8,
			ScanIntervalSec:  60,
			OnlineTimeoutSec: 90,
		},
	}
}

// ---------- Audit ----------

type AuditLog struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Action   string `json:"action"`
	Target   string `json:"target,omitempty"`
	Detail   string `json:"detail,omitempty"`
	IP       string `json:"ip,omitempty"`
	TS       int64  `json:"ts"`
}

// ---------- Notification ----------

type Notification struct {
	Title   string `json:"title"`
	Message string `json:"message"`
	RuleID  string `json:"rule_id,omitempty"`
	TS      int64  `json:"ts,omitempty"`
}

// ---------- Shared interfaces ----------

// DeviceController is implemented by registry.Registry. It is consumed by the
// rule engine so that package rules does not need to import registry/api.
type DeviceController interface {
	ExecuteCommand(ctx context.Context, deviceID, command string, params map[string]any, source string) (*CommandResult, error)
	GetDevice(deviceID string) (*Device, bool)
	ListDevices() []*Device
}

// Notifier sends notifications; implemented by notify.Notifier.
type Notifier interface {
	Send(ctx context.Context, n Notification) ([]NotifyResult, error)
	Test(ctx context.Context, channel, title, message string) ([]NotifyResult, error)
}

type NotifyResult struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
}
