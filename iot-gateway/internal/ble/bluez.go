package ble

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const bluezDest = "org.bluez"

// bluezBackend implements the backend over the real BlueZ D-Bus service.
type bluezBackend struct {
	cfg         Config
	hci         string
	logger      *slog.Logger
	conn        *dbus.Conn
	adapterPath dbus.ObjectPath
	mu          sync.Mutex
}

func newBlueZBackend(cfg Config, logger *slog.Logger) *bluezBackend {
	return &bluezBackend{cfg: cfg, hci: cfg.HCI, logger: logger}
}

func (b *bluezBackend) connect() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn != nil {
		return nil
	}
	conn, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	b.conn = conn
	return nil
}

func (b *bluezBackend) managedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, error) {
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	err := b.conn.Object(bluezDest, "/").
		Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).
		Store(&objects)
	return objects, err
}

func (b *bluezBackend) Probe() (bool, string, string, ControllerInfo) {
	ctrl := ControllerInfo{HCI: b.hci, Path: "/org/bluez/" + b.hci}
	if err := b.connect(); err != nil {
		return false, ReasonDbusUnavailable, "system bus unreachable: " + err.Error(), ctrl
	}
	objects, err := b.managedObjects()
	if err != nil {
		return false, ReasonDbusUnavailable, "GetManagedObjects failed: " + err.Error(), ctrl
	}

	adapterPath, props := findAdapter(objects, b.hci)
	if adapterPath == "" {
		return false, ReasonNoController, "no BlueZ adapter matching " + b.hci + " on org.bluez", ctrl
	}
	b.adapterPath = adapterPath
	ctrl.Path = string(adapterPath)
	ctrl.Address = variantStr(props["Address"])
	ctrl.Powered, _ = props["Powered"].Value().(bool)
	ctrl.Discovering, _ = props["Discovering"].Value().(bool)

	if ctrl.Address == "00:00:00:00:00:00" || ctrl.Address == "" {
		return false, ReasonHciDown, b.hci + " DOWN: controller address not assigned (firmware/reset failed)", ctrl
	}
	if !ctrl.Powered {
		return false, ReasonDisabled, b.hci + " powered off (Powered=false)", ctrl
	}
	return true, "", "", ctrl
}

// findAdapter locates the Adapter1 object for the configured HCI.
func findAdapter(objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant, hci string) (dbus.ObjectPath, map[string]dbus.Variant) {
	expected := dbus.ObjectPath("/org/bluez/" + hci)
	var fallback dbus.ObjectPath
	var fallbackProps map[string]dbus.Variant
	for path, ifaces := range objects {
		if props, ok := ifaces["org.bluez.Adapter1"]; ok {
			if path == expected {
				return path, props
			}
			if fallback == "" {
				fallback, fallbackProps = path, props
			}
		}
	}
	return fallback, fallbackProps
}

// findDevice locates a Device1 object by MAC address.
func findDevice(objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant, address string) (dbus.ObjectPath, map[string]dbus.Variant) {
	want := strings.ToLower(strings.ReplaceAll(address, ":", ""))
	for path, ifaces := range objects {
		props, ok := ifaces["org.bluez.Device1"]
		if !ok {
			continue
		}
		addr := strings.ToLower(strings.ReplaceAll(variantStr(props["Address"]), ":", ""))
		if addr == want {
			return path, props
		}
	}
	return "", nil
}

// findCharacteristic locates a GattCharacteristic1 object by device MAC and UUID.
func findCharacteristic(objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant, address, uuid string) (dbus.ObjectPath, map[string]dbus.Variant) {
	devPath, _ := findDevice(objects, address)
	if devPath == "" {
		return "", nil
	}
	nu := normalizeUUID(uuid)
	for path, ifaces := range objects {
		if !strings.HasPrefix(string(path), string(devPath)) {
			continue
		}
		props, ok := ifaces["org.bluez.GattCharacteristic1"]
		if !ok {
			continue
		}
		if normalizeUUID(variantStr(props["UUID"])) == nu {
			return path, props
		}
	}
	return "", nil
}

