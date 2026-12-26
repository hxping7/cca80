package ble

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// fakeBackend is the simulation backend used by tests and local demos. It
// does not touch D-Bus and exposes two built-in BLE devices.
type fakeBackend struct {
	hci              string
	logger           *slog.Logger
	devices          map[string]*fakeDevice
	mu               sync.Mutex
	forceUnavailable bool
	reason           string
	detail           string
	lastWrites       map[string][]byte
}

type fakeDevice struct {
	res      ScanResult
	readings map[string]any
	meta     map[string]string
	services []GATTService
}

func newFakeBackend(hci string, logger *slog.Logger) *fakeBackend {
	if logger == nil {
		logger = slog.Default()
	}

	th := &fakeDevice{
		res: ScanResult{
			Address:     "AA:BB:CC:00:00:01",
			AddressType: "public",
			Name:        "FakeTempHum-01",
			RSSI:        -58,
			Services:    []string{"00001809-0000-1000-8000-00805f9b34fb", "0000180f-0000-1000-8000-00805f9b34fb"},
			Connectable: true,
		},
		readings: map[string]any{"temperature": 23.4, "humidity": 51.2, "battery": 87},
		meta:     map[string]string{"manufacturer": "FakeOEM", "model": "TH-01"},
		services: []GATTService{
			{UUID: "00001809-0000-1000-8000-00805f9b34fb", Characteristics: []GATTCharacteristic{
				{UUID: uuidTemperature, ValueHex: "2409", ValueNum: 23.4, ValueText: "23.40 °C", Known: "temperature"},
				{UUID: uuidHumidity, ValueHex: "0014", ValueNum: 51.2, ValueText: "51.20 %", Known: "humidity"},
			}},
			{UUID: "0000180f-0000-1000-8000-00805f9b34fb", Characteristics: []GATTCharacteristic{
				{UUID: uuidBatteryLevel, ValueHex: "57", ValueNum: 87, ValueText: "87 %", Known: "battery"},
			}},
		},
	}

	batt := &fakeDevice{
		res: ScanResult{
			Address:     "AA:BB:CC:00:00:02",
			AddressType: "random",
			Name:        "FakeBatt-02",
			RSSI:        -72,
			Services:    []string{"0000180f-0000-1000-8000-00805f9b34fb"},
			Connectable: true,
		},
		readings: map[string]any{"battery": 64},
		meta:     map[string]string{"model": "BATT-02"},
		services: []GATTService{
			{UUID: "0000180f-0000-1000-8000-00805f9b34fb", Characteristics: []GATTCharacteristic{
				{UUID: uuidBatteryLevel, ValueHex: "40", ValueNum: 64, ValueText: "64 %", Known: "battery"},
			}},
		},
	}

	return &fakeBackend{
		hci:        hci,
		logger:     logger,
		devices:    map[string]*fakeDevice{th.res.Address: th, batt.res.Address: batt},
		lastWrites: map[string][]byte{},
	}
}

func (f *fakeBackend) Probe() (bool, string, string, ControllerInfo) {
	if f.forceUnavailable {
		return false, f.reason, f.detail, ControllerInfo{HCI: f.hci, Path: "/org/bluez/" + f.hci, Address: "00:00:00:00:00:00"}
	}
	return true, "", "", ControllerInfo{
		HCI:         f.hci,
		Path:        "/org/bluez/" + f.hci,
		Address:     "AA:BB:CC:DD:EE:01",
		Powered:     true,
		Discovering: false,
	}
}

func (f *fakeBackend) StartScan(ctx context.Context, duration time.Duration, onObs func(ScanResult)) error {
	f.mu.Lock()
	for _, d := range f.devices {
		onObs(d.res)
	}
	f.mu.Unlock()

	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil
	case <-timer.C:
		return nil
	}
}

func (f *fakeBackend) StopScan() {}

func (f *fakeBackend) ReadGATT(_ context.Context, address string) (*GATTResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.devices[address]
	if !ok {
		return nil, ErrInvalidParams
	}
	return &GATTResult{
		Address:   address,
		Name:      d.res.Name,
		RSSI:      d.res.RSSI,
		Connected: true,
		Services:  d.services,
		Readings:  d.readings,
		Meta:      d.meta,
	}, nil
}

func (f *fakeBackend) WriteValue(_ context.Context, address, uuid string, val []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastWrites[address+"/"+uuid] = val
	return nil
}

func (f *fakeBackend) Close() {}

// setUnavailable injects an unavailable state for tests.
func (f *fakeBackend) setUnavailable(reason, detail string) {
	f.forceUnavailable = true
	f.reason = reason
	f.detail = detail
}
