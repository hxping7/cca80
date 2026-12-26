package ble

// Types and JSON shapes for the BLE adapter (docs/CONTRACT.md §3.5 / §5.1).
// JSON tags are part of the public HTTP/SSE contract.

// Reason codes used in Status.ReasonCode / adapter.ErrUnavailable.Reason.
const (
	ReasonDbusUnavailable = "dbus_unavailable" // system bus / BlueZ service unreachable
	ReasonNoController    = "no_controller"    // no org.bluez.Adapter1 matching the HCI
	ReasonHciDown         = "hci_down"         // controller present but DOWN / address zero
	ReasonDisabled        = "disabled"         // controller powered off / blocked
	ReasonRecovering      = "recovering"       // recovery in progress
	ReasonUnavailable     = "unavailable"      // generic unavailable
)

// State values reported in Status.State.
const (
	StateInitializing = "initializing"
	StateAvailable    = "available"
	StateUnavailable  = "unavailable"
	StateNoController = "no_controller"
	StateRecovering   = "recovering"
	StateDisabled     = "disabled"
	StateFake         = "fake"
)

// Config is the bootstrap configuration for the BLE adapter. Runtime-mutable
// fields are later refreshed via ApplySettings.
type Config struct {
	Enabled            bool
	Fake               bool
	HCI                string
	HelperPath         string
	SudoPath           string
	ScanDurationSec    int
	PeriodicScan       bool
	ScanIntervalSec    int
	OnlineTimeoutSec   int
	RecoverCooldownSec int
}

// ControllerInfo describes the BlueZ controller (hci).
type ControllerInfo struct {
	HCI         string `json:"hci"`
	Path        string `json:"path"`
	Address     string `json:"address"`
	Powered     bool   `json:"powered"`
	Discovering bool   `json:"discovering"`
}

// RecoveryStep records one recovery attempt step.
type RecoveryStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// RecoveryResult is the outcome of a Recover call.
type RecoveryResult struct {
	Success    bool           `json:"success"`
	StartedAt  int64          `json:"started_at"`
	FinishedAt int64          `json:"finished_at"`
	Steps      []RecoveryStep `json:"steps"`
	Error      string         `json:"error,omitempty"`
	Controller ControllerInfo `json:"controller"`
}

// RecoveryStatus is the persistent recovery summary embedded in Status.
type RecoveryStatus struct {
	Supported     bool           `json:"supported"`
	Attempts      int            `json:"attempts"`
	LastAttemptAt int64          `json:"last_attempt_at"`
	LastOK        bool           `json:"last_ok"`
	LastSteps     []RecoveryStep `json:"last_steps"`
	CooldownSec   int            `json:"cooldown_sec"`
	NextAllowedAt int64          `json:"next_allowed_at"`
}

// ScanState describes the current scan activity.
type ScanState struct {
	Scanning     bool         `json:"scanning"`
	StartedAt    int64        `json:"started_at"`
	DurationSec  int          `json:"duration_sec"`
	RemainingSec int          `json:"remaining_sec"`
	Auto         bool         `json:"auto,omitempty"`
	Results      []ScanResult `json:"results,omitempty"`
}

// TrackingInfo reflects the runtime device-availability tracking configuration.
type TrackingInfo struct {
	PeriodicScan     bool `json:"periodic_scan"`
	IntervalSec      int  `json:"interval_sec"`
	OnlineTimeoutSec int  `json:"online_timeout_sec"`
}

// Status is the public BLE adapter status snapshot (CONTRACT §3.5).
type Status struct {
	Enabled         bool           `json:"enabled"`
	Available       bool           `json:"available"`
	State           string         `json:"state"`
	StateValues     []string       `json:"state_values"`
	Backend         string         `json:"backend"`
	Controller      ControllerInfo `json:"controller"`
	Error           string         `json:"error,omitempty"`
	ReasonCode      string         `json:"reason_code,omitempty"`
	Recovery        RecoveryStatus `json:"recovery"`
	Scan            ScanState      `json:"scan"`
	DiscoveredCount int            `json:"discovered_count"`
	Tracking        TrackingInfo   `json:"tracking"`
	LastScanAt      int64          `json:"last_scan_at"`
}

// ScanResult is one cached discovered BLE device.
type ScanResult struct {
	Address          string   `json:"address"`
	AddressType      string   `json:"address_type"`
	Name             string   `json:"name,omitempty"`
	RSSI             int      `json:"rssi"`
	Services         []string `json:"services,omitempty"`
	Connectable      bool     `json:"connectable"`
	FirstSeen        int64    `json:"first_seen"`
	LastSeen         int64    `json:"last_seen"`
	SeenCount        int      `json:"seen_count"`
	ImportedDeviceID string   `json:"imported_device_id,omitempty"`
}

// GATTCharacteristic is one readable GATT characteristic in a GATTResult.
type GATTCharacteristic struct {
	UUID      string `json:"uuid"`
	ValueHex  string `json:"value_hex"`
	ValueNum  any    `json:"value_num"`
	ValueText string `json:"value_text"`
	Known     string `json:"known,omitempty"`
}

// GATTService is one GATT service with its characteristics.
type GATTService struct {
	UUID            string               `json:"uuid"`
	Characteristics []GATTCharacteristic `json:"characteristics"`
}

// GATTResult is the outcome of ReadGATT.
type GATTResult struct {
	Address   string            `json:"address"`
	Name      string            `json:"name"`
	RSSI      int               `json:"rssi"`
	Connected bool              `json:"connected"`
	Services  []GATTService     `json:"services"`
	Readings  map[string]any    `json:"readings"`
	Meta      map[string]string `json:"meta"`
	Error     string            `json:"error,omitempty"`
}

// StateValues returns the canonical list of possible Status.State values.
func StateValues() []string {
	return []string{
		StateInitializing, StateAvailable, StateUnavailable, StateNoController,
		StateRecovering, StateDisabled, StateFake,
	}
}

// clampedInt returns v with a floor of floor (v<=0 -> floor).
func clampedInt(v, floor int) int {
	if v <= 0 {
		return floor
	}
	return v
}