func (b *bluezBackend) StartScan(ctx context.Context, duration time.Duration, onObs func(ScanResult)) error {
	if err := b.connect(); err != nil {
		return err
	}
	if b.adapterPath == "" {
		if _, _, _, _ = b.Probe(); b.adapterPath == "" {
			return errors.New("no controller available")
		}
	}

	objects, _ := b.managedObjects()
	cache := map[string]ScanResult{}
	b.ingestDevices(objects, cache, onObs)

	adapterObj := b.conn.Object(bluezDest, b.adapterPath)
	filter := map[string]any{"Transport": "le", "DuplicateData": true}
	if err := adapterObj.Call("org.bluez.Adapter1.SetDiscoveryFilter", 0, filter).Err; err != nil {
		return fmt.Errorf("SetDiscoveryFilter: %w", err)
	}
	if err := adapterObj.Call("org.bluez.Adapter1.StartDiscovery", 0).Err; err != nil {
		return fmt.Errorf("StartDiscovery: %w", err)
	}

	sigCh := make(chan *dbus.Signal, 16)
	_ = b.conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"),
	)
	b.conn.Signal(sigCh)
	defer b.conn.RemoveSignal(sigCh)
	defer adapterObj.Call("org.bluez.Adapter1.StopDiscovery", 0)

	deadline := time.NewTimer(duration)
	defer deadline.Stop()
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			return nil
		case <-poll.C:
			if objs, err := b.managedObjects(); err == nil {
				b.ingestDevices(objs, cache, onObs)
			}
		case sig := <-sigCh:
			if sig == nil || sig.Name != "org.freedesktop.DBus.Properties.PropertiesChanged" {
				continue
			}
			if objs, err := b.managedObjects(); err == nil {
				b.ingestDevices(objs, cache, onObs)
			}
		}
	}
}

func (b *bluezBackend) StopScan() {
	if b.conn == nil {
		return
	}
	if b.adapterPath != "" {
		_ = b.conn.Object(bluezDest, b.adapterPath).
			Call("org.bluez.Adapter1.StopDiscovery", 0).Err
	}
}

// ingestDevices converts Device1 objects into ScanResult observations.
func (b *bluezBackend) ingestDevices(objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant,
	cache map[string]ScanResult, onObs func(ScanResult)) {
	for _, ifaces := range objects {
		props, ok := ifaces["org.bluez.Device1"]
		if !ok {
			continue
		}
		addr := variantStr(props["Address"])
		if addr == "" {
			continue
		}
		res := ScanResult{
			Address:     addr,
			AddressType: variantStr(props["AddressType"]),
			Name:        variantStr(props["Name"]),
			RSSI:        variantInt(props["RSSI"]),
			Services:    variantStrSlice(props["UUIDs"]),
			Connectable: true,
		}
		if res.Name == "" {
			res.Name = variantStr(props["Alias"])
		}
		if prev, ok := cache[addr]; ok {
			res.FirstSeen = prev.FirstSeen
			res.SeenCount = prev.SeenCount + 1
		}
		cache[addr] = res
		onObs(res)
	}
}

