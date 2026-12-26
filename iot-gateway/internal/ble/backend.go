package ble

import (
	"context"
	"time"
)

// backend is the transport abstraction implemented by the real BlueZ D-Bus
// backend and the fake simulation backend. The Adapter orchestrates caching,
// availability reporting and inbound dispatch on top of it.
type backend interface {
	// Probe refreshes availability and controller information.
	Probe() (avail bool, reason, detail string, ctrl ControllerInfo)
	// StartScan begins a discovery scan; every observed device is delivered
	// through onObs. It returns when the scan ends or ctx is canceled.
	StartScan(ctx context.Context, duration time.Duration, onObs func(ScanResult)) error
	// StopScan cancels an active scan started by StartScan.
	StopScan()
	// ReadGATT connects to the device, resolves services and reads known
	// readable characteristics.
	ReadGATT(ctx context.Context, address string) (*GATTResult, error)
	// WriteValue writes a value to the given characteristic of a device.
	WriteValue(ctx context.Context, address, uuid string, val []byte) error
	// Close releases transport resources.
	Close()
}

// readingUnit maps telemetry reading keys to display units.
var readingUnit = map[string]string{
	"battery":     "%",
	"temperature": "°C",
	"humidity":    "%",
	"pressure":    "hPa",
}