func (b *bluezBackend) ReadGATT(ctx context.Context, address string) (*GATTResult, error) {
	if err := b.connect(); err != nil {
		return nil, err
	}
	objects, err := b.managedObjects()
	if err != nil {
		return nil, err
	}
	devPath, devProps := findDevice(objects, address)
	if devPath == "" {
		return nil, fmt.Errorf("device %s not found", address)
	}
	devObj := b.conn.Object(bluezDest, devPath)

	wasConnected, _ := devProps["Connected"].Value().(bool)
	if err := devObj.Call("org.bluez.Device1.Connect", 0).Err; err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	connected := true
	defer func() {
		if !wasConnected {
			_ = devObj.Call("org.bluez.Device1.Disconnect", 0).Err
		}
	}()

	if err := b.waitServicesResolved(ctx, devObj, 15*time.Second); err != nil {
		return nil, err
	}
	objects, _ = b.managedObjects()

	res := &GATTResult{
		Address:   address,
		Name:      variantStr(devProps["Name"]),
		RSSI:      variantInt(devProps["RSSI"]),
		Connected: connected,
		Readings:  map[string]any{},
		Meta:      map[string]string{},
	}

	services := map[string]*GATTService{}
	var serviceOrder []string
	for _, ifaces := range objects {
		if sp, ok := ifaces["org.bluez.GattService1"]; ok {
			uuid := variantStr(sp["UUID"])
			if _, seen := services[uuid]; !seen {
				services[uuid] = &GATTService{UUID: uuid}
				serviceOrder = append(serviceOrder, uuid)
			}
		}
	}

	for path, ifaces := range objects {
		cp, ok := ifaces["org.bluez.GattCharacteristic1"]
		if !ok {
			continue
		}
		uuid := variantStr(cp["UUID"])
		svcUUID := b.serviceUUIDFor(objects, variantObjectPath(cp["Service"]))
		data, err := b.readCharacteristic(path)
		if err != nil {
			continue
		}
		d := decodeCharacteristic(uuid, data)
		gc := asGATTCharacteristic(uuid, data, d)
		svc, ok := services[svcUUID]
		if !ok {
			svc = &GATTService{UUID: svcUUID}
			services[svcUUID] = svc
		}
		svc.Characteristics = append(svc.Characteristics, gc)
		if d.IsMeta && d.Text != "" {
			res.Meta[d.Known] = d.Text
		}
		if d.Key != "" {
			res.Readings[d.Key] = d.Value
		}
	}
	for _, u := range serviceOrder {
		res.Services = append(res.Services, *services[u])
	}
	return res, nil
}

func (b *bluezBackend) waitServicesResolved(ctx context.Context, devObj dbus.BusObject, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		var props map[string]dbus.Variant
		if err := devObj.Call("org.freedesktop.DBus.Properties.GetAll", 0, "org.bluez.Device1").Store(&props); err == nil {
			if resolved, ok := props["ServicesResolved"].Value().(bool); ok && resolved {
				return nil
			}
		}
		select {
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.New("services not resolved within timeout")
}

func (b *bluezBackend) readCharacteristic(path dbus.ObjectPath) ([]byte, error) {
	var data []byte
	err := b.conn.Object(bluezDest, path).
		Call("org.bluez.GattCharacteristic1.ReadValue", 0, map[string]any{}).
		Store(&data)
	return data, err
}

func (b *bluezBackend) serviceUUIDFor(objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant, svcPath dbus.ObjectPath) string {
	if svcPath == "" {
		return ""
	}
	if ifaces, ok := objects[svcPath]; ok {
		if sp, ok := ifaces["org.bluez.GattService1"]; ok {
			return variantStr(sp["UUID"])
		}
	}
	return ""
}

func (b *bluezBackend) WriteValue(_ context.Context, address, uuid string, val []byte) error {
	if err := b.connect(); err != nil {
		return err
	}
	objects, err := b.managedObjects()
	if err != nil {
		return err
	}
	charPath, _ := findCharacteristic(objects, address, uuid)
	if charPath == "" {
		return fmt.Errorf("characteristic %s not found on %s", uuid, address)
	}
	return b.conn.Object(bluezDest, charPath).
		Call("org.bluez.GattCharacteristic1.WriteValue", 0, val, map[string]any{}).Err
}

func (b *bluezBackend) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn != nil {
		_ = b.conn.Close()
		b.conn = nil
	}
}

// ---- variant helpers ----

func variantStr(v dbus.Variant) string {
	if s, ok := v.Value().(string); ok {
		return s
	}
	return ""
}

func variantInt(v dbus.Variant) int {
	switch n := v.Value().(type) {
	case int16:
		return int(n)
	case int32:
		return int(n)
	case int:
		return n
	case int8:
		return int(n)
	}
	return 0
}

func variantStrSlice(v dbus.Variant) []string {
	if s, ok := v.Value().([]string); ok {
		return s
	}
	return nil
}

func variantObjectPath(v dbus.Variant) dbus.ObjectPath {
	if p, ok := v.Value().(dbus.ObjectPath); ok {
		return p
	}
	return ""
}
